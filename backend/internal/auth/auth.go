// Package auth holds who a signed-in person is (the principal) and the rules
// that decide whether they may sign in (architecture section 7, ADR-007).
// Cognito proves the password and MFA; the mail table holds the role and the
// status, so a suspension takes effect without changing Cognito.
package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
)

// Role is what a principal may administer.
type Role string

// Roles, from the widest to the narrowest.
const (
	RoleSuperAdmin  Role = "SUPER_ADMIN"
	RoleDomainAdmin Role = "DOMAIN_ADMIN"
	RoleUser        Role = "USER"
)

// Status tells whether a principal may sign in.
type Status string

// Principal statuses.
const (
	StatusActive    Status = "ACTIVE"
	StatusSuspended Status = "SUSPENDED"
)

var (
	// ErrNotActive denies a sign-in. Its text reaches the client, so it says
	// nothing about why.
	ErrNotActive = errors.New("account is not active")
	// ErrInvalidPrincipal rejects a principal with missing or malformed fields.
	ErrInvalidPrincipal = errors.New("auth: invalid principal")
)

// Principal links a Cognito user (Sub) to a mailbox owner (UserID).
type Principal struct {
	Sub    string
	UserID string
	Email  string
	Domain string
	Role   Role
	Status Status
}

// Link asks for a Cognito user to be tied to a mailbox. It has no status, so
// linking can never lift a suspension.
type Link struct {
	Sub    string
	UserID string
	Email  string // the mailbox's address, lowercase
	Domain string
	Role   Role // empty keeps the stored role; a new principal is a USER
}

// Validate checks the fields of a link before it is stored.
func (l Link) Validate() error {
	local, domain, _ := strings.Cut(l.Email, "@")
	switch {
	case !isKeyPart(l.Sub):
		return fmt.Errorf("%w: sub %q", ErrInvalidPrincipal, l.Sub)
	case !isKeyPart(l.UserID):
		return fmt.Errorf("%w: user ID %q", ErrInvalidPrincipal, l.UserID)
	case l.Email != strings.ToLower(strings.TrimSpace(l.Email)):
		return fmt.Errorf("%w: email is not lowercase and trimmed", ErrInvalidPrincipal)
	case local == "" || l.Domain == "" || domain != l.Domain || strings.Contains(domain, "@"):
		return fmt.Errorf("%w: email is not on domain %q", ErrInvalidPrincipal, l.Domain)
	case l.Role != "" && !l.Role.Valid():
		return fmt.Errorf("%w: role %q", ErrInvalidPrincipal, l.Role)
	}
	return nil
}

// ParseRole reads a role case-insensitively; '-' may stand for '_'.
func ParseRole(s string) (Role, error) {
	r := Role(strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(s)), "-", "_"))
	if !r.Valid() {
		return "", fmt.Errorf("auth: unknown role %q (want USER, DOMAIN_ADMIN or SUPER_ADMIN)", s)
	}
	return r, nil
}

// Valid reports whether r is one of the three roles.
func (r Role) Valid() bool {
	return r == RoleSuperAdmin || r == RoleDomainAdmin || r == RoleUser
}

// Directory looks up principals and domains. Missing entries return nil, nil.
type Directory interface {
	GetPrincipal(ctx context.Context, sub string) (*Principal, error)
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)
}

// domainAllowsSignIn is an allow-list, so a status added later denies until it
// is listed here. Domain admins sign in during onboarding, before ACTIVE.
func domainAllowsSignIn(s routing.DomainStatus) bool {
	switch s {
	case routing.DomainPendingDNS, routing.DomainVerifying, routing.DomainActive, routing.DomainFailed:
		return true
	default:
		return false
	}
}

// CheckSignIn returns ErrNotActive unless Authorize allows the Cognito user
// sub and domainAttr, the user's custom:domain attribute, matches the
// principal. Directory errors are returned as they are, so the caller fails
// closed.
func CheckSignIn(ctx context.Context, dir Directory, sub, domainAttr string) error {
	p, err := Authorize(ctx, dir, sub)
	if err != nil {
		return err
	}
	if p.Domain != domainAttr {
		return fmt.Errorf("%w: custom:domain does not match the principal", ErrNotActive)
	}
	return nil
}

// Authorize returns the principal of a Cognito user sub if it is active on a
// domain whose status allows sign-in, and ErrNotActive otherwise. The sign-in
// guard and the API share these rules. Directory errors are returned as they
// are, so the caller fails closed.
func Authorize(ctx context.Context, dir Directory, sub string) (*Principal, error) {
	p, err := dir.GetPrincipal(ctx, sub)
	if err != nil {
		return nil, fmt.Errorf("auth: load principal: %w", err)
	}
	if p == nil {
		return nil, fmt.Errorf("%w: no principal", ErrNotActive)
	}
	if p.Status != StatusActive {
		return nil, fmt.Errorf("%w: user status %q", ErrNotActive, p.Status)
	}
	domain, err := dir.GetDomain(ctx, p.Domain)
	if err != nil {
		return nil, fmt.Errorf("auth: load domain: %w", err)
	}
	if domain == nil {
		return nil, fmt.Errorf("%w: domain not found", ErrNotActive)
	}
	if !domainAllowsSignIn(domain.Status) {
		return nil, fmt.Errorf("%w: domain status %q", ErrNotActive, domain.Status)
	}
	return p, nil
}

// isKeyPart reports whether s can be part of a table key.
func isKeyPart(s string) bool {
	return s != "" && !strings.Contains(s, "#")
}
