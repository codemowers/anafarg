package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
	"math"
	"strings"
	"time"
)

// Options control one rendering.
type Options struct {
	RelativeTime bool
	HideHeader   bool // Explorer supplies one HTML title with inline metric type.
	// Aligned reserves the same label gutter for time plots during triage.
	Aligned bool
	Theme   Theme
	Loc     *time.Location
	Now     time.Time
}

func (o Options) loc() *time.Location {
	if o.Loc == nil {
		return time.Local
	}
	return o.Loc
}

func triageGutter(w float64) float64 { return math.Min(64, w*0.2) }

// Geometry describes the plot area, for browser hover mapping.
type Geometry struct {
	References []string `json:"references,omitempty"`
	Rows       int      `json:"rows,omitempty"`
	X          float64  `json:"x"`
	Y          float64  `json:"y"`
	W          float64  `json:"w"`
	H          float64  `json:"h"`
	YMin       float64  `json:"yMin"`
	YMax       float64  `json:"yMax"`
	Start      int64    `json:"start"`
	End        int64    `json:"end"`
}

const (
	pad       = 14.0
	titleSize = 13.0
	labelSize = 10.5
	textSize  = 12.0
)

var errorTitles = map[string]string{
	frame.ErrForbidden:   "No access",
	frame.ErrConfig:      "Chart configuration error",
	frame.ErrUpstream:    "Prometheus unavailable",
	frame.ErrLimit:       "Too much data",
	frame.ErrOutOfScope:  "Not in this cluster",
	frame.ErrUnavailable: "Unavailable",
	frame.ErrInput:       "Choose a value",
}

func (o Options) format(fr *frame.Frame, v float64) string {
	if fr.Timestamp {
		return units.Age(v, o.Now)
	}
	if fr.Age {
		return units.AgeDuration(v) + " ago"
	}
	return units.Format(v, fr.Unit, fr.PerSecond)
}

// axisFormat labels ticks; ages read as plain durations there.
func (o Options) axisFormat(fr *frame.Frame, v float64) string {
	if fr.Age {
		return units.Duration(v)
	}
	return o.format(fr, v)
}

// DrawFrame draws one panel into the box and returns its plot geometry.
func DrawFrame(c Canvas, fr *frame.Frame, x, y, w, h float64, o Options) Geometry {
	o.RelativeTime = fr.TimeAxis == "relative"
	if len(fr.InstanceURLs) > 0 {
		c = instanceCanvas{Canvas: c, urls: fr.InstanceURLs}
	}
	t := o.Theme
	c.Begin("panel", map[string]string{"id": fr.ID})
	defer c.End()
	// No box: panels sit on the page background; dashboards draw
	// detached division lines between them.

	headerHeight := 24.0
	if o.HideHeader {
		headerHeight = 0
	} else if strings.TrimSpace(fr.Description) != "" {
		headerHeight += 16
	}
	titleW := 0.0
	right := x + w - pad
	if !o.HideHeader {
		// Header: title left, notes right.
		notes := headerNotes(fr)
		noteColor := t.Muted
		if fr.Stale {
			noteColor = t.Warning
		}
		value := ""
		if fr.Error == nil && len(fr.Lines) == 1 && fr.Heatmap == nil && fr.Kind != "countdown" {
			if v, ok := fr.Lines[0].Last(); ok {
				if fr.Lines[0].Mirrored() {
					v = math.Abs(v)
				}
				value = o.format(fr, v)
			}
		}
		if value != "" {
			c.Text(right, y+pad+11, value, titleSize, t.Text, End, Medium)
			right -= Measure(value, titleSize, Medium) + 12
		}
		titleW = Measure(fr.Title, titleSize, Medium)
		noteSpace := right - (x + pad + titleW + 12)
		if notes != "" && noteSpace > 40 {
			c.Text(right, y+pad+11, Ellipsize(notes, 11, Regular, noteSpace), 11, noteColor, End, Regular)
		}
		c.Text(x+pad, y+pad+11, Ellipsize(fr.Title, titleSize, Medium, w-2*pad), titleSize, t.Text, Start, Medium)

		if fr.Description != "" {
			c.Text(x+pad, y+pad+27, Ellipsize(strings.Join(strings.Fields(fr.Description), " "), 11, Regular, w-2*pad), 11, t.Muted, Start, Regular)
		}
	}

	if fr.NoMatch && fr.Error == nil && fr.NoData != nil {
		message := fr.NoData.Message
		if fr.NoData.LastAvailable > 0 {
			at := time.UnixMilli(fr.NoData.LastAvailable)
			now := o.Now
			if now.IsZero() {
				now = time.Now()
			}
			message = "Last sample: " + at.In(o.loc()).Format("2006-01-02 15:04:05 MST") + " (" + units.Age(float64(at.UnixMilli())/1000, now) + ")"
		}
		drawMessage(c, x+pad, y+pad+28, w-2*pad, h-2*pad-28, "No samples for this window", message, t.Muted, o)
		return Geometry{}
	}
	if fr.NoMatch && fr.Error == nil {
		// Collapsed: the title line says why the panel is empty.
		start := x + pad + math.Min(titleW, w-2*pad) + 12
		if right-start > 60 {
			c.Text(start, y+pad+11, Ellipsize("no matching series", 12, Regular, right-start), 12, t.Muted, Start, Regular)
		}
		return Geometry{}
	}
	bx, by := x+pad, y+pad+headerHeight
	bw, bh := w-2*pad, h-pad-headerHeight-pad+4
	if fr.Error != nil {
		drawMessage(c, bx, by, bw, bh, errorTitles[fr.Error.Kind], fr.Error.Message, messageColor(t, fr.Error.Kind), o)
		return Geometry{}
	}
	switch {
	case fr.Geo != nil:
		drawGeo(c, fr, bx, by, bw, bh, o)
		return Geometry{}
	case fr.Kind == "countdown":
		drawCountdown(c, fr, bx, by, bw, bh, o)
		return Geometry{}
	case fr.Meters != nil:
		if fr.Kind == "gauges" {
			drawGauges(c, fr, bx, by, bw, bh, o)
		} else {
			drawMeters(c, fr, bx, by, bw, bh, o)
		}
	case fr.Table != nil:
		drawTable(c, fr, bx, by, bw, bh, o)
	case fr.Heatmap != nil:
		return drawHeatmap(c, fr, bx, by, bw, bh, o)
	case fr.States != nil:
		return drawStates(c, fr, bx, by, bw, bh, o)
	default:
		if fr.ReferenceView == "strip" || fr.ReferenceView == "adaptive" {
			return drawUsageFocus(c, fr, bx, by, bw, bh, o)
		}
		if sh := snapshotHeight(fr, bh); sh > 0 {
			g := drawLines(c, fr, bx, by, bw, bh-sh-12, o)
			drawSnapshot(c, fr, bx, by+bh-sh, bw, sh, o)
			return g
		}
		return drawLines(c, fr, bx, by, bw, bh, o)
	}
	return Geometry{}
}

func messageColor(t Theme, kind string) string {
	switch kind {
	case frame.ErrForbidden, frame.ErrOutOfScope, frame.ErrInput:
		return t.Muted
	case frame.ErrLimit:
		return t.Warning
	}
	return t.Danger
}

func headerNotes(fr *frame.Frame) string {
	var parts []string
	if fr.Stale {
		parts = append(parts, "stale")
	}
	if fr.Scoped {
		parts = append(parts, "your namespaces")
	}
	if fr.Limited != "" {
		parts = append(parts, fr.Limited)
	}
	if len(fr.Unfiltered) > 0 {
		parts = append(parts, "not filtered by "+strings.Join(fr.Unfiltered, ", "))
	}
	return strings.Join(parts, " · ")
}

// wrap splits text into lines fitting width.
func wrap(s string, size float64, width float64) []string {
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		next := word
		if cur != "" {
			next = cur + " " + word
		}
		if Measure(next, size, Regular) > width && cur != "" {
			lines = append(lines, cur)
			cur = word
		} else {
			cur = next
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func drawMessage(c Canvas, x, y, w, h float64, title, msg, color string, o Options) {
	lines := wrap(msg, textSize, math.Min(w-24, 520))
	maxLines := int((h - 30) / 17)
	if maxLines < 1 {
		maxLines = 1
	}
	if len(lines) > maxLines {
		lines = append(lines[:maxLines-1], Ellipsize(strings.Join(lines[maxLines-1:], " "), textSize, Regular, w-24))
	}
	total := 20 + 17*float64(len(lines))
	cy := y + (h-total)/2 + 14
	c.Text(x+w/2, cy, title, titleSize, color, Middle, Medium)
	for i, l := range lines {
		c.Text(x+w/2, cy+22+17*float64(i), l, textSize, o.Theme.Muted, Middle, Regular)
	}
}
