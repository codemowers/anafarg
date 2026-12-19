// Package store holds the configuration resources Anafarg serves. Resources
// come from Kubernetes informers in a cluster, or from YAML files for local
// development; both feed the same read-only view.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
)

// Store is a read-only view over the configured resources.
type Store interface {
	Charts() []*v1alpha1.ClusterChart
	Dashboards() []*v1alpha1.ClusterDashboard
	Dashboard(name string) (*v1alpha1.ClusterDashboard, bool)
	Chart(name string) (*v1alpha1.ClusterChart, bool)
	ClusterDashboardLinks() []*v1alpha1.ClusterDashboardLink
	DashboardLinks() []*v1alpha1.DashboardLink
	// Revision changes whenever any resource changes.
	Revision() uint64
}

// ErrNotFound reports a missing resource or key.
var ErrNotFound = errors.New("not found")

// snapshot is an immutable resource set.
type snapshot struct {
	sources      map[string]*v1alpha1.DataSource
	dashboards   map[string]*v1alpha1.ClusterDashboard
	charts       map[string]*v1alpha1.ClusterChart
	clusterLinks map[string]*v1alpha1.ClusterDashboardLink
	links        map[string]*v1alpha1.DashboardLink
	errors       []string
}

func sortedByName[T any](m map[string]T) []T {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]T, 0, len(m))
	for _, k := range keys {
		out = append(out, m[k])
	}
	return out
}

func sortedDashboards(m map[string]*v1alpha1.ClusterDashboard) []*v1alpha1.ClusterDashboard {
	out := make([]*v1alpha1.ClusterDashboard, 0, len(m))
	for _, d := range m {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func sortedCharts(m map[string]*v1alpha1.ClusterChart) []*v1alpha1.ClusterChart {
	out := make([]*v1alpha1.ClusterChart, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// FileStore loads resources from YAML files in a directory tree.
type FileStore struct {
	dirs []string
	mu   sync.RWMutex
	cur  *snapshot
	rev  uint64
	sig  string
}

func NewFileStore(dirs ...string) (*FileStore, error) {
	s := &FileStore{dirs: dirs}
	if err := s.Reload(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *FileStore) signature() (string, []string, error) {
	var files []string
	var sig strings.Builder
	var err error
	for _, dir := range s.dirs {
		if err = s.walk(dir, &files, &sig); err != nil {
			break
		}
	}
	return sig.String(), files, err
}

func (s *FileStore) walk(dir string, files *[]string, sig *strings.Builder) error {
	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !(strings.HasSuffix(path, ".yaml") || strings.HasSuffix(path, ".yml")) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		*files = append(*files, path)
		fmt.Fprintf(sig, "%s:%d:%d;", path, info.Size(), info.ModTime().UnixNano())
		return nil
	})
}

// Reload rereads the directory when any file changed.
func (s *FileStore) Reload() error {
	sig, files, err := s.signature()
	if err != nil {
		return err
	}
	s.mu.RLock()
	same := sig == s.sig
	s.mu.RUnlock()
	if same {
		return nil
	}
	snap := &snapshot{
		dashboards:   map[string]*v1alpha1.ClusterDashboard{},
		charts:       map[string]*v1alpha1.ClusterChart{},
		clusterLinks: map[string]*v1alpha1.ClusterDashboardLink{},
		links:        map[string]*v1alpha1.DashboardLink{},
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := decodeInto(snap, data); err != nil {
			snap.errors = append(snap.errors, fmt.Sprintf("%s: %v", f, err))
		}
	}
	s.mu.Lock()
	s.cur, s.sig = snap, sig
	s.rev++
	s.mu.Unlock()
	return nil
}

// Errors lists resources that failed to load.
func (s *FileStore) Errors() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cur.errors
}

type typeMeta struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Metadata   struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
}

func decodeInto(snap *snapshot, data []byte) error {
	dec := utilyaml.NewYAMLOrJSONDecoder(bytes.NewReader(data), 4096)
	var errs []string
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return err
		}
		if len(bytes.TrimSpace(raw)) == 0 || string(raw) == "null" {
			continue
		}
		var tm typeMeta
		if err := json.Unmarshal(raw, &tm); err != nil {
			return err
		}
		switch {
		case tm.APIVersion == v1alpha1.Group+"/"+v1alpha1.Version && (tm.Kind == v1alpha1.KindDataSource || tm.Kind == v1alpha1.KindClusterDataSource):
			var d v1alpha1.DataSource
			if err := strictDecode(raw, &d); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			if err := d.Validate(); err != nil {
				errs = append(errs, err.Error())
				continue
			}
			if snap.sources == nil {
				snap.sources = map[string]*v1alpha1.DataSource{}
			}
			snap.sources[(v1alpha1.ObjectRef{Kind: d.Kind, Namespace: d.Namespace, Name: d.Name}).String()] = &d
		case tm.APIVersion == v1alpha1.Group+"/"+v1alpha1.Version && tm.Kind == v1alpha1.KindClusterDashboard:
			var d v1alpha1.ClusterDashboard
			if err := strictDecode(raw, &d); err != nil {
				errs = append(errs, fmt.Sprintf("ClusterDashboard %s: %v", tm.Metadata.Name, err))
				continue
			}
			snap.dashboards[d.Name] = &d
		case tm.APIVersion == v1alpha1.Group+"/"+v1alpha1.Version && tm.Kind == v1alpha1.KindClusterChart:
			var c v1alpha1.ClusterChart
			if err := strictDecode(raw, &c); err != nil {
				errs = append(errs, fmt.Sprintf("ClusterChart %s: %v", tm.Metadata.Name, err))
				continue
			}
			snap.charts[c.Name] = &c
		case tm.APIVersion == v1alpha1.Group+"/"+v1alpha1.Version && tm.Kind == v1alpha1.KindClusterDashboardLink:
			var l v1alpha1.ClusterDashboardLink
			if err := strictDecode(raw, &l); err != nil {
				errs = append(errs, fmt.Sprintf("ClusterDashboardLink %s: %v", tm.Metadata.Name, err))
				continue
			}
			snap.clusterLinks[l.Name] = &l
		case tm.APIVersion == v1alpha1.Group+"/"+v1alpha1.Version && tm.Kind == v1alpha1.KindDashboardLink:
			var l v1alpha1.DashboardLink
			if err := strictDecode(raw, &l); err != nil {
				errs = append(errs, fmt.Sprintf("DashboardLink %s/%s: %v", tm.Metadata.Namespace, tm.Metadata.Name, err))
				continue
			}
			if l.Namespace == "" {
				errs = append(errs, fmt.Sprintf("DashboardLink %s: metadata.namespace is required", l.Name))
				continue
			}
			snap.links[l.Namespace+"/"+l.Name] = &l
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func strictDecode(raw []byte, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

func (s *FileStore) Dashboards() []*v1alpha1.ClusterDashboard {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedDashboards(s.cur.dashboards)
}

func (s *FileStore) Dashboard(name string) (*v1alpha1.ClusterDashboard, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.cur.dashboards[name]
	return d, ok
}

func (s *FileStore) Chart(name string) (*v1alpha1.ClusterChart, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.cur.charts[name]
	return c, ok
}

func (s *FileStore) Charts() []*v1alpha1.ClusterChart {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedCharts(s.cur.charts)
}

func (s *FileStore) ClusterDashboardLinks() []*v1alpha1.ClusterDashboardLink {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedByName(s.cur.clusterLinks)
}

func (s *FileStore) DashboardLinks() []*v1alpha1.DashboardLink {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedByName(s.cur.links)
}

func (s *FileStore) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rev
}

func (s *FileStore) DataSources() []*v1alpha1.DataSource {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return sortedByName(s.cur.sources)
}
func (s *FileStore) DataSource(ref v1alpha1.ObjectRef) (*v1alpha1.DataSource, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.cur.sources[ref.String()]
	return d, ok
}
