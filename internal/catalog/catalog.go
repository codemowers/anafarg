// Package catalog discovers metric families per scrape job of one
// Prometheus Operator Prometheus, and attributes each job to the monitors
// whose scrape pools produce it.
package catalog

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/prom"
)

// Job is one scrape job.
type Job struct {
	SourceRef      *v1alpha1.ObjectRef `json:"sourceRef,omitempty"`
	TargetURLs     map[string]string   `json:"-"`
	Name           string              `json:"name"`
	Monitors       []string            `json:"monitors"`
	ScrapeInterval time.Duration       `json:"scrapeInterval"`
	Targets        int                 `json:"targets"`
	// TenantLabel is the series label that scopes this job by namespace:
	// the Prometheus resource's spec.enforcedNamespaceLabel, or namespace.
	// Empty means every viewer may read the job's series (no Kubernetes).
	TenantLabel string `json:"tenantLabel,omitempty"`
	// TenancyUnknown is set when the Prometheus resource could not be read;
	// such jobs fail closed.
	TenancyUnknown bool `json:"tenancyUnknown,omitempty"`
	// NodeScoped marks per-node exporters: every target is a DaemonSet pod
	// or uses the host network, so the node identifies the source.
	NodeScoped bool `json:"nodeScoped,omitempty"`
	// TargetNodes maps the job's own target pods to their nodes.
	TargetNodes map[string]string `json:"targetNodes,omitempty"`
}

// Catalog is one discovery result.
type Catalog struct {
	ArchiveDatasets []Dataset         `json:"-"`
	Datasets        []Dataset         `json:"datasets,omitempty"`
	ExternalLabels  map[string]string `json:"externalLabels"`
	// NamespaceLabel scopes every job's series by namespace of origin.
	NamespaceLabel string `json:"namespaceLabel,omitempty"`
	// NamespaceEnforced is whether the Prometheus enforces that label.
	NamespaceEnforced bool                          `json:"namespaceEnforced,omitempty"`
	Jobs              map[string]*Job               `json:"jobs"`
	Families          map[string]map[string]*Family `json:"families"`
	Warnings          []string                      `json:"warnings,omitempty"`
	At                time.Time                     `json:"at"`
}

// Family returns a discovered family.
func (c *Catalog) Family(job, name string) (*Family, bool) {
	f, ok := c.Families[job][name]
	return f, ok
}

// FamilyRefs expands an all-jobs source into exact discovered references.
// The empty job is a real source: recording rules may omit the job label.
func (c *Catalog) FamilyRefs(job, name string) []v1alpha1.FamilyRef {
	if job != "*" {
		return []v1alpha1.FamilyRef{{Job: job, Name: name}}
	}
	var refs []v1alpha1.FamilyRef
	for _, job := range v1alpha1.SortedKeys(c.Families) {
		if _, ok := c.Family(job, name); ok {
			refs = append(refs, v1alpha1.FamilyRef{Job: job, Name: name})
		}
	}
	return refs
}

// ScrapeInterval returns the job's interval, defaulting to 30 seconds.
func (c *Catalog) ScrapeInterval(job string) time.Duration {
	if j, ok := c.Jobs[job]; ok && j.ScrapeInterval > 0 {
		return j.ScrapeInterval
	}
	return 30 * time.Second
}

// Tenancy reads how a Prometheus labels series with their namespace of
// origin: spec.enforcedNamespaceLabel, and whether it is set at all.
type Tenancy interface {
	NamespaceLabel(ctx context.Context, ref v1alpha1.ObjectRef) (label string, enforced bool, err error)
}

// Resolver maps a Prometheus resource to its query URL.
type Resolver interface {
	URL(ctx context.Context, ref v1alpha1.ObjectRef) (string, error)
}

// Source is one Prometheus with a cached catalog.
type Source struct {
	MinStep      time.Duration
	Namespace    string
	configHash   string
	archive      *v1alpha1.ArchiveSource
	archiveToken string
	catalogHTTP  *http.Client
	Ref          v1alpha1.ObjectRef
	Client       *prom.Client

	tenancy Tenancy
	refresh time.Duration

	mu      sync.Mutex
	catalog *Catalog
	err     error
	loading chan struct{}
}

// Catalog returns the cached catalog, refreshing it when stale. A stale
// catalog keeps serving while a refresh runs in the background.
func (s *Source) Catalog(ctx context.Context) (*Catalog, error) {
	s.mu.Lock()
	cur, err := s.catalog, s.err
	fresh := cur != nil && time.Since(cur.At) < s.refresh
	if fresh {
		s.mu.Unlock()
		return s.view(ctx, cur)
	}
	wait := s.loading
	if wait == nil {
		wait = make(chan struct{})
		s.loading = wait
		go s.load(wait)
	}
	s.mu.Unlock()
	if cur != nil {
		return s.view(ctx, cur)
	}
	select {
	case <-wait:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catalog == nil && s.err == nil {
		return nil, err
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.view(ctx, s.catalog)
}

// Refresh explicitly waits for discovery, while ordinary callers keep the cached catalog.
func (s *Source) Refresh(ctx context.Context) (*Catalog, error) {
	s.mu.Lock()
	wait := s.loading
	if wait == nil {
		wait = make(chan struct{})
		s.loading = wait
		go s.load(wait)
	}
	s.mu.Unlock()
	select {
	case <-wait:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	return s.view(ctx, s.catalog)
}

// Invalidate forces the next Catalog call to refresh.
func (s *Source) Invalidate() {
	s.mu.Lock()
	if s.catalog != nil {
		s.catalog.At = time.Time{}
	}
	s.mu.Unlock()
}

func (s *Source) load(done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var ten func(context.Context) (string, bool, error)
	if s.tenancy != nil {
		ten = func(ctx context.Context) (string, bool, error) { return s.tenancy.NamespaceLabel(ctx, s.Ref) }
	}
	var c *Catalog
	var err error
	if s.archive != nil {
		c, err = s.discoverArchive(ctx)
	} else {
		c, err = Discover(ctx, s.Client, ten)
	}
	s.mu.Lock()
	if err != nil {
		slog.Warn("discovery failed", "prometheus", s.Ref.String(), "error", err)
		s.err = err
		if s.catalog != nil {
			// Keep serving the last catalog; retry after a minute.
			s.catalog.At = time.Now().Add(-s.refresh + time.Minute)
		}
	} else {
		s.catalog, s.err = c, nil
	}
	s.loading = nil
	s.mu.Unlock()
	close(done)
}

// PoolMonitor maps an operator scrape pool to its monitor key.
func PoolMonitor(pool string) (string, bool) {
	parts := strings.Split(pool, "/")
	switch {
	case len(parts) == 4 && (parts[0] == "serviceMonitor" || parts[0] == "podMonitor"):
		return strings.Join(parts[:3], "/"), true
	case len(parts) == 3 && (parts[0] == "probe" || parts[0] == "scrapeConfig"):
		return pool, true
	}
	return "", false
}

// Discover builds a catalog.
//
// With tenancy set (Kubernetes access), every job is scoped by the
// namespace label: series without it, such as node metrics, are readable by
// every viewer, the rest only where the viewer may list Pods.
func Discover(ctx context.Context, client *prom.Client, tenancy func(context.Context) (string, bool, error)) (*Catalog, error) {
	c := &Catalog{Jobs: map[string]*Job{}, Families: map[string]map[string]*Family{}, At: time.Now()}
	var (
		wg                       sync.WaitGroup
		external                 map[string]string
		targets                  []prom.Target
		metadata                 map[string][]prom.Metadata
		inventory, smart         []prom.Series
		nsLabel                  string
		nsEnforced               bool
		extErr, tErr, mErr, iErr error
		sErr, monErr             error
	)
	wg.Add(5)
	go func() { defer wg.Done(); external, extErr = client.ExternalLabels(ctx) }()
	go func() { defer wg.Done(); targets, tErr = client.Targets(ctx) }()
	go func() { defer wg.Done(); metadata, mErr = client.Metadata(ctx) }()
	go func() {
		defer wg.Done()
		inventory, _, iErr = client.Query(ctx, `group by (__name__, job) ({__name__!=""})`, time.Now())
	}()
	go func() {
		defer wg.Done()
		smart, _, sErr = client.Query(ctx, `group by (job, name) (smartmon_attr_raw_value)`, time.Now())
	}()
	if tenancy != nil {
		nsLabel, nsEnforced, monErr = tenancy(ctx)
	}
	wg.Wait()
	if iErr != nil {
		return nil, fmt.Errorf("series inventory: %w", iErr)
	}
	if extErr != nil {
		c.Warnings = append(c.Warnings, "external labels unavailable: "+extErr.Error())
		external = map[string]string{}
	}
	c.ExternalLabels = external
	if mErr != nil {
		c.Warnings = append(c.Warnings, "metadata unavailable: "+mErr.Error())
	}
	if tErr != nil {
		c.Warnings = append(c.Warnings, "targets unavailable; jobs are unattributed: "+tErr.Error())
	}
	if sErr != nil {
		smart = nil
	}

	perNode := map[string]bool{}
	for _, t := range targets {
		name := t.Labels["job"]
		if name == "" {
			continue
		}
		j := c.Jobs[name]
		if j == nil {
			j = &Job{Name: name}
			c.Jobs[name] = j
			perNode[name] = true
		}
		j.Targets++
		if instance := t.Labels["instance"]; instance != "" && t.ScrapeURL != "" {
			if j.TargetURLs == nil {
				j.TargetURLs = map[string]string{}
			}
			if old, ok := j.TargetURLs[instance]; !ok {
				j.TargetURLs[instance] = t.ScrapeURL
			} else if old != t.ScrapeURL {
				j.TargetURLs[instance] = ""
			}
		}
		d := t.DiscoveredLabels
		hostNetwork := d["__meta_kubernetes_pod_ip"] != "" && d["__meta_kubernetes_pod_ip"] == d["__meta_kubernetes_pod_host_ip"]
		node := d["__meta_kubernetes_pod_node_name"]
		if node == "" || !(hostNetwork || d["__meta_kubernetes_pod_controller_kind"] == "DaemonSet") {
			perNode[name] = false
		} else if pod := t.Labels["pod"]; pod != "" {
			if j.TargetNodes == nil {
				j.TargetNodes = map[string]string{}
			}
			j.TargetNodes[pod] = node
		}
		if d, err := time.ParseDuration(t.ScrapeInterval); err == nil && (j.ScrapeInterval == 0 || d > j.ScrapeInterval) {
			j.ScrapeInterval = d
		}
		if key, ok := PoolMonitor(t.ScrapePool); ok && !contains(j.Monitors, key) {
			j.Monitors = append(j.Monitors, key)
		}
	}

	for name, ok := range perNode {
		c.Jobs[name].NodeScoped = ok && len(c.Jobs[name].TargetNodes) > 0
		if !c.Jobs[name].NodeScoped {
			c.Jobs[name].TargetNodes = nil
		}
	}

	names := map[string]map[string]bool{}
	for _, s := range inventory {
		job, name := s.Labels["job"], s.Labels["__name__"]
		if name == "" {
			continue
		}
		if names[job] == nil {
			names[job] = map[string]bool{}
		}
		names[job][name] = true
		if c.Jobs[job] == nil {
			// Series without an active target: recording rules, pushed or
			// recently vanished targets. Never attributed to a monitor.
			c.Jobs[job] = &Job{Name: job}
		}
	}
	jobMetadata := resolveJobMetadata(ctx, client, names, metadata, &c.Warnings)
	for job, set := range names {
		metadata := jobMetadata[job]
		fams := map[string]*Family{}
		for name := range set {
			base := FamilyName(name, set, metadata)
			if _, done := fams[base]; done {
				continue
			}
			if base == "smartmon_attr_raw_value" {
				continue
			}
			fams[base] = Infer(job, base, set, metadata)
		}
		c.Families[job] = fams
	}
	dedupeHelpTitles(c.Families)
	for _, s := range smart {
		job, attr := s.Labels["job"], s.Labels["name"]
		if job == "" || attr == "" || c.Families[job] == nil {
			continue
		}
		f := SmartAttribute(job, attr)
		c.Families[job][f.Name] = f
	}

	if tenancy != nil && monErr == nil {
		if nsLabel == "" {
			nsLabel = "namespace"
		}
		c.NamespaceLabel, c.NamespaceEnforced = nsLabel, nsEnforced
		if !nsEnforced {
			c.Warnings = append(c.Warnings, "namespace labels are not enforced (spec.enforcedNamespaceLabel is unset on the Prometheus resource): monitors can relabel series into other namespaces")
		}
	} else if monErr != nil {
		c.Warnings = append(c.Warnings, "namespace scoping unavailable: "+monErr.Error())
	}
	for _, j := range c.Jobs {
		sort.Strings(j.Monitors)
		switch {
		case tenancy == nil:
			// No Kubernetes access: oidc or anonymous mode, no tenancy.
		case monErr != nil:
			j.TenancyUnknown = true // fail closed
		default:
			j.TenantLabel = nsLabel
		}
	}
	return c, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Registry owns one Source per referenced Prometheus.
type Registry struct {
	DataSources  DataSources
	SecretReader SecretReader
	Resolver     Resolver
	// Tenancy reads namespace labelling from Prometheus resources; nil
	// without Kubernetes access.
	Tenancy Tenancy
	Timeout time.Duration
	Refresh time.Duration

	mu      sync.Mutex
	sources map[string]*Source
}

// Source returns the source for a Prometheus reference.
func (r *Registry) Source(ctx context.Context, ref v1alpha1.ObjectRef) (*Source, error) {
	if ref.SourceKind() != "Prometheus" {
		if ref.Kind != v1alpha1.KindDataSource && ref.Kind != v1alpha1.KindClusterDataSource {
			return nil, fmt.Errorf("invalid source kind %q", ref.Kind)
		}
		return r.dataSource(ctx, ref)
	}
	key := ref.String()
	r.mu.Lock()
	s, ok := r.sources[key]
	r.mu.Unlock()
	if ok {
		return s, nil
	}
	u, err := r.Resolver.URL(ctx, ref)
	if err != nil {
		return nil, err
	}
	client, err := prom.New(u, r.Timeout)
	if err != nil {
		return nil, err
	}
	refresh := r.Refresh
	if refresh == 0 {
		refresh = 5 * time.Minute
	}
	s = &Source{Ref: ref, Client: client, tenancy: r.Tenancy, refresh: refresh}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sources == nil {
		r.sources = map[string]*Source{}
	}
	if existing, ok := r.sources[key]; ok {
		return existing, nil
	}
	r.sources[key] = s
	return s, nil
}

// StaticResolver maps references to fixed URLs, for development and for
// installations that set PROMETHEUS_URLS explicitly.
type StaticResolver map[string]string

func (s StaticResolver) URL(_ context.Context, ref v1alpha1.ObjectRef) (string, error) {
	if u, ok := s[ref.String()]; ok {
		return u, nil
	}
	return "", fmt.Errorf("prometheus %s is not configured", ref)
}

// ChainResolver tries resolvers in order.
type ChainResolver []Resolver

func (c ChainResolver) URL(ctx context.Context, ref v1alpha1.ObjectRef) (string, error) {
	var last error
	for _, r := range c {
		u, err := r.URL(ctx, ref)
		if err == nil {
			return u, nil
		}
		last = err
	}
	if last == nil {
		last = fmt.Errorf("prometheus %s is not configured", ref)
	}
	return "", last
}
