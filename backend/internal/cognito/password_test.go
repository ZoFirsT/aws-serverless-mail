package cognito

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

const alice = "alice@example.com"

func TestTemporaryPassword_MeetsThePoolPolicyEveryTime(t *testing.T) {
	seen := map[string]bool{}
	for range 2000 {
		p, err := temporaryPassword()
		if err != nil {
			t.Fatalf("temporaryPassword: %v", err)
		}
		has := func(is func(rune) bool) bool { return strings.ContainsFunc(p, is) }
		if len(p) < 12 || !has(unicode.IsLower) || !has(unicode.IsUpper) || !has(unicode.IsDigit) {
			t.Fatal("a temporary password misses the pool's policy (12 characters, upper, lower, digit)")
		}
		if strings.ContainsAny(p, "0O1lI") {
			t.Fatal("a temporary password has characters that look alike")
		}
		if seen[p] {
			t.Fatal("a temporary password repeated")
		}
		seen[p] = true
	}
}

func TestResetPassword_SetsATemporaryPasswordAndReturnsIt(t *testing.T) {
	fake := &fakeCognito{}

	got, err := (&Logins{Client: fake, PoolID: "p1"}).ResetPassword(context.Background(), alice)

	if err != nil || len(fake.passwords) != 1 {
		t.Fatalf("ResetPassword error %v, %d passwords set", err, len(fake.passwords))
	}
	in := fake.passwords[0]
	if in.Permanent {
		t.Error("the password is permanent; the user must have to choose a new one")
	}
	if got == "" || got != aws.ToString(in.Password) || aws.ToString(in.UserPoolId) != "p1" || aws.ToString(in.Username) != alice {
		t.Error("ResetPassword must return the password it set for that user")
	}
}

func TestResetTotp_RemovesTheAuthenticator(t *testing.T) {
	fake := &fakeCognito{}

	err := (&Logins{Client: fake, PoolID: "p1"}).ResetTotp(context.Background(), alice)

	if err != nil || len(fake.tokensGone) != 1 || fake.tokensGone[0] != "p1/"+alice {
		t.Errorf("ResetTotp = %v, removed for %v", err, fake.tokensGone)
	}
}

func TestResetTotp_AUserWithNoAuthenticatorIsAlreadyReset(t *testing.T) {
	fake := &fakeCognito{tokenErr: &types.ResourceNotFoundException{Message: aws.String("no token")}}

	if err := (&Logins{Client: fake, PoolID: "p1"}).ResetTotp(context.Background(), alice); err != nil {
		t.Errorf("ResetTotp = %v, want nil", err)
	}
}

func TestResets_ReportFailures(t *testing.T) {
	tests := map[string]*fakeCognito{
		"pool lookup fails": {listErr: errors.New("throttled")},
		"Cognito refuses":   {pools: []types.UserPoolDescriptionType{pool(testPool, "p1")}, setErr: errors.New("denied"), tokenErr: errors.New("denied")},
	}
	for name, fake := range tests {
		t.Run(name, func(t *testing.T) {
			logins := &Logins{Client: fake, PoolName: testPool}

			password, err := logins.ResetPassword(context.Background(), alice)

			if err == nil || password != "" {
				t.Errorf("ResetPassword error = %v; want an error and no password", err)
			}
			if err := logins.ResetTotp(context.Background(), alice); err == nil {
				t.Error("ResetTotp succeeded, want an error")
			}
		})
	}
}
