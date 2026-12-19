package v1alpha1

import (
	"github.com/codemowers/anafarg/internal/presentation"
	"slices"
)

// EnumValues is shared by runtime validation, CRD generation and explorer options.
var EnumValues = map[string][]string{
	"ObjectRef.kind":          {"Prometheus", KindDataSource, KindClusterDataSource},
	"ChartSpec.timeAxis":      {"absolute", "relative"},
	"FamilyRef.type":          {"rate", "line", "heatmap", "state", "info"},
	"ChartSpec.referenceView": {"overlay", "strip", "adaptive"},
	"ChartSpec.view":          {"cumulative", "latest", "mean", "quantile"},
	"ChartSpec.render":        {"auto", "line", "area", "table", "state", "heatmap", "runtime", "gauge", "duration", "countdown", "map", "map3d"},
	"SeriesRef.role":          presentation.Roles,
	"Aggregate.op":            {"sum", "avg", "min", "max", "count"},
	"Combine.op":              {"difference", "ratio", "sum"},
	"Combine.denominator":     {"positive"},
	"Top.at":                  {"end"},
	"LinkAccess.mode":         {"unlisted", "public"},
}

func enumValid(key, value string) bool { return slices.Contains(EnumValues[key], value) }

type RenderMode struct {
	Name      string   `json:"name"`
	Label     string   `json:"label"`
	Families  []string `json:"families,omitempty"`
	Timestamp bool     `json:"timestamp,omitempty"`
	Meters    bool     `json:"meters,omitempty"`
	Geo       bool     `json:"geo,omitempty"`
}

var RenderModes = []RenderMode{
	{Name: "map", Label: "Map · 2D", Geo: true},
	{Name: "map3d", Label: "Map · 3D", Geo: true},
	{Name: "line", Label: "Line", Families: []string{"line", "rate", "state", "heatmap"}},
	{Name: "area", Label: "Stacked area", Families: []string{"line", "rate", "state", "heatmap"}},
	{Name: "table", Label: "Table"},
	{Name: "heatmap", Label: "Heatmap", Families: []string{"heatmap"}},
	{Name: "state", Label: "State timeline", Families: []string{"state"}},
	{Name: "duration", Label: "Value durations", Families: []string{"line"}},
	{Name: "runtime", Label: "Runtime epochs", Timestamp: true},
	{Name: "countdown", Label: "Time remaining", Timestamp: true},
	{Name: "gauge", Label: "Gauge", Meters: true},
}
