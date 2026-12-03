package panel

import (
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/render"
)

func alertPlan(t *testing.T, metric string, render ...string) (*v1alpha1.ChartSpec, *compile.Plan) {
	t.Helper()
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "j", Name: metric}}
	if len(render) > 0 {
		spec.Render = render[0]
	}
	cat := &catalog.Catalog{
		Jobs:     map[string]*catalog.Job{"j": {Name: "j"}},
		Families: map[string]map[string]*catalog.Family{"j": {metric: catalog.Infer("j", metric, nil, nil)}},
	}
	plan, err := compile.Compile(&compile.Request{Spec: spec, Catalog: cat, Scope: compile.Scope{All: true}, Step: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.Queries[0].Expr, `job="j"`) {
		t.Fatalf("missing exact job restriction: %s", plan.Queries[0].Expr)
	}
	return spec, plan
}

func TestAlertsTimeline(t *testing.T) {
	spec, plan := alertPlan(t, "ALERTS")
	f := Build(&Input{
		Spec: spec, Plan: plan, Start: time.Unix(0, 0), End: time.Unix(300, 0), Step: time.Minute,
		Results: [][]prom.Series{{
			{Labels: prom.Labels{"job": "j", "alertname": "HighCPU", "alertstate": "pending"}, Points: []prom.Point{{T: 0, V: 1}}},
			{Labels: prom.Labels{"job": "j", "alertname": "HighCPU", "alertstate": "firing"}, Points: []prom.Point{{T: 60000, V: 1}, {T: 120000, V: 1}, {T: 240000, V: 1}}},
		}},
	})
	if f.States == nil || len(f.States.Rows) != 1 {
		t.Fatalf("expected one alert timeline: %+v", f)
	}
	row := f.States.Rows[0]
	if row.Current != "firing" || len(row.Segments) != 3 {
		t.Fatalf("expected pending, firing, gap, firing: %+v", row)
	}
	if row.Segments[0].State != "pending" || row.Segments[0].To != 60000 || row.Segments[1].State != "firing" || row.Segments[1].To != 180000 || row.Segments[2].From != 240000 {
		t.Fatalf("incorrect alert transitions: %+v", row.Segments)
	}
	for _, def := range f.States.Defs {
		want := map[string]string{"pending": "#e8a33d", "firing": "#e5484d"}[def.Name]
		if want == "" || def.Color != want {
			t.Fatalf("incorrect alert color: %+v", def)
		}
	}
}

func TestAlertActiveDuration(t *testing.T) {
	spec, plan := alertPlan(t, "ALERTS_FOR_STATE", "line")
	if !plan.Age || !strings.Contains(plan.Queries[0].Expr, "timestamp(ALERTS_FOR_STATE{") {
		t.Fatalf("expected timestamp age query: %+v", plan)
	}
	// Query results are elapsed seconds, already transformed by Prometheus.
	f := Build(&Input{
		Spec: spec, Plan: plan, Start: time.Unix(0, 0), End: time.Unix(180, 0), Step: time.Minute,
		Results: [][]prom.Series{{series(prom.Labels{"job": "j", "alertname": "HighCPU"}, 0, 60, 120)}},
	})
	if !f.Age || f.Timestamp || f.Unit != "seconds" || len(f.Lines) != 1 || f.Lines[0].Points[2].V != 120 {
		t.Fatalf("expected alert duration line: %+v", f)
	}
}

func TestAlertActiveBars(t *testing.T) {
	spec, plan := alertPlan(t, "ALERTS_FOR_STATE")
	if plan.Age || strings.Contains(plan.Queries[0].Expr, "timestamp(") {
		t.Fatalf("bars require original activation timestamps: %+v", plan)
	}
	f := Build(&Input{
		Spec: spec, Plan: plan, Start: time.Unix(30, 0), End: time.Unix(360, 0), Step: time.Minute,
		Results: [][]prom.Series{{{
			Labels: prom.Labels{"job": "j", "alertname": "HighCPU"},
			Points: []prom.Point{{T: 60000, V: 1}, {T: 120000, V: 1}, {T: 240000, V: 1}, {T: 300000, V: 270}},
		}}},
	})
	if f.States == nil || f.States.Runtime || f.Timestamp || f.Age || len(f.States.Rows) != 1 || len(f.Lines) != 0 {
		t.Fatalf("expected active interval bars: %+v", f)
	}
	segments := f.States.Rows[0].Segments
	if len(segments) != 3 {
		t.Fatalf("expected separate occurrences and a sample gap: %+v", segments)
	}
	if segments[0].From != 30000 || segments[0].Since != 1000 || segments[0].To != 180000 || segments[1].From != 240000 || segments[1].To != 270000 || segments[2].Since != 270000 || segments[2].To != 360000 {
		t.Fatalf("incorrect duration intervals: %+v", segments)
	}
	svg, _ := render.FrameSVG(f, 1200, 280, render.Options{Theme: render.ThemeByName("light")}, "alerts")
	if !strings.Contains(string(svg), ">2m59s</text>") || !strings.Contains(string(svg), ">1m30s</text>") {
		t.Fatalf("bars must contain full durations, including before the visible range: %s", svg)
	}
}

func TestAggregatedAlertFiringWinsPending(t *testing.T) {
	spec, plan := alertPlan(t, "ALERTS")
	spec.Aggregate = &v1alpha1.Aggregate{Op: "max", By: []string{"alertname"}}
	f := Build(&Input{
		Spec: spec, Plan: plan, Start: time.Unix(0, 0), End: time.Unix(60, 0), Step: time.Minute,
		Results: [][]prom.Series{{
			{Labels: prom.Labels{"alertname": "HighCPU", "alertstate": "pending"}, Points: []prom.Point{{T: 0, V: 1}}},
			{Labels: prom.Labels{"alertname": "HighCPU", "alertstate": "firing"}, Points: []prom.Point{{T: 0, V: 1}}},
		}},
	})
	if f.States == nil || len(f.States.Rows) != 1 || f.States.Rows[0].Current != "firing" {
		t.Fatalf("expected firing, got %+v", f.States)
	}
}
