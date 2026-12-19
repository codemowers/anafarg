package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"math"
)

// Offline exports share this projected renderer for SVG and raster. The browser
// enhances the same normalized frame with the portable MapLibre 2D/3D view.
func drawGeo(c Canvas, f *frame.Frame, x, y, w, h float64, o Options) {
	geo := f.Geo
	if len(geo.Tracks) == 0 {
		drawMessage(c, x, y, w, h, "No paired positions", "Missing fixes remain gaps; no trajectory is inferred.", o.Theme.Muted, o)
		return
	}
	reference := geo.Tracks[0].Points[0]
	project := func(p frame.GeoPoint) Pt {
		east := (p.Longitude - reference.Longitude) * 111320 * math.Cos(reference.Latitude*math.Pi/180)
		north := (p.Latitude - reference.Latitude) * 111320
		if geo.Perspective {
			height := 0.
			if p.Altitude != nil {
				height = *p.Altitude
			}
			return Pt{X: (east - north) * .7071, Y: (east+north)*.3536 - height}
		}
		return Pt{X: east, Y: -north}
	}
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, track := range geo.Tracks {
		for _, p := range track.Points {
			q := project(p)
			minX = math.Min(minX, q.X)
			maxX = math.Max(maxX, q.X)
			minY = math.Min(minY, q.Y)
			maxY = math.Max(maxY, q.Y)
		}
	}
	scale := math.Min((w-32)/math.Max(100, maxX-minX), (h-45)/math.Max(100, maxY-minY))
	screen := func(p frame.GeoPoint) Pt {
		q := project(p)
		return Pt{X: x + w/2 + (q.X-(minX+maxX)/2)*scale, Y: y + (h-24)/2 + (q.Y-(minY+maxY)/2)*scale}
	}
	for i := 1; i < 5; i++ {
		c.Polyline([]Pt{{X: x + w*float64(i)/5, Y: y}, {X: x + w*float64(i)/5, Y: y + h - 24}}, o.Theme.Grid, .5, nil)
		c.Polyline([]Pt{{X: x, Y: y + (h-24)*float64(i)/5}, {X: x + w, Y: y + (h-24)*float64(i)/5}}, o.Theme.Grid, .5, nil)
	}
	for _, track := range geo.Tracks {
		points := []Pt{}
		flush := func() {
			if len(points) > 1 {
				c.Polyline(points, track.Color, 2.5, nil)
			}
			points = nil
		}
		for _, p := range track.Points {
			if p.Break {
				flush()
			}
			points = append(points, screen(p))
		}
		flush()
		if len(track.Points) > 0 {
			p := screen(track.Points[len(track.Points)-1])
			c.Circle(p.X, p.Y, 3, track.Color)
		}
	}
	label := "2D · WGS84 track"
	if geo.Perspective {
		label = "3D · altitude in metres"
	}
	c.Text(x, y+h-5, label, 11, o.Theme.Muted, Start, Regular)
}
