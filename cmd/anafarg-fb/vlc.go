package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/mkv"
)

// VLC players join the wall as screens over HTTP: every open /screen.mkv
// connection is one screen, streamed as lossless PNG frames in Matroska.
// Old machines (VLC 3.0 runs on Windows XP) become wall screens without
// any software of their own. A player's identity is ?name=… or its
// address, so a reconnecting player gets its old place in the rotation.
//
//	vlc http://helper:8792/screen.mkv?name=lobby&size=1024x768
//	vlc http://helper:8792/screen.m3u
//
// Multicast cannot spread different dashboards over players (everyone in a
// group sees the same picture), so the shared address is HTTP; multicast
// is kept for gossip between helper machines.

type vlcServer struct {
	w      *wall
	ctx    context.Context
	width  int
	height int
	fps    float64
}

func (v *vlcServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /screen.mkv", v.stream)
	mux.HandleFunc("GET /screen.m3u", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-mpegurl")
		fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1,Anafarg wall\nhttp://%s/screen.mkv\n", r.Host)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintf(w, "Anafarg wall. Open in VLC:\n  http://%s/screen.mkv?name=SCREEN&size=1280x720\n  http://%s/screen.m3u\n", r.Host, r.Host)
		v.w.mu.Lock()
		for id := range v.w.screens {
			fmt.Fprintf(w, "screen %s\n", id)
		}
		v.w.mu.Unlock()
	})
	return mux
}

func (v *vlcServer) stream(w http.ResponseWriter, r *http.Request) {
	width, height := v.width, v.height
	if size := r.URL.Query().Get("size"); size != "" {
		ws, hs, ok := strings.Cut(size, "x")
		a, err1 := strconv.Atoi(ws)
		b, err2 := strconv.Atoi(hs)
		if !ok || err1 != nil || err2 != nil || a < 320 || b < 200 || a > 3840 || b > 2160 {
			http.Error(w, "size must be WIDTHxHEIGHT between 320x200 and 3840x2160", http.StatusBadRequest)
			return
		}
		width, height = a, b
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		name, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	out := &vlcOutput{id: "vlc:" + name, width: width, height: height, frames: make(chan struct{}, 1), closed: make(chan struct{})}
	w.Header().Set("Content-Type", "video/x-matroska")
	w.Header().Set("Cache-Control", "no-store")
	mw, err := mkv.NewWriter(w, width, height)
	if err != nil {
		return
	}
	flusher, _ := w.(http.Flusher)
	id := v.w.add(v.ctx, out)
	defer out.Close()
	slog.Info("vlc connected", "screen", id, "remote", r.RemoteAddr, "size", fmt.Sprintf("%dx%d", width, height))

	// Frames go out at most fps times a second, and the last one is
	// repeated every second so players keep a steady clock.
	period := time.Duration(float64(time.Second) / v.fps)
	tick := time.NewTicker(period)
	defer tick.Stop()
	var last []byte
	var sentAt time.Time
	keepalive := vlcKeepalive
	for {
		select {
		case <-r.Context().Done():
			return
		case <-v.ctx.Done():
			return
		case <-tick.C:
		}
		if img := out.take(); img != nil {
			var b bytes.Buffer
			enc := png.Encoder{CompressionLevel: png.BestSpeed}
			if err := enc.Encode(&b, img); err == nil {
				last = b.Bytes()
			}
		} else if time.Since(sentAt) < keepalive {
			continue
		}
		if last == nil {
			continue
		}
		if err := mw.WriteFrame(last); err != nil {
			return
		}
		sentAt = time.Now()
		if flusher != nil {
			flusher.Flush()
		}
	}
}

// vlcKeepalive repeats the last frame this often.
var vlcKeepalive = time.Second

// vlcOutput is a screen backed by one VLC connection.
type vlcOutput struct {
	id            string
	width, height int

	mu        sync.Mutex
	latest    image.Image
	frames    chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
}

func (o *vlcOutput) ID() string               { return o.id }
func (o *vlcOutput) Size() (int, int)         { return o.width, o.height }
func (o *vlcOutput) Scale() float64           { return 1 }
func (o *vlcOutput) Changed() <-chan struct{} { return nil }
func (o *vlcOutput) Closed() <-chan struct{}  { return o.closed }
func (o *vlcOutput) Nav() <-chan int          { return nil }
func (o *vlcOutput) RangeKey() <-chan int     { return nil }

// Show keeps only the newest frame; the stream encodes it on its tick.
func (o *vlcOutput) Show(img image.Image) {
	o.mu.Lock()
	o.latest = img
	o.mu.Unlock()
}

func (o *vlcOutput) take() image.Image {
	o.mu.Lock()
	defer o.mu.Unlock()
	img := o.latest
	o.latest = nil
	return img
}

func (o *vlcOutput) Close() error {
	o.closeOnce.Do(func() { close(o.closed) })
	return nil
}
