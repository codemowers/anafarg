package labelpolicy

// MergeLabels combines complementary info labels. It reports conflicting
// nonempty values; callers retain that ambiguity across subsequent records.
func MergeLabels(dst, src map[string]string) (conflict bool) {
	for label, value := range src {
		if value == "" {
			continue
		}
		if dst[label] != "" && dst[label] != value {
			conflict = true
		}
		dst[label] = value
	}
	return conflict
}
