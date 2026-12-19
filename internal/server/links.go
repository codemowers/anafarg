package server

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"sync"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/linktoken"
)

// clusterNamespace is the namespace path segment of ClusterDashboardLinks
// on public routes; it is not a valid namespace name.
const clusterNamespace = "-"

// Link is a ClusterDashboardLink or DashboardLink.
type Link struct {
	Kind       string
	Namespace  string // empty for ClusterDashboardLink
	Name       string
	UID        string
	Generation int64
	Spec       v1alpha1.LinkSpec
	Status     v1alpha1.LinkStatus
	// Token is empty for public links and for links without a UID.
	Token string
}

// Namespaced reports whether this is a DashboardLink.
func (l *Link) Namespaced() bool { return l.Kind == v1alpha1.KindDashboardLink }

// Path is the link's route prefix, without the trailing slash.
func (l *Link) Path() string {
	if l.Spec.Public() {
		ns := l.Namespace
		if !l.Namespaced() {
			ns = clusterNamespace
		}
		return "/public/" + ns + "/" + l.Name
	}
	if l.Token == "" {
		return ""
	}
	return "/d/" + l.Token
}

// Scope is the link's data boundary.
func (l *Link) Scope() compile.Scope {
	if l.Namespaced() {
		return compile.Scope{Namespaces: []string{l.Namespace}, Strict: true}
	}
	if l.Spec.Scope == nil {
		// Invalid; fail closed with an empty strict scope.
		return compile.Scope{Strict: true}
	}
	if l.Spec.Scope.All {
		return compile.Scope{All: true}
	}
	ns := slices.Clone(l.Spec.Scope.Namespaces)
	sort.Strings(ns)
	return compile.Scope{Namespaces: slices.Compact(ns), Strict: true}
}

type linkIndex struct {
	rev     uint64
	byToken map[string]*Link
	byPath  map[string]*Link // "namespace/name" of public links
	all     []*Link
}

type linkCache struct {
	mu  sync.Mutex
	cur *linkIndex
}

// links returns the link index, rebuilt when the store changes.
func (s *Server) links() *linkIndex {
	rev := s.Store.Revision()
	s.linkCache.mu.Lock()
	defer s.linkCache.mu.Unlock()
	if c := s.linkCache.cur; c != nil && c.rev == rev {
		return c
	}
	idx := &linkIndex{rev: rev, byToken: map[string]*Link{}, byPath: map[string]*Link{}}
	add := func(l *Link) {
		if !l.Spec.Public() && l.UID != "" && len(s.LinkKey) >= linktoken.MinKeyLength {
			l.Token = linktoken.Token(s.LinkKey, l.Kind, l.UID, l.Spec.Rotation)
			idx.byToken[l.Token] = l
		}
		if l.Spec.Public() {
			ns := l.Namespace
			if !l.Namespaced() {
				ns = clusterNamespace
			}
			idx.byPath[ns+"/"+l.Name] = l
		}
		idx.all = append(idx.all, l)
	}
	for _, l := range s.Store.ClusterDashboardLinks() {
		add(&Link{Kind: v1alpha1.KindClusterDashboardLink, Name: l.Name, UID: string(l.UID), Generation: l.Generation, Spec: l.Spec, Status: l.Status})
	}
	for _, l := range s.Store.DashboardLinks() {
		add(&Link{Kind: v1alpha1.KindDashboardLink, Namespace: l.Namespace, Name: l.Name, UID: string(l.UID), Generation: l.Generation, Spec: l.Spec, Status: l.Status})
	}
	s.linkCache.cur = idx
	return idx
}

// lookupToken finds the unlisted link with this token.
func (idx *linkIndex) lookupToken(token string) *Link {
	if !linktoken.Valid(token) {
		return nil
	}
	l, ok := idx.byToken[token]
	if !ok || subtle.ConstantTimeCompare([]byte(l.Token), []byte(token)) != 1 {
		return nil
	}
	return l
}

// linkError is a link that resolves but cannot be shown.
type linkError struct {
	status int
	kind   string
	msg    string
}

// linkView applies a link to its dashboard: the boundary, pinned variables
// and display overrides. The returned dashboard is a copy.
func (s *Server) linkView(ctx context.Context, l *Link) (*access, *linkError) {
	if err := l.Spec.Validate(l.Namespaced()); err != nil {
		return nil, &linkError{http.StatusUnprocessableEntity, frame.ErrConfig, fmt.Sprintf("%s %s is invalid: %v", l.Kind, l.Name, err)}
	}
	orig, ok := s.Store.Dashboard(l.Spec.DashboardRef.Name)
	if !ok {
		return nil, &linkError{http.StatusNotFound, "notfound", "Dashboard not found."}
	}
	if l.Namespaced() && !orig.Spec.Sharing.Namespaced {
		return nil, &linkError{http.StatusForbidden, frame.ErrForbidden, "Not shareable: this dashboard cannot be published from a namespace."}
	}
	d := *orig
	d.Spec.Variables = slices.Clone(orig.Spec.Variables)
	if l.Spec.Time.Range != "" {
		d.Spec.Time.Range = l.Spec.Time.Range
	}
	if l.Spec.Time.UpdateInterval != "" {
		d.Spec.Time.UpdateInterval = l.Spec.Time.UpdateInterval
	}
	if l.Spec.Scroll != nil {
		d.Spec.Scroll = l.Spec.Scroll
	}
	scope := l.Scope()
	nsLabel := s.namespaceLabel(ctx, &d)
	pins := map[string][]string{}
	for label, values := range l.Spec.Vars {
		pins[label] = values
	}
	if !scope.All && len(scope.Namespaces) == 1 {
		if _, set := pins[nsLabel]; !set {
			pins[nsLabel] = scope.Namespaces
		}
	}
	pinned := map[string]bool{}
	for i := range d.Spec.Variables {
		v := &d.Spec.Variables[i]
		values, ok := pins[v.Label]
		if !ok && v.Label == nsLabel && !scope.All {
			// The picker offers only namespaces inside the boundary.
			v.Values = scope.Namespaces
			continue
		}
		if !ok {
			continue
		}
		if len(values) > 1 && !v.Multi {
			return nil, &linkError{http.StatusUnprocessableEntity, frame.ErrConfig, fmt.Sprintf("Variable %s takes one value.", v.Label)}
		}
		if v.Label == nsLabel && !scope.All {
			for _, val := range values {
				if !slices.Contains(scope.Namespaces, val) {
					return nil, &linkError{http.StatusUnprocessableEntity, frame.ErrConfig, fmt.Sprintf("Pinned %s %q is outside this link's scope.", nsLabel, val)}
				}
			}
		}
		v.Values, v.Default, v.Required = values, values, false
		pinned[v.Label] = true
	}
	for label := range l.Spec.Vars {
		if !pinned[label] {
			return nil, &linkError{http.StatusUnprocessableEntity, frame.ErrConfig, fmt.Sprintf("Pinned variable %q is not declared by the dashboard.", label)}
		}
	}
	return &access{
		d:      &d,
		viewer: Viewer{Identity: &auth.Identity{Name: l.Kind + " " + l.Name, ReadAll: true}, Scope: scope},
		base:   l.Path(),
		public: true,
		link:   l,
		pinned: pinned,
	}, nil
}

// namespaceLabel is the namespace label of a dashboard's Prometheus.
func (s *Server) namespaceLabel(ctx context.Context, d *v1alpha1.ClusterDashboard) string {
	if ref, err := s.promRef(nil, v1alpha1.SourceReference(d.Spec.PrometheusRef, d.Spec.DataSourceRef)); err == nil {
		if src, err := s.Registry.Source(ctx, ref); err == nil {
			if cat, err := src.Catalog(ctx); err == nil && cat.NamespaceLabel != "" {
				return cat.NamespaceLabel
			}
		}
	}
	return "namespace"
}

// listLinks lists the links the caller may get, optionally for one
// dashboard, with their URLs. Reading a link is publishing it, so only
// link administrators see them.
func (s *Server) listLinks(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identify(w, r)
	if !ok {
		return
	}
	dashboard := r.URL.Query().Get("dashboard")
	type item struct {
		Kind      string              `json:"kind"`
		Namespace string              `json:"namespace,omitempty"`
		Name      string              `json:"name"`
		Dashboard string              `json:"dashboard"`
		Access    string              `json:"access"`
		Path      string              `json:"path,omitempty"`
		Scope     map[string]any      `json:"scope"`
		Pinned    map[string][]string `json:"vars,omitempty"`
		Error     string              `json:"error,omitempty"`
	}
	out := []item{}
	for _, l := range s.links().all {
		if dashboard != "" && l.Spec.DashboardRef.Name != dashboard {
			continue
		}
		attrs := authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterDashboardLinks, Name: l.Name, Verb: "get"}
		if l.Namespaced() {
			attrs.Resource, attrs.Namespace = v1alpha1.ResourceDashboardLinks, l.Namespace
		}
		allowed, err := s.Authz.Allowed(r.Context(), id, attrs)
		if err != nil {
			s.authorizeErr(w, err)
			return
		}
		if !allowed {
			continue
		}
		mode := l.Spec.Access.Mode
		if mode == "" {
			mode = "unlisted"
		}
		it := item{Kind: l.Kind, Namespace: l.Namespace, Name: l.Name, Dashboard: l.Spec.DashboardRef.Name, Access: mode, Path: l.Path(), Pinned: l.Spec.Vars}
		scope := l.Scope()
		if scope.All {
			it.Scope = map[string]any{"all": true}
		} else {
			it.Scope = map[string]any{"namespaces": scope.Namespaces}
		}
		if _, le := s.linkView(r.Context(), l); le != nil {
			it.Error = le.msg
		} else if it.Path == "" {
			it.Error = "No URL: the link has no UID or Anafarg has no link key."
		}
		out = append(out, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": out}, "private, no-store")
}

func logLinkError(l *Link, le *linkError) {
	slog.Info("dashboard link unavailable", "kind", l.Kind, "namespace", l.Namespace, "name", l.Name, "reason", le.msg)
}
