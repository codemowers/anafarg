package compile

import (
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
)

func TestAllJobsExactSelectors(t *testing.T) {
	cat := &catalog.Catalog{Jobs: map[string]*catalog.Job{}, Families: map[string]map[string]*catalog.Family{}}
	for _, job := range []string{"", "node", "kubelet"} {
		cat.Jobs[job] = &catalog.Job{Name: job, TenantLabel: "namespace"}
		cat.Families[job] = map[string]*catalog.Family{"ALERTS": catalog.Infer(job, "ALERTS", nil, nil)}
	}
	request := &Request{Catalog: cat, Scope: Scope{Namespaces: []string{"shop"}}, Step: time.Minute,
		Spec: &v1alpha1.ChartSpec{Metric: &v1alpha1.FamilyRef{Job: "*", Name: "ALERTS"}},
	}
	p, err := Compile(request)
	if err != nil {
		t.Fatal(err)
	}
	expr := p.Queries[0].Expr
	if strings.Count(expr, `namespace=~"|shop"`) != 3 || strings.Count(expr, " or ") != 2 {
		t.Fatalf("all leaves must be namespace scoped: %s", expr)
	}
	for _, job := range []string{`job=""`, `job="node"`, `job="kubelet"`} {
		if !strings.Contains(expr, job) {
			t.Fatalf("missing exact %s selector: %s", job, expr)
		}
	}
	if err := Check(expr, cat, request.Scope); err != nil {
		t.Fatal(err)
	}
	cat.Jobs["kubelet"].TenancyUnknown = true
	if _, err := Compile(request); err == nil {
		t.Fatal("unknown tenancy in any expanded job must fail closed")
	}
	cat.Jobs["kubelet"].TenancyUnknown = false
	cat.Families["kubelet"]["ALERTS"].Kind = catalog.KindLine
	if _, err := Compile(request); err == nil {
		t.Fatal("conflicting semantics across jobs must be rejected")
	}
}
