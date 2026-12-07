package compile

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
)

func testCatalog() *catalog.Catalog {
	fam := func(job, name, kind, unit string) *catalog.Family {
		return &catalog.Family{Job: job, Name: name, Kind: kind, Unit: unit, Encoding: map[bool]string{true: "classic"}[kind == catalog.KindHeatmap]}
	}
	return &catalog.Catalog{
		ExternalLabels: map[string]string{"cluster": "lab", "region": "region-1"},
		Jobs: map[string]*catalog.Job{
			"node":               {Name: "node", ScrapeInterval: 30 * time.Second},
			"kubelet":            {Name: "kubelet", TenantLabel: "namespace", ScrapeInterval: 30 * time.Second},
			"kube-state-metrics": {Name: "kube-state-metrics", TenantLabel: "namespace"},
			"unknown":            {Name: "unknown", TenancyUnknown: true},
		},
		Families: map[string]map[string]*catalog.Family{
			"node": {
				"node_cpu_seconds_total":         fam("node", "node_cpu_seconds_total", catalog.KindRate, "seconds"),
				"node_memory_MemTotal_bytes":     fam("node", "node_memory_MemTotal_bytes", catalog.KindLine, "bytes"),
				"node_boot_time_seconds":         {Job: "node", Name: "node_boot_time_seconds", Kind: catalog.KindLine, Unit: "seconds", Timestamp: true, Runtime: true},
				"node_memory_MemAvailable_bytes": fam("node", "node_memory_MemAvailable_bytes", catalog.KindLine, "bytes"),
				"http_request_duration_seconds":  fam("node", "http_request_duration_seconds", catalog.KindHeatmap, "seconds"),
				"rpc_duration_seconds":           {Job: "node", Name: "rpc_duration_seconds", Kind: catalog.KindHeatmap, Unit: "seconds", Encoding: "native"},
			},
			"kubelet": {
				"container_cpu_usage_seconds_total": fam("kubelet", "container_cpu_usage_seconds_total", catalog.KindRate, "seconds"),
			},
			"kube-state-metrics": {
				"kube_node_info":        fam("kube-state-metrics", "kube_node_info", catalog.KindInfo, ""),
				"kube_pod_status_phase": fam("kube-state-metrics", "kube_pod_status_phase", catalog.KindState, ""),
			},
			"unknown": {"up": fam("unknown", "up", catalog.KindLine, "")},
		},
	}
}

func compileSpec(t *testing.T, spec *v1alpha1.ChartSpec, scope Scope, vars map[string][]string) *Plan {
	t.Helper()
	p, err := Compile(&Request{Spec: spec, Catalog: testCatalog(), Scope: scope, Step: time.Minute, Vars: vars})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	return p
}

func TestTenantScopeInjected(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Metric:    &v1alpha1.FamilyRef{Job: "kubelet", Name: "container_cpu_usage_seconds_total"},
		Aggregate: &v1alpha1.Aggregate{Op: "sum", By: []string{"namespace", "pod"}},
	}
	p := compileSpec(t, spec, Scope{Namespaces: []string{"shop", "a.b"}}, nil)
	want := `namespace=~"|shop|a\\.b"`
	if !strings.Contains(p.Queries[0].Expr, want) {
		t.Fatalf("expected tenant matcher %s in %s", want, p.Queries[0].Expr)
	}
	// Non-tenant jobs get no namespace matcher.
	spec = &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"}}
	p = compileSpec(t, spec, Scope{Namespaces: []string{"shop"}}, nil)
	if strings.Contains(p.Queries[0].Expr, "namespace") {
		t.Fatalf("node job must not be tenant-filtered: %s", p.Queries[0].Expr)
	}
	// All scope adds nothing.
	p = compileSpec(t, &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "kubelet", Name: "container_cpu_usage_seconds_total"}}, Scope{All: true}, nil)
	if strings.Contains(p.Queries[0].Expr, "namespace") {
		t.Fatalf("unexpected matcher: %s", p.Queries[0].Expr)
	}
}

func TestTenantScopeOnWhereAndEnrich(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"},
		Where:  &v1alpha1.Where{Info: "kube_node_info", Job: "kube-state-metrics", Keys: []string{"node"}},
		Enrich: &v1alpha1.Enrich{Info: "kube_node_info", Job: "kube-state-metrics", Keys: []string{"node"}, Labels: []string{"kernel_version"}},
	}
	p := compileSpec(t, spec, Scope{Namespaces: []string{"shop"}}, nil)
	if !strings.Contains(p.Queries[0].Expr, `kube_node_info{job="kube-state-metrics",namespace=~"|shop"}`) {
		t.Fatalf("where selector not scoped: %s", p.Queries[0].Expr)
	}
	if !strings.Contains(p.Enrich.Expr, `namespace=~"|shop"`) {
		t.Fatalf("enrich selector not scoped: %s", p.Enrich.Expr)
	}
}

func TestWhereFiltersBeforeAggregation(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Metric:    &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"},
		Where:     &v1alpha1.Where{Info: "kube_node_info", Job: "kube-state-metrics", Keys: []string{"node"}},
		Aggregate: &v1alpha1.Aggregate{Op: "sum"},
	}
	p := compileSpec(t, spec, Scope{All: true}, nil)
	expr := p.Queries[0].Expr
	if !strings.HasPrefix(expr, "sum by () ((rate(") || !strings.Contains(expr, "and on (node)") {
		t.Fatalf("where must apply inside the aggregation: %s", expr)
	}
}

func TestCheckRejectsUnscopedSelectors(t *testing.T) {
	cat := testCatalog()
	scope := Scope{Namespaces: []string{"shop"}}
	cases := map[string]string{
		"no job":           `sum(rate(container_cpu_usage_seconds_total[5m]))`,
		"regex job":        `up{job=~"kube.*"}`,
		"unknown job":      `up{job="other"}`,
		"tenant unscoped":  `container_cpu_usage_seconds_total{job="kubelet"}`,
		"tenant widened":   `container_cpu_usage_seconds_total{job="kubelet",namespace=~".*"}`,
		"join leaks":       `node_cpu_seconds_total{job="node"} * on (node) group_left kube_pod_info{job="kube-state-metrics"}`,
		"tenancy unknown":  `up{job="unknown"}`,
		"subquery no job":  `max_over_time(up[1h:1m])`,
		"two job matchers": `up{job="node",job="kubelet"}`,
	}
	for name, expr := range cases {
		err := Check(expr, cat, scope)
		var ae *AuthorizationError
		if !errors.As(err, &ae) {
			t.Errorf("%s: expected authorization error, got %v", name, err)
		}
	}
	ok := []string{
		`sum by (pod) (rate(container_cpu_usage_seconds_total{job="kubelet",namespace=~"|shop"}[5m]))`,
		`sum by (pod) (rate(container_cpu_usage_seconds_total{job="kubelet",namespace=~"|shop",namespace="shop"}[5m]))`,
		`node_cpu_seconds_total{job="node"}`,
	}
	for _, expr := range ok {
		if err := Check(expr, cat, scope); err != nil {
			t.Errorf("%s: unexpected error %v", expr, err)
		}
	}
}

func TestVariablesAndExternalLabels(t *testing.T) {
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"}}
	p := compileSpec(t, spec, Scope{All: true}, map[string][]string{"node": {"a", "b.c"}, "cluster": {"lab"}})
	if !strings.Contains(p.Queries[0].Expr, `node=~"a|b\\.c"`) {
		t.Fatalf("multi-value variable: %s", p.Queries[0].Expr)
	}
	if strings.Contains(p.Queries[0].Expr, "cluster") || p.OutOfScope != "" {
		t.Fatalf("matching external label must not add a matcher: %s %q", p.Queries[0].Expr, p.OutOfScope)
	}
	p = compileSpec(t, spec, Scope{All: true}, map[string][]string{"cluster": {"other"}})
	if p.OutOfScope == "" {
		t.Fatal("another cluster must be out of scope")
	}
}

func TestVariableSkippedWhenLabelAbsent(t *testing.T) {
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"}}
	p, err := Compile(&Request{Spec: spec, Catalog: testCatalog(), Scope: Scope{All: true}, Step: time.Minute,
		Vars:   map[string][]string{"pod": {"x"}},
		Labels: func(job, metric string) map[string]bool { return map[string]bool{"node": true, "mode": true} }})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.Queries[0].Expr, "pod") || len(p.Unfiltered) != 1 || p.Unfiltered[0] != "pod" {
		t.Fatalf("expected pod to be reported unfiltered: %s %v", p.Queries[0].Expr, p.Unfiltered)
	}
}

func TestCombineSeriesAndHeatmap(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Aggregate: &v1alpha1.Aggregate{Op: "sum", By: []string{"node"}},
		Series: []v1alpha1.SeriesRef{{Legend: "used", Combine: &v1alpha1.Combine{Op: "difference", Of: []v1alpha1.FamilyRef{
			{Job: "node", Name: "node_memory_MemTotal_bytes"}, {Job: "node", Name: "node_memory_MemAvailable_bytes"}}}}},
	}
	p := compileSpec(t, spec, Scope{All: true}, nil)
	if !strings.Contains(p.Queries[0].Expr, ") - (") || p.Unit != "bytes" {
		t.Fatalf("combine series: %s %s", p.Queries[0].Expr, p.Unit)
	}
	p = compileSpec(t, &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "http_request_duration_seconds"}}, Scope{All: true}, nil)
	if !strings.HasPrefix(p.Queries[0].Expr, "sum by (le) (rate(http_request_duration_seconds_bucket{") {
		t.Fatalf("heatmap: %s", p.Queries[0].Expr)
	}
	// Rate window is at least four scrape intervals.
	if !strings.Contains(p.Queries[0].Expr, "[120s]") {
		t.Fatalf("window: %s", p.Queries[0].Expr)
	}
}

func TestMatcherEscaping(t *testing.T) {
	spec := &v1alpha1.ChartSpec{
		Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"},
		Match:  map[string]v1alpha1.Matcher{"mode": v1alpha1.Eq(`a"} or up{job="x`)},
	}
	p := compileSpec(t, spec, Scope{All: true}, nil)
	if err := Check(p.Queries[0].Expr, testCatalog(), Scope{All: true}); err != nil {
		t.Fatalf("escaped value must stay one matcher: %v (%s)", err, p.Queries[0].Expr)
	}
	if _, err := Compile(&Request{Spec: &v1alpha1.ChartSpec{
		Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"},
		Match:  map[string]v1alpha1.Matcher{"job": v1alpha1.Eq("kubelet")},
	}, Catalog: testCatalog(), Scope: Scope{All: true}, Step: time.Minute}); err == nil {
		t.Fatal("matching on job must be rejected")
	}
}

func TestNativeHistogramQuery(t *testing.T) {
	p := compileSpec(t, &v1alpha1.ChartSpec{
		Metric:    &v1alpha1.FamilyRef{Job: "node", Name: "rpc_duration_seconds"},
		Aggregate: &v1alpha1.Aggregate{Op: "sum", By: []string{"node"}},
	}, Scope{All: true}, nil)
	if p.Queries[0].Expr != `sum by (node) (rate(rpc_duration_seconds{job="node"}[120s]))` {
		t.Fatalf("native heatmap: %s", p.Queries[0].Expr)
	}
}

func TestTimestampAge(t *testing.T) {
	p := compileSpec(t, &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_boot_time_seconds"}}, Scope{All: true}, nil)
	if p.Age || p.Queries[0].Expr != `node_boot_time_seconds{job="node"}` {
		t.Fatalf("age query: %v %s", p.Age, p.Queries[0].Expr)
	}
	p = compileSpec(t, &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_boot_time_seconds"}, View: "latest"}, Scope{All: true}, nil)
	if p.Age {
		t.Fatal("latest tables keep absolute timestamps shown as ages from now")
	}
}

func TestStateAggregationPreservesDecoder(t *testing.T) {
	cat := testCatalog()
	ready := "Ready"
	cat.Families["kube-state-metrics"]["kube_node_status_condition"] = &catalog.Family{Job: "kube-state-metrics", Name: "kube_node_status_condition", Kind: catalog.KindState, StateLabel: "status"}
	p, err := Compile(&Request{Spec: &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "kube-state-metrics", Name: "kube_node_status_condition"}, Match: map[string]v1alpha1.Matcher{"condition": {Eq: &ready}}, Aggregate: &v1alpha1.Aggregate{Op: "max", By: []string{"node"}}}, Catalog: cat, Scope: Scope{All: true}, Step: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Queries[0].Expr, "max by (node,status)") {
		t.Fatal(p.Queries[0].Expr)
	}
}

func strictLabels(job, metric string) map[string]bool {
	switch job {
	case "kubelet", "kube-state-metrics":
		if metric == "kube_node_info" {
			return map[string]bool{"node": true}
		}
		return map[string]bool{"namespace": true, "pod": true, "node": true}
	case "node":
		return map[string]bool{"instance": true, "cpu": true, "mode": true}
	}
	return nil
}

func TestStrictScope(t *testing.T) {
	scope := Scope{Namespaces: []string{"team-a"}, Strict: true}
	compileStrict := func(spec *v1alpha1.ChartSpec, labels Labels) (*Plan, error) {
		return Compile(&Request{Spec: spec, Catalog: testCatalog(), Scope: scope, Step: time.Minute, Labels: labels})
	}
	p, err := compileStrict(&v1alpha1.ChartSpec{
		Metric: &v1alpha1.FamilyRef{Job: "kubelet", Name: "container_cpu_usage_seconds_total"},
		Where:  &v1alpha1.Where{Job: "kube-state-metrics", Info: "kube_pod_status_phase", Keys: []string{"namespace", "pod"}},
	}, strictLabels)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range p.Queries {
		if strings.Contains(q.Expr, `namespace=~"|`) || strings.Count(q.Expr, `namespace=~"team-a"`) != 2 {
			t.Fatalf("expected the exact matcher on both selectors: %s", q.Expr)
		}
	}
	forbidden := []*v1alpha1.ChartSpec{
		{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"}},
		{
			Metric: &v1alpha1.FamilyRef{Job: "kubelet", Name: "container_cpu_usage_seconds_total"},
			Enrich: &v1alpha1.Enrich{Job: "kube-state-metrics", Info: "kube_node_info", Keys: []string{"node"}, Labels: []string{"node"}},
		},
	}
	for _, spec := range forbidden {
		var ae *AuthorizationError
		if _, err := compileStrict(spec, strictLabels); !errors.As(err, &ae) {
			t.Fatalf("expected a forbidden chart, got %v", err)
		}
	}
	// Unknown labels fail closed.
	var ae *AuthorizationError
	if _, err := compileStrict(&v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "kubelet", Name: "container_cpu_usage_seconds_total"}}, nil); !errors.As(err, &ae) {
		t.Fatalf("expected unknown labels to be forbidden, got %v", err)
	}
	// A strict selector without the exact matcher fails the check, and so
	// does the lenient form.
	for _, expr := range []string{
		`container_cpu_usage_seconds_total{job="kubelet"}`,
		`container_cpu_usage_seconds_total{job="kubelet",namespace=~"|team-a"}`,
		`node_cpu_seconds_total{job="node"}`,
	} {
		if err := Check(expr, testCatalog(), scope); !errors.As(err, &ae) {
			t.Fatalf("expected %s to be rejected, got %v", expr, err)
		}
	}
	if Scope.Key(scope) == Scope.Key(Scope{Namespaces: []string{"team-a"}}) {
		t.Fatal("strict and lenient scopes must not share cache keys")
	}
}

func TestMultiInfoEnrichmentScopesEverySource(t *testing.T) {
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "node_cpu_seconds_total"}, Enrich: &v1alpha1.Enrich{Sources: []v1alpha1.FamilyRef{{Job: "kube-state-metrics", Name: "kube_node_info"}, {Job: "kube-state-metrics", Name: "kube_pod_status_phase"}}, Keys: []string{"node"}, Labels: []string{"kernel_version"}}}
	p := compileSpec(t, spec, Scope{Namespaces: []string{"shop"}}, nil)
	if strings.Count(p.Enrich.Expr, `namespace=~"|shop"`) != 2 || !strings.Contains(p.Enrich.Expr, " or ") {
		t.Fatalf("source escaped scope: %s", p.Enrich.Expr)
	}
}

func TestExplicitDurationMappingCanInterpretUntypedScalars(t *testing.T) {
	cat := testCatalog()
	cat.Families["node"]["sample_fresh"] = &catalog.Family{Job: "node", Name: "sample_fresh", Kind: catalog.KindUnsupported, Untyped: true}
	spec := &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "node", Name: "sample_fresh"}, Render: "duration", Duration: &v1alpha1.Duration{Values: []v1alpha1.DurationValue{{Value: 1, Label: "Fresh"}, {Value: 0, Label: "Stale"}}}}
	p, err := Compile(&Request{Spec: spec, Catalog: cat, Scope: Scope{All: true}, Step: time.Minute})
	if err != nil || p.Kind != catalog.KindLine {
		t.Fatalf("explicit mapping rejected: %v", err)
	}
	spec.Render = ""
	spec.Duration = nil
	if _, err := Compile(&Request{Spec: spec, Catalog: cat, Scope: Scope{All: true}, Step: time.Minute}); err == nil {
		t.Fatal("untyped scalar inferred without explicit interpretation")
	}
}
