package api

import (
	"context"
	"net/http"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// AdminDirectory is the part of the store the admin routes read (#15).
type AdminDirectory interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	GetDomainInfo(ctx context.Context, name string) (*store.DomainInfo, error)
	ListUsers(ctx context.Context, domain, cursor string, limit int) (store.UserPage, error)
	ListAliases(ctx context.Context, domain string) ([]store.Alias, error)
	ListAudit(ctx context.Context, domain, cursor string, limit int) (store.AuditPage, error)
	PutAlias(ctx context.Context, by store.Actor, email string, targets []string) error
	DeleteAlias(ctx context.Context, by store.Actor, email string) error
}

type domainView struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Type     string `json:"type"`
	AliasOf  string `json:"aliasOf,omitempty"`
	CatchAll string `json:"catchAll,omitempty"`
	// SendingPaused is true while the domain receives mail but may not send.
	SendingPaused bool `json:"sendingPaused,omitempty"`
}

type recordView struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	Priority int    `json:"priority,omitempty"`
	Purpose  string `json:"purpose"`
	// State is what the last check found of the record; "" if it was not checked.
	State string `json:"state,omitempty"`
}

type dnsView struct {
	Records []recordView `json:"records"`
	BIND    string       `json:"bind"`
	// CheckedAt is when the records were last checked, RFC 3339.
	CheckedAt string `json:"checkedAt,omitempty"`
}

type userView struct {
	UserID     string `json:"userId"`
	Email      string `json:"email"`
	Role       string `json:"role,omitempty"`
	Status     string `json:"status,omitempty"`
	QuotaBytes int64  `json:"quotaBytes"`
	UsedBytes  int64  `json:"usedBytes"`
	SignIn     bool   `json:"signIn"`
}

type aliasView struct {
	Email   string   `json:"email"`
	Targets []string `json:"targets"`
}

func (s Server) registerAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/domains", s.adminOnly(s.listDomains))
	mux.HandleFunc("GET /api/admin/domains/{domain}", s.adminOnly(s.forDomain(s.domain)))
	mux.HandleFunc("GET /api/admin/domains/{domain}/users", s.adminOnly(s.forDomain(s.users)))
	mux.HandleFunc("GET /api/admin/domains/{domain}/aliases", s.adminOnly(s.forDomain(s.aliases)))
	mux.HandleFunc("GET /api/admin/domains/{domain}/audit", s.adminOnly(s.forDomain(s.audit)))
	mux.HandleFunc("PUT /api/admin/domains/{domain}/aliases/{local}", s.adminOnly(s.forDomain(s.putAlias)))
	mux.HandleFunc("DELETE /api/admin/domains/{domain}/aliases/{local}", s.adminOnly(s.forDomain(s.deleteAlias)))
}

// registerUsers serves the user write routes, the only ones the
// user-management function has (its role may write mailboxes and principals).
func (s Server) registerUsers(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/domains/{domain}/users", s.adminOnly(s.forDomain(s.createUser)))
	mux.HandleFunc("POST /api/admin/domains/{domain}/users/{local}/invite", s.adminOnly(s.forDomain(s.inviteUser)))
	mux.HandleFunc("POST /api/admin/domains/{domain}/users/{local}/password-reset", s.adminOnly(s.forDomain(s.resetPassword)))
	mux.HandleFunc("POST /api/admin/domains/{domain}/users/{local}/totp-reset", s.adminOnly(s.forDomain(s.resetTotp)))
	mux.HandleFunc("PATCH /api/admin/domains/{domain}/users/{local}", s.adminOnly(s.forDomain(s.updateUser)))
	mux.HandleFunc("DELETE /api/admin/domains/{domain}/users/{local}", s.adminOnly(s.forDomain(s.deleteUser)))
}

// adminOnly lets super and domain admins through; a user gets 403 before
// anything is read.
func (s Server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		role := principalFrom(r.Context()).Role
		if role != auth.RoleSuperAdmin && role != auth.RoleDomainAdmin {
			writeError(w, http.StatusForbidden, "forbidden", "administrators only")
			return
		}
		next(w, r)
	}
}

// forDomain checks the {domain} path value and the caller's scope, then
// loads the domain. A domain admin asking about another domain gets the same
// 404 as anyone asking about a domain that is not hosted, so the answer does
// not tell which domains are hosted.
func (s Server) forDomain(next func(http.ResponseWriter, *http.Request, store.DomainInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("domain")
		if !dnsrecords.IsHostname(name) {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid domain")
			return
		}
		if !mayAdminister(principalFrom(r.Context()), name) {
			writeError(w, http.StatusNotFound, "not_found", "no such domain")
			return
		}
		info, err := s.Admin.GetDomainInfo(r.Context(), name)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if info == nil {
			writeError(w, http.StatusNotFound, "not_found", "no such domain")
			return
		}
		next(w, r, *info)
	}
}

func mayAdminister(p auth.Principal, domain string) bool {
	return p.Role == auth.RoleSuperAdmin || (p.Role == auth.RoleDomainAdmin && p.Domain == domain)
}

func (s Server) listDomains(w http.ResponseWriter, r *http.Request) {
	p := principalFrom(r.Context())
	var domains []store.DomainInfo
	if p.Role == auth.RoleSuperAdmin {
		all, err := s.Admin.ListDomains(r.Context())
		if err != nil {
			s.fail(w, r, err)
			return
		}
		domains = all
	} else {
		own, err := s.Admin.GetDomainInfo(r.Context(), p.Domain)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if own != nil {
			domains = []store.DomainInfo{*own}
		}
	}
	views := make([]domainView, len(domains))
	for i, d := range domains {
		views[i] = toDomainView(d)
	}
	writeJSON(w, http.StatusOK, envelope{Data: views})
}

func (s Server) domain(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	s.writeDomainInfo(w, r, info, http.StatusOK)
}

// writeDomainInfo answers with a domain and the DNS records it must publish.
func (s Server) writeDomainInfo(w http.ResponseWriter, r *http.Request, info store.DomainInfo, status int) {
	data := map[string]any{"domain": toDomainView(info), "dns": nil, "hosts": nil}
	hosts, err := s.hostsFor(info)
	if err != nil {
		// Optional records: the page is as good without them. The error names the domain.
		s.Log.WarnContext(r.Context(), "a domain's web names cannot be built", "requestId", RequestIDFrom(r.Context()))
	}
	if hosts != nil {
		data["hosts"] = hosts
	}
	if len(info.DNS.DKIMTokens) == 0 {
		// SES has not given the domain its DKIM tokens yet.
		writeJSON(w, status, envelope{Data: data, Meta: map[string]any{"dnsPending": true}})
		return
	}
	dns, err := s.dnsFor(info)
	if err != nil {
		// Bad stored tokens or region: retrying cannot help, so not a 503. The
		// error names the domain (ADR-013), so only the fact is logged.
		s.Log.ErrorContext(r.Context(), "DNS records cannot be built", "requestId", RequestIDFrom(r.Context()))
		writeError(w, http.StatusInternalServerError, "internal", "the DNS records cannot be shown")
		return
	}
	data["dns"] = dns
	writeJSON(w, status, envelope{Data: data})
}

func (s Server) dnsFor(info store.DomainInfo) (dnsView, error) {
	records, err := dnsrecords.Required(dnsrecords.Params{
		Domain: info.Domain.Name, Region: s.Region, DKIMTokens: info.DNS.DKIMTokens, MailFromLabel: info.DNS.MailFromLabel,
	})
	if err != nil {
		return dnsView{}, err
	}
	return dnsView{
		Records: recordViews(records, info.DNSCheck.States), BIND: dnsrecords.BIND(zoneOf(info.Domain.Status, records)),
		CheckedAt: formatTime(info.DNSCheck.At),
	}, nil
}

// zoneOf is what the zone file holds. Unless the platform takes the domain's
// mail it leaves out the MX record that brings the mail here: importing the
// file must not make that mail bounce.
func zoneOf(status routing.DomainStatus, records []dnsrecords.Record) []dnsrecords.Record {
	if status == routing.DomainActive {
		return records
	}
	zone := make([]dnsrecords.Record, 0, len(records))
	for _, rec := range records {
		if rec.Purpose != dnsrecords.PurposeInbound {
			zone = append(zone, rec)
		}
	}
	return zone
}

func (s Server) users(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	limit, ok := limitParam(r.URL.Query().Get("limit"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid limit")
		return
	}
	// limitParam caps at the mail page size; the store has its own cap.
	limit = min(limit, store.MaxUserPage)
	page, err := s.Admin.ListUsers(r.Context(), info.Domain.Name, r.URL.Query().Get("cursor"), int(limit))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views := make([]userView, len(page.Users))
	for i, u := range page.Users {
		views[i] = toUserView(u)
	}
	var meta map[string]any
	if page.NextCursor != "" {
		meta = map[string]any{"nextCursor": page.NextCursor}
	}
	writeJSON(w, http.StatusOK, envelope{Data: views, Meta: meta})
}

// aliases shows every target, also those on other domains: the domain's admin
// is responsible for where its mail goes, so it must see that.
func (s Server) aliases(w http.ResponseWriter, r *http.Request, info store.DomainInfo) {
	list, err := s.Admin.ListAliases(r.Context(), info.Domain.Name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views := make([]aliasView, len(list))
	for i, a := range list {
		views[i] = aliasView{Email: a.Email, Targets: nonNil(a.Targets)}
	}
	writeJSON(w, http.StatusOK, envelope{Data: views})
}

func toDomainView(d store.DomainInfo) domainView {
	return domainView{
		Name: d.Domain.Name, Status: string(d.Domain.Status), Type: string(d.Domain.Type),
		AliasOf: d.Domain.AliasOf, CatchAll: d.Domain.CatchAll, SendingPaused: d.Domain.SendingPaused,
	}
}

func toUserView(u store.UserSummary) userView {
	return userView{
		UserID: u.UserID, Email: u.Email, Role: string(u.Role), Status: string(u.Status),
		QuotaBytes: u.QuotaBytes, UsedBytes: u.UsedBytes, SignIn: u.SignIn,
	}
}
