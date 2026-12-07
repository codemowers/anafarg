package render

import (
	"testing"

	"github.com/codemowers/anafarg/internal/layout"
)

func tallDashboard() *Dashboard {
	var items []layout.Item
	for _, h := range []string{"CPU", "Memory", "Disks"} {
		items = append(items, layout.Item{Heading: h})
		for i := 0; i < 2; i++ {
			items = append(items, layout.Item{ID: h + string(rune('a'+i)), Height: 200})
		}
	}
	return &Dashboard{Title: "t", Layout: items}
}

func TestPaginateKeepsSectionsTogether(t *testing.T) {
	d := tallDashboard()
	// Each section is 30 + 200 + 16 + 200 = 446 high; a 720 screen has
	// 720-56-16 = 648 available, so one section per page.
	p := Paginate(d, 400, 720)
	if p.Fit != 1 || len(p.Pages) != 3 {
		t.Fatalf("fit %v, %d pages", p.Fit, len(p.Pages))
	}
	for i, page := range p.Pages {
		if page[0].Heading == "" || page[0].Y != 0 || len(page) != 3 {
			t.Fatalf("page %d: %+v", i, page)
		}
	}
}

func TestPaginateFitsOrShrinks(t *testing.T) {
	d := tallDashboard()
	if p := Paginate(d, 400, 0); len(p.Pages) != 1 {
		t.Fatal("height 0 is the natural single page")
	}
	natural := DashboardHeight(d, 400)
	if p := Paginate(d, 400, natural); len(p.Pages) != 1 || p.Fit != 1 {
		t.Fatalf("fits: %+v", p)
	}
	if p := Paginate(d, 400, natural*0.9); len(p.Pages) != 1 || p.Fit < MinFit || p.Fit >= 1 {
		t.Fatalf("slightly too tall should shrink: fit %v pages %d", p.Fit, len(p.Pages))
	}
}

func TestPaginateSplitsTallSection(t *testing.T) {
	d := &Dashboard{Layout: []layout.Item{{Heading: "Big"}, {ID: "a", Height: 300}, {ID: "b", Height: 300}, {ID: "c", Height: 900}}}
	p := Paginate(d, 400, 500) // 428 available
	if len(p.Pages) != 3 {
		t.Fatalf("%d pages", len(p.Pages))
	}
	if p.Pages[0][0].Heading != "Big" || p.Pages[0][1].ID != "a" {
		t.Fatalf("heading must stay with its first line: %+v", p.Pages[0])
	}
	last := p.Pages[2][0]
	if last.ID != "c" || last.H > 428+1e-6 || p.Pages[0][1].H <= 300 {
		t.Fatalf("an over-tall line is squeezed onto its own page: %+v", last)
	}
}

func TestDashboardImagePageWraps(t *testing.T) {
	d := tallDashboard()
	a := DashboardImage(d, 400, 720, 1, 0, Options{Theme: ThemeByName("dark")})
	b := DashboardImage(d, 400, 720, 1, 3, Options{Theme: ThemeByName("dark")})
	if string(a.Pix) != string(b.Pix) {
		t.Fatal("page 3 of 3 pages wraps to page 0")
	}
}
