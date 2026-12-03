package panel

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/prom"
	"sort"
	"strconv"
	"strings"
)

var oneHotGuesses = []string{"phase", "state", "status", "condition", "reason"}

func buildStates(in *Input, f *frame.Frame) {
	fam := in.Plan.Family
	gap := 2 * in.Step.Milliseconds()
	if w := in.Plan.Window.Milliseconds(); w > gap {
		gap = w
	}
	if fam != nil && fam.Metric() == "ALERTS" {
		// Missing alert samples mean the alert is no longer active. Do not
		// bridge separate occurrences as if the alert stayed active.
		gap = 0
	}
	st := &frame.States{Label: "state"}
	defs := map[string]string{}
	var series []prom.Series
	for _, r := range in.Results {
		series = append(series, r...)
	}
	segments := func(times []int64, states []string) []frame.Segment {
		var out []frame.Segment
		for i, t := range times {
			end := min(f.End, t+in.Step.Milliseconds())
			if n := len(out); n > 0 && out[n-1].State == states[i] && t-out[n-1].To <= gap {
				out[n-1].To = end
				continue
			}
			out = append(out, frame.Segment{From: max(f.Start, t), To: end, State: states[i]})
		}
		return out
	}
	if fam != nil && fam.States != nil {
		var sets []map[string]string
		for _, s := range series {
			sets = append(sets, s.Labels)
		}
		ns := names(sets, in.Job, in.Spec.Legend, f.Title)
		for i, s := range series {
			var times []int64
			var states []string
			for _, p := range s.Points {
				key := strconv.FormatFloat(p.V, 'f', -1, 64)
				name := "Unknown (" + key + ")"
				color := "#9498a0"
				if d, ok := fam.States[key]; ok {
					name, color = d.Name, d.Color
				}
				defs[name] = color
				times = append(times, p.T)
				states = append(states, name)
			}
			row := frame.StateRow{Name: ns[i], Labels: s.Labels, Segments: segments(times, states)}
			if n := len(states); n > 0 {
				row.Current = states[n-1]
			}
			st.Rows = append(st.Rows, row)
		}
	} else {
		label := ""
		if fam != nil {
			label = fam.StateLabel
		}
		if label == "" {
			for _, g := range oneHotGuesses {
				values := map[string]bool{}
				for _, s := range series {
					values[s.Labels[g]] = true
				}
				if len(values) > 1 || (len(values) == 1 && !values[""]) {
					label = g
					break
				}
			}
		}
		if label == "" {
			// A state-like name without one-hot labels or a known decoder:
			// show raw values rather than invent state names.
			f.Kind = catalog.KindLine
			f.Warnings = append(f.Warnings, "no state decoding for these samples; showing raw values")
			buildLines(in, f)
			return
		}
		st.Label = label
		var sourceLabels []map[string]string
		for _, s := range series {
			sourceLabels = append(sourceLabels, s.Labels)
		}
		hidden := labelpolicy.IdentityHidden(labelSource(in.Job), sourceLabels)
		type entity struct {
			labels map[string]string
			active map[int64][]string
			last   int64
		}
		entities := map[string]*entity{}
		var order []string
		allTimes := map[int64]bool{}
		for _, s := range series {
			id := s.Labels.Clone()
			delete(id, label)
			delete(id, "__name__")
			identity := id.Clone()
			for key := range identity {
				if labelpolicy.Transport(key) || hidden[key] {
					delete(identity, key)
				}
			}
			k := identity.Key()
			e := entities[k]
			if e == nil {
				e = &entity{labels: id, active: map[int64][]string{}}
				entities[k] = e
				order = append(order, k)
			}
			for _, p := range s.Points {
				if p.T >= e.last {
					e.labels, e.last = id, p.T
				}
				allTimes[p.T] = true
				if _, seen := e.active[p.T]; !seen {
					e.active[p.T] = nil
				}
				if p.V == 1 {
					state := s.Labels[label]
					seen := false
					for _, active := range e.active[p.T] {
						if active == state {
							seen = true
							break
						}
					}
					if !seen {
						e.active[p.T] = append(e.active[p.T], state)
					}
				}
			}
		}
		var sets []map[string]string
		for _, k := range order {
			sets = append(sets, entities[k].labels)
		}
		ns := names(sets, in.Job, in.Spec.Legend, f.Title)
		for i, k := range order {
			e := entities[k]
			var times []int64
			for t := range e.active {
				times = append(times, t)
			}
			sort.Slice(times, func(a, b int) bool { return times[a] < times[b] })
			states := make([]string, len(times))
			for j, t := range times {
				switch a := e.active[t]; len(a) {
				case 0:
					states[j] = "none"
				case 1:
					states[j] = a[0]
				default:
					states[j] = "conflict"
					// Aggregated alerts can legitimately have pending and firing
					// instances at once. The overview shows the strongest state.
					if fam != nil && fam.Name == "ALERTS" && in.Spec.Aggregate != nil {
						for _, state := range a {
							if state == "firing" {
								states[j] = "firing"
								break
							}
						}
					}
				}
				defs[states[j]] = stateColor(states[j])
			}
			row := frame.StateRow{Name: ns[i], Labels: e.labels, Segments: segments(times, states)}
			if n := len(states); n > 0 {
				row.Current = states[n-1]
			}
			st.Rows = append(st.Rows, row)
		}
	}
	// Entities whose state differs from the usual one come first: a failed
	// Pod matters more than the fortieth Running one.
	usual := map[string]int{}
	for _, r := range st.Rows {
		usual[r.Current]++
	}
	common, best := "", -1
	for state, n := range usual {
		if n > best || n == best && state < common {
			common, best = state, n
		}
	}
	unusual := func(r frame.StateRow) int {
		if r.Current != common {
			return 0
		}
		for _, seg := range r.Segments {
			if seg.State != common {
				return 1
			}
		}
		return 2
	}
	sort.SliceStable(st.Rows, func(a, b int) bool {
		if len(in.Spec.StateOrder) > 0 {
			rank := func(state string) int {
				for i, s := range in.Spec.StateOrder {
					if strings.EqualFold(s, state) {
						return i
					}
				}
				return len(in.Spec.StateOrder)
			}
			ra, rb := rank(st.Rows[a].Current), rank(st.Rows[b].Current)
			if ra != rb {
				return ra < rb
			}
			return st.Rows[a].Name < st.Rows[b].Name
		}
		ua, ub := unusual(st.Rows[a]), unusual(st.Rows[b])
		if ua != ub {
			return ua < ub
		}
		return st.Rows[a].Name < st.Rows[b].Name
	})
	// The renderer bounds visible rows; retain every entity for drill-down
	// filtering and grouping in the chart detail view.
	for _, k := range v1alpha1.SortedKeys(defs) {
		color := defs[k]
		if builtin, ok := stateColors[normalizeState(k)]; ok {
			color = builtin
		}
		if custom := in.Spec.Colors[k]; custom != "" {
			color = custom
		} else {
			for _, key := range v1alpha1.SortedKeys(in.Spec.Colors) {
				if normalizeState(key) == normalizeState(k) {
					color = in.Spec.Colors[key]
					break
				}
			}
		}
		st.Defs = append(st.Defs, frame.StateDef{Name: k, Color: color})
	}
	f.States = st
}
