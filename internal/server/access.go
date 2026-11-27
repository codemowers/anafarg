package server

import (
	"errors"
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/frame"
	"html"
	"log/slog"
	"net/http"
	"strings"
)

// access is a resolved, authorized dashboard view.
type access struct {
	d      *v1alpha1.ClusterDashboard
	viewer Viewer
	// base is the URL prefix of this view's routes.
	base   string
	public bool
	// link is the dashboard link of a display view.
	link *Link
	// pinned variables are fixed by the link and hidden.
	pinned map[string]bool
}

func (s *Server) identify(w http.ResponseWriter, r *http.Request) (*auth.Identity, bool) {
	id, err := s.Auth.Identify(r)
	if errors.Is(err, auth.ErrUnauthenticated) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "Sign in to view this.")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthenticated", err.Error())
		return nil, false
	}
	return id, true
}

func (s *Server) authorizeErr(w http.ResponseWriter, err error) {
	slog.Warn("authorization unavailable", "error", err)
	writeError(w, http.StatusServiceUnavailable, frame.ErrUnavailable, "Authorization is unavailable; try again shortly.")
}

func (s *Server) authenticated(h func(http.ResponseWriter, *http.Request, *access)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.identify(w, r)
		if !ok {
			return
		}
		name := r.PathValue("name")
		allowed, err := s.Authz.Allowed(r.Context(), id, authz.Attributes{Group: v1alpha1.Group, Resource: v1alpha1.ResourceClusterDashboards, Name: name, Verb: "get"})
		if err != nil {
			s.authorizeErr(w, err)
			return
		}
		d, exists := s.Store.Dashboard(name)
		if !allowed {
			writeError(w, http.StatusForbidden, frame.ErrForbidden, fmt.Sprintf("You may not get ClusterDashboard %q.", name))
			return
		}
		if !exists {
			writeError(w, http.StatusNotFound, "notfound", fmt.Sprintf("ClusterDashboard %q does not exist.", name))
			return
		}
		v, err := s.viewerFor(r.Context(), id)
		if err != nil {
			s.authorizeErr(w, err)
			return
		}
		h(w, r, &access{d: d, viewer: v, base: "/api/v1/dashboards/" + name})
	}
}

// resolveDisplay resolves a public or unlisted link route.
func (s *Server) resolveDisplay(r *http.Request) (*access, int, string) {
	idx := s.links()
	var l *Link
	if token := r.PathValue("token"); token != "" {
		l = idx.lookupToken(token)
	} else {
		l = idx.byPath[r.PathValue("ns")+"/"+r.PathValue("name")]
	}
	if l == nil {
		return nil, http.StatusNotFound, "Display link revoked: it does not exist or was rotated."
	}
	a, le := s.linkView(r.Context(), l)
	if le != nil {
		logLinkError(l, le)
		return nil, le.status, le.msg
	}
	return a, 0, ""
}

func (s *Server) display(h func(http.ResponseWriter, *http.Request, *access)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, status, msg := s.resolveDisplay(r)
		if a == nil {
			if strings.HasSuffix(r.URL.Path, "/") || strings.HasSuffix(r.URL.Path, "/legacy") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(status)
				fmt.Fprintf(w, "<!DOCTYPE html><title>Anafarg</title><p>%s</p>", html.EscapeString(msg))
				return
			}
			writeError(w, status, "notfound", msg)
			return
		}
		h(w, r, a)
	}
}
