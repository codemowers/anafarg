package v1alpha1

import (
	"math"
	"testing"
)

func TestValueBands(t *testing.T) {
	n := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		name    string
		bands   []Band
		invalid bool
	}{
		{"open", []Band{{Max: n(-80), Color: "#e5484d"}, {Min: n(-80), Max: n(-67), Color: "#e8c33d"}, {Min: n(-67), Color: "#2fb990"}}, false},
		{"overlap", []Band{{Max: n(-70), Color: "#e5484d"}, {Min: n(-80), Color: "#2fb990"}}, true},
		{"empty", []Band{{Min: n(-80), Max: n(-80), Color: "#e5484d"}}, true},
		{"infinite", []Band{{Min: n(math.Inf(-1)), Color: "#e5484d"}}, true},
		{"color", []Band{{Color: "red"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := ChartSpec{Metric: &FamilyRef{Job: "radio", Name: "rssi"}, Bands: tc.bands}
			if err := s.Validate(); (err != nil) != tc.invalid {
				t.Fatalf("validation: %v", err)
			}
		})
	}
}
