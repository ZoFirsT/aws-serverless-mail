package cognito

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
)

const testPool = "aws-serverless-mail-users"

// fakeCognito serves user pools in pages of one and records AdminCreateUser.
type fakeCognito struct {
	pools      []types.UserPoolDescriptionType
	listErr    error
	listCalls  int
	createErr  error
	created    []*cip.AdminCreateUserInput
	subs       map[string]string // username -> sub of users that already exist
	domains    map[string]string // username -> custom:domain of those users
	noSub      bool              // the created user comes back without a sub
	signedOut  []string
	signOutErr error
	passwords  []*cip.AdminSetUserPasswordInput
	setErr     error
	tokensGone []string // pool/username whose authenticator was removed
	tokenErr   error
	deleted    []string // pool/username
	deleteErr  error
}

func (f *fakeCognito) AdminDeleteUser(_ context.Context, in *cip.AdminDeleteUserInput, _ ...func(*cip.Options)) (*cip.AdminDeleteUserOutput, error) {
	if f.deleteErr != nil {
		return nil, f.deleteErr
	}
	f.deleted = append(f.deleted, aws.ToString(in.UserPoolId)+"/"+aws.ToString(in.Username))
	return &cip.AdminDeleteUserOutput{}, nil
}

func (f *fakeCognito) AdminUserGlobalSignOut(_ context.Context, in *cip.AdminUserGlobalSignOutInput, _ ...func(*cip.Options)) (*cip.AdminUserGlobalSignOutOutput, error) {
	if f.signOutErr != nil {
		return nil, f.signOutErr
	}
	f.signedOut = append(f.signedOut, aws.ToString(in.UserPoolId)+"/"+aws.ToString(in.Username))
	return &cip.AdminUserGlobalSignOutOutput{}, nil
}

func (f *fakeCognito) AdminSetUserPassword(_ context.Context, in *cip.AdminSetUserPasswordInput, _ ...func(*cip.Options)) (*cip.AdminSetUserPasswordOutput, error) {
	if f.setErr != nil {
		return nil, f.setErr
	}
	f.passwords = append(f.passwords, in)
	return &cip.AdminSetUserPasswordOutput{}, nil
}

func (f *fakeCognito) AdminDeleteSoftwareToken(_ context.Context, in *cip.AdminDeleteSoftwareTokenInput, _ ...func(*cip.Options)) (*cip.AdminDeleteSoftwareTokenOutput, error) {
	if f.tokenErr != nil {
		return nil, f.tokenErr
	}
	f.tokensGone = append(f.tokensGone, aws.ToString(in.UserPoolId)+"/"+aws.ToString(in.Username))
	return &cip.AdminDeleteSoftwareTokenOutput{}, nil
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
	fake := &fakeCognito{pools: []types.UserPoolDescriptionType{pool("other-app", "p0"), pool(testPool, "p1")}}
	logins := &Logins{Client: fake, PoolName: testPool}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err != nil {
		t.Fatalf("CreateLogin: %v", err)
	}
	in := fake.created[0]
	if got.Sub != "new-sub" || !got.Created || got.TemporaryPassword == "" || got.TemporaryPassword != aws.ToString(in.TemporaryPassword) {
		t.Error("CreateLogin must return the new sub and the temporary password it gave Cognito")
	}
	want := map[string]string{"email": "alice@example.com", "email_verified": "true", "custom:domain": "example.com"}
	if aws.ToString(in.UserPoolId) != "p1" || aws.ToString(in.Username) != "alice@example.com" {
		t.Errorf("AdminCreateUser pool=%s username=%s", aws.ToString(in.UserPoolId), aws.ToString(in.Username))
	}
	if got := attributes(in); len(got) != len(want) || got["custom:domain"] != want["custom:domain"] || got["email_verified"] != "true" {
		t.Errorf("attributes = %v, want %v", got, want)
	}
	// An invitation would go to the new mailbox, which nobody can open yet.
	if in.MessageAction != types.MessageActionTypeSuppress || len(in.DesiredDeliveryMediums) != 0 {
		t.Errorf("message action %q to %v, want no invitation email", in.MessageAction, in.DesiredDeliveryMediums)
	}
}

func TestCreateLogin_LinksAnExistingUser(t *testing.T) {
	fake := &fakeCognito{
		subs:    map[string]string{"alice@example.com": "old-sub"},
		domains: map[string]string{"alice@example.com": "example.com"},
	}
	logins := &Logins{Client: fake, PoolName: testPool, PoolID: "p1"}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err != nil || got != (Login{Sub: "old-sub"}) {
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
		{name: "two pools with the name", fake: &fakeCognito{pools: []types.UserPoolDescriptionType{pool(testPool, "p1"), pool(testPool, "p2")}}, wantMsg: "2 user pools"},
		{name: "listing fails", fake: &fakeCognito{listErr: errors.New("denied")}, wantMsg: "denied"},
		{name: "create fails", fake: &fakeCognito{pools: []types.UserPoolDescriptionType{pool(testPool, "p1")}, createErr: errors.New("throttled")}, wantMsg: "throttled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logins := &Logins{Client: tt.fake, PoolName: testPool}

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
			logins := &Logins{Client: fake, PoolName: testPool, PoolID: "p1"}

			got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

			if err == nil || !strings.Contains(err.Error(), "custom:domain") || got != (Login{}) {
				t.Errorf("CreateLogin = %+v, %v; want a custom:domain error and no login", got, err)
			}
		})
	}
}

func TestCreateLogin_ReturnsNoLoginWithoutASub(t *testing.T) {
	logins := &Logins{Client: &fakeCognito{noSub: true}, PoolName: testPool, PoolID: "p1"}

	got, err := logins.CreateLogin(context.Background(), "alice@example.com", "example.com")

	if err == nil || got != (Login{}) {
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

func TestSignOut_EndsTheUsersSessions(t *testing.T) {
	fake := &fakeCognito{}
	logins := &Logins{Client: fake, PoolName: testPool, PoolID: "p1"}

	err := logins.SignOut(context.Background(), "alice@example.com")

	if err != nil || len(fake.signedOut) != 1 || fake.signedOut[0] != "p1/alice@example.com" {
		t.Errorf("SignOut = %v, signed out %v", err, fake.signedOut)
	}
}

func TestSignOut_ADeletedUserHasNoSessionToEnd(t *testing.T) {
	fake := &fakeCognito{signOutErr: &types.UserNotFoundException{Message: aws.String("gone")}}

	if err := (&Logins{Client: fake, PoolID: "p1"}).SignOut(context.Background(), "alice@example.com"); err != nil {
		t.Errorf("SignOut of a deleted user = %v, want nil", err)
	}
}

func TestSignOut_Errors(t *testing.T) {
	tests := map[string]*fakeCognito{
		"pool lookup fails": {listErr: errors.New("throttled")},
		"sign-out fails":    {pools: []types.UserPoolDescriptionType{{Name: aws.String(testPool), Id: aws.String("p1")}}, signOutErr: errors.New("denied")},
	}
	for name, fake := range tests {
		t.Run(name, func(t *testing.T) {
			if err := (&Logins{Client: fake, PoolName: testPool}).SignOut(context.Background(), "alice@example.com"); err == nil {
				t.Error("SignOut succeeded, want an error")
			}
		})
	}
}

func TestDeleteLogin_DeletesTheUserBySub(t *testing.T) {
	fake := &fakeCognito{}

	err := (&Logins{Client: fake, PoolID: "p1"}).DeleteLogin(context.Background(), "sub-1")

	if err != nil || len(fake.deleted) != 1 || fake.deleted[0] != "p1/sub-1" {
		t.Errorf("DeleteLogin = %v; deleted %v", err, fake.deleted)
	}
}

func TestDeleteLogin_AUserThatIsNotThereIsNoError(t *testing.T) {
	fake := &fakeCognito{deleteErr: &types.UserNotFoundException{Message: aws.String("gone")}}

	if err := (&Logins{Client: fake, PoolID: "p1"}).DeleteLogin(context.Background(), "sub-1"); err != nil {
		t.Errorf("DeleteLogin = %v, want nil", err)
	}
}

func TestDeleteLogin_Errors(t *testing.T) {
	pools := []types.UserPoolDescriptionType{{Name: aws.String(testPool), Id: aws.String("p1")}}
	tests := map[string]struct {
		fake *fakeCognito
		sub  string
	}{
		"no sub":            {&fakeCognito{pools: pools}, ""},
		"pool lookup fails": {&fakeCognito{listErr: errors.New("throttled")}, "sub-1"},
		"deletion fails":    {&fakeCognito{pools: pools, deleteErr: errors.New("denied")}, "sub-1"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			if err := (&Logins{Client: tc.fake, PoolName: testPool}).DeleteLogin(context.Background(), tc.sub); err == nil {
				t.Error("DeleteLogin succeeded, want an error")
			}
		})
	}
}
