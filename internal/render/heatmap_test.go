package render

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"testing"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/units"
)

func TestHeatmapBoundaryLabelsKeepEndpoints(t *testing.T) {
	for _, buckets := range []int{1, 10, 11, 12, 23, 100} {
		for _, height := range []float64{100, 220, 400} {
			for _, overflow := range []bool{false, true} {
				t.Run(fmt.Sprintf("buckets=%d/height=%g/overflow=%t", buckets, height, overflow), func(t *testing.T) {
					hm := &frame.Heatmap{BoundUnit: "seconds", Times: []int64{60000}, Overflow: overflow}
					for i := 1; i <= buckets; i++ {
						hm.Bounds = append(hm.Bounds, float64(i)/1000)
					}
					rows := buckets
					if overflow {
						rows++
					}
					hm.Rates = [][]float64{make([]float64, rows)}
					fr := &frame.Frame{Heatmap: hm, Start: 0, End: 60000, Step: 60000}
					canvas := NewSVG(600, height, nil)
					g := drawHeatmap(canvas, fr, 0, 0, 600, height, Options{Theme: Light})
					decoder := xml.NewDecoder(strings.NewReader(string(canvas.Bytes())))
					labels := map[string]int{}
					var positions []float64
					for {
						token, err := decoder.Token()
						if err == io.EOF {
							break
						}
						if err != nil {
							t.Fatal(err)
						}
						start, ok := token.(xml.StartElement)
						if !ok || start.Name.Local != "text" {
							continue
						}
						var x, y float64
						for _, attr := range start.Attr {
							if attr.Name.Local == "x" {
								x, _ = strconv.ParseFloat(attr.Value, 64)
							}
							if attr.Name.Local == "y" {
								y, _ = strconv.ParseFloat(attr.Value, 64)
							}
						}
						if math.Abs(x-(g.X+g.W+8)) > 0.1 {
							continue
						}
						var text string
						if err := decoder.DecodeElement(&text, &start); err != nil {
							t.Fatal(err)
						}
						labels[text]++
						for _, previous := range positions {
							if math.Abs(previous-y) < 12 {
								t.Fatalf("overlapping boundary labels at %g and %g", previous, y)
							}
						}
						positions = append(positions, y)
					}
					terminal := units.Format(hm.Bounds[len(hm.Bounds)-1], hm.BoundUnit, false)
					if overflow {
						terminal = "∞"
					}
					if labels[terminal] != 1 || labels["0s"] != 1 {
						t.Fatalf("endpoint labels missing or duplicated: %v", labels)
					}
				})
			}
		}
	}
}
