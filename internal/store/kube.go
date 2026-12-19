package store

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
)

var (
	dashboardGVR   = schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceClusterDashboards}
	chartGVR       = schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceClusterCharts}
	clusterLinkGVR = schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceClusterDashboardLinks}
	linkGVR        = schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceDashboardLinks}
)

// KubeStore watches the Anafarg resources.
type KubeStore struct {
	sources, clusterSources cache.SharedIndexInformer
	dashboards              cache.SharedIndexInformer
	charts                  cache.SharedIndexInformer
	clusterLinks            cache.SharedIndexInformer
	links                   cache.SharedIndexInformer
	dyn                     dynamic.Interface
	rev                     atomic.Uint64
}

func NewKubeStore(ctx context.Context, dyn dynamic.Interface) *KubeStore {
	f := dynamicinformer.NewDynamicSharedInformerFactory(dyn, 10*time.Minute)
	s := &KubeStore{
		sources:        f.ForResource(schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceDataSources}).Informer(),
		clusterSources: f.ForResource(schema.GroupVersionResource{Group: v1alpha1.Group, Version: v1alpha1.Version, Resource: v1alpha1.ResourceClusterDataSources}).Informer(),
		dashboards:     f.ForResource(dashboardGVR).Informer(),
		charts:         f.ForResource(chartGVR).Informer(),
		clusterLinks:   f.ForResource(clusterLinkGVR).Informer(),
		links:          f.ForResource(linkGVR).Informer(),
		dyn:            dyn,
	}
	bump := cache.ResourceEventHandlerFuncs{
		AddFunc:    func(any) { s.rev.Add(1) },
		UpdateFunc: func(any, any) { s.rev.Add(1) },
		DeleteFunc: func(any) { s.rev.Add(1) },
	}
	for _, inf := range s.informers() {
		_, _ = inf.AddEventHandler(bump)
		_ = inf.SetWatchErrorHandler(func(_ *cache.Reflector, err error) {
			slog.Warn("watching Anafarg resources failed; are the CRDs installed?", "error", err)
		})
	}
	f.Start(ctx.Done())
	return s
}

func (s *KubeStore) informers() []cache.SharedIndexInformer {
	return []cache.SharedIndexInformer{s.sources, s.clusterSources, s.dashboards, s.charts, s.clusterLinks, s.links}
}

// WaitForSync blocks until the informers have listed once.
func (s *KubeStore) WaitForSync(ctx context.Context) bool {
	var synced []cache.InformerSynced
	for _, inf := range s.informers() {
		synced = append(synced, inf.HasSynced)
	}
	return cache.WaitForCacheSync(ctx.Done(), synced...)
}

func (s *KubeStore) HasSynced() bool {
	for _, inf := range s.informers() {
		if !inf.HasSynced() {
			return false
		}
	}
	return true
}

func convert(obj any, into any) error {
	u, ok := obj.(*unstructured.Unstructured)
	if !ok {
		return fmt.Errorf("unexpected object %T", obj)
	}
	b, err := json.Marshal(u.Object)
	if err != nil {
		return err
	}
	return strictDecode(b, into)
}

func (s *KubeStore) Dashboards() []*v1alpha1.ClusterDashboard {
	m := map[string]*v1alpha1.ClusterDashboard{}
	for _, obj := range s.dashboards.GetStore().List() {
		var d v1alpha1.ClusterDashboard
		if err := convert(obj, &d); err != nil {
			slog.Warn("skipping undecodable ClusterDashboard", "error", err)
			continue
		}
		m[d.Name] = &d
	}
	return sortedDashboards(m)
}

func (s *KubeStore) Dashboard(name string) (*v1alpha1.ClusterDashboard, bool) {
	obj, ok, err := s.dashboards.GetStore().GetByKey(name)
	if err != nil || !ok {
		return nil, false
	}
	var d v1alpha1.ClusterDashboard
	if err := convert(obj, &d); err != nil {
		return nil, false
	}
	return &d, true
}

func (s *KubeStore) Chart(name string) (*v1alpha1.ClusterChart, bool) {
	obj, ok, err := s.charts.GetStore().GetByKey(name)
	if err != nil || !ok {
		return nil, false
	}
	var c v1alpha1.ClusterChart
	if err := convert(obj, &c); err != nil {
		return nil, false
	}
	return &c, true
}

func (s *KubeStore) Charts() []*v1alpha1.ClusterChart {
	m := map[string]*v1alpha1.ClusterChart{}
	for _, obj := range s.charts.GetStore().List() {
		var c v1alpha1.ClusterChart
		if err := convert(obj, &c); err != nil {
			slog.Warn("skipping undecodable ClusterChart", "error", err)
			continue
		}
		m[c.Name] = &c
	}
	return sortedCharts(m)
}

func (s *KubeStore) ClusterDashboardLinks() []*v1alpha1.ClusterDashboardLink {
	return listAs[v1alpha1.ClusterDashboardLink](s.clusterLinks, func(l *v1alpha1.ClusterDashboardLink) string { return l.Name })
}

func (s *KubeStore) DashboardLinks() []*v1alpha1.DashboardLink {
	return listAs[v1alpha1.DashboardLink](s.links, func(l *v1alpha1.DashboardLink) string { return l.Namespace + "/" + l.Name })
}

func listAs[T any](inf cache.SharedIndexInformer, key func(*T) string) []*T {
	m := map[string]*T{}
	for _, obj := range inf.GetStore().List() {
		v := new(T)
		if err := convert(obj, v); err != nil {
			slog.Warn("skipping undecodable resource", "error", err)
			continue
		}
		m[key(v)] = v
	}
	return sortedByName(m)
}

func (s *KubeStore) Revision() uint64 { return s.rev.Load() }

// WriteLinkStatus replaces the status of a ClusterDashboardLink (namespace
// empty) or DashboardLink. A conflict is returned and retried by the caller.
func (s *KubeStore) WriteLinkStatus(ctx context.Context, namespace, name string, status v1alpha1.LinkStatus) error {
	inf, gvr, key := s.clusterLinks, clusterLinkGVR, name
	if namespace != "" {
		inf, gvr, key = s.links, linkGVR, namespace+"/"+name
	}
	obj, ok, err := inf.GetStore().GetByKey(key)
	if err != nil || !ok {
		return fmt.Errorf("link %s not in cache", key)
	}
	u := obj.(*unstructured.Unstructured).DeepCopy()
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return err
	}
	u.Object["status"] = m
	var ri dynamic.ResourceInterface = s.dyn.Resource(gvr)
	if namespace != "" {
		ri = s.dyn.Resource(gvr).Namespace(namespace)
	}
	_, err = ri.UpdateStatus(ctx, u, metav1.UpdateOptions{FieldManager: "anafarg"})
	return err
}

func (s *KubeStore) DataSources() []*v1alpha1.DataSource {
	out := map[string]*v1alpha1.DataSource{}
	for _, inf := range []cache.SharedIndexInformer{s.sources, s.clusterSources} {
		for _, o := range inf.GetStore().List() {
			var d v1alpha1.DataSource
			if err := convert(o, &d); err != nil {
				continue
			}
			out[(v1alpha1.ObjectRef{Kind: d.Kind, Namespace: d.Namespace, Name: d.Name}).String()] = &d
		}
	}
	return sortedByName(out)
}
func (s *KubeStore) DataSource(ref v1alpha1.ObjectRef) (*v1alpha1.DataSource, bool) {
	inf, key := s.sources, ref.Namespace+"/"+ref.Name
	if ref.Kind == v1alpha1.KindClusterDataSource {
		inf, key = s.clusterSources, ref.Name
	}
	o, ok, err := inf.GetStore().GetByKey(key)
	if err != nil || !ok {
		return nil, false
	}
	var d v1alpha1.DataSource
	if err := convert(o, &d); err != nil {
		return nil, false
	}
	return &d, true
}
