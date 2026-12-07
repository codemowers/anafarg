package panel

import (
	"math"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/prom"
)

func series(labels prom.Labels, values ...float64) prom.Series {
	s := prom.Series{Labels: labels}
	for i, v := range values {
		s.Points = append(s.Points, prom.Point{T: int64(i) * 60000, V: v})
	}
	return s
}

func TestHeatmapDifferencesCumulativeBuckets(t *testing.T) {
	in := &Input{
		Spec: &v1alpha1.ChartSpec{},
		Plan: &compile.Plan{Kind: catalog.KindHeatmap, Unit: "seconds", Queries: []compile.Query{{}}},
		Results: [][]prom.Series{{
			series(prom.Labels{"le": "0.1"}, 1, 2),
			series(prom.Labels{"le": "1"}, 3, 2.0000000001),
			series(prom.Labels{"le": "+Inf"}, 4, 5),
		}},
		Step: time.Minute, Now: time.Now(),
	}
	f := Build(in)
	h := f.Heatmap
	if len(h.Bounds) != 2 || !h.Overflow {
		t.Fatalf("bounds %v overflow %v", h.Bounds, h.Overflow)
	}
	want := [][]float64{{1, 2, 1}, {2, 0, 3}}
	for i, row := range want {
		for j, v := range row {
			if math.Abs(h.Rates[i][j]-v) > 1e-6 {
				t.Fatalf("rates %v, want %v", h.Rates, want)
			}
		}
	}
}

func TestNamesDropConstantAndPlumbingLabels(t *testing.T) {
	sets := []map[string]string{
		{"job": "monitoring/node-exporter", "instance": "10.0.0.1:9100", "node": "a", "mode": "user", "namespace": "kube-system", "pod": "node-exporter-1"},
		{"job": "monitoring/node-exporter", "instance": "10.0.0.2:9100", "node": "b", "mode": "user", "namespace": "kube-system", "pod": "node-exporter-2"},
	}
	got := names(sets, nil, nil, "cpu")
	if got[0] != "a · node-exporter-1" {
		t.Fatalf("without target metadata pods stay: %v", got)
	}
	job := &catalog.Job{NodeScoped: true, TargetNodes: map[string]string{"node-exporter-1": "a", "node-exporter-2": "b"}}
	got = names(sets, job, nil, "cpu")
	if got[0] != "a" || got[1] != "b" {
		t.Fatalf("per-node exporter should be named by node: %v", got)
	}
}

func TestPerNodeExporterWithoutNodeLabel(t *testing.T) {
	job := &catalog.Job{NodeScoped: true, TargetNodes: map[string]string{"cilium-x": "m75q-1", "cilium-y": "m75q-2"}}
	sets := []map[string]string{
		{"pod": "cilium-x", "namespace": "kube-system", "instance": "[fd10::41]:9962"},
		{"pod": "cilium-y", "namespace": "kube-system", "instance": "[fd10::42]:9962"},
	}
	normalized := labelpolicy.Normalize(labelSource(job), sets)
	got := names(normalized, job, nil, "t")
	if got[0] != "m75q-1" || got[1] != "m75q-2" || normalized[0]["node"] != "m75q-1" {
		t.Fatalf("node should come from the scrape targets: %v %v", got, normalized[0])
	}
	if sets[0]["node"] != "" {
		t.Fatal("normalizing labels must not mutate source series")
	}
	// A DaemonSet reporting about other pods keeps their names.
	other := []map[string]string{{"pod": "api-1", "node": "m75q-1"}, {"pod": "api-2", "node": "m75q-1"}}
	if got := names(other, job, nil, "t"); got[0] != "api-1" {
		t.Fatalf("subject pods must stay: %v", got)
	}
}

func TestColorByIsStableAcrossCharts(t *testing.T) {
	mk := func(extra string) *Input {
		return &Input{
			Spec:  &v1alpha1.ChartSpec{Title: "x"},
			Plan:  &compile.Plan{Kind: catalog.KindLine, Queries: []compile.Query{{}}},
			Style: Style{ColorBy: []string{"node"}},
			Results: [][]prom.Series{{
				series(prom.Labels{"node": "worker-1", "x": extra}, 1),
				series(prom.Labels{"node": "worker-2", "x": extra}, 2),
			}},
			Step: time.Minute, Now: time.Now(),
		}
	}
	a, b := Build(mk("1")), Build(mk("2"))
	for i := range a.Lines {
		if a.Lines[i].Color != b.Lines[i].Color {
			t.Fatalf("colorBy must give the same node the same color")
		}
	}
	in := mk("1")
	in.Style.Colors = map[string]map[string]string{"node": {"worker-1": "#123456"}}
	if c := Build(in).Lines[0].Color; c != "#123456" {
		t.Fatalf("explicit color override ignored: %s", c)
	}
}

func TestAgePlan(t *testing.T) {
	in := &Input{
		Spec:    &v1alpha1.ChartSpec{Title: "last gc"},
		Plan:    &compile.Plan{Kind: catalog.KindLine, Unit: "seconds", Age: true, Family: &catalog.Family{Timestamp: true}, Queries: []compile.Query{{}}},
		Results: [][]prom.Series{{{Labels: prom.Labels{"instance": "a"}, Points: []prom.Point{{T: 100000, V: 30}}}}},
		Step:    time.Minute, Now: time.Now(),
	}
	f := Build(in)
	if !f.Age || f.Timestamp || f.Unit != "seconds" || f.Lines[0].Points[0].V != 30 {
		t.Fatalf("expected an age frame: %+v", f)
	}
}

func TestInstanceHiddenOnlyWhenOneToOne(t *testing.T) {
	oneToOneSets := []map[string]string{
		{"instance": "10.0.0.1:9100", "node": "a", "device": "sda"},
		{"instance": "10.0.0.1:9100", "node": "a", "device": "sdb"},
		{"instance": "10.0.0.2:9100", "node": "b", "device": "sda"},
	}
	got := names(oneToOneSets, nil, nil, "t")
	if got[0] != "a · sda" || got[2] != "b · sda" {
		t.Fatalf("instance should be hidden behind node: %v", got)
	}
	// Two exporters on one node: instance distinguishes them, so it stays.
	twoPerNode := []map[string]string{
		{"instance": "10.0.0.1:9100", "node": "a"},
		{"instance": "10.0.0.1:9200", "node": "a"},
	}
	got = names(twoPerNode, nil, nil, "t")
	if got[0] != "10.0.0.1:9100" || got[1] != "10.0.0.1:9200" {
		t.Fatalf("instance must stay when it is not one-to-one: %v", got)
	}
	// Pod-scoped exporters: pod names replace addresses.
	pods := []map[string]string{
		{"instance": "[fd10::1]:8080", "pod": "api-1", "namespace": "shop"},
		{"instance": "[fd10::2]:8080", "pod": "api-2", "namespace": "shop"},
	}
	got = names(pods, nil, nil, "t")
	if got[0] != "api-1" || got[1] != "api-2" {
		t.Fatalf("pod should replace instance: %v", got)
	}
	// Explicit legends are respected.
	if got = names(pods, nil, []string{"instance"}, "t"); got[0] != "[fd10::1]:8080" {
		t.Fatalf("explicit legend: %v", got)
	}
}

func TestMetersFullestFirst(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Aggregate: &v1alpha1.Aggregate{Op: "max", By: []string{"pvc"}},
		Meters: []v1alpha1.Meter{
			{Title: "Space", Used: &v1alpha1.FamilyRef{Name: "u"}, Capacity: v1alpha1.FamilyRef{Name: "c"}},
			{Title: "Inodes", Free: &v1alpha1.FamilyRef{Name: "f"}, Capacity: v1alpha1.FamilyRef{Name: "i"}},
		},
	}
	one := func(pvc string, v float64) prom.Series {
		return prom.Series{Labels: prom.Labels{"pvc": pvc}, Points: []prom.Point{{T: 1, V: v}}}
	}
	in := &Input{
		Spec: spec, Step: time.Minute, Now: time.Now(),
		Plan: &compile.Plan{Kind: compile.KindMeters, Instant: true, Queries: []compile.Query{
			{Meter: 0, MeterPart: "used", Role: "usage", Unit: "bytes"}, {Meter: 0, MeterPart: "capacity", Role: "capacity", Unit: "bytes"},
			{Meter: 1, MeterPart: "free", Role: "usage"}, {Meter: 1, MeterPart: "capacity", Role: "capacity"},
		}},
		Results: [][]prom.Series{
			{one("a", 10), one("b", 90)}, {one("a", 100), one("b", 100)},
			{one("a", 5), one("b", 90)}, {one("a", 100), one("b", 100)},
		},
	}
	f := Build(in)
	m := f.Meters
	// a: space 10% but inodes 95% (free 5 of 100); b: 90% and 10%.
	if m == nil || len(m.Rows) != 2 || m.Rows[0].Labels[0] != "a" {
		t.Fatalf("fullest first by the larger meter: %+v", m)
	}
	if math.Abs(m.Rows[0].Fullness-0.95) > 1e-9 || m.Rows[1].Fullness != 0.9 {
		t.Fatalf("ratios: %+v", m.Rows)
	}
	if m.Rows[1].Cells[0].Text != "90 B / 100 B" {
		t.Fatalf("text %q", m.Rows[1].Cells[0].Text)
	}
}

func TestRuntimeSlices(t *testing.T) {
	in := &Input{
		Spec:    &v1alpha1.ChartSpec{Legend: []string{"instance"}},
		Plan:    &compile.Plan{Kind: catalog.KindLine, Family: &catalog.Family{Timestamp: true, Runtime: true}, Queries: []compile.Query{{}}},
		Results: [][]prom.Series{{{Labels: prom.Labels{"instance": "a"}, Points: []prom.Point{{T: 100000, V: 50}, {T: 110000, V: 50}, {T: 120000, V: 115}, {T: 140000, V: 115}, {T: 150000, V: math.NaN()}}}}},
		Start:   time.UnixMilli(100000), End: time.UnixMilli(160000), Step: 10 * time.Second,
	}
	f := Build(in)
	if f.States == nil || !f.States.Runtime || f.Lines != nil {
		t.Fatalf("not a runtime timeline: %+v", f)
	}
	s := f.States.Rows[0].Segments
	if len(s) != 2 || s[0].From != 100000 || s[0].To != 115000 || s[0].Since != 50000 || s[1].From != 115000 || s[1].Since != 115000 || s[1].To != 150000 {
		t.Fatalf("restart and gap: %+v", s)
	}
	if s[0].Color != "#fde047" || s[1].Color != "#6ee7a0" {
		t.Fatal("latest lifetime must be green, previous yellow")
	}
}

func TestAutomaticFriendlyNames(t *testing.T) {
	sets := []map[string]string{
		{"name": "Kitchen", "hostname": "clock-kitchen", "instance": "10.0.0.1:80"},
		{"hostname": "clock-study", "instance": "10.0.0.2:80"},
		{"instance": "10.0.0.3:80"},
	}
	for _, hints := range [][]string{nil, {"name", "hostname", "instance"}} {
		got := names(sets, nil, hints, "clock")
		want := []string{"Kitchen", "clock-study", "10.0.0.3:80"}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%d: %q, want %q", i, got[i], want[i])
			}
		}
	}
	sets[1]["name"] = "Kitchen"
	if got := names(sets, nil, nil, "clock"); got[0] != "clock-kitchen" || got[1] != "clock-study" {
		t.Fatalf("duplicate names need unique hostnames: %v", got)
	}
	sets[1]["hostname"] = "clock-kitchen"
	if got := names(sets, nil, nil, "clock"); got[0] != "10.0.0.1:80" || got[1] != "10.0.0.2:80" {
		t.Fatalf("duplicate hostnames need instances: %v", got)
	}
}

func TestInstanceOnlyWhenItDistinguishesSeries(t *testing.T) {
	sets := []map[string]string{{"instance": "one", "device": "sda"}, {"instance": "two", "device": "sdb"}}
	if got := names(sets, nil, nil, "disk"); got[0] != "sda" || got[1] != "sdb" {
		t.Fatalf("redundant instance shown: %v", got)
	}
	sets[1]["device"] = "sda"
	if got := names(sets, nil, nil, "disk"); got[0] != "one" || got[1] != "two" {
		t.Fatalf("instance missing for overlapping series: %v", got)
	}
}
