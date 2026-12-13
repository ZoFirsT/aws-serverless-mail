package main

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

// cognitoAPI is the part of the Cognito user pools client mailctl uses.
type cognitoAPI interface {
	ListUserPools(ctx context.Context, in *cip.ListUserPoolsInput, opts ...func(*cip.Options)) (*cip.ListUserPoolsOutput, error)
	AdminCreateUser(ctx context.Context, in *cip.AdminCreateUserInput, opts ...func(*cip.Options)) (*cip.AdminCreateUserOutput, error)
	AdminGetUser(ctx context.Context, in *cip.AdminGetUserInput, opts ...func(*cip.Options)) (*cip.AdminGetUserOutput, error)
}

// login is a Cognito user; Created is false when it existed already.
type login struct {
	Sub     string
	Created bool
}

// cognitoLogins creates sign-ins in the project's user pool. poolID, when
// set (USER_POOL_ID), skips the lookup by poolName.
type cognitoLogins struct {
	client   cognitoAPI
	poolName string
	poolID   string
}

// CreateLogin creates the Cognito user for a mailbox; Cognito emails the
// invitation with a temporary password. If the user exists (a retried
// invite), it returns that user's sub instead.
func (c *cognitoLogins) CreateLogin(ctx context.Context, email, domain string) (login, error) {
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return login{}, err
	}
	out, err := c.client.AdminCreateUser(ctx, &cip.AdminCreateUserInput{
		UserPoolId: aws.String(poolID),
		Username:   aws.String(email),
		UserAttributes: []types.AttributeType{
			{Name: aws.String("email"), Value: aws.String(email)},
			{Name: aws.String("email_verified"), Value: aws.String("true")},
			{Name: aws.String("custom:domain"), Value: aws.String(domain)},
		},
		DesiredDeliveryMediums: []types.DeliveryMediumType{types.DeliveryMediumTypeEmail},
	})
	var exists *types.UsernameExistsException
	if errors.As(err, &exists) {
		return c.existingLogin(ctx, poolID, email, domain)
	}
	if err != nil {
		return login{}, fmt.Errorf("cognito: create user: %w", err)
	}
	if out.User == nil {
		return login{}, errors.New("cognito: create user returned no user")
	}
	sub, err := subOf(out.User.Attributes)
	if err != nil {
		return login{}, err
	}
	return login{Sub: sub, Created: true}, nil
}

// existingLogin reuses a Cognito user only if it belongs to the same domain:
// custom:domain is immutable, and the sign-in guard denies a mismatch.
func (c *cognitoLogins) existingLogin(ctx context.Context, poolID, email, domain string) (login, error) {
	out, err := c.client.AdminGetUser(ctx, &cip.AdminGetUserInput{UserPoolId: aws.String(poolID), Username: aws.String(email)})
	if err != nil {
		return login{}, fmt.Errorf("cognito: get existing user: %w", err)
	}
	if got := attributeOf(out.UserAttributes, "custom:domain"); got != domain {
		return login{}, fmt.Errorf("cognito: the existing user has custom:domain %q, want %q; delete that Cognito user and invite again", got, domain)
	}
	sub, err := subOf(out.UserAttributes)
	if err != nil {
		return login{}, err
	}
	return login{Sub: sub}, nil
}

// userPoolID finds the pool by name; the pool ID is not known before deploy.
func (c *cognitoLogins) userPoolID(ctx context.Context) (string, error) {
	if c.poolID != "" {
		return c.poolID, nil
	}
	var ids []string
	pages := cip.NewListUserPoolsPaginator(c.client, &cip.ListUserPoolsInput{MaxResults: aws.Int32(listPageSize)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return "", fmt.Errorf("cognito: list user pools: %w", err)
		}
		for _, p := range page.UserPools {
			if aws.ToString(p.Name) == c.poolName {
				ids = append(ids, aws.ToString(p.Id))
			}
		}
	}
	switch len(ids) {
	case 1:
		return ids[0], nil
	case 0:
		return "", fmt.Errorf("cognito: user pool %s not found; deploy the MailAuth stack or set USER_POOL_ID", c.poolName)
	default:
		return "", fmt.Errorf("cognito: %d user pools are named %s; set USER_POOL_ID", len(ids), c.poolName)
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
