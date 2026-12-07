package main

import (
	"context"
	"testing"
	"time"
)

func TestRegisterReplacesScreen(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w := &wall{c: &config{interval: time.Minute}, screens: map[string]*wallScreen{}}
	v := &netServer{w: w, ctx: ctx, outputs: map[string]*netOutput{}}
	defer func() {
		cancel()
		w.wg.Wait()
	}()
	old := newNetOutput("png:lobby", 640, 480, 1)
	v.register("lobby", old)
	replacement := newNetOutput("png:lobby", 800, 600, 1)
	v.register("lobby", replacement)
	select {
	case <-old.Closed():
	default:
		t.Fatal("replaced screen remains open")
	}
	// A previous stream may finish after its replacement has registered.
	v.unregister("lobby", old)
	if v.outputs["lobby"] != replacement {
		t.Fatal("old screen cleanup removed the replacement")
	}
	select {
	case <-replacement.Closed():
		t.Fatal("replacement was closed by old screen cleanup")
	default:
	}
}
