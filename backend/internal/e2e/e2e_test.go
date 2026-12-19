package e2e

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/api"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/storetest"
)

func TestLocalOnly(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		"http://localhost:8000":                        true,
		"http://127.0.0.1:8000":                        true,
		"http://[::1]:8000":                            true,
		"https://localhost:8000":                       false,
		"http://dynamodb.ap-southeast-1.amazonaws.com": false,
		"http://10.0.0.5:8000":                         false,
		"":                                             false,
		"::not a url":                                  false,
	} {
		if err := localOnly(endpoint); (err == nil) != ok {
			t.Errorf("localOnly(%q) = %v, want ok=%v", endpoint, err, ok)
		}
	}
}

// token makes an unsigned JWT with claims, as the fake Cognito does.
func token(claims map[string]any) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(claims) + ".sig"
}

func TestClaimsOf(t *testing.T) {
	got := claimsOf("Bearer " + token(map[string]any{"sub": "s", "exp": 1700000000, "nested": map[string]any{}}))
	if got["sub"] != "s" || got["exp"] != "1700000000" || len(got) != 2 {
		t.Errorf("claims = %v", got)
	}
	for _, header := range []string{"", "Bearer", "Basic abc", "Bearer a.b", "Bearer a.!!.c", "Bearer a." + base64.RawURLEncoding.EncodeToString([]byte("[]")) + ".c"} {
		if c := claimsOf(header); c != nil {
			t.Errorf("claimsOf(%q) = %v, want nil", header, c)
		}
	}
}

func TestAuthorizer_PassesOnlyTheFakePoolsTokens(t *testing.T) {
	var seen map[string]string
	h := authorizer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen = map[string]string{"sub": api.ClaimsFrom(r.Context())["sub"]}
	}))
	for header, want := range map[string]int{
		"Bearer " + token(map[string]any{"iss": Issuer, "sub": "s"}):                              http.StatusOK,
		"Bearer " + token(map[string]any{"iss": "https://cognito-idp.example/other", "sub": "s"}): http.StatusUnauthorized,
		"": http.StatusUnauthorized,
	} {
		seen = nil
		r := httptest.NewRequest(http.MethodGet, "/api/me", nil)
		r.Header.Set("Authorization", header)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != want || (want == http.StatusOK) != (seen != nil && seen["sub"] == "s") {
			t.Errorf("header %q: %d, seen %v; want %d", header, rec.Code, seen, want)
		}
	}
}

func TestDispatch_FallsThroughFunctionsWithoutTheRoute(t *testing.T) {
	noRoute := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"no such route"}}`+"\n")
	})
	serves := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Served", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write(body)
	})
	rec := httptest.NewRecorder()
	dispatch(noRoute, serves, noRoute).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("payload")))
	if rec.Code != http.StatusCreated || rec.Body.String() != "payload" || rec.Header().Get("X-Served") != "yes" {
		t.Errorf("dispatch = %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = httptest.NewRecorder()
	dispatch(noRoute).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/none", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("no function serves it: %d, want 404", rec.Code)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, ok := range map[string]bool{
		"127.0.0.1": true, "::1": true, "localhost": true,
		"0.0.0.0": false, "10.0.0.5": false, "": false, "no-such-host.invalid": false,
	} {
		if got := IsLoopbackHost(host); got != ok {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, ok)
		}
	}
}

func TestServeS3_RefusesAnAddressOffLoopback(t *testing.T) {
	if _, _, err := serveS3("0.0.0.0:0"); err == nil {
		t.Error("serveS3 on every interface succeeded")
	}
	if _, _, err := serveS3("127.0.0.1:notaport"); err == nil {
		t.Error("serveS3 on a bad port succeeded")
	}
}

func TestWithCORS(t *testing.T) {
	h := withCORS(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodOptions, "/b/k", nil))
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Methods") == "" {
		t.Errorf("preflight = %d %v", rec.Code, rec.Header())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/b/k", nil))
	if rec.Code != http.StatusTeapot || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("GET = %d %v", rec.Code, rec.Header())
	}
}

func TestStart_RefusesDynamoDBOffThisMachine(t *testing.T) {
	_, err := Start(context.Background(), Config{DynamoDBEndpoint: "https://dynamodb.ap-southeast-1.amazonaws.com", S3Addr: "127.0.0.1:0"})
	if err == nil {
		t.Fatal("Start against a real endpoint succeeded")
	}
}

// startEnv runs a whole local deployment, or skips without DynamoDB Local.
func startEnv(t *testing.T) (*Env, *httptest.Server) {
	t.Helper()
	endpoint := os.Getenv(storetest.EndpointEnv)
	if endpoint == "" {
		t.Skipf("%s not set", storetest.EndpointEnv)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	env, err := Start(context.Background(), Config{DynamoDBEndpoint: endpoint, S3Addr: "127.0.0.1:0", Log: quiet})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	server := httptest.NewServer(env.Handler())
	t.Cleanup(func() {
		server.Close()
		_ = env.Close()
	})
	return env, server
}

func request(t *testing.T, server *httptest.Server, email, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, server.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if email != "" {
		claims := map[string]any{"iss": Issuer, "sub": SubFor(email), "token_use": "access", "client_id": ClientID, "exp": time.Now().Add(time.Hour).Unix()}
		req.Header.Set("Authorization", "Bearer "+token(claims))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "e2e-test-key-"+strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "-"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

func TestEnv_ServesTheSeededWorld(t *testing.T) {
	env, server := startEnv(t)

	if code, body := request(t, server, "", http.MethodGet, "/config.json", ""); code != http.StatusOK || !strings.Contains(body, PoolID) {
		t.Errorf("config = %d %s", code, body)
	}
	if code, _ := request(t, server, "", http.MethodGet, "/api/me", ""); code != http.StatusUnauthorized {
		t.Errorf("no token = %d, want 401", code)
	}
	code, body := request(t, server, User, http.MethodGet, "/api/folders/inbox/messages", "")
	if code != http.StatusOK || !strings.Contains(body, WelcomeTitle) {
		t.Fatalf("inbox = %d %s", code, body)
	}
	// The attachment's link is served by the in-process S3, to a browser.
	code, body = request(t, server, User, http.MethodGet, "/api/messages/inbox/1/parts/2", "")
	var part struct {
		Data struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &part) != nil {
		t.Fatalf("part = %d %s", code, body)
	}
	if !strings.HasPrefix(part.Data.URL, PublicS3Origin+"/") {
		t.Fatalf("part link %s is not signed for %s", part.Data.URL, PublicS3Origin)
	}
	// Fetch it where the browser tests route it: the in-process S3.
	local := strings.Replace(part.Data.URL, PublicS3Origin, "http://"+env.s3Addr(), 1)
	resp, err := http.Get(local) //nolint:gosec,noctx // the link the API just made, to the local S3
	if err != nil {
		t.Fatalf("GET part link: %v", err)
	}
	file, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !bytes.Contains(file, []byte("Read mail")) {
		t.Errorf("part link served %q", file)
	}
}

func TestEnv_SendsDeliverLocallyAndThroughTheFakeSES(t *testing.T) {
	env, server := startEnv(t)
	body := `{"from":{"address":"` + SuperAdmin + `"},"to":[{"address":"` + User + `"},{"address":"friend@example.info"}],"subject":"hello alice","text":"hi"}`
	if code, out := request(t, server, SuperAdmin, http.MethodPost, "/api/send", body); code != http.StatusAccepted {
		t.Fatalf("send = %d %s", code, out)
	}
	if _, inbox := request(t, server, User, http.MethodGet, "/api/folders/inbox/messages", ""); !strings.Contains(inbox, "hello alice") {
		t.Errorf("Alice's inbox lacks the message: %s", inbox)
	}
	if _, sent := request(t, server, SuperAdmin, http.MethodGet, "/api/folders/sent/messages", ""); !strings.Contains(sent, "hello alice") {
		t.Errorf("the Sent copy is missing: %s", sent)
	}
	out := env.Mailer.Outgoing()
	if len(out) != 1 || len(out[0].To) != 1 || out[0].To[0] != "friend@example.info" {
		t.Errorf("SES got %+v; want one message to the outside recipient", out)
	}
	if code, sent := request(t, server, "", http.MethodGet, "/__e2e/sent", ""); code != http.StatusOK || !strings.Contains(sent, "friend@example.info") {
		t.Errorf("/__e2e/sent = %d %s", code, sent)
	}
}

func TestEnv_AdminAddsADomainAndAUserWhoCanSignIn(t *testing.T) {
	_, server := startEnv(t)
	if code, out := request(t, server, SuperAdmin, http.MethodPost, "/api/admin/domains", `{"name":"example.org"}`); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("add domain = %d %s", code, out)
	}
	code, out := request(t, server, SuperAdmin, http.MethodPost, "/api/admin/domains/"+Domain+"/users", `{"local":"carol"}`)
	if code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("add user = %d %s", code, out)
	}
	if code, me := request(t, server, "carol@"+Domain, http.MethodGet, "/api/me", ""); code != http.StatusOK || !strings.Contains(me, "carol@"+Domain) {
		t.Errorf("the new user's /api/me = %d %s", code, me)
	}
}

// TestEnv_DispatchFindsEachRoutesFunction goes through the real functions:
// a route the last function serves, a real 404 from the first, and a route
// none serves.
func TestEnv_DispatchFindsEachRoutesFunction(t *testing.T) {
	_, server := startEnv(t)
	if code, body := request(t, server, SuperAdmin, http.MethodPatch, "/api/admin/domains/"+Domain, `{"catchAll":"`+User+`"}`); code != http.StatusOK {
		t.Errorf("PATCH domain (admin-domains, the last function) = %d %s", code, body)
	}
	if code, body := request(t, server, User, http.MethodGet, "/api/messages/inbox/999", ""); code != http.StatusNotFound || strings.Contains(body, "no such route") {
		t.Errorf("a missing message = %d %s; want the reads function's own 404", code, body)
	}
	if code, body := request(t, server, User, http.MethodGet, "/api/nope", ""); code != http.StatusNotFound || !strings.Contains(body, "no such route") {
		t.Errorf("an unknown route = %d %s; want no such route", code, body)
	}
}

func TestEnv_CloseDeletesTheTable(t *testing.T) {
	env, _ := startEnv(t)
	if err := env.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_, err := env.dynamo.DescribeTable(context.Background(), &dynamodb.DescribeTableInput{TableName: aws.String(env.Table)})
	if err == nil {
		t.Errorf("table %s still exists after Close", env.Table)
	}
}

func TestEnv_RecoversAForgottenPasswordWithoutASignIn(t *testing.T) {
	env, server := startEnv(t)
	codeFor := func(address string) string {
		t.Helper()
		sent := env.Letters.All()
		last := sent[len(sent)-1]
		code := regexp.MustCompile(`[0-9A-Z]{4}-[0-9A-Z]{4}-[0-9A-Z]{4}`).FindString(last.Text)
		if last.To != address || code == "" {
			t.Fatalf("the last letter went to %s, with the code %q; want one for %s", last.To, code, address)
		}
		return code
	}
	if code, out := request(t, server, User, http.MethodPut, "/api/settings/recovery", `{"address":"alice@example.info"}`); code != http.StatusOK {
		t.Fatalf("set the recovery address = %d %s", code, out)
	}
	if code, out := request(t, server, User, http.MethodPost, "/api/settings/recovery/verify", `{"code":"`+codeFor("alice@example.info")+`"}`); code != http.StatusOK {
		t.Fatalf("confirm it = %d %s", code, out)
	}

	if code, out := request(t, server, "", http.MethodPost, "/api/recovery/code", `{"email":"`+User+`"}`); code != http.StatusAccepted {
		t.Fatalf("ask for a code = %d %s", code, out)
	}
	code, out := request(t, server, "", http.MethodPost, "/api/recovery/password", `{"email":"`+User+`","code":"`+codeFor("alice@example.info")+`"}`)

	if code != http.StatusOK || !strings.Contains(out, "temporaryPassword") {
		t.Errorf("take the code for a password = %d %s", code, out)
	}
	if code, letters := request(t, server, "", http.MethodGet, "/__e2e/letters", ""); code != http.StatusOK || !strings.Contains(letters, User) {
		t.Errorf("/__e2e/letters = %d %s; want the notice to the mailbox", code, letters)
	}
	// The settings still need a sign-in.
	if code, _ := request(t, server, "", http.MethodGet, "/api/settings/recovery", ""); code != http.StatusUnauthorized {
		t.Errorf("the settings without a sign-in = %d", code)
	}
}
