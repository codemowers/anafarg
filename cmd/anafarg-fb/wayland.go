package main

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/neurlang/wayland/wl"
	"github.com/neurlang/wayland/wlclient"
	"github.com/neurlang/wayland/xdg"
	"golang.org/x/sys/unix"
)

// Display is one Wayland connection: it owns the globals, the seat and one
// Window per monitor the helper uses. There are no decorations: a windowed
// Window is a plain borderless surface the compositor places and sizes. It
// is pure Go: the protocol runs over the compositor's Unix socket and
// buffers are memfd shared memory.
type Display struct {
	display    *wl.Display
	registry   *wl.Registry
	compositor *wl.Compositor
	shm        *wl.Shm
	wmBase     *xdg.WmBase

	seat     *wl.Seat
	keyboard *wl.Keyboard
	pointer  *wl.Pointer

	// idleManager is the compositor's idle inhibitor factory, if any;
	// with keepAwake every window gets an inhibitor.
	idleManager *idleInhibitManager
	keepAwake   bool

	mu      sync.Mutex
	outputs map[*wl.Output]*outputInfo
	windows map[*wl.Surface]*Window
	focus   *Window // keyboard focus
	hover   *Window // under the pointer

	closed    chan struct{}
	closeOnce sync.Once
	err       error
}

// outputInfo is what a wl_output reports: name, physical size, mode and
// scale.
type outputInfo struct {
	name, description string
	mmWidth           int32
	pxWidth, pxHeight int32
	factor            int32
}

// Window shows one screen's frames in an xdg-shell toplevel, fullscreen on
// its monitor unless windowed.
type Window struct {
	d          *Display
	name       string
	target     *wl.Output // monitor to fill; nil lets the compositor choose
	surface    *wl.Surface
	xdgSurface *xdg.Surface
	toplevel   *xdg.Toplevel

	mu sync.Mutex
	// Outputs the surface is on; scale follows them.
	on     map[*wl.Output]bool
	width  int
	height int
	// Windowed size, restored when leaving fullscreen.
	windowW, windowH int
	fullscreen       bool
	configured       bool
	buffers          [2]*shmBuffer
	// Pointer position in surface pixels, and until when the exit button
	// shows after the pointer last moved.
	px, py    float64
	exitUntil time.Time
	exitTimer *time.Timer

	changed   chan struct{}
	closed    chan struct{}
	closeOnce sync.Once
	nav       chan int
	rangeKey  chan int
}

type shmBuffer struct {
	buffer        *wl.Buffer
	data          []byte
	width, height int
	busy          bool
}

func (b *shmBuffer) HandleBufferRelease(wl.BufferReleaseEvent) { b.busy = false }

// ConnectWayland connects to $WAYLAND_DISPLAY and learns the monitors.
func ConnectWayland() (*Display, error) {
	conn, err := wlclient.DisplayConnect(nil)
	if err != nil {
		return nil, fmt.Errorf("connect to Wayland: %w", err)
	}
	d := &Display{display: conn, outputs: map[*wl.Output]*outputInfo{}, windows: map[*wl.Surface]*Window{}, closed: make(chan struct{})}
	if d.registry, err = conn.GetRegistry(); err != nil {
		return nil, err
	}
	wlclient.RegistryAddListener(d.registry, d)
	if err := wlclient.DisplayRoundtrip(conn); err != nil {
		return nil, err
	}
	// A second roundtrip delivers the wl_output names, geometry, modes and
	// scales.
	if err := wlclient.DisplayRoundtrip(conn); err != nil {
		return nil, err
	}
	if d.compositor == nil || d.shm == nil || d.wmBase == nil {
		return nil, errors.New("compositor lacks wl_compositor, wl_shm or xdg_wm_base")
	}
	go d.dispatch()
	return d, nil
}

// Monitor is one connected output.
type Monitor struct {
	Name, Description string
	Width, Height     int
	output            *wl.Output
}

// Monitors lists the connected outputs by name.
func (d *Display) Monitors() []Monitor {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []Monitor
	for o, info := range d.outputs {
		name := info.name
		if name == "" {
			name = fmt.Sprintf("output-%d", len(out)+1)
		}
		out = append(out, Monitor{Name: name, Description: info.description, Width: int(info.pxWidth), Height: int(info.pxHeight), output: o})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// SelectMonitors picks monitors by a -screens value: all, or a comma
// separated list of names.
func (d *Display) SelectMonitors(spec string) ([]Monitor, error) {
	all := d.Monitors()
	if spec == "" || spec == "all" {
		return all, nil
	}
	byName := map[string]Monitor{}
	for _, m := range all {
		byName[m.Name] = m
	}
	var out []Monitor
	for _, name := range strings.Split(spec, ",") {
		m, ok := byName[strings.TrimSpace(name)]
		if !ok {
			return nil, fmt.Errorf("no monitor %q (have %s)", name, monitorNames(all))
		}
		out = append(out, m)
	}
	return out, nil
}

func monitorNames(ms []Monitor) string {
	var names []string
	for _, m := range ms {
		names = append(names, m.Name)
	}
	return strings.Join(names, ", ")
}

// OpenWindow maps a window: fullscreen on m, or windowed at the fallback
// size (m is then ignored).
func (d *Display) OpenWindow(m *Monitor, fullscreen bool, fallbackW, fallbackH int) (*Window, error) {
	w := &Window{d: d, width: fallbackW, height: fallbackH, windowW: fallbackW, windowH: fallbackH,
		on: map[*wl.Output]bool{}, fullscreen: fullscreen,
		changed: make(chan struct{}, 1), closed: make(chan struct{}), nav: make(chan int, 4), rangeKey: make(chan int, 4)}
	w.name = "window"
	if m != nil {
		w.name, w.target = m.Name, m.output
	}
	var err error
	if w.surface, err = d.compositor.CreateSurface(); err != nil {
		return nil, err
	}
	d.mu.Lock()
	d.windows[w.surface] = w
	d.mu.Unlock()
	wlclient.SurfaceAddListener(w.surface, w.enterOutput, w.leaveOutput)
	d.inhibitWindow(w.surface)
	if w.xdgSurface, err = d.wmBase.GetSurface(w.surface); err != nil {
		return nil, err
	}
	w.xdgSurface.AddListener(w)
	if w.toplevel, err = w.xdgSurface.GetToplevel(); err != nil {
		return nil, err
	}
	xdg.ToplevelAddListener(w.toplevel, w)
	_ = w.toplevel.SetTitle("Anafarg " + w.name)
	_ = w.toplevel.SetAppId("anafarg")
	if fullscreen {
		if err := w.toplevel.SetFullscreen(w.target); err != nil {
			return nil, err
		}
	}
	if err := w.surface.Commit(); err != nil {
		return nil, err
	}
	return w, nil
}

func (d *Display) dispatch() {
	for {
		err := wlclient.DisplayDispatch(d.display)
		if err != nil && !errors.Is(err, wl.ErrContextRunProxyNil) {
			d.mu.Lock()
			d.err = err
			d.mu.Unlock()
			d.Close()
			return
		}
	}
}

// Closed is closed when Esc is pressed or the connection fails.
func (d *Display) Closed() <-chan struct{} { return d.closed }

// Close closes every window and the connection.
func (d *Display) Close() error {
	d.closeOnce.Do(func() {
		close(d.closed)
		d.mu.Lock()
		for _, w := range d.windows {
			w.closeOnce.Do(func() { close(w.closed) })
		}
		d.mu.Unlock()
	})
	return nil
}

func (d *Display) HandleRegistryGlobal(ev wl.RegistryGlobalEvent) {
	switch ev.Interface {
	case "wl_compositor":
		// Version 3 adds set_buffer_scale for sharp HiDPI rendering.
		d.compositor = wlclient.RegistryBindCompositorInterface(d.registry, ev.Name, min(ev.Version, 4))
	case "wl_output":
		// Version 4 adds the connector name (DP-1, HDMI-A-1).
		o := wlclient.RegistryBindOutputInterface(d.registry, ev.Name, min(ev.Version, 4))
		info := &outputInfo{factor: 1}
		d.mu.Lock()
		d.outputs[o] = info
		d.mu.Unlock()
		l := &outputListener{info: info}
		wlclient.OutputAddListener(o, l)
		if ev.Version >= 4 {
			o.AddNameHandler(l)
			o.AddDescriptionHandler(l)
		}
	case "wl_shm":
		d.shm = wlclient.RegistryBindShmInterface(d.registry, ev.Name, 1)
	case "xdg_wm_base":
		d.wmBase = wlclient.RegistryBindWmBaseInterface(d.registry, ev.Name, 1)
		xdg.WmBaseAddListener(d.wmBase, d)
	case "wl_seat":
		d.seat = wlclient.RegistryBindSeatInterface(d.registry, ev.Name, 1)
		wlclient.SeatAddListener(d.seat, d)
	case "zwp_idle_inhibit_manager_v1":
		d.idleManager = bindIdleInhibitManager(d.registry, ev.Name)
	}
}

func (d *Display) HandleRegistryGlobalRemove(wl.RegistryGlobalRemoveEvent) {}

func (d *Display) HandleWmBasePing(ev xdg.WmBasePingEvent) { _ = d.wmBase.Pong(ev.Serial) }

type outputListener struct{ info *outputInfo }

func (l *outputListener) HandleOutputGeometry(ev wl.OutputGeometryEvent) {
	l.info.mmWidth = ev.PhysicalWidth
}

func (l *outputListener) HandleOutputMode(ev wl.OutputModeEvent) {
	if ev.Flags&wl.OutputModeCurrent != 0 {
		l.info.pxWidth, l.info.pxHeight = ev.Width, ev.Height
	}
}

func (l *outputListener) HandleOutputScale(ev wl.OutputScaleEvent) {
	if ev.Factor > 0 {
		l.info.factor = ev.Factor
	}
}

func (l *outputListener) HandleOutputName(ev wl.OutputNameEvent) { l.info.name = ev.Name }

func (l *outputListener) HandleOutputDescription(ev wl.OutputDescriptionEvent) {
	l.info.description = ev.Description
}

func (l *outputListener) HandleOutputDone(wl.OutputDoneEvent) {}

// Keyboard: Wayland sends evdev key codes, so no keymap is needed.
const (
	keyEsc   = 1
	keyF     = 33
	keyLeft  = 105
	keyRight = 106
	key1     = 2 // KEY_1 … KEY_9 are 2 … 10
	key9     = 10
)

func (d *Display) HandleSeatCapabilities(ev wl.SeatCapabilitiesEvent) {
	if ev.Capabilities&wl.SeatCapabilityPointer != 0 && d.pointer == nil {
		if p, err := d.seat.GetPointer(); err == nil {
			d.pointer = p
			wlclient.PointerAddListener(p, &pointerListener{d: d})
		}
	}
	if ev.Capabilities&wl.SeatCapabilityKeyboard != 0 && d.keyboard == nil {
		if kb, err := d.seat.GetKeyboard(); err == nil {
			d.keyboard = kb
			wlclient.KeyboardAddListener(kb, d)
		}
	}
}

func (d *Display) HandleSeatName(wl.SeatNameEvent) {}

func (d *Display) HandleKeyboardKeymap(ev wl.KeyboardKeymapEvent) {
	if ev.Fd != 0 {
		_ = unix.Close(int(ev.Fd)) // the keymap is not needed
	}
}

// Keys act on the window with keyboard focus.
func (d *Display) HandleKeyboardEnter(ev wl.KeyboardEnterEvent) {
	d.mu.Lock()
	d.focus = d.windows[ev.Surface]
	d.mu.Unlock()
}

func (d *Display) HandleKeyboardLeave(wl.KeyboardLeaveEvent) {
	d.mu.Lock()
	d.focus = nil
	d.mu.Unlock()
}

func (d *Display) HandleKeyboardModifiers(wl.KeyboardModifiersEvent)   {}
func (d *Display) HandleKeyboardRepeatInfo(wl.KeyboardRepeatInfoEvent) {}

// HandleKeyboardKey: Esc quits everything; F, Left/Right and 1-9 act on the
// focused window.
func (d *Display) HandleKeyboardKey(ev wl.KeyboardKeyEvent) {
	if ev.State != wl.KeyboardKeyStatePressed {
		return
	}
	if ev.Key == keyEsc {
		d.Close()
		return
	}
	d.mu.Lock()
	w := d.focus
	d.mu.Unlock()
	if w == nil {
		return
	}
	switch {
	case ev.Key == keyF:
		w.toggleFullscreen()
	case ev.Key == keyLeft:
		send(w.nav, -1)
	case ev.Key == keyRight:
		send(w.nav, 1)
	case ev.Key >= key1 && ev.Key <= key9:
		send(w.rangeKey, int(ev.Key-key1)+1)
	}
}

// send drops the event when the screen loop is busy.
func send(ch chan int, v int) {
	select {
	case ch <- v:
	default:
	}
}

// pointerListener: windows have no title bar, so pressing the left button
// anywhere starts a compositor-managed move; a double click toggles
// fullscreen like F. Moving the pointer shows an exit button in the
// top-right corner of the window under it for exitShow; clicking it quits
// like Esc.
type pointerListener struct {
	d        *Display
	lastDown uint32 // time of the last left press, ms
}

const btnLeft = 0x110 // BTN_LEFT from linux/input-event-codes.h

func (p *pointerListener) HandlePointerEnter(ev wl.PointerEnterEvent) {
	p.d.mu.Lock()
	w := p.d.windows[ev.Surface]
	p.d.hover = w
	p.d.mu.Unlock()
	if w != nil {
		w.pointerAt(float64(ev.SurfaceX), float64(ev.SurfaceY))
	}
}

func (p *pointerListener) HandlePointerMotion(ev wl.PointerMotionEvent) {
	p.d.mu.Lock()
	w := p.d.hover
	p.d.mu.Unlock()
	if w != nil {
		w.pointerAt(float64(ev.SurfaceX), float64(ev.SurfaceY))
	}
}

func (p *pointerListener) HandlePointerButton(ev wl.PointerButtonEvent) {
	if ev.Button != btnLeft || ev.State != wl.PointerButtonStatePressed {
		return
	}
	p.d.mu.Lock()
	w := p.d.hover
	p.d.mu.Unlock()
	if w == nil {
		return
	}
	if w.onExit() {
		p.d.Close()
		return
	}
	if p.lastDown != 0 && ev.Time-p.lastDown < 400 {
		p.lastDown = 0
		w.toggleFullscreen()
		return
	}
	p.lastDown = ev.Time
	_ = w.toplevel.Move(p.d.seat, ev.Serial)
}

func (p *pointerListener) HandlePointerLeave(wl.PointerLeaveEvent)               {}
func (p *pointerListener) HandlePointerAxis(wl.PointerAxisEvent)                 {}
func (p *pointerListener) HandlePointerFrame(wl.PointerFrameEvent)               {}
func (p *pointerListener) HandlePointerAxisSource(wl.PointerAxisSourceEvent)     {}
func (p *pointerListener) HandlePointerAxisStop(wl.PointerAxisStopEvent)         {}
func (p *pointerListener) HandlePointerAxisDiscrete(wl.PointerAxisDiscreteEvent) {}
func (p *pointerListener) HandlePointerAxisValue120(wl.PointerAxisValue120Event) {}

// ---------- Window ----------

const (
	exitShow   = 3 * time.Second
	exitSize   = 44 // surface pixels
	exitMargin = 12
)

// pointerAt records the pointer position and shows the exit button; the
// screen redraws when the button appears and when it hides again.
func (w *Window) pointerAt(x, y float64) {
	w.mu.Lock()
	w.px, w.py = x, y
	visible := time.Now().Before(w.exitUntil)
	w.exitUntil = time.Now().Add(exitShow)
	if w.exitTimer == nil {
		w.exitTimer = time.AfterFunc(exitShow+50*time.Millisecond, w.signal)
	} else {
		w.exitTimer.Reset(exitShow + 50*time.Millisecond)
	}
	w.mu.Unlock()
	if !visible {
		w.signal()
	}
}

// exitRect is the exit button in surface pixels. Callers hold w.mu.
func (w *Window) exitRect() image.Rectangle {
	x := w.width - exitMargin - exitSize
	return image.Rect(x, exitMargin, x+exitSize, exitMargin+exitSize)
}

// onExit reports whether the pointer is on the visible exit button.
func (w *Window) onExit() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return time.Now().Before(w.exitUntil) && image.Pt(int(w.px), int(w.py)).In(w.exitRect())
}

// drawExit draws the exit button into an XRGB8888 buffer of the given
// width at n device pixels per surface pixel: a dark translucent square
// with a white cross, lighter while the pointer is on it.
func drawExit(data []byte, width int, r image.Rectangle, n int, hot bool) {
	r = image.Rect(r.Min.X*n, r.Min.Y*n, r.Max.X*n, r.Max.Y*n)
	size := r.Dx()
	inset, thick := size*3/10, max(2, 3*n)
	keep, add := 40, 0 // percent of the background kept, and grey added
	if hot {
		keep, add = 30, 90
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := (y*width + x) * 4
			if i < 0 || i+3 >= len(data) || x >= width {
				continue
			}
			dx, dy := x-r.Min.X, y-r.Min.Y
			cross := dx >= inset && dx < size-inset && dy >= inset && dy < size-inset &&
				(abs(dx-dy) <= thick/2 || abs(dx+dy-(size-1)) <= thick/2)
			for c := 0; c < 3; c++ {
				if cross {
					data[i+c] = 0xff
				} else {
					data[i+c] = byte(int(data[i+c])*keep/100 + add)
				}
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// HandleToplevelConfigure records the size the compositor asks for. Zero
// means the client chooses: the windowed size, e.g. after leaving
// fullscreen.
func (w *Window) HandleToplevelConfigure(ev xdg.ToplevelConfigureEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	width, height := int(ev.Width), int(ev.Height)
	if width <= 0 || height <= 0 {
		width, height = w.windowW, w.windowH
	} else if !w.fullscreen {
		w.windowW, w.windowH = width, height
	}
	if width != w.width || height != w.height {
		w.width, w.height = width, height
		w.configured = false
	}
}

func (w *Window) HandleSurfaceConfigure(ev xdg.SurfaceConfigureEvent) {
	_ = w.xdgSurface.AckConfigure(ev.Serial)
	w.mu.Lock()
	first := !w.configured
	w.configured = true
	w.mu.Unlock()
	if first {
		w.signal()
	}
}

func (w *Window) HandleToplevelClose(xdg.ToplevelCloseEvent) {
	w.closeOnce.Do(func() { close(w.closed) })
}

// enterOutput and leaveOutput track the monitors showing the window; when
// it moves to a monitor of another density, the frame is redrawn.
func (w *Window) enterOutput(_ *wl.Surface, o *wl.Output) {
	w.mu.Lock()
	w.on[o] = true
	w.mu.Unlock()
	w.signal()
}

func (w *Window) leaveOutput(_ *wl.Surface, o *wl.Output) {
	w.mu.Lock()
	delete(w.on, o)
	w.mu.Unlock()
	w.signal()
}

func (w *Window) signal() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

func (w *Window) toggleFullscreen() {
	w.mu.Lock()
	w.fullscreen = !w.fullscreen
	full := w.fullscreen
	w.mu.Unlock()
	if full {
		_ = w.toplevel.SetFullscreen(w.target)
	} else {
		_ = w.toplevel.UnsetFullscreen()
	}
}

// relevant lists the outputs showing the window: those it entered, else
// its target monitor, else all of them. Callers hold w.mu.
func (w *Window) relevant() []*outputInfo {
	w.d.mu.Lock()
	defer w.d.mu.Unlock()
	var out []*outputInfo
	for o, info := range w.d.outputs {
		switch {
		case len(w.on) > 0:
			if w.on[o] {
				out = append(out, info)
			}
		case w.target != nil:
			if o == w.target {
				out = append(out, info)
			}
		default:
			out = append(out, info)
		}
	}
	return out
}

// bufferScale is the largest integer scale of the window's outputs:
// buffers carry that many device pixels per surface pixel so the
// compositor never upscales them. Callers hold w.mu.
func (w *Window) bufferScale() int {
	n := int32(1)
	for _, o := range w.relevant() {
		n = max(n, o.factor)
	}
	return int(n)
}

// ID names the screen for the wall: the monitor's connector name.
func (w *Window) ID() string { return w.name }

// Scale is device pixels per layout pixel on the window's monitor, from
// its physical size, at least the compositor's integer scale.
func (w *Window) Scale() float64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	best := float64(w.bufferScale())
	for _, o := range w.relevant() {
		if o.mmWidth > 0 && o.pxWidth > 0 {
			best = math.Max(best, scaleForDPI(float64(o.pxWidth)/(float64(o.mmWidth)/25.4)))
		}
	}
	return best
}

// Size reports the window size in device pixels, or zero until the
// compositor has configured it, so no frame is drawn at a guessed size.
func (w *Window) Size() (int, int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.configured {
		return 0, 0
	}
	n := w.bufferScale()
	return w.width * n, w.height * n
}

func (w *Window) Changed() <-chan struct{} { return w.changed }
func (w *Window) Closed() <-chan struct{}  { return w.closed }
func (w *Window) Nav() <-chan int          { return w.nav }
func (w *Window) RangeKey() <-chan int     { return w.rangeKey }

func (w *Window) Close() error {
	w.closeOnce.Do(func() { close(w.closed) })
	return nil
}

func (d *Display) newBuffer(width, height int) (*shmBuffer, error) {
	stride := width * 4
	size := stride * height
	fd, err := unix.MemfdCreate("anafarg", unix.MFD_CLOEXEC)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	if err := unix.Ftruncate(fd, int64(size)); err != nil {
		return nil, err
	}
	data, err := unix.Mmap(fd, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	pool, err := d.shm.CreatePool(uintptr(fd), int32(size))
	if err != nil {
		_ = unix.Munmap(data)
		return nil, err
	}
	buf, err := pool.CreateBuffer(0, int32(width), int32(height), int32(stride), wl.ShmFormatXrgb8888)
	_ = pool.Destroy()
	if err != nil {
		_ = unix.Munmap(data)
		return nil, err
	}
	b := &shmBuffer{buffer: buf, data: data, width: width, height: height}
	wlclient.BufferAddListener(buf, b)
	return b, nil
}

// Show draws img into a free buffer and commits it. Images are rendered
// at Size(); a stale size is cropped or padded until the next frame.
func (w *Window) Show(img image.Image) {
	w.mu.Lock()
	n := w.bufferScale()
	width, height, ok := w.width*n, w.height*n, w.configured
	exit, exitRect := time.Now().Before(w.exitUntil), w.exitRect()
	hot := exit && image.Pt(int(w.px), int(w.py)).In(exitRect)
	w.mu.Unlock()
	if !ok || width <= 0 || height <= 0 {
		return
	}
	var b *shmBuffer
	for i, cand := range w.buffers {
		if cand != nil && (cand.width != width || cand.height != height) && !cand.busy {
			_ = cand.buffer.Destroy()
			_ = unix.Munmap(cand.data)
			w.buffers[i], cand = nil, nil
		}
		if cand == nil {
			nb, err := w.d.newBuffer(width, height)
			if err != nil {
				slog.Warn("wayland buffer", "error", err)
				return
			}
			w.buffers[i] = nb
			cand = nb
		}
		if !cand.busy && cand.width == width && cand.height == height {
			b = cand
			break
		}
	}
	if b == nil {
		return // both buffers still on screen; the next tick redraws
	}
	rgba, isRGBA := img.(*image.RGBA)
	if !isRGBA {
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	bounds := rgba.Bounds()
	for i := range b.data {
		b.data[i] = 0
	}
	for y := 0; y < min(height, bounds.Dy()); y++ {
		src := rgba.Pix[y*rgba.Stride:]
		dst := b.data[y*width*4:]
		for x := 0; x < min(width, bounds.Dx()); x++ {
			// XRGB8888 little endian is B, G, R, X in memory.
			dst[x*4], dst[x*4+1], dst[x*4+2], dst[x*4+3] = src[x*4+2], src[x*4+1], src[x*4], 0xff
		}
	}
	if exit {
		drawExit(b.data, width, exitRect, n, hot)
	}
	b.busy = true
	if n > 1 {
		_ = w.surface.SetBufferScale(int32(n))
	}
	_ = w.surface.Attach(b.buffer, 0, 0)
	_ = w.surface.Damage(0, 0, int32(width/n), int32(height/n))
	_ = w.surface.Commit()
}
