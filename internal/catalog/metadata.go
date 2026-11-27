package catalog

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/codemowers/anafarg/internal/prom"
)

// Only ambiguous global names need extra requests. A genuine disagreement
// within the same job remains unsupported rather than guessing a type.
func resolveJobMetadata(ctx context.Context, client *prom.Client, names map[string]map[string]bool, global map[string][]prom.Metadata, warnings *[]string) map[string]map[string][]prom.Metadata {
	out := map[string]map[string][]prom.Metadata{}
	var wg sync.WaitGroup
	var mu sync.Mutex
	slots := make(chan struct{}, 6)
	for job, metrics := range names {
		metadata := make(map[string][]prom.Metadata, len(metrics)*2)
		out[job] = metadata
		conflicts := map[string]bool{}
		for metric := range metrics {
			for _, candidate := range []string{metric, strings.TrimSuffix(metric, "_sum"), strings.TrimSuffix(metric, "_count"), strings.TrimSuffix(metric, "_bucket"), strings.TrimSuffix(metric, "_created")} {
				metadata[candidate] = global[candidate]
				if len(metaTypes(global[candidate])) > 1 {
					conflicts[candidate] = true
				}
			}
		}
		if len(conflicts) == 0 {
			continue
		}
		wg.Add(1)
		go func(job string, metadata map[string][]prom.Metadata, conflicts map[string]bool) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			var metrics []string
			for name := range conflicts {
				metrics = append(metrics, name)
			}
			sort.Strings(metrics)
			for _, metric := range metrics {
				entries, err := client.TargetMetadata(ctx, job, metric)
				if err != nil {
					mu.Lock()
					*warnings = append(*warnings, fmt.Sprintf("job metadata for %s/%s unavailable: %v", job, metric, err))
					mu.Unlock()
					continue
				}
				if len(entries) > 0 {
					metadata[metric] = entries
				}
			}
		}(job, metadata, conflicts)
	}
	wg.Wait()
	// OpenMetrics counter metadata can use the base family name while the
	// actual counter sample is suffixed _total. A distinct base-name sample
	// must not inherit the sibling counter's type or cumulative HELP text.
	for job, metrics := range names {
		for name := range metrics {
			if metrics[name+"_total"] && only(metaTypes(out[job][name]), "counter") {
				if len(out[job][name+"_total"]) == 0 {
					out[job][name+"_total"] = out[job][name]
				}
				out[job][name] = nil
			}
		}
	}
	return out
}
