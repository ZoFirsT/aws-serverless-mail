// Package api serves the webmail REST API (architecture section 9) from one
// Lambda function behind an HTTP API with a Cognito JWT authorizer.
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"github.com/aws/aws-lambda-go/events"
)

type (
	claimsKey    struct{}
	requestIDKey struct{}
)

// WithClaims returns ctx carrying the JWT claims the authorizer verified.
func WithClaims(ctx context.Context, claims map[string]string) context.Context {
	return context.WithValue(ctx, claimsKey{}, claims)
}

// ClaimsFrom returns the verified JWT claims, or nil when there are none.
func ClaimsFrom(ctx context.Context) map[string]string {
	claims, _ := ctx.Value(claimsKey{}).(map[string]string)
	return claims
}

// RequestIDFrom returns the API Gateway request ID, or "" outside Lambda.
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// LambdaHandler serves HTTP API (payload 2.0) events with an http.Handler.
// Only claims the authorizer verified reach the handler, through the context.
func LambdaHandler(h http.Handler) func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
	return func(ctx context.Context, event events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		req, err := toRequest(ctx, event)
		if err != nil {
			return events.APIGatewayV2HTTPResponse{StatusCode: http.StatusBadRequest}, nil
		}
		w := &responseWriter{header: http.Header{}, status: http.StatusOK}
		h.ServeHTTP(w, req)
		return w.response(), nil
	}
}

func toRequest(ctx context.Context, event events.APIGatewayV2HTTPRequest) (*http.Request, error) {
	body := []byte(event.Body)
	if event.IsBase64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(event.Body)
		if err != nil {
			return nil, err
		}
		body = decoded
	}
	ctx = context.WithValue(ctx, requestIDKey{}, event.RequestContext.RequestID)
	if auth := event.RequestContext.Authorizer; auth != nil && auth.JWT != nil {
		ctx = WithClaims(ctx, auth.JWT.Claims)
	}
	// Built from fields, not parsed from a string, so a path that starts with
	// "//" stays a path instead of naming a host.
	path, err := url.PathUnescape(event.RawPath)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, event.RequestContext.HTTP.Method, "/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.URL = &url.URL{Path: path, RawPath: event.RawPath, RawQuery: event.RawQueryString}
	req.RequestURI = req.URL.RequestURI()
	req.Host = event.RequestContext.DomainName
	// API Gateway joins repeated headers with commas; cookies come separately.
	for name, value := range event.Headers {
		req.Header.Set(name, value)
	}
	if len(event.Cookies) > 0 {
		req.Header.Set("Cookie", strings.Join(event.Cookies, "; "))
	}
	return req, nil
}

// responseWriter buffers a response; every API response is text.
type responseWriter struct {
	header http.Header
	status int
	body   bytes.Buffer
	wrote  bool
}

func (w *responseWriter) Header() http.Header { return w.header }

func (w *responseWriter) WriteHeader(status int) {
	if !w.wrote {
		w.status, w.wrote = status, true
	}
}

func (w *responseWriter) Write(b []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.body.Write(b)
}

func (w *responseWriter) response() events.APIGatewayV2HTTPResponse {
	headers := make(map[string]string, len(w.header))
	for name, values := range w.header {
		headers[name] = strings.Join(values, ",")
	}
	return events.APIGatewayV2HTTPResponse{StatusCode: w.status, Headers: headers, Body: w.body.String()}
}
