// Package e2e runs the whole webmail API on one machine for the browser
// end-to-end tests (#24): the real handlers, store and sender, on DynamoDB
// Local and an in-process S3 (gofakes3; MinIO no longer publishes images).
// Only Cognito, SES and SQS are stand-ins. It trusts any token whose issuer
// is the fake pool's, so it refuses DynamoDB off this machine and serves S3
// on loopback only; it is never deployed (infra builds only the commands it
// names).
package e2e

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/johannesboyne/gofakes3"
	"github.com/johannesboyne/gofakes3/backend/s3mem"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/storetest"
)

// The fake deployment the web reads from /config.json.
const (
	Region   = "ap-southeast-1"
	PoolID   = Region + "_e2e"
	ClientID = "e2e-client"
	Issuer   = "https://cognito-idp." + Region + ".amazonaws.com/" + PoolID
	Bucket   = "e2e-mail"
	// PublicS3Origin is the host download links are signed for. The web
	// opens only https links on amazonaws.com (web/src/browser.ts), so the
	// browser tests route this host to the in-process S3. A browser outside
	// them would reach real S3 with a fake key and get 403.
	PublicS3Origin = "https://s3." + Region + ".amazonaws.com"
)

// Config says where the local services are.
type Config struct {
	DynamoDBEndpoint string
	// S3Addr is where the in-process S3 listens, such as 127.0.0.1:9000.
	// The browser fetches the presigned links from it.
	S3Addr string
	Log    *slog.Logger
}

// Env is a running local deployment.
type Env struct {
	DB    *store.Store
	Table string
	S3    *s3.Client
	// downloads signs the links the browser opens, for PublicS3Origin.
	downloads *s3.PresignClient
	Mailer    *Mailer
	log       *slog.Logger
	s3        *http.Server
	// s3Local is the in-process S3's endpoint, http://host:port.
	s3Local string
}

// s3Addr is where the in-process S3 listens, host:port.
func (e *Env) s3Addr() string { return strings.TrimPrefix(e.s3Local, "http://") }

// Close stops the in-process S3.
func (e *Env) Close() error { return e.s3.Close() }

// Start creates a fresh table and the bucket, and seeds them (seed.go).
func Start(ctx context.Context, cfg Config) (*Env, error) {
	if err := localOnly(cfg.DynamoDBEndpoint); err != nil {
		return nil, err
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	s3Server, s3Endpoint, err := serveS3(cfg.S3Addr)
	if err != nil {
		return nil, err
	}
	db := dynamodb.New(dynamodb.Options{
		Region: Region, BaseEndpoint: aws.String(cfg.DynamoDBEndpoint),
		Credentials: credentials.NewStaticCredentialsProvider("local", "local", ""),
	})
	s3For := func(endpoint string) *s3.Client {
		return s3.New(s3.Options{
			Region: Region, BaseEndpoint: aws.String(endpoint), UsePathStyle: true,
			Credentials: credentials.NewStaticCredentialsProvider("local", "local", ""),
			// A browser's PUT carries no checksum headers (as in cmd/submit).
			RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		})
	}
	s3Client := s3For(s3Endpoint)
	env := &Env{
		S3: s3Client, downloads: s3.NewPresignClient(s3For(PublicS3Origin)),
		Mailer: &Mailer{}, log: cfg.Log, s3: s3Server, s3Local: s3Endpoint,
	}
	env.Table = fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	if err := storetest.Create(ctx, db, env.Table); err != nil {
		_ = env.Close()
		return nil, fmt.Errorf("e2e: create table: %w", err)
	}
	if err := createBucket(ctx, s3Client); err != nil {
		_ = env.Close()
		return nil, err
	}
	env.DB = store.New(db, env.Table)
	if err := env.seed(ctx); err != nil {
		_ = env.Close()
		return nil, err
	}
	return env, nil
}

// localOnly refuses an endpoint that is not on this machine: this server
// accepts unsigned tokens, so it must never reach a real account.
func localOnly(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "http" {
		return fmt.Errorf("e2e: endpoint %q must be an http URL on this machine", endpoint)
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("e2e: endpoint %q is not on this machine", endpoint)
}

// serveS3 starts an in-memory S3 on addr, a loopback address, and returns
// its endpoint. It answers CORS for any origin, as the mail bucket does for
// the web host, so the browser can PUT uploads and GET downloads.
func serveS3(addr string) (*http.Server, string, error) {
	if err := localOnly("http://" + addr); err != nil {
		return nil, "", err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", fmt.Errorf("e2e: listen for S3: %w", err)
	}
	fake := gofakes3.New(s3mem.New())
	server := &http.Server{Handler: withCORS(withResponseOverrides(fake.Server())), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return server, "http://" + listener.Addr().String(), nil
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		h.Set("Access-Control-Expose-Headers", "ETag")
		if r.Method == http.MethodOptions {
			h.Set("Access-Control-Allow-Methods", "GET, PUT, HEAD")
			h.Set("Access-Control-Allow-Headers", "*")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// responseOverrides are the query parameters of a presigned GET that S3
// turns into response headers; gofakes3 ignores them. The API signs part and
// original downloads with Content-Disposition: attachment, which is what
// makes the browser save the file.
var responseOverrides = map[string]string{
	"response-content-disposition": "Content-Disposition",
	"response-content-type":        "Content-Type",
}

func withResponseOverrides(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&overridingWriter{ResponseWriter: w, query: r.URL.Query()}, r)
	})
}

// overridingWriter sets the overridden headers just before the status line,
// after the fake S3 has set its own.
type overridingWriter struct {
	http.ResponseWriter
	query url.Values
	wrote bool
}

func (w *overridingWriter) WriteHeader(status int) {
	if !w.wrote {
		w.wrote = true
		for param, header := range responseOverrides {
			if v := w.query.Get(param); v != "" {
				w.Header().Set(header, v)
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *overridingWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func createBucket(ctx context.Context, client *s3.Client) error {
	_, err := client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(Bucket)})
	var owned *s3types.BucketAlreadyOwnedByYou
	if err != nil && !errors.As(err, &owned) {
		return fmt.Errorf("e2e: create bucket: %w", err)
	}
	return nil
}
