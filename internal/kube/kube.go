// Package kube builds Kubernetes clients and reads Prometheus Operator
// resources: Prometheus endpoints and scrape monitor labels.
package kube

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// Clients bundles the clients Anafarg uses.
type Clients struct {
	Config  *rest.Config
	Core    kubernetes.Interface
	Dynamic dynamic.Interface
}

// Connect uses in-cluster configuration, or a kubeconfig context when
// kubeconfig or context is set.
func Connect(kubeconfig, kubeContext string) (*Clients, error) {
	var cfg *rest.Config
	var err error
	if kubeconfig == "" && kubeContext == "" {
		cfg, err = rest.InClusterConfig()
	} else {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		if kubeconfig != "" {
			rules.ExplicitPath = kubeconfig
		}
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	}
	if err != nil {
		return nil, err
	}
	cfg.QPS, cfg.Burst = 50, 100
	cfg.Timeout = 15 * time.Second
	cfg.UserAgent = "anafarg"
	core, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Clients{Config: cfg, Core: core, Dynamic: dyn}, nil
}

var prometheusGVR = schema.GroupVersionResource{Group: "monitoring.coreos.com", Version: "v1", Resource: "prometheuses"}

// PrometheusResolver derives a query URL from a Prometheus resource.
type PrometheusResolver struct {
	Clients *Clients
}

// URL returns http(s)://<service>.<namespace>.svc:<port><routePrefix>. The
// operator's governing Service prometheus-operated selects every Prometheus
// in a namespace, so a namespace with several Prometheus resources must set
// spec.serviceName (or the ref must be overridden in PROMETHEUS_URLS).
func (r *PrometheusResolver) URL(ctx context.Context, ref v1alpha1.ObjectRef) (string, error) {
	obj, err := r.Clients.Dynamic.Resource(prometheusGVR).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		return "", fmt.Errorf("read Prometheus %s: %w", ref, err)
	}
	service, _, _ := unstructured.NestedString(obj.Object, "spec", "serviceName")
	if service == "" {
		list, err := r.Clients.Dynamic.Resource(prometheusGVR).Namespace(ref.Namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return "", fmt.Errorf("list Prometheus in %s: %w", ref.Namespace, err)
		}
		if len(list.Items) > 1 {
			return "", fmt.Errorf("namespace %s has several Prometheus resources; set spec.serviceName on %s or configure PROMETHEUS_URLS", ref.Namespace, ref.Name)
		}
		service = "prometheus-operated"
	}
	scheme := "http"
	if _, found, _ := unstructured.NestedMap(obj.Object, "spec", "web", "tlsConfig"); found {
		scheme = "https"
	}
	prefix, _, _ := unstructured.NestedString(obj.Object, "spec", "routePrefix")
	prefix = "/" + strings.Trim(prefix, "/")
	if prefix == "/" {
		prefix = ""
	}
	host := net.JoinHostPort(service+"."+ref.Namespace+".svc", strconv.Itoa(9090))
	return scheme + "://" + host + prefix, nil
}

// NamespaceLabel returns the Prometheus resource's enforcedNamespaceLabel:
// the label the operator sets on every series from namespaced monitors
// (except excludedFromEnforcement) to their namespace. Unset, Anafarg still
// scopes by namespace but the label is not tamper-proof.
func (r *PrometheusResolver) NamespaceLabel(ctx context.Context, ref v1alpha1.ObjectRef) (string, bool, error) {
	obj, err := r.Clients.Dynamic.Resource(prometheusGVR).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
	if err != nil {
		return "", false, fmt.Errorf("read Prometheus %s: %w", ref, err)
	}
	label, _, _ := unstructured.NestedString(obj.Object, "spec", "enforcedNamespaceLabel")
	if label == "" {
		return "namespace", false, nil
	}
	return label, true, nil
}
