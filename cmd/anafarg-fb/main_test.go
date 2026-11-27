package main

import (
	"flag"
	"image"
	"strings"
	"testing"
	"time"
)

func TestBase(t *testing.T) {
	cases := []struct{ in, base, vars string }{
		{"https://a.example/public/-/lab/", "https://a.example/public/-/lab", ""},
		{"https://a.example/d/tok/legacy", "https://a.example/d/tok", ""},
		{"https://a.example/dashboards/ns?var-namespace=monitoring&range=6h&x=1", "https://a.example/api/v1/dashboards/ns", "range=6h&var-namespace=monitoring"},
	}
	for _, tc := range cases {
		b, q, err := base(tc.in)
		if err != nil || b != tc.base || q.Encode() != tc.vars {
			t.Fatalf("%s: got %q %q %v", tc.in, b, q.Encode(), err)
		}
	}
	if _, _, err := base("https://a.example/explore"); err == nil {
		t.Fatal("expected an error for a non-dashboard link")
	}
	c := &config{vars: multiFlag{"node=a", "namespace=x"}}
	_, own, _ := base("https://a.example/dashboards/ns?var-namespace=y")
	q := c.query(own, 100)
	if q.Get("var-namespace") != "y" || q.Get("var-node") != "a" {
		t.Fatalf("a link's own variables must win: %v", q.Encode())
	}
}

func TestProgress(t *testing.T) {
	c := &config{theme: "dark"}
	frame := image.NewRGBA(image.Rect(0, 0, 100, 50))
	img := c.withProgress(frame, 40, 1)
	filled, track := img.RGBAAt(10, 49), img.RGBAAt(90, 49)
	if filled == track || img.RGBAAt(10, 40) != frame.RGBAAt(10, 40) {
		t.Fatal("expected a filled bar on the bottom rows only")
	}
	if frame.RGBAAt(10, 49).A != 0 {
		t.Fatal("the cached frame must not be modified")
	}
}

func TestAssignDealsRoundRobin(t *testing.T) {
	at := func(slot int64) time.Time { return time.Unix(slot*60, 0) }
	// 2 screens, 3 dashboards: dealt 0,1 then 2,0 then 1,2.
	want := [][2]int{{0, 1}, {2, 0}, {1, 2}}
	for k, pair := range want {
		for i := 0; i < 2; i++ {
			idx, rotating, _, _ := assign(i, 2, 3, 0, at(int64(k)), time.Minute)
			if idx != pair[i] || !rotating {
				t.Fatalf("slot %d screen %d: got %d (rotating %v), want %d", k, i, idx, rotating, pair[i])
			}
		}
	}
	// As many screens as dashboards: each keeps its own, no rotation.
	for k := int64(0); k < 3; k++ {
		for i := 0; i < 3; i++ {
			if idx, rotating, _, _ := assign(i, 3, 3, 0, at(k), time.Minute); idx != i || rotating {
				t.Fatalf("3x3 slot %d screen %d: %d %v", k, i, idx, rotating)
			}
		}
	}
	// Left/Right offsets wrap both ways.
	if idx, _, _, _ := assign(0, 1, 3, -1, at(0), time.Minute); idx != 2 {
		t.Fatalf("offset -1: %d", idx)
	}
	// Slots align to the clock, so every machine agrees on the boundary.
	_, _, start, end := assign(0, 1, 2, 0, time.Unix(90, 0), time.Minute)
	if start.Unix() != 60 || end.Unix() != 120 {
		t.Fatalf("slot %v-%v", start, end)
	}
}

func TestReproducible(t *testing.T) {
	fs := flag.CommandLine
	if fs.Lookup("var") == nil {
		fs.Var(&multiFlag{}, "var", "")
		fs.Bool("windowed", false, "")
	}
	got := reproducible("/usr/local/bin/anafarg-fb", []string{"-discover", "-contexts", "a,b", "--kubectl=/opt/kubectl", "-windowed", "-var", "node=it's"}, []string{"https://a.example/d/abc/"})
	want := "/usr/local/bin/anafarg-fb \\\n  -windowed \\\n  -var 'node=it'\\''s' \\\n  -url https://a.example/d/abc/"
	if got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestParseLinks(t *testing.T) {
	links, err := parseLinks("lab", []byte(`{"items":[
		{"kind":"ClusterDashboardLink","metadata":{"name":"wall"},"spec":{"dashboardRef":{"name":"cluster"}},"status":{"url":"https://a.example/d/x/","charts":"15/15","conditions":[{"type":"Ready","status":"True"}]}},
		{"kind":"DashboardLink","metadata":{"name":"bad","namespace":"team"},"spec":{"dashboardRef":{"name":"cluster"}},"status":{"url":"https://a.example/d/y/","conditions":[{"type":"Ready","status":"False","message":"Not shareable"}]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	urls := printDiscovery(&out, "anafarg-fb", nil, links, []string{"other: no Anafarg link resources"})
	if len(urls) != 1 || urls[0] != "https://a.example/d/x/" {
		t.Fatalf("urls: %v", urls)
	}
	if !strings.Contains(out.String(), "# skipped lab DashboardLink team/bad: Not shareable") || !strings.HasSuffix(out.String(), "anafarg-fb \\\n  -url https://a.example/d/x/\n") {
		t.Fatalf("output:\n%s", out.String())
	}
}
