package labelpolicy

import (
	"fmt"
	"regexp"
)

var legendLabel = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func ValidateLegend(label string) error {
	if !legendLabel.MatchString(label) {
		return fmt.Errorf("invalid legend label %q", label)
	}
	return nil
}

// PreferredNames selects the first nonempty label whose value uniquely
// identifies that series. Labels are hints, never expressions.
func PreferredNames(sets []map[string]string, hints []string) []string {
	out := make([]string, len(sets))
	for _, label := range hints {
		counts := map[string]int{}
		for _, set := range sets {
			if value := set[label]; value != "" {
				counts[value]++
			}
		}
		for i, set := range sets {
			if value := set[label]; out[i] == "" && value != "" && counts[value] == 1 {
				out[i] = value
			}
		}
	}
	// Different label keys can still yield the same visible name.
	counts := map[string]int{}
	for _, name := range out {
		counts[name]++
	}
	for i, name := range out {
		if counts[name] > 1 {
			out[i] = ""
		}
	}
	return out
}
