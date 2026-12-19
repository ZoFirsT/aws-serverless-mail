package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/aws/smithy-go"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/sesidentity"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// AdminDomains is the part of the store the domain write routes use (#15).
type AdminDomains interface {
	CreateDomain(ctx context.Context, by store.Actor, d routing.Domain) error
	SetDomainDNS(ctx context.Context, by store.Actor, name string, dns store.DomainDNS) error
	UpdateDomain(ctx context.Context, by store.Actor, name string, c store.DomainChange) error
	// SetOnboardingStatus moves a FAILED domain back to VERIFYING (check again, #16).
	SetOnboardingStatus(ctx context.Context, by store.Actor, name string, from, to routing.DomainStatus) error
}

// Identities sets up and checks the SES identities of hosted domains.
type Identities interface {
	Provision(ctx context.Context, domain string) (store.DomainDNS, error)
	Verified(ctx context.Context, domain string) (bool, error)
}

// DomainChecks checks a domain's DNS records at once and stores what it
// finds; a domain that is ready becomes active. It logs what went wrong.
type DomainChecks interface {
	CheckNow(ctx context.Context, info store.DomainInfo) error
}

var (
	errSetDomainStatus = errForbiddenChange{"only a super admin changes a domain's status"}
	errSetAliasOf      = errForbiddenChange{"only a super admin makes a domain an alias of another"}
	errPauseSending    = errForbiddenChange{"only a super admin pauses or resumes a domain's sending"}
	errCheckAgain      = errForbiddenChange{"only a super admin checks a failed domain again"}
	errNotFailed       = errors.New("api: only a failed domain is checked again")
	errAliasCatchAll   = fmt.Errorf("%w: an alias domain has no catch-all", store.ErrInvalidChange)
	// errDomainInUse means the domain has its own mailboxes or aliases, or
	// other domains are aliases of it, so it cannot become an alias.
	errDomainInUse      = errors.New("api: the domain is in use")
	errDomainSuspended  = errForbiddenChange{"the domain is suspended; only a super admin changes it"}
	errSuperAdminsOnly  = errForbiddenChange{"only a super admin adds domains or sets up their SES identities"}
	errSuspendNotActive = errors.New("api: only an active domain can be suspended")
	errNotVerified      = errors.New("api: SES has not verified the domain")
	errReservedName     = errors.New("api: the name is the MAIL FROM domain of a hosted domain")
	// errSESUnavailable wraps an SES failure while checking a domain.
	errSESUnavailable = errors.New("api: SES cannot be reached")
)

type newDomainRequest struct {
	Name string `json:"name"`
}

type domainChangeRequest struct {
	Status   string  `json:"status"`
	CatchAll *string `json:"catchAll"`
	// AliasOf makes the domain an alias of another hosted domain; "" makes it primary.
	AliasOf *string `json:"aliasOf"`
	// SendingPaused stops or resumes the domain's sending; its mail still arrives.
	SendingPaused *bool `json:"sendingPaused"`
}

// registerDomains serves the domain write routes, the only ones the
// domain-management function has (its role may write domains and SES
// identities).
func (s Server) registerDomains(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/domains", s.superOnly(s.createDomain))
	mux.HandleFunc("POST /api/admin/domains/{domain}/identity", s.superOnly(s.forDomain(s.provisionDomain)))
	mux.HandleFunc("POST /api/admin/domains/{domain}/check", s.adminOnly(s.forDomain(s.checkDomain)))
	mux.HandleFunc("PATCH /api/admin/domains/{domain}", s.adminOnly(s.forDomain(s.updateDomain)))
}

// superOnly lets only super admins through.
func (s Server) superOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if principalFrom(r.Context()).Role != auth.RoleSuperAdmin {
			writeError(w, http.StatusForbidden, "forbidden", errSuperAdminsOnly.reason)
			return
		}
		next(w, r)
	}
}

// createDomain sets up the domain's SES identity, then adds the domain as
// PENDING_DNS with its DKIM tokens. SES goes first: IAM refuses to read an
// identity without the project's tag, even one that does not exist, so
// creating it is the only way to learn whether the name is free. A name SES
// refuses (another workload's identity) leaves nothing behind; the
// project's own identity from an earlier attempt is taken up again.
func (s Server) createDomain(w http.ResponseWriter, r *http.Request) {
	var req newDomainRequest
	if !readBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	name := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(req.Name)), ".")
	if !dnsrecords.IsHostname(name) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid domain")
		return
	}
	if err := s.checkNewDomain(ctx, name); err != nil {
		s.failDomain(w, r, err)
		return
	}
	dns, ok := s.setUpIdentity(w, r, name, "the SES identity could not be set up, so the domain was not added; try again")
	if !ok {
		return
	}
	by := actorOf(principalFrom(ctx))
	err := s.Domains.CreateDomain(ctx, by, routing.Domain{Name: name, Status: routing.DomainPendingDNS, Type: routing.DomainPrimary})
	if err == nil {
		err = s.Domains.SetDomainDNS(ctx, by, name, dns) // if this fails, POST …/identity finishes the job
	}
	if err != nil {
		s.failDomain(w, r, err)
		return
	}
	s.writeDomain(w, r, name, http.StatusCreated)
}

// checkNewDomain refuses a hosted domain, and bounce.<hosted domain>, which
// is that domain's MAIL FROM.
func (s Server) checkNewDomain(ctx context.Context, name string) error {
	info, err := s.Admin.GetDomainInfo(ctx, name)
	if err != nil {
		return err
	}
	if info != nil {
		return store.ErrDomainExists
	}
	parent, ok := strings.CutPrefix(name, sesidentity.MailFromLabel+".")
	if !ok {
		return nil
	}
	if info, err = s.Admin.GetDomainInfo(ctx, parent); err != nil {
		return err
	}
	if info != nil {
		return errReservedName
	}
	return nil
}

// provisionDomain sets up the SES identity of a hosted domain again, such as
// one whose DKIM tokens could not be stored. It changes nothing that is done.
func (s Server) provisionDomain(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	dns, ok := s.setUpIdentity(w, r, info.Domain.Name, "the SES identity could not be set up; try again")
	if !ok {
		return
	}
	if err := s.Domains.SetDomainDNS(r.Context(), actorOf(principalFrom(r.Context())), info.Domain.Name, dns); err != nil {
		s.failDomain(w, r, err)
		return
	}
	s.writeDomain(w, r, info.Domain.Name, http.StatusOK)
}

// checkDomain looks at the domain's DNS records now instead of at the next
// round, and answers with the domain as it then is. The domain's own admin
// may ask too: the outcome depends on DNS and SES, not on who asks.
func (s Server) checkDomain(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	err := s.Checks.CheckNow(r.Context(), info)
	if err != nil && !errors.Is(err, store.ErrDomainChanged) && !errors.Is(err, store.ErrNoSuchDomain) {
		writeError(w, http.StatusBadGateway, "check_failed", "the DNS records could not be checked; try again")
		return
	}
	s.writeDomain(w, r, info.Domain.Name, http.StatusOK)
}

// setUpIdentity creates or takes up the project's SES identity of the domain
// and returns its DNS details, or answers the error and returns false.
func (s Server) setUpIdentity(w http.ResponseWriter, r *http.Request, name, retryMessage string) (store.DomainDNS, bool) {
	dns, err := s.Identities.Provision(r.Context(), name)
	if err == nil {
		// Store only what the DNS table can show. The error names the domain: not logged.
		if _, dnsErr := s.dnsFor(store.DomainInfo{Domain: routing.Domain{Name: name}, DNS: dns}); dnsErr != nil {
			err = sesidentity.ErrUnsupported
		}
	}
	switch {
	case err == nil:
		return dns, true
	case errors.Is(err, sesidentity.ErrNotManaged), errors.Is(err, sesidentity.ErrUnsupported):
		s.failDomain(w, r, err)
	default:
		s.logSES(r, err)
		writeError(w, http.StatusBadGateway, "identity_failed", retryMessage)
	}
	return store.DomainDNS{}, false
}

// updateDomain changes a domain's status, sending (super admins) or catch-all.
func (s Server) updateDomain(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	var req domainChangeRequest
	if !readBody(w, r, &req) {
		return
	}
	if routing.DomainStatus(req.Status) == routing.DomainVerifying {
		s.checkAgain(w, r, info, req)
		return
	}
	change, err := req.change(info.Domain.Name)
	if err == nil {
		change, err = s.checkDomainChange(r.Context(), principalFrom(r.Context()), info, change)
	}
	if err != nil {
		s.failDomain(w, r, err)
		return
	}
	if change.Empty() {
		s.writeDomain(w, r, info.Domain.Name, http.StatusOK) // already as asked
		return
	}
	if err := s.checkAliasChange(r.Context(), info, change); err != nil {
		s.failDomain(w, r, err)
		return
	}
	change.ExpectStatus = info.Domain.Status
	if change.AliasOf != nil {
		// The checks above read the domain as it was: a change since is refused.
		was := info.Domain.AliasOf
		change.ExpectAliasOf = &was
	}
	if err := s.Domains.UpdateDomain(r.Context(), actorOf(principalFrom(r.Context())), info.Domain.Name, change); err != nil {
		s.failDomain(w, r, err)
		return
	}
	s.writeDomain(w, r, info.Domain.Name, http.StatusOK)
}

// checkAgain moves a failed domain back to VERIFYING, so the domain checker
// looks at it again for another 72 hours (#16). It changes nothing else.
func (s Server) checkAgain(w http.ResponseWriter, r *http.Request, info store.DomainInfo, req domainChangeRequest) {
	viewer := principalFrom(r.Context())
	var err error
	switch {
	case req.CatchAll != nil || req.AliasOf != nil || req.SendingPaused != nil:
		err = store.ErrInvalidChange
	case viewer.Role != auth.RoleSuperAdmin:
		err = errCheckAgain
	case info.Domain.Status != routing.DomainFailed:
		err = errNotFailed
	default:
		err = s.Domains.SetOnboardingStatus(r.Context(), actorOf(viewer), info.Domain.Name, routing.DomainFailed, routing.DomainVerifying)
	}
	if err != nil {
		s.failDomain(w, r, err)
		return
	}
	s.writeDomain(w, r, info.Domain.Name, http.StatusOK)
}

// change reads the request: a status an admin sets (ACTIVE or SUSPENDED),
// and a catch-all on the domain, "" to remove it. The store checks again.
func (req domainChangeRequest) change(domain string) (store.DomainChange, error) {
	c := store.DomainChange{SendingPaused: req.SendingPaused}
	switch status := routing.DomainStatus(req.Status); status {
	case "":
	case routing.DomainActive, routing.DomainSuspended:
		c.Status = &status
	default:
		return c, store.ErrInvalidChange
	}
	if req.CatchAll != nil {
		catchAll := strings.ToLower(strings.TrimSpace(*req.CatchAll))
		local, ok := strings.CutSuffix(catchAll, "@"+domain)
		if catchAll != "" && (!ok || !store.ValidLocalPart(local)) {
			return c, store.ErrInvalidChange
		}
		c.CatchAll = &catchAll
	}
	if req.AliasOf != nil {
		target := strings.ToLower(strings.TrimSpace(*req.AliasOf))
		if target != "" && (target == domain || !dnsrecords.IsHostname(target)) {
			return c, store.ErrInvalidChange
		}
		c.AliasOf = &target
	}
	if c.Empty() {
		return c, store.ErrInvalidChange
	}
	return c, nil
}

// checkAliasChange keeps alias domains one hop deep and loses no mail: a
// domain becomes an alias only when it has no mailboxes or aliases of its
// own and no other domain is an alias of it; an alias domain has no
// catch-all.
func (s Server) checkAliasChange(ctx context.Context, info store.DomainInfo, c store.DomainChange) error {
	becomesAlias := c.AliasOf != nil && *c.AliasOf != ""
	isAlias := info.Domain.Type == routing.DomainAlias && c.AliasOf == nil
	switch {
	case (becomesAlias || isAlias) && c.CatchAll != nil && *c.CatchAll != "":
		return errAliasCatchAll
	case !becomesAlias:
		return nil
	}
	name := info.Domain.Name
	users, err := s.Admin.ListUsers(ctx, name, "", 1)
	if err != nil {
		return err
	}
	aliases, err := s.Admin.ListAliases(ctx, name)
	if err != nil {
		return err
	}
	if len(users.Users) > 0 || len(aliases) > 0 {
		return errDomainInUse
	}
	domains, err := s.Admin.ListDomains(ctx)
	if err != nil {
		return err
	}
	for _, d := range domains {
		if d.Domain.AliasOf == name {
			return errDomainInUse
		}
	}
	return nil
}

// checkDomainChange applies the status rules of the onboarding state
// machine (architecture section 6). Only an active domain is suspended; a
// suspension is lifted to ACTIVE; any other domain becomes ACTIVE once SES
// has verified it. Asking for the status a domain has changes nothing.
func (s Server) checkDomainChange(ctx context.Context, viewer auth.Principal, info store.DomainInfo, c store.DomainChange) (store.DomainChange, error) {
	current := info.Domain.Status
	isSuper := viewer.Role == auth.RoleSuperAdmin
	if c.AliasOf != nil {
		if !isSuper {
			return c, errSetAliasOf
		}
		if *c.AliasOf == info.Domain.AliasOf {
			c.AliasOf = nil // already so
		}
	}
	if c.SendingPaused != nil {
		if !isSuper {
			return c, errPauseSending
		}
		if *c.SendingPaused == info.Domain.SendingPaused {
			c.SendingPaused = nil // already so
		}
	}
	switch {
	case c.Status != nil && !isSuper:
		return c, errSetDomainStatus
	case current == routing.DomainSuspended && !isSuper:
		return c, errDomainSuspended
	case c.Status == nil || *c.Status == current:
		c.Status = nil
		return c, nil
	case *c.Status == routing.DomainSuspended && current != routing.DomainActive:
		return c, errSuspendNotActive
	case *c.Status == routing.DomainSuspended, current == routing.DomainSuspended:
		return c, nil // suspend an active domain, or lift a suspension
	case len(info.DNS.DKIMTokens) == 0:
		return c, sesidentity.ErrNoIdentity // the DNS table would be empty
	}
	verified, err := s.Identities.Verified(ctx, info.Domain.Name)
	switch {
	case errors.Is(err, sesidentity.ErrNotManaged), errors.Is(err, sesidentity.ErrNoIdentity):
		return c, err
	case err != nil:
		return c, fmt.Errorf("%w: %w", errSESUnavailable, err)
	case !verified:
		return c, errNotVerified
	}
	return c, nil
}

// logSES logs an SES failure by its error code, never the domain.
func (s Server) logSES(r *http.Request, err error) {
	code := "none"
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		code = apiErr.ErrorCode()
	}
	s.Log.ErrorContext(r.Context(), "SES identity call failed", "requestId", RequestIDFrom(r.Context()), "sesError", code)
}

// The answers to SES conditions retrying cannot change.
var identityConflicts = []struct {
	err           error
	code, message string
}{
	{store.ErrDomainExists, "conflict", "the domain is already hosted"},
	{errNotVerified, "not_verified", "SES has not verified the domain's DKIM records yet; publish the DNS records and try again"},
	{sesidentity.ErrNoIdentity, "no_identity", "the domain has no SES identity yet; set it up with POST …/identity"},
	{sesidentity.ErrNotManaged, "identity_exists", "SES has an identity for this domain that this platform did not create; an operator must resolve it"},
	{sesidentity.ErrUnsupported, "identity_unsupported", "the domain's SES identity is set up in a way the platform does not support (such as BYODKIM); an operator must resolve it"},
	{errReservedName, "reserved", "the name is the MAIL FROM domain of a hosted domain"},
}

func (s Server) writeDomain(w http.ResponseWriter, r *http.Request, name string, status int) {
	info, err := s.Admin.GetDomainInfo(r.Context(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if info == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such domain")
		return
	}
	s.writeDomainInfo(w, r, *info, status)
}

func (s Server) failDomain(w http.ResponseWriter, r *http.Request, err error) {
	for _, c := range identityConflicts {
		if errors.Is(err, c.err) {
			if errors.Is(err, sesidentity.ErrNotManaged) || errors.Is(err, sesidentity.ErrUnsupported) {
				s.logSES(r, err) // for a role refused by IAM, the log shows AccessDeniedException
			}
			writeError(w, http.StatusConflict, c.code, c.message)
			return
		}
	}
	var forbidden errForbiddenChange
	switch {
	case errors.As(err, &forbidden):
		writeError(w, http.StatusForbidden, "forbidden", forbidden.reason)
	case errors.Is(err, errSuspendNotActive):
		writeError(w, http.StatusConflict, "conflict", "only an active domain can be suspended")
	case errors.Is(err, errNotFailed):
		writeError(w, http.StatusConflict, "conflict", "only a failed domain is checked again")
	case errors.Is(err, errDomainInUse):
		writeError(w, http.StatusConflict, "domain_in_use", "only a domain with no mailboxes or aliases, that no other domain is an alias of, can become an alias")
	case errors.Is(err, store.ErrBadAliasTarget):
		writeError(w, http.StatusBadRequest, "bad_request", "the alias target must be a hosted domain that is not itself an alias")
	case errors.Is(err, store.ErrNoSuchDomain):
		writeError(w, http.StatusNotFound, "not_found", "no such domain")
	case errors.Is(err, errSESUnavailable):
		s.logSES(r, err)
		writeError(w, http.StatusBadGateway, "ses_unavailable", "SES cannot be reached to check the domain; try again later")
	case errors.Is(err, store.ErrInvalidChange):
		writeError(w, http.StatusBadRequest, "bad_request", "invalid status or catch-all")
	case errors.Is(err, store.ErrNoSuchAddress):
		writeError(w, http.StatusBadRequest, "bad_request", "the catch-all must be an existing mailbox or alias on the domain")
	case errors.Is(err, store.ErrDomainChanged):
		writeError(w, http.StatusConflict, "conflict", "the domain changed since it was read; reload and try again")
	default:
		s.failWrite(w, r, err)
	}
}
