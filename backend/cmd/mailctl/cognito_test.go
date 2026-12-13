package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

// fakeCognito serves user pools in pages of one and records AdminCreateUser.
type fakeCognito struct {
	pools     []types.UserPoolDescriptionType
	listErr   error
	listCalls int
	createErr error
	created   []*cip.AdminCreateUserInput
	subs      map[string]string // username -> sub of users that already exist
	domains   map[string]string // username -> custom:domain of those users
	noSub     bool              // the created user comes back without a sub
}

func (f *fakeCognito) ListUserPools(_ context.Context, in *cip.ListUserPoolsInput, _ ...func(*cip.Options)) (*cip.ListUserPoolsOutput, error) {
	f.listCalls++
	if f.listErr != nil {
		return nil, f.listErr
	}
	i := 0
	if in.NextToken != nil {
		i = len(aws.ToString(in.NextToken))
	}
	out := &cip.ListUserPoolsOutput{}
	if i < len(f.pools) {
		out.UserPools = f.pools[i : i+1]
	}
	if i+1 < len(f.pools) {
		out.NextToken = aws.String(strings.Repeat("n", i+1))
	}
	return out, nil
}

func (f *fakeCognito) AdminCreateUser(_ context.Context, in *cip.AdminCreateUserInput, _ ...func(*cip.Options)) (*cip.AdminCreateUserOutput, error) {
	f.created = append(f.created, in)
	if f.createErr != nil {
		return nil, f.createErr
	}
	if _, ok := f.subs[aws.ToString(in.Username)]; ok {
		return nil, &types.UsernameExistsException{Message: aws.String("exists")}
	}
	attrs := []types.AttributeType{{Name: aws.String("email"), Value: in.Username}}
	if !f.noSub {
		attrs = append(attrs, types.AttributeType{Name: aws.String("sub"), Value: aws.String("new-sub")})
	}
	return &cip.AdminCreateUserOutput{User: &types.UserType{Attributes: attrs}}, nil
}

func (f *fakeCognito) AdminGetUser(_ context.Context, in *cip.AdminGetUserInput, _ ...func(*cip.Options)) (*cip.AdminGetUserOutput, error) {
	sub, ok := f.subs[aws.ToString(in.Username)]
	if !ok {
		return nil, &types.UserNotFoundException{Message: aws.String("no user")}
	}
	attrs := []types.AttributeType{{Name: aws.String("sub"), Value: aws.String(sub)}}
	if domain := f.domains[aws.ToString(in.Username)]; domain != "" {
		attrs = append(attrs, types.AttributeType{Name: aws.String("custom:domain"), Value: aws.String(domain)})
	}
	return &cip.AdminGetUserOutput{UserAttributes: attrs}, nil
}

func pool(name, id string) types.UserPoolDescriptionType {
	return types.UserPoolDescriptionType{Name: aws.String(name), Id: aws.String(id)}
}

func attributes(in *cip.AdminCreateUserInput) map[string]string {
	out := map[string]string{}
	for _, a := range in.UserAttributes {
		out[aws.ToString(a.Name)] = aws.ToString(a.Value)
	}
	return out
}

func TestCreateLogin_FindsThePoolByNameAndCreatesTheUser(t *testing.T) {
	fake := &fakeCognito{pools: []types.UserPoolDescriptionType{pool("other-app", "p0"), pool(defaultUserPool, "p1")}}
	logins := &cognitoLogins{client: fake, poolName: defaultUserPool}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err != nil {
		t.Fatalf("CreateLogin: %v", err)
	}
	if got != (login{Sub: "new-sub", Created: true}) {
		t.Errorf("CreateLogin = %+v", got)
	}
	in := fake.created[0]
	want := map[string]string{"email": "alice@example.com", "email_verified": "true", "custom:domain": "example.com"}
	if aws.ToString(in.UserPoolId) != "p1" || aws.ToString(in.Username) != "alice@example.com" {
		t.Errorf("AdminCreateUser pool=%s username=%s", aws.ToString(in.UserPoolId), aws.ToString(in.Username))
	}
	if got := attributes(in); len(got) != len(want) || got["custom:domain"] != want["custom:domain"] || got["email_verified"] != "true" {
		t.Errorf("attributes = %v, want %v", got, want)
	}
	if len(in.DesiredDeliveryMediums) != 1 || in.DesiredDeliveryMediums[0] != types.DeliveryMediumTypeEmail {
		t.Errorf("invitation is not sent by email: %v", in.DesiredDeliveryMediums)
	}
}

func TestCreateLogin_LinksAnExistingUser(t *testing.T) {
	fake := &fakeCognito{
		subs:    map[string]string{"alice@example.com": "old-sub"},
		domains: map[string]string{"alice@example.com": "example.com"},
	}
	logins := &cognitoLogins{client: fake, poolName: defaultUserPool, poolID: "p1"}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err != nil || got != (login{Sub: "old-sub"}) {
		t.Errorf("CreateLogin = %+v, %v; want the existing sub, not created", got, err)
	}
	if fake.listCalls != 0 {
		t.Errorf("USER_POOL_ID set, but ListUserPools was called %d times", fake.listCalls)
	}
}

func TestCreateLogin_Errors(t *testing.T) {
	tests := []struct {
		name    string
		fake    *fakeCognito
		wantMsg string
	}{
		{name: "pool not deployed", fake: &fakeCognito{pools: []types.UserPoolDescriptionType{pool("other-app", "p0")}}, wantMsg: "USER_POOL_ID"},
		{name: "two pools with the name", fake: &fakeCognito{pools: []types.UserPoolDescriptionType{pool(defaultUserPool, "p1"), pool(defaultUserPool, "p2")}}, wantMsg: "2 user pools"},
		{name: "listing fails", fake: &fakeCognito{listErr: errors.New("denied")}, wantMsg: "denied"},
		{name: "create fails", fake: &fakeCognito{pools: []types.UserPoolDescriptionType{pool(defaultUserPool, "p1")}, createErr: errors.New("throttled")}, wantMsg: "throttled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logins := &cognitoLogins{client: tt.fake, poolName: defaultUserPool}

			_, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

			if err == nil || !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("CreateLogin error = %v, want one containing %q", err, tt.wantMsg)
			}
		})
	}
}

func TestCreateLogin_RejectsAnExistingUserOfAnotherDomain(t *testing.T) {
	for name, domain := range map[string]string{"another domain": "other.com", "no domain": ""} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeCognito{
				subs:    map[string]string{"alice@example.com": "old-sub"},
				domains: map[string]string{"alice@example.com": domain},
			}
			logins := &cognitoLogins{client: fake, poolName: defaultUserPool, poolID: "p1"}

			got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

			if err == nil || !strings.Contains(err.Error(), "custom:domain") || got != (login{}) {
				t.Errorf("CreateLogin = %+v, %v; want a custom:domain error and no login", got, err)
			}
		})
	}
}

func TestCreateLogin_ReturnsNoLoginWithoutASub(t *testing.T) {
	logins := &cognitoLogins{client: &fakeCognito{noSub: true}, poolName: defaultUserPool, poolID: "p1"}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err == nil || got != (login{}) {
		t.Errorf("CreateLogin = %+v, %v; want an error and no login", got, err)
	}
}

func TestSubOf(t *testing.T) {
	if _, err := subOf([]types.AttributeType{{Name: aws.String("email"), Value: aws.String("a@b.c")}}); err == nil {
		t.Error("subOf without a sub attribute returned nil error")
	}
	if sub, err := subOf([]types.AttributeType{{Name: aws.String("sub"), Value: aws.String("s1")}}); err != nil || sub != "s1" {
		t.Errorf("subOf = %q, %v", sub, err)
	}
}
