package labelpolicy

import (
	"reflect"
	"testing"
)

func TestPreferredNames(t *testing.T) {
	sets := []map[string]string{
		{"name": "Kitchen", "hostname": "kitchen", "instance": "one"},
		{"name": "Clock", "hostname": "study", "instance": "two"},
		{"name": "Clock", "hostname": "hall", "instance": "three"},
		{"name": "Duplicate", "hostname": "same", "instance": "four"},
		{"name": "Duplicate", "hostname": "same", "instance": "five"},
		{"instance": "six"},
	}
	want := []string{"Kitchen", "study", "hall", "four", "five", "six"}
	if got := PreferredNames(sets, []string{"name", "hostname", "instance"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestLegendHintsAreLabelsOnly(t *testing.T) {
	for _, label := range []string{"name", "hostname", "instance", "device"} {
		if err := ValidateLegend(label); err != nil {
			t.Fatal(err)
		}
	}
	for _, expression := range []string{"name | hostname", "name * hostname", "", "bad-label"} {
		if ValidateLegend(expression) == nil {
			t.Fatalf("expression accepted: %q", expression)
		}
	}
}
