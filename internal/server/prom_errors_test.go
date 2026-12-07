package server

import (
	"bytes"
	"context"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/panel"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrometheusChartFailureIsLogged(t *testing.T) {
	s, fp := newTestServer(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/query_range" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"invalid test query"}`))
			return
		}
		fp.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	s.Registry = &catalog.Registry{Resolver: catalog.StaticResolver{s.DefaultPrometheus.String(): upstream.URL}, Timeout: time.Second}
	var output bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(old)
	chart, _ := s.Store.Chart("cpu")
	fr := s.EvalChart(context.Background(), Viewer{Scope: compile.Scope{All: true}}, "cpu", &chart.Spec, *s.DefaultPrometheus, panel.Style{}, evalParams{Now: time.Now(), Range: time.Hour, Width: 800})
	if len(fr.Queries) == 0 {
		t.Fatal("failed query is unavailable for inspection")
	}
	if fr.Error == nil {
		t.Fatal("upstream failure lost")
	}
	for _, want := range []string{"Prometheus query failed", `"chart":"cpu"`, `"prometheus":"monitoring/prometheus"`, "node_cpu_seconds_total", "invalid test query"} {
		if !strings.Contains(output.String(), want) {
			t.Fatalf("missing %q in log: %s", want, output.String())
		}
	}
}
