package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

func TestSettings_DefaultsAndOverrides(t *testing.T) {
	cfg, addr := settings(func(string) string { return "" })
	if cfg.DynamoDBEndpoint != "http://localhost:8000" || cfg.S3Addr != "127.0.0.1:9000" || addr != "127.0.0.1:8787" {
		t.Errorf("defaults = %+v %s", cfg, addr)
	}
	env := map[string]string{"DYNAMODB_ENDPOINT": "http://127.0.0.1:8001", "E2E_S3_ADDR": "127.0.0.1:9001", "E2E_ADDR": "127.0.0.1:8788"}
	cfg, addr = settings(func(k string) string { return env[k] })
	if cfg.DynamoDBEndpoint != env["DYNAMODB_ENDPOINT"] || cfg.S3Addr != env["E2E_S3_ADDR"] || addr != env["E2E_ADDR"] {
		t.Errorf("overrides = %+v %s", cfg, addr)
	}
}

func TestLoopback(t *testing.T) {
	for addr, ok := range map[string]bool{
		"127.0.0.1:8787": true, "localhost:8787": true, "[::1]:8787": true,
		"0.0.0.0:8787": false, ":8787": false, "192.168.1.2:8787": false, "nonsense": false,
	} {
		if err := loopback(addr); (err == nil) != ok {
			t.Errorf("loopback(%q) = %v, want ok=%v", addr, err, ok)
		}
	}
}

func TestRun_RefusesUnsafeSettings(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"every interface": {"E2E_ADDR": "0.0.0.0:8787"},
		"a real DynamoDB": {"DYNAMODB_ENDPOINT": "https://dynamodb.ap-southeast-1.amazonaws.com", "E2E_S3_ADDR": "127.0.0.1:0"},
	} {
		if err := run(context.Background(), io.Discard, func(k string) string { return env[k] }); err == nil {
			t.Errorf("%s: run succeeded", name)
		}
	}
}

func TestRun_ServesUntilTheContextEnds(t *testing.T) {
	endpoint := os.Getenv("DYNAMODB_ENDPOINT")
	if endpoint == "" {
		t.Skip("DYNAMODB_ENDPOINT not set")
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	_ = free.Close()
	env := map[string]string{"DYNAMODB_ENDPOINT": endpoint, "E2E_S3_ADDR": "127.0.0.1:0", "E2E_ADDR": addr}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, io.Discard, func(k string) string { return env[k] }) }()

	// Wait until it serves, however long setting up the table takes.
	deadline := time.Now().Add(30 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/config.json") //nolint:noctx // a local test server
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		select {
		case err := <-done:
			t.Fatalf("run stopped before serving: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the server never answered")
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("run = %v, want nil when the context ends", err)
	}
}

func TestRun_FailsWhenTheAddressIsTaken(t *testing.T) {
	endpoint := os.Getenv("DYNAMODB_ENDPOINT")
	if endpoint == "" {
		t.Skip("DYNAMODB_ENDPOINT not set")
	}
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	env := map[string]string{"DYNAMODB_ENDPOINT": endpoint, "E2E_S3_ADDR": "127.0.0.1:0", "E2E_ADDR": taken.Addr().String()}
	if err := run(context.Background(), io.Discard, func(k string) string { return env[k] }); err == nil {
		t.Error("run on a taken address succeeded")
	}
}
