package panel

import (
	"math"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
)

func TestGaugeValueDurations(t *testing.T) {
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "scrape", Name: "up"}, Render: "duration", Duration: &v1alpha1.Duration{Values: []v1alpha1.DurationValue{
		{Value: 1, Label: "Up", Color: "#2fb990"}, {Value: 0, Label: "Down", Color: "#e5484d"},
	}}, StateOrder: []string{"Down", "Up"}}
	cat := &catalog.Catalog{Jobs: map[string]*catalog.Job{"scrape": {Name: "scrape"}}, Families: map[string]map[string]*catalog.Family{"scrape": {"up": catalog.Infer("scrape", "up", nil, nil)}}}
	plan, err := compile.Compile(&compile.Request{Spec: spec, Catalog: cat, Scope: compile.Scope{All: true}, Step: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	f := Build(&Input{Spec: spec, Plan: plan, Start: time.Unix(0, 0), End: time.Unix(600, 0), Step: time.Minute, Results: [][]prom.Series{{
		{Labels: prom.Labels{"job": "scrape", "instance": "one"}, Points: []prom.Point{{T: 0, V: 1}, {T: 60000, V: 1}, {T: 120000, V: 0}, {T: 240000, V: 0}, {T: 300000, V: math.NaN()}, {T: 360000, V: 0}, {T: 420000, V: 2}, {T: 480000, V: 0}}},
	}}})
	if f.States == nil || f.Kind != catalog.KindState || len(f.States.Rows) != 1 {
		t.Fatalf("missing intervals: %+v", f)
	}
	row := f.States.Rows[0]
	if row.Current != "Down" || len(row.Segments) != 5 {
		t.Fatalf("gaps/nonmatches merged: %+v", row)
	}
	first := row.Segments[0]
	if first.From != 0 || first.To != 120000 || first.State != "Up" {
		t.Fatalf("incorrect run: %+v", first)
	}
	if f.States.Defs[0].Color != "#2fb990" || f.States.Defs[1].Color != "#e5484d" {
		t.Fatal("value colors lost")
	}
	// Arbitrary status gauges can match only one selected value, including zero.
	spec.Duration.Values = spec.Duration.Values[1:]
	f = Build(&Input{Spec: spec, Plan: plan, Start: time.Unix(0, 0), End: time.Unix(120, 0), Step: time.Minute, Results: [][]prom.Series{{{Labels: prom.Labels{"instance": "one"}, Points: []prom.Point{{T: 0, V: 1}, {T: 60000, V: 0}}}}}})
	if got := f.States.Rows[0].Segments; len(got) != 1 || got[0].From != 60000 {
		t.Fatalf("selected value not respected: %+v", got)
	}
	spec.Duration.Values = append(spec.Duration.Values, spec.Duration.Values[0])
	if err := spec.Validate(); err == nil {
		t.Fatal("duplicate values accepted")
	}
}
