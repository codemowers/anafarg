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
	count := map[string]int{}
	for i, l := range sets {
		var parts []string
		for _, k := range labels {
			if v := l[k]; v != "" {
				parts = append(parts, v)
			}
		}
		name := strings.Join(parts, " · ")
		if name == "" {
			name = fallback
		}
		out[i] = name
		count[name]++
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
