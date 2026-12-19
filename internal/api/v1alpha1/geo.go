package v1alpha1

import (
	"fmt"
	"regexp"
	"time"
)

// GeoSource declares coordinate roles. By is a presentation join, applied
// after every axis query has passed the normal tenant selector enforcement.
// Time remains the sample timestamp. ColorBy refers to a series label.
type GeoSource struct {
	Latitude  FamilyRef  `json:"latitude"`
	Longitude FamilyRef  `json:"longitude"`
	Altitude  *FamilyRef `json:"altitude,omitempty"`
	By        []string   `json:"by,omitempty"`
	ColorBy   string     `json:"colorBy,omitempty"`
	MaxGap    string     `json:"maxGap,omitempty"`
}

func (g *GeoSource) Validate() error {
	for _, f := range append([]FamilyRef{g.Latitude, g.Longitude}, func() []FamilyRef {
		if g.Altitude != nil {
			return []FamilyRef{*g.Altitude}
		}
		return nil
	}()...) {
		if f.Job == "" || f.Job == "*" || f.Name == "" {
			return fmt.Errorf("coordinates require exact job and metric names")
		}
	}
	if len(g.By) > 12 {
		return fmt.Errorf("geo.by takes at most 12 entity labels")
	}
	for _, key := range append(append([]string{}, g.By...), g.ColorBy) {
		if key != "" && !regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`).MatchString(key) {
			return fmt.Errorf("invalid coordinate entity/color label")
		}
	}
	if g.MaxGap != "" {
		d, err := time.ParseDuration(g.MaxGap)
		if err != nil || d < time.Millisecond || d > time.Hour {
			return fmt.Errorf("geo.maxGap must be 1ms to 1h")
		}
	}
	return nil
}
