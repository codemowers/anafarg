// Command anafarg-fb shows an Anafarg dashboard on a Linux framebuffer or
// in a Wayland window (fullscreen by default), without cgo.
//
// It pulls dashboard frames from a public or unlisted display URL, renders
// them locally with the same renderer as the server, and writes pixels to
// /dev/fbN. When Anafarg is unreachable it keeps the last view, freezes the
// time axis and marks the screen offline; the last data is also cached on
// disk so a reboot without network still shows the previous view, marked
// stale.
//
// Several -url values rotate, each shown for -cycle with a progress bar at
// the bottom counting down to the next one. A dashboard taller than the
// screen is split into pages, which rotate the same way. Links may be display URLs or,
// on an anonymous installation, ordinary dashboard links whose ?var-…
// parameters bind that dashboard's variables.
//
//	anafarg-fb -url https://anafarg.example/d/<token>/ -var node=worker-1
//	anafarg-fb -url https://anafarg.example/public/-/lab-status/ -png out.png
//	anafarg-fb -url https://anafarg.example/public/-/lab-status/ -list-vars
//	anafarg-fb -url 'https://anafarg.example/dashboards/cluster-resources' \
//	  -url 'https://anafarg.example/dashboards/namespace-resources?var-namespace=monitoring'

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/codemowers/anafarg/internal/render"
	"image/color"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

type config struct {
	urls      []string
	vars      multiFlag
	rng       string
	theme     string
	interval  time.Duration
	cycle     time.Duration
	fps       float64
	screens   string
	listen    string
	size      string
	streamFPS float64
	device    string
	format    string
	output    string
	windowed  bool
	keepAwake bool
	scale     float64
	width     int
	height    int
	png       string
	page      int
	cacheDir  string
	client    *http.Client
}

func main() {
	var c config
	var urls multiFlag
	flag.Var(&urls, "url", "dashboard to show: a public (/public/NAMESPACE/NAME/) or unlisted (/d/TOKEN/) dashboard link, or a /dashboards/NAME?var-label=value link on an anonymous installation; repeat to rotate")
	flag.Var(&c.vars, "var", "dashboard variable label=value for every -url; repeatable")
	flag.StringVar(&c.rng, "range", "", "time range such as 1h or 7d (default: the dashboard's)")
	flag.StringVar(&c.theme, "theme", "dark", "light or dark")
	flag.DurationVar(&c.interval, "interval", time.Minute, "how often data is fetched; with -slide charts still move smoothly in between")
	flag.DurationVar(&c.cycle, "cycle", 30*time.Second, "how long each view (a dashboard, or one page of a dashboard taller than the screen) is shown when there are more views than screens; slots align to the clock so screens and machines switch together")
	flag.Float64Var(&c.fps, "slide", 0, "slide charts to the left continuously between refreshes, redrawing this many times per second (e.g. 2); 0 moves them only on refresh")
	flag.StringVar(&c.output, "output", "auto", "auto (Wayland when WAYLAND_DISPLAY is set, else framebuffer; none with only -listen), wayland, fbdev or none")
	flag.StringVar(&c.screens, "screens", "all", "Wayland monitors to fill: all, or connector names such as DP-1,HDMI-A-1 (see -list-screens)")
	listScreens := flag.Bool("list-screens", false, "print the connected Wayland monitors, then exit")
	flag.StringVar(&c.listen, "listen", "", "serve wall screens over HTTP at this address, e.g. :8792: open http://HOST:8792/ in a browser (MJPEG, or PNG refresh in Internet Explorer), or http://HOST:8792/screen.mkv in VLC")
	flag.StringVar(&c.size, "size", "1280x720", "default size of a network screen; clients ask for ?size=WIDTHxHEIGHT (the browser page sends its window size)")
	flag.DurationVar(&streamKeepalive, "stream-keepalive", time.Second, "repeat the last frame to network streams this often")
	flag.Float64Var(&c.streamFPS, "stream-fps", 2, "most frames per second sent to a network stream")
	flag.Float64Var(&c.scale, "scale", 0, "device pixels per layout pixel; 0 derives it from the display's DPI (about DPI/45, at least 2)")
	flag.BoolVar(&c.keepAwake, "keep-awake", true, "keep local screens on: block the screensaver and screen blanking while showing dashboards (Wayland idle-inhibit, else gnome-session-inhibit; console blanking on a framebuffer). A helper with only network screens (-output none) is a proxy and never blocks it")
	flag.BoolVar(&c.windowed, "windowed", false, "Wayland: start in a window instead of fullscreen (drag to move; F or double click toggles fullscreen; Left/Right switch dashboards; 1-9 pick the time range from 15m to 90d; Esc quits)")
	flag.StringVar(&c.device, "fb", "/dev/fb0", "framebuffer device")
	flag.StringVar(&c.format, "pixel-format", "auto", "auto, bgra, rgba or rgb565")
	flag.IntVar(&c.width, "width", 0, "framebuffer/PNG width in pixels; initial window width under Wayland")
	flag.IntVar(&c.height, "height", 0, "framebuffer/PNG height in pixels; initial window height under Wayland")
	flag.StringVar(&c.png, "png", "", "render once to this PNG file instead of the framebuffer")
	flag.IntVar(&c.page, "page", 1, "with -png and -height: the page of a dashboard taller than the image")
	listVars := flag.Bool("list-vars", false, "print the dashboard's variables and their values, then exit")
	insecure := flag.Bool("insecure-skip-verify", false, "do not verify the server certificate (lab use only)")
	discover := flag.Bool("discover", false, "find ClusterDashboardLinks and DashboardLinks with kubectl in every kubeconfig context (or -contexts), print a command that shows them without kubectl, then show them")
	contexts := flag.String("contexts", "", "with -discover: comma-separated kubeconfig contexts (default: all)")
	kubectl := flag.String("kubectl", "kubectl", "with -discover: kubectl binary")
	cache, _ := os.UserCacheDir()
	flag.StringVar(&c.cacheDir, "cache-dir", filepath.Join(cache, "anafarg-fb"), "where the last data is kept")
	flag.Parse()
	c.urls = urls
	if *listScreens {
		if err := listMonitors(); err != nil {
			slog.Error("anafarg-fb", "error", err)
			os.Exit(1)
		}
		return
	}
	if *discover {
		var only []string
		for _, kc := range strings.Split(*contexts, ",") {
			if kc = strings.TrimSpace(kc); kc != "" {
				only = append(only, kc)
			}
		}
		links, warnings, err := discoverLinks(context.Background(), *kubectl, only)
		if err != nil {
			slog.Error("anafarg-fb", "error", err)
			os.Exit(1)
		}
		found := printDiscovery(os.Stdout, os.Args[0], os.Args[1:], links, warnings)
		if len(found) == 0 && len(c.urls) == 0 {
			fmt.Fprintln(os.Stderr, "anafarg-fb: no usable dashboard links found")
			os.Exit(1)
		}
		c.urls = append(c.urls, found...)
	}
	if len(c.urls) == 0 {
		fmt.Fprintln(os.Stderr, "anafarg-fb: -url is required")
		flag.Usage()
		os.Exit(2)
	}
	c.client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: *insecure}, //nolint:gosec // explicit lab flag
		Proxy:           http.ProxyFromEnvironment,
	}}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	switch {
	case *listVars:
		err = c.listVariables(ctx)
	case c.png != "":
		err = c.renderPNG(ctx)
	default:
		err = c.run(ctx)
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("anafarg-fb", "error", err)
		os.Exit(1)
	}
}

// base normalizes a dashboard link to the route prefix the dashboard API
// lives under, without a trailing slash, and returns the variables and
// range in its query.
func base(raw string) (string, url.Values, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", nil, fmt.Errorf("invalid URL %q", raw)
	}
	p := strings.TrimSuffix(u.Path, "/")
	switch {
	case strings.HasPrefix(p, "/public/"), strings.HasPrefix(p, "/d/"), strings.HasPrefix(p, "/api/v1/dashboards/"):
	case strings.HasPrefix(p, "/dashboards/"):
		// The browser link; the same dashboard's API, which needs no
		// credentials on an anonymous installation.
		p = "/api/v1" + p
	default:
		return "", nil, fmt.Errorf("%q is not a /public/NAMESPACE/NAME/, /d/TOKEN/ or /dashboards/NAME link", raw)
	}
	q := url.Values{}
	for k, v := range u.Query() {
		if strings.HasPrefix(k, "var-") || k == "range" {
			q[k] = v
		}
	}
	u.Path, u.RawQuery, u.Fragment = p, "", ""
	return u.String(), q, nil
}

// query is a screen's request parameters: -range and -var apply to every
// screen; a link's own parameters win.
func (c *config) query(own url.Values, width int) url.Values {
	q := url.Values{}
	q.Set("width", fmt.Sprint(width))
	if c.rng != "" {
		q.Set("range", c.rng)
	}
	for _, v := range c.vars {
		k, val, ok := strings.Cut(v, "=")
		if ok {
			q.Add("var-"+k, val)
		}
	}
	for k, v := range own {
		q[k] = v
	}
	return q
}

func (c *config) getJSON(ctx context.Context, u string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Error.Message == "" {
			e.Error.Message = resp.Status
		}
		return &httpError{status: resp.StatusCode, msg: e.Error.Message}
	}
	return json.Unmarshal(body, into)
}

type httpError struct {
	status int
	msg    string
}

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.msg) }

func (c *config) fetch(ctx context.Context, b string, own url.Values, width int) (*render.Dashboard, error) {
	var d render.Dashboard
	if err := c.getJSON(ctx, b+"/dashboard.json?"+c.query(own, width).Encode(), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (c *config) listVariables(ctx context.Context) error {
	b, own, err := base(c.urls[0])
	if err != nil {
		return err
	}
	var meta struct {
		Title     string `json:"title"`
		Variables []struct {
			Label    string   `json:"label"`
			Context  string   `json:"context"`
			Required bool     `json:"required"`
			Multi    bool     `json:"multi"`
			Default  []string `json:"default"`
		} `json:"variables"`
		External map[string]string `json:"externalLabels"`
	}
	if err := c.getJSON(ctx, b+"/meta", &meta); err != nil {
		return err
	}
	fmt.Printf("%s\n", meta.Title)
	for _, v := range meta.Variables {
		var res struct {
			Values []string `json:"values"`
		}
		q := c.query(own, 800)
		q.Del("var-" + v.Label)
		if err := c.getJSON(ctx, b+"/variables/"+url.PathEscape(v.Label)+"?"+q.Encode(), &res); err != nil {
			return err
		}
		flags := []string{}
		if v.Context != "" {
			flags = append(flags, "context="+v.Context)
		}
		if v.Required {
			flags = append(flags, "required")
		}
		if v.Multi {
			flags = append(flags, "multi")
		}
		fmt.Printf("  -var %s=…  [%s]\n", v.Label, strings.Join(flags, ", "))
		for _, val := range res.Values {
			fmt.Printf("      %s\n", val)
		}
	}
	return nil
}

func (c *config) options() render.Options {
	return render.Options{Theme: render.ThemeByName(c.theme), Loc: time.Local, Now: time.Now()}
}

func (c *config) renderPNG(ctx context.Context) error {
	b, own, err := base(c.urls[0])
	if err != nil {
		return err
	}
	w, h := c.width, c.height
	if w == 0 {
		w = 1280
	}
	d, err := c.fetch(ctx, b, own, w)
	if err != nil {
		return err
	}
	if u, err := url.Parse(b); err == nil {
		d.Title = titleWithHost(d.Title, u.Host)
	}
	scale := c.scale
	if scale <= 0 {
		scale = 1
	}
	img := render.DashboardImage(d, float64(w)/scale, float64(h)/scale, scale, c.page-1, c.options())
	return os.WriteFile(c.png, render.PNG(img), 0o644)
}

// rangeKeys are the time ranges of keys 1 (shortest) to 9 (longest).
var rangeKeys = [9]string{"15m", "1h", "3h", "6h", "12h", "24h", "7d", "30d", "90d"}

func (c *config) cachePath(s *source) string {
	sum := sha256.Sum256([]byte(s.base + "?" + c.query(s.vars, 0).Encode()))
	return filepath.Join(c.cacheDir, hex.EncodeToString(sum[:8])+".json")
}

type cached struct {
	At        time.Time         `json:"at"`
	Dashboard *render.Dashboard `json:"dashboard"`
}

func (c *config) saveCache(s *source) {
	if err := os.MkdirAll(c.cacheDir, 0o700); err != nil {
		return
	}
	data, err := json.Marshal(cached{At: s.lastAt, Dashboard: s.last})
	if err != nil {
		return
	}
	tmp := c.cachePath(s) + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, c.cachePath(s))
	}
}

func (c *config) loadCache(s *source) {
	data, err := os.ReadFile(c.cachePath(s))
	if err != nil {
		return
	}
	var v cached
	if json.Unmarshal(data, &v) == nil && v.Dashboard != nil {
		s.last, s.lastAt = v.Dashboard, v.At
	}
}

// output is a place frames are shown: a Linux framebuffer or a Wayland
// window.
type output interface {
	// Size is in device pixels.
	Size() (int, int)
	// Scale suggests device pixels per layout pixel from the display's
	// physical size and the compositor's scale.
	Scale() float64
	Show(image.Image)
	// Changed fires when the output wants a new frame now (resize).
	Changed() <-chan struct{}
	// Closed fires when the output goes away (window closed).
	Closed() <-chan struct{}
	// Nav reports -1/+1 to step to the previous/next dashboard.
	Nav() <-chan int
	// RangeKey reports 1 … 9 to pick a time range from rangeKeys.
	RangeKey() <-chan int
	Close() error
}

// run builds the wall: one screen per selected monitor (Wayland), the
// framebuffer, and any network screens that connect.
func (c *config) run(ctx context.Context) error {
	wl, err := newWall(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	kind := c.output
	if kind == "auto" {
		kind = "fbdev"
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			kind = "wayland"
		}
		if c.listen != "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			kind = "none"
		}
	}
	var stop <-chan struct{}
	switch kind {
	case "wayland":
		d, err := ConnectWayland()
		if err != nil {
			return err
		}
		defer d.Close()
		stop = d.Closed()
		d.keepAwake = c.keepAwake
		if c.keepAwake {
			keepWaylandAwake(ctx, d)
		}
		if c.windowed {
			ww, hh := c.width, c.height
			if ww == 0 || hh == 0 {
				ww, hh = 1280, 720
			}
			win, err := d.OpenWindow(nil, false, ww, hh)
			if err != nil {
				return err
			}
			wl.add(ctx, win)
		} else {
			monitors, err := d.SelectMonitors(c.screens)
			if err != nil {
				return err
			}
			for i := range monitors {
				win, err := d.OpenWindow(&monitors[i], true, 1280, 720)
				if err != nil {
					return err
				}
				wl.add(ctx, win)
			}
		}
	case "fbdev":
		fb, err := OpenFramebuffer(c.device, c.format)
		if err != nil {
			return err
		}
		defer fb.Close()
		if c.keepAwake {
			keepConsoleAwake()
		}
		wl.add(ctx, fb)
	case "none":
		if c.listen == "" {
			return fmt.Errorf("-output none needs -listen")
		}
	default:
		return fmt.Errorf("-output must be auto, wayland, fbdev or none")
	}
	if c.listen != "" {
		vw, vh, err := parseSize(c.size)
		if err != nil {
			return fmt.Errorf("-size: %w", err)
		}
		v := &netServer{w: wl, ctx: ctx, width: vw, height: vh, fps: max(0.5, c.streamFPS)}
		srv := &http.Server{Addr: c.listen, Handler: v.handler(), ReadHeaderTimeout: 10 * time.Second}
		go func() {
			slog.Info("network screens", "url", "http://"+c.listen+"/")
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("listener", "error", err)
				cancel()
			}
		}()
		defer srv.Close()
	}
	select {
	case <-ctx.Done():
	case <-stop:
	}
	cancel()
	wl.wg.Wait()
	return nil
}

func parseSize(s string) (int, int, error) {
	a, b, ok := strings.Cut(s, "x")
	w, err1 := strconv.Atoi(a)
	h, err2 := strconv.Atoi(b)
	if !ok || err1 != nil || err2 != nil || w < 320 || h < 200 {
		return 0, 0, fmt.Errorf("want WIDTHxHEIGHT, got %q", s)
	}
	return w, h, nil
}

// withProgress copies frame and draws the rotation progress bar along its
// bottom edge: a faint track with the elapsed part filled.
func (c *config) withProgress(frame *image.RGBA, filled int, scale float64) *image.RGBA {
	img := image.NewRGBA(frame.Bounds())
	copy(img.Pix, frame.Pix)
	b := img.Bounds()
	h := max(2, int(4*scale+0.5))
	t := render.ThemeByName(c.theme)
	track := image.Rect(b.Min.X, b.Max.Y-h, b.Max.X, b.Max.Y)
	draw.Draw(img, track, &image.Uniform{toRGBA(render.ParseColor(t.Border))}, image.Point{}, draw.Src)
	done := image.Rect(b.Min.X, b.Max.Y-h, b.Min.X+filled, b.Max.Y)
	draw.Draw(img, done, &image.Uniform{toRGBA(render.ParseColor(t.Muted))}, image.Point{}, draw.Src)
	return img
}

func toRGBA(c color.NRGBA) color.RGBA {
	r, g, b, a := c.RGBA()
	return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}
}

func errText(err error) string {
	if err == nil {
		return "connecting…"
	}
	return err.Error()
}

// titleWithHost names the server next to the dashboard title, so rotating
// screens show which installation (cluster) they come from.
func titleWithHost(title, host string) string {
	if host == "" {
		return title
	}
	return title + " @ " + host
}

func listMonitors() error {
	d, err := ConnectWayland()
	if err != nil {
		return err
	}
	defer d.Close()
	for _, m := range d.Monitors() {
		fmt.Printf("%-12s %dx%d  %s\n", m.Name, m.Width, m.Height, m.Description)
	}
	return nil
}
