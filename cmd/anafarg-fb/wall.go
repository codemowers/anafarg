package main

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"github.com/codemowers/anafarg/internal/frame"
	"github.com/codemowers/anafarg/internal/render"
)

// A wall spreads dashboards over screens: monitors, the framebuffer and
// VLC players that connect over HTTP, all equal. The assignment is a pure
// function of the sorted screen IDs and wall-clock time slots, so it needs
// no coordinator: machines that learn each other's screens (planned:
// multicast gossip) compute the same assignment and switch in step.
//
// With S screens, U dashboards and slot k = ⌊unix time / cycle⌋, screen i
// shows dashboard (i + k·S + offset_i) mod U, where offset_i is that
// screen's Left/Right presses. Dashboards are dealt round-robin; with more
// screens than dashboards each screen keeps one and nothing rotates.

// screenOutput is a place a wall shows frames.
type screenOutput interface {
	output
	// ID is stable across restarts and reconnects: a monitor's connector
	// name or a VLC player's name or address.
	ID() string
}

// source is one dashboard link with its cached data, shared by every
// screen that shows it.
type source struct {
	base string
	host string // shown in the title; never the path, which may hold a token
	vars url.Values

	mu       sync.Mutex
	rng      string // the range of last
	live     bool   // last was fetched by this process, not read from the disk cache
	last     *render.Dashboard
	lastAt   time.Time
	failedAt time.Time
	err      error
}

type wall struct {
	c       *config
	sources []*source

	mu      sync.Mutex
	rng     string // time range; digit keys change it for the whole wall
	screens map[string]*wallScreen
	wg      sync.WaitGroup
}

type wallScreen struct {
	out    screenOutput
	offset int
}

func newWall(c *config) (*wall, error) {
	w := &wall{c: c, rng: c.rng, screens: map[string]*wallScreen{}}
	for _, u := range c.urls {
		b, own, err := base(u)
		if err != nil {
			return nil, err
		}
		s := &source{base: b, vars: own}
		if pu, err := url.Parse(b); err == nil {
			s.host = pu.Host
		}
		c.loadCache(s)
		w.sources = append(w.sources, s)
	}
	return w, nil
}

// add starts showing dashboards on out until it closes or ctx ends. An ID
// already in use gets a #n suffix.
func (w *wall) add(ctx context.Context, out screenOutput) string {
	w.mu.Lock()
	id := out.ID()
	for n := 2; w.screens[id] != nil; n++ {
		id = fmt.Sprintf("%s#%d", out.ID(), n)
	}
	ws := &wallScreen{out: out}
	w.screens[id] = ws
	w.mu.Unlock()
	slog.Info("screen joined", "screen", id)
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		w.runScreen(ctx, id, ws)
		w.mu.Lock()
		delete(w.screens, id)
		w.mu.Unlock()
		slog.Info("screen left", "screen", id)
	}()
	return id
}

// assignment returns the dashboard index for screen id now, whether the
// assignment rotates at all, and when the current slot ends.
func (w *wall) assignment(id string, now time.Time) (idx int, rotating bool, slotStart, slotEnd time.Time) {
	w.mu.Lock()
	ids := make([]string, 0, len(w.screens))
	for k := range w.screens {
		ids = append(ids, k)
	}
	offset := 0
	if ws := w.screens[id]; ws != nil {
		offset = ws.offset
	}
	w.mu.Unlock()
	sort.Strings(ids)
	i := sort.SearchStrings(ids, id)
	return assign(i, len(ids), len(w.sources), offset, now, w.c.cycle)
}

// assign is the wall's pure assignment rule; see the package comment.
func assign(i, screens, dashboards, offset int, now time.Time, cycle time.Duration) (idx int, rotating bool, slotStart, slotEnd time.Time) {
	if dashboards == 0 {
		return 0, false, now, now
	}
	screens = max(screens, 1)
	var k int64
	if cycle > 0 {
		k = now.UnixNano() / int64(cycle)
		slotStart = time.Unix(0, k*int64(cycle))
		slotEnd = slotStart.Add(cycle)
	}
	rotating = cycle > 0 && screens%dashboards != 0
	idx = int((int64(i) + k*int64(screens) + int64(offset)) % int64(dashboards))
	if idx < 0 {
		idx += dashboards
	}
	return idx, rotating, slotStart, slotEnd
}

func (w *wall) nudge(id string, d int) {
	w.mu.Lock()
	if ws := w.screens[id]; ws != nil {
		ws.offset += d
	}
	w.mu.Unlock()
}

func (w *wall) setRange(r string) {
	w.mu.Lock()
	w.rng = r
	w.mu.Unlock()
}

func (w *wall) currentRange() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rng
}

// refresh fetches s when its data is older than the refresh interval or
// for another range; screens sharing s fetch it once.
func (w *wall) refresh(ctx context.Context, s *source, width int, force bool) {
	rng := w.currentRange()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Disk-cached data is only a fallback while Anafarg is unreachable.
	fresh := s.live && s.rng == rng && time.Since(s.lastAt) < w.c.interval
	if fresh && !force {
		return
	}
	if !force && s.err != nil && time.Since(s.failedAt) < 10*time.Second && s.rng == rng {
		return // back off after a failure
	}
	fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	q := w.c.query(s.vars, width)
	if rng != "" {
		q.Set("range", rng)
	}
	var d render.Dashboard
	if err := w.c.getJSON(fctx, s.base+"/dashboard.json?"+q.Encode(), &d); err != nil {
		if s.err == nil {
			s.failedAt = time.Now()
		}
		s.err = err
		slog.Warn("fetch failed; keeping last view", "url", s.base, "error", err)
		return
	}
	s.last, s.lastAt, s.err, s.rng, s.live = &d, time.Now(), nil, rng, true
	w.c.saveCache(s)
}

// runScreen is one screen's loop: it follows the assignment, refreshes
// data, slides charts and advances the progress bar.
func (w *wall) runScreen(ctx context.Context, id string, ws *wallScreen) {
	out := ws.out
	scaleFor := func() float64 {
		if w.c.scale > 0 {
			return w.c.scale
		}
		return out.Scale()
	}
	period := 200 * time.Millisecond
	if w.c.fps > 0 {
		period = time.Duration(float64(time.Second) / w.c.fps)
	}
	anim := time.NewTicker(period)
	defer anim.Stop()
	refresh := time.NewTicker(w.c.interval)
	defer refresh.Stop()

	current, force := -1, false
	var shown *image.RGBA
	lastBar := -1
	for {
		now := time.Now()
		idx, rotating, slotStart, slotEnd := w.assignment(id, now)
		if len(w.sources) == 0 {
			return
		}
		s := w.sources[idx]
		width, height := out.Size()
		if _, isWindow := out.(*Window); !isWindow {
			if w.c.width > 0 {
				width = w.c.width
			}
			if w.c.height > 0 {
				height = w.c.height
			}
		}
		scale := scaleFor()
		redraw := idx != current || shown == nil || w.c.fps > 0
		if idx != current || force {
			w.refresh(ctx, s, int(float64(width)/scale), force)
			current, force, redraw = idx, false, true
		}
		if redraw && width > 0 && height > 0 {
			s.mu.Lock()
			shown = w.c.draw(s, width, height, scale)
			s.mu.Unlock()
			lastBar = -1
		}
		if shown != nil {
			if rotating {
				frac := float64(now.Sub(slotStart)) / float64(slotEnd.Sub(slotStart))
				bw := int(min(1, max(0, frac)) * float64(shown.Bounds().Dx()))
				if bw != lastBar || redraw {
					lastBar = bw
					out.Show(w.c.withProgress(shown, bw, scale))
				}
			} else if redraw {
				out.Show(shown)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-out.Closed():
			return
		case <-out.Changed():
			shown = nil // redraw at the new size
		case <-refresh.C:
			w.refresh(ctx, s, int(float64(width)/scale), false)
			shown = nil
		case d := <-out.Nav():
			w.nudge(id, d)
		case n := <-out.RangeKey():
			if n >= 1 && n <= len(rangeKeys) && w.currentRange() != rangeKeys[n-1] {
				w.setRange(rangeKeys[n-1])
				force = true
			}
		case <-anim.C:
			// Another screen may have changed the range.
			s.mu.Lock()
			stale := s.last != nil && s.rng != w.currentRange()
			s.mu.Unlock()
			force = force || stale
		}
	}
}

// draw renders the last good view of s, marked offline when the latest
// fetch failed. Callers hold s.mu. The frames keep their original time
// range, so the axis stays frozen at the last data rather than implying
// fresh samples.
func (c *config) draw(s *source, w, h int, scale float64) *image.RGBA {
	lw, lh := float64(w)/scale, float64(h)/scale
	o := c.options()
	if s.last == nil {
		d := &render.Dashboard{Title: titleWithHost("Waiting for Anafarg", s.host), Banner: "No data yet: " + errText(s.err)}
		return render.DashboardImage(d, lw, lh, scale, o)
	}
	d := *s.last
	d.Title = titleWithHost(d.Title, s.host)
	if c.fps > 0 && s.err == nil {
		// Slide every time axis by the time since the data was fetched;
		// the right edge shows at most one refresh interval without data.
		shift := time.Since(s.lastAt).Milliseconds()
		d.Frames = make(map[string]*frame.Frame, len(s.last.Frames))
		for id, fr := range s.last.Frames {
			f := *fr
			if f.Start != 0 || f.End != 0 {
				f.Start += shift
				f.End += shift
			}
			d.Frames[id] = &f
		}
	}
	if s.err != nil {
		var he *httpError
		if errors.As(s.err, &he) && (he.status == http.StatusNotFound || he.status == http.StatusForbidden) {
			d.Banner = "Display link revoked or dashboard removed · showing data from " + s.lastAt.Format("15:04")
		} else {
			d.Banner = fmt.Sprintf("Offline since %s · showing data from %s", s.failedAt.Format("15:04"), s.lastAt.Format("15:04"))
		}
	} else if time.Since(s.lastAt) > 3*c.interval {
		d.Banner = "Showing cached data from " + s.lastAt.Format("2006-01-02 15:04")
	}
	return render.DashboardImage(&d, lw, lh, scale, o)
}
