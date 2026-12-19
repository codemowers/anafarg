package catalog

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/codemowers/anafarg/internal/prom"
	"github.com/codemowers/anafarg/internal/units"
)

// Kinds of discovered charts.
const (
	KindRate        = "rate"
	KindLine        = "line"
	KindHeatmap     = "heatmap"
	KindState       = "state"
	KindInfo        = "info"
	KindUnsupported = "unsupported"
)

// StateDef names one decoded state.
type StateDef struct {
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Family is one discovered metric family and its fixed chart.
type Family struct {
	MeanAvailable bool   `json:"meanAvailable"`
	Untyped       bool   `json:"untyped,omitempty"`
	Job           string `json:"job"`
	Name          string `json:"name"`
	Kind          string `json:"type"`
	Unit          string `json:"unit,omitempty"`
	Help          string `json:"help,omitempty"`
	Title         string `json:"title,omitempty"`
	// Detail is the line shown beneath Title: the HELP after a title taken
	// from it (or the metric name when nothing remains), otherwise all HELP.
	Detail   string  `json:"detail,omitempty"`
	Basis    string  `json:"basis,omitempty"`
	Reason   string  `json:"reason,omitempty"`
	Encoding string  `json:"encoding,omitempty"`
	Scale    float64 `json:"scale,omitempty"`
	// Timestamp gauges render as relative age.
	Timestamp bool `json:"timestamp,omitempty"`
	// Runtime timestamps identify a boot or process lifetime.
	Runtime bool `json:"runtime,omitempty"`
	// Activity timestamps delimit active intervals, such as alert occurrences.
	Activity bool `json:"activity,omitempty"`
	// Numeric state decoding, keyed by the formatted sample value.
	States map[string]StateDef `json:"states,omitempty"`
	// StateLabel names the one-hot label of a state family.
	StateLabel string `json:"stateLabel,omitempty"`
	// QueryName is the metric actually selected, when Name is a split view.
	QueryName        string              `json:"queryName,omitempty"`
	FixedLabels      map[string]string   `json:"fixedLabels,omitempty"`
	ArchiveSelectors []map[string]string `json:"-"`

	helpTitle bool
}

// Metric returns the metric name to select.
func (f *Family) Metric() string {
	if f.QueryName != "" {
		return f.QueryName
	}
	return f.Name
}

var knownNumericStates = map[string]map[string]StateDef{
	// cAdvisor health check result, see google/cadvisor lib/metrics/prometheus.go.
	"container_health_state": {
		"-1": {Name: "No health check", Color: "#64748b"},
		"0":  {Name: "Starting / unhealthy", Color: "#e8a33d"},
		"1":  {Name: "Healthy", Color: "#2fb990"},
	},
}

// Well-known one-hot state labels.
var knownStateLabels = map[string]string{
	"ALERTS":                                   "alertstate",
	"kube_pod_status_phase":                    "phase",
	"kube_node_status_condition":               "status",
	"kube_pod_container_status_waiting_reason": "reason",
	"kube_persistentvolumeclaim_status_phase":  "phase",
	"kube_persistentvolume_status_phase":       "phase",
	"kube_namespace_status_phase":              "phase",
	"node_systemd_unit_state":                  "state",
	"node_zfs_zpool_state":                     "state",
}

var knownScales = map[string]struct {
	factor float64
	unit   string
	title  string
}{
	// Each NVMe data unit is 1000 × 512 bytes.
	"nvme_data_units_written_total": {512000, "bytes", "NVMe host bytes written"},
	"nvme_data_units_read_total":    {512000, "bytes", "NVMe host bytes read"},
}

var smartAttributes = map[string][2]string{
	"temperature_celsius":     {"Temperature", "celsius"},
	"airflow_temperature_cel": {"Airflow temperature", "celsius"},
	"power_on_hours":          {"Power-on time", "hours"},
	"workload_minutes":        {"Workload time", "minutes"},
	"current_pending_sector":  {"Pending sectors", "sectors"},
	"offline_uncorrectable":   {"Offline uncorrectable sectors", "sectors"},
	"reallocated_sector_ct":   {"Reallocated sectors", "sectors"},
	"reallocated_event_count": {"Reallocation events", "events"},
	"udma_crc_error_count":    {"UDMA CRC errors", "errors"},
	"spin_retry_count":        {"Spin retries", "retries"},
	"load_cycle_count":        {"Load cycles", "cycles"},
	"power_cycle_count":       {"Power cycles", "cycles"},
	"start_stop_count":        {"Start/stop cycles", "cycles"},
	"unsafe_shutdown_count":   {"Unsafe shutdowns", "shutdowns"},
	"unexpect_power_loss_ct":  {"Unexpected power losses", "events"},
	"percent_lifetime_remain": {"Lifetime remaining", "percent"},
}

var (
	// typeUnit matches a narrow set of suffixes that make an untyped
	// family a sampled line.
	typeUnit = regexp.MustCompile(`_(seconds|bytes|ratio)(?:_summary)?(?:_total|_count|_sum)?$`)
	// displayUnit matches display units after stripping
	// counter and histogram suffixes.
	componentSuffix = regexp.MustCompile(`_(?:total|sum|count|bucket)$`)
	displayUnit     = regexp.MustCompile(`_(bytes|bits|seconds|milliseconds|microseconds|nanoseconds|minutes|hours|days|years|ratio|percent|hertz|celsius|kelvin|volts|amperes|watts|joules|meters|grams|dbm)$`)
	stateName       = regexp.MustCompile(`_(?:status_phase|status_condition|state)$`)
)

func metaTypes(entries []prom.Metadata) map[string]bool {
	out := map[string]bool{}
	for _, e := range entries {
		if e.Type != "" && e.Type != "unknown" && e.Type != "untyped" {
			out[e.Type] = true
		}
	}
	return out
}

func only(types map[string]bool, t string) bool { return len(types) == 1 && types[t] }

// FamilyName folds histogram components into their base family.
func FamilyName(name string, names map[string]bool, metadata map[string][]prom.Metadata) string {
	for _, suffix := range []string{"_bucket", "_sum", "_count", "_created"} {
		if strings.HasSuffix(name, suffix) {
			base := strings.TrimSuffix(name, suffix)
			if metaTypes(metadata[base])["histogram"] || names[base+"_bucket"] {
				return base
			}
		}
	}
	return name
}

// Infer chooses the fixed chart for one family.
func Infer(job, name string, names map[string]bool, metadata map[string][]prom.Metadata) *Family {
	parent := ""
	if strings.HasSuffix(name, "_sum") || strings.HasSuffix(name, "_count") || strings.HasSuffix(name, "_created") {
		parent = name[:strings.LastIndex(name, "_")]
	}
	parentTypes := metaTypes(metadata[parent])
	summaryComponent := only(parentTypes, "summary") && (strings.HasSuffix(name, "_sum") || strings.HasSuffix(name, "_count"))
	createdComponent := strings.HasSuffix(name, "_created") && (only(parentTypes, "counter") || only(parentTypes, "summary") || only(parentTypes, "histogram"))
	entries := metadata[name]
	types := metaTypes(entries)
	described := entries
	if len(described) == 0 && (summaryComponent || createdComponent) {
		described = metadata[parent]
	}
	f := &Family{Job: job, Name: name, Kind: KindUnsupported, Untyped: len(types) == 0}
	for _, e := range described {
		if f.Help == "" {
			f.Help = e.Help
		}
		if f.Unit == "" {
			f.Unit = e.Unit
		}
	}
	f.Unit = units.Normalize(f.Unit)
	typed := f.Unit != ""
	if _, unit := units.TimeSuffix(componentSuffix.ReplaceAllString(name, "")); f.Unit == "" && unit != "" {
		f.Unit, typed = unit, true
	}
	if f.Unit == "" {
		if m := typeUnit.FindStringSubmatch(name); m != nil {
			f.Unit, typed = m[1], true
		}
	}
	if f.Unit == "" {
		if m := displayUnit.FindStringSubmatch(componentSuffix.ReplaceAllString(name, "")); m != nil {
			f.Unit = units.Normalize(m[1])
		}
	}
	if summaryComponent && strings.HasSuffix(name, "_count") {
		f.Unit = "observations"
	}
	if createdComponent {
		f.Unit = "seconds"
	}
	switch {
	case len(types) > 1:
		f.Reason = "conflicting Prometheus metadata types"
	case name == "ALERTS_FOR_STATE":
		f.Kind, f.Timestamp, f.Unit = KindLine, true, "seconds"
		f.Activity = true
		f.Title, f.Basis = "Alert active duration", "Prometheus alert activation timestamp"
	case names[name+"_bucket"]:
		f.Kind, f.Encoding, f.Basis = KindHeatmap, "classic", "classic histogram bucket family"
		f.MeanAvailable = names[name+"_sum"] && names[name+"_count"]
	case only(types, "histogram"):
		f.Kind, f.Encoding, f.Basis = KindHeatmap, "native", "histogram metadata; native samples expected"
		f.MeanAvailable = true
	case createdComponent:
		f.Kind, f.Timestamp, f.Basis = KindLine, true, "family creation timestamp"
	case summaryComponent && strings.HasSuffix(name, "_count"):
		f.Kind, f.Basis = KindRate, "summary observation counter"
	case summaryComponent && strings.HasSuffix(name, "_sum"):
		if f.Unit == "seconds" || f.Unit == "bytes" {
			f.Kind, f.Basis = KindRate, "nonnegative summary observation sum"
		} else {
			f.Kind, f.Basis = KindLine, "cumulative summary observation sum"
		}
	case strings.HasSuffix(name, "_info") || strings.HasSuffix(name, "_labels") || strings.HasSuffix(name, "_annotations"):
		f.Kind, f.Basis = KindInfo, "information metric convention"
	case only(types, "counter") || strings.HasSuffix(name, "_total"):
		f.Kind, f.Basis = KindRate, "counter"
	case only(types, "summary"):
		f.Kind, f.Basis = KindLine, "exporter summary quantiles"
	case knownNumericStates[name] != nil:
		f.Kind, f.States, f.Basis = KindState, knownNumericStates[name], "documented numeric state mapping"
	case knownStateLabels[name] != "":
		f.Kind, f.StateLabel, f.Basis = KindState, knownStateLabels[name], "known one-hot state label"
	case stateName.MatchString(name):
		f.Kind, f.Basis = KindState, "state-like name; one-hot samples"
	case only(types, "gauge") || name == "up" || strings.HasPrefix(name, "scrape_"):
		f.Kind, f.Basis = KindLine, "gauge"
	case typed && !strings.HasSuffix(name, "_bucket"):
		f.Kind, f.Basis = KindLine, "unit suffix suggests a sampled value"
	default:
		f.Reason = "no trustworthy type metadata or naming convention"
	}
	if f.Kind == KindLine && f.Unit == "seconds" && (strings.HasSuffix(name, "_time_seconds") || strings.HasSuffix(name, "_timestamp_seconds")) {
		f.Timestamp = true
	}
	if f.Timestamp && (strings.HasSuffix(name, "_boot_time_seconds") || strings.HasSuffix(name, "_start_time_seconds")) {
		f.Runtime = true
	}
	// A counted _count is a number of events per second, whatever unit
	// its name carries.
	if f.Kind == KindRate && strings.HasSuffix(name, "_count") {
		f.Unit = ""
	}
	if s, ok := knownScales[name]; ok {
		f.Scale, f.Unit, f.Title = s.factor, s.unit, s.title
	}
	f.Detail = CleanHelp(f.Help)
	if f.Title == "" {
		if title, rest, ok := HelpTitle(f.Help); ok {
			f.Title, f.Detail, f.helpTitle = title, rest, true
			if f.Detail == "" {
				f.Detail = name
			}
		} else {
			f.Title = HumanTitle(name, f.Unit)
		}
	}
	return f
}

// SmartAttribute splits smartmon_attr_raw_value by attribute.
func SmartAttribute(job, attribute string) *Family {
	f := &Family{
		Job: job, Name: "smartmon_attr_raw_value[" + attribute + "]",
		QueryName: "smartmon_attr_raw_value", FixedLabels: map[string]string{"name": attribute},
		Basis: "SMART attribute; one chart per attribute",
	}
	if known, ok := smartAttributes[attribute]; ok {
		f.Kind, f.Title, f.Unit = KindLine, "SMART · "+known[0], known[1]
	} else {
		f.Kind, f.Title = KindUnsupported, "SMART · "+attribute
		f.Reason = "vendor-specific SMART raw encoding"
	}
	return f
}

// HumanTitle removes transport/numeric suffixes; original names remain in the
// catalog and selectors. Units belong on values and axes, not every title.
func HumanTitle(name, unit string) string {
	suffixes := []string{"_total", "_sum", "_count", "_bucket", "_bytes", "_bits", "_seconds", "_milliseconds", "_microseconds", "_nanoseconds", "_minutes", "_hours", "_days", "_years", "_ratio", "_percent", "_celsius", "_kelvin", "_hertz", "_volts", "_amperes", "_watts", "_joules", "_meters", "_grams"}
	if unit != "" {
		suffixes = append(suffixes, "_"+unit)
	}
	for {
		previous := name
		for _, suffix := range suffixes {
			name = strings.TrimSuffix(name, suffix)
		}
		name, _ = units.TimeSuffix(name)
		if previous == name {
			break
		}
	}
	words := strings.Fields(strings.ReplaceAll(name, "_", " "))
	acronyms := map[string]string{"cpu": "CPU", "gpu": "GPU", "http": "HTTP", "https": "HTTPS", "tcp": "TCP", "udp": "UDP", "ip": "IP", "io": "I/O", "iops": "IOPS", "gc": "GC", "go": "Go", "api": "API", "tls": "TLS", "ssl": "SSL", "dns": "DNS", "rpc": "RPC", "nvme": "NVMe", "pvc": "PVC", "csi": "CSI"}
	for i, word := range words {
		if value, ok := acronyms[word]; ok {
			words[i] = value
		}
	}
	if len(words) == 0 {
		return strings.ReplaceAll(name, "_", " ")
	}
	first := []rune(words[0])
	first[0] = unicode.ToUpper(first[0])
	words[0] = string(first)
	return strings.Join(words, " ")
}
