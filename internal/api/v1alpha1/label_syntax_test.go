package v1alpha1

import "testing"

func TestLabelSyntaxRequiresExplicitKnownSyntax(t *testing.T) {
	for _, tc := range []struct {
		label, syntax string
		valid         bool
	}{
		{"query", "sql", true}, {"statement", "sql", true}, {"query", "auto", false}, {"query", "html", false}, {"invalid-label", "sql", false}, {"", "sql", false},
	} {
		spec := ChartSpec{Metric: &FamilyRef{Job: "db", Name: "calls"}, LabelSyntax: map[string]string{tc.label: tc.syntax}}
		if err := spec.Validate(); (err == nil) != tc.valid {
			t.Errorf("%q/%q: %v", tc.label, tc.syntax, err)
		}
	}
}
