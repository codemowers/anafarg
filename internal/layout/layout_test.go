package layout

import (
	"math"
	"testing"
)

// Rows share a font-relative readability minimum. Extra width follows
// weights, and panels wrap when two shared minima no longer fit.
func TestWeightsAndWrapping(t *testing.T) {
	stack := []Item{{Row: &Row{Children: []Item{
		{ID: "a", Weight: 2},
		{ID: "b", Weight: 1, Height: 320},
	}}}}
	boxes, h := Compute(stack, 1076)
	if len(boxes) != 2 || math.Abs(boxes[0].W-1060.0*2/3) > 1e-9 || math.Abs(boxes[1].W-1060.0/3) > 1e-9 || math.Abs(boxes[1].X-(1060.0*2/3+Gap)) > 1e-9 {
		t.Fatalf("unexpected boxes %+v", boxes)
	}
	if boxes[0].H != 320 || h != 320 {
		t.Fatalf("a row shares its tallest child's height: %+v %v", boxes, h)
	}
	boxes, h = Compute(stack, 680)
	if boxes[0].Y != 0 || boxes[1].Y != 280+Gap || boxes[0].W != 680 || boxes[1].W != 680 {
		t.Fatalf("expected wrapping, got %+v", boxes)
	}
	if h != 280+Gap+320 {
		t.Fatalf("height %v", h)
	}
}

func TestWideChildShrinks(t *testing.T) {
	stack := []Item{{Row: &Row{Children: []Item{{ID: "a"}}}}}
	boxes, _ := Compute(stack, 240)
	if boxes[0].W != 240 {
		t.Fatalf("child wider than the viewport must shrink: %+v", boxes)
	}
}

func TestFillStretchesLinesKeepsGaps(t *testing.T) {
	stack := []Item{
		{ID: "a", Height: 200},
		{Heading: "Pods"},
		{Row: &Row{Children: []Item{{ID: "b", Height: 100}, {ID: "c", Height: 300}}}},
	}
	_, natural := Compute(stack, 1000)
	boxes, h := ComputeFill(stack, 1000, natural*2)
	if h != natural*2 {
		t.Fatalf("height %v", h)
	}
	// Lines 200 and 300 with gap 16 and heading 30: fixed 46, lines 500.
	// Target 2*546 = 1092 → factor (1092-46)/500.
	f := (natural*2 - 46) / 500
	if boxes[0].H != 200*f || boxes[2].H != 300*f || boxes[1].H != HeadingHeight {
		t.Fatalf("unexpected boxes %+v (factor %v)", boxes, f)
	}
	last := boxes[len(boxes)-1]
	if last.Y+last.H != h {
		t.Fatalf("layout must end at the frame bottom: %+v", last)
	}
	// Shrinking works the same way.
	boxes, _ = ComputeFill(stack, 1000, natural/2)
	if boxes[0].H >= 200 {
		t.Fatal("expected rows to shrink")
	}
}

func TestCollapseShrinksOnlyFullyEmptyLines(t *testing.T) {
	stack := []Item{
		{Row: &Row{Children: []Item{{ID: "a", Height: 300}, {ID: "b", Height: 300}}}},
		{Row: &Row{Children: []Item{{ID: "c", Height: 300}, {ID: "d", Height: 300}}}},
	}
	boxes, h := Compute(Collapse(stack, map[string]bool{"a": true, "c": true, "d": true}), 1000)
	if boxes[0].H != 300 || boxes[2].H != CollapsedHeight || h != 300+Gap+CollapsedHeight {
		t.Fatalf("a line shrinks only when all its panels collapsed: %+v %v", boxes, h)
	}
	if stack[1].Row.Children[0].Height != 300 {
		t.Fatal("Collapse must not modify its input")
	}
	// Filling the screen grows the remaining line, not the collapsed one.
	boxes, _ = ComputeFill(Collapse(stack, map[string]bool{"c": true, "d": true}), 1000, 900)
	if boxes[2].H != CollapsedHeight || boxes[0].H != 900-Gap-CollapsedHeight {
		t.Fatalf("fill: %+v", boxes)
	}
}

func TestSharedMinimumWrapBoundary(t *testing.T) {
	minimum := float64(PanelMinWidthEm * BaseFontSize)
	stack := []Item{{Row: &Row{Children: []Item{{ID: "a", Weight: 2}, {Stack: []Item{{ID: "b"}}, Weight: 1}}}}}
	width := 2*minimum + Gap
	boxes, _ := Compute(stack, width)
	if boxes[0].Y != boxes[1].Y || boxes[0].W != minimum || boxes[1].W != minimum {
		t.Fatalf("charts and repeated groups share the same minimum: %+v", boxes)
	}
	boxes, _ = Compute(stack, width-1)
	if boxes[1].Y <= boxes[0].Y || boxes[0].W != width-1 || boxes[1].W != width-1 {
		t.Fatalf("wrap before readability minimum is violated: %+v", boxes)
	}
}
