package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// discoveredLink is one dashboard link found through kubectl.
type discoveredLink struct {
	Context, Kind, Namespace, Name, Dashboard string
	URL, Charts, Ready, Message               string
}

// discoverLinks lists ClusterDashboardLinks and DashboardLinks in the given
// kubeconfig contexts (all when empty) through kubectl, so it uses the
// operator's own credentials and login plugins and the binary stays free of
// Kubernetes client libraries. Contexts sharing a cluster are tried in turn
// until one can list links, so each cluster is queried once. Unreachable
// clusters and clusters without Anafarg are reported in warnings.
func discoverLinks(ctx context.Context, kubectl string, contexts []string) ([]discoveredLink, []string, error) {
	groups, err := clusterContexts(ctx, kubectl, contexts)
	if err != nil {
		return nil, nil, err
	}
	var (
		mu       sync.Mutex
		links    []discoveredLink
		warnings []string
		wg       sync.WaitGroup
	)
	for _, group := range groups {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var errs []string
			for _, kc := range group {
				found, err := contextLinks(ctx, kubectl, kc)
				if err == nil || errors.Is(err, errNoLinks) {
					mu.Lock()
					links = append(links, found...)
					switch {
					case err != nil:
						warnings = append(warnings, kc+": "+err.Error())
					case len(found) == 0:
						warnings = append(warnings, kc+": no dashboard links")
					}
					mu.Unlock()
					return
				}
				errs = append(errs, kc+": "+err.Error())
			}
			mu.Lock()
			if len(errs) == 1 {
				warnings = append(warnings, errs[0])
			} else {
				warnings = append(warnings, fmt.Sprintf("%s and %d other contexts of the same cluster: %s", group[0], len(group)-1, strings.SplitN(errs[0], ": ", 2)[1]))
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	sort.Slice(links, func(i, j int) bool {
		a, b := links[i], links[j]
		return a.Context+"\x00"+a.Namespace+"\x00"+a.Name < b.Context+"\x00"+b.Namespace+"\x00"+b.Name
	})
	sort.Strings(warnings)
	return links, warnings, nil
}

// clusterContexts groups contexts by cluster server, in kubeconfig order
// with the current context first, so the likeliest working context of each
// cluster is tried first.
func clusterContexts(ctx context.Context, kubectl string, only []string) ([][]string, error) {
	out, err := exec.CommandContext(ctx, kubectl, "config", "view", "-o", "json").Output() // reads only the kubeconfig
	if err != nil {
		return nil, fmt.Errorf("reading kubeconfig: %w", err)
	}
	var cfg struct {
		CurrentContext string `json:"current-context"`
		Clusters       []struct {
			Name    string `json:"name"`
			Cluster struct {
				Server string `json:"server"`
			} `json:"cluster"`
		} `json:"clusters"`
		Contexts []struct {
			Name    string `json:"name"`
			Context struct {
				Cluster string `json:"cluster"`
			} `json:"context"`
		} `json:"contexts"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		return nil, fmt.Errorf("reading kubeconfig: %w", err)
	}
	server := map[string]string{}
	for _, c := range cfg.Clusters {
		server[c.Name] = c.Cluster.Server
	}
	wanted := map[string]bool{}
	for _, kc := range only {
		wanted[kc] = true
	}
	var order []string
	byServer := map[string][]string{}
	for _, c := range cfg.Contexts {
		if len(only) > 0 && !wanted[c.Name] {
			continue
		}
		delete(wanted, c.Name)
		key := server[c.Context.Cluster]
		if key == "" {
			key = "context:" + c.Name
		}
		if _, ok := byServer[key]; !ok {
			order = append(order, key)
		}
		if c.Name == cfg.CurrentContext {
			byServer[key] = append([]string{c.Name}, byServer[key]...)
		} else {
			byServer[key] = append(byServer[key], c.Name)
		}
	}
	for kc := range wanted {
		return nil, fmt.Errorf("kubeconfig has no context %q", kc)
	}
	var groups [][]string
	for _, key := range order {
		groups = append(groups, byServer[key])
	}
	return groups, nil
}

var errNoLinks = errors.New("no Anafarg link resources")

var noResource = regexp.MustCompile(`doesn't have a resource type|the server could not find the requested resource`)

func contextLinks(ctx context.Context, kubectl, kc string) ([]discoveredLink, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, kubectl, "--context", kc, "--request-timeout", "15s",
		"get", "clusterdashboardlinks.anafarg.codemowers.io,dashboardlinks.anafarg.codemowers.io", "--all-namespaces", "-o", "json")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	// Login plugins may wait for a browser and outlive kubectl while holding
	// its output open: run the command in its own process group, kill the
	// group on timeout and stop waiting for the pipes shortly after.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, errors.New("timed out (an interactive login may be needed; run kubectl against this context first)")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if noResource.MatchString(msg) {
			return nil, errNoLinks
		}
		if msg == "" {
			msg = err.Error()
		}
		// klog lines precede kubectl's own error, which comes last.
		if i := strings.LastIndexByte(msg, '\n'); i >= 0 {
			msg = msg[i+1:]
		}
		return nil, errors.New(msg)
	}
	return parseLinks(kc, out)
}

func parseLinks(kc string, data []byte) ([]discoveredLink, error) {
	var list struct {
		Items []struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Spec struct {
				DashboardRef struct {
					Name string `json:"name"`
				} `json:"dashboardRef"`
			} `json:"spec"`
			Status struct {
				URL        string `json:"url"`
				Charts     string `json:"charts"`
				Conditions []struct {
					Type, Status, Message string
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("decoding links: %w", err)
	}
	var out []discoveredLink
	for _, it := range list.Items {
		l := discoveredLink{Context: kc, Kind: it.Kind, Namespace: it.Metadata.Namespace, Name: it.Metadata.Name,
			Dashboard: it.Spec.DashboardRef.Name, URL: it.Status.URL, Charts: it.Status.Charts}
		for _, c := range it.Status.Conditions {
			if c.Type == "Ready" {
				l.Ready, l.Message = c.Status, c.Message
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// usable reports whether a link can be shown: it has an absolute URL and is
// not known to be broken.
func (l discoveredLink) usable() bool {
	return (strings.HasPrefix(l.URL, "https://") || strings.HasPrefix(l.URL, "http://")) && l.Ready != "False"
}

// reproducible returns the command line that shows the same dashboards
// without kubectl: the original arguments minus the discovery flags, plus
// one -url per link.
func reproducible(argv0 string, args []string, urls []string) string {
	drop := map[string]bool{"discover": false, "contexts": true, "kubectl": true} // name -> takes a value
	var kept []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			kept = append(kept, args[i:]...)
			break
		}
		name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if takesValue, ok := drop[name]; ok && strings.HasPrefix(a, "-") {
			if takesValue && !hasValue {
				i++
			}
			continue
		}
		kept = append(kept, a)
	}
	parts := []string{shellQuote(argv0)}
	for i := 0; i < len(kept); i++ {
		part := shellQuote(kept[i])
		name, _, hasValue := strings.Cut(strings.TrimLeft(kept[i], "-"), "=")
		if strings.HasPrefix(kept[i], "-") && !hasValue && takesValue(name) && i+1 < len(kept) {
			i++
			part += " " + shellQuote(kept[i])
		}
		parts = append(parts, part)
	}
	for _, u := range urls {
		parts = append(parts, "-url "+shellQuote(u))
	}
	return strings.Join(parts, " \\\n  ")
}

// takesValue reports whether a flag of this program consumes the next
// argument.
func takesValue(name string) bool {
	f := flag.Lookup(name)
	if f == nil {
		return false
	}
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return !ok || !b.IsBoolFlag()
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// printDiscovery writes the found links as comments followed by the
// reproducible command, and returns the usable URLs.
func printDiscovery(w io.Writer, argv0 string, args []string, links []discoveredLink, warnings []string) []string {
	var urls []string
	seen := map[string]bool{}
	for _, l := range links {
		name := l.Name
		if l.Namespace != "" {
			name = l.Namespace + "/" + l.Name
		}
		switch {
		case !l.usable():
			reason := l.Message
			if reason == "" {
				reason = "no URL in status yet"
			}
			fmt.Fprintf(w, "# skipped %s %s %s: %s\n", l.Context, l.Kind, name, reason)
		case !seen[l.URL]:
			seen[l.URL] = true
			urls = append(urls, l.URL)
			charts := ""
			if l.Charts != "" {
				charts = " (" + l.Charts + " charts)"
			}
			fmt.Fprintf(w, "# %s %s %s -> %s%s\n", l.Context, l.Kind, name, l.Dashboard, charts)
		}
	}
	for _, warning := range warnings {
		fmt.Fprintf(w, "# %s\n", warning)
	}
	if len(urls) > 0 {
		fmt.Fprintln(w, reproducible(argv0, args, urls))
	}
	return urls
}
