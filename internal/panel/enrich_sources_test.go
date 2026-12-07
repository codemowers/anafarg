package panel

import (
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/prom"
	"testing"
)

func TestComplementaryInfoSourcesMergeAndConflictsStayAmbiguous(t *testing.T) {
	plan := &compile.EnrichPlan{Keys: []string{"instance"}, Labels: []string{"name", "slot"}}
	info := []prom.Series{{Labels: prom.Labels{"instance": "one", "name": "Kitchen"}}, {Labels: prom.Labels{"instance": "one", "slot": "ota_0"}}}
	sets := []map[string]string{{"instance": "one"}}
	if warnings := enrich(plan, info, sets); len(warnings) != 0 || sets[0]["name"] != "Kitchen" || sets[0]["slot"] != "ota_0" {
		t.Fatalf("join failed: %v %v", sets, warnings)
	}
	info = append(info, prom.Series{Labels: prom.Labels{"instance": "one", "slot": "ota_1"}})
	sets = []map[string]string{{"instance": "one"}}
	if warnings := enrich(plan, info, sets); len(warnings) == 0 || sets[0]["slot"] != "" {
		t.Fatalf("ambiguous slot joined: %v %v", sets, warnings)
	}
}
