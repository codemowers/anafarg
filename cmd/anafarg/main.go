// Command anafarg serves declarative Prometheus dashboards.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/codemowers/anafarg/internal/auth"
	"github.com/codemowers/anafarg/internal/authz"
	"github.com/codemowers/anafarg/internal/catalog"
	"github.com/codemowers/anafarg/internal/engine"
	"github.com/codemowers/anafarg/internal/kube"
	"github.com/codemowers/anafarg/internal/linktoken"
	"github.com/codemowers/anafarg/internal/server"
	"github.com/codemowers/anafarg/internal/store"
	"github.com/codemowers/anafarg/ui"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	_ "time/tzdata" // TIMEZONE works in a scratch image
)

var revision = "development"

func env(name, def string) string {
	if v, ok := os.LookupEnv(name); ok && v != "" {
		return v
	}
	return def
}

func list(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func parseRef(s string) (v1alpha1.ObjectRef, error) {
	ns, name, ok := strings.Cut(s, "/")
	if !ok || ns == "" || name == "" {
		return v1alpha1.ObjectRef{}, fmt.Errorf("expected namespace/name, got %q", s)
	}
	return v1alpha1.ObjectRef{Namespace: ns, Name: name}, nil
}

func main() {
	if err := run(); err != nil {
		slog.Error("anafarg failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	listen := flag.String("listen", env("LISTEN", ":8787"), "main listener")
	resources := flag.String("resources", env("RESOURCES_DIR", ""), "comma-separated directories of Anafarg resource YAML used instead of Kubernetes")
	kubeconfig := flag.String("kubeconfig", env("KUBECONFIG", ""), "kubeconfig path (default: in-cluster)")
	kubeContext := flag.String("context", env("KUBE_CONTEXT", ""), "kubeconfig context")
	noKube := flag.Bool("no-kube", env("KUBERNETES_ENABLED", "true") == "false", "run without Kubernetes (anonymous or oidc mode with -resources)")
	prometheus := flag.String("prometheus", env("PROMETHEUS_URLS", ""), "namespace/name=url overrides, comma separated")
	promExternal := flag.String("prometheus-external-url", env("PROMETHEUS_EXTERNAL_URL", ""), "browser-facing Prometheus URL for external links")
	defaultProm := flag.String("default-prometheus", env("DEFAULT_PROMETHEUS", "monitoring/prometheus"), "Prometheus used when a resource sets no prometheusRef")
	authMode := flag.String("auth-mode", env("AUTH_MODE", auth.ModeRBAC), "rbac, oidc or anonymous")
	publicURL := flag.String("public-url", env("PUBLIC_URL", ""), "browser-facing URL written to link status (default: OIDC_CLIENT_URI)")
	linkKeyFile := flag.String("link-key-file", env("LINK_KEY_FILE", ""), "file holding the key that derives unlisted dashboard link tokens (at least 32 bytes); without it only public links work")
	flag.Parse()
	if *promExternal != "" {
		u, err := url.Parse(*promExternal)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("PROMETHEUS_EXTERNAL_URL must be an absolute HTTP(S) base URL without credentials, query or fragment")
		}
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	issuer := env("OIDC_IDP_URI", env("OIDC_ISSUER_URL", ""))
	clientURI := strings.TrimRight(env("OIDC_CLIENT_URI", ""), "/")
	redirect := env("OIDC_REDIRECT_URI", "")
	if redirect == "" && clientURI != "" {
		redirect = clientURI + "/auth/callback"
	}
	mapping := auth.Mapping{
		UsernameClaim: env("KUBERNETES_USERNAME_CLAIM", "sub"),
		GroupsClaim:   env("KUBERNETES_GROUPS_CLAIM", "groups"),
		GroupsPrefix:  env("KUBERNETES_GROUPS_PREFIX", ""),
	}
	// kube-apiserver's default: <issuer># unless the claim is email; "-"
	// disables the prefix.
	switch prefix := env("KUBERNETES_USERNAME_PREFIX", ""); {
	case prefix == "-":
	case prefix != "":
		mapping.UsernamePrefix = prefix
	case mapping.UsernameClaim != "email":
		mapping.UsernamePrefix = issuer + "#"
	}
	authenticator, err := auth.New(ctx, auth.Config{
		Mode: *authMode, Issuer: issuer,
		ClientID: env("OIDC_CLIENT_ID", ""), ClientSecret: env("OIDC_CLIENT_SECRET", ""),
		RedirectURI: redirect, Scopes: strings.Fields(strings.ReplaceAll(env("OIDC_AVAILABLE_SCOPES", "openid profile email groups"), ",", " ")),
		Audience: env("ANAFARG_AUDIENCE", clientURI), AllowedClientIDs: list(env("ALLOWED_CLIENT_IDS", "")),
		SessionSecret: env("SESSION_KEY", ""), Mapping: mapping,
	})
	if err != nil {
		return err
	}

	var clients *kube.Clients
	if !*noKube {
		clients, err = kube.Connect(*kubeconfig, *kubeContext)
		if err != nil {
			if *authMode == auth.ModeRBAC {
				return fmt.Errorf("rbac mode needs Kubernetes: %w", err)
			}
			slog.Warn("running without Kubernetes", "error", err)
			clients = nil
		}
	}
	if clients == nil && *authMode == auth.ModeRBAC {
		return errors.New("rbac mode needs Kubernetes access")
	}

	static := catalog.StaticResolver{}
	for _, pair := range list(*prometheus) {
		ref, u, ok := strings.Cut(pair, "=")
		if !ok {
			return fmt.Errorf("PROMETHEUS_URLS entries are namespace/name=url, got %q", pair)
		}
		if _, err := parseRef(ref); err != nil {
			return err
		}
		static[ref] = u
	}
	resolvers := catalog.ChainResolver{static}
	var tenancy catalog.Tenancy
	var core kubernetes.Interface
	if clients != nil {
		resolvers = append(resolvers, &kube.PrometheusResolver{Clients: clients})
		tenancy = &kube.PrometheusResolver{Clients: clients}
		core = clients.Core
	}

	var st store.Store
	ready := func() bool { return true }
	if *resources != "" {
		fs, err := store.NewFileStore(list(*resources)...)
		if err != nil {
			return err
		}
		for _, e := range fs.Errors() {
			slog.Warn("resource", "error", e)
		}
		go func() {
			t := time.NewTicker(2 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if err := fs.Reload(); err != nil {
						slog.Warn("reloading resources failed", "error", err)
					}
				}
			}
		}()
		st = fs
	} else {
		if clients == nil {
			return errors.New("without Kubernetes, -resources is required")
		}
		ks := store.NewKubeStore(ctx, clients.Dynamic)
		ready = ks.HasSynced
		st = ks
	}

	var dataSources catalog.DataSources
	if ds, ok := st.(catalog.DataSources); ok {
		dataSources = ds
	}
	var secretReader catalog.SecretReader
	if clients != nil {
		secretReader = func(ctx context.Context, ref v1alpha1.SecretRef) (string, error) {
			secret, err := clients.Core.CoreV1().Secrets(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
			if err != nil {
				return "", err
			}
			v := secret.Data[ref.Key]
			if len(v) == 0 {
				return "", fmt.Errorf("catalog credential key is empty")
			}
			return string(v), nil
		}
	}
	maxSeries, _ := strconv.Atoi(env("MAX_SERIES", "2000"))
	maxPoints, _ := strconv.Atoi(env("MAX_POINTS", "11000"))
	maxRange, err := server.ParseRange(env("MAX_RANGE", "90d"))
	if err != nil {
		return fmt.Errorf("MAX_RANGE: %w", err)
	}
	eng := engine.New(engine.Limits{MaxSeries: maxSeries, MaxPoints: maxPoints})
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				eng.Sweep(15 * time.Minute)
			}
		}
	}()

	loc := time.Local
	if tz := env("TIMEZONE", ""); tz != "" {
		if loc, err = time.LoadLocation(tz); err != nil {
			return fmt.Errorf("TIMEZONE: %w", err)
		}
	}
	var def *v1alpha1.ObjectRef
	if *defaultProm != "" {
		ref, err := parseRef(*defaultProm)
		if err != nil {
			return err
		}
		def = &ref
	}
	var linkKey []byte
	if *linkKeyFile != "" {
		if linkKey, err = os.ReadFile(*linkKeyFile); err != nil {
			return fmt.Errorf("link key: %w", err)
		}
		linkKey = bytes.TrimSpace(linkKey)
		if len(linkKey) < linktoken.MinKeyLength {
			return fmt.Errorf("link key %s is shorter than %d bytes", *linkKeyFile, linktoken.MinKeyLength)
		}
	} else {
		slog.Warn("no link key: unlisted dashboard links are disabled")
	}
	srv := &server.Server{
		LinkKey:               linkKey,
		PublicURL:             firstNonEmpty(*publicURL, clientURI),
		MaxRange:              maxRange,
		Store:                 st,
		Registry:              &catalog.Registry{DataSources: dataSources, SecretReader: secretReader, Resolver: resolvers, Tenancy: tenancy, Timeout: 20 * time.Second},
		Engine:                eng,
		Auth:                  authenticator,
		Authz:                 authz.New(ctx, core),
		DefaultPrometheus:     def,
		PrometheusExternalURL: strings.TrimRight(*promExternal, "/"),
		AllowedOrigins:        list(env("ALLOWED_ORIGINS", "")),
		Loc:                   loc,
		UI:                    ui.Files,
		Ready:                 ready,
	}

	if w, ok := st.(server.LinkStatusWriter); ok {
		go srv.RunLinkStatus(ctx, w, time.Minute)
	}

	errs := make(chan error, 1)
	main := &http.Server{Addr: *listen, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() {
		slog.Info("listening", "addr", *listen, "auth", *authMode, "revision", revision)
		errs <- main.ListenAndServe()
	}()
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = main.Shutdown(shutdown)
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
