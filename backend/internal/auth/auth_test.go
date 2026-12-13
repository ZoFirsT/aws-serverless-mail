package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// fakeDirectory serves principals and domains from maps; err fails every call.
type fakeDirectory struct {
	principals map[string]*Principal
	domains    map[string]*routing.Domain
	err        error
}

func (f fakeDirectory) GetPrincipal(_ context.Context, sub string) (*Principal, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.principals[sub], nil
}

func (f fakeDirectory) GetDomain(_ context.Context, name string) (*routing.Domain, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.domains[name], nil
}

func activePrincipal() *Principal {
	return &Principal{
		Sub: "sub-1", UserID: "u1", Email: "alice@example.com", Domain: "example.com",
		Role: RoleUser, Status: StatusActive,
	}
}

func directoryWith(p *Principal, domainStatus routing.DomainStatus) fakeDirectory {
	return fakeDirectory{
		principals: map[string]*Principal{p.Sub: p},
		domains:    map[string]*routing.Domain{"example.com": {Name: "example.com", Status: domainStatus, Type: routing.DomainPrimary}},
	}
}

func TestCheckSignIn(t *testing.T) {
	suspended := activePrincipal()
	suspended.Status = StatusSuspended
	noStatus := activePrincipal()
	noStatus.Status = ""

	tests := []struct {
		name       string
		dir        fakeDirectory
		domainAttr string
		wantErr    error
	}{
		{name: "active user on an active domain", dir: directoryWith(activePrincipal(), routing.DomainActive), domainAttr: "example.com"},
		{name: "domain still being verified", dir: directoryWith(activePrincipal(), routing.DomainVerifying), domainAttr: "example.com"},
		{name: "domain waiting for DNS", dir: directoryWith(activePrincipal(), routing.DomainPendingDNS), domainAttr: "example.com"},
		{name: "domain that failed verification", dir: directoryWith(activePrincipal(), routing.DomainFailed), domainAttr: "example.com"},
		{name: "domain without a status", dir: directoryWith(activePrincipal(), ""), domainAttr: "example.com", wantErr: ErrNotActive},
		{name: "domain with an unknown status", dir: directoryWith(activePrincipal(), "DELETING"), domainAttr: "example.com", wantErr: ErrNotActive},
		{name: "no principal for the sub", dir: fakeDirectory{}, domainAttr: "example.com", wantErr: ErrNotActive},
		{name: "suspended user", dir: directoryWith(suspended, routing.DomainActive), domainAttr: "example.com", wantErr: ErrNotActive},
		{name: "user without a status", dir: directoryWith(noStatus, routing.DomainActive), domainAttr: "example.com", wantErr: ErrNotActive},
		{name: "suspended domain", dir: directoryWith(activePrincipal(), routing.DomainSuspended), domainAttr: "example.com", wantErr: ErrNotActive},
		{
			name: "domain missing from the directory", domainAttr: "example.com", wantErr: ErrNotActive,
			dir: fakeDirectory{principals: map[string]*Principal{"sub-1": activePrincipal()}},
		},
		{name: "custom:domain does not match the principal", dir: directoryWith(activePrincipal(), routing.DomainActive), domainAttr: "other.com", wantErr: ErrNotActive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSignIn(context.Background(), tt.dir, "sub-1", tt.domainAttr)

			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Errorf("CheckSignIn() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestCheckSignIn_ReturnsDirectoryErrors(t *testing.T) {
	boom := errors.New("throttled")

	err := CheckSignIn(context.Background(), fakeDirectory{err: boom}, "sub-1", "example.com")

	if !errors.Is(err, boom) || errors.Is(err, ErrNotActive) {
		t.Errorf("CheckSignIn() error = %v, want the directory error", err)
	}
}

func TestCheckSignIn_ReturnsDomainLookupErrors(t *testing.T) {
	boom := errors.New("throttled")
	dir := &domainErrorDirectory{fakeDirectory: directoryWith(activePrincipal(), routing.DomainActive), err: boom}

	err := CheckSignIn(context.Background(), dir, "sub-1", "example.com")

	if !errors.Is(err, boom) || errors.Is(err, ErrNotActive) {
		t.Errorf("CheckSignIn() error = %v, want the domain lookup error", err)
	}
}

// domainErrorDirectory finds principals but fails domain lookups.
type domainErrorDirectory struct {
	fakeDirectory
	err error
}

func (d *domainErrorDirectory) GetDomain(context.Context, string) (*routing.Domain, error) {
	return nil, d.err
}

func TestParseRole(t *testing.T) {
	tests := []struct {
		in      string
		want    Role
		wantErr bool
	}{
		{in: "USER", want: RoleUser},
		{in: "user", want: RoleUser},
		{in: "Domain_Admin", want: RoleDomainAdmin},
		{in: "super-admin", want: RoleSuperAdmin},
		{in: " SUPER_ADMIN ", want: RoleSuperAdmin},
		{in: "root", wantErr: true},
		{in: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseRole(tt.in)

			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("ParseRole(%q) = %q, %v; want %q, error %v", tt.in, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func validLink() Link {
	return Link{Sub: "sub-1", UserID: "u1", Email: "alice@example.com", Domain: "example.com", Role: RoleUser}
}

func TestLinkValidate(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Link)
	}{
		{name: "empty sub", change: func(l *Link) { l.Sub = "" }},
		{name: "sub with a key separator", change: func(l *Link) { l.Sub = "a#b" }},
		{name: "empty user ID", change: func(l *Link) { l.UserID = "" }},
		{name: "user ID with a key separator", change: func(l *Link) { l.UserID = "u#1" }},
		{name: "email on another domain", change: func(l *Link) { l.Email = "alice@other.com" }},
		{name: "email without a domain", change: func(l *Link) { l.Email = "alice" }},
		{name: "email with two at signs", change: func(l *Link) { l.Email, l.Domain = "a@b@c", "b@c" }},
		{name: "email without a local part", change: func(l *Link) { l.Email = "@example.com" }},
		{name: "email in upper case", change: func(l *Link) { l.Email = "Alice@example.com" }},
		{name: "email with spaces around it", change: func(l *Link) { l.Email = " alice@example.com" }},
		{name: "unknown role", change: func(l *Link) { l.Role = "ROOT" }},
	}
	for _, role := range []Role{RoleUser, RoleDomainAdmin, RoleSuperAdmin, ""} {
		l := validLink()
		l.Role = role
		if err := l.Validate(); err != nil {
			t.Fatalf("Validate() with role %q = %v", role, err)
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := validLink()
			tt.change(&l)

			if err := l.Validate(); !errors.Is(err, ErrInvalidPrincipal) {
				t.Errorf("Validate() = %v, want ErrInvalidPrincipal", err)
			}
		})
	}
}

func TestAuthorize_ReturnsTheActivePrincipal(t *testing.T) {
	p, err := Authorize(context.Background(), directoryWith(activePrincipal(), routing.DomainActive), "sub-1")

	if err != nil {
		t.Fatalf("Authorize() error = %v", err)
	}
	if *p != *activePrincipal() {
		t.Errorf("Authorize() = %+v, want %+v", *p, *activePrincipal())
	}
}

func TestAuthorize_AppliesTheSignInRules(t *testing.T) {
	suspended := activePrincipal()
	suspended.Status = StatusSuspended

	tests := []struct {
		name string
		dir  Directory
	}{
		{name: "no principal", dir: fakeDirectory{}},
		{name: "suspended user", dir: directoryWith(suspended, routing.DomainActive)},
		{name: "suspended domain", dir: directoryWith(activePrincipal(), routing.DomainSuspended)},
		{name: "missing domain", dir: fakeDirectory{principals: map[string]*Principal{"sub-1": activePrincipal()}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Authorize(context.Background(), tt.dir, "sub-1")

			if !errors.Is(err, ErrNotActive) || p != nil {
				t.Errorf("Authorize() = %v, %v; want nil, ErrNotActive", p, err)
			}
		})
	}
}

func TestAuthorize_ReturnsDirectoryErrors(t *testing.T) {
	boom := errors.New("throttled")

	p, err := Authorize(context.Background(), fakeDirectory{err: boom}, "sub-1")

	if !errors.Is(err, boom) || errors.Is(err, ErrNotActive) || p != nil {
		t.Errorf("Authorize() = %v, %v; want nil and the directory error", p, err)
	}
}
