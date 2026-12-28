package main

import (
	"math"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

const menuWidth = 288

func menuHeight(bypass bool) int {
	if bypass {
		return 268
	}
	return 232
}

type trayAction int

const (
	nothing trayAction = iota
	closePopup
	showWindow
	openPopup
)

func trayClick(popup, justShut, window bool) trayAction {
	switch {
	case popup:
		return closePopup
	case justShut:
		return nothing
	case window:
		return showWindow
	}
	return openPopup
}

func above(work, physical application.Rect, scale float32, flyout application.Rect) int {
	rise := physical.Y + physical.Height - flyout.Y
	if flyout.Width <= 0 || flyout.Height <= 0 || rise <= 0 || flyout.Y < physical.Y+physical.Height/2 {
		return 0
	}
	return work.Y + work.Height - int(math.Ceil(float64(rise)/float64(scale))) - popupGap
}

func stacked(work application.Rect, bottom, width, height int) application.Rect {
	height = min(height, bottom-work.Y-popupGap)
	return application.Rect{X: work.X + work.Width - width - popupGap, Y: bottom - height, Width: width, Height: height}
}

func beside(work, anchor application.Rect, width, height int) application.Rect {
	x := anchor.X - popupGap - width
	if x < work.X+popupGap {
		x = anchor.X + anchor.Width + popupGap
	}
	x = max(work.X+popupGap, min(x, work.X+work.Width-popupGap-width))
	y := max(work.Y+popupGap, min(anchor.Y+anchor.Height-height, work.Y+work.Height-popupGap-height))
	return application.Rect{X: x, Y: y, Width: width, Height: height}
}

func anchor(work application.Rect) application.Rect {
	if r := flyout(); r.Width > 0 {
		return application.PhysicalToDipRect(r)
	}
	x, y, ok := w32.GetCursorPos()
	if !ok {
		return application.Rect{X: work.X + work.Width, Y: work.Y + work.Height}
	}
	p := application.PhysicalToDipRect(application.Rect{X: x, Y: y, Width: 1, Height: 1})
	return application.Rect{X: p.X - 16, Y: p.Y - 16, Width: 32, Height: 32}
}

func flyout() application.Rect {
	for _, class := range []string{"TopLevelWindowForOverflowXamlIsland", "NotifyIconOverflowWindow"} {
		hwnd := w32.FindWindowW(windows.StringToUTF16Ptr(class), nil)
		if hwnd == 0 || !w32.IsWindowVisible(hwnd) {
			continue
		}
		var cloaked uint32
		w32.DwmGetWindowAttribute(hwnd, w32.DWMWA_CLOAKED, unsafe.Pointer(&cloaked), unsafe.Sizeof(cloaked))
		var r w32.RECT
		if w32.DwmGetWindowAttribute(hwnd, w32.DWMWA_EXTENDED_FRAME_BOUNDS, unsafe.Pointer(&r), unsafe.Sizeof(r)) != 0 || cloaked != 0 {
			continue
		}
		return application.Rect{X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)}
	}
	return application.Rect{}
}
