package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"sort"
	"time"

	"github.com/codemowers/anafarg/internal/prom"
)

type Dataset struct {
	LabelNames []string          `json:"label_names,omitempty"`
	ID         string            `json:"id"`
	Labels     map[string]string `json:"labels"`
	Namespace  string            `json:"namespace"`
	Filename   string            `json:"filename"`
	StartMS    int64             `json:"start_ms"`
	EndMS      int64             `json:"end_ms"`
	MinStepMS  int64             `json:"min_step_ms"`
	Channels   []ArchiveChannel  `json:"channels"`
}
type ArchiveChannel struct {
	Type             string            `json:"type,omitempty"`
	Metric           string            `json:"metric"`
	Unit             string            `json:"unit"`
	Help             string            `json:"help"`
	Labels           map[string]string `json:"labels"`
	MedianIntervalMS int64             `json:"median_interval_ms"`
}

func (s *Source) IsArchive() bool { return s.archive != nil }
func (s *Source) discoverArchive(ctx context.Context) (*Catalog, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.archive.CatalogURL, nil)
	if err != nil {
		return nil, err
	}
	if s.archiveToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.archiveToken)
	}
	res, err := s.catalogHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("archive catalog unavailable: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("archive catalog HTTP %d", res.StatusCode)
	}
	var doc struct {
		Schema   string    `json:"schema"`
		Datasets []Dataset `json:"datasets"`
	}
	if err = json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	if doc.Schema != "anafarg.archive-catalog.v1" || len(doc.Datasets) > 4096 {
		return nil, fmt.Errorf("unsupported archive catalog")
	}
	tenantLabel, _, err := s.tenancy.NamespaceLabel(ctx, s.Ref)
	if err != nil {
		return nil, err
	}
	c := &Catalog{Jobs: map[string]*Job{}, Families: map[string]map[string]*Family{}, At: time.Now(), NamespaceLabel: tenantLabel, NamespaceEnforced: true}
	job := s.archive.Job
	c.Jobs[job] = &Job{Name: job, TenantLabel: tenantLabel, SourceRef: &s.Ref, ScrapeInterval: s.MinStep}
	c.Families[job] = map[string]*Family{}
	names := map[string]bool{}
	metadata := map[string][]prom.Metadata{}
	for _, d := range doc.Datasets {
		if d.Namespace == "" || d.ID == "" || len(d.Labels) == 0 || len(d.Labels) > 16 || d.StartMS < 946684800000 || d.EndMS < d.StartMS || d.MinStepMS < 1 || len(d.Channels) > 4096 {
			return nil, fmt.Errorf("invalid archive dataset")
		}
		for key, value := range d.Labels {
			if !archiveLabelName.MatchString(key) || key == "__name__" || key == "job" || len(value) > 1024 || (key == tenantLabel && value != d.Namespace) {
				return nil, fmt.Errorf("invalid archive dataset selector")
			}
		}
		if s.Namespace != "" && d.Namespace != s.Namespace {
			continue
		}
		c.Datasets = append(c.Datasets, d)
		for _, channel := range d.Channels {
			if !metricName.MatchString(channel.Metric) {
				return nil, fmt.Errorf("invalid archive metric")
			}
			if channel.Type != "" && channel.Type != "gauge" && channel.Type != "counter" {
				return nil, fmt.Errorf("invalid archive scalar type")
			}
			kind := channel.Type
			if kind == "" {
				kind = "gauge"
			}
			names[channel.Metric] = true
			metadata[channel.Metric] = []prom.Metadata{{Type: kind, Help: channel.Help, Unit: channel.Unit}}
		}
	}
	for name := range names {
		c.Families[job][name] = Infer(job, name, names, metadata)
	}
	dedupeHelpTitles(c.Families)
	sort.Slice(c.Datasets, func(i, j int) bool { return c.Datasets[i].StartMS < c.Datasets[j].StartMS })
	return c, nil
}

// DatasetCatalog pins every query leaf, including joins, to one immutable import.
func DatasetCatalog(c *Catalog, d Dataset) *Catalog {
	out := *c
	out.ArchiveDatasets = []Dataset{d}
	out.Families = map[string]map[string]*Family{}
	metrics := map[string]bool{}
	for _, channel := range d.Channels {
		metrics[channel.Metric] = true
	}
	for job, families := range c.Families {
		out.Families[job] = map[string]*Family{}
		for name, f := range families {
			if !metrics[name] {
				continue
			}
			copy := *f
			copy.ArchiveSelectors = nil
			copy.FixedLabels = map[string]string{}
			for k, v := range f.FixedLabels {
				copy.FixedLabels[k] = v
			}
			for key, value := range d.Labels {
				copy.FixedLabels[key] = value
			}
			copy.FixedLabels[c.NamespaceLabel] = d.Namespace
			out.Families[job][name] = &copy
		}
	}
	return &out
}

// Metric names use the Prometheus portable naming subset.
var archiveLabelName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

var metricName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

type datasetContextKey struct{}

// WithDataset applies immutable selection consistently to label discovery,
// repeats, chart details and evaluations without mutating the shared catalog.
func WithDataset(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, datasetContextKey{}, id)
}
func (s *Source) view(ctx context.Context, c *Catalog) (*Catalog, error) {
	id, _ := ctx.Value(datasetContextKey{}).(string)
	if c == nil || !s.IsArchive() {
		return c, nil
	}
	selected := SelectDatasets(c.Datasets, id)
	if len(selected) == 0 {
		return nil, fmt.Errorf("recording unavailable")
	}
	return DatasetsCatalog(c, selected), nil
}

// SelectDatasets resolves an optional immutable recording.
// An empty selection means all committed entries in the supplied catalog.
func SelectDatasets(all []Dataset, selection string) []Dataset {
	out := []Dataset{}
	for _, d := range all {
		if selection == "" || d.ID == selection {
			out = append(out, d)
		}
	}
	return out
}

// DatasetsCatalog preserves exact selector tuples. Independently unioning label
// values would admit combinations not committed in the catalog.
func DatasetsCatalog(c *Catalog, datasets []Dataset) *Catalog {
	if len(datasets) == 1 {
		return DatasetCatalog(c, datasets[0])
	}
	out := *c
	out.ArchiveDatasets = datasets
	out.Families = map[string]map[string]*Family{}
	for job, families := range c.Families {
		out.Families[job] = map[string]*Family{}
		for name, f := range families {
			copy := *f
			copy.ArchiveSelectors = nil
			for _, d := range datasets {
				for _, ch := range d.Channels {
					if ch.Metric != name {
						continue
					}
					selector := maps.Clone(d.Labels)
					selector[c.NamespaceLabel] = d.Namespace
					copy.ArchiveSelectors = append(copy.ArchiveSelectors, selector)
					break
				}
			}
			if len(copy.ArchiveSelectors) > 0 {
				out.Families[job][name] = &copy
			}
		}
	}
	return &out
}
