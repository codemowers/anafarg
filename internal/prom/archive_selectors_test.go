package prom

import "testing"

func TestArchiveSelectorUnion(t *testing.T) {
	out, err := selectorUnion([]string{`(temperature{capture="one",revision="a"} or temperature{capture="two",revision="b"})`})
	if err != nil || len(out) != 2 {
		t.Fatalf("selectors: %v %v", out, err)
	}
	for _, bad := range []string{`sum(temperature{capture="one"})`, `temperature{capture="one"} and temperature{capture="two"}`, `temperature{capture="one"} or on(capture) temperature{capture="two"}`} {
		if _, err := selectorUnion([]string{bad}); err == nil {
			t.Fatalf("accepted nonunion %s", bad)
		}
	}
}
