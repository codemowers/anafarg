package main

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"image"
	"image/jpeg"
	"image/png"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/mkv"
)

// Network screens join the wall over plain HTTP on the LAN (-listen), so
// old machines need no software of their own:
//
//	http://helper:8792/                      index of the options below, with forms
//	http://helper:8792/screen.html           browser screen: MJPEG, or PNG refresh in IE
//	http://helper:8792/screen.mjpeg?size=…   continuous JPEG frames (Firefox 3.5, Chrome, mpv)
//	http://helper:8792/screen.png?name=…     the current frame; a screen while it keeps polling
//	vlc http://helper:8792/screen.mkv?name=lobby&size=1024x768
//	vlc http://helper:8792/screen.pls        (or .m3u) playlists for VLC and other players
//
// Every open stream, and every name that keeps polling screen.png, is one
// screen in the rotation. A screen's identity is ?name=… (the browser page
// keeps one in a cookie) or else its address, so a reconnecting screen gets
// its old place. ?size=WIDTHxHEIGHT is in device pixels and ?scale= is
// device pixels per layout pixel (default 1; 2 reads well across a room).
// /key?name=…&nav=±1 or &range=1…9 steps that screen's rotation or sets the
// wall's time range, like Left/Right and 1–9 on a monitor.
//
// Multicast cannot spread different dashboards over players (everyone in a
// group sees the same picture), so the shared address is HTTP; multicast
// is kept for gossip between helper machines.

type netServer struct {
	w      *wall
	ctx    context.Context
	width  int
	height int
	fps    float64

	mu      sync.Mutex
	outputs map[string]*netOutput // by name
}

// pollTimeout removes a screen.png screen that stopped polling.
const pollTimeout = 30 * time.Second

func (v *netServer) handler() http.Handler {
	if v.outputs == nil {
		v.outputs = map[string]*netOutput{}
	}
	go v.reap()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /screen.mkv", func(w http.ResponseWriter, r *http.Request) { v.stream(w, r, "mkv") })
	mux.HandleFunc("GET /screen.mjpeg", func(w http.ResponseWriter, r *http.Request) { v.stream(w, r, "mjpeg") })
	mux.HandleFunc("GET /screen.png", v.poll)
	mux.HandleFunc("GET /key", v.key)
	mux.HandleFunc("GET /screen.m3u", v.playlist)
	mux.HandleFunc("GET /screen.pls", v.playlist)
	mux.HandleFunc("GET /screen.html", v.page)
	mux.HandleFunc("GET /screens", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		v.w.mu.Lock()
		for id := range v.w.screens {
			fmt.Fprintf(w, "%s\n", id)
		}
		v.w.mu.Unlock()
	})
	mux.HandleFunc("GET /{$}", v.index)
	return mux
}

// params reads a screen request's size, scale and name.
func (v *netServer) params(r *http.Request) (width, height int, scale float64, name string, err error) {
	width, height, scale = v.width, v.height, 1
	q := r.URL.Query()
	if size := q.Get("size"); size != "" {
		ws, hs, ok := strings.Cut(size, "x")
		a, err1 := strconv.Atoi(ws)
		b, err2 := strconv.Atoi(hs)
		if !ok || err1 != nil || err2 != nil || a < 200 || b < 200 || a > 3840 || b > 3840 {
			return 0, 0, 0, "", fmt.Errorf("size must be WIDTHxHEIGHT, each from 200 to 3840")
		}
		width, height = a, b
	}
	if s, err := strconv.ParseFloat(q.Get("scale"), 64); err == nil {
		scale = max(0.5, min(4, s))
	}
	name = q.Get("name")
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		name, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	return width, height, scale, name, nil
}

func (v *netServer) register(name string, out *netOutput) string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.registerLocked(name, out)
}

func (v *netServer) registerLocked(name string, out *netOutput) string {
	if old := v.outputs[name]; old != nil {
		old.Close()
	}
	v.outputs[name] = out
	return v.w.add(v.ctx, out)
}

func (v *netServer) unregister(name string, out *netOutput) {
	out.Close()
	v.mu.Lock()
	if v.outputs[name] == out {
		delete(v.outputs, name)
	}
	v.mu.Unlock()
}

// stream serves one screen as a continuous stream: PNG frames in Matroska
// for VLC, or JPEG frames as multipart/x-mixed-replace for browsers.
func (v *netServer) stream(w http.ResponseWriter, r *http.Request, kind string) {
	width, height, scale, name, err := v.params(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := newNetOutput(kind+":"+name, width, height, scale)
	var encode func(image.Image) []byte
	var write func([]byte) error
	switch kind {
	case "mkv":
		w.Header().Set("Content-Type", "video/x-matroska")
		mw, err := mkv.NewWriter(w, width, height)
		if err != nil {
			return
		}
		encode = func(img image.Image) []byte {
			var b bytes.Buffer
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			_ = enc.Encode(&b, img)
			return b.Bytes()
		}
		write = mw.WriteFrame
	case "mjpeg":
		const boundary = "anafargframe"
		w.Header().Set("Content-Type", "multipart/x-mixed-replace; boundary="+boundary)
		if _, err := w.Write([]byte("--" + boundary + "\r\n")); err != nil {
			return
		}
		encode = func(img image.Image) []byte {
			var b bytes.Buffer
			_ = jpeg.Encode(&b, img, &jpeg.Options{Quality: 85})
			return b.Bytes()
		}
		write = func(data []byte) error {
			fmt.Fprintf(w, "Content-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n", len(data))
			if _, err := w.Write(data); err != nil {
				return err
			}
			// The next boundary right away makes browsers show this frame now.
			_, err := w.Write([]byte("\r\n--" + boundary + "\r\n"))
			return err
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	flusher, _ := w.(http.Flusher)
	id := v.register(name, out)
	defer v.unregister(name, out)
	slog.Info("network screen connected", "screen", id, "kind", kind, "remote", r.RemoteAddr, "size", fmt.Sprintf("%dx%d", width, height))

	// Frames go out at most fps times a second, and the last one is
	// repeated every keepalive so players keep a steady clock and
	// browsers notice a dead connection.
	tick := time.NewTicker(time.Duration(float64(time.Second) / v.fps))
	defer tick.Stop()
	var last []byte
	var sentAt time.Time
	for {
		select {
		case <-r.Context().Done():
			return
		case <-v.ctx.Done():
			return
		case <-out.Closed():
			return
		case <-tick.C:
		}
		if img := out.take(); img != nil {
			last = encode(img)
		} else if last == nil || time.Since(sentAt) < streamKeepalive {
			continue
		}
		// The first frame goes out repeatedly: players such as mpv decode
		// with many threads and show nothing until that many frames arrived,
		// which at a couple of frames a second takes many seconds.
		repeat := 1
		if sentAt.IsZero() {
			repeat = startBurst
		}
		for range repeat {
			if err := write(last); err != nil {
				return
			}
		}
		sentAt = time.Now()
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// poll serves the current frame of a screen that reloads an image, such
// as Internet Explorer, which cannot show MJPEG. The screen stays in the
// rotation while it keeps polling.
func (v *netServer) poll(w http.ResponseWriter, r *http.Request) {
	width, height, scale, name, err := v.params(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	v.mu.Lock()
	out := v.outputs[name]
	if out != nil && (out.kind() != "png" || out.width != width || out.height != height || out.scale != scale) {
		out = nil // another kind or size under this name: start afresh
	}
	if out == nil {
		out = newNetOutput("png:"+name, width, height, scale)
		id := v.registerLocked(name, out)
		slog.Info("network screen connected", "screen", id, "kind", "png", "remote", r.RemoteAddr, "size", fmt.Sprintf("%dx%d", width, height))
	}
	out.touch()
	v.mu.Unlock()
	data := out.png(r.Context(), 10*time.Second)
	if data == nil {
		http.Error(w, "no frame yet", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data)
}

// reap removes polling screens that stopped asking for frames.
func (v *netServer) reap() {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-v.ctx.Done():
			return
		case <-t.C:
		}
		v.mu.Lock()
		var idle []*netOutput
		var names []string
		for name, out := range v.outputs {
			if out.kind() == "png" && out.idle() > pollTimeout {
				idle, names = append(idle, out), append(names, name)
			}
		}
		v.mu.Unlock()
		for i, out := range idle {
			v.unregister(names[i], out)
		}
	}
}

// key steps a screen's rotation (nav=-1|1) or sets the wall's time range
// (range=1…9).
func (v *netServer) key(w http.ResponseWriter, r *http.Request) {
	_, _, _, name, _ := v.params(r)
	v.mu.Lock()
	out := v.outputs[name]
	v.mu.Unlock()
	if out != nil {
		q := r.URL.Query()
		if d, err := strconv.Atoi(q.Get("nav")); err == nil && (d == 1 || d == -1) {
			out.send(out.nav, d)
		}
		if n, err := strconv.Atoi(q.Get("range")); err == nil && n >= 1 && n <= 9 {
			out.send(out.rangeKey, n)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// playlist serves screen.pls or screen.m3u pointing at screen.mkv, with
// the request's name, size and scale passed on, so a player can be set up
// by opening one small file.
func (v *netServer) playlist(w http.ResponseWriter, r *http.Request) {
	u := "http://" + r.Host + "/screen.mkv"
	if q := passOn(r); q != "" {
		u += "?" + q
	}
	title := "Anafarg wall"
	if name := r.URL.Query().Get("name"); name != "" {
		title += " (" + name + ")"
	}
	title = strings.NewReplacer("\n", " ", "\r", " ").Replace(title)
	w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(r.URL.Path, ".pls") {
		w.Header().Set("Content-Type", "audio/x-scpls")
		w.Header().Set("Content-Disposition", `attachment; filename="anafarg.pls"`)
		fmt.Fprintf(w, "[playlist]\nNumberOfEntries=1\nFile1=%s\nTitle1=%s\nLength1=-1\nVersion=2\n", u, title)
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl")
	w.Header().Set("Content-Disposition", `attachment; filename="anafarg.m3u"`)
	fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1,%s\n%s\n", title, u)
}

// passOn keeps the screen parameters of a request, dropping empty ones.
func passOn(r *http.Request) string {
	q := url.Values{}
	for _, k := range []string{"name", "size", "scale"} {
		if val := strings.TrimSpace(r.URL.Query().Get(k)); val != "" {
			q.Set(k, val)
		}
	}
	return q.Encode()
}

// index lists every way to show the wall from this helper, as plain HTML 4
// that old browsers render: browser screens, VLC playlists, stream URLs for
// mpv, and what is shown and connected now.
func (v *netServer) index(w http.ResponseWriter, r *http.Request) {
	h := html.EscapeString(r.Host)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, indexHead, h)
	fmt.Fprintf(w, `<h2>Browser</h2>
<p>Any browser, also Firefox 3.5, Internet Explorer on Windows XP and smart TVs, becomes one more screen. It is drawn at the window's size; Left/Right step through the rotation and 1&ndash;9 pick the time range.</p>
<ul>
<li><a href="/screen.html">Open a screen</a> &middot; <a href="/screen.html?scale=2">larger text</a> &middot; <a href="/screen.html?mode=png">PNG reload</a> (Internet Explorer uses it by itself)</li>
</ul>
<form action="/screen.html" method="get"><p>
Name <input name="name" size="12" title="keeps this screen's place in the rotation; default: a cookie">
Text size <select name="scale"><option value="">auto</option><option value="1">1&times;</option><option value="1.5">1.5&times;</option><option value="2">2&times;</option><option value="3">3&times;</option></select>
Mode <select name="mode"><option value="">auto</option><option value="mjpeg">MJPEG</option><option value="png">PNG reload</option></select>
<input type="submit" value="Open">
</p></form>
<h2>VLC</h2>
<p>Open a playlist file or the stream URL. VLC also keeps the screensaver off while it plays.</p>
<ul>
<li><a href="/screen.pls">anafarg.pls</a> &middot; <a href="/screen.m3u">anafarg.m3u</a></li>
<li><code>http://%[1]s/screen.mkv</code></li>
</ul>
<form action="/screen.pls" method="get"><p>
Name <input name="name" size="12">
Size <input name="size" size="10" value="%[2]dx%[3]d" title="WIDTHxHEIGHT in pixels">
Text size <input name="scale" size="3" value="1">
<input type="submit" value="Download .pls">
</p></form>
<h2>mpv, ffplay and other players</h2>
<pre>mpv --fs 'http://%[1]s/screen.mjpeg?name=tv1&amp;size=1920x1080&amp;scale=2'
vlc --fullscreen 'http://%[1]s/screen.mkv?name=tv2&amp;size=1920x1080&amp;scale=2'</pre>
<h2>URLs</h2>
<table cellpadding="3">
<tr><td><code>/screen.mjpeg</code></td><td>continuous JPEG frames (multipart/x-mixed-replace)</td></tr>
<tr><td><code>/screen.png</code></td><td>the current frame; a screen while it keeps polling (every 30 s at least)</td></tr>
<tr><td><code>/screen.mkv</code></td><td>PNG frames in Matroska, for VLC</td></tr>
<tr><td><code>/screen.pls</code>, <code>/screen.m3u</code></td><td>playlists pointing at screen.mkv</td></tr>
<tr><td><code>/key?name=&hellip;&amp;nav=1</code></td><td>step a screen (<code>nav=-1|1</code>) or set the range (<code>range=1&hellip;9</code>)</td></tr>
<tr><td><code>/screens</code></td><td>connected screens, as text</td></tr>
</table>
<p>Every URL takes <code>name</code> (keeps a screen's place), <code>size=WIDTHxHEIGHT</code> (default %[2]dx%[3]d) and <code>scale</code> (layout zoom, default 1; 2 reads well across a room).</p>
`, h, v.width, v.height)
	fmt.Fprintf(w, "<h2>Dashboards</h2>\n<ol>\n")
	for _, s := range v.w.sources {
		s.mu.Lock()
		title, state := "", "waiting for data"
		if s.last != nil {
			title = s.last.Title
			state = "updated " + s.lastAt.Format("15:04:05")
		}
		if s.err != nil {
			state = "offline: " + s.err.Error()
		}
		s.mu.Unlock()
		fmt.Fprintf(w, "<li>%s @ %s &middot; %s</li>\n", html.EscapeString(title), html.EscapeString(s.host), html.EscapeString(state))
	}
	fmt.Fprintf(w, "</ol>\n<h2>Screens</h2>\n<ul>\n")
	v.w.mu.Lock()
	ids := make([]string, 0, len(v.w.screens))
	for id := range v.w.screens {
		ids = append(ids, id)
	}
	v.w.mu.Unlock()
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintf(w, "<li>%s</li>\n", html.EscapeString(id))
	}
	fmt.Fprintf(w, "</ul>\n<p>Screens are dealt the rotation in this order, turning every %s.</p>\n</body></html>\n", v.w.c.cycle)
}

const indexHead = `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN">
<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8">
<title>Anafarg wall</title>
<style type="text/css">body{font-family:sans-serif;margin:1em 2em;max-width:60em;background:#fff;color:#111}code,pre{background:#eee}pre{padding:.5em}h2{margin-top:1.5em;font-size:1.2em}</style>
</head><body>
<h1>Anafarg wall on %s</h1>
`

// page is a browser screen: script-light HTML 4 that fills the window with
// an MJPEG image sized to it, or in Internet Explorer (conditional
// comments, IE 5–9) or with ?mode=png a PNG reloaded every few seconds.
// It keeps a screen name (?name= or a random one) in a cookie and
// forwards arrow and digit keys.
// Without JavaScript it shows a 1280x720 MJPEG.
func (v *netServer) page(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode != "png" && mode != "mjpeg" {
		mode = ""
	}
	scale := q.Get("scale")
	if _, err := strconv.ParseFloat(scale, 64); err != nil {
		scale = ""
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, pageHTML, html.EscapeString(mode), html.EscapeString(scale), v.width, v.height)
}

const pageHTML = `<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN">
<html><head><meta http-equiv="Content-Type" content="text/html; charset=utf-8">
<title>Anafarg</title>
<style type="text/css">html,body{margin:0;padding:0;height:100%%;overflow:hidden;background:#0b0b0b}img{display:block;border:0;width:100%%;height:100%%}</style>
<script type="text/javascript">var mode="%s", scale="%s";</script>
<!--[if IE]><script type="text/javascript">if(!mode)mode="png";</script><![endif]-->
</head><body><img id="s" alt="">
<noscript><img src="/screen.mjpeg?size=%dx%d" alt=""></noscript>
<script type="text/javascript">
(function(){
  if(!mode)mode="mjpeg";
  var p=location.search.match(/[?&]name=([^&]*)/), m=document.cookie.match(/(?:^|; )afb=([^;]+)/), name;
  if(p&&p[1]){name=p[1]}else if(m){name=m[1]}else{name="b"+Math.floor(Math.random()*1e9).toString(36);}
  document.cookie="afb="+name+"; expires=Fri, 31 Dec 2099 23:59:59 GMT; path=/";
  var d=document.documentElement, b=document.body;
  var r=window.devicePixelRatio||1;
  var cw=(d&&d.clientWidth)||b.clientWidth, ch=(d&&d.clientHeight)||b.clientHeight;
  var q="?name="+name+"&size="+Math.round(cw*r)+"x"+Math.round(ch*r)+"&scale="+(scale||r);
  var img=document.getElementById("s");
  if(mode=="png"){
    var tick=function(){
      var n=new Image();
      n.onload=function(){img.src=n.src;setTimeout(tick,3000)};
      n.onerror=function(){setTimeout(tick,5000)};
      n.src="/screen.png"+q+"&t="+(new Date()).getTime();
    };
    tick();
  }else{
    img.src="/screen.mjpeg"+q;
  }
  var send=function(k,v){(new Image()).src="/key?name="+name+"&"+k+"="+v+"&t="+(new Date()).getTime()};
  document.onkeydown=function(e){
    e=e||window.event;
    var k=e.keyCode;
    if(k==37)send("nav",-1);
    if(k==39)send("nav",1);
    if(k>=49&&k<=57)send("range",k-48);
  };
  var t;
  window.onresize=function(){clearTimeout(t);t=setTimeout(function(){location.reload()},1000)};
})();
</script>
</body></html>
`

// startBurst is how often a stream's first frame is sent: enough to fill
// a frame-threaded decoder (mpv and FFmpeg use up to 16 threads).
const startBurst = 16

// streamKeepalive repeats the last frame to streams this often.
var streamKeepalive = time.Second

// netOutput is a screen backed by an HTTP client: a stream connection, or
// a name that keeps polling screen.png.
type netOutput struct {
	id            string
	width, height int
	scale         float64
	nav, rangeKey chan int

	mu        sync.Mutex
	latest    image.Image // newest frame not yet taken by a stream
	current   image.Image // newest frame
	encoded   []byte      // current as PNG, for polls
	fresh     chan struct{}
	seen      time.Time
	closed    chan struct{}
	closeOnce sync.Once
}

func newNetOutput(id string, width, height int, scale float64) *netOutput {
	return &netOutput{id: id, width: width, height: height, scale: scale,
		nav: make(chan int, 4), rangeKey: make(chan int, 4),
		fresh: make(chan struct{}), seen: time.Now(), closed: make(chan struct{})}
}

func (o *netOutput) ID() string               { return o.id }
func (o *netOutput) Size() (int, int)         { return o.width, o.height }
func (o *netOutput) Scale() float64           { return o.scale }
func (o *netOutput) Changed() <-chan struct{} { return nil }
func (o *netOutput) Closed() <-chan struct{}  { return o.closed }
func (o *netOutput) Nav() <-chan int          { return o.nav }
func (o *netOutput) RangeKey() <-chan int     { return o.rangeKey }

func (o *netOutput) kind() string {
	kind, _, _ := strings.Cut(o.id, ":")
	return kind
}

func (o *netOutput) send(ch chan int, v int) {
	select {
	case ch <- v:
	default:
	}
}

// Show keeps only the newest frame; streams encode it on their tick and
// polls when asked.
func (o *netOutput) Show(img image.Image) {
	o.mu.Lock()
	o.latest, o.current, o.encoded = img, img, nil
	close(o.fresh)
	o.fresh = make(chan struct{})
	o.mu.Unlock()
}

func (o *netOutput) take() image.Image {
	o.mu.Lock()
	defer o.mu.Unlock()
	img := o.latest
	o.latest = nil
	return img
}

func (o *netOutput) touch() {
	o.mu.Lock()
	o.seen = time.Now()
	o.mu.Unlock()
}

func (o *netOutput) idle() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	return time.Since(o.seen)
}

// png returns the current frame as PNG, waiting up to wait for the first.
func (o *netOutput) png(ctx context.Context, wait time.Duration) []byte {
	o.mu.Lock()
	if o.current == nil {
		fresh := o.fresh
		o.mu.Unlock()
		select {
		case <-fresh:
		case <-time.After(wait):
		case <-ctx.Done():
		}
		o.mu.Lock()
	}
	defer o.mu.Unlock()
	if o.current == nil {
		return nil
	}
	if o.encoded == nil {
		var b bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if enc.Encode(&b, o.current) == nil {
			o.encoded = b.Bytes()
		}
	}
	return o.encoded
}

func (o *netOutput) Close() error {
	o.closeOnce.Do(func() { close(o.closed) })
	return nil
}
