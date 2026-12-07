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

// A wall spreads views over screens: monitors, the framebuffer and network
// screens that connect over HTTP (browsers, VLC), all equal. A view is one
// page of one dashboard; a dashboard that fits the screen is one view.
// Every time slot (-cycle, aligned to the wall clock) is a turn of the
// plan, which puts the pages of one dashboard side by side on neighbouring
// screens in ID order (see plan). The assignment is a pure function of the
// sorted screen IDs, the page counts and the slot, so it needs no
// coordinator: machines that learn each other's screens (planned: multicast
// gossip) compute the same assignment and switch in step.

// screenOutput is a place a wall shows frames.
type screenOutput interface {
	output
	// ID is stable across restarts and reconnects: a monitor's connector
	// name, or a network screen's name or address.
	ID() string
}

// source is one dashboard link with its cached data, shared by every
// screen that shows it.
type source struct {
	base string
	host string // shown in the title; never the path, which may hold a token
	vars url.Values

	mu       sync.Mutex
	fetching bool   // a fetch is in flight; s.mu is not held during it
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
	// Layout size, in layout pixels, for page counts.
	lw, lh float64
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

// view is one page of one source.
type view struct{ src, page int }

// pageCounts returns every source's page count at the layout size of the
// reference screen, the first in ID order, so all screens agree on one
// plan. A source without data yet, or a screen without a size, counts one
// page. It takes each source's lock, so callers must not hold w.mu: no
// code holds a source's lock and the wall's at once.
func (w *wall) pageCounts(lw, lh float64) []int {
	out := make([]int, len(w.sources))
	for i, s := range w.sources {
		out[i] = 1
		s.mu.Lock()
		if s.last != nil && lw > 0 && lh > 0 {
			out[i] = render.PageCount(s.last, lw, lh)
		}
		s.mu.Unlock()
	}
	return out
}

// assignment returns the view for screen id now, whether the plan rotates
// at all, and when the current slot ends.
func (w *wall) assignment(id string, now time.Time) (v view, rotating bool, slotStart, slotEnd time.Time) {
	w.mu.Lock()
	ids := make([]string, 0, len(w.screens))
	for k := range w.screens {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	offset := 0
	if ws := w.screens[id]; ws != nil {
		offset = ws.offset
	}
	var lw, lh float64
	if len(ids) > 0 {
		lw, lh = w.screens[ids[0]].lw, w.screens[ids[0]].lh
	}
	w.mu.Unlock()
	pages := w.pageCounts(lw, lh)
	i := sort.SearchStrings(ids, id)
	return assign(i, plan(pages, max(1, len(ids))), offset, now, w.c.cycle)
}

// plan deals the sources' pages into turns of one view per screen. A
// dashboard with at least as many pages as there are screens takes whole
// turns, its pages side by side in screen order; on its last turn the
// screens left over show its first pages again rather than the next
// dashboard. Smaller dashboards are packed whole into shared turns, and a
// turn they leave partly empty repeats its own views.
func plan(pages []int, screens int) [][]view {
	var turns [][]view
	var cur []view
	flush := func() {
		if len(cur) == 0 {
			return
		}
		turn := make([]view, screens)
		for i := range turn {
			turn[i] = cur[i%len(cur)]
		}
		turns, cur = append(turns, turn), nil
	}
	for src, n := range pages {
		n = max(1, n)
		if n >= screens {
			flush()
			for first := 0; first < n; first += screens {
				turn := make([]view, screens)
				for i := range turn {
					turn[i] = view{src, (first + i) % n}
				}
				turns = append(turns, turn)
			}
			continue
		}
		if len(cur)+n > screens {
			flush()
		}
		for p := 0; p < n; p++ {
			cur = append(cur, view{src, p})
		}
	}
	flush()
	return turns
}

// assign picks screen i's view from the plan: turn k = ⌊unix time / cycle⌋
// plus that screen's Left/Right presses, modulo the number of turns. Slots
// align to the clock so screens and machines switch together.
func assign(i int, turns [][]view, offset int, now time.Time, cycle time.Duration) (v view, rotating bool, slotStart, slotEnd time.Time) {
	if len(turns) == 0 {
		return view{}, false, now, now
	}
	var k int64
	if cycle > 0 {
		k = now.UnixNano() / int64(cycle)
		slotStart = time.Unix(0, k*int64(cycle))
		slotEnd = slotStart.Add(cycle)
	}
	t := (k + int64(offset)) % int64(len(turns))
	if t < 0 {
		t += int64(len(turns))
	}
	turn := turns[t]
	return turn[i%len(turn)], cycle > 0 && len(turns) > 1, slotStart, slotEnd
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
	// Disk-cached data is only a fallback while Anafarg is unreachable.
	fresh := s.live && s.rng == rng && time.Since(s.lastAt) < w.c.interval
	backoff := s.err != nil && time.Since(s.failedAt) < 10*time.Second && s.rng == rng
	if s.fetching || (!force && (fresh || backoff)) {
		s.mu.Unlock()
		return
	}
	s.fetching = true
	s.mu.Unlock()
	// The fetch runs without s.mu, so screens keep drawing the last view
	// and the wall keeps planning while Anafarg is slow.
	fctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	q := w.c.query(s.vars, width)
	if rng != "" {
		q.Set("range", rng)
	}
	var d render.Dashboard
	err := w.c.getJSON(fctx, s.base+"/dashboard.json?"+q.Encode(), &d)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fetching = false
	if err != nil {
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

	current, force := view{-1, -1}, false
	lastW, lastH := 0, 0
	var shown *image.RGBA
	lastBar := -1
	for {
		now := time.Now()
		if len(w.sources) == 0 {
			return
		}
		width, height := out.Size()
		if _, isWindow := out.(*Window); !isWindow {
			if w.c.width > 0 {
				width = w.c.width
			}
			if w.c.height > 0 {
				height = w.c.height
			}
		}
		if width <= 0 || height <= 0 {
			// Not configured yet: wait for the output's real size.
			select {
			case <-ctx.Done():
				return
			case <-out.Closed():
				return
			case <-out.Changed():
			case <-time.After(time.Second):
			}
			continue
		}
		scale := scaleFor()
		w.mu.Lock()
		ws.lw, ws.lh = float64(width)/scale, float64(height)/scale
		w.mu.Unlock()
		if width != lastW || height != lastH {
			lastW, lastH = width, height
			slog.Info("screen size", "screen", id, "width", width, "height", height, "scale", scale)
		}
		v, rotating, slotStart, slotEnd := w.assignment(id, now)
		s := w.sources[v.src]
		redraw := v != current || shown == nil || w.c.fps > 0
		if v.src != current.src || force {
			w.refresh(ctx, s, int(float64(width)/scale), force)
			force, redraw = false, true
		}
		current = v
		if redraw {
			s.mu.Lock()
			shown = w.c.draw(s, width, height, scale, v.page)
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
			rng := w.currentRange()
			s.mu.Lock()
			stale := s.last != nil && s.rng != rng
			s.mu.Unlock()
			force = force || stale
		}
	}
}

// draw renders page of the last good view of s, marked offline when the latest
// fetch failed. Callers hold s.mu. The frames keep their original time
// range, so the axis stays frozen at the last data rather than implying
// fresh samples.
func (c *config) draw(s *source, w, h int, scale float64, page int) *image.RGBA {
	lw, lh := float64(w)/scale, float64(h)/scale
	o := c.options()
	if s.last == nil {
		d := &render.Dashboard{Title: titleWithHost("Waiting for Anafarg", s.host), Banner: "No data yet: " + errText(s.err)}
		return render.DashboardImage(d, lw, lh, scale, 0, o)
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
	return render.DashboardImage(&d, lw, lh, scale, page, o)
}
