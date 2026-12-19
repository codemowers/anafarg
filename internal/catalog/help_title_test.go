package catalog

import (
	"testing"

	"github.com/codemowers/anafarg/internal/prom"
)

// HELP strings below are verbatim from exporters scraped on a live cluster.
func TestHelpTitle(t *testing.T) {
	for _, tc := range []struct{ help, title, rest string }{
		{"Seconds the CPUs spent in each mode.", "Seconds the CPUs spent in each mode", ""},
		{"Cumulative count of packets received", "Packets received", ""},
		{"Total number of checkpoint deletions attempted.", "Checkpoint deletions attempted", ""},
		{"[ALPHA] Number of exempt requests.", "Exempt requests", ""},
		// Over the length limit after cleanup.
		{"[ALPHA] Number of exempt requests, not counting ignored or out of scope requests.", "", ""},
		{"The highest TSDB append ID that has been given out.", "Highest TSDB append ID that has been given out", ""},
		{"Vertical (altitude) dilution of precision", "Vertical (altitude) dilution of precision", ""},
		{"Health score of the cluster. Lower values are better and zero means 'totally healthy'.", "Health score of the cluster", "Lower values are better and zero means 'totally healthy'."},
		{"[ALPHA] Request latency in seconds. Broken down by status code.", "Request latency", "Broken down by status code."},
		// A period after an acronym still ends the sentence.
		{"Estimated total CPU time spent with the application paused by the GC. Even if only one thread is running during the pause, this is computed as GOMAXPROCS times the pause latency.", "", ""},
		{"Wall time spent paused by the GC. Even so.", "Wall time spent paused by the GC", "Even so."},
		{"Open game-event connections on this Node.js pod.", "Open game-event connections on this Node.js pod", ""},
		{"Bytes in retained cache keys only; excludes cached values and map overhead.", "Bytes in retained cache keys only", "Excludes cached values and map overhead."},
		// Repeated stability tags and deprecation notes are removed.
		{"[STABLE] (Deprecated since 1.34.0) [DEPRECATED, consider using apiserver_resource_objects instead] Number of stored objects at the time of last check split by kind.", "Stored objects at the time of last check split by kind", ""},
		// Restated names, procfs fields and fragments keep the name-based title.
		{"Host diskstat discards_ms", "", ""},
		{"/proc/vmstat information field pswpout.", "", ""},
		{"Memory information field MemTotal_bytes.", "", ""},
		{"Up", "", ""},
		{"Statistic TcpExtTCPSynRetrans.", "", ""},
		{"Size (in bytes) of messages received in the request.", "Size of messages received in the request", ""},
		{"Uptime (seconds since boot).", "Uptime (seconds since boot)", ""},
		{"", "", ""},
	} {
		title, rest, ok := HelpTitle(tc.help)
		if ok != (tc.title != "") || title != tc.title || rest != tc.rest {
			t.Errorf("HelpTitle(%q) = %q, %q, %v; want %q, %q", tc.help, title, rest, ok, tc.title, tc.rest)
		}
	}
}

func TestFirstSentence(t *testing.T) {
	for _, tc := range []struct{ in, first, rest string }{
		// Abbreviations, dotted names and versions do not end a sentence.
		{"Latest readable offset of the partition (i.e. high watermark)", "Latest readable offset of the partition (i.e. high watermark)", ""},
		{"Unix timestamp from org.opencontainers.image.created only.", "Unix timestamp from org.opencontainers.image.created only.", ""},
		{"Count of cleanups (created by runtime.AddCleanup) executed. Subtract queued.", "Count of cleanups (created by runtime.AddCleanup) executed.", "Subtract queued."},
		{"Objects (Deprecated since 1.34.0) stored, e.g. pods. Per kind.", "Objects (Deprecated since 1.34.0) stored, e.g. pods.", "Per kind."},
		// A period with no space cannot be told from a dotted name.
		{"This may change in the future.In cgo programs it differs.", "This may change in the future.In cgo programs it differs.", ""},
		{"Duration of syncs (seconds). Label: controller.", "Duration of syncs (seconds).", "Label: controller."},
	} {
		first, rest := firstSentence(tc.in)
		if first != tc.first || rest != tc.rest {
			t.Errorf("firstSentence(%q) = %q, %q; want %q, %q", tc.in, first, rest, tc.first, tc.rest)
		}
	}
}

func TestInferPrefersHelpTitle(t *testing.T) {
	meta := func(name, help string) map[string][]prom.Metadata {
		return map[string][]prom.Metadata{name: {{Type: "gauge", Help: help}}}
	}
	f := Infer("gps", "gpsd_vdop", nil, meta("gpsd_vdop", "Vertical (altitude) dilution of precision"))
	if f.Title != "Vertical (altitude) dilution of precision" || f.Detail != "gpsd_vdop" {
		t.Fatalf("single-sentence HELP: title %q detail %q", f.Title, f.Detail)
	}
	f = Infer("am", "alertmanager_cluster_health_score", nil, meta("alertmanager_cluster_health_score", "Health score of the cluster. Lower values are better."))
	if f.Title != "Health score of the cluster" || f.Detail != "Lower values are better." {
		t.Fatalf("multi-sentence HELP: title %q detail %q", f.Title, f.Detail)
	}
	f = Infer("node", "node_vmstat_pswpout", nil, meta("node_vmstat_pswpout", "/proc/vmstat information field pswpout."))
	if f.Title != "Node vmstat pswpout" || f.Detail != "/proc/vmstat information field pswpout." {
		t.Fatalf("rejected HELP: title %q detail %q", f.Title, f.Detail)
	}
	f = Infer("q", "quake_score", nil, nil)
	if f.Title != "Quake score" || f.Detail != "" {
		t.Fatalf("no HELP: title %q detail %q", f.Title, f.Detail)
	}
}

func TestSharedHelpTitlesFallBackToNames(t *testing.T) {
	help := "[STABLE] Unix creation timestamp"
	fams := map[string]map[string]*Family{"ksm": {}, "other": {}}
	for job, name := range map[string]string{"ksm": "kube_pod_created", "other": "kube_node_created"} {
		fams[job][name] = Infer(job, name, nil, map[string][]prom.Metadata{name: {{Type: "gauge", Help: help}}})
	}
	// The same family in two jobs is one metric and keeps its HELP title.
	fams["other"]["kube_pod_created"] = Infer("other", "kube_pod_created", nil, map[string][]prom.Metadata{"kube_pod_created": {{Type: "gauge", Help: "Pod creation time"}}})
	fams["ksm"]["kube_job_info"] = Infer("ksm", "kube_job_info", nil, map[string][]prom.Metadata{"kube_job_info": {{Type: "gauge", Help: "Pod creation time"}}})
	dedupeHelpTitles(fams)
	if got := fams["ksm"]["kube_pod_created"]; got.Title != "Kube pod created" || got.Detail != "Unix creation timestamp" {
		t.Fatalf("shared HELP title kept: %q / %q", got.Title, got.Detail)
	}
	if got := fams["other"]["kube_node_created"].Title; got != "Kube node created" {
		t.Fatalf("shared HELP title kept: %q", got)
	}
	if got := fams["ksm"]["kube_job_info"].Title; got != "Kube job info" {
		t.Fatalf("title shared with another family kept: %q", got)
	}
}
