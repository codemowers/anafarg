package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/panel"
)

func TestDetailBreakdownsBeforeAggregation(t *testing.T) {
	for _, histogram := range []bool{false, true} {
		name := "container_cpu_usage_seconds_total"
		typ := "counter"
		inventory := name
		if histogram {
			name = "request_duration_seconds"
			typ = "histogram"
			inventory = name + "_bucket"
		}
		t.Run(typ, func(t *testing.T) {
			s, _ := newTestServer(t)
			now := time.Now().Truncate(time.Minute)
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				q := r.Form.Get("query")
				reply := func(data any) { _ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data}) }
				switch r.URL.Path {
				case "/api/v1/status/config":
					reply(map[string]string{"yaml": "global: {}"})
				case "/api/v1/targets":
					reply(map[string]any{"activeTargets": []any{map[string]any{"labels": map[string]string{"job": "kubelet"}, "scrapePool": "serviceMonitor/monitoring/kubelet/0"}}})
				case "/api/v1/metadata":
					reply(map[string]any{name: []any{map[string]string{"type": typ}}})
				case "/api/v1/labels":
					reply([]string{"__name__", "job", "namespace", "pod", "container", "le", "instance"})
				case "/api/v1/query":
					if strings.Contains(q, "count_over_time") {
						if !strings.Contains(q, `job="kubelet"`) || !strings.Contains(q, `namespace="team-a"`) || !strings.Contains(q, `container!=""`) {
							t.Error("source labels lost scope", q)
						}
						reply(map[string]any{"resultType": "vector", "result": []any{
							map[string]any{"metric": map[string]string{"job": "kubelet", "namespace": "team-a", "pod": "a", "container": "app", "instance": "clock-a"}, "value": []any{now.Unix(), "1"}},
							map[string]any{"metric": map[string]string{"job": "kubelet", "namespace": "team-a", "pod": "b", "container": "app", "instance": "clock-b"}, "value": []any{now.Unix(), "1"}},
						}})
					} else {
						reply(map[string]any{"resultType": "vector", "result": []any{map[string]any{"metric": map[string]string{"job": "kubelet", "__name__": inventory}, "value": []any{now.Unix(), "1"}}}})
					}
				case "/api/v1/query_range":
					if !strings.Contains(q, `job="kubelet"`) || !strings.Contains(q, `namespace="team-a"`) || !strings.Contains(q, `container!=""`) {
						t.Error("breakdown lost selector constraints", q)
					}
					row := func(labels map[string]string, value string) any {
						return map[string]any{"metric": labels, "values": [][]any{{now.Add(-time.Minute).Unix(), value}, {now.Unix(), value}}}
					}
					var rows []any
					switch {
					case strings.HasPrefix(q, "group by ("):
						rows = []any{row(map[string]string{"job": "kubelet", "namespace": "team-a", "pod": "a", "container": "app", "instance": "clock-a"}, "1"), row(map[string]string{"job": "kubelet", "namespace": "team-a", "pod": "b", "container": "app", "instance": "clock-b"}, "1")}
					case histogram:
						value, twice := "1", "2"
						if strings.Contains(q, `pod="b"`) || strings.Contains(q, `instance="clock-b"`) {
							value, twice = "2", "4"
						}
						rows = []any{row(map[string]string{"le": "0.1"}, value), row(map[string]string{"le": "+Inf"}, twice)}
					case strings.Contains(q, "sum by (job)"):
						rows = []any{row(map[string]string{"job": "kubelet"}, "3")}
					case strings.Contains(q, "sum by (pod)"):
						rows = []any{row(map[string]string{"pod": "a"}, "1"), row(map[string]string{"pod": "b"}, "2")}
					default:
						rows = []any{row(map[string]string{}, "3")}
					}
					reply(map[string]any{"resultType": "matrix", "result": rows})
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			s.Registry = &catalog.Registry{Resolver: catalog.StaticResolver{s.DefaultPrometheus.String(): backend.URL}, Timeout: time.Second}
			empty := ""
			spec := &v1alpha1.ChartSpec{Title: "Test", Metric: &v1alpha1.FamilyRef{Job: "kubelet", Name: name}, Aggregate: &v1alpha1.Aggregate{Op: "sum"}, Match: map[string]v1alpha1.Matcher{"container": {Ne: &empty}}}
			p := evalParams{Now: now, Range: time.Hour, Width: 800, Vars: map[string][]string{"namespace": {"team-a"}}}
			viewer := Viewer{Scope: compile.Scope{All: true}}
			fr := s.EvalChart(context.Background(), viewer, "test", spec, *s.DefaultPrometheus, panel.Style{}, p)
			if fr.Error != nil {
				t.Fatal(fr.Error)
			}
			if len(fr.Queries) == 0 {
				t.Fatal("detail expressions must not require an external Prometheus URL")
			}
			if histogram {
				request := httptest.NewRequest(http.MethodGet, "/?split=auto", nil)
				// Histograms split before pooling, including the automatic instance choice.
				result := s.chartDetailResult(request, viewer, spec, *s.DefaultPrometheus, panel.Style{}, p, fr, 800, 300, "auto")
				if result.Details == nil || len(result.Details.Groups) != 2 || len(result.Details.Split) != 1 || result.Details.Split[0] != "instance" {
					t.Fatal("missing histogram source labels")
				}
			}
			request := httptest.NewRequest(http.MethodGet, "/?split=pod", nil)
			result := s.chartDetailResult(request, viewer, spec, *s.DefaultPrometheus, panel.Style{}, p, fr, 800, 300, "test")
			if result.Details == nil || len(result.Details.Groups) != 2 {
				t.Fatalf("missing source split: %+v", result)
			}
			for i, group := range result.Details.Groups {
				if group.Labels["pod"] == "" || group.Title != "pod="+group.Labels["pod"] {
					t.Fatalf("split label value lost: %+v", group)
				}
				if group.Frame == nil || group.Frame.Error != nil || !strings.HasPrefix(group.Title, "pod=") {
					t.Fatalf("invalid child frame: %+v", group)
				}
				if histogram && (group.Frame.Heatmap == nil || group.Frame.Heatmap.Rates[0][0] != float64(i+1)) {
					t.Fatalf("histograms pooled before splitting: %+v", group.Frame)
				}
			}
			if !histogram {
				request = httptest.NewRequest(http.MethodGet, "/?split=none&stack-by=pod", nil)
				result = s.chartDetailResult(request, viewer, spec, *s.DefaultPrometheus, panel.Style{}, p, fr, 800, 300, "test")
				if result.Frame.Error != nil || !result.Frame.Stack || len(result.Frame.Lines) != 2 || result.Details.StackBy != "pod" {
					t.Fatalf("stacking failed: %+v", result)
				}
				if len(spec.Aggregate.By) != 0 || spec.Stack {
					t.Fatal("detail selection mutated installed spec")
				}
				request = httptest.NewRequest(http.MethodGet, "/?split=none&stack-by=job", nil)
				result = s.chartDetailResult(request, viewer, spec, *s.DefaultPrometheus, panel.Style{}, p, fr, 800, 300, "test")
				if result.Frame.Error != nil || !result.Frame.Stack || result.Details.StackBy != "job" || len(result.Frame.Lines) != 1 {
					t.Fatalf("job stack lost series: %+v", result)
				}
			}
		})
	}
}

// Rule-generated families such as ALERTS_FOR_STATE have no job label and are
// charted from all jobs; their source labels must still be offered.
func TestDetailBreakdownsForAllJobSources(t *testing.T) {
	s, _ := newTestServer(t)
	now := time.Now().Truncate(time.Minute)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		q := r.Form.Get("query")
		reply := func(data any) { _ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": data}) }
		switch r.URL.Path {
		case "/api/v1/status/config":
			reply(map[string]string{"yaml": "global: {}"})
		case "/api/v1/targets":
			reply(map[string]any{"activeTargets": []any{}})
		case "/api/v1/metadata":
			reply(map[string]any{})
		case "/api/v1/labels":
			if len(r.Form["match[]"]) == 0 || !strings.Contains(r.Form["match[]"][0], "ALERTS_FOR_STATE") {
				t.Error("label discovery skipped the all-job source", r.Form["match[]"])
			}
			reply([]string{"__name__", "alertname", "instance", "severity"})
		case "/api/v1/query":
			if strings.Contains(q, "count_over_time") {
				if !strings.Contains(q, `alertname="BlackboxProbeFailed"`) {
					t.Error("label values lost the alert filter", q)
				}
				reply(map[string]any{"resultType": "vector", "result": []any{
					map[string]any{"metric": map[string]string{"alertname": "BlackboxProbeFailed", "instance": "a", "severity": "critical"}, "value": []any{now.Unix(), "1"}},
					map[string]any{"metric": map[string]string{"alertname": "BlackboxProbeFailed", "instance": "b", "severity": "critical"}, "value": []any{now.Unix(), "1"}},
				}})
			} else {
				reply(map[string]any{"resultType": "vector", "result": []any{map[string]any{"metric": map[string]string{"__name__": "ALERTS_FOR_STATE"}, "value": []any{now.Unix(), "1"}}}})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()
	s.Registry = &catalog.Registry{Resolver: catalog.StaticResolver{s.DefaultPrometheus.String(): backend.URL}, Timeout: time.Second}
	spec := &v1alpha1.ChartSpec{Title: "Test", Metric: &v1alpha1.FamilyRef{Job: "*", Name: "ALERTS_FOR_STATE"}}
	p := evalParams{Now: now, Range: time.Hour, Width: 800, Vars: map[string][]string{"alertname": {"BlackboxProbeFailed"}}}
	labels, choices, err := s.sourceBreakdowns(context.Background(), Viewer{Scope: compile.Scope{All: true}}, spec, *s.DefaultPrometheus, p)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, label := range labels {
		if label.Name == "instance" && label.Count == 2 {
			found = true
		}
	}
	if !found || strings.Join(choices["instance"], ",") != "a,b" {
		t.Fatalf("all-job source labels missing: %+v %v", labels, choices)
	}
}
