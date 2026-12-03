package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/store"
)

func TestAlertsDashboard(t *testing.T) {
	st, err := store.NewFileStore("../../chart/files/alerts")
	if err != nil {
		t.Fatal(err)
	}
	if errs := st.Errors(); len(errs) > 0 {
		t.Fatal(errs)
	}
	cat := &catalog.Catalog{Jobs: map[string]*catalog.Job{}, Families: map[string]map[string]*catalog.Family{}}
	for _, job := range []string{"", "node", "kubelet"} {
		cat.Jobs[job] = &catalog.Job{Name: job, TenantLabel: "namespace"}
		cat.Families[job] = map[string]*catalog.Family{
			"ALERTS":           catalog.Infer(job, "ALERTS", nil, nil),
			"ALERTS_FOR_STATE": catalog.Infer(job, "ALERTS_FOR_STATE", nil, nil),
		}
	}
	if len(st.Dashboards()) != 1 {
		t.Fatalf("expected alerts dashboard, got %d", len(st.Dashboards()))
	}
	dashboard := st.Dashboards()[0]
	if dashboard.Name != "alerts" || dashboard.Spec.Layout.Stack[0].Heading != "Critical" {
		t.Fatal("critical section must come first")
	}
	s := &Server{Store: st}
	expanded := s.expand(context.Background(), dashboard)
	if len(expanded.Order) != 6 {
		t.Fatalf("expected state and duration charts for three severities: %+v", expanded.Order)
	}
	for _, id := range expanded.Order {
		pn := expanded.Panels[id]
		if pn.Error != "" || pn.Spec == nil {
			t.Fatalf("invalid panel %s: %+v", id, pn)
		}
		plan, err := compile.Compile(&compile.Request{Spec: pn.Spec, Catalog: cat, Scope: compile.Scope{Namespaces: []string{"shop"}}, Step: time.Minute})
		if err != nil {
			t.Fatalf("panel %s: %v", id, err)
		}
		if plan.Age || !strings.Contains(plan.Queries[0].Expr, `job=""`) || !tenantScoped(pn.Spec, cat) {
			t.Fatalf("panel %s must render scoped state or timestamp intervals across all jobs", id)
		}
		if pn.Spec.Aggregate == nil || len(pn.Spec.Aggregate.By) != 1 || pn.Spec.Aggregate.By[0] != "alertname" {
			t.Fatalf("panel %s must aggregate by alert name", id)
		}
		if pn.Spec.Details == nil || len(pn.Spec.Details.SplitBy) != 1 || pn.Spec.Details.SplitBy[0] != "alertname" {
			t.Fatalf("panel %s must offer drill-down by alert name", id)
		}
	}
}
