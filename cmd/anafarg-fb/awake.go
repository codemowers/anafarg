package main

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"syscall"

	"github.com/neurlang/wayland/wl"
)

// Keeping local screens on (-keep-awake). A wall screen must not blank or
// lock while it shows dashboards, so the helper blocks the screensaver for
// its own monitors: under Wayland each window carries an idle inhibitor
// (idle-inhibit-unstable-v1, honoured while the window is visible), with
// gnome-session-inhibit as the fallback for compositors without it; on a
// framebuffer, console blanking and powerdown are switched off. With only
// network screens (-output none) the helper is a proxy and blocks nothing.

// idleInhibitManager is zwp_idle_inhibit_manager_v1: request 0 destroys
// it, request 1 creates an inhibitor for a surface. It has no events.
type idleInhibitManager struct{ wl.BaseProxy }

func (p *idleInhibitManager) Dispatch(*wl.Event) {}

func (p *idleInhibitManager) createInhibitor(s *wl.Surface) (*idleInhibitor, error) {
	ret := &idleInhibitor{}
	p.Context().Register(ret)
	return ret, p.Context().SendRequest(p, 1, ret, s)
}

// idleInhibitor is zwp_idle_inhibitor_v1: idle is inhibited while its
// surface is visible, until request 0 destroys it.
type idleInhibitor struct{ wl.BaseProxy }

func (p *idleInhibitor) Dispatch(*wl.Event) {}

func (p *idleInhibitor) destroy() error { return p.Context().SendRequest(p, 0) }

func bindIdleInhibitManager(r *wl.Registry, name uint32) *idleInhibitManager {
	ctx, _ := wl.GetUserData[wl.Context](r)
	m := &idleInhibitManager{}
	ctx.Register(m)
	_ = r.Bind(name, "zwp_idle_inhibit_manager_v1", 1, m)
	return m
}

// keepWaylandAwake makes sure the windows' inhibitors work, or falls back
// to inhibiting idle through the GNOME session until ctx ends.
func keepWaylandAwake(ctx context.Context, d *Display) {
	if d.idleManager != nil {
		slog.Info("keeping screens on", "via", "wayland idle-inhibit")
		return
	}
	inhibit, err := exec.LookPath("gnome-session-inhibit")
	if err != nil {
		slog.Warn("cannot keep screens on: the compositor lacks idle-inhibit and gnome-session-inhibit is not installed")
		return
	}
	cmd := exec.CommandContext(ctx, inhibit, "--inhibit", "idle", "--reason", "Anafarg wall", "--inhibit-only")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		slog.Warn("cannot keep screens on", "error", err)
		return
	}
	slog.Info("keeping screens on", "via", "gnome-session-inhibit")
	go func() { _ = cmd.Wait() }()
}

// keepConsoleAwake switches off console blanking and VESA powerdown and
// unblanks the screen, through the console escapes setterm uses: ESC [9;0]
// (blank timeout), ESC [14;0] (powerdown) and ESC [13] (unblank).
func keepConsoleAwake() {
	for _, tty := range []string{"/dev/tty0", "/dev/tty"} {
		f, err := os.OpenFile(tty, os.O_WRONLY, 0)
		if err != nil {
			continue
		}
		_, err = f.WriteString("\x1b[9;0]\x1b[14;0]\x1b[13]")
		f.Close()
		if err == nil {
			slog.Info("keeping screens on", "via", "console "+tty)
			return
		}
	}
	slog.Warn("cannot keep the console from blanking: no writable /dev/tty0 (join the tty group) or controlling terminal")
}

// inhibitWindow gives a window its idle inhibitor when the compositor
// supports them.
func (d *Display) inhibitWindow(s *wl.Surface) *idleInhibitor {
	if d.idleManager == nil || !d.keepAwake {
		return nil
	}
	in, err := d.idleManager.createInhibitor(s)
	if err != nil {
		slog.Warn("idle inhibitor", "error", err)
		return nil
	}
	return in
}
