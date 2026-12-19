// Package render draws frames and dashboards onto a Canvas. The SVG and
// raster backends share every layout decision, including text measurement
// with the embedded Inter fonts, so browser SVG, PNG, MJPEG and framebuffer
// output agree.
package render

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"sync"

	"github.com/codemowers/anafarg/internal/typeface"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

type Pt struct{ X, Y float64 }

type Anchor int

const (
	Start Anchor = iota
	Middle
	End
)

type Weight int

const (
	Regular Weight = iota
	Medium
	Mono
)

// Canvas is the drawing surface. Colors are #rgb, #rrggbb or #rrggbbaa.
type Canvas interface {
	Rect(x, y, w, h float64, fill string, radius float64)
	Polyline(pts []Pt, stroke string, width float64, dash []float64)
	Polygon(pts []Pt, fill string)
	Circle(cx, cy, r float64, fill string)
	Text(x, y float64, s string, size float64, fill string, anchor Anchor, weight Weight)
	// Begin and End group elements; attrs become data-* attributes in SVG.
	Begin(class string, attrs map[string]string)
	End()
	Clip(x, y, w, h float64)
	Unclip()
}

var (
	fontsOnce sync.Once
	fonts     map[Weight]*opentype.Font
	facesMu   sync.Mutex
	faces     = map[faceKey]font.Face{}
)

type faceKey struct {
	w    Weight
	size float64
}

func loadFonts() {
	fonts = map[Weight]*opentype.Font{}
	for w, data := range map[Weight][]byte{Regular: typeface.Regular, Medium: typeface.Medium, Mono: typeface.Mono} {
		f, err := opentype.Parse(data)
		if err != nil {
			panic(err)
		}
		fonts[w] = f
	}
}

// Face returns a cached font face.
func Face(size float64, w Weight) font.Face {
	fontsOnce.Do(loadFonts)
	k := faceKey{w, size}
	facesMu.Lock()
	defer facesMu.Unlock()
	if f, ok := faces[k]; ok {
		return f
	}
	f, err := opentype.NewFace(fonts[w], &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	faces[k] = f
	return f
}

// Measure returns the advance width of s.
func Measure(s string, size float64, w Weight) float64 {
	s, w = textPresentation(s, w)
	face := Face(size, w)
	facesMu.Lock()
	defer facesMu.Unlock()
	return fixedFloat(font.MeasureString(face, s))
}

func fixedFloat(v fixed.Int26_6) float64 { return float64(v) / 64 }

// Ellipsize shortens s to fit width.
func Ellipsize(s string, size float64, w Weight, width float64) string {
	if width <= 0 {
		return ""
	}
	original := s
	s, w = textPresentation(s, w)
	if Measure(s, size, w) <= width {
		return s
	}
	suffix := "…"
	if w == Mono {
		suffix += " #" + labelID(original)
	}
	if Measure(suffix, size, w) > width {
		return ""
	}
	r := []rune(s)
	lo, hi := 0, len(r)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if Measure(string(r[:mid])+suffix, size, w) <= width {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ""
	}
	return string(r[:lo]) + suffix
}

// ParseColor decodes #rgb, #rrggbb and #rrggbbaa.
func ParseColor(s string) color.NRGBA {
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) == 6 {
		s += "ff"
	}
	if len(s) != 8 {
		return color.NRGBA{A: 255}
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{A: 255}
	}
	return color.NRGBA{R: uint8(v >> 24), G: uint8(v >> 16), B: uint8(v >> 8), A: uint8(v)}
}

// WithAlpha returns color c with alpha a in [0,1].
func WithAlpha(c string, a float64) string {
	n := ParseColor(c)
	return fmt.Sprintf("#%02x%02x%02x%02x", n.R, n.G, n.B, uint8(a*float64(n.A)+0.5))
}

// Mix blends a toward b by t.
func Mix(a, b string, t float64) string {
	x, y := ParseColor(a), ParseColor(b)
	l := func(p, q uint8) uint8 { return uint8(float64(p)*(1-t) + float64(q)*t + 0.5) }
	return fmt.Sprintf("#%02x%02x%02x", l(x.R, y.R), l(x.G, y.G), l(x.B, y.B))
}

// Theme holds color tokens.
type Theme struct {
	Name       string
	Background string
	Panel      string
	Border     string
	Text       string
	Muted      string
	Grid       string
	Axis       string
	Danger     string
	Warning    string
	Heat       []string
}

var Light = Theme{
	Name: "light", Background: "#ffffff", Panel: "#ffffff", Border: "#c3ccd7",
	Text: "#202936", Muted: "#4b5563", Grid: "#e8ecf1", Axis: "#a6b2c1",
	Danger: "#e7000b", Warning: "#8a6508",
	Heat: []string{"#f3f6fb", "#c6dbef", "#6baed6", "#2171b5", "#08306b"},
}

var Dark = Theme{
	Name: "dark", Background: "#0a0a0a", Panel: "#171717", Border: "#ffffff1a",
	Text: "#fafafa", Muted: "#a1a1a1", Grid: "#ffffff1a", Axis: "#ffffff26",
	Danger: "#ff6467", Warning: "#f9c74f",
	Heat: []string{"#1b2030", "#24476b", "#2f7bb6", "#6fb6e8", "#e8f4ff"},
}

// ThemeByName returns light unless name is dark.
func ThemeByName(name string) Theme {
	if name == "dark" {
		return Dark
	}
	return Light
}

// HeatColor interpolates the theme's sequential scale at t in [0,1].
func (t Theme) HeatColor(v float64) string {
	if v <= 0 {
		return t.Heat[0]
	}
	if v >= 1 {
		return t.Heat[len(t.Heat)-1]
	}
	pos := v * float64(len(t.Heat)-1)
	i := int(pos)
	return Mix(t.Heat[i], t.Heat[i+1], pos-float64(i))
}
