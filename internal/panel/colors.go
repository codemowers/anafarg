package panel

import (
	"github.com/codemowers/anafarg/internal/frame"
	"sort"
	"strings"
)

func colorBy(in *Input) []string {
	if len(in.Spec.ColorBy) > 0 {
		return in.Spec.ColorBy
	}
	return in.Style.ColorBy
}

func assignColors(in *Input, lines []frame.Line, explicit []string) {
	by := colorBy(in)
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return lines[order[a]].Name < lines[order[b]].Name })
	next := 0
	for _, i := range order {
		l := &lines[i]
		if explicit[i] != "" {
			l.Color = explicit[i]
			continue
		}
		if c := in.Spec.Colors[l.Name]; c != "" {
			l.Color = c
			continue
		}
		var parts []string
		for _, label := range by {
			v := l.Labels[label]
			if v == "" {
				continue
			}
			if c := in.Style.Colors[label][v]; c != "" {
				l.Color = c
				break
			}
			parts = append(parts, v)
		}
		if l.Color != "" {
			continue
		}
		if len(parts) > 0 {
			// Reference lines (dashed) share their entity's color.
			l.Color = frame.HashColor(strings.Join(parts, "\x00"))
			continue
		}
		l.Color = frame.IndexColor(next)
		next++
	}
}
