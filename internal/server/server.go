package server

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/render"
	"github.com/codemowers/anafarg/internal/store"
	"github.com/codemowers/anafarg/internal/typeface"
	"golang.org/x/sync/singleflight"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Server struct {
	Store                 store.Store
	Registry              *catalog.Registry
	Engine                *engine.Engine
	Auth                  *auth.Authenticator
	Authz                 *authz.Authorizer
	DefaultPrometheus     *v1alpha1.ObjectRef
	PrometheusExternalURL string
	AllowedOrigins        []string
	MaxRange              time.Duration
	MaxStreams            int
	Loc                   *time.Location
	UI                    fs.FS
	Ready                 func() bool
	// LinkKey derives unlisted link tokens; without it only public links work.
	LinkKey []byte
	// PublicURL is Anafarg's browser-facing URL, used in link status.
	PublicURL string

	linkCache    linkCache
	last         lastGood
	labelsMu     sync.Mutex
	labels       map[string]labelEntry
	valuesMu     sync.Mutex
	values       map[string]valuesEntry
	valuesFlight singleflight.Group
	streams      chan struct{}
	once         sync.Once
}

func (s *Server) init() {
	s.once.Do(func() {
		if s.MaxStreams <= 0 {
			s.MaxStreams = 32
		}
		s.streams = make(chan struct{}, s.MaxStreams)
		if s.MaxRange <= 0 {
			s.MaxRange = 90 * 24 * time.Hour
		}
		if s.Loc == nil {
			s.Loc = time.Local
		}
	})
}

// Handler serves the full application.
func (s *Server) Handler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /readyz", s.readyz)
	mux.HandleFunc("GET /auth/login", s.Auth.Login)
	mux.HandleFunc("GET /auth/callback", s.Auth.Callback)
	mux.HandleFunc("POST /auth/logout", s.Auth.Logout)
	mux.HandleFunc("GET /api/v1/session", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.Auth.SessionInfo(r), "no-store")
	})
	mux.HandleFunc("GET /api/v1/dashboards", s.listDashboards)
	mux.HandleFunc("GET /api/v1/links", s.listLinks)
	mux.HandleFunc("GET /api/v1/dashboards/{name}", s.authenticated(s.meta))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/meta", s.authenticated(s.meta))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/source", s.authenticated(func(w http.ResponseWriter, r *http.Request, a *access) {
		writeSource(w, v1alpha1.KindClusterDashboard, a.d.Name, a.d.Spec)
	}))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/variables/{label}", s.authenticated(s.variables))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/alerts", s.authenticated(s.alertRules))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/panels/{id}", s.authenticated(s.panel))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/panels/{id}/{file}", s.authenticated(s.panelFile))
	mux.HandleFunc("GET /api/v1/dashboards/{name}/{file}", s.authenticated(s.dashboardFile))
	mux.HandleFunc("GET /api/v1/charts/{name}", s.chart)
	mux.HandleFunc("GET /api/v1/charts", s.listCharts)
	mux.HandleFunc("GET /api/v1/charts/{name}/{file}", s.chart)
	mux.HandleFunc("GET /api/v1/prometheus", s.listPrometheus)
	mux.HandleFunc("GET /api/v1/prometheus/{namespace}/{name}/catalog", s.catalog)
	mux.HandleFunc("GET /api/v1/prometheus/{namespace}/{name}/explore", s.exploreChart)
	mux.HandleFunc("GET /api/v1/prometheus/{namespace}/{name}/explore/labels", s.exploreLabels)
	mux.HandleFunc("OPTIONS /api/v1/", s.preflight)
	s.displayRoutes(mux)
	mux.HandleFunc("GET /static/fonts/inter-4.1-regular.ttf", fontHandler(typeface.Regular))
	mux.HandleFunc("GET /static/fonts/inter-4.1-medium.ttf", fontHandler(typeface.Medium))
	mux.HandleFunc("GET /static/fonts/inter-4.1-semibold.ttf", fontHandler(typeface.Semibold))
	mux.HandleFunc("GET /static/fonts/jetbrains-mono-2.304-regular.ttf", fontHandler(typeface.Mono))
	mux.HandleFunc("GET /static/fonts/Inter-LICENSE.txt", licenseHandler(typeface.InterLicense))
	mux.HandleFunc("GET /static/fonts/JetBrainsMono-OFL.txt", licenseHandler(typeface.MonoLicense))
	mux.HandleFunc("GET /static/fonts/go-regular.ttf", fontHandler(typeface.Regular))
	mux.HandleFunc("GET /static/fonts/go-medium.ttf", fontHandler(typeface.Medium))
	mux.Handle("GET /static/", http.StripPrefix("/static/", s.static()))
	mux.HandleFunc("GET /embed/anafarg.js", s.embedScript)
	mux.HandleFunc("GET /embed/chart-schema.js", func(w http.ResponseWriter, r *http.Request) { s.javascript(w, r, "chart-schema.js", true) })
	mux.HandleFunc("GET /{$}", s.spa)
	mux.HandleFunc("GET /dashboards/{name}", s.spa)
	mux.HandleFunc("GET /charts/{name}", s.spa)
	mux.HandleFunc("GET /charts", s.spa)
	mux.HandleFunc("GET /links", s.spa)
	mux.HandleFunc("GET /explore", s.spa)
	return s.middleware(mux)
}

// DisplayHandler serves only public and unlisted display routes, for the
// separately exposed legacy listener.
func (s *Server) DisplayHandler() http.Handler {
	s.init()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })
	s.displayRoutes(mux)
	mux.HandleFunc("GET /static/fonts/inter-4.1-regular.ttf", fontHandler(typeface.Regular))
	mux.HandleFunc("GET /static/fonts/inter-4.1-medium.ttf", fontHandler(typeface.Medium))
	mux.HandleFunc("GET /static/fonts/inter-4.1-semibold.ttf", fontHandler(typeface.Semibold))
	mux.HandleFunc("GET /static/fonts/jetbrains-mono-2.304-regular.ttf", fontHandler(typeface.Mono))
	mux.HandleFunc("GET /static/fonts/Inter-LICENSE.txt", licenseHandler(typeface.InterLicense))
	mux.HandleFunc("GET /static/fonts/JetBrainsMono-OFL.txt", licenseHandler(typeface.MonoLicense))
	mux.HandleFunc("GET /static/fonts/go-regular.ttf", fontHandler(typeface.Regular))
	mux.HandleFunc("GET /static/fonts/go-medium.ttf", fontHandler(typeface.Medium))
	mux.Handle("GET /static/", http.StripPrefix("/static/", s.static()))
	return s.middleware(mux)
}

func (s *Server) displayRoutes(mux *http.ServeMux) {
	for _, prefix := range []string{"/public/{ns}/{name}", "/d/{token}"} {
		mux.HandleFunc("GET "+prefix+"/{$}", s.display(s.page))
		mux.HandleFunc("GET "+prefix+"/legacy", s.display(s.legacyPage))
		mux.HandleFunc("GET "+prefix+"/meta", s.display(s.meta))
		mux.HandleFunc("GET "+prefix+"/variables/{label}", s.display(s.variables))
		mux.HandleFunc("GET "+prefix+"/panels/{id}", s.display(s.panel))
		mux.HandleFunc("GET "+prefix+"/panels/{id}/{file}", s.display(s.panelFile))
		mux.HandleFunc("GET "+prefix+"/{file}", s.display(s.dashboardFile))
	}
	mux.HandleFunc("GET /public/{ns}/{name}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /d/{token}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /static/legacy.js", s.legacyScript)
}

func (s *Server) readyz(w http.ResponseWriter, r *http.Request) {
	if s.Ready != nil && !s.Ready() {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	w.Write([]byte("ok\n"))
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			if origin := r.Header.Get("Origin"); origin != "" && slices.Contains(s.AllowedOrigins, origin) {
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Credentials", "true")
				h.Add("Vary", "Origin")
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		if strings.HasSuffix(r.URL.Path, "/stream.mjpeg") {
			ctx = r.Context()
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !slices.Contains(s.AllowedOrigins, origin) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Access-Control-Allow-Credentials", "true")
	h.Set("Access-Control-Allow-Methods", "GET")
	h.Set("Access-Control-Allow-Headers", "Authorization")
	h.Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

type apiError struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any, cache string) {
	raw, err := json.Marshal(v)
	if err != nil {
		slog.Error("encoding API response", "error", err)
		status, cache = http.StatusInternalServerError, "no-store"
		raw = []byte(`{"error":{"kind":"encoding","message":"The server could not encode its response."}}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cache)
	w.WriteHeader(status)
	_, _ = w.Write(append(raw, '\n'))
}

func writeError(w http.ResponseWriter, status int, kind, msg string) {
	writeJSON(w, status, map[string]apiError{"error": {Kind: kind, Message: msg}}, "no-store")
}

func (a *access) cache() string {
	if a.public {
		return "no-store"
	}
	return "private, no-store"
}

// params reads range, an optional fixed end time, width and variables.
func (s *Server) params(r *http.Request, d *v1alpha1.ClusterDashboard, width float64) (evalParams, error) {
	q := r.URL.Query()
	p := evalParams{Width: width, Now: time.Now()}
	rng := q.Get("range")
	if rng == "" && d != nil {
		rng = d.Spec.Time.Range
	}
	if rng == "" {
		rng = "1h"
	}
	dur, err := ParseRange(rng)
	if err != nil {
		return p, err
	}
	minRange := 5 * time.Minute
	if end := q.Get("end"); end != "" {
		at, err := time.Parse(time.RFC3339Nano, end)
		if err != nil || at.IsZero() {
			return p, fmt.Errorf("end must be an RFC3339 timestamp")
		}
		p.Now = at
		p.Fixed = true
		minRange = 15 * time.Second
	}
	if dur < minRange || dur > s.MaxRange {
		return p, fmt.Errorf("range must be between %s and %s", humanRange(minRange), humanRange(s.MaxRange))
	}
	p.Range = dur
	raw := map[string][]string{}
	for k, vs := range q {
		if label, ok := strings.CutPrefix(k, "var-"); ok {
			raw[label] = vs
		}
	}
	if d != nil {
		p.Vars, err = ResolveVars(d, raw)
	} else {
		p.Vars, err = ChartVars(raw)
	}
	return p, err
}

// ParseRange accepts Go durations plus d and w suffixes.
func ParseRange(s string) (time.Duration, error) {
	for suffix, unit := range map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour} {
		if n, ok := strings.CutSuffix(s, suffix); ok {
			v, err := strconv.Atoi(n)
			if err != nil {
				return 0, fmt.Errorf("invalid range %q", s)
			}
			return time.Duration(v) * unit, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid range %q", s)
	}
	return d, nil
}

func floatParam(r *http.Request, name string, def, lo, hi float64) float64 {
	v, err := strconv.ParseFloat(r.URL.Query().Get(name), 64)
	if err != nil {
		return def
	}
	return max(lo, min(hi, v))
}

func (s *Server) options(r *http.Request) render.Options {
	loc := s.Loc
	if zone := r.URL.Query().Get("tz"); zone != "" {
		if selected, err := time.LoadLocation(zone); err == nil {
			loc = selected
		}
	}
	return render.Options{Theme: render.ThemeByName(r.URL.Query().Get("theme")), Loc: loc, Now: time.Now(), Aligned: r.URL.Query().Get("triage") == "true"}
}

var monitorResources = map[string]string{
	"serviceMonitor": "servicemonitors", "podMonitor": "podmonitors", "probe": "probes", "scrapeConfig": "scrapeconfigs",
}
