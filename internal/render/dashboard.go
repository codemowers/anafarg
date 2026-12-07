package render

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"sort"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/layout"
)

// Dashboard is everything needed to draw a complete dashboard; it is also
// the JSON the display API serves to the framebuffer helper.
type Dashboard struct {
	Title    string                  `json:"title"`
	Subtitle string                  `json:"subtitle,omitempty"`
	Layout   []layout.Item           `json:"layout"`
	Frames   map[string]*frame.Frame `json:"frames"`
	Stale    bool                    `json:"stale,omitempty"`
	// Fill fits the layout to the frame height (dashboard scroll: false).
	Fill bool `json:"fill,omitempty"`
	// Banner overrides the subtitle, e.g. "offline since 14:02".
	Banner string `json:"banner,omitempty"`
}

const headerH = 56.0

// stack is the layout with panels that matched nothing collapsed.
func (d *Dashboard) stack() []layout.Item {
	collapsed := map[string]bool{}
	for id, fr := range d.Frames {
		if fr != nil && fr.NoMatch && fr.Error == nil && fr.NoData == nil {
			collapsed[id] = true
		}
	}
	return layout.Collapse(d.Layout, collapsed)
}

// DashboardHeight returns the natural height at width.
func DashboardHeight(d *Dashboard, width float64) float64 {
	_, h := layout.Compute(d.stack(), width-2*Gutter)
	return headerH + h + Gutter
}

// Gutter is the page margin.
const Gutter = 16.0

// DrawDashboard draws the whole dashboard at its natural layout, or with
// d.Fill the layout stretched to height. Panels below height are cut.
func DrawDashboard(c Canvas, d *Dashboard, width, height float64, o Options) {
	stack := d.stack()
	boxes, _ := layout.Compute(stack, width-2*Gutter)
	if d.Fill {
		boxes, _ = layout.ComputeFill(stack, width-2*Gutter, height-headerH-Gutter)
	}
	drawPage(c, d, boxes, width, height, "", o)
}

// drawPage draws the header and the given boxes, positioned below it.
// marker, such as "2/3", is shown at the right of the header.
func drawPage(c Canvas, d *Dashboard, boxes []layout.Box, width, height float64, marker string, o Options) {
	t := o.Theme
	c.Rect(0, 0, width, height, t.Background, 0)
	right := width - Gutter
	if d.Banner != "" || d.Stale {
		c.Circle(right-5, 26, 5, t.Warning)
		right -= 18
	}
	if marker != "" {
		c.Text(right, 30, marker, 14, t.Muted, End, Medium)
		right -= Measure(marker, 14, Medium) + 12
	}
	c.Text(Gutter, 30, Ellipsize(d.Title, 18, Medium, right-Gutter), 18, t.Text, Start, Medium)
	sub, subColor := d.Subtitle, t.Muted
	if d.Banner != "" {
		sub, subColor = d.Banner, t.Warning
	} else if d.Stale {
		sub, subColor = "stale · "+d.Subtitle, t.Warning
	}
	c.Text(Gutter, 47, Ellipsize(sub, 12, Regular, width-2*Gutter), 12, subColor, Start, Regular)
	for _, b := range boxes {
		bx, by := Gutter+b.X, headerH+b.Y
		if by > height {
			continue
		}
		if b.Heading != "" {
			c.Text(bx+2, by+20, b.Heading, 14, t.Text, Start, Medium)
			continue
		}
		if height-by-Gutter < math.Min(80, b.H) {
			continue
		}
		fr := d.Frames[b.ID]
		if fr == nil {
			fr = &frame.Frame{ID: b.ID, Title: b.ID, Error: &frame.Error{Kind: frame.ErrUnavailable, Message: "No data for this panel."}}
		}
		DrawFrame(c, fr, bx, by, b.W, math.Min(b.H, height-by-Gutter), o)
	}
	drawDividers(c, boxes, height, width, o)
}

// dividerInset keeps division lines detached from the dashboard's edges.
const dividerInset = 12.0

// drawDividers separates panels with thin lines in the gaps, forming one
// connected grid: a horizontal line between consecutive panel lines and a
// vertical line between neighbours that runs on to meet the horizontal
// lines above and below. Only the ends at the dashboard's edges, or at a
// heading, are inset so the grid floats free of them.
func drawDividers(c Canvas, boxes []layout.Box, height, width float64, o Options) {
	color := o.Theme.Border
	half := float64(layout.Gap) / 2
	for _, a := range boxes {
		for _, b := range boxes {
			if a.Heading != "" || b.Heading != "" {
				continue
			}
			if math.Abs(b.X-(a.X+a.W)-layout.Gap) < 1e-6 {
				top, bottom := math.Max(a.Y, b.Y), math.Min(a.Y+a.H, b.Y+b.H)
				if bottom > top && headerH+bottom <= height {
					c.Rect(Gutter+b.X-half, headerH+top+dividerInset, 1, math.Max(0, bottom-top-2*dividerInset), color, 0)
				}
			}
			if math.Abs(b.Y-(a.Y+a.H)-layout.Gap) < 1e-6 {
				left, right := math.Max(a.X, b.X), math.Min(a.X+a.W, b.X+b.W)
				if right > left && headerH+b.Y <= height {
					c.Rect(Gutter+left+dividerInset, headerH+b.Y-half, math.Max(0, right-left-2*dividerInset), 1, color, 0)
				}
			}
		}
	}
}

// DashboardSVG renders a standalone SVG.
func DashboardSVG(d *Dashboard, width float64, o Options) []byte {
	h := DashboardHeight(d, width)
	s := NewSVG(width, h, nil)
	DrawDashboard(s, d, width, h, o)
	return s.Bytes()
}

// MinFit is the smallest scale at which a dashboard that is a little too
// tall is shrunk onto one screen; beyond that it is split into pages.
const MinFit = 0.75

// Paged is a dashboard laid out for a screen: pages of panel boxes at a
// common scale fit, in layout pixels of the virtual width width/fit.
type Paged struct {
	Fit   float64
	Pages [][]layout.Box
}

// Paginate lays the dashboard out for a width × height screen. A dashboard
// that fits, possibly shrunk to MinFit, is one page. A taller one is split
// at full size: sections (a heading and the lines below it) are packed onto
// pages without being split when they fit on one; a longer section fills
// the current page and continues on the next ones, split between lines and
// keeping its heading with its first line, and a single line taller than a page is
// squeezed onto a page of its own. Height 0, or d.Fill, gives one page.
func Paginate(d *Dashboard, width, height float64) Paged {
	stack := d.stack()
	if height <= 0 {
		boxes, _ := layout.Compute(stack, width-2*Gutter)
		return Paged{Fit: 1, Pages: [][]layout.Box{boxes}}
	}
	if d.Fill {
		boxes, _ := layout.ComputeFill(stack, width-2*Gutter, height-headerH-Gutter)
		return Paged{Fit: 1, Pages: [][]layout.Box{boxes}}
	}
	// Laid out at virtual width width/fit, the natural height H must satisfy
	// H*fit <= height. H shrinks as the virtual width grows (fewer wraps),
	// so a few iterations converge.
	fit := 1.0
	for i := 0; i < 4; i++ {
		natural := DashboardHeight(d, width/fit)
		if natural*fit <= height+0.5 {
			boxes, _ := layout.Compute(stack, width/fit-2*Gutter)
			return Paged{Fit: fit, Pages: [][]layout.Box{boxes}}
		}
		if fit == MinFit {
			break
		}
		fit = max(MinFit, min(fit, height/natural))
	}
	boxes, _ := layout.Compute(stack, width-2*Gutter)
	return Paged{Fit: 1, Pages: splitPages(boxes, height-headerH-Gutter)}
}

// band is a vertical run of boxes that no page break may cut.
type band struct {
	boxes       []layout.Box
	top, bottom float64
	heading     bool
}

func splitPages(boxes []layout.Box, avail float64) [][]layout.Box {
	sorted := append([]layout.Box(nil), boxes...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Y < sorted[j].Y })
	var bands []band
	for _, b := range sorted {
		n := len(bands)
		if n > 0 && b.Heading == "" && !bands[n-1].heading && b.Y < bands[n-1].bottom-1e-6 {
			bands[n-1].boxes = append(bands[n-1].boxes, b)
			bands[n-1].bottom = max(bands[n-1].bottom, b.Y+b.H)
			continue
		}
		bands = append(bands, band{boxes: []layout.Box{b}, top: b.Y, bottom: b.Y + b.H, heading: b.Heading != ""})
	}
	// Units never split: a heading joins the line after it.
	var units [][]band
	for i := 0; i < len(bands); i++ {
		u := []band{bands[i]}
		for bands[i].heading && i+1 < len(bands) {
			i++
			u = append(u, bands[i])
			if !bands[i].heading {
				break
			}
		}
		units = append(units, u)
	}
	// Sections start at a heading.
	var sections [][][]band
	for _, u := range units {
		if len(sections) == 0 || u[0].heading {
			sections = append(sections, nil)
		}
		sections[len(sections)-1] = append(sections[len(sections)-1], u)
	}
	var pages [][]layout.Box
	var cur [][]band
	flush := func() {
		if len(cur) > 0 {
			pages = append(pages, placePage(cur, avail))
			cur = nil
		}
	}
	extent := func(units [][]band) float64 {
		return units[len(units)-1][len(units[len(units)-1])-1].bottom - units[0][0].top
	}
	for _, sec := range sections {
		if len(cur) > 0 && extent(append(append([][]band(nil), cur...), sec...)) <= avail {
			cur = append(cur, sec...)
			continue
		}
		if extent(sec) <= avail {
			flush()
			cur = append(cur, sec...)
			continue
		}
		// A section that needs more than a page anyway continues on the
		// current one.
		for _, u := range sec {
			if len(cur) > 0 && extent(append(append([][]band(nil), cur...), u)) > avail {
				flush()
			}
			cur = append(cur, u)
		}
	}
	flush()
	return pages
}

// MaxStretch bounds how much a page's panels grow to fill the screen.
const MaxStretch = 2.0

// placePage moves consecutive units to the top of a page and scales the
// panel lines to fill its height, keeping headings and gaps: up to
// MaxStretch when the page has room to spare, and down to fit when a single
// line is taller than the page.
func placePage(units [][]band, avail float64) []layout.Box {
	var bands []band
	for _, u := range units {
		bands = append(bands, u...)
	}
	fixed, stretch := 0.0, 0.0
	for i, b := range bands {
		if b.heading {
			fixed += b.bottom - b.top
		} else {
			stretch += b.bottom - b.top
		}
		if i > 0 {
			fixed += b.top - bands[i-1].bottom
		}
	}
	k := 1.0
	if stretch > 0 && avail > fixed {
		k = min(MaxStretch, (avail-fixed)/stretch)
	}
	var out []layout.Box
	y := 0.0
	for i, b := range bands {
		if i > 0 {
			y += b.top - bands[i-1].bottom
		}
		f := k
		if b.heading {
			f = 1
		}
		for _, box := range b.boxes {
			box.Y = y + (box.Y-b.top)*f
			box.H *= f
			out = append(out, box)
		}
		y += (b.bottom - b.top) * f
	}
	return out
}

// PageCount returns the number of pages at width × height.
func PageCount(d *Dashboard, width, height float64) int {
	return len(Paginate(d, width, height).Pages)
}

// DashboardImage renders page (0-based, taken modulo the page count) of the
// dashboard as an RGBA image of width × height layout pixels at pixel
// ratio scale. Height 0 renders the whole dashboard at its natural height.
func DashboardImage(d *Dashboard, width, height, scale float64, page int, o Options) *image.RGBA {
	if height <= 0 {
		height = DashboardHeight(d, width)
		r := NewRaster(int(width), int(height), scale)
		DrawDashboard(r, d, width, height, o)
		return r.Img
	}
	p := Paginate(d, width, height)
	n := len(p.Pages)
	page = ((page % n) + n) % n
	marker := ""
	if n > 1 {
		marker = fmt.Sprintf("%d/%d", page+1, n)
	}
	vw, vh := width/p.Fit, height/p.Fit
	r := NewRaster(int(vw), int(vh), scale*p.Fit)
	drawPage(r, d, p.Pages[page], vw, vh, marker, o)
	return r.Img
}

// FrameSVG renders one chart.
func FrameSVG(fr *frame.Frame, width, height float64, o Options, prefix string) ([]byte, Geometry) {
	s := NewSVG(width, height, map[string]string{"panel": fr.ID})
	g := DrawFrame(s, fr, 0, 0, width, height, o)
	if prefix != "" {
		return s.Fragment(prefix), g
	}
	return s.Bytes(), g
}

// FrameImage renders one chart to an image.
func FrameImage(fr *frame.Frame, width, height, scale float64, o Options) *image.RGBA {
	r := NewRaster(int(width), int(height), scale)
	r.Rect(0, 0, width, height, o.Theme.Background, 0)
	DrawFrame(r, fr, 0, 0, width, height, o)
	return r.Img
}

// PNG encodes an image with fast compression.
func PNG(img image.Image) []byte {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	_ = enc.Encode(&buf, img)
	return buf.Bytes()
}
