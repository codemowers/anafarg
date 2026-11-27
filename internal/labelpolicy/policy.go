// Package labelpolicy separates resource identity from display-label choices.
package labelpolicy

import "net"

type Source struct {
	NodeScoped  bool
	TargetNodes map[string]string
}

var displayOrder = []string{"cluster", "region", "node", "namespace", "pod", "container", "persistentvolumeclaim", "device", "mountpoint", "interface", "mode", "phase", "state", "resource"}

func Rank(label string) int {
	for i, v := range displayOrder {
		if v == label {
			return i
		}
	}
	return len(displayOrder)
}
func Transport(label string) bool {
	switch label {
	case "__name__", "job", "endpoint", "service", "prometheus", "metrics_path", "prometheus_replica", "receive_replica", "replica", "pod_template_hash", "controller_revision_hash":
		return true
	}
	return false
}
func OwnPods(source Source, sets []map[string]string) bool {
	if !source.NodeScoped || len(sets) == 0 {
		return false
	}
	for _, l := range sets {
		if _, ok := source.TargetNodes[l["pod"]]; !ok {
			return false
		}
	}
	return true
}

// Normalize owns its maps; it never writes to raw or cached labels.
func Normalize(source Source, sets []map[string]string) []map[string]string {
	own := OwnPods(source, sets)
	out := make([]map[string]string, len(sets))
	for i, l := range sets {
		n := map[string]string{}
		for k, v := range l {
			n[k] = v
		}
		if own && n["node"] == "" {
			n["node"] = source.TargetNodes[n["pod"]]
		}
		out[i] = n
	}
	return out
}
func oneToOne(sets []map[string]string, a, b string) bool {
	ab, ba := map[string]string{}, map[string]string{}
	seen := false
	for _, l := range sets {
		va, vb := l[a], l[b]
		if va == "" {
			continue
		}
		if vb == "" {
			return false
		}
		seen = true
		if p, ok := ab[va]; ok && p != vb {
			return false
		}
		if p, ok := ba[vb]; ok && p != va {
			return false
		}
		ab[va], ba[vb] = vb, va
	}
	return seen
}
func restartedAddress(sets []map[string]string, entity string) bool {
	ports := map[string]string{}
	seen := false
	for _, l := range sets {
		address := l["instance"]
		if address == "" {
			continue
		}
		if l[entity] == "" {
			return false
		}
		host, port, err := net.SplitHostPort(address)
		if err != nil || net.ParseIP(host) == nil {
			return false
		}
		key := l["cluster"] + "\x00" + l["region"] + "\x00" + l["namespace"] + "\x00" + l[entity]
		if p, ok := ports[key]; ok && p != port {
			return false
		}
		ports[key] = port
		seen = true
	}
	return seen
}
func sourceHidden(source Source, sets []map[string]string) map[string]bool {
	out := map[string]bool{}
	if OwnPods(source, sets) {
		for _, k := range []string{"pod", "namespace", "container", "instance"} {
			out[k] = true
		}
	}
	for _, entity := range []string{"node", "pod"} {
		if oneToOne(sets, "instance", entity) || restartedAddress(sets, entity) {
			out["instance"] = true
		}
	}
	return out
}
func DisplayHidden(source Source, sets []map[string]string) map[string]bool {
	return sourceHidden(source, sets)
}

// IdentityHidden is a separate policy: adding a hidden legend label cannot
// silently change which resource timelines are combined.
func IdentityHidden(source Source, sets []map[string]string) map[string]bool {
	return sourceHidden(source, sets)
}
func Displayable(label string, labels map[string]string, hidden map[string]bool) bool {
	if Transport(label) || hidden[label] || labels[label] == "" {
		return false
	}
	if labels["pod"] != "" {
		switch label {
		case "id", "name", "uid", "image", "image_id", "pod_uid", "container_id", "kubernetes_pod_uid":
			return false
		}
	}
	return true
}
func Common(sets []map[string]string) map[string]string {
	out := map[string]string{}
	if len(sets) == 0 {
		return out
	}
	for k, v := range sets[0] {
		if v != "" {
			out[k] = v
		}
	}
	for _, l := range sets[1:] {
		for k, v := range out {
			if l[k] != v {
				delete(out, k)
			}
		}
	}
	return out
}
func SplitPriority(label string) float64 {
	switch label {
	case "bucket":
		return 100
	case "persistentvolumeclaim":
		return 98
	case "node":
		return 90
	case "pod":
		return 85
	case "workload":
		return 83
	case "controller":
		return 80
	case "model":
		return 78
	case "device":
		return 72
	case "mountpoint":
		return 65
	case "namespace":
		return 55
	case "job", "instance", "endpoint", "service", "container", "prometheus", "replica", "uid", "id":
		return -10
	}
	return 40
}
