// Package metrics writes business metrics as CloudWatch Embedded Metric
// Format (EMF) log events (#25): CloudWatch Logs turns each into metrics,
// with no API call and no extra permission.
package metrics

import (
	"context"
	"log/slog"
	"time"
)

// Namespace holds every metric of the platform.
const Namespace = "aws-serverless-mail"

// Value is one metric of an event.
type Value struct {
	Name string
	Unit string
	N    float64
}

// Count is a number of things.
func Count(name string, n int) Value {
	return Value{Name: name, Unit: "Count", N: float64(n)}
}

// Bytes is a size.
func Bytes(name string, n int64) Value {
	return Value{Name: name, Unit: "Bytes", N: float64(n)}
}

type metricDef struct {
	Name string `json:"Name"`
	Unit string `json:"Unit"`
}

type directive struct {
	Namespace  string      `json:"Namespace"`
	Dimensions [][]string  `json:"Dimensions"`
	Metrics    []metricDef `json:"Metrics"`
}

type emfMeta struct {
	Timestamp         int64       `json:"Timestamp"`
	CloudWatchMetrics []directive `json:"CloudWatchMetrics"`
}

// Emit writes the values as one event of the service (Ingest, Sender, ...),
// its metrics' one dimension. Nothing is written without a log or values.
func Emit(ctx context.Context, log *slog.Logger, service string, values ...Value) {
	emitAt(ctx, log, time.Now(), service, values...)
}

func emitAt(ctx context.Context, log *slog.Logger, at time.Time, service string, values ...Value) {
	if log == nil || len(values) == 0 {
		return
	}
	defs := make([]metricDef, len(values))
	attrs := make([]slog.Attr, 0, len(values)+2)
	for i, v := range values {
		defs[i] = metricDef{Name: v.Name, Unit: v.Unit}
		attrs = append(attrs, slog.Float64(v.Name, v.N))
	}
	meta := emfMeta{
		Timestamp:         at.UnixMilli(),
		CloudWatchMetrics: []directive{{Namespace: Namespace, Dimensions: [][]string{{"Service"}}, Metrics: defs}},
	}
	attrs = append(attrs, slog.Any("_aws", meta), slog.String("Service", service))
	log.LogAttrs(ctx, slog.LevelInfo, "metrics", attrs...)
}
