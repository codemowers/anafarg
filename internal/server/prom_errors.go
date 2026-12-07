package server

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

func logPrometheusQuery(ctx context.Context, chart, source, query string, instant bool, start, end time.Time, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	kind := "range"
	if instant {
		kind = "instant"
		start = end
	}
	slog.WarnContext(ctx, "Prometheus query failed", "chart", chart, "prometheus", source, "query_type", kind, "query", query, "start", start.UTC(), "end", end.UTC(), "error", err)
}
