package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/compile"
	"github.com/codemowers/anafarg/internal/frame"
)

// LinkStatusWriter persists link status; the Kubernetes store implements it.
type LinkStatusWriter interface {
	WriteLinkStatus(ctx context.Context, namespace, name string, status v1alpha1.LinkStatus) error
}

// RunLinkStatus keeps link status current: on every resource change and
// periodically, since forbidden charts depend on discovered labels. Every
// replica may run it; unchanged status is never written.
func (s *Server) RunLinkStatus(ctx context.Context, w LinkStatusWriter, interval time.Duration) {
	s.init()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	var rev uint64
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if s.Ready != nil && !s.Ready() {
			continue
		}
		if r := s.Store.Revision(); r == rev && time.Since(last) < interval {
			continue
		}
		rev, last = s.Store.Revision(), time.Now()
		for _, l := range s.links().all {
			want := s.LinkStatus(ctx, l)
			if statusEqual(l.Status, want) {
				continue
			}
			if err := w.WriteLinkStatus(ctx, l.Namespace, l.Name, want); err != nil {
				slog.Warn("writing link status failed", "kind", l.Kind, "namespace", l.Namespace, "name", l.Name, "error", err)
				rev = 0 // retry on the next tick
			}
		}
	}
}

// LinkStatus computes a link's status: its URL, whether it resolves, and
// which charts cross its boundary.
func (s *Server) LinkStatus(ctx context.Context, l *Link) v1alpha1.LinkStatus {
	st := v1alpha1.LinkStatus{ObservedGeneration: l.Generation}
	if p := l.Path(); p != "" {
		st.URL = strings.TrimRight(s.PublicURL, "/") + p + "/"
	}
	ready := func(status, reason, msg string) {
		c := v1alpha1.Condition{Type: "Ready", Status: status, Reason: reason, Message: msg, ObservedGeneration: l.Generation, LastTransitionTime: time.Now().UTC().Format(time.RFC3339)}
		for _, old := range l.Status.Conditions {
			if old.Type == c.Type && old.Status == c.Status {
				c.LastTransitionTime = old.LastTransitionTime
			}
		}
		st.Conditions = []v1alpha1.Condition{c}
	}
	a, le := s.linkView(ctx, l)
	switch {
	case le != nil:
		reason := map[string]string{"notfound": "DashboardNotFound", frame.ErrForbidden: "NotShareable"}[le.kind]
		if reason == "" {
			reason = "Invalid"
		}
		ready("False", reason, le.msg)
		return st
	case st.URL == "":
		ready("False", "NoLinkKey", "Anafarg has no link key, or the link has no UID; unlisted links are disabled.")
		return st
	}
	shown, total, err := s.forbiddenCharts(ctx, a, &st)
	if err != nil {
		ready("Unknown", "DiscoveryFailed", err.Error())
		return st
	}
	st.Charts = fmt.Sprintf("%d/%d", shown, total)
	if len(st.Forbidden) > 0 {
		ready("True", "PartiallyForbidden", fmt.Sprintf("%d of %d charts render No access: they read series outside the link's boundary.", len(st.Forbidden), total))
	} else {
		ready("True", "Published", "")
	}
	return st
}

// forbiddenCharts compiles every chart under the link's scope without
// querying data, recording the charts that cross the boundary.
func (s *Server) forbiddenCharts(ctx context.Context, a *access, st *v1alpha1.LinkStatus) (int, int, error) {
	e := s.expand(ctx, a.d)
	type leaf struct {
		id string
		p  *Panel
	}
	var leaves []leaf
	for _, id := range e.Order {
		leaves = append(leaves, leaf{id, e.Panels[id]})
	}
	for _, r := range e.Repeats {
		for _, id := range r.Expanded.Order {
			leaves = append(leaves, leaf{id, r.Expanded.Panels[id]})
		}
	}
	shown := 0
	for _, lf := range leaves {
		if lf.p.Spec == nil || lf.p.Error != "" || a.viewer.Scope.All {
			shown++
			continue
		}
		src, err := s.Registry.Source(ctx, lf.p.Ref)
		if err != nil {
			return 0, 0, err
		}
		cat, err := src.Catalog(ctx)
		if err != nil {
			return 0, 0, fmt.Errorf("discovery failed: %w", err)
		}
		_, err = compile.Compile(&compile.Request{
			Spec: lf.p.Spec, Catalog: cat, Scope: a.viewer.Scope, Step: time.Minute,
			Labels: func(job, metric string) map[string]bool { return s.labelNames(ctx, src, job, metric) },
		})
		var ae *compile.AuthorizationError
		if errors.As(err, &ae) {
			st.Forbidden = append(st.Forbidden, v1alpha1.ForbiddenChart{ID: lf.id, Reason: ae.Msg})
			continue
		}
		shown++
	}
	return shown, len(leaves), nil
}

func statusEqual(a, b v1alpha1.LinkStatus) bool {
	return reflect.DeepEqual(a, b)
}
