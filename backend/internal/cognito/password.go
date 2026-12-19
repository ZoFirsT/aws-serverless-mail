package cognito

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

// Letters and digits that cannot be mistaken for each other (no 0 O 1 l I),
// because people read temporary passwords to each other.
const (
	lowers = "abcdefghijkmnopqrstuvwxyz"
	uppers = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	digits = "23456789"
)

// A temporary password is four groups of four characters: about 92 bits.
const (
	passwordGroups    = 4
	passwordGroupSize = 4
)

// temporaryPassword makes a random password that meets the pool's policy
// (infra/lib/auth-stack.ts): 12 characters with upper, lower and a digit.
func temporaryPassword() (string, error) {
	for {
		groups := make([]string, passwordGroups)
		for i := range groups {
			group, err := randomString(lowers+uppers+digits, passwordGroupSize)
			if err != nil {
				return "", err
			}
			groups[i] = group
		}
		// Drawing again keeps every allowed password equally likely.
		p := strings.Join(groups, "-")
		if strings.ContainsAny(p, lowers) && strings.ContainsAny(p, uppers) && strings.ContainsAny(p, digits) {
			return p, nil
		}
	}
}

func randomString(alphabet string, n int) (string, error) {
	out := make([]byte, n)
	for i := range out {
		k, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", fmt.Errorf("cognito: random password: %w", err)
		}
		out[i] = alphabet[k.Int64()]
	}
	return string(out), nil
}

// ResetPassword gives a mailbox's Cognito user a new temporary password, which
// the user must replace at the next sign-in, and returns it. It does not end
// sessions; SignOut does.
func (c *Logins) ResetPassword(ctx context.Context, email string) (string, error) {
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return "", err
	}
	password, err := temporaryPassword()
	if err != nil {
		return "", err
	}
	_, err = c.Client.AdminSetUserPassword(ctx, &cip.AdminSetUserPasswordInput{
		UserPoolId: aws.String(poolID), Username: aws.String(email), Password: aws.String(password), Permanent: false,
	})
	if err != nil {
		return "", fmt.Errorf("cognito: set a temporary password: %w", err)
	}
	return password, nil
}

// ResetTotp removes the authenticator app of a mailbox's Cognito user. The pool
// requires MFA, so Cognito asks the user to set one up at the next sign-in. A
// user with none is already in that state.
func (c *Logins) ResetTotp(ctx context.Context, email string) error {
	poolID, err := c.userPoolID(ctx)
	if err != nil {
		return err
	}
	_, err = c.Client.AdminDeleteSoftwareToken(ctx, &cip.AdminDeleteSoftwareTokenInput{UserPoolId: aws.String(poolID), Username: aws.String(email)})
	var none *types.ResourceNotFoundException
	if err != nil && !errors.As(err, &none) {
		return fmt.Errorf("cognito: remove the authenticator: %w", err)
	}
	return nil
}
