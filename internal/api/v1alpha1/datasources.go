package v1alpha1

import (
	"fmt"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"net/url"
	"regexp"
	"time"
)

const KindDataSource = "DataSource"
const KindClusterDataSource = "ClusterDataSource"
const ResourceDataSources = "datasources"
const ResourceClusterDataSources = "clusterdatasources"

// A single envelope/spec serves both scopes. Scope is resource identity, never
// a second copy of backend, authentication or query configuration.
type DataSource struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`
	Spec              DataSourceSpec `json:"spec"`
}
type ClusterDataSource = DataSource

type DataSourceSpec struct {
	Prometheus PrometheusSource `json:"prometheus"`
	Tenancy    SourceTenancy    `json:"tenancy"`
	Query      SourceQuery      `json:"query,omitempty"`
	Archive    *ArchiveSource   `json:"archive,omitempty"`
}
type PrometheusSource struct {
	URL string     `json:"url,omitempty"`
	Ref *ObjectRef `json:"ref,omitempty"`
}
type SourceTenancy struct {
	NamespaceLabel string `json:"namespaceLabel"`
}
type SourceQuery struct {
	MinStep             string `json:"minStep,omitempty"`
	MaxSourceResolution string `json:"maxSourceResolution,omitempty"`
}
type ArchiveSource struct {
	CatalogURL           string     `json:"catalogURL"`
	Job                  string     `json:"job"`
	BearerTokenSecretRef *SecretRef `json:"bearerTokenSecretRef,omitempty"`
}
type SecretRef struct {
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	Key       string `json:"key"`
}

func validSourceURL(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
}
func (d *DataSource) Validate() error {
	s := d.Spec
	if err := ValidateSourceRefs(s.Prometheus.Ref, nil); err != nil {
		return err
	}
	if d.Kind != KindDataSource && d.Kind != KindClusterDataSource {
		return fmt.Errorf("invalid source kind")
	}
	if d.Kind == KindDataSource && d.Namespace == "" {
		return fmt.Errorf("DataSource requires a namespace")
	}
	if d.Kind == KindClusterDataSource && d.Namespace != "" {
		return fmt.Errorf("ClusterDataSource is cluster scoped")
	}
	if (s.Prometheus.URL != "") == (s.Prometheus.Ref != nil) {
		return fmt.Errorf("prometheus requires exactly one URL or ref")
	}
	if s.Prometheus.URL != "" && !validSourceURL(s.Prometheus.URL) {
		return fmt.Errorf("invalid query URL")
	}
	if !regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`).MatchString(s.Tenancy.NamespaceLabel) {
		return fmt.Errorf("tenancy.namespaceLabel is required")
	}
	if s.Query.MinStep != "" {
		v, e := time.ParseDuration(s.Query.MinStep)
		if e != nil || v < time.Millisecond || v > time.Minute {
			return fmt.Errorf("minStep must be 1ms to 1m")
		}
	}
	if s.Query.MaxSourceResolution != "" && s.Query.MaxSourceResolution != "0s" {
		return fmt.Errorf("only native maxSourceResolution=0s is supported")
	}
	if a := s.Archive; a != nil {
		if !validSourceURL(a.CatalogURL) || a.Job == "" {
			return fmt.Errorf("archive requires a catalogURL and exact job")
		}
		if s.Tenancy.NamespaceLabel != "namespace" {
			return fmt.Errorf("archive catalog uses the namespace tenant label")
		}
		if r := a.BearerTokenSecretRef; r != nil {
			if r.Name == "" || r.Key == "" {
				return fmt.Errorf("catalog Secret name and key are required")
			}
			if d.Kind == KindDataSource && r.Namespace != "" && r.Namespace != d.Namespace {
				return fmt.Errorf("a namespaced DataSource may only use its own Secrets")
			}
			if d.Kind == KindClusterDataSource && r.Namespace == "" {
				return fmt.Errorf("cluster source Secret namespace is required")
			}
		}
	}
	return nil
}
func (r ObjectRef) SourceKind() string {
	if r.Kind == "" {
		return "Prometheus"
	}
	return r.Kind
}
func (r ObjectRef) SourcePath() string {
	ns := r.Namespace
	if ns == "" {
		ns = "_"
	}
	return r.SourceKind() + "/" + ns + "/" + r.Name
}
func SourceReference(prometheus, dataSource *ObjectRef) *ObjectRef {
	if dataSource != nil {
		r := *dataSource
		if r.Kind == "" {
			r.Kind = KindDataSource
		}
		return &r
	}
	return prometheus
}

func ValidateSourceRefs(prometheus, dataSource *ObjectRef) error {
	if prometheus != nil && dataSource != nil {
		return fmt.Errorf("choose dataSourceRef or prometheusRef")
	}
	if prometheus != nil && (prometheus.Namespace == "" || prometheus.Name == "" || prometheus.SourceKind() != "Prometheus") {
		return fmt.Errorf("prometheusRef needs a namespace and name")
	}
	if dataSource != nil {
		kind := dataSource.Kind
		if kind == "" {
			kind = KindDataSource
		}
		if dataSource.Name == "" || (kind != KindDataSource && kind != KindClusterDataSource) {
			return fmt.Errorf("invalid dataSourceRef")
		}
		if kind == KindDataSource && dataSource.Namespace == "" {
			return fmt.Errorf("DataSource reference needs a namespace")
		}
		if kind == KindClusterDataSource && dataSource.Namespace != "" {
			return fmt.Errorf("ClusterDataSource reference is cluster scoped")
		}
	}
	return nil
}
