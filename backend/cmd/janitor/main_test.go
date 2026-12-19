package main

import (
	"context"
	"log/slog"
	"testing"
)

func TestNewJanitor_RequiresItsSettings(t *testing.T) {
	t.Setenv("AWS_REGION", "ap-southeast-1")
	log := slog.New(slog.DiscardHandler)
	for _, missing := range []string{"TABLE_NAME", "BUCKET_NAME"} {
		t.Setenv("TABLE_NAME", "table")
		t.Setenv("BUCKET_NAME", "bucket")
		t.Setenv(missing, "")
		if _, err := newJanitor(context.Background(), log); err == nil {
			t.Errorf("newJanitor without %s returned no error", missing)
		}
	}

	t.Setenv("TABLE_NAME", "table")
	t.Setenv("BUCKET_NAME", "bucket")
	if j, err := newJanitor(context.Background(), log); err != nil || j.Bucket == nil || j.Records == nil || j.Now == nil {
		t.Errorf("newJanitor = %+v, %v", j, err)
	}
}
