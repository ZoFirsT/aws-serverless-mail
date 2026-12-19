package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type fakePutPresigner struct {
	in  *s3.PutObjectInput
	ttl time.Duration
	err error
}

func (f *fakePutPresigner) PresignPutObject(_ context.Context, in *s3.PutObjectInput, opts ...func(*s3.PresignOptions)) (*v4.PresignedHTTPRequest, error) {
	f.in = in
	var o s3.PresignOptions
	for _, opt := range opts {
		opt(&o)
	}
	f.ttl = o.Expires
	if f.err != nil {
		return nil, f.err
	}
	return &v4.PresignedHTTPRequest{URL: "https://bucket.s3.example/" + *in.Key + "?sig", Method: http.MethodPut}, nil
}

func uploadsFixture() (*fakePutPresigner, http.Handler) {
	f := newFixture()
	presigner := &fakePutPresigner{}
	h := Server{
		Principals: NewPrincipalCache(f.dir, time.Minute), Sends: &fakeSends{},
		Uploads: S3Uploads{
			Presigner: presigner, Bucket: "mail-bucket",
			NewID: func() string { return "01JFQ8Z5T3E6V9W2X4Y7A1B0CD" },
			Now:   func() time.Time { return time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC) },
		},
		ClientID: testClientID, Issuer: testIssuer, Log: slog.New(slog.NewJSONHandler(f.logs, nil)),
	}.Handler()
	return presigner, h
}

func postUpload(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/uploads", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithClaims(req.Context(), accessClaims(userSub)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUpload_SignsAPutOfExactlyThatFileUnderTheUser(t *testing.T) {
	presigner, h := uploadsFixture()

	rec := postUpload(t, h, `{"filename": "report.pdf", "contentType": "application/pdf", "size": 1234}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	in := presigner.in
	if *in.Bucket != "mail-bucket" || *in.Key != "tmp/uploads/u-alice/01JFQ8Z5T3E6V9W2X4Y7A1B0CD" ||
		*in.ContentLength != 1234 || *in.ContentType != "application/pdf" || presigner.ttl != uploadTTL {
		t.Errorf("presigned %+v for %v", in, presigner.ttl)
	}
	data, _ := decode(t, rec)["data"].(map[string]any)
	headers, _ := data["headers"].(map[string]any)
	if data["id"] != "01JFQ8Z5T3E6V9W2X4Y7A1B0CD" || !strings.HasPrefix(data["url"].(string), "https://bucket.s3.example/") ||
		headers["Content-Type"] != "application/pdf" || data["expiresAt"] != "2026-12-16T09:15:00Z" {
		t.Errorf("data = %v", data)
	}
}

func TestUpload_RefusesFilesThatCannotBeSent(t *testing.T) {
	presigner, h := uploadsFixture()
	for _, body := range []string{
		`{"filename": "setup.exe", "contentType": "application/octet-stream", "size": 10}`,
		`{"filename": "a.txt", "contentType": "text/plain", "size": 0}`,
		`{"filename": "a.txt", "contentType": "text/plain", "size": 26214401}`,
		`{"filename": "a/b.txt", "contentType": "text/plain", "size": 10}`,
		`{"filename": "a.txt", "contentType": "Text/Plain; x=y", "size": 10}`,
	} {
		rec := postUpload(t, h, body)

		if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "invalid_file" {
			t.Errorf("%s: got %d %s, want 400 invalid_file", body, rec.Code, rec.Body)
		}
	}
	if presigner.in != nil {
		t.Errorf("presigned %+v, want nothing", presigner.in)
	}
}

func TestUpload_SaysWhenItCannotSign(t *testing.T) {
	presigner, h := uploadsFixture()
	presigner.err = errors.New("no credentials")

	rec := postUpload(t, h, `{"filename": "a.txt", "contentType": "text/plain", "size": 10}`)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
}

// The real signer: the size and type must be in the signature, or a browser
// could put a bigger file than the one checked.
func TestS3Uploads_SignsTheSizeAndType(t *testing.T) {
	client := s3.New(s3.Options{
		Region:      "ap-southeast-1",
		Credentials: credentials.NewStaticCredentialsProvider("AKIDEXAMPLE", "secret", ""),
		// As cmd/submit sets it: no checksum a browser cannot send.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
	})
	uploads := S3Uploads{
		Presigner: s3.NewPresignClient(client), Bucket: "mail-bucket",
		NewID: func() string { return "01JFQ8Z5T3E6V9W2X4Y7A1B0CD" }, Now: time.Now,
	}

	upload, err := uploads.Start(context.Background(), "u-alice", UploadRequest{Filename: "a.pdf", ContentType: "application/pdf", Size: 1234})

	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	u, err := url.Parse(upload.URL)
	if err != nil {
		t.Fatalf("parse URL: %v", err)
	}
	signed := strings.Split(u.Query().Get("X-Amz-SignedHeaders"), ";")
	if !slices.Contains(signed, "content-length") || !slices.Contains(signed, "content-type") {
		t.Errorf("signed headers = %v, want content-length and content-type", signed)
	}
	if u.Query().Has("x-amz-checksum-crc32") || u.Query().Has("x-amz-sdk-checksum-algorithm") {
		t.Errorf("URL asks for a checksum: %s", u.RawQuery)
	}
}
