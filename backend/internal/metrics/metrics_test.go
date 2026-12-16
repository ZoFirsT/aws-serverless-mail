package metrics

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestEmit_WritesOneEMFEventCloudWatchReads(t *testing.T) {
	var out strings.Builder
	log := slog.New(slog.NewJSONHandler(&out, nil))
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

	emitAt(context.Background(), log, at, "Sender", Count("MessagesSent", 1), Count("LocalCopies", 2), Bytes("AttachmentBytes", 2048))

	var event map[string]any
	if err := json.Unmarshal([]byte(out.String()), &event); err != nil {
		t.Fatalf("not one JSON line: %v: %s", err, out.String())
	}
	if event["Service"] != "Sender" || event["MessagesSent"] != float64(1) || event["LocalCopies"] != float64(2) || event["AttachmentBytes"] != float64(2048) {
		t.Errorf("values = %v", event)
	}
	meta, _ := event["_aws"].(map[string]any)
	if meta["Timestamp"] != float64(at.UnixMilli()) {
		t.Errorf("timestamp = %v, want %d", meta["Timestamp"], at.UnixMilli())
	}
	directives, _ := meta["CloudWatchMetrics"].([]any)
	if len(directives) != 1 {
		t.Fatalf("directives = %v", meta)
	}
	d, _ := directives[0].(map[string]any)
	want := `{"Dimensions":[["Service"]],"Metrics":[{"Name":"MessagesSent","Unit":"Count"},{"Name":"LocalCopies","Unit":"Count"},{"Name":"AttachmentBytes","Unit":"Bytes"}],"Namespace":"aws-serverless-mail"}`
	if got, _ := json.Marshal(d); string(got) != want {
		t.Errorf("directive =\n %s\nwant\n %s", got, want)
	}
}

func TestEmit_WritesNothingWithoutValuesOrALog(t *testing.T) {
	var out strings.Builder

	Emit(context.Background(), slog.New(slog.NewJSONHandler(&out, nil)), "Sender")
	Emit(context.Background(), nil, "Sender", Count("MessagesSent", 1))

	if out.Len() != 0 {
		t.Errorf("wrote %q, want nothing", out.String())
	}
}
