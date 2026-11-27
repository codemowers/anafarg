package server

import (
	"reflect"
	"testing"
)

func TestNumericLabelValues(t *testing.T) {
	for _, tc := range []struct{ in, want []string }{
		{[]string{"10", "2", "1"}, []string{"1", "2", "10"}},
		{[]string{"1e2", "-2", ".5", "0", "1.25"}, []string{"-2", "0", ".5", "1.25", "1e2"}},
		{[]string{"10", "speaker", "2"}, []string{"10", "2", "speaker"}},
		{[]string{"NaN", "2", "1"}, []string{"1", "2", "NaN"}},
	} {
		sortLabelValues(tc.in)
		if !reflect.DeepEqual(tc.in, tc.want) {
			t.Fatalf("got %v, want %v", tc.in, tc.want)
		}
	}
}
