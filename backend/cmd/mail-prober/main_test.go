package main

import (
	"context"
	"testing"
)

func TestNewProber(t *testing.T) {
	t.Setenv("AWS_REGION", "ap-southeast-1")

	t.Setenv("PROBE_FROM", "")
	if _, err := newProber(context.Background()); err == nil {
		t.Error("newProber() without a sender returned nil error")
	}

	t.Setenv("PROBE_FROM", "no-reply@example.net")
	if p, err := newProber(context.Background()); err != nil || p.Client == nil || p.Now == nil || p.From != "no-reply@example.net" {
		t.Errorf("newProber() = %+v, %v; want a full prober", p, err)
	}
}
