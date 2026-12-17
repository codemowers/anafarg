package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/prom"
)

// Joins inherit the chart's omitted job, so they must expand to exact
// per-job selectors too instead of looking for a job named "*".
func TestOmittedJobExpandsInJoins(t *testing.T) {
	cat := &catalog.Catalog{Jobs: map[string]*catalog.Job{}, Families: map[string]map[string]*catalog.Family{}}
	metadata := map[string][]prom.Metadata{"node_load1": {{Type: "gauge"}}}
	for job, name := range map[string]string{"node": "node_load1", "ksm-a": "kube_node_info", "ksm-b": "kube_node_info"} {
		cat.Jobs[job] = &catalog.Job{Name: job, TenantLabel: "namespace"}
		cat.Families[job] = map[string]*catalog.Family{name: catalog.Infer(job, name, nil, metadata)}
	}
	for name, input := range map[string]string{
		"where":          `{"metric":{"name":"node_load1"},"where":{"info":"kube_node_info","keys":["node"]}}`,
		"enrich":         `{"metric":{"name":"node_load1"},"enrich":{"info":"kube_node_info","keys":["node"],"labels":["os_image"]}}`,
		"enrich sources": `{"metric":{"name":"node_load1"},"enrich":{"sources":[{"name":"kube_node_info"}],"keys":["node"],"labels":["os_image"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var spec v1alpha1.ChartSpec
			if err := json.Unmarshal([]byte(input), &spec); err != nil {
				t.Fatal(err)
			}
			req := &Request{Spec: &spec, Catalog: cat, Scope: Scope{Namespaces: []string{"shop"}}}
			plan, err := Compile(req)
			if err != nil {
				t.Fatal(err)
			}
			expr := plan.Queries[0].Expr
			if plan.Enrich != nil {
				expr = plan.Enrich.Expr
			}
			for _, job := range []string{`job="ksm-a"`, `job="ksm-b"`} {
				if !strings.Contains(expr, job) {
					t.Fatalf("missing exact %s selector: %s", job, expr)
				}
			}
			if strings.Contains(expr, `"*"`) {
				t.Fatalf("wildcard reached PromQL: %s", expr)
			}
			spec.Where, spec.Enrich = &v1alpha1.Where{Info: "missing_info", Keys: []string{"node"}}, nil
			if _, err := Compile(req); err == nil {
				t.Fatal("an undiscovered info metric must not drop the filter")
			}
		})
	}
}
