package panel

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/units"
	"math"
	"sort"
	"strings"
)

func buildTable(in *Input, f *frame.Frame) {
	var series []prom.Series
	for _, r := range in.Results {
		series = append(series, r...)
	}
	sets := make([]map[string]string, len(series))
	for i, s := range series {
		sets[i] = s.Labels
	}
	f.Warnings = append(f.Warnings, enrich(in.Plan.Enrich, in.Info, sets)...)
	info := in.Plan.Kind == catalog.KindInfo
	type col struct{ label, title string }
	var cols []col
	if len(in.Spec.Columns) > 0 {
		for _, c := range in.Spec.Columns {
			t := c.Title
			if t == "" {
				t = c.Label
			}
			cols = append(cols, col{c.Label, t})
		}
	} else {
		seen := map[string]bool{}
		hidden := labelpolicy.DisplayHidden(labelSource(in.Job), sets)
		for _, l := range sets {
			for _, k := range namingLabels(l, hidden) {
				seen[k] = true
			}
		}
		var labels []string
		for k := range seen {
			if len(sets) > 1 {
				first, varies := sets[0][k], false
				for _, l := range sets[1:] {
					if l[k] != first {
						varies = true
					}
				}
				if !varies && !info {
					continue
				}
			}
			labels = append(labels, k)
		}
		sort.Slice(labels, func(i, j int) bool {
			ri, rj := labelpolicy.Rank(labels[i]), labelpolicy.Rank(labels[j])
			if ri != rj {
				return ri < rj
			}
			return labels[i] < labels[j]
		})
		for _, l := range labels {
			cols = append(cols, col{l, l})
		}
		if !info {
			cols = append(cols, col{"value", "Value"})
		}
	}
	order := make([]int, len(series))
	for i := range order {
		order[i] = i
	}
	val := func(i int) float64 {
		if len(series[i].Points) == 0 {
			return math.Inf(-1)
		}
		return series[i].Points[len(series[i].Points)-1].V
	}
	if !info {
		sort.SliceStable(order, func(a, b int) bool { return val(order[a]) > val(order[b]) })
	}
	limit := 50
	if in.Spec.Top != nil {
		limit = in.Spec.Top.Count
	}
	if len(order) > limit {
		f.Limited = fmt.Sprintf("top %d of %d rows", limit, len(order))
		order = order[:limit]
	}
	t := &frame.Table{}
	for _, c := range cols {
		t.Columns = append(t.Columns, c.title)
	}
	unit, perSecond := f.Unit, f.PerSecond
	for _, i := range order {
		var row []string
		for _, c := range cols {
			if c.label == "value" {
				v := val(i)
				if f.Timestamp {
					row = append(row, units.Age(v, in.Now))
				} else {
					row = append(row, units.Format(v, unit, perSecond))
				}
				continue
			}
			row = append(row, sets[i][c.label])
		}
		t.Rows = append(t.Rows, row)
	}
	if info && in.Info == nil && in.Plan.Enrich == nil {
		sort.Slice(t.Rows, func(a, b int) bool { return strings.Join(t.Rows[a], "\x00") < strings.Join(t.Rows[b], "\x00") })
	}
	f.Kind = "table"
	f.Table = t
}
