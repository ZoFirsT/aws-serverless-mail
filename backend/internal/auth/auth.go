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

// Validate checks the fields a stored principal must have.
func (p Principal) Validate() error {
	_, domain, _ := strings.Cut(p.Email, "@")
	switch {
	case !isKeyPart(p.Sub):
		return fmt.Errorf("%w: sub %q", ErrInvalidPrincipal, p.Sub)
	case !isKeyPart(p.UserID):
		return fmt.Errorf("%w: user ID %q", ErrInvalidPrincipal, p.UserID)
	case p.Domain == "" || domain != p.Domain:
		return fmt.Errorf("%w: email is not on domain %q", ErrInvalidPrincipal, p.Domain)
	case !p.Role.valid():
		return fmt.Errorf("%w: role %q", ErrInvalidPrincipal, p.Role)
	case p.Status != StatusActive && p.Status != StatusSuspended:
		return fmt.Errorf("%w: status %q", ErrInvalidPrincipal, p.Status)
	}
	return nil
}

// ParseRole reads a role case-insensitively; '-' may stand for '_'.
func ParseRole(s string) (Role, error) {
	r := Role(strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(s)), "-", "_"))
	if !r.valid() {
		return "", fmt.Errorf("auth: unknown role %q (want USER, DOMAIN_ADMIN or SUPER_ADMIN)", s)
	}
	return r, nil
}

func (r Role) valid() bool {
	return r == RoleSuperAdmin || r == RoleDomainAdmin || r == RoleUser
}

// Directory looks up principals and domains. Missing entries return nil, nil.
type Directory interface {
	GetPrincipal(ctx context.Context, sub string) (*Principal, error)
	GetDomain(ctx context.Context, name string) (*routing.Domain, error)
}

// CheckSignIn returns ErrNotActive unless the Cognito user sub belongs to an
// active principal on a domain that is not suspended. domainAttr is the
// user's custom:domain attribute; it must match the principal. Directory
// errors are returned as they are, so the caller fails closed.
func CheckSignIn(ctx context.Context, dir Directory, sub, domainAttr string) error {
	p, err := dir.GetPrincipal(ctx, sub)
	if err != nil {
		return fmt.Errorf("auth: load principal: %w", err)
	}
	if p == nil {
		return fmt.Errorf("%w: no principal", ErrNotActive)
	}
	if p.Status != StatusActive {
		return fmt.Errorf("%w: user status %q", ErrNotActive, p.Status)
	}
	if p.Domain != domainAttr {
		return fmt.Errorf("%w: custom:domain does not match the principal", ErrNotActive)
	}
	domain, err := dir.GetDomain(ctx, p.Domain)
	if err != nil {
		return fmt.Errorf("auth: load domain: %w", err)
	}
	if domain == nil {
		return fmt.Errorf("%w: domain not found", ErrNotActive)
	}
	if domain.Status == routing.DomainSuspended {
		return fmt.Errorf("%w: domain suspended", ErrNotActive)
	}
	return nil
}

// isKeyPart reports whether s can be part of a table key.
func isKeyPart(s string) bool {
	return s != "" && !strings.Contains(s, "#")
}
