package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
)

func TestNewPurger(t *testing.T) {
	t.Setenv("AWS_REGION", "ap-southeast-1")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	t.Setenv("TABLE_NAME", "")
	if _, err := newPurger(context.Background(), log); err == nil {
		t.Error("newPurger() without a table returned nil error")
	}

	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	if p, err := newPurger(context.Background(), log); err != nil || p.Mail == nil || p.Now == nil || p.Log == nil {
		t.Errorf("newPurger() = %+v, %v; want a full purger", p, err)
	}
}
