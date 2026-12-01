package server

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/prometheus/prometheus/promql/parser"
)

func TestLastSampleForEmptyChart(t *testing.T) {
	for _, scenario := range []string{"historical", "zero-current", "no-history", "query-error", "probe-warning", "wrong-model", "sparse-miss", "nonfinite"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Unix(1795700000, 0).Truncate(time.Minute)
			last := now.Add(-3 * time.Hour).Add(-7 * time.Second)
			var probes atomic.Int32
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.ParseForm()
				q := r.Form.Get("query")
				reply := func(data any) { json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data}) }
				vector := func(rows []any) { reply(map[string]any{"resultType": "vector", "result": rows}) }
				number := func(key string) time.Time {
					value, _ := strconv.ParseFloat(r.Form.Get(key), 64)
					return time.UnixMilli(int64(math.Round(value * 1000)))
				}
				switch r.URL.Path {
				case "/api/v1/status/config":
					reply(map[string]string{"yaml": "global: {}"})
				case "/api/v1/targets":
					reply(map[string]any{"activeTargets": []any{}})
				case "/api/v1/metadata":
					reply(map[string]any{"events_total": []map[string]string{{"type": "counter"}}})
				case "/api/v1/targets/metadata":
					reply([]any{})
				case "/api/v1/label/__name__/values":
					selector := strings.Join(r.Form["match[]"], ",")
					if !strings.Contains(selector, `job="workers"`) || !strings.Contains(selector, `model=~"wanted"`) {
						t.Error("historical discovery lost exact job or selected model", selector)
					}
					if scenario == "no-history" || scenario == "wrong-model" {
						reply([]string{})
						return
					}
					reply([]string{"events_total"})
				case "/api/v1/labels":
					reply([]string{"__name__", "job", "namespace", "model"})
				case "/api/v1/query_range":
					if !strings.Contains(q, `model="wanted"`) {
						t.Error("range query lost selected model", q)
					}
					if scenario == "query-error" {
						http.Error(w, "upstream broken", 503)
						return
					}
					rows := []any{}
					if number("end").Before(now.Add(-time.Hour)) {
						t.Error("queried an older chart window")
					}
					if scenario == "zero-current" {
						value := "0"
						rows = append(rows, map[string]any{"metric": map[string]string{"model": "wanted"}, "values": [][]any{{float64(number("end").Add(-time.Minute).Unix()), value}, {float64(number("end").Unix()), value}}})
					}
					reply(map[string]any{"resultType": "matrix", "result": rows})
				case "/api/v1/query":
					if strings.Contains(q, "group by") || strings.Contains(q, "smartmon_") {
						vector([]any{})
						return
					}
					if !strings.Contains(q, `job="workers"`) || !strings.Contains(q, `model="wanted"`) {
						t.Error("historical probe lost scope", q)
					}
					probes.Add(1)
					if scenario == "probe-warning" {
						json.NewEncoder(w).Encode(map[string]any{"status": "success", "warnings": []string{"partial response"}, "data": map[string]any{"resultType": "vector", "result": []any{}}})
						return
					}
					ast, err := parser.NewParser(parser.Options{}).ParseExpr(q)
					if err != nil {
						t.Error(err)
						http.Error(w, err.Error(), 400)
						return
					}
					var span, resolution time.Duration
					parser.Inspect(ast, func(n parser.Node, _ []parser.Node) error {
						if m, ok := n.(*parser.SubqueryExpr); ok {
							span, resolution = m.Range, m.Step
						}
						return nil
					})
					end := number("time")
					present := last.After(end.Add(-span)) && !last.After(end)
					rows := []any{}
					if present && scenario != "sparse-miss" {
						at, value := last, "9"
						if resolution > 15*time.Second {
							if span != 24*time.Hour || resolution != 5*time.Minute {
								t.Error("wide query must be sparse and bounded", span, resolution)
							}
							at = last.Truncate(resolution)
						} else if span > 10*time.Minute {
							t.Error("fine query must remain near the last coarse result", span)
						}
						if scenario == "nonfinite" {
							value = "NaN"
						}
						rows = append(rows, map[string]any{"metric": map[string]string{"job": "workers", "model": "wanted"}, "values": [][]any{{float64(at.UnixMilli()) / 1000, value}}})
					}
					reply(map[string]any{"resultType": "matrix", "result": rows})
				default:
					t.Error("unexpected Prometheus request", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			ref := v1alpha1.ObjectRef{Namespace: "monitoring", Name: "prometheus"}
			s := &Server{Registry: &catalog.Registry{Resolver: catalog.StaticResolver{ref.String(): backend.URL}}, Engine: engine.New(engine.Limits{MaxSeries: 50, MaxPoints: 2000}), MaxRange: 30 * 24 * time.Hour}
			spec := &v1alpha1.ChartSpec{Title: "Worker requests", Metric: &v1alpha1.FamilyRef{Job: "workers", Name: "events_total"}}
			p := evalParams{Range: time.Hour, Width: 800, Now: now, Vars: map[string][]string{"model": {"wanted"}}}
			got := s.EvalChart(context.Background(), Viewer{Scope: compile.Scope{All: true}}, "worker", spec, ref, panel.Style{}, p)
			switch scenario {
			case "historical":
				if got.Error != nil || got.NoData == nil || !got.NoMatch || frameHasData(got) || got.NoData.LastAvailable != last.UnixMilli() || got.End != now.UnixMilli() {
					t.Fatalf("incorrect empty frame: %+v; error=%+v", got, got.Error)
				}
				if got.NoData.SelectedEnd != now.UnixMilli() || got.End-got.Start != time.Hour.Milliseconds() {
					t.Fatal("changed dashboard selection or range", got)
				}
				if probes.Load() != 2 {
					t.Fatal("unbounded history lookup", probes.Load())
				}
			case "zero-current":
				if got.Error != nil || got.NoData != nil || probes.Load() != 0 || !frameHasData(got) {
					t.Fatalf("zero values triggered fallback: %+v", got)
				}
			case "no-history", "wrong-model", "sparse-miss", "nonfinite":
				if got.Error != nil || !got.NoMatch || got.NoData == nil || got.NoData.LastAvailable != 0 {
					t.Fatalf("fabricated last sample time: %+v", got)
				}
			case "query-error", "probe-warning":
				if got.Error == nil || got.NoData != nil {
					t.Fatalf("upstream failure became no data: %+v", got)
				}
			}
		})
	}
}

func TestHistoricalSelectorCannotBroadenScope(t *testing.T) {
	cat := &catalog.Catalog{NamespaceLabel: "namespace", Jobs: map[string]*catalog.Job{}, ExternalLabels: map[string]string{"cluster": "one"}}
	scope := compile.Scope{Strict: true, Namespaces: []string{"team-a"}}
	selector, err := historicalSelector(cat, scope, "agents/workers", "events_total", map[string]v1alpha1.Matcher{}, map[string][]string{"model": {"a.b"}, "cluster": {"one"}})
	if err != nil {
		t.Fatal(err)
	}
	cat.Jobs["agents/workers"] = &catalog.Job{Name: "agents/workers", TenantLabel: "namespace"}
	if err := compile.Check(selector, cat, scope); err != nil {
		t.Fatal(err, selector)
	}
	if !strings.Contains(selector, `namespace=~"team-a"`) || !strings.Contains(selector, `model=~"a\\.b"`) {
		t.Fatal(selector)
	}
	if _, err := historicalSelector(&catalog.Catalog{}, scope, "workers", "events_total", nil, nil); err == nil {
		t.Fatal("unknown tenancy allowed")
	}
	selected := withSelectedLabels(map[string]bool{"namespace": true}, map[string][]string{"model": {"missing"}})
	if !selected["model"] {
		t.Fatal("missing selected model was dropped")
	}
}

// An exporter that stops exposing a family also takes its Prometheus metadata
// with it. A retained family without a typing naming convention is then only
// chartable through the type the chart declares.
func TestLastSampleUsesDeclaredTypeWithoutMetadata(t *testing.T) {
	for _, declared := range []string{"", "line", "heatmap"} {
		t.Run("type="+declared, func(t *testing.T) {
			now := time.Unix(1795700000, 0).Truncate(time.Minute)
			last := now.Add(-5 * time.Hour)
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				r.ParseForm()
				q := r.Form.Get("query")
				reply := func(data any) { json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data}) }
				switch r.URL.Path {
				case "/api/v1/status/config":
					reply(map[string]string{"yaml": "global: {}"})
				case "/api/v1/targets":
					reply(map[string]any{"activeTargets": []any{}})
				case "/api/v1/metadata":
					reply(map[string]any{})
				case "/api/v1/targets/metadata":
					reply([]any{})
				case "/api/v1/label/__name__/values":
					reply([]string{"pbs_used"})
				case "/api/v1/labels":
					reply([]string{"__name__", "job", "datastore"})
				case "/api/v1/query_range":
					reply(map[string]any{"resultType": "matrix", "result": []any{}})
				case "/api/v1/query":
					if strings.Contains(q, "group by") || strings.Contains(q, "smartmon_") {
						reply(map[string]any{"resultType": "vector", "result": []any{}})
						return
					}
					ast, err := parser.NewParser(parser.Options{}).ParseExpr(q)
					if err != nil {
						t.Error(err)
						http.Error(w, err.Error(), 400)
						return
					}
					var span, resolution time.Duration
					parser.Inspect(ast, func(n parser.Node, _ []parser.Node) error {
						if m, ok := n.(*parser.SubqueryExpr); ok {
							span, resolution = m.Range, m.Step
						}
						return nil
					})
					value, _ := strconv.ParseFloat(r.Form.Get("time"), 64)
					end := time.UnixMilli(int64(math.Round(value * 1000)))
					rows := []any{}
					if last.After(end.Add(-span)) && !last.After(end) {
						at := last
						if resolution > 15*time.Second {
							at = last.Truncate(resolution)
						}
						rows = append(rows, map[string]any{"metric": map[string]string{"job": "pbs", "datastore": "main"}, "values": [][]any{{float64(at.UnixMilli()) / 1000, "42"}}})
					}
					reply(map[string]any{"resultType": "matrix", "result": rows})
				default:
					t.Error("unexpected Prometheus request", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			ref := v1alpha1.ObjectRef{Namespace: "monitoring", Name: "prometheus"}
			s := &Server{Registry: &catalog.Registry{Resolver: catalog.StaticResolver{ref.String(): backend.URL}}, Engine: engine.New(engine.Limits{MaxSeries: 50, MaxPoints: 2000}), MaxRange: 30 * 24 * time.Hour}
			spec := &v1alpha1.ChartSpec{Title: "Datastore usage", Metric: &v1alpha1.FamilyRef{Job: "pbs", Name: "pbs_used", Type: declared}}
			p := evalParams{Range: time.Hour, Width: 800, Now: now}
			got := s.EvalChart(context.Background(), Viewer{Scope: compile.Scope{All: true}}, "pbs", spec, ref, panel.Style{}, p)
			if declared == "line" {
				if got.Error != nil || got.NoData == nil || got.NoData.LastAvailable != last.UnixMilli() {
					t.Fatalf("declared type did not find the retained family's last sample: %+v; error=%+v", got, got.Error)
				}
				return
			}
			if got.Error == nil || !strings.Contains(got.Error.Message, "unsupported") {
				t.Fatalf("untyped retained family was looked up without a usable declared type: %+v", got)
			}
		})
	}
}
