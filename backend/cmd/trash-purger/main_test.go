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

	for _, missing := range []string{"TABLE_NAME", "USER_POOL_ID"} {
		t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
		t.Setenv("USER_POOL_ID", "pool")
		t.Setenv(missing, "")
		if _, err := newPurger(context.Background(), log); err == nil {
			t.Errorf("newPurger() without %s returned nil error", missing)
		}
	}

	t.Setenv("TABLE_NAME", "aws-serverless-mail-data")
	t.Setenv("USER_POOL_ID", "pool")
	if p, err := newPurger(context.Background(), log); err != nil || p.Mail == nil || p.Logins == nil || p.Now == nil || p.Log == nil {
		t.Errorf("newPurger() = %+v, %v; want a full purger", p, err)
	}
}
