package panel

import (
	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/prom"
	"testing"
)

func TestCoordinateRolesPreserveStageAndGaps(t *testing.T) {
	labels := prom.Labels{"namespace": "team-a", "recording_id": "one", "revision": "rev", "stage": "outbound", "sensor": "gps"}
	axes := [][]prom.Series{{{Labels: labels, Points: []prom.Point{{T: 1000, V: 58}, {T: 1500, V: 58.1}, {T: 20000, V: 59}}}}, {{Labels: labels, Points: []prom.Point{{T: 1000, V: 24}, {T: 1500, V: 24.1}, {T: 20000, V: 25}}}}, {{Labels: labels, Points: []prom.Point{{T: 1000, V: 100}, {T: 1500, V: 200}, {T: 20000, V: 300}}}}}
	geo, err := Coordinates(axes, &api.GeoSource{ColorBy: "stage"}, true, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(geo.Tracks) != 1 || geo.Tracks[0].Labels["stage"] != "outbound" || geo.Tracks[0].Color != geoColor("outbound") {
		t.Fatalf("label grouping lost: %+v", geo)
	}
	points := geo.Tracks[0].Points
	if len(points) != 3 || points[1].Break || !points[2].Break || points[0].Altitude == nil || *points[0].Altitude != 100 {
		t.Fatal("wrong coordinate pairing/gaps")
	}
	// Different import revisions must never be paired even when by omits them.
	axes[1][0].Labels = prom.Labels{"namespace": "team-a", "recording_id": "one", "revision": "other", "stage": "outbound"}
	geo, err = Coordinates(axes, &api.GeoSource{By: []string{"stage"}}, true, 5000, "recording_id", "revision")
	if err != nil {
		t.Fatal(err)
	}
	if len(geo.Tracks) != 0 {
		t.Fatal("joined different revisions")
	}
}
func TestCoordinateAmbiguityAndUnknownAltitude(t *testing.T) {
	s := prom.Series{Labels: prom.Labels{"sensor": "a"}, Points: []prom.Point{{T: 1000, V: 50}}}
	axes := [][]prom.Series{{s, s}, {s}}
	if _, err := Coordinates(axes, &api.GeoSource{}, false, 5000); err == nil {
		t.Fatal("accepted ambiguous axes")
	}
	axes = [][]prom.Series{{s}, {s}, nil}
	geo, err := Coordinates(axes, &api.GeoSource{}, true, 5000, "recording_id", "revision")
	if err != nil {
		t.Fatal(err)
	}
	if len(geo.Tracks) != 0 {
		t.Fatal("invented missing altitude")
	}
	geo, err = Coordinates(axes, &api.GeoSource{}, false, 5000)
	if err != nil || len(geo.Tracks) != 1 {
		t.Fatal("2D should retain valid paired coordinates")
	}
}
