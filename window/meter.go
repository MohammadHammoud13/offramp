package main

import (
	"math"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	arrowStroke = 1.6
	arrowBox    = 10
)

type meterLine struct{ Name, Note, Down, Up string }

var shortSpeed = strings.NewReplacer(" KB/s", "K", " MB/s", "M").Replace

func meterText(v View) ([2]meterLine, bool) {
	line := func(name string, t Total) meterLine {
		return meterLine{name, t.Text, shortSpeed(t.Down), shortSpeed(t.Up)}
	}
	return [2]meterLine{line("VPN", v.VPN), line("Direct", v.Direct)}, v.State == "On" && v.ShowMeter
}

type taskButton struct {
	left, right int
	widgets     bool
}

type meterScreen struct {
	Monitor, Bar, Tray   application.Rect
	AutoHide, FullScreen bool
	Buttons              []taskButton
}

func meterPlace(s meterScreen, width, height, gap int, onTray bool) (application.Rect, bool, bool) {
	bar, screen := s.Bar, s.Monitor
	docked := bar.Height > 0 && bar.X == screen.X && bar.Width == screen.Width &&
		bar.Y+bar.Height == screen.Y+screen.Height && bar.Y > screen.Y+screen.Height/2
	tray := s.Tray.Width > 0 && s.Tray.Y >= bar.Y && s.Tray.X+s.Tray.Width <= bar.X+bar.Width
	r := application.Rect{Y: bar.Y + (bar.Height-height)/2, Width: width, Height: height}
	group, end := math.MaxInt, 0
	for _, b := range s.Buttons {
		if (b.left+b.right)/2 < s.Tray.X {
			end = max(end, b.right)
			if !b.widgets {
				group = min(group, b.left)
			}
		}
	}
	if !docked || !tray || s.AutoHide || s.FullScreen || height > bar.Height || group == math.MaxInt {
		return r, onTray, false
	}
	r.X = bar.X + gap*3/2
	for _, b := range s.Buttons {
		if b.widgets && b.right <= group {
			r.X = max(r.X, b.right+gap)
		}
	}
	need := r.X + width + gap
	if onTray {
		need += 2 * gap
	}
	if need <= group {
		return r, false, true
	}
	r.X = s.Tray.X - gap - width
	return r, true, r.X >= end+gap
}

func covers(window, monitor application.Rect) bool {
	return window.X <= monitor.X && window.Y <= monitor.Y &&
		window.X+window.Width >= monitor.X+monitor.Width && window.Y+window.Height >= monitor.Y+monitor.Height
}

func premultiplied(rgb uint32, alpha float64) uint32 {
	part := func(shift uint32) uint32 {
		return uint32(math.Round(float64(rgb>>shift&0xff)*alpha)) << shift
	}
	return uint32(math.Round(255*alpha))<<24 | part(16) | part(8) | part(0)
}

func tint(pix []uint32, rgb uint32) {
	for i, p := range pix {
		pix[i] = premultiplied(rgb, float64(p>>8&0xff)/255)
	}
}

func fill(pix []uint32, stride int, r application.Rect, rgb uint32) {
	for y := r.Y; y < r.Y+r.Height; y++ {
		for x := r.X; x < r.X+r.Width; x++ {
			pix[y*stride+x] = premultiplied(rgb, 1)
		}
	}
}

func distance(x, y, x1, y1, x2, y2 float64) float64 {
	dx, dy := x2-x1, y2-y1
	t := max(0, min(1, ((x-x1)*dx+(y-y1)*dy)/(dx*dx+dy*dy)))
	return math.Hypot(x-x1-t*dx, y-y1-t*dy)
}

func arrow(pix []uint32, stride, left, top, size int, up bool, rgb uint32) {
	unit := float64(size) / arrowBox
	for row := range size {
		for column := range size {
			x, y := (float64(column)+0.5)/unit, (float64(row)+0.5)/unit
			if up {
				y = arrowBox - y
			}
			d := min(distance(x, y, 5, 1, 5, 9), distance(x, y, 1.5, 5.5, 5, 9), distance(x, y, 5, 9, 8.5, 5.5))
			if alpha := min(1, (arrowStroke/2-d)*unit+0.5); alpha > 0 {
				pix[(top+row)*stride+left+column] = premultiplied(rgb, alpha)
			}
		}
	}
}
