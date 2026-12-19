// Package units formats values for axes, legends and tooltips.
package units

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// ui/embed.js implements the same formatting rules for the browser.

// Number rounds to three significant digits without exponent or grouping.
func Number(v float64) string {
	if v == 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		if v == 0 {
			return "0"
		}
		return infinity(v)
	}
	mag := int(math.Floor(math.Log10(math.Abs(v))))
	scale := math.Pow(10, float64(2-mag))
	r := math.Round(v*scale) / scale
	decimals := 2 - mag
	if decimals < 0 {
		decimals = 0
	}
	out := strconv.FormatFloat(r, 'f', decimals, 64)
	if strings.Contains(out, ".") {
		out = strings.TrimRight(strings.TrimRight(out, "0"), ".")
	}
	return out
}

func infinity(v float64) string {
	if v < 0 {
		return "−∞"
	}
	return "∞"
}

var compactPowers = []struct {
	f float64
	p string
}{{1e18, "E"}, {1e15, "P"}, {1e12, "T"}, {1e9, "G"}, {1e6, "M"}, {1e3, "k"}}

// Compact uses k, M, G… for large magnitudes and plain digits otherwise, so
// small values never get an ambiguous "m".
func Compact(v float64) string {
	if math.IsInf(v, 0) {
		return infinity(v)
	}
	a := math.Abs(v)
	for _, p := range compactPowers {
		if a >= p.f {
			return Number(v/p.f) + p.p
		}
	}
	return Number(v)
}

var timeUnits = map[string]float64{
	"seconds": 1, "second": 1, "s": 1, "milliseconds": 1e-3, "microseconds": 1e-6, "nanoseconds": 1e-9,
	"minutes": 60, "hours": 3600, "days": 86400, "years": 365 * 86400,
}

var durationAliases = map[string]string{
	"s": "seconds", "sec": "seconds", "secs": "seconds", "second": "seconds",
	"ms": "milliseconds", "msec": "milliseconds", "msecs": "milliseconds", "millisecond": "milliseconds",
	"us": "microseconds", "µs": "microseconds", "μs": "microseconds", "usec": "microseconds", "usecs": "microseconds", "microsecond": "microseconds",
	"ns": "nanoseconds", "nsec": "nanoseconds", "nsecs": "nanoseconds", "nanosecond": "nanoseconds",
}

// Normalize accepts common exporter abbreviations without changing values.
func Normalize(unit string) string {
	if physical, ok := map[string]string{"metre": "meters", "degree": "degrees", "pascal": "pascals", "metre_per_second": "meters_per_second", "metre_per_second_squared": "meters_per_second_squared"}[unit]; ok {
		return physical
	}
	if unit == "dbm" {
		return "dBm"
	}
	if canonical, ok := durationAliases[unit]; ok {
		return canonical
	}
	return unit
}

// TimeSuffix recognizes a duration unit on a metric name. A rate such as
// _kilobits_per_second is not a duration.
func TimeSuffix(name string) (string, string) {
	if i := strings.LastIndexByte(name, '_'); i >= 0 && !strings.HasSuffix(name[:i], "_per") {
		unit := Normalize(name[i+1:])
		if IsTimeUnit(unit) {
			return name[:i], unit
		}
	}
	return name, ""
}

var symbols = map[string]string{
	"hertz": "Hz", "celsius": "°C", "kelvin": "K", "volts": "V", "amperes": "A",
	"watts": "W", "joules": "J", "meters": "m", "grams": "g",
	"pascals": "Pa", "degrees": "°", "meters_per_second": "m/s", "meters_per_second_squared": "m/s²",
}

// IsTimeUnit reports units formatted as durations.
func IsTimeUnit(unit string) bool { _, ok := timeUnits[unit]; return ok }

// Format renders v in unit; perSecond appends /s.
func Format(v float64, unit string, perSecond bool) string {
	unit = Normalize(unit)
	if math.IsNaN(v) {
		return "—"
	}
	suffix := ""
	if perSecond {
		suffix = "/s"
	}
	switch {
	case unit == "bytes" || unit == "byte" || unit == "B" || unit == "bits" || unit == "bit":
		syms := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
		if unit == "bits" || unit == "bit" {
			syms = []string{"bit", "Kibit", "Mibit", "Gibit", "Tibit", "Pibit", "Eibit"}
		}
		if math.IsInf(v, 0) {
			return infinity(v)
		}
		i := 0
		if v != 0 {
			i = int(math.Floor(math.Log2(math.Abs(v)) / 10))
			i = max(0, min(len(syms)-1, i))
		}
		return Number(v/math.Pow(1024, float64(i))) + " " + syms[i] + suffix
	case IsTimeUnit(unit):
		text := Duration(v * timeUnits[unit])
		if perSecond && strings.Contains(text, " ") {
			text = "(" + text + ")"
		}
		return text + suffix
	case unit == "ratio" || unit == "percent":
		if math.IsInf(v, 0) {
			return infinity(v)
		}
		if unit == "ratio" {
			v *= 100
		}
		return Number(v) + " %" + suffix
	case unit == "cores":
		if math.IsInf(v, 0) {
			return infinity(v)
		}
		if math.Abs(v) < 1 && v != 0 {
			return Number(v*1000) + "m"
		}
		return Number(v) + " cores"
	case unit == "" || unit == "count" || unit == "observations":
		return Compact(v) + suffix
	}
	// Infinity has no magnitude, so a unit adds nothing.
	if math.IsInf(v, 0) {
		return infinity(v)
	}
	display := unit
	if sym, ok := symbols[unit]; ok {
		display = sym
	}
	return Compact(v) + " " + display + suffix
}

var durationScales = []struct {
	f float64
	s string
}{
	{365 * 86400, "y"}, {86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"},
	{1e-3, "ms"}, {1e-6, "µs"}, {1e-9, "ns"},
}

// Duration uses one decimal unit below a minute (3.6ms), then at most two
// adjacent units (1m 30s, 2y 320d), carrying across rounded boundaries.
func Duration(seconds float64) string {
	if math.IsNaN(seconds) {
		return "—"
	}
	if math.IsInf(seconds, 0) {
		return infinity(seconds)
	}
	if math.Abs(seconds) < 0.05e-9 {
		return "0s"
	}
	sign := ""
	if seconds < 0 {
		sign = "-"
	}
	v := math.Abs(seconds)
	index := len(durationScales) - 1
	for i, sc := range durationScales {
		if v >= sc.f {
			index = i
			break
		}
	}
	if v < 60 {
		sc := durationScales[index]
		decimals, precision := 1, 10.0
		if v/sc.f >= 100 {
			decimals, precision = 0, 1
		}
		value := math.Round(v/sc.f*precision) / precision
		if index > 0 && value*sc.f >= durationScales[index-1].f*(1-4*2.220446049250313e-16) {
			return sign + "1" + durationScales[index-1].s
		}
		return sign + strings.TrimSuffix(strconv.FormatFloat(value, 'f', decimals, 64), ".0") + sc.s
	}
	quantum := durationScales[min(index+1, len(durationScales)-1)].f
	rounded := math.Round(v/quantum) * quantum
	// Re-select after rounding to avoid labels such as 59m 60s.
	index = -1
	for i, sc := range durationScales {
		if rounded >= sc.f*(1-4*2.220446049250313e-16) {
			index = i
			break
		}
	}
	if index < 0 {
		return "0s"
	}
	sc := durationScales[index]
	major := math.Floor(rounded/sc.f + 1e-10)
	out := sign + strconv.FormatFloat(major, 'f', 0, 64) + sc.s
	if index+1 < len(durationScales) {
		next := durationScales[index+1]
		if minor := math.Round((rounded - major*sc.f) / next.f); minor > 0 {
			out += " " + strconv.FormatFloat(minor, 'f', 0, 64) + next.s
		}
	}
	return out
}

// AgeDuration renders seconds since an event. Milliseconds are noise once
// an age passes ten seconds, so it rounds to whole seconds there.
func AgeDuration(seconds float64) string {
	if math.Abs(seconds) >= 10 {
		seconds = math.Round(seconds)
	}
	return Duration(seconds)
}

// Age renders an epoch timestamp relative to now.
func Age(epochSeconds float64, now time.Time) string {
	if math.IsNaN(epochSeconds) || math.IsInf(epochSeconds, 0) {
		return "—"
	}
	d := epochSeconds - float64(now.UnixMilli())/1000
	if math.Abs(d) < 1 {
		return "just now"
	}
	if d > 0 {
		return "in " + AgeDuration(d)
	}
	return AgeDuration(-d) + " ago"
}

// Ticks returns about n "nice" ticks spanning [lo, hi].
func Ticks(lo, hi float64, n int, unit string) []float64 {
	if !(hi > lo) || n < 2 {
		return []float64{lo}
	}
	span := hi - lo
	raw := span / float64(n)
	var step float64
	if unit == "bytes" {
		// Powers of two of a binary unit read as 256 MiB, 512 MiB, 1 GiB.
		step = math.Pow(2, math.Ceil(math.Log2(raw)))
	} else {
		mag := math.Pow(10, math.Floor(math.Log10(raw)))
		for _, m := range []float64{1, 2, 2.5, 5, 10} {
			if m*mag >= raw {
				step = m * mag
				break
			}
		}
	}
	var out []float64
	for v := math.Ceil(lo/step) * step; v <= hi+step*1e-9; v += step {
		if math.Abs(v) < step*1e-9 {
			v = 0
		}
		out = append(out, v)
	}
	return out
}

var timeSteps = []time.Duration{
	15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute,
	10 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour,
	3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour, 2 * 24 * time.Hour, 7 * 24 * time.Hour,
}

// TimeTicks returns tick times (ms) at most maxTicks apart in a nice step.
func TimeTicks(start, end int64, maxTicks int, loc *time.Location) ([]int64, time.Duration) {
	span := time.Duration(end-start) * time.Millisecond
	step := timeSteps[len(timeSteps)-1]
	for _, s := range timeSteps {
		if span/s <= time.Duration(maxTicks) {
			step = s
			break
		}
	}
	t := time.UnixMilli(start).In(loc)
	var first time.Time
	if step >= 24*time.Hour {
		first = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
	} else {
		_, offset := t.Zone()
		shift := time.Duration(offset) * time.Second
		first = t.Add(shift).Truncate(step).Add(-shift)
	}
	var out []int64
	for c := first; c.UnixMilli() <= end; c = c.Add(step) {
		if c.UnixMilli() >= start {
			out = append(out, c.UnixMilli())
		}
	}
	return out, step
}

// TimeLabel formats a tick for the chosen step.
func TimeLabel(ms int64, step time.Duration, loc *time.Location) string {
	t := time.UnixMilli(ms).In(loc)
	if step >= 24*time.Hour {
		return t.Format("Jan 2")
	}
	if t.Hour() == 0 && t.Minute() == 0 && step >= time.Hour {
		return t.Format("Jan 2")
	}
	return t.Format("15:04")
}
