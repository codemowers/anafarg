package render

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math"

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

// DrawDashboard draws the whole dashboard. With fit set, the layout is
// scaled down to fit height while keeping fonts readable.
func DrawDashboard(c Canvas, d *Dashboard, width, height float64, o Options) {
	t := o.Theme
	c.Rect(0, 0, width, height, t.Background, 0)
	c.Text(Gutter, 30, d.Title, 18, t.Text, Start, Medium)
	sub, subColor := d.Subtitle, t.Muted
	if d.Banner != "" {
		sub, subColor = d.Banner, t.Warning
	} else if d.Stale {
		sub, subColor = "stale · "+d.Subtitle, t.Warning
	}
	c.Text(Gutter, 47, Ellipsize(sub, 12, Regular, width-2*Gutter), 12, subColor, Start, Regular)
	if d.Banner != "" || d.Stale {
		c.Circle(width-Gutter-5, 26, 5, t.Warning)
	}
	stack := d.stack()
	boxes, _ := layout.Compute(stack, width-2*Gutter)
	if d.Fill {
		boxes, _ = layout.ComputeFill(stack, width-2*Gutter, height-headerH-Gutter)
	}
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

// DashboardImage renders an RGBA image of width × height device pixels at
// pixel ratio scale. Height 0 uses the natural height. A taller dashboard is
// fitted to the frame by laying it out on a wider virtual canvas and scaling
// it down, never below half size so text stays readable; beyond that the
// bottom is cropped.
func DashboardImage(d *Dashboard, width, height, scale float64, o Options) *image.RGBA {
	if height <= 0 {
		height = DashboardHeight(d, width)
		r := NewRaster(int(width), int(height), scale)
		DrawDashboard(r, d, width, height, o)
		return r.Img
	}
	if d.Fill {
		// Rows take the frame height; nothing is scaled down.
		r := NewRaster(int(width), int(height), scale)
		DrawDashboard(r, d, width, height, o)
		return r.Img
	}
	// Laid out at virtual width width/fit, the natural height H must satisfy
	// H*fit <= height. H shrinks as the virtual width grows (fewer wraps),
	// so a few iterations converge.
	fit := 1.0
	for i := 0; i < 4; i++ {
		natural := DashboardHeight(d, width/fit)
		if natural*fit <= height+0.5 {
			break
		}
		fit = max(0.5, min(fit, height/natural))
	}
	vw, vh := width/fit, height/fit
	r := NewRaster(int(vw), int(vh), scale*fit)
	DrawDashboard(r, d, vw, vh, o)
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

// JPEG encodes an image for MJPEG streams.
func JPEG(img image.Image, quality int) []byte {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality})
	return buf.Bytes()
}
