// Package cognito manages the sign-ins (Cognito users) of mailboxes: mailctl
// and the admin API create them, and the admin API resets them and signs them out.
package cognito

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

// listPageSize is the ListUserPools maximum.
const listPageSize = 60

// API is the part of the Cognito user pools client this package uses.
type API interface {
	AdminDeleteUser(ctx context.Context, in *cip.AdminDeleteUserInput, opts ...func(*cip.Options)) (*cip.AdminDeleteUserOutput, error)
	AdminUserGlobalSignOut(ctx context.Context, in *cip.AdminUserGlobalSignOutInput, opts ...func(*cip.Options)) (*cip.AdminUserGlobalSignOutOutput, error)
	ListUserPools(ctx context.Context, in *cip.ListUserPoolsInput, opts ...func(*cip.Options)) (*cip.ListUserPoolsOutput, error)
	AdminCreateUser(ctx context.Context, in *cip.AdminCreateUserInput, opts ...func(*cip.Options)) (*cip.AdminCreateUserOutput, error)
	AdminGetUser(ctx context.Context, in *cip.AdminGetUserInput, opts ...func(*cip.Options)) (*cip.AdminGetUserOutput, error)
	AdminSetUserPassword(ctx context.Context, in *cip.AdminSetUserPasswordInput, opts ...func(*cip.Options)) (*cip.AdminSetUserPasswordOutput, error)
	AdminDeleteSoftwareToken(ctx context.Context, in *cip.AdminDeleteSoftwareTokenInput, opts ...func(*cip.Options)) (*cip.AdminDeleteSoftwareTokenOutput, error)
}

// Login is a Cognito user; Created is false when it existed already.
// TemporaryPassword is set only for a created one. It is for the admin to pass
// on, once: never log a Login.
type Login struct {
	Sub               string
	Created           bool
	TemporaryPassword string
}

// Logins creates sign-ins in the project's user pool. PoolID, when set
// (USER_POOL_ID), skips the lookup by PoolName.
type Logins struct {
	Client   API
	PoolName string
	PoolID   string
}

// CreateLogin creates the Cognito user for a mailbox, with a temporary password
// the user replaces at the first sign-in. Cognito sends no invitation: it would
// go to the new mailbox itself, which nobody can open yet. If the user exists
// (a retried invite), it returns that user's sub instead, and no password.
func (c *Logins) CreateLogin(ctx context.Context, email, domain string) (Login, error) {
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return Login{}, err
	}
	password, err := temporaryPassword()
	if err != nil {
		return Login{}, err
	}
	out, err := c.Client.AdminCreateUser(ctx, &cip.AdminCreateUserInput{
		UserPoolId:        aws.String(poolID),
		Username:          aws.String(email),
		TemporaryPassword: aws.String(password),
		MessageAction:     types.MessageActionTypeSuppress,
		UserAttributes: []types.AttributeType{
			{Name: aws.String("email"), Value: aws.String(email)},
			{Name: aws.String("email_verified"), Value: aws.String("true")},
			{Name: aws.String("custom:domain"), Value: aws.String(domain)},
		},
	})
	var exists *types.UsernameExistsException
	if errors.As(err, &exists) {
		return c.existingLogin(ctx, poolID, email, domain)
	}
	if err != nil {
		return Login{}, fmt.Errorf("cognito: create user: %w", err)
	}
	if out.User == nil {
		return Login{}, errors.New("cognito: create user returned no user")
	}
	sub, err := subOf(out.User.Attributes)
	if err != nil {
		return Login{}, err
	}
	return Login{Sub: sub, Created: true, TemporaryPassword: password}, nil
}

// existingLogin reuses a Cognito user only if it belongs to the same domain:
// custom:domain is immutable, and the sign-in guard denies a mismatch.
func (c *Logins) existingLogin(ctx context.Context, poolID, email, domain string) (Login, error) {
	out, err := c.Client.AdminGetUser(ctx, &cip.AdminGetUserInput{UserPoolId: aws.String(poolID), Username: aws.String(email)})
	if err != nil {
		return Login{}, fmt.Errorf("cognito: get existing user: %w", err)
	}
	if got := attributeOf(out.UserAttributes, "custom:domain"); got != domain {
		return Login{}, errors.New("cognito: the existing user has another custom:domain; delete that Cognito user and invite again")
	}
	sub, err := subOf(out.UserAttributes)
	if err != nil {
		return Login{}, err
	}
	return Login{Sub: sub}, nil
}

// DeleteLogin deletes the Cognito user of a deleted mailbox, with its password,
// its authenticator and its sessions. It takes the sub, which Cognito accepts as
// the username of a local user: the email may be a new mailbox's by now. A user
// that is no longer there is a success.
func (c *Logins) DeleteLogin(ctx context.Context, sub string) error {
	if sub == "" {
		return errors.New("cognito: delete a sign-in: no sub")
	}
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return err
	}
	_, err = c.Client.AdminDeleteUser(ctx, &cip.AdminDeleteUserInput{UserPoolId: aws.String(poolID), Username: aws.String(sub)})
	var gone *types.UserNotFoundException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("cognito: delete a sign-in: %w", err)
	}
	return nil
}

// SignOut ends every session of a mailbox's Cognito user: its refresh tokens
// stop working. An access token already issued stays valid until it expires
// (15 minutes); the API refuses a suspended principal on writes at once and on
// reads within its principal cache (60 seconds). A user that no longer exists
// has no session, so that is a success.
func (c *Logins) SignOut(ctx context.Context, email string) error {
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return err
	}
	_, err = c.Client.AdminUserGlobalSignOut(ctx, &cip.AdminUserGlobalSignOutInput{UserPoolId: aws.String(poolID), Username: aws.String(email)})
	var gone *types.UserNotFoundException
	if errors.As(err, &gone) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cognito: sign out: %w", err)
	}
	return nil
}

// userPoolID finds the pool by name; the pool ID is not known before deploy.
func (c *Logins) userPoolID(ctx context.Context) (string, error) {
	if c.PoolID != "" {
		return c.PoolID, nil
	}
	var ids []string
	pages := cip.NewListUserPoolsPaginator(c.Client, &cip.ListUserPoolsInput{MaxResults: aws.Int32(listPageSize)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return "", fmt.Errorf("cognito: list user pools: %w", err)
		}
		for _, p := range page.UserPools {
			if aws.ToString(p.Name) == c.PoolName {
				ids = append(ids, aws.ToString(p.Id))
			}
		}
	}
	switch len(ids) {
	case 1:
		return ids[0], nil
	case 0:
		return "", fmt.Errorf("cognito: user pool %s not found; deploy the MailAuth stack or set USER_POOL_ID", c.PoolName)
	default:
		return "", fmt.Errorf("cognito: %d user pools are named %s; set USER_POOL_ID", len(ids), c.PoolName)
	}
}

func subOf(attrs []types.AttributeType) (string, error) {
	if sub := attributeOf(attrs, "sub"); sub != "" {
		return sub, nil
	}
	return "", errors.New("cognito: user has no sub attribute")
}

// attributeOf returns the value of a user attribute, or "".
func attributeOf(attrs []types.AttributeType, name string) string {
	for _, a := range attrs {
		if aws.ToString(a.Name) == name {
			return aws.ToString(a.Value)
		}
	}
	return ""
}
