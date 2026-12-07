package frame

import (
	"net/url"
	"strings"
)

// ExporterURL accepts HTTP(S) endpoints only. Bare Prometheus instances use
// HTTP unless a discovered scrape URL supplies their scheme and metrics path.
func ExporterURL(instance string) string {
	if instance == "" || strings.TrimSpace(instance) != instance || strings.ContainsAny(instance, "\r\n\t ") {
		return ""
	}
	if !strings.Contains(instance, "://") {
		instance = "http://" + instance
	}
	u, err := url.Parse(instance)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return u.String()
}
