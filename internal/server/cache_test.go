package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/panel"
)

func TestStaleFrameDoesNotCrossViewerScope(t *testing.T) {
	now := time.Unix(1795700000, 0).Truncate(time.Minute)
	var fail atomic.Bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		var data any
		switch r.URL.Path {
		case "/api/v1/labels":
			data = []string{"__name__", "job", "node", "namespace", "secret"}
		case "/api/v1/query_range":
			data = map[string]any{"resultType": "matrix", "result": []any{
				map[string]any{"metric": map[string]string{"node": "a"}, "values": [][]any{{now.Unix(), "1"}}},
			}}
		case "/api/v1/query":
			data = map[string]any{"resultType": "vector", "result": []any{
				map[string]any{"metric": map[string]string{"node": "a", "namespace": "team-b", "secret": "private"}, "value": []any{now.Unix(), "1"}},
			}}
		default:
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data})
	}))
	defer backend.Close()
	ref := v1alpha1.ObjectRef{Namespace: "monitoring", Name: "prometheus"}
	s := &Server{
		Registry: &catalog.Registry{Resolver: catalog.StaticResolver{ref.String(): backend.URL}},
		Engine:   engine.New(engine.Limits{MaxSeries: 100, MaxPoints: 11000}),
	}
	cat := &catalog.Catalog{
		NamespaceLabel: "namespace",
		Jobs: map[string]*catalog.Job{
			"node":    {Name: "node"},
			"tenants": {Name: "tenants", TenantLabel: "namespace"},
		},
		Families: map[string]map[string]*catalog.Family{
			"node":    {"temperature": {Job: "node", Name: "temperature", Kind: catalog.KindLine}},
			"tenants": {"tenant_info": {Job: "tenants", Name: "tenant_info", Kind: catalog.KindInfo}},
		},
	}
	spec := &v1alpha1.ChartSpec{
		Metric: &v1alpha1.FamilyRef{Job: "node", Name: "temperature"},
		Enrich: &v1alpha1.Enrich{Job: "tenants", Info: "tenant_info", Keys: []string{"node"}, Labels: []string{"secret"}},
	}
	p := evalParams{Now: now, Range: time.Hour, Width: 600}
	broad := Viewer{Identity: &auth.Identity{User: "alice"}, Scope: compile.Scope{All: true}}
	first := s.evalChart(context.Background(), broad, "panel", spec, ref, panel.Style{}, p, cat)
	if first.Error != nil || len(first.Lines) != 1 || first.Lines[0].Labels["secret"] != "private" {
		t.Fatalf("could not populate enriched frame: %+v", first)
	}
	fail.Store(true)
	narrow := Viewer{Identity: broad.Identity, Scope: compile.Scope{Namespaces: []string{"team-a"}}}
	second := s.evalChart(context.Background(), narrow, "panel", spec, ref, panel.Style{}, p, cat)
	if second.Error == nil || second.Stale || len(second.Lines) != 0 {
		t.Fatalf("restricted viewer received another scope's cached frame: %+v", second)
	}
	// A transient outage still retains the last frame for its original scope.
	// Advance the instant query's alignment so it retries instead of using its cache.
	p.Now = now.Add(2 * time.Minute)
	third := s.evalChart(context.Background(), broad, "panel", spec, ref, panel.Style{}, p, cat)
	if !third.Stale || third.Error != nil {
		t.Fatalf("original viewer lost its stale fallback: %+v", third)
	}
}
