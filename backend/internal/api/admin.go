package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/dnsrecords"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// AdminDirectory is the part of the store the admin routes read (#15).
type AdminDirectory interface {
	ListDomains(ctx context.Context) ([]store.DomainInfo, error)
	GetDomainInfo(ctx context.Context, name string) (*store.DomainInfo, error)
	ListUsers(ctx context.Context, domain, cursor string, limit int) (store.UserPage, error)
	ListAliases(ctx context.Context, domain string) ([]store.Alias, error)
}

type domainView struct {
	Name     string `json:"name"`
	Status   string `json:"status"`
	Type     string `json:"type"`
	AliasOf  string `json:"aliasOf,omitempty"`
	CatchAll string `json:"catchAll,omitempty"`
}

type recordView struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Value    string `json:"value"`
	Priority int    `json:"priority,omitempty"`
	Purpose  string `json:"purpose"`
}

type dnsView struct {
	Records []recordView `json:"records"`
	BIND    string       `json:"bind"`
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

// forDomain checks the {domain} path value and the caller's scope. A domain
// admin asking about another domain gets the same 404 as for a domain that
// does not exist, so the answer does not tell which domains are hosted.
func (s Server) forDomain(next func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domain := r.PathValue("domain")
		if !dnsrecords.IsHostname(domain) {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid domain")
			return
		}
		if !mayAdminister(principalFrom(r.Context()), domain) {
			writeError(w, http.StatusNotFound, "not_found", "no such domain")
			return
		}
		next(w, r, domain)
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

func (s Server) domain(w http.ResponseWriter, r *http.Request, name string) {
	info, err := s.Admin.GetDomainInfo(r.Context(), name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if info == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such domain")
		return
	}
	data := map[string]any{"domain": toDomainView(*info), "dns": nil}
	if len(info.DNS.DKIMTokens) == 0 {
		// SES has not given the domain its DKIM tokens yet (#16).
		writeJSON(w, http.StatusOK, envelope{Data: data, Meta: map[string]any{"dnsPending": true}})
		return
	}
	dns, err := s.dnsFor(*info)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	data["dns"] = dns
	writeJSON(w, http.StatusOK, envelope{Data: data})
}

func (s Server) dnsFor(info store.DomainInfo) (dnsView, error) {
	records, err := dnsrecords.Required(dnsrecords.Params{
		Domain: info.Domain.Name, Region: s.Region, DKIMTokens: info.DNS.DKIMTokens, MailFromLabel: info.DNS.MailFromLabel,
	})
	if err != nil {
		return dnsView{}, err
	}
	views := make([]recordView, len(records))
	for i, rec := range records {
		views[i] = recordView{Type: string(rec.Type), Name: rec.Name, Value: rec.Value, Priority: rec.Priority, Purpose: string(rec.Purpose)}
	}
	return dnsView{Records: views, BIND: dnsrecords.BIND(records)}, nil
}

func (s Server) users(w http.ResponseWriter, r *http.Request, domain string) {
	limit, ok := limitParam(r.URL.Query().Get("limit"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cursor or limit")
		return
	}
	page, err := s.Admin.ListUsers(r.Context(), domain, r.URL.Query().Get("cursor"), int(min(limit, store.MaxUserPage)))
	if errors.Is(err, store.ErrInvalidPage) {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid cursor or limit")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	views := make([]userView, len(page.Users))
	for i, u := range page.Users {
		views[i] = userView{
			UserID: u.UserID, Email: u.Email, Role: string(u.Role), Status: string(u.Status),
			QuotaBytes: u.QuotaBytes, UsedBytes: u.UsedBytes, SignIn: u.SignIn,
		}
	}
	meta := map[string]any{}
	if page.NextCursor != "" {
		meta["nextCursor"] = page.NextCursor
	}
	writeJSON(w, http.StatusOK, envelope{Data: views, Meta: meta})
}

func (s Server) aliases(w http.ResponseWriter, r *http.Request, domain string) {
	list, err := s.Admin.ListAliases(r.Context(), domain)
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
		AliasOf: d.Domain.AliasOf, CatchAll: d.Domain.CatchAll,
	}
}
