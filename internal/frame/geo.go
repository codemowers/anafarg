package frame

// Geo uses UTC milliseconds and WGS84 degrees. A missing altitude is unknown,
// never silently ground level. Tracks carry entity/stage labels, not fixed
// domain-specific structs, so the renderer also works for vehicles and probes.
type Geo struct {
	Perspective bool       `json:"perspective"`
	HasAltitude bool       `json:"hasAltitude"`
	MaxGapMS    int64      `json:"maxGapMs"`
	ColorBy     string     `json:"colorBy"`
	Tracks      []GeoTrack `json:"tracks"`
}
type GeoTrack struct {
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
	Color  string            `json:"color"`
	Points []GeoPoint        `json:"points"`
}
type GeoPoint struct {
	T         int64    `json:"t"`
	Latitude  float64  `json:"lat"`
	Longitude float64  `json:"lng"`
	Altitude  *float64 `json:"altitude_m,omitempty"`
	Break     bool     `json:"break,omitempty"`
}
