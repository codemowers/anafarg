package render

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"math"
)

// drawValueBands paints value intervals at the requested width and opacity.
func drawValueBands(c Canvas, bands []v1alpha1.Band, x, top, width, height float64, yOf func(float64) float64, opacity float64) {
	for _, band := range bands {
		bottom, upper := top+height, top
		if band.Min != nil {
			bottom = math.Max(top, math.Min(top+height, yOf(*band.Min)))
		}
		if band.Max != nil {
			upper = math.Max(top, math.Min(top+height, yOf(*band.Max)))
		}
		if bottom > upper {
			c.Rect(x, upper, width, bottom-upper, WithAlpha(band.Color, opacity), 0)
		}
	}
}
