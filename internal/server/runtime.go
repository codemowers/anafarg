package server

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/panel"
	"github.com/codemowers/anafarg/internal/prom"
	"golang.org/x/sync/errgroup"
)

// Runtime ownership comes from historical metrics on the chart's Prometheus,
// including deleted pods. Selectors retain exact jobs and the viewer's scope.
func (s *Server) runtimeMetadata(ctx context.Context, v Viewer, src *catalog.Source, cat *catalog.Catalog, results [][]prom.Series, p evalParams, step time.Duration) (panel.RuntimeMetadata, []string) {
	var out panel.RuntimeMetadata
	pods, namespaces := map[string]bool{}, map[string]bool{}
	for _, result := range results {
		for _, series := range result {
			if pod, ns := series.Labels["pod"], series.Labels["namespace"]; pod != "" && ns != "" {
				pods[pod], namespaces[ns] = true, true
			}
		}
	}
	if len(pods) == 0 {
		return out, nil
	}
	keys := func(m map[string]bool) []string {
		var values []string
		for k := range m {
			values = append(values, k)
		}
		sort.Strings(values)
		return values
	}
	var jobs []string
	for name, families := range cat.Families {
		if families["kube_pod_info"] != nil && families["kube_pod_created"] != nil {
			jobs = append(jobs, name)
		}
	}
	sort.Strings(jobs)
	job := ""
	for _, name := range jobs {
		if v.Identity != nil && cat.Jobs[name] != nil && s.jobReadable(ctx, v.Identity, cat.Jobs[name]) {
			job = name
			break
		}
	}
	if job == "" {
		return out, []string{"Pod ownership unavailable: no readable pod metadata job."}
	}
	query := func(ctx context.Context, metric string, vars map[string][]string) ([]prom.Series, error) {
		sel, err := compile.Selector(&compile.Request{Catalog: cat, Scope: v.Scope, Vars: vars}, job, metric)
		if err != nil {
			return nil, err
		}
		series, _, err := s.Engine.Range(ctx, src.Ref.String(), src.Client, sel, p.Range, step, 0, p.Now)
		return series, err
	}
	vars := map[string][]string{"namespace": keys(namespaces), "pod": keys(pods)}
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() (err error) { out.Pods, err = query(gctx, "kube_pod_info", vars); return })
	g.Go(func() (err error) { out.Created, err = query(gctx, "kube_pod_created", vars); return })
	if err := g.Wait(); err != nil {
		return panel.RuntimeMetadata{}, []string{fmt.Sprintf("Pod ownership unavailable: %v", err)}
	}
	replicaSets := map[string]bool{}
	for _, info := range out.Pods {
		if info.Labels["created_by_kind"] == "ReplicaSet" {
			replicaSets[info.Labels["created_by_name"]] = true
		}
	}
	if len(replicaSets) > 0 && cat.Families[job]["kube_replicaset_owner"] != nil {
		var err error
		out.ReplicaSets, err = query(ctx, "kube_replicaset_owner", map[string][]string{"namespace": keys(namespaces), "replicaset": keys(replicaSets)})
		if err != nil {
			return out, []string{fmt.Sprintf("Deployment ownership unavailable: %v", err)}
		}
	}
	return out, nil
}
