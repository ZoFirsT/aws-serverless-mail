// Package integration tests the API handlers against the real store on
// DynamoDB Local, wired as the Lambda functions wire them (cmd/*/main.go).
// Only the API Gateway JWT authorizer and the non-table services (S3, SES,
// Cognito) are stand-ins. Run it with:
//
//	make ddb-local
//	DYNAMODB_ENDPOINT=http://localhost:8000 go test ./internal/integration/
package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/cognito"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/storetest"
)

const (
	domainA  = "example.com"
	domainB  = "example.org"
	clientID = "test-client"
	issuer   = "https://cognito-idp.ap-southeast-1.amazonaws.com/ap-southeast-1_test"
)

// seeder is the operator: it seeds the table as mailctl would.
var seeder = store.Actor{UserID: "integration-seed"}

// person is a seeded mailbox with a linked sign-in.
type person struct {
	sub    string
	userID string
	email  string
}

// world is two hosted domains, each with an admin and a user, plus a super
// admin, and one Lambda handler per API function.
type world struct {
	db     *store.Store
	client *dynamodb.Client
	table  string

	super, adminA, alice, adminB, bob person

	reads, users, domains, mailbox http.Handler

	logins *recordingLogins
	blobs  *recordingBlobs
}

func newWorld(t *testing.T) *world {
	t.Helper()
	client, table := storetest.Table(t)
	w := &world{
		db: store.New(client, table), client: client, table: table,
		logins: &recordingLogins{}, blobs: &recordingBlobs{},
	}
	ctx := context.Background()
	for _, d := range []string{domainA, domainB} {
		err := w.db.CreateDomain(ctx, seeder, routing.Domain{Name: d, Status: routing.DomainActive, Type: routing.DomainPrimary})
		if err != nil {
			t.Fatalf("CreateDomain %s: %v", d, err)
		}
	}
	w.super = w.person(t, "root@"+domainA, auth.RoleSuperAdmin)
	w.adminA = w.person(t, "admin@"+domainA, auth.RoleDomainAdmin)
	w.alice = w.person(t, "alice@"+domainA, auth.RoleUser)
	w.adminB = w.person(t, "admin@"+domainB, auth.RoleDomainAdmin)
	w.bob = w.person(t, "bob@"+domainB, auth.RoleUser)
	w.wire()
	return w
}

func (w *world) person(t *testing.T, email string, role auth.Role) person {
	t.Helper()
	ctx := context.Background()
	u, err := w.db.CreateUser(ctx, seeder, store.NewUser{Email: email})
	if err != nil {
		t.Fatalf("CreateUser %s: %v", email, err)
	}
	p := person{sub: "sub-" + u.ID, userID: u.ID, email: email}
	domain := email[len(localPart(email))+1:]
	if err := w.db.LinkPrincipal(ctx, seeder, auth.Link{Sub: p.sub, UserID: u.ID, Email: email, Domain: domain, Role: role}); err != nil {
		t.Fatalf("LinkPrincipal %s: %v", email, err)
	}
	return p
}

func localPart(email string) string {
	for i := range email {
		if email[i] == '@' {
			return email[:i]
		}
	}
	return email
}

// wire builds each function's server as its cmd/*/main.go does, with the
// same table and stand-ins for S3 and Cognito.
func (w *world) wire() {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := func() api.Server {
		// A zero TTL reads every principal fresh, so a test sees its changes.
		return api.Server{Principals: api.NewPrincipalCache(w.db, 0), ClientID: clientID, Issuer: issuer, Log: quiet, Region: "ap-southeast-1"}
	}
	reads := base()
	reads.Mailbox, reads.Search, reads.Feed, reads.Admin = w.db, w.db, w.db, w.db
	reads.SendAs, reads.Signatures, reads.Vacations, reads.Forwardings = w.db, w.db, w.db, w.db
	reads.Blobs = w.blobs
	w.reads = handler(reads)

	users := base()
	users.Admin, users.Users, users.Logins = w.db, w.db, w.logins
	w.users = handler(users)

	domains := base()
	domains.Admin, domains.Domains, domains.Identities = w.db, w.db, refusingIdentities{}
	w.domains = handler(domains)

	mailbox := base()
	mailbox.Changes, mailbox.SignatureEdits, mailbox.VacationEdits = w.db, w.db, w.db
	w.mailbox = handler(mailbox)
}

// handler serves requests the way API Gateway hands them to the Lambda.
func handler(s api.Server) http.Handler {
	lambdaHandler := api.LambdaHandler(s.Handler())
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		event := events.APIGatewayV2HTTPRequest{
			RawPath: r.URL.EscapedPath(), RawQueryString: r.URL.RawQuery, Body: string(body),
			Headers: map[string]string{"content-type": "application/json"},
			RequestContext: events.APIGatewayV2HTTPRequestContext{
				HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: r.Method},
				Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
					JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{
						"sub": r.Header.Get("X-Test-Sub"), "token_use": "access", "client_id": clientID, "iss": issuer,
					}},
				},
			},
		}
		resp, err := lambdaHandler(r.Context(), event)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadGateway)
			return
		}
		rw.WriteHeader(resp.StatusCode)
		_, _ = io.WriteString(rw, resp.Body)
	})
}

// response is one API answer.
type response struct {
	status int
	body   string
}

func (r response) errorCode() string {
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(r.body), &env)
	return env.Error.Code
}

// call sends one request to h as p, the way the authorizer passes the
// verified token's claims.
func call(t *testing.T, h http.Handler, p person, method, path, body string) response {
	t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	r.Header.Set("X-Test-Sub", p.sub)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return response{status: rec.Code, body: rec.Body.String()}
}

// deliver puts one message in p's inbox and returns its UID.
func (w *world) deliver(t *testing.T, p person, subject string) int64 {
	t.Helper()
	id := fmt.Sprintf("ses-%s-%d", p.userID, time.Now().UnixNano())
	got, err := w.db.Deliver(context.Background(), store.Delivery{
		UserID: p.userID, Folder: routing.FolderInbox, SESMessageID: id, BlobKey: "inbound/" + id, Size: 100,
		InternalDate: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC),
		Message: &mailparse.Message{
			MessageID: "<" + id + "@example.net>", Subject: subject,
			From: []mailparse.Address{{Email: "sender@example.net"}}, To: []mailparse.Address{{Email: p.email}},
			Text: subject, Snippet: subject,
		},
	})
	if err != nil {
		t.Fatalf("Deliver to %s: %v", p.email, err)
	}
	return got.UID
}

// snapshot returns every item in the table, to show a refused request
// changed nothing.
func (w *world) snapshot(t *testing.T) []map[string]types.AttributeValue {
	t.Helper()
	var items []map[string]types.AttributeValue
	p := dynamodb.NewScanPaginator(w.client, &dynamodb.ScanInput{TableName: aws.String(w.table), ConsistentRead: aws.Bool(true)})
	for p.HasMorePages() {
		page, err := p.NextPage(context.Background())
		if err != nil {
			t.Fatalf("scan: %v", err)
		}
		items = append(items, page.Items...)
	}
	return items
}

// recordingLogins stands in for Cognito and records whom it was asked about.
type recordingLogins struct{ asked []string }

func (l *recordingLogins) CreateLogin(_ context.Context, email, _ string) (cognito.Login, error) {
	l.asked = append(l.asked, email)
	return cognito.Login{Sub: "sub-new-" + email, Created: true}, nil
}

func (l *recordingLogins) SignOut(_ context.Context, email string) error {
	l.asked = append(l.asked, email)
	return nil
}

// refusingIdentities stands in for SES; no test here may reach it.
type refusingIdentities struct{}

func (refusingIdentities) Provision(context.Context, string) (store.DomainDNS, error) {
	return store.DomainDNS{}, fmt.Errorf("SES must not be called")
}

func (refusingIdentities) Verified(context.Context, string) (bool, error) {
	return false, fmt.Errorf("SES must not be called")
}

// recordingBlobs stands in for S3 and records which objects were read.
type recordingBlobs struct{ read []string }

func (b *recordingBlobs) ReadParsed(_ context.Context, key string) ([]byte, error) {
	b.read = append(b.read, key)
	return []byte(`{"text":"body"}`), nil
}

func (b *recordingBlobs) PresignDownload(_ context.Context, key string) (string, error) {
	b.read = append(b.read, key)
	return "https://s3.example.net/" + key, nil
}
