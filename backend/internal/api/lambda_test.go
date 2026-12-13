package api

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"testing"

	"github.com/aws/aws-lambda-go/events"
)

func TestLambdaHandler_PassesTheRequestAndClaimsToTheHandler(t *testing.T) {
	var got struct {
		method, path, query, header, cookie, body string
		claims                                    map[string]string
		requestID                                 string
	}
	h := LambdaHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.method, got.path, got.query, got.body = r.Method, r.URL.Path, r.URL.RawQuery, string(b)
		got.header, got.cookie, got.claims = r.Header.Get("X-Test"), r.Header.Get("Cookie"), ClaimsFrom(r.Context())
		got.requestID = RequestIDFrom(r.Context())
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	event := events.APIGatewayV2HTTPRequest{
		RawPath: "/api/folders/inbox/messages", RawQueryString: "cursor=5&limit=2",
		Headers: map[string]string{"x-test": "yes"}, Cookies: []string{"a=1", "b=2"},
		Body: base64.StdEncoding.EncodeToString([]byte("payload")), IsBase64Encoded: true,
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			RequestID: "req-1",
			HTTP:      events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: "POST"},
			Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
				JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: map[string]string{"sub": "sub-1"}},
			},
		},
	}

	resp, err := h(context.Background(), event)

	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got.method != "POST" || got.path != "/api/folders/inbox/messages" || got.query != "cursor=5&limit=2" {
		t.Errorf("request line = %s %s ? %s", got.method, got.path, got.query)
	}
	if got.header != "yes" || got.cookie != "a=1; b=2" || got.body != "payload" || got.claims["sub"] != "sub-1" || got.requestID != "req-1" {
		t.Errorf("request = %+v", got)
	}
	if resp.StatusCode != http.StatusCreated || resp.Body != `{"ok":true}` || resp.Headers["Location"] != "/elsewhere" || resp.IsBase64Encoded {
		t.Errorf("response = %+v", resp)
	}
}

func TestLambdaHandler_NoAuthorizerMeansNoClaims(t *testing.T) {
	var claims map[string]string
	h := LambdaHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		claims = ClaimsFrom(r.Context())
	}))

	resp, err := h(context.Background(), events.APIGatewayV2HTTPRequest{
		RawPath:        "/api/me",
		RequestContext: events.APIGatewayV2HTTPRequestContext{HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: "GET"}},
	})

	if err != nil || claims != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("claims = %v, status %d, err %v; want no claims and 200", claims, resp.StatusCode, err)
	}
}

func TestLambdaHandler_RejectsABodyThatIsNotBase64(t *testing.T) {
	h := LambdaHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("handler called for a broken body")
	}))

	resp, err := h(context.Background(), events.APIGatewayV2HTTPRequest{
		RawPath: "/api/me", Body: "%%%", IsBase64Encoded: true,
		RequestContext: events.APIGatewayV2HTTPRequestContext{HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: "POST"}},
	})

	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d, err %v; want 400", resp.StatusCode, err)
	}
}

func TestLambdaHandler_KeepsThePathAsAPathAndSetsTheHost(t *testing.T) {
	var host, path string
	h := LambdaHandler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		host, path = r.Host, r.URL.Path
	}))

	_, err := h(context.Background(), events.APIGatewayV2HTTPRequest{
		RawPath: "//evil.example/api/me",
		RequestContext: events.APIGatewayV2HTTPRequestContext{
			DomainName: "api.example.net",
			HTTP:       events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: "GET"},
		},
	})

	if err != nil || host != "api.example.net" || path != "//evil.example/api/me" {
		t.Errorf("host %q path %q err %v; want the API's host and the raw path", host, path, err)
	}
}
