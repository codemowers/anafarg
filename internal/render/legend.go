package render

import (
	"strings"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/labelpolicy"
)

// Legend labels retain only what distinguishes the series in this view.
// Full names and labels remain in the frame and tooltip data.
func legendNames(lines []frame.Line, explicit bool) []string {
	if explicit {
		out := make([]string, len(lines))
		for i, line := range lines {
			out[i] = line.Name
		}
		return out
	}
	var sets []map[string]string
	for _, line := range lines {
		if !line.IsReference() && len(line.Labels) > 0 {
			sets = append(sets, line.Labels)
		}
	}
	shared := labelpolicy.Common(sets)

	// A shared role prefix is redundant too: "working set · node-a"
	// and "working set · node-b" should just identify the nodes. Distinct
	// roles such as read/write or used/cache remain visible.
	var commonParts map[string]bool
	entities := 0
	for _, line := range lines {
		if line.IsReference() {
			continue
		}
		entities++
		parts := map[string]bool{}
		for _, part := range strings.Split(line.Name, " · ") {
			parts[part] = true
		}
		if commonParts == nil {
			commonParts = parts
		} else {
			for part := range commonParts {
				if !parts[part] {
					delete(commonParts, part)
				}
			}
		}
	}
	if entities < 2 {
		commonParts = nil
	}
	values := map[string]bool{}
	for _, v := range shared {
		values[v] = true
	}
	names := make([]string, len(lines))
	for i, line := range lines {
		var parts []string
		for j, part := range strings.Split(line.Name, " · ") {
			if !line.IsReference() && commonParts[part] {
				continue
			}
			// Preserve differing roles even when a label has the same value.
			role := j == 0 && line.Role != "" && part == line.BaseName
			if !values[part] || role {
				parts = append(parts, part)
			}
		}
		names[i] = strings.Join(parts, " · ")
		if names[i] == "" {
			names[i] = "Series"
		}
	}
	return names
}
