// Command e2e-server runs the webmail API on this machine for the browser
// end-to-end tests (#24), on DynamoDB Local and an in-process S3
// (internal/e2e). It is
// a test tool: it trusts unsigned tokens, listens only on loopback, refuses
// a DynamoDB endpoint off this machine, and is never deployed.
//
//	make ddb-local
//	go run ./cmd/e2e-server    # then MAIL_WEB_ORIGIN=http://127.0.0.1:8787 npm run dev
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/e2e"
)

func main() {
	// Request logs go to stdout, which Playwright hides; errors to stderr.
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, log, os.Getenv)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e-server stopped:", err)
		os.Exit(1)
	}
}

// settings reads the configuration, with defaults for a local run.
func settings(getenv func(string) string) (e2e.Config, string) {
	or := func(key, fallback string) string {
		if v := getenv(key); v != "" {
			return v
		}
		return fallback
	}
	cfg := e2e.Config{
		DynamoDBEndpoint: or("DYNAMODB_ENDPOINT", "http://localhost:8000"),
		S3Addr:           or("E2E_S3_ADDR", "127.0.0.1:9000"),
	}
	return cfg, or("E2E_ADDR", "127.0.0.1:8787")
}

// loopback refuses a listen address that other machines could reach.
func loopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("the E2E server listens only on loopback")
	}
	return nil
}

// run serves until ctx ends.
func run(ctx context.Context, log *slog.Logger, getenv func(string) string) error {
	cfg, addr := settings(getenv)
	cfg.Log = log
	if err := loopback(addr); err != nil {
		return err
	}
	env, err := e2e.Start(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() { _ = env.Close() }()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	server := &http.Server{Handler: env.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	log.Info("e2e-server ready", "addr", listener.Addr().String(), "table", env.Table)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
