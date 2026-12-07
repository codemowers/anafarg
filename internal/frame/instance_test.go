package frame

import "testing"

func TestExporterURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"10.0.0.1:9100", "http://10.0.0.1:9100"}, {"[fd00::1]:9100", "http://[fd00::1]:9100"}, {"https://exporter.local/metrics", "https://exporter.local/metrics"},
		{"javascript://alert(1)", ""}, {"https://user:secret@exporter.local/metrics", ""}, {"bad address", ""},
	} {
		if got := ExporterURL(tc.in); got != tc.want {
			t.Fatalf("%q: %q, want %q", tc.in, got, tc.want)
		}
	}
}
