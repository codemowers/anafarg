package render

import (
	"bytes"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
)

// FontFamily matches Driftmower and the embedded Inter faces used by raster output.
const FontFamily = "Inter, ui-sans-serif, system-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif"

// SVG writes a self-contained SVG document: no scripts, no external references.
type SVG struct {
	buf    bytes.Buffer
	clipID int
	open   []string
}

func NewSVG(w, h float64, attrs map[string]string) *SVG {
	s := &SVG{}
	fmt.Fprintf(&s.buf, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s" font-family="%s" font-variant-ligatures="none"`,
		f(w), f(h), f(w), f(h), html.EscapeString(FontFamily))
	s.attrs(attrs)
	s.buf.WriteString(">")
	return s
}

func f(v float64) string {
	return strconv.FormatFloat(float64(int64(v*10+sign(v)*0.5))/10, 'f', -1, 64)
}

func sign(v float64) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

func (s *SVG) attrs(attrs map[string]string) {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&s.buf, ` data-%s="%s"`, k, html.EscapeString(attrs[k]))
	}
}

func paint(attr, c string) string {
	n := ParseColor(c)
	out := fmt.Sprintf(`%s="#%02x%02x%02x"`, attr, n.R, n.G, n.B)
	if n.A != 255 {
		out += fmt.Sprintf(` %s-opacity="%s"`, attr, strconv.FormatFloat(float64(n.A)/255, 'f', 3, 64))
	}
	return out
}

func fillAttr(c string) string { return paint("fill", c) }

func strokeAttr(c string) string { return paint("stroke", c) }

func (s *SVG) Rect(x, y, w, h float64, fill string, radius float64) {
	if w <= 0 || h <= 0 {
		return
	}
	r := ""
	if radius > 0 {
		r = ` rx="` + f(radius) + `"`
	}
	fmt.Fprintf(&s.buf, `<rect x="%s" y="%s" width="%s" height="%s"%s %s/>`, f(x), f(y), f(w), f(h), r, fillAttr(fill))
}

func points(pts []Pt) string {
	var b strings.Builder
	for i, p := range pts {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(f(p.X))
		b.WriteByte(',')
		b.WriteString(f(p.Y))
	}
	return b.String()
}

func (s *SVG) Polyline(pts []Pt, stroke string, width float64, dash []float64) {
	if len(pts) < 2 {
		return
	}
	d := ""
	if len(dash) > 0 {
		parts := make([]string, len(dash))
		for i, v := range dash {
			parts[i] = f(v)
		}
		d = ` stroke-dasharray="` + strings.Join(parts, " ") + `"`
	}
	fmt.Fprintf(&s.buf, `<polyline points="%s" fill="none" %s stroke-width="%s" stroke-linejoin="round" stroke-linecap="round"%s/>`,
		points(pts), strokeAttr(stroke), f(width), d)
}

func (s *SVG) Polygon(pts []Pt, fill string) {
	if len(pts) < 3 {
		return
	}
	fmt.Fprintf(&s.buf, `<polygon points="%s" %s/>`, points(pts), fillAttr(fill))
}

func (s *SVG) Circle(cx, cy, r float64, fill string) {
	fmt.Fprintf(&s.buf, `<circle cx="%s" cy="%s" r="%s" %s/>`, f(cx), f(cy), f(r), fillAttr(fill))
}

func (s *SVG) Text(x, y float64, text string, size float64, fill string, anchor Anchor, weight Weight) {
	text, weight = textPresentation(text, weight)
	if text == "" {
		return
	}
	a := ""
	switch anchor {
	case Middle:
		a = ` text-anchor="middle"`
	case End:
		a = ` text-anchor="end"`
	}
	w := ""
	if weight == Mono {
		w = ` font-family="JetBrains Mono, ui-monospace, monospace"`
	}
	if weight == Medium {
		w = ` font-weight="500"`
	}
	fmt.Fprintf(&s.buf, `<text x="%s" y="%s" font-size="%s"%s%s %s>%s</text>`, f(x), f(y), f(size), a, w, fillAttr(fill), html.EscapeString(text))
}

func (s *SVG) Link(href string) {
	fmt.Fprintf(&s.buf, `<a href="%s" target="_blank" rel="noopener noreferrer" style="text-decoration:underline">`, html.EscapeString(href))
	s.open = append(s.open, "</a>")
}

func (s *SVG) Begin(class string, attrs map[string]string) {
	s.buf.WriteString("<g")
	if class != "" {
		fmt.Fprintf(&s.buf, ` class="%s"`, html.EscapeString(class))
	}
	s.attrs(attrs)
	s.buf.WriteString(">")
	s.open = append(s.open, "</g>")
}

func (s *SVG) End() {
	if n := len(s.open); n > 0 {
		s.buf.WriteString(s.open[n-1])
		s.open = s.open[:n-1]
	}
}

func (s *SVG) Clip(x, y, w, h float64) {
	s.clipID++
	id := fmt.Sprintf("c%d", s.clipID)
	fmt.Fprintf(&s.buf, `<clipPath id="%s"><rect x="%s" y="%s" width="%s" height="%s"/></clipPath><g clip-path="url(#%s)">`, id, f(x), f(y), f(w), f(h), id)
	s.open = append(s.open, "</g>")
}

func (s *SVG) Unclip() { s.End() }

// Bytes closes the document.
func (s *SVG) Bytes() []byte {
	for len(s.open) > 0 {
		s.End()
	}
	s.buf.WriteString("</svg>")
	return s.buf.Bytes()
}

// Fragment returns the document with a unique clip-path prefix so several
// inline SVGs can share one HTML page.
func (s *SVG) Fragment(prefix string) []byte {
	b := s.Bytes()
	b = bytes.ReplaceAll(b, []byte(`id="c`), []byte(`id="`+prefix+`c`))
	return bytes.ReplaceAll(b, []byte(`url(#c`), []byte(`url(#`+prefix+`c`))
}
