package panel

import (
	"fmt"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/labelpolicy"
	"sort"
	"strings"
)

func labelSource(job *catalog.Job) labelpolicy.Source {
	if job == nil {
		return labelpolicy.Source{}
	}
	return labelpolicy.Source{NodeScoped: job.NodeScoped, TargetNodes: job.TargetNodes}
}

// namingLabels drops plumbing and redundant identity labels for one series.
func namingLabels(l map[string]string, hidden map[string]bool) []string {
	var out []string
	for k := range l {
		if !labelpolicy.Displayable(k, l, hidden) {
			continue
		}
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := labelpolicy.Rank(out[i]), labelpolicy.Rank(out[j])
		if ri != rj {
			return ri < rj
		}
		return out[i] < out[j]
	})
	return out
}

// names assigns short, unique names to label sets.
func names(sets []map[string]string, job *catalog.Job, explicit []string, fallback string) []string {
	out := make([]string, len(sets))
	if len(sets) == 0 {
		return out
	}
	var labels []string
	if len(explicit) > 0 {
		labels = explicit
	} else {
		seen := map[string]bool{}
		hidden := labelpolicy.DisplayHidden(labelSource(job), sets)
		for _, l := range sets {
			for _, k := range namingLabels(l, hidden) {
				seen[k] = true
			}
		}
		for k := range seen {
			if len(sets) > 1 {
				first, varies := sets[0][k], false
				for _, l := range sets[1:] {
					if l[k] != first {
						varies = true
						break
					}
				}
				if !varies {
					continue
				}
			}
			labels = append(labels, k)
		}
		sort.Slice(labels, func(i, j int) bool {
			ri, rj := labelpolicy.Rank(labels[i]), labelpolicy.Rank(labels[j])
			if ri != rj {
				return ri < rj
			}
			return labels[i] < labels[j]
		})
		if len(sets) == 1 {
			labels = nil
		}
	}
	// Inferred names omit constants. Explicit legends keep the owner's
	// chosen dimensions, including a single entity's alert or resource name.
	var distinct []string
	for _, key := range labels {
		varies := false
		for _, set := range sets[1:] {
			if set[key] != sets[0][key] {
				varies = true
				break
			}
		}
		if varies || len(explicit) > 0 {
			distinct = append(distinct, key)
		}
	}
	labels = distinct
	// Friendly identities are preferred only when they identify a series.
	// Other dimensions keep their established resource context.
	hints := []string{"name", "hostname"}
	if len(explicit) > 0 {
		hints = nil
		for _, key := range explicit {
			if key == "name" || key == "hostname" {
				hints = append(hints, key)
			}
		}
	}
	friendly := friendlyNames(sets, hints)
	friendlyCounts := map[string]int{}
	for _, value := range friendly {
		if value != "" {
			friendlyCounts[value]++
		}
	}
	for i, l := range sets {
		if friendly[i] != "" {
			out[i] = friendly[i]
			if friendlyCounts[friendly[i]] > 1 {
				for _, key := range namingLabels(l, nil) {
					if key == "name" || key == "hostname" || key == "instance" {
						continue
					}
					varies := false
					for j, other := range sets {
						if friendly[j] == friendly[i] && other[key] != l[key] {
							varies = true
							break
						}
					}
					if varies {
						out[i] += " · " + l[key]
					}
				}
			}
			continue
		}
		var parts []string
		for _, k := range labels {
			if k == "name" || k == "hostname" || k == "instance" {
				continue
			}
			if v := l[k]; v != "" {
				parts = append(parts, v)
			}
		}
		out[i] = strings.Join(parts, " · ")
	}
	count := map[string]int{}
	for _, n := range out {
		count[n]++
	}
	// Instance is a last resort, and only useful if it resolves ambiguity.
	instanceCounts := map[string]int{}
	for i, l := range sets {
		if l["instance"] != "" {
			instanceCounts[out[i]+"\x00"+l["instance"]]++
		}
	}
	for i, l := range sets {
		if (len(sets) > 1 || len(explicit) > 0) && (out[i] == "" || count[out[i]] > 1) && l["instance"] != "" && instanceCounts[out[i]+"\x00"+l["instance"]] == 1 {
			if out[i] == "" {
				out[i] = l["instance"]
			} else {
				out[i] += " · " + l["instance"]
			}
		}
		if out[i] == "" {
			out[i] = fallback
		}
	}
	count = map[string]int{}
	for _, n := range out {
		count[n]++
	}
	idx := map[string]int{}
	for i, n := range out {
		if count[n] > 1 {
			idx[n]++
			out[i] = fmt.Sprintf("%s #%d", n, idx[n])
		}
	}
	return out
}

func labelKey(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "\x00" + m[k] + "\x00")
	}
	return b.String()
}

// Collapse an exporter's multiple dimensions before choosing its friendly
// identity. Names shared by distinct instances still require a fallback.
func friendlyNames(sets []map[string]string, hints []string) []string {
	identities := make([]map[string]string, 0, len(sets))
	indices := make([]int, len(sets))
	byKey := map[string]int{}
	for i, labels := range sets {
		identity := map[string]string{}
		for _, key := range []string{"instance", "job", "cluster", "region", "namespace"} {
			if labels[key] != "" {
				identity[key] = labels[key]
			}
		}
		key := labelKey(identity)
		if labels["instance"] == "" {
			key = fmt.Sprintf("row:%d", i)
		}
		n, ok := byKey[key]
		if !ok {
			n = len(identities)
			byKey[key] = n
			for _, hint := range hints {
				if labelpolicy.Displayable(hint, labels, nil) {
					identity[hint] = labels[hint]
				}
			}
			identities = append(identities, identity)
		} else {
			for _, hint := range hints {
				if identities[n][hint] != labels[hint] {
					identities[n][hint] = ""
				}
			}
		}
		indices[i] = n
	}
	preferred := labelpolicy.PreferredNames(identities, hints)
	out := make([]string, len(sets))
	for i, n := range indices {
		out[i] = preferred[n]
	}
	return out
}
