package panel

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/presentation"
	"github.com/codemowers/anafarg/internal/prom"
	"math"
	"sort"
	"strings"
)

func toPoints(ps []prom.Point) []frame.Point {
	out := make([]frame.Point, len(ps))
	for i, p := range ps {
		out[i] = frame.Point{T: p.T, V: p.V}
	}
	return out
}

func lastValue(ps []frame.Point) float64 {
	for i := len(ps) - 1; i >= 0; i-- {
		if !math.IsNaN(ps[i].V) {
			return ps[i].V
		}
	}
	return math.Inf(-1)
}

func buildLines(in *Input, f *frame.Frame) {
	var sets []map[string]string
	var raw []frame.Line
	var explicit []string
	var groups []int
	for qi, result := range in.Results {
		query := in.Plan.Queries[qi]
		for _, s := range result {
			labels := map[string]string(s.Labels)
			sets = append(sets, labels)
			pts := toPoints(s.Points)
			if query.Role.Mirrored() {
				for k := range pts {
					pts[k].V = -pts[k].V
				}
			}
			raw = append(raw, frame.Line{Key: fmt.Sprintf("%d:%s", qi, s.Labels.Key()), Labels: labels, Source: qi, BaseName: query.Legend, Role: query.Role, Dashed: query.Dashed, Fill: query.Fill, GroupBy: query.GroupBy, Points: pts})
			color := query.Color
			if color == "" && query.Role.Palette() != "" {
				var identity []string
				for _, label := range colorBy(in) {
					identity = append(identity, labels[label])
				}
				if len(identity) == 0 {
					identity = []string{labelKey(labels)}
				}
				color = frame.PaletteColor(query.Role.Palette(), strings.Join(identity, "\x00"))
			}
			if color == "" && (query.Role != presentation.Usage || len(result) == 1) {
				color = query.Role.Color()
			}
			explicit = append(explicit, color)
			groups = append(groups, qi)
		}
	}
	f.Warnings = append(f.Warnings, enrich(in.Plan.Enrich, in.Info, sets)...)

	// Names: per query legend, plus distinguishing labels within a query.
	multiQuery := len(in.Plan.Queries) > 1
	for qi := range in.Plan.Queries {
		var idx []int
		var subsets []map[string]string
		for i, g := range groups {
			if g == qi {
				idx = append(idx, i)
				subsets = append(subsets, sets[i])
			}
		}
		fallback := f.Title
		if multiQuery {
			fallback = in.Plan.Queries[qi].Legend
		}
		ns := names(subsets, in.Job, in.Spec.Legend, fallback)
		// A lone series still says which group it is.
		if len(idx) == 1 && len(in.Spec.Legend) == 0 {
			if group := raw[idx[0]].Group(); group != "" {
				ns[0] = group
			}
		}
		for j, i := range idx {
			name := ns[j]
			if multiQuery && name != fallback {
				name = in.Plan.Queries[qi].Legend + " · " + name
			}
			raw[i].Name = name
		}
	}

	if in.Spec.HideZero {
		var lines []frame.Line
		var ex []string
		for i, line := range raw {
			nonzero := false
			for _, p := range line.Points {
				if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) && p.V != 0 {
					nonzero = true
					break
				}
			}
			if nonzero {
				lines = append(lines, line)
				ex = append(ex, explicit[i])
			}
		}
		raw, explicit = lines, ex
	}
	raw, explicit = reduceLines(in, f, raw, explicit)
	assignColors(in, raw, explicit)
	sort.SliceStable(raw, func(a, b int) bool {
		if (raw[a].Synthetic == "others") != (raw[b].Synthetic == "others") {
			return raw[b].Synthetic == "others"
		}
		if raw[a].Dashed != raw[b].Dashed {
			return !raw[a].Dashed
		}
		if raw[a].Fill != raw[b].Fill {
			return raw[a].Fill
		}
		return raw[a].Name < raw[b].Name
	})
	f.Lines = raw
}

// reduceLines selects whole series once per frame, then sums excluded
// series at each timestamp so their history remains in the stacked total.
func reduceLines(in *Input, f *frame.Frame, raw []frame.Line, explicit []string) ([]frame.Line, []string) {
	if in.Spec.Render == "countdown" && in.Spec.Top == nil {
		return raw, explicit
	}
	limit, share, others := DefaultLineLimit, 0.0, false
	if top := in.Spec.Top; top != nil {
		limit, share, others = top.Count, top.MinShare, top.Others
	}
	if share == 0 && (limit == 0 || len(raw) <= limit) {
		return raw, explicit
	}
	latest := int64(0)
	for _, line := range raw {
		for _, p := range line.Points {
			if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) && p.T > latest {
				latest = p.T
			}
		}
	}
	values := make([]float64, len(raw))
	total := 0.0
	order := make([]int, len(raw))
	for i, line := range raw {
		order[i] = i
		if share > 0 {
			for _, p := range line.Points {
				if p.T == latest && !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
					values[i] = math.Abs(p.V)
				}
			}
		} else {
			v := lastValue(line.Points)
			if !math.IsNaN(v) && !math.IsInf(v, 0) {
				values[i] = math.Abs(v)
			}
		}
		total += values[i]
	}
	sort.SliceStable(order, func(a, b int) bool { return values[order[a]] > values[order[b]] })
	keep := make([]bool, len(raw))
	for rank, i := range order {
		keep[i] = (limit == 0 || rank < limit) && (share == 0 || (total > 0 && values[i]/total >= share))
	}
	var lines []frame.Line
	var colors []string
	totals := map[int64]float64{}
	dropped := 0
	for i, line := range raw {
		if keep[i] {
			lines = append(lines, line)
			colors = append(colors, explicit[i])
			continue
		}
		dropped++
		if others {
			for _, p := range line.Points {
				if !math.IsNaN(p.V) && !math.IsInf(p.V, 0) {
					totals[p.T] += p.V
				}
			}
		}
	}
	if dropped == 0 {
		return raw, explicit
	}
	if others {
		other := frame.Line{Key: "__others__", Name: "Others", Synthetic: "others", Source: -1}
		for t, v := range totals {
			other.Points = append(other.Points, frame.Point{T: t, V: v})
		}
		sort.Slice(other.Points, func(a, b int) bool { return other.Points[a].T < other.Points[b].T })
		lines = append(lines, other)
		colors = append(colors, "#9498a0")
		f.Limited = fmt.Sprintf("%d series + %d others", len(lines)-1, dropped)
	} else {
		f.Limited = fmt.Sprintf("top %d of %d series by latest value", limit, len(raw))
	}
	return lines, colors
}
