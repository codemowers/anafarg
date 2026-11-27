// Package layout computes panel rectangles from the dashboard layout tree.
// The browser uses the same weighted proportions and minimum-width wrapping;
// exports and the framebuffer helper use this code.
package layout

import (
	"math"
)

// Item is resolved layout data. Intrinsic chart dimensions are resolved
// before layout, rather than appearing as duplicate fields in the CRD.
type Item struct {
	ID       string  `json:"id,omitempty"`
	Height   int     `json:"height,omitempty"`
	Weight   float64 `json:"weight,omitempty"`
	MinWidth int     `json:"minWidth,omitempty"`
	Heading  string  `json:"heading,omitempty"`
	Row      *Row    `json:"row,omitempty"`
	// Stack is an indivisible group inside a row, used by repetition.
	Stack []Item `json:"stack,omitempty"`
}
type Row struct {
	Children []Item `json:"children"`
}

const (
	DefaultHeight   = 280
	DefaultMinWidth = 320
	Gap             = 16
	HeadingHeight   = 30
	// CollapsedHeight is a panel that matched no series: its title line.
	CollapsedHeight = 40
)

// Collapse returns a copy of the stack with the given panels at
// CollapsedHeight. A line keeps its tallest panel's height, so it only
// shrinks when all of its panels collapsed.
func Collapse(stack []Item, collapsed map[string]bool) []Item {
	if len(collapsed) == 0 {
		return stack
	}
	out := make([]Item, len(stack))
	for i, it := range stack {
		if it.Row != nil {
			row := *it.Row
			row.Children = Collapse(it.Row.Children, collapsed)
			it.Row = &row
		} else if it.Stack != nil {
			it.Stack = Collapse(it.Stack, collapsed)
		} else if it.ID != "" && collapsed[it.ID] {
			it.Height = CollapsedHeight
		}
		out[i] = it
	}
	return out
}

// Box is one placed panel or heading.
type Box struct {
	ID      string  `json:"id,omitempty"`
	Heading string  `json:"heading,omitempty"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	W       float64 `json:"w"`
	H       float64 `json:"h"`
}

type leaf struct {
	id       string
	heading  string
	height   float64
	minWidth float64
	weight   float64
	stack    []Item
}

func toLeaf(it Item) leaf {
	l := leaf{id: it.ID, heading: it.Heading, height: float64(it.Height), minWidth: float64(it.MinWidth), weight: it.Weight, stack: it.Stack}
	if it.Stack != nil {
		l.minWidth = float64(minimumWidth(it.Stack))
	}
	if l.height <= 0 {
		l.height = DefaultHeight
	}
	if l.minWidth <= 0 {
		l.minWidth = DefaultMinWidth
	}
	if l.weight <= 0 {
		l.weight = 1
	}
	return l
}

// flattenRow collects a row's leaves; nested rows contribute their children.
func flattenRow(items []Item, out []leaf) []leaf {
	for _, it := range items {
		if it.Row != nil {
			out = flattenRow(it.Row.Children, out)
			continue
		}
		if it.ID == "" && it.Stack == nil {
			continue
		}
		out = append(out, toLeaf(it))
	}
	return out
}

// Compute places the stack at the given width; it returns boxes and the
// total height.
func Compute(stack []Item, width float64) ([]Box, float64) {
	return compute(stack, width, 1)
}

func minimumWidth(stack []Item) int {
	w := DefaultMinWidth
	for _, it := range stack {
		if it.Stack != nil {
			w = max(w, minimumWidth(it.Stack))
		}
		if it.Row != nil {
			w = max(w, minimumWidth(it.Row.Children))
		}
		w = max(w, it.MinWidth)
	}
	return w
}

func compute(stack []Item, width, scale float64) ([]Box, float64) {
	var boxes []Box
	y := 0.0
	place := func(row []leaf, verticalWeight float64) {
		if verticalWeight <= 0 {
			verticalWeight = 1
		}
		for len(row) > 0 {
			// Greedy line: as many children as fit at their minimum width.
			n, used := 0, 0.0
			for n < len(row) {
				need := row[n].minWidth
				if n > 0 {
					need += Gap
				}
				if n > 0 && used+need > width {
					break
				}
				used += need
				n++
			}
			line := row[:n]
			row = row[n:]
			// Divide the whole line by weight. Fix children whose proportional
			// share would violate their minimum, then distribute the remainder.
			remaining := width - Gap*float64(len(line)-1)
			remainingWeight, height := 0.0, 0.0
			for _, l := range line {
				remainingWeight += l.weight
			}
			widths := make([]float64, len(line))
			fixed := make([]bool, len(line))
			for remainingWeight > 0 {
				clamped := false
				share := remaining / remainingWeight
				for i, l := range line {
					minimum := math.Min(l.minWidth, width)
					if !fixed[i] && share*l.weight < minimum {
						widths[i], fixed[i] = minimum, true
						remaining -= minimum
						remainingWeight -= l.weight
						clamped = true
					}
				}
				if !clamped {
					for i, l := range line {
						if !fixed[i] {
							widths[i] = share * l.weight
						}
					}
					break
				}
			}
			groups := make([][]Box, len(line))
			for i, l := range line {
				lh := l.height
				if l.stack != nil {
					groups[i], lh = compute(l.stack, widths[i], scale*verticalWeight)
				} else if lh > CollapsedHeight {
					lh *= verticalWeight * scale
				}
				height = math.Max(height, lh)
			}
			x := 0.0
			for i, l := range line {
				w := widths[i]
				if i == len(line)-1 {
					w = width - x
				}
				if l.stack != nil {
					for _, b := range groups[i] {
						b.X += x
						b.Y += y
						boxes = append(boxes, b)
					}
				} else {
					boxes = append(boxes, Box{ID: l.id, X: x, Y: y, W: w, H: height})
				}
				x += w + Gap
			}
			y += height + Gap
		}
	}
	for _, it := range stack {
		switch {
		case it.Heading != "":
			boxes = append(boxes, Box{Heading: it.Heading, X: 0, Y: y, W: width, H: HeadingHeight})
			y += HeadingHeight
		case it.Row != nil:
			place(flattenRow(it.Row.Children, nil), it.Weight)
		case it.Stack != nil:
			place([]leaf{toLeaf(it)}, it.Weight)
		case it.ID != "":
			l := toLeaf(it)
			l.minWidth = width
			place([]leaf{l}, it.Weight)
		}
	}
	if y > 0 {
		y -= Gap
	}
	return boxes, y
}

// ComputeFill lays the stack out to exactly height: every line keeps its
// width but its height scales by the same factor, while gaps and headings
// stay fixed. Without room for that, it returns the natural layout.
func ComputeFill(stack []Item, width, height float64) ([]Box, float64) {
	boxes, natural := Compute(stack, width)
	_, fixed := compute(stack, width, 0)
	if natural <= fixed || height <= fixed {
		return boxes, natural
	}
	factor := (height - fixed) / (natural - fixed)
	out, actual := compute(stack, width, factor)
	if math.Abs(actual-height) > 1e-7 {
		// Unequal group stacks can change which column is tallest as panels
		// shrink. Solve that piecewise-linear height without scaling headings.
		low, high := 0.0, max(1, factor*2)
		for _, h := compute(stack, width, high); h < height; _, h = compute(stack, width, high) {
			high *= 2
		}
		for i := 0; i < 50; i++ {
			factor = (low + high) / 2
			out, actual = compute(stack, width, factor)
			if actual < height {
				low = factor
			} else {
				high = factor
			}
		}
	}
	return out, height
}
