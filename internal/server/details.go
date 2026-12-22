package server

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"github.com/codemowers/anafarg/internal/render"
)

type splitLabel struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type detailFilter struct {
	Label  string   `json:"label"`
	Title  string   `json:"title"`
	Values []string `json:"values"`
}

type panelDetails struct {
	StackLabels []splitLabel   `json:"stackLabels,omitempty"`
	StackBy     string         `json:"stackBy,omitempty"`
	Filters     []detailFilter `json:"filters,omitempty"`
	Labels      []splitLabel   `json:"labels"`
	Suggested   []string       `json:"suggested"`
	Split       []string       `json:"split"`
	Groups      []panelGroup   `json:"groups,omitempty"`
	MoreGroups  int            `json:"moreGroups,omitempty"`
	Height      float64        `json:"height"`
}

type panelGroup struct {
	Labels   map[string]string   `json:"labels,omitempty"`
	Frame    *frame.Frame        `json:"frame,omitempty"`
	ID       string              `json:"id"`
	Title    string              `json:"title"`
	SVG      string              `json:"svg"`
	Geometry render.Geometry     `json:"geometry"`
	Height   float64             `json:"height"`
	Entities []int               `json:"entities"`
	Display  []frame.DisplayLine `json:"display,omitempty"`
}

func detailLabels(f *frame.Frame) ([]splitLabel, []string) {
	values := map[string]map[string]bool{}
	coverage := map[string]int{}
	total := 0
	f.Entities(func(entity frame.Entity) {
		labels := entity.Labels
		total++
		for key, value := range labels {
			if key == "__name__" || value == "" {
				continue
			}
			if values[key] == nil {
				values[key] = map[string]bool{}
			}
			values[key][value] = true
			coverage[key]++
		}
	})
	var labels []splitLabel
	for key, vals := range values {
		labels = append(labels, splitLabel{key, len(vals)})
	}
	sort.Slice(labels, func(i, j int) bool { return labels[i].Name < labels[j].Name })
	// State timelines compare all entities on a shared time grid by default.
	// An explicit split remains available in the detail controls.
	if f.States != nil {
		return labels, nil
	}
	// A meter already separates its entities into rows. Split multi-column
	// resource tables by their parent, keeping single-column gauges together
	// for capacity comparisons (nodes, buckets, PVCs).
	if f.Meters != nil {
		if len(f.Meters.Columns) > 1 {
			for _, key := range []string{"node", "namespace"} {
				if len(values[key]) > 1 {
					return labels, []string{key}
				}
			}
		}
		return labels, nil
	}
	// Favor stable resource identities, with human-readable companions for
	// opaque serials/claims. Infrastructure scrape labels rank last.
	if len(values["serial"]) > 1 && coverage["serial"]*2 >= total {
		keys := []string{"serial"}
		if len(values["model"]) > 0 {
			keys = []string{"model", "serial"}
		}
		return labels, keys
	}
	best, bestScore := "", -math.MaxFloat64
	for _, l := range labels {
		if l.Count < 2 || coverage[l.Name]*2 < total {
			continue
		}
		score := labelpolicy.SplitPriority(l.Name)
		// Avoid an enormous wall of charts when a smaller meaningful
		// grouping exists. The selector still offers every available label.
		score -= math.Log2(float64(l.Count)) * 2
		if score > bestScore {
			best, bestScore = l.Name, score
		}
	}
	if best == "" || bestScore < 0 {
		return labels, nil
	}
	keys := []string{best}
	if best == "persistentvolumeclaim" && len(values["namespace"]) > 0 {
		keys = []string{"namespace", best}
	}
	return labels, keys
}

func detailHeight(f *frame.Frame, width, fallback float64) float64 {
	h := fallback
	if f.Meters != nil {
		h = 84 + 30*float64(len(f.Meters.Rows))
		if f.Kind == "gauges" {
			h = 70 + 100*math.Ceil(float64(len(f.Meters.Rows)*len(f.Meters.Titles))/math.Max(1, math.Floor((width-28)/110)))
		}
	} else if f.Table != nil {
		h = 84 + 20*float64(len(f.Table.Rows))
	} else if f.States != nil {
		h = 104 + 22*float64(len(f.States.Rows))
	}
	return math.Max(120, math.Min(2160, h))
}

func (s *Server) panelResult(r *http.Request, f *frame.Frame, width, height float64, prefix string) panelResponse {
	split := r.URL.Query().Get("split")
	opts := s.options(r)
	if split != "" {
		copy := *f
		copy.Snapshot, copy.History = nil, nil
		copy.ResolvePresentation()
		f = &copy
		opts.HideHeader = true
	}
	result := panelResponse{ID: f.ID, Frame: f}
	if split != "" {
		labels, suggested := detailLabels(f)
		if f.Details != nil {
			suggested = f.Details.SplitBy
		}
		details := &panelDetails{Labels: labels, Suggested: suggested, Filters: stateFilters(f)}
		result.Details = details
		keys := suggested
		if split == "none" {
			keys = nil
		} else if split != "auto" {
			keys = nil
			for _, key := range strings.Split(split, ",") {
				for _, label := range labels {
					if label.Name == key && len(keys) < 3 {
						keys = append(keys, key)
						break
					}
				}
			}
		}
		details.Split = keys
		if label, value := r.URL.Query().Get("filter-label"), r.URL.Query().Get("filter-value"); f.States != nil && label != "" && value != "" {
			copy := *f
			states := *f.States
			states.Rows = nil
			for _, row := range f.States.Rows {
				match := row.Labels[label] == value
				if label == "@current-state" {
					match = row.Current == value
				}
				if label == "@state" {
					match = false
					for _, segment := range row.Segments {
						if segment.State == value {
							match = true
							break
						}
					}
				}
				if match {
					states.Rows = append(states.Rows, row)
				}
			}
			copy.States = &states
			f = &copy
		}
		if search := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("filter"))); search != "" {
			f = f.Filter(func(entity frame.Entity) bool {
				labels, name := entity.Labels, entity.Name
				if strings.Contains(strings.ToLower(name), search) {
					return true
				}
				for key, value := range labels {
					if strings.Contains(strings.ToLower(key+"="+value), search) {
						return true
					}
				}
				return false
			})
			result.Frame = f
		}
		result.Frame = f
		height = detailHeight(f, width, height)
		details.Height = height
		if len(keys) > 0 {
			type group struct {
				labels  map[string]string
				title   string
				indices []int
			}
			groups := map[string]*group{}
			f.Entities(func(entity frame.Entity) {
				parts := make([]string, len(keys))
				values := make([]string, len(keys))
				for i, key := range keys {
					values[i] = entity.Labels[key]
					parts[i] = values[i]
					if parts[i] == "" {
						parts[i] = "(" + key + " unavailable)"
					}
				}
				key, title := strings.Join(values, "\x00"), strings.Join(parts, " · ")
				if entity.Synthetic == "others" {
					key, title = "\x00__others__", "Others"
				}
				if groups[key] == nil {
					groupLabels := map[string]string{}
					if entity.Synthetic != "others" {
						for i, label := range keys {
							groupLabels[label] = values[i]
						}
					}
					groups[key] = &group{title: title, labels: groupLabels}
				}
				groups[key].indices = append(groups[key].indices, entity.Index)
			})
			var order []string
			for key := range groups {
				order = append(order, key)
			}
			sort.Slice(order, func(i, j int) bool {
				if (order[i] == "\x00__others__") != (order[j] == "\x00__others__") {
					return order[j] == "\x00__others__"
				}
				return order[i] < order[j]
			})
			for i, key := range order {
				if i >= 100 {
					details.MoreGroups = len(order) - i
					break
				}
				selection := groups[key]
				group := f.Select(selection.indices)
				group.Title = selection.title
				group.HideGroups(keys)
				gh := detailHeight(group, width, 280)
				svg, geom := render.FrameSVG(group, width, gh, opts, fmt.Sprintf("%sg%d", prefix, i))
				details.Groups = append(details.Groups, panelGroup{Labels: selection.labels, ID: key, Title: group.Title, SVG: string(svg), Geometry: geom, Height: gh, Entities: selection.indices, Display: group.Display})
			}
		}
	}
	svg, geom := render.FrameSVG(f, width, height, opts, prefix)
	result.SVG, result.Geometry = string(svg), geom
	return result
}

// State filters choose entity rows while retaining their complete timeline.
func stateFilters(f *frame.Frame) []detailFilter {
	if f.States == nil {
		return nil
	}
	values := map[string]map[string]bool{}
	for _, row := range f.States.Rows {
		for label, value := range row.Labels {
			if label == "__name__" || value == "" {
				continue
			}
			if values[label] == nil {
				values[label] = map[string]bool{}
			}
			values[label][value] = true
		}
	}
	var states []string
	for _, state := range f.States.Defs {
		states = append(states, state.Name)
	}
	sort.Strings(states)
	label := f.States.Label
	if label == "" {
		label = "state"
	}
	result := []detailFilter{{Label: "@state", Title: "Any " + label + " in range", Values: states}, {Label: "@current-state", Title: "Latest " + label, Values: states}}
	var labels []string
	for label := range values {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	for _, label := range labels {
		var options []string
		for value := range values[label] {
			options = append(options, value)
		}
		sortLabelValues(options)
		result = append(result, detailFilter{Label: label, Title: label, Values: options})
	}
	return result
}
