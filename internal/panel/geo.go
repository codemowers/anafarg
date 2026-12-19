package panel

import (
	"fmt"
	"math"
	"sort"
	"strings"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/prom"
)

// Coordinates joins axes only within the same entity and at equal query
// timestamps. Ambiguous joins fail rather than mixing receivers or tenants.
func Coordinates(axes [][]prom.Series, spec *api.GeoSource, perspective bool, gapMS int64, identityLabels ...string) (*frame.Geo, error) {
	out := &frame.Geo{Perspective: perspective, HasAltitude: len(axes) == 3, MaxGapMS: gapMS, ColorBy: spec.ColorBy, Tracks: []frame.GeoTrack{}}
	if out.ColorBy == "" {
		out.ColorBy = "stage"
	}
	type entity struct {
		labels map[string]string
		axes   map[int][]prom.Point
	}
	groups := map[string]*entity{}
	for axis, series := range axes {
		for _, s := range series {
			labels := prom.Labels{}
			if len(spec.By) == 0 {
				for key, v := range s.Labels {
					if key != "__name__" {
						labels[key] = v
					}
				}
			} else {
				for _, key := range append(append(append([]string{}, spec.By...), identityLabels...), "namespace", out.ColorBy) {
					if v, ok := s.Labels[key]; ok {
						labels[key] = v
					}
				}
			}
			key := labels.Key()
			g := groups[key]
			if g == nil {
				g = &entity{labels, map[int][]prom.Point{}}
				groups[key] = g
			}
			if _, ok := g.axes[axis]; ok {
				return nil, fmt.Errorf("ambiguous coordinate series; refine geo.by or match to identify each receiver")
			}
			g.axes[axis] = s.Points
		}
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		g := groups[key]
		latitudes, ok := g.axes[0]
		if !ok {
			continue
		}
		longitudes, ok := g.axes[1]
		if !ok {
			continue
		}
		lon := map[int64]float64{}
		for _, p := range longitudes {
			lon[p.T] = p.V
		}
		alt := map[int64]float64{}
		for _, p := range g.axes[2] {
			alt[p.T] = p.V
		}
		track := frame.GeoTrack{Labels: g.labels, Color: geoColor(g.labels[out.ColorBy]), Name: geoName(g.labels, out.ColorBy), Points: []frame.GeoPoint{}}
		last := int64(0)
		broken := true
		for _, p := range latitudes {
			lng, ok := lon[p.T]
			if !ok || !finiteGeo(p.V) || !finiteGeo(lng) || math.Abs(p.V) > 90 || math.Abs(lng) > 180 {
				broken = true
				continue
			}
			point := frame.GeoPoint{T: p.T, Latitude: p.V, Longitude: lng, Break: broken || (last != 0 && p.T-last > gapMS)}
			if h, ok := alt[p.T]; ok && finiteGeo(h) {
				point.Altitude = &h
			}
			if perspective && point.Altitude == nil {
				broken = true
				continue
			}
			if len(track.Points) > 0 && math.Abs(lng-track.Points[len(track.Points)-1].Longitude) > 180 {
				point.Break = true
			}
			if len(track.Points) >= 100000 {
				return nil, fmt.Errorf("coordinate track exceeds 100000 points; narrow the interval")
			}
			track.Points = append(track.Points, point)
			last = p.T
			broken = false
		}
		if len(track.Points) > 0 {
			out.Tracks = append(out.Tracks, track)
		}
	}
	return out, nil
}
func finiteGeo(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func geoName(labels map[string]string, color string) string {
	parts := []string{}
	if v := labels[color]; v != "" {
		parts = append(parts, v)
	}
	for _, key := range []string{"sensor", "instance"} {
		if v := labels[key]; v != "" {
			parts = append(parts, key+"="+v)
		}
	}
	if len(parts) == 0 {
		return "Track"
	}
	return strings.Join(parts, " · ")
}
func geoColor(value string) string {
	switch value {
	case "unknown", "":
		return "#64748b"
	}
	var h uint32 = 2166136261
	for _, b := range []byte(value) {
		h = (h ^ uint32(b)) * 16777619
	}
	colors := []string{"#2563eb", "#c026d3", "#d97706", "#0891b2", "#16a34a"}
	return colors[int(h)%len(colors)]
}
