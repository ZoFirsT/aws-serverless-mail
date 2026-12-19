package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/oklog/ulid/v2"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/drafts"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/ingest"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/onboarding"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/outbound"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

// maxBodyBytes matches cmd/api.
const maxBodyBytes = 4 << 20

// Handler serves /config.json, the API, and /__e2e/sent (what the fake SES
// sent) for the tests to check.
func (e *Env) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /config.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = writeJSON(w, map[string]string{"region": Region, "userPoolId": PoolID, "userPoolClientId": ClientID})
	})
	mux.HandleFunc("GET /__e2e/sent", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = writeJSON(w, e.Mailer.Outgoing())
	})
	mux.Handle("/api/", authorizer(dispatch(e.functions()...)))
	return mux
}

// functions builds each Lambda function's server as its cmd/*/main.go does.
func (e *Env) functions() []http.Handler {
	db := e.DB
	presign := s3.NewPresignClient(e.S3)
	objects := ingest.S3Objects{Client: e.S3, Bucket: Bucket}
	files := outbound.S3Files{Blobs: objects, Messages: db}
	newID := func() string { return ulid.Make().String() }
	sender := &outbound.Sender{Mailboxes: db, Forwardings: db, Objects: objects, Mailer: e.Mailer, Log: e.log}
	outbox := outbound.QueueOutbox{
		S3: e.S3, Bucket: Bucket, QueueURL: "local",
		SQS: localQueue{handler: outbound.Handler{Sender: sender, Log: e.log}},
	}
	base := func() api.Server {
		return api.Server{Principals: api.NewPrincipalCache(db, time.Minute), Region: Region, ClientID: ClientID, Issuer: Issuer, Log: e.log}
	}

	reads := base() // cmd/api
	reads.Mailbox, reads.Search, reads.Feed, reads.Admin = db, db, db, db
	reads.SendAs, reads.Signatures, reads.Vacations, reads.Forwardings = db, db, db, db
	reads.Blobs = api.S3Blobs{Client: e.S3, Presigner: e.downloads, Bucket: Bucket, MaxBodyBytes: maxBodyBytes}
	reads.Parts = api.S3Parts{Client: e.S3, Presigner: e.downloads, Bucket: Bucket}

	mailbox := base() // cmd/mailbox
	mailbox.Changes, mailbox.SignatureEdits, mailbox.VacationEdits = db, db, db
	mailbox.Forwardings, mailbox.ForwardingEdits = db, db
	mailbox.Codes = api.CodeSender{Outbox: outbox, NewID: newID, Now: time.Now}
	mailbox.Drafts = drafts.Service{
		Directory: db, Mailboxes: db, Objects: objects, Files: files, Now: time.Now, NewID: newID, Log: e.log,
	}

	submit := base() // cmd/submit
	submit.Sends = outbound.Submitter{
		Directory: db, Limits: db, SendLimits: store.SendLimits{PerUser: 100, PerDomain: 1000}, SendKeys: db,
		Files: files, Outbox: outbox, Now: time.Now, NewID: newID, Log: e.log,
	}
	submit.Uploads = api.S3Uploads{Presigner: presign, Bucket: Bucket, NewID: newID, Now: time.Now}

	users := base() // cmd/admin-users
	users.Admin, users.Users, users.Logins = db, db, logins{}

	domains := base() // cmd/admin-domains
	domains.Admin, domains.Domains, domains.Identities = db, db, identities{}
	domains.Checks = onboarding.Checker{
		Domains: db, Identities: identities{}, DNS: resolver{}, Region: domains.Region, Now: time.Now, Log: e.log,
	}

	return []http.Handler{reads.Handler(), mailbox.Handler(), submit.Handler(), users.Handler(), domains.Handler()}
}

// authorizer does what the API Gateway JWT authorizer does, minus the
// signature: it passes the claims of a bearer token from the fake pool.
func authorizer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims := claimsOf(r.Header.Get("Authorization"))
		if claims["iss"] != Issuer {
			http.Error(w, `{"message":"Unauthorized"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(api.WithClaims(r.Context(), claims)))
	})
}

// claimsOf decodes the payload of "Bearer <jwt>" without checking it; it
// returns nil for anything else.
func claimsOf(header string) map[string]string {
	token, ok := strings.CutPrefix(header, "Bearer ")
	parts := strings.Split(token, ".")
	if !ok || len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var raw map[string]any
	if json.Unmarshal(payload, &raw) != nil {
		return nil
	}
	claims := make(map[string]string, len(raw))
	for k, v := range raw {
		switch v := v.(type) {
		case string:
			claims[k] = v
		case float64:
			claims[k] = strconv.FormatFloat(v, 'f', -1, 64)
		}
	}
	return claims
}

// dispatch routes a request to the first function that serves it, as API
// Gateway routes each path to one function. A function that does not
// serve a route answers its "no such route" 404.
func dispatch(functions ...http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		var last *httptest.ResponseRecorder
		for _, fn := range functions {
			r.Body = io.NopCloser(bytes.NewReader(body))
			last = httptest.NewRecorder()
			fn.ServeHTTP(last, r)
			if !noSuchRoute(last) {
				break
			}
		}
		for k, v := range last.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(last.Code)
		_, _ = w.Write(last.Body.Bytes())
	})
}

// noSuchRoute reports whether a function answered the 404 of its catch-all
// route (api.Server.Handler), not a 404 about a missing message or domain.
func noSuchRoute(rec *httptest.ResponseRecorder) bool {
	if rec.Code != http.StatusNotFound {
		return false
	}
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	return json.Unmarshal(rec.Body.Bytes(), &env) == nil && env.Error.Code == "not_found" && env.Error.Message == "no such route"
}
