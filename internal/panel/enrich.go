package panel

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/prom"
	"strconv"
	"strings"
)

// enrich adds info labels to every series whose keys match exactly one
// payload. Ambiguous keys and unmatched series are left unchanged.
func enrich(plan *compile.EnrichPlan, info []prom.Series, sets []map[string]string) []string {
	if plan == nil {
		return nil
	}
	key := func(l map[string]string) string {
		var b strings.Builder
		for _, k := range plan.Keys {
			b.WriteString(strconv.Quote(l[k]))
			b.WriteByte(',')
		}
		return b.String()
	}
	payloads := map[string]map[string]string{}
	ambiguous := map[string]bool{}
	for _, s := range info {
		k := key(s.Labels)
		p := map[string]string{}
		for _, l := range plan.Labels {
			p[l] = s.Labels[l]
		}
		if old, ok := payloads[k]; ok {
			if labelpolicy.MergeLabels(old, p) {
				ambiguous[k] = true
			}
		} else {
			payloads[k] = p
		}
	}
	matched, amb := 0, 0
	for _, set := range sets {
		k := key(set)
		if ambiguous[k] {
			amb++
			continue
		}
		p, ok := payloads[k]
		if !ok {
			continue
		}
		matched++
		for l, v := range p {
			if _, exists := set[l]; !exists {
				set[l] = v
			}
		}
	}
	var warnings []string
	if amb > 0 {
		warnings = append(warnings, fmt.Sprintf("enrichment ambiguous for %d series", amb))
	}
	if matched < len(sets) {
		warnings = append(warnings, fmt.Sprintf("enrichment matched %d of %d series", matched, len(sets)))
	}
	return warnings
}
