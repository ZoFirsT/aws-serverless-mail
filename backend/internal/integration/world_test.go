// Package integration tests the API handlers against the real store on
// DynamoDB Local, wired as the Lambda functions wire them (cmd/*/main.go).
// Only the API Gateway JWT authorizer and the non-table services (S3, SQS,
// SES, Cognito) are stand-ins. Run it with:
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/auth"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/mailparse"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/routing"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/storetest"
)

const (
	domainA = "example.com"
	domainB = "example.org"
	// domainC hosts only the super admin, so no test passes because the
	// super admin happens to live in the domain it acts on.
	domainC  = "example.net"
	clientID = "test-client"
	issuer   = "https://cognito-idp.ap-southeast-1.amazonaws.com/ap-southeast-1_test"
)

// seeder is the operator: it seeds the table as mailctl would.
var seeder = store.SystemActor("integration-seed")

// person is a seeded mailbox with a linked sign-in.
type person struct {
	sub    string
	userID string
	email  string
}

// world is three hosted domains: A and B each with an admin and a user, C
// with the super admin. It has one Lambda handler per API function.
type world struct {
	db     *store.Store
	client *dynamodb.Client
	table  string

	super, adminA, alice, adminB, bob person

	reads, users, domains, mailbox, submit, recovery http.Handler

	logins  *logins
	bucket  *bucket
	outbox  *outbox
	letters *letters
	ids     atomic.Int64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	client, table := storetest.Table(t)
	w := &world{
		db: store.New(client, table), client: client, table: table,
		logins: &logins{}, bucket: newBucket(), outbox: &outbox{}, letters: &letters{},
	}
	ctx := context.Background()
	for _, d := range []string{domainA, domainB, domainC} {
		err := w.db.CreateDomain(ctx, seeder, routing.Domain{Name: d, Status: routing.DomainActive, Type: routing.DomainPrimary})
		if err != nil {
			t.Fatalf("CreateDomain %s: %v", d, err)
		}
	}
	w.super = w.person(t, "root@"+domainC, auth.RoleSuperAdmin)
	w.adminA = w.person(t, "admin@"+domainA, auth.RoleDomainAdmin)
	w.alice = w.person(t, "alice@"+domainA, auth.RoleUser)
	w.adminB = w.person(t, "admin@"+domainB, auth.RoleDomainAdmin)
	w.bob = w.person(t, "bob@"+domainB, auth.RoleUser)
	// Each of A and B has a mailbox with no sign-in yet, to invite.
	for _, d := range []string{domainA, domainB} {
		if _, err := w.db.CreateUser(ctx, seeder, store.NewUser{Email: "dave@" + d}); err != nil {
			t.Fatalf("CreateUser dave@%s: %v", d, err)
		}
	}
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
	_, domain, _ := strings.Cut(email, "@")
	if err := w.db.LinkPrincipal(ctx, seeder, auth.Link{Sub: p.sub, UserID: u.ID, Email: email, Domain: domain, Role: role}); err != nil {
		t.Fatalf("LinkPrincipal %s: %v", email, err)
	}
	return p
}

func (w *world) newID() string {
	// A ULID-shaped ID, as uploads need: 26 Crockford base32 characters.
	return fmt.Sprintf("01JTEST%019d", w.ids.Add(1))
}

// wire builds each function's server as its cmd/*/main.go does, with the
// same table and the stand-ins.
func (w *world) wire() {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := func() api.Server {
		// A zero TTL reads every principal fresh, so a test sees its changes.
		return api.Server{Principals: api.NewPrincipalCache(w.db, 0), ClientID: clientID, Issuer: issuer, Log: quiet, Region: "ap-southeast-1"}
	}
	files := outbound.S3Files{Blobs: w.bucket, Messages: w.db}

	reads := base() // cmd/api
	reads.Mailbox, reads.Search, reads.Feed, reads.Admin = w.db, w.db, w.db, w.db
	reads.SendAs, reads.Signatures, reads.Vacations, reads.Forwardings = w.db, w.db, w.db, w.db
	reads.Blobs, reads.Parts = w.bucket, w.bucket
	w.reads = handler(reads)

	users := base() // cmd/admin-users
	users.Admin, users.Users, users.Logins = w.db, w.db, w.logins
	w.users = handler(users)

	domains := base() // cmd/admin-domains
	domains.Admin, domains.Domains, domains.Identities = w.db, w.db, refusingIdentities{}
	domains.Checks = storingChecks{w.db}
	w.domains = handler(domains)

	mailbox := base() // cmd/mailbox
	mailbox.Changes, mailbox.SignatureEdits, mailbox.SenderNameEdits, mailbox.VacationEdits = w.db, w.db, w.db, w.db
	mailbox.Forwardings, mailbox.ForwardingEdits = w.db, w.db
	mailbox.Notifications, mailbox.PushPublicKey = w.db, "public-key"
	mailbox.Codes = api.CodeSender{Outbox: w.outbox, NewID: w.newID, Now: time.Now}
	mailbox.Drafts = drafts.Service{
		Directory: w.db, Mailboxes: w.db, Objects: w.bucket, Files: files,
		Now: time.Now, NewID: w.newID, Log: quiet,
	}
	w.mailbox = handler(mailbox)

	submit := base() // cmd/submit
	submit.Sends = outbound.Submitter{
		Directory: w.db, Limits: w.db, SendLimits: store.SendLimits{PerUser: 100, PerDomain: 1000}, SendKeys: w.db, Log: quiet,
		Files: files, Outbox: w.outbox, Now: time.Now, NewID: w.newID,
	}
	submit.Uploads = api.S3Uploads{Presigner: w.bucket, Bucket: "mail", NewID: w.newID, Now: time.Now}
	w.submit = handler(submit)

	recovery := base() // cmd/recovery
	recovery.Recoveries, recovery.Logins, recovery.Mail = w.db, w.logins, w.letters
	w.recovery = handler(recovery)
}

// handler serves requests the way API Gateway hands them to the Lambda,
// with the claims of a verified access token for the X-Test-Sub header, or
// with none when the request has no such header.
func handler(s api.Server) http.Handler {
	lambdaHandler := api.LambdaHandler(s.Handler())
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(rw, err.Error(), http.StatusBadRequest)
			return
		}
		headers := map[string]string{"content-type": "application/json"}
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			headers["idempotency-key"] = key
		}
		event := events.APIGatewayV2HTTPRequest{
			RawPath: r.URL.EscapedPath(), RawQueryString: r.URL.RawQuery, Body: string(body), Headers: headers,
			RequestContext: events.APIGatewayV2HTTPRequestContext{
				HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: r.Method},
			},
		}
		if sub := r.Header.Get("X-Test-Sub"); sub != "" {
			event.RequestContext.Authorizer = &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
				JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{
					"sub": sub, "token_use": "access", "client_id": clientID, "iss": issuer,
				}},
			}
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

// call sends one request to h as p.
func call(t *testing.T, h http.Handler, p person, method, path, body string) response {
	t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	r.Header.Set("X-Test-Sub", p.sub)
	r.Header.Set("Idempotency-Key", fmt.Sprintf("key-%d", time.Now().UnixNano()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return response{status: rec.Code, body: rec.Body.String()}
}

// raw is a small message with one attachment, as ingest stores it.
func raw(to, subject string) []byte {
	return []byte("From: sender@example.info\r\nTo: " + to + "\r\nSubject: " + subject +
		"\r\nMIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b\r\n\r\n" +
		"--b\r\nContent-Type: text/plain\r\n\r\n" + subject + "\r\n" +
		"--b\r\nContent-Type: text/plain; name=\"" + subject + ".txt\"\r\nContent-Disposition: attachment; filename=\"" + subject + ".txt\"\r\n\r\n" +
		"file of " + subject + "\r\n--b--\r\n")
}

// deliver puts one message in p's inbox, with its raw and parsed objects in
// the bucket under keys that hold p's user ID, and returns its UID.
func (w *world) deliver(t *testing.T, p person, subject string) int64 {
	t.Helper()
	id := fmt.Sprintf("ses-%s-%d", p.userID, w.ids.Add(1))
	blobKey := "inbound/" + id
	msg := &mailparse.Message{
		MessageID: "<" + id + "@example.info>", Subject: subject,
		From: []mailparse.Address{{Email: "sender@example.info"}}, To: []mailparse.Address{{Email: p.email}},
		Text: subject, Snippet: subject,
		Attachments: []mailparse.Attachment{{PartPath: "2", Filename: subject + ".txt", ContentType: "text/plain", Size: 20}},
	}
	parsed, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal parsed message: %v", err)
	}
	w.bucket.put(blobKey, raw(p.email, subject))
	w.bucket.put("parsed/"+id+".json", parsed)
	got, err := w.db.Deliver(context.Background(), store.Delivery{
		UserID: p.userID, Folder: routing.FolderInbox, SESMessageID: id, BlobKey: blobKey, Size: 100,
		InternalDate: time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC), Message: msg,
	})
	if err != nil {
		t.Fatalf("Deliver to %s: %v", p.email, err)
	}
	return got.UID
}

// snapshot returns every item in the table.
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

// itemsOf returns the items of p's mailbox and settings: those whose
// partition key holds p's user ID.
func (w *world) itemsOf(t *testing.T, p person) []map[string]types.AttributeValue {
	t.Helper()
	var mine []map[string]types.AttributeValue
	for _, item := range w.snapshot(t) {
		if pk, ok := item["PK"].(*types.AttributeValueMemberS); ok && strings.Contains(pk.Value, p.userID) {
			mine = append(mine, item)
		}
	}
	if len(mine) == 0 {
		t.Fatalf("no items hold %s's user ID; the check would be vacuous", p.email)
	}
	return mine
}
