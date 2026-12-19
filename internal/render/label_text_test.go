package render

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/image/font"
)

func TestSQLLabelPresentation(t *testing.T) {
	for _, s := range []string{"insert into realm avlues ($1, $2)", "  /* pgwatch generate */\nSELECT 1", "-- generated\nSELECT 1", "query=SELECT * FROM t", "db · SELECT * FROM t"} {
		compact, weight := textPresentation(s, Regular)
		if weight != Mono || strings.Contains(compact, "\n") {
			t.Fatalf("not compact code: %q, %v", compact, weight)
		}
		want := fixedFloat(font.MeasureString(Face(11, Mono), compact))
		if got := Measure(s, 11, Regular); got != want {
			t.Fatalf("measurement %v != mono %v", got, want)
		}
		svg := NewSVG(500, 40, nil)
		svg.Text(0, 20, s, 11, "#fff", Start, Regular)
		if !strings.Contains(string(svg.Bytes()), `font-family="JetBrains Mono`) {
			t.Fatal("SVG did not select mono")
		}
		actual, expected := NewRaster(500, 40, 1), NewRaster(500, 40, 1)
		actual.Text(0, 20, s, 11, "#fff", Start, Regular)
		expected.Text(0, 20, compact, 11, "#fff", Start, Mono)
		if !bytes.Equal(actual.Img.Pix, expected.Img.Pix) {
			t.Fatal("raster presentation differs")
		}
	}
	for _, s := range []string{"selected", "insert_count", "database is healthy", "query latency"} {
		_, weight := textPresentation(s, Regular)
		if weight != Regular {
			t.Fatalf("false SQL detection: %q", s)
		}
	}
}

func TestCodePreviewWidthAndIdentity(t *testing.T) {
	a := "/* pgwatch generate */ SELECT " + strings.Repeat("列, ", 200) + "a"
	b := a[:len(a)-1] + "b"
	for _, width := range []float64{1, 80, 120, 250, 600} {
		preview := Ellipsize(a, 11, Regular, width)
		if Measure(preview, 11, Regular) > width {
			t.Fatalf("preview exceeds %vpx: %q", width, preview)
		}
		if preview != "" && (!strings.Contains(preview, "… #") || preview == Ellipsize(b, 11, Regular, width)) {
			t.Fatalf("ambiguous preview: %q", preview)
		}
	}
	if labelID("hello") != "4f9f2cab" {
		t.Fatal("browser/native label IDs differ")
	}
	svg := NewSVG(500, 40, nil)
	svg.Text(0, 20, "SELECT '<script>'", 11, "#fff", Start, Regular)
	if strings.Contains(string(svg.Bytes()), "<script>") {
		t.Fatal("unescaped SQL")
	}
}

func TestLongLegendLabelsPackIntoRows(t *testing.T) {
	items := make([]legendItem, 6)
	for i := range items {
		items[i] = legendItem{name: "SELECT " + strings.Repeat("column, ", 100), value: "12", color: "#fff"}
	}
	rows, hidden := legendLayout(items, 720, 2)
	if hidden != 0 || len(rows) != 2 || len(rows[0]) < 3 {
		t.Fatalf("long names consumed legend: rows=%v hidden=%d", rows, hidden)
	}
}
