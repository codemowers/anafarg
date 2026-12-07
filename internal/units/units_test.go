package units

import (
	"math"
	"testing"
	"time"
)

// ui/test_units.mjs checks browser formatting against the same table.
func TestFormat(t *testing.T) {
	cases := []struct {
		v         float64
		unit      string
		perSecond bool
		want      string
	}{
		{1024, "bytes", false, "1 KiB"},
		{1048576, "bytes", false, "1 MiB"},
		{-1073741824, "bytes", false, "-1 GiB"},
		{1536, "bytes", true, "1.5 KiB/s"},
		{0, "bytes", false, "0 B"},
		{0.125, "bytes", false, "0.125 B"},
		{0.000001, "seconds", false, "1µs"},
		{0.025, "seconds", false, "25ms"},
		{90, "seconds", false, "1m 30s"},
		{7200, "seconds", false, "2h"},
		{86400, "seconds", false, "1d"},
		{250, "milliseconds", false, "250ms"},
		{0.375, "ratio", false, "37.5 %"},
		{50, "percent", false, "50 %"},
		{1200000, "", false, "1.2M"},
		{1200000, "requests", true, "1.2M requests/s"},
		{math.NaN(), "seconds", false, "—"},
		{math.Inf(1), "bytes", false, "∞"},
		{math.Inf(-1), "seconds", false, "−∞"},
		{math.Inf(1), "ratio", true, "∞"},
		{math.Inf(1), "celsius", false, "∞"},
		{1050, "days", false, "2y 320d"},
		{1050 * 24, "hours", false, "2y 320d"},
		{2*3600 + 15*60 + 40, "seconds", false, "2h 16m"},
		{3*86400 + 4*3600, "seconds", false, "3d 4h"},
		{59.9996, "seconds", false, "1m"},
		{3599.9, "seconds", false, "1h"},
		{365*86400 - 1, "seconds", false, "1y"},
		{-90, "seconds", false, "-1m 30s"},
		{1.25, "seconds", false, "1.3s"},
		{1.25, "milliseconds", false, "1.3ms"},
		{0, "seconds", false, "0s"},
		{0.4, "nanoseconds", false, "0.4ns"},
		{90, "seconds", true, "(1m 30s)/s"},
		{1000, "", true, "1k/s"},
		{0.389, "", true, "0.389/s"},
		{2048, "bits", false, "2 Kibit"},
		{42, "celsius", false, "42 °C"},
		{0.005, "volts", false, "0.005 V"},
		{0.142, "cores", false, "142m"},
		{27.3, "cores", false, "27.3 cores"},
		{1234, "", false, "1.23k"},
		{999.5, "", false, "1000"},
	}
	for _, c := range cases {
		if got := Format(c.v, c.unit, c.perSecond); got != c.want {
			t.Errorf("Format(%v, %q, %v) = %q, want %q", c.v, c.unit, c.perSecond, got, c.want)
		}
	}
}

func TestAge(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for v, want := range map[float64]string{
		1700000000 - 180:        "3m ago",
		1700000000 + 7200:       "in 2h",
		1700000000 - 1050*86400: "2y 320d ago",
		1700000000:              "just now",
		1700000000 - 55.378:     "55s ago",
		math.NaN():              "—",
	} {
		if got := Age(v, now); got != want {
			t.Errorf("Age(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestTicks(t *testing.T) {
	ticks := Ticks(0, 97, 5, "")
	if ticks[0] != 0 || ticks[1] != 20 || ticks[len(ticks)-1] != 80 {
		t.Fatalf("ticks %v", ticks)
	}
	ticks = Ticks(0, 3<<30, 4, "bytes")
	if ticks[1] != 1<<30 {
		t.Fatalf("byte ticks should be binary multiples: %v", ticks)
	}
}

func TestTimeSuffixSkipsRates(t *testing.T) {
	for name, want := range map[string]string{
		"http_request_duration_seconds":                        "seconds",
		"wifi_station_inactive_milliseconds":                   "milliseconds",
		"wifi_station_receive_kilobits_per_second":             "",
		"wifi_station_expected_throughput_kilobits_per_second": "",
	} {
		if _, got := TimeSuffix(name); got != want {
			t.Errorf("TimeSuffix(%q) unit = %q, want %q", name, got, want)
		}
	}
}
