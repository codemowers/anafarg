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
		{"https://a.example/d/tok", "https://a.example/d/tok", ""},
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

func TestPlanKeepsDashboardsTogether(t *testing.T) {
	str := func(turns [][]view) string {
		var b strings.Builder
		for _, turn := range turns {
			b.WriteString("|")
			for _, v := range turn {
				b.WriteString(string(rune('a'+v.src)) + string(rune('1'+v.page)))
			}
		}
		return b.String()
	}
	cases := []struct {
		pages   []int
		screens int
		want    string
	}{
		// One screen: every page in turn.
		{[]int{3, 1}, 1, "|a1|a2|a3|b1"},
		// Two screens: a 3-page dashboard repeats its first page rather than
		// sharing its last turn; small dashboards share a turn.
		{[]int{3, 1, 1}, 2, "|a1a2|a3a1|b1c1"},
		// A small dashboard that does not fit the leftover starts a turn,
		// and a part-empty turn repeats its own views.
		{[]int{1, 2, 1}, 2, "|a1a1|b1b2|c1c1"},
		{[]int{1, 1, 1}, 3, "|a1b1c1"},
		{[]int{2, 2}, 3, "|a1a2a1|b1b2b1"},
	}
	for _, tc := range cases {
		if got := str(plan(tc.pages, tc.screens)); got != tc.want {
			t.Errorf("plan(%v, %d) = %s, want %s", tc.pages, tc.screens, got, tc.want)
		}
	}
}

func TestAssignFollowsTheClock(t *testing.T) {
	turns := plan([]int{3, 1, 1}, 2) // |a1a2|a3a1|b1c1
	at := func(slot int64) time.Time { return time.Unix(slot*60, 0) }
	if v, rotating, _, _ := assign(1, turns, 0, at(1), time.Minute); v != (view{0, 0}) || !rotating {
		t.Fatalf("slot 1 screen 1: %+v %v", v, rotating)
	}
	if v, _, _, _ := assign(0, turns, 0, at(3), time.Minute); v != (view{0, 0}) {
		t.Fatalf("turns wrap: %+v", v)
	}
	if v, _, _, _ := assign(0, turns, -1, at(0), time.Minute); v != (view{1, 0}) {
		t.Fatalf("offset -1 wraps back: %+v", v)
	}
	if _, rotating, _, _ := assign(0, plan([]int{1, 1}, 2), 0, at(0), time.Minute); rotating {
		t.Fatal("one turn does not rotate")
	}
	_, _, start, end := assign(0, turns, 0, time.Unix(90, 0), time.Minute)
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
