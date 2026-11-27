package server

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// legacyPage is a script-free page for very old browsers: one dashboard PNG
// and a timed reload. ?stream=mjpeg uses a continuous MJPEG image instead,
// which Firefox 3.5 displays natively.
func (s *Server) legacyPage(w http.ResponseWriter, r *http.Request, a *access) {
	q := r.URL.Query()
	width := int(floatParam(r, "width", 1024, 320, 3840))
	refresh := 30
	if d, err := time.ParseDuration(a.d.Spec.Time.UpdateInterval); err == nil && d >= 5*time.Second {
		refresh = int(d.Seconds())
	}
	pass := url.Values{}
	for k, vs := range q {
		if k == "range" || k == "theme" || len(k) > 4 && k[:4] == "var-" {
			pass[k] = vs
		}
	}
	pass.Set("width", strconv.Itoa(width))
	title := a.d.Spec.Title
	if title == "" {
		title = a.d.Name
	}
	img := a.base + "/dashboard.png?" + pass.Encode()
	meta := fmt.Sprintf(`<meta http-equiv="refresh" content="%d">`, refresh)
	if q.Get("stream") == "mjpeg" {
		img = a.base + "/stream.mjpeg?" + pass.Encode()
		meta = ""
	}
	bg := "#f4f5f7"
	if q.Get("theme") == "dark" {
		bg = "#0f1115"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN">
<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8">%s
<meta name="referrer" content="no-referrer"><title>%s</title></head>
<body style="margin:0;background:%s"><img src="%s" width="%d" alt="%s" style="display:block;border:0"></body></html>`,
		meta, html.EscapeString(title), bg, html.EscapeString(img), width, html.EscapeString(title))
}
