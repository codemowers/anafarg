package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"testing"
)

func TestSourceScopesShareSpecAndRestrictCredentials(t *testing.T) {
	base := DataSourceSpec{Prometheus: PrometheusSource{URL: "https://query.example"}, Tenancy: SourceTenancy{NamespaceLabel: "namespace"}, Archive: &ArchiveSource{CatalogURL: "https://catalog.example/catalog", Job: "trajectory", BearerTokenSecretRef: &SecretRef{Name: "credential", Key: "token"}}}
	d := DataSource{TypeMeta: metav1.TypeMeta{Kind: KindDataSource}, ObjectMeta: metav1.ObjectMeta{Namespace: "vt", Name: "trajectory"}, Spec: base}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	d.Spec.Archive.BearerTokenSecretRef.Namespace = "other"
	if d.Validate() == nil {
		t.Fatal("cross-namespace credentials allowed")
	}
	var cluster ClusterDataSource = d
	cluster.Kind = KindClusterDataSource
	cluster.Namespace = ""
	if err := cluster.Validate(); err != nil {
		t.Fatal(err)
	}
	cluster.Spec.Archive.BearerTokenSecretRef.Namespace = ""
	if cluster.Validate() == nil {
		t.Fatal("ambiguous cluster credential namespace")
	}
}
