package render

import (
	"github.com/codemowers/anafarg/internal/frame"
	"strings"
)

// Hyperlinks affect SVG text only; raster layout and painting remain shared.
type instanceCanvas struct {
	Canvas
	urls map[string]string
}

func (c instanceCanvas) Text(x, y float64, text string, size float64, fill string, anchor Anchor, weight Weight) {
	target := ""
	for instance, rawURL := range c.urls {
		match := strings.Contains(text, instance)
		if !match && strings.HasSuffix(text, "…") {
			prefix := strings.TrimSuffix(text, "…")
			match = len(prefix) >= 6 && strings.HasPrefix(instance, prefix)
		}
		if !match {
			continue
		}
		href := frame.ExporterURL(rawURL)
		if href == "" {
			continue
		}
		if target != "" && target != href {
			target = ""
			break
		}
		target = href
	}
	if link, ok := c.Canvas.(interface{ Link(string) }); ok && target != "" {
		link.Link(target)
		c.Canvas.Text(x, y, text, size, fill, anchor, weight)
		c.Canvas.End()
		return
	}
	c.Canvas.Text(x, y, text, size, fill, anchor, weight)
}
