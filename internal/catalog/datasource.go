package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	api "github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/prom"
)

type DataSources interface {
	DataSources() []*api.DataSource
	DataSource(api.ObjectRef) (*api.DataSource, bool)
}
type SecretReader func(context.Context, api.SecretRef) (string, error)

func (r *Registry) dataSource(ctx context.Context, ref api.ObjectRef) (*Source, error) {
	if r.DataSources == nil {
		return nil, fmt.Errorf("DataSource store is unavailable")
	}
	d, ok := r.DataSources.DataSource(ref)
	if !ok {
		return nil, fmt.Errorf("source %s not found", ref)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	endpoint := d.Spec.Prometheus.URL
	if d.Spec.Prometheus.Ref != nil {
		var err error
		endpoint, err = r.Resolver.URL(ctx, *d.Spec.Prometheus.Ref)
		if err != nil {
			return nil, err
		}
	}
	token := ""
	if d.Spec.Archive != nil && d.Spec.Archive.BearerTokenSecretRef != nil {
		secret := *d.Spec.Archive.BearerTokenSecretRef
		if secret.Namespace == "" {
			secret.Namespace = d.Namespace
		}
		if r.SecretReader == nil {
			return nil, fmt.Errorf("catalog credentials unavailable")
		}
		var err error
		token, err = r.SecretReader(ctx, secret)
		if err != nil {
			return nil, fmt.Errorf("catalog credentials unavailable: %w", err)
		}
	}
	raw, _ := json.Marshal(d.Spec)
	hash := fmt.Sprintf("%x", sha256.Sum256(append(raw, []byte(endpoint+token)...)))
	key := ref.String()
	r.mu.Lock()
	existing := r.sources[key]
	r.mu.Unlock()
	if existing != nil && existing.configHash == hash {
		return existing, nil
	}
	client, err := prom.New(endpoint, r.Timeout)
	if err != nil {
		return nil, err
	}
	if d.Spec.Query.MaxSourceResolution != "" || d.Spec.Archive != nil {
		client.Params = map[string][]string{"max_source_resolution": {"0s"}}
	}
	refresh := r.Refresh
	if refresh == 0 {
		refresh = time.Minute
	}
	s := &Source{Ref: ref, Client: client, refresh: refresh, configHash: hash, MinStep: 15 * time.Second, Namespace: d.Namespace}
	if d.Spec.Query.MinStep != "" {
		s.MinStep, _ = time.ParseDuration(d.Spec.Query.MinStep)
	}
	s.tenancy = fixedTenancy(d.Spec.Tenancy.NamespaceLabel)
	if d.Spec.Archive != nil {
		s.archive = d.Spec.Archive
		s.archiveToken = token
		s.catalogHTTP = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return fmt.Errorf("catalog redirects are not allowed") }}
	}
	r.mu.Lock()
	if r.sources == nil {
		r.sources = map[string]*Source{}
	}
	r.sources[key] = s
	r.mu.Unlock()
	return s, nil
}

type fixedTenancy string

func (t fixedTenancy) NamespaceLabel(context.Context, api.ObjectRef) (string, bool, error) {
	return string(t), true, nil
}
