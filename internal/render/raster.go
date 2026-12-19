package render

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// Raster draws onto an RGBA image with anti-aliasing. Coordinates are in
// CSS pixels and multiplied by Scale.
type Raster struct {
	Img   *image.RGBA
	Scale float64
	clips []image.Rectangle
}

func NewRaster(w, h int, scale float64) *Raster {
	if scale <= 0 {
		scale = 1
	}
	img := image.NewRGBA(image.Rect(0, 0, int(math.Ceil(float64(w)*scale)), int(math.Ceil(float64(h)*scale))))
	return &Raster{Img: img, Scale: scale}
}

func (r *Raster) clip() image.Rectangle {
	if n := len(r.clips); n > 0 {
		return r.clips[n-1]
	}
	return r.Img.Bounds()
}

func (r *Raster) dst() draw.Image {
	return r.Img.SubImage(r.clip()).(*image.RGBA)
}

// fill rasterizes polygons with one consistent (negative) orientation so
// overlapping parts saturate instead of cancelling.
func (r *Raster) fill(polys [][]Pt, c string) {
	col := ParseColor(c)
	if col.A == 0 || len(polys) == 0 {
		return
	}
	// The mask covers only the clipped bounding box; its origin is box.Min.
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, poly := range polys {
		for _, p := range poly {
			minX, minY = math.Min(minX, p.X*r.Scale), math.Min(minY, p.Y*r.Scale)
			maxX, maxY = math.Max(maxX, p.X*r.Scale), math.Max(maxY, p.Y*r.Scale)
		}
	}
	box := image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX))+1, int(math.Ceil(maxY))+1).Intersect(r.clip())
	if box.Empty() {
		return
	}
	ox, oy := float64(box.Min.X), float64(box.Min.Y)
	z := vector.NewRasterizer(box.Dx(), box.Dy())
	for _, poly := range polys {
		if len(poly) < 3 {
			continue
		}
		if area(poly) > 0 {
			poly = reversed(poly)
		}
		z.MoveTo(float32(poly[0].X*r.Scale-ox), float32(poly[0].Y*r.Scale-oy))
		for _, p := range poly[1:] {
			z.LineTo(float32(p.X*r.Scale-ox), float32(p.Y*r.Scale-oy))
		}
		z.ClosePath()
	}
	z.DrawOp = draw.Over
	z.Draw(r.Img, box, image.NewUniform(col), image.Point{})
}

func area(poly []Pt) float64 {
	a := 0.0
	for i := range poly {
		j := (i + 1) % len(poly)
		a += poly[i].X*poly[j].Y - poly[j].X*poly[i].Y
	}
	return a / 2
}

func reversed(poly []Pt) []Pt {
	out := make([]Pt, len(poly))
	for i, p := range poly {
		out[len(poly)-1-i] = p
	}
	return out
}

func circlePoly(cx, cy, rad float64) []Pt {
	n := int(math.Max(8, math.Min(48, rad*6)))
	out := make([]Pt, n)
	for i := range out {
		a := 2 * math.Pi * float64(i) / float64(n)
		out[i] = Pt{cx + rad*math.Cos(a), cy + rad*math.Sin(a)}
	}
	return out
}

func (r *Raster) Rect(x, y, w, h float64, fill string, radius float64) {
	if w <= 0 || h <= 0 {
		return
	}
	if radius <= 0 {
		r.fill([][]Pt{{{x, y}, {x + w, y}, {x + w, y + h}, {x, y + h}}}, fill)
		return
	}
	radius = math.Min(radius, math.Min(w, h)/2)
	var poly []Pt
	corner := func(cx, cy, start float64) {
		for i := 0; i <= 6; i++ {
			a := start + float64(i)*math.Pi/12
			poly = append(poly, Pt{cx + radius*math.Cos(a), cy + radius*math.Sin(a)})
		}
	}
	corner(x+w-radius, y+radius, -math.Pi/2)
	corner(x+w-radius, y+h-radius, 0)
	corner(x+radius, y+h-radius, math.Pi/2)
	corner(x+radius, y+radius, math.Pi)
	r.fill([][]Pt{poly}, fill)
}

func (r *Raster) Polyline(pts []Pt, stroke string, width float64, dash []float64) {
	if len(pts) < 2 {
		return
	}
	segments := [][]Pt{pts}
	if len(dash) >= 2 {
		segments = dashed(pts, dash)
	}
	hw := width / 2
	var polys [][]Pt
	for _, seg := range segments {
		for i := 0; i+1 < len(seg); i++ {
			a, b := seg[i], seg[i+1]
			dx, dy := b.X-a.X, b.Y-a.Y
			l := math.Hypot(dx, dy)
			if l == 0 {
				continue
			}
			nx, ny := -dy/l*hw, dx/l*hw
			polys = append(polys, []Pt{{a.X + nx, a.Y + ny}, {b.X + nx, b.Y + ny}, {b.X - nx, b.Y - ny}, {a.X - nx, a.Y - ny}})
		}
		for _, p := range seg {
			polys = append(polys, circlePoly(p.X, p.Y, hw))
		}
	}
	r.fill(polys, stroke)
}

func dashed(pts []Pt, dash []float64) [][]Pt {
	var out [][]Pt
	var cur []Pt
	di, left, on := 0, dash[0], true
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		l := math.Hypot(b.X-a.X, b.Y-a.Y)
		pos := 0.0
		for pos < l {
			step := math.Min(left, l-pos)
			p0 := Pt{a.X + (b.X-a.X)*pos/l, a.Y + (b.Y-a.Y)*pos/l}
			p1 := Pt{a.X + (b.X-a.X)*(pos+step)/l, a.Y + (b.Y-a.Y)*(pos+step)/l}
			if on {
				if len(cur) == 0 {
					cur = append(cur, p0)
				}
				cur = append(cur, p1)
			}
			pos += step
			left -= step
			if left <= 1e-9 {
				if on && len(cur) > 1 {
					out = append(out, cur)
				}
				cur = nil
				on = !on
				di = (di + 1) % len(dash)
				left = dash[di]
			}
		}
	}
	if on && len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

func (r *Raster) Polygon(pts []Pt, fill string) { r.fill([][]Pt{pts}, fill) }

func (r *Raster) Circle(cx, cy, rad float64, fill string) {
	r.fill([][]Pt{circlePoly(cx, cy, rad)}, fill)
}

func (r *Raster) Text(x, y float64, s string, size float64, fill string, anchor Anchor, weight Weight) {
	s, weight = textPresentation(s, weight)
	if s == "" {
		return
	}
	face := Face(size*r.Scale, weight)
	facesMu.Lock()
	defer facesMu.Unlock()
	px := x * r.Scale
	if anchor != Start {
		w := fixedFloat(font.MeasureString(face, s))
		if anchor == Middle {
			px -= w / 2
		} else {
			px -= w
		}
	}
	d := font.Drawer{
		Dst:  r.dst(),
		Src:  image.NewUniform(color.NRGBAModel.Convert(ParseColor(fill))),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.Int26_6(px * 64), Y: fixed.Int26_6(y * r.Scale * 64)},
	}
	d.DrawString(s)
}

func (r *Raster) Begin(string, map[string]string) {}
func (r *Raster) End()                            {}

func (r *Raster) Clip(x, y, w, h float64) {
	rect := image.Rect(int(math.Floor(x*r.Scale)), int(math.Floor(y*r.Scale)), int(math.Ceil((x+w)*r.Scale)), int(math.Ceil((y+h)*r.Scale)))
	r.clips = append(r.clips, rect.Intersect(r.clip()))
}

func (r *Raster) Unclip() {
	if n := len(r.clips); n > 0 {
		r.clips = r.clips[:n-1]
	}
}
