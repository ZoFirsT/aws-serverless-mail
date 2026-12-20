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

// pushPublicKey is the key browsers would subscribe with; nothing is pushed here.
const pushPublicKey = "BAd-Oq8TWs_0kBG45XVUG3p88DZijU6AACFc5ko66s_Vebff-1JxRicLkImP6Qyi_Ju-fpOGqUPQFyWzZnqpE_g"

// Handler serves /config.json, the API, and /__e2e/sent and /__e2e/letters
// (what the fake SES sent for users, and from the platform's own address) for
// the tests to check.
func (e *Env) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /config.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = writeJSON(w, map[string]any{"region": Region, "userPoolId": PoolID, "userPoolClientId": ClientID, "passwordRecovery": true})
	})
	mux.HandleFunc("GET /__e2e/sent", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = writeJSON(w, e.Mailer.Outgoing())
	})
	mux.HandleFunc("GET /__e2e/letters", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = writeJSON(w, e.Letters.All())
	})
	recovery := e.recovery()
	mux.Handle("/api/", authorizer(dispatch(append(e.functions(), recovery)...)))
	// The two routes API Gateway serves without its authorizer.
	mux.Handle("POST /api/recovery/code", recovery)
	mux.Handle("POST /api/recovery/password", recovery)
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

	reads := e.base() // cmd/api
	reads.Mailbox, reads.Search, reads.Feed, reads.Admin = db, db, db, db
	reads.SendAs, reads.Signatures, reads.Vacations, reads.Forwardings = db, db, db, db
	reads.Blobs = api.S3Blobs{Client: e.S3, Presigner: e.downloads, Bucket: Bucket, MaxBodyBytes: maxBodyBytes}
	reads.Parts = api.S3Parts{Client: e.S3, Presigner: e.downloads, Bucket: Bucket}

	mailbox := e.base() // cmd/mailbox
	mailbox.Changes, mailbox.SignatureEdits, mailbox.SenderNameEdits, mailbox.VacationEdits = db, db, db, db
	mailbox.Forwardings, mailbox.ForwardingEdits = db, db
	mailbox.Notifications, mailbox.PushPublicKey = db, pushPublicKey
	mailbox.Codes = api.CodeSender{Outbox: outbox, NewID: newID, Now: time.Now}
	mailbox.Drafts = drafts.Service{
		Directory: db, Mailboxes: db, Objects: objects, Files: files, Now: time.Now, NewID: newID, Log: e.log,
	}

	submit := e.base() // cmd/submit
	submit.Sends = outbound.Submitter{
		Directory: db, Limits: db, SendLimits: store.SendLimits{PerUser: 100, PerDomain: 1000}, SendKeys: db,
		Files: files, Outbox: outbox, Now: time.Now, NewID: newID, Log: e.log,
	}
	submit.Uploads = api.S3Uploads{Presigner: presign, Bucket: Bucket, NewID: newID, Now: time.Now}

	users := e.base() // cmd/admin-users
	users.Admin, users.Users, users.Logins = db, db, logins{}

	domains := e.base() // cmd/admin-domains
	domains.Admin, domains.Domains, domains.Identities = db, db, identities{}
	domains.Checks = onboarding.Checker{
		Domains: db, Identities: identities{}, DNS: resolver{}, Region: domains.Region, Now: time.Now, Log: e.log,
	}

	return []http.Handler{reads.Handler(), mailbox.Handler(), submit.Handler(), users.Handler(), domains.Handler()}
}

// recovery builds the password-recovery function as cmd/recovery does.
func (e *Env) recovery() http.Handler {
	s := e.base()
	s.Recoveries, s.Logins, s.Mail = e.DB, logins{}, e.Letters
	return s.Handler()
}

// base is what every function has.
func (e *Env) base() api.Server {
	return api.Server{
		Principals: api.NewPrincipalCache(e.DB, time.Minute), Region: Region, Hosts: api.DomainHosts{Endpoint: HostsEndpoint, WebHost: "localhost"},
		ClientID: ClientID, Issuer: Issuer, Log: e.log,
	}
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
