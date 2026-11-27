package frame

import "strings"

// Entity is a lightweight view of one normalized series or row. Indices stay
// relative to the frame, allowing group responses to reference shared samples.
type Entity struct {
	Index     int
	Name      string
	Labels    map[string]string
	Synthetic string
}

func (f *Frame) Entities(visit func(Entity)) {
	switch {
	case f.Meters != nil:
		for i, row := range f.Meters.Rows {
			labels := map[string]string{}
			for j, v := range row.Labels {
				if j < len(f.Meters.Labels) {
					labels[f.Meters.Labels[j]] = v
				} else if j < len(f.Meters.Columns) {
					labels[strings.ToLower(f.Meters.Columns[j])] = v
				}
			}
			visit(Entity{Index: i, Name: strings.Join(row.Labels, " / "), Labels: labels})
		}
	case f.Table != nil:
		for i, row := range f.Table.Rows {
			labels := map[string]string{}
			for j, key := range f.Table.Columns {
				if j < len(row) && key != "value" {
					labels[key] = row[j]
				}
			}
			visit(Entity{Index: i, Name: strings.Join(row, " "), Labels: labels})
		}
	case f.States != nil:
		for i, row := range f.States.Rows {
			visit(Entity{Index: i, Name: row.Name, Labels: row.Labels})
		}
	default:
		for i, line := range f.Lines {
			visit(Entity{Index: i, Name: line.Name, Labels: line.Labels, Synthetic: line.Synthetic})
		}
	}
}
func (f *Frame) Select(indices []int) *Frame {
	out := *f
	switch {
	case f.Meters != nil:
		m := *f.Meters
		m.Rows = make([]MeterRow, 0, len(indices))
		for _, i := range indices {
			m.Rows = append(m.Rows, f.Meters.Rows[i])
		}
		out.Meters = &m
	case f.Table != nil:
		t := *f.Table
		t.Rows = make([][]string, 0, len(indices))
		for _, i := range indices {
			t.Rows = append(t.Rows, f.Table.Rows[i])
		}
		out.Table = &t
	case f.States != nil:
		st := *f.States
		st.Rows = make([]StateRow, 0, len(indices))
		for _, i := range indices {
			st.Rows = append(st.Rows, f.States.Rows[i])
		}
		out.States = &st
	default:
		out.Lines = make([]Line, 0, len(indices))
		for _, i := range indices {
			out.Lines = append(out.Lines, f.Lines[i])
		}
	}
	out.ResolvePresentation()
	return &out
}
func (f *Frame) Filter(keep func(Entity) bool) *Frame {
	indices := []int{}
	f.Entities(func(e Entity) {
		if keep(e) {
			indices = append(indices, e.Index)
		}
	})
	return f.Select(indices)
}

// DisplayLine borrows an original line by key or carries only a derived line.
// Raw samples are serialized once even when also used by grouped plot views.
type DisplayLine struct {
	Key  string `json:"key,omitempty"`
	Line *Line  `json:"line,omitempty"`
}

func (f *Frame) ResolvePresentation() {
	f.History = f.DirectionTotals()
	if f.History == nil {
		f.History = f.ReferenceTotals()
	}
	f.Display = nil
	if f.History == nil {
		return
	}
	original := map[string]bool{}
	for _, l := range f.Lines {
		original[l.Key] = true
	}
	for i := range f.History {
		l := &f.History[i]
		if original[l.Key] {
			f.Display = append(f.Display, DisplayLine{Key: l.Key})
		} else {
			f.Display = append(f.Display, DisplayLine{Line: l})
		}
	}
}
