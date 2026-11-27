package main

import (
	"fmt"
	"image"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Framebuffer writes images to a Linux fbdev device. Geometry comes from
// sysfs, so no ioctl (and no cgo) is needed.
type Framebuffer struct {
	Width, Height int
	Stride        int
	Format        string
	device        string
	file          *os.File
	row           []byte
}

func readSys(dir, name string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	return strings.TrimSpace(string(b)), err
}

// OpenFramebuffer opens /dev/fbN. format is auto, bgra, rgba or rgb565; auto
// assumes the common little-endian XRGB8888 (bgra) for 32 bpp and RGB565 for
// 16 bpp.
func OpenFramebuffer(device, format string) (*Framebuffer, error) {
	sys := filepath.Join("/sys/class/graphics", filepath.Base(device))
	size, err := readSys(sys, "virtual_size")
	if err != nil {
		return nil, fmt.Errorf("read framebuffer size: %w", err)
	}
	ws, hs, ok := strings.Cut(size, ",")
	if !ok {
		return nil, fmt.Errorf("unexpected virtual_size %q", size)
	}
	w, _ := strconv.Atoi(ws)
	h, _ := strconv.Atoi(hs)
	bppS, err := readSys(sys, "bits_per_pixel")
	if err != nil {
		return nil, fmt.Errorf("read framebuffer depth: %w", err)
	}
	bpp, _ := strconv.Atoi(bppS)
	stride := w * bpp / 8
	if s, err := readSys(sys, "stride"); err == nil {
		if v, err := strconv.Atoi(s); err == nil && v > 0 {
			stride = v
		}
	}
	if format == "auto" {
		switch bpp {
		case 32:
			format = "bgra"
		case 16:
			format = "rgb565"
		default:
			return nil, fmt.Errorf("unsupported framebuffer depth %d bpp", bpp)
		}
	}
	f, err := os.OpenFile(device, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	return &Framebuffer{Width: w, Height: h, Stride: stride, Format: format, device: filepath.Base(device), file: f, row: make([]byte, stride)}, nil
}

func (fb *Framebuffer) Close() error { return fb.file.Close() }

// Scale derives the density from the connected monitor's EDID size.
func (fb *Framebuffer) Scale() float64 {
	return scaleForDPI(edidDPI(fb.Width))
}

// ID names the framebuffer screen.
func (fb *Framebuffer) ID() string { return "fb:" + fb.device }

// Size is the framebuffer resolution.
func (fb *Framebuffer) Size() (int, int) { return fb.Width, fb.Height }

// Changed never fires: framebuffer modes do not change under us.
func (fb *Framebuffer) Changed() <-chan struct{} { return nil }

// Nav never fires: a framebuffer has no keyboard of its own.
func (fb *Framebuffer) Nav() <-chan int { return nil }

// RangeKey never fires.
func (fb *Framebuffer) RangeKey() <-chan int { return nil }

// Nav and RangeKey never fire: a framebuffer has no keyboard of its own.
// Closed never fires.
func (fb *Framebuffer) Closed() <-chan struct{} { return nil }

// Show writes img at the top-left corner, row by row.
func (fb *Framebuffer) Show(img image.Image) {
	rgba, ok := img.(*image.RGBA)
	if !ok {
		rgba = image.NewRGBA(img.Bounds())
		draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	}
	b := rgba.Bounds()
	h := min(b.Dy(), fb.Height)
	w := min(b.Dx(), fb.Width)
	for y := 0; y < h; y++ {
		src := rgba.Pix[y*rgba.Stride : y*rgba.Stride+w*4]
		switch fb.Format {
		case "bgra":
			for x := 0; x < w; x++ {
				fb.row[x*4], fb.row[x*4+1], fb.row[x*4+2], fb.row[x*4+3] = src[x*4+2], src[x*4+1], src[x*4], 255
			}
		case "rgba":
			copy(fb.row, src)
		case "rgb565":
			for x := 0; x < w; x++ {
				r, g, bl := uint16(src[x*4]), uint16(src[x*4+1]), uint16(src[x*4+2])
				v := (r>>3)<<11 | (g>>2)<<5 | bl>>3
				fb.row[x*2], fb.row[x*2+1] = byte(v), byte(v>>8)
			}
		}
		n := w * 4
		if fb.Format == "rgb565" {
			n = w * 2
		}
		_, _ = fb.file.WriteAt(fb.row[:n], int64(y*fb.Stride))
	}
}

// edidDPI reads the physical width (cm) from the EDID of a connected DRM
// connector and returns horizontal pixels per inch for a mode of width px,
// or 0 when unknown.
func edidDPI(width int) float64 {
	dirs, _ := filepath.Glob("/sys/class/drm/card*-*")
	for _, d := range dirs {
		if status, _ := readSys(d, "status"); status != "connected" {
			continue
		}
		edid, err := os.ReadFile(filepath.Join(d, "edid"))
		if err != nil || len(edid) < 23 || edid[21] == 0 {
			continue
		}
		return float64(width) / (float64(edid[21]) / 2.54)
	}
	return 0
}

// scaleForDPI targets about 45 layout pixels per inch, in quarter steps:
// dashboards on displays are read from further away than a desktop, so
// text is twice the size of a browser's. A 109 DPI monitor gets 2.5, a
// 162 DPI laptop panel 3.5; without DPI information the scale is 2.
func scaleForDPI(dpi float64) float64 {
	if dpi <= 0 {
		return 2
	}
	s := math.Round(dpi/45*4) / 4
	return math.Max(2, math.Min(8, s))
}
