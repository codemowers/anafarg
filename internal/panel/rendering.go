package panel

import (
	"math"
	"time"

	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
)

// Rendering overrides consume the normalized frame; SVG and raster keep the
// same display semantics, including bucket rates for both histogram encodings.
func applyRendering(in *Input, f *frame.Frame) {
	mode := in.Spec.Render
	if mode == "" || mode == "auto" {
		return
	}
	if mode == "gauge" && f.Meters != nil {
		f.Kind = "gauges"
		return
	}
	if f.Heatmap != nil && (mode == "line" || mode == "area" || mode == "table") {
		h := f.Heatmap
		var lines []frame.Line
		var colors []string
		n := len(h.Bounds)
		if h.Overflow {
			n++
		}
		for i := 0; i < n; i++ {
			lo, hi := h.Lower, math.Inf(1)
			if i == 0 && h.Underflow {
				lo = math.Inf(-1)
			}
			if i > 0 {
				lo = h.Bounds[i-1]
			}
			if i < len(h.Bounds) {
				hi = h.Bounds[i]
			}
			name := units.Format(lo, h.BoundUnit, false) + " … " + units.Format(hi, h.BoundUnit, false)
			line := frame.Line{Key: name, Name: name, Color: frame.IndexColor(i)}
			for j, t := range h.Times {
				if j < len(h.Rates) && i < len(h.Rates[j]) && h.Rates[j][i] >= 0 {
					line.Points = append(line.Points, frame.Point{T: t, V: h.Rates[j][i]})
				}
			}
			lines = append(lines, line)
			colors = append(colors, line.Color)
		}
		f.Heatmap = nil
		f.Unit = "observations"
		f.PerSecond = true
		f.Kind = catalog.KindLine
		if mode != "table" {
			lines, _ = reduceLines(in, f, lines, colors)
		}
		f.Lines = lines
	}
	if mode != "table" || f.Table != nil || f.Meters != nil {
		return
	}
	t := &frame.Table{}
	if f.States != nil {
		t.Columns = []string{"Entity", "State", "Observed since", "Duration"}
		if f.States.Runtime {
			t.Columns = []string{"Replica", "Pod", "Pod UID", "Process started", "Observed until", "Uptime"}
		}
		for _, row := range f.States.Rows {
			if len(row.Segments) == 0 {
				continue
			}
			s := row.Segments[len(row.Segments)-1]
			stamp := func(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339) }
			if f.States.Runtime {
				pod, uid := "", ""
				if s.Epoch != nil {
					pod, uid = s.Epoch.Pod, s.Epoch.UID
				}
				t.Rows = append(t.Rows, []string{row.Name, pod, uid, stamp(s.Since), stamp(s.To), units.Duration(float64(s.To-s.Since) / 1000)})
			} else {
				t.Rows = append(t.Rows, []string{row.Name, s.State, stamp(s.From), units.Duration(float64(s.To-s.From) / 1000)})
			}
		}
	} else {
		t.Columns = []string{"Series", "Latest"}
		for _, line := range f.Lines {
			v, ok := line.Last()
			if !ok {
				continue
			}
			text := units.Format(v, f.Unit, f.PerSecond)
			if f.Age {
				text = units.AgeDuration(v) + " ago"
			} else if f.Timestamp {
				text = units.Age(v, in.Now)
			}
			t.Rows = append(t.Rows, []string{line.Name, text})
		}
	}
	f.Table = t
	f.Lines = nil
	f.States = nil
	f.Kind = "table"
}
