package main

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	meterRefresh = 0x8000 + 1
	raiseTimer   = 1
	raiseDelay   = 150
	buttonsEvery = 3 * time.Second
)

var (
	user32                   = windows.NewLazySystemDLL("user32.dll")
	drawText                 = user32.NewProc("DrawTextW")
	allowMessage             = user32.NewProc("ChangeWindowMessageFilter")
	setTimer                 = user32.NewProc("SetTimer")
	killTimer                = user32.NewProc("KillTimer")
	findWindowEx             = user32.NewProc("FindWindowExW")
	setWinEventHook          = user32.NewProc("SetWinEventHook")
	unhookWinEvent           = user32.NewProc("UnhookWinEvent")
	gdiFlush                 = windows.NewLazySystemDLL("gdi32.dll").NewProc("GdiFlush")
	shell32                  = windows.NewLazySystemDLL("shell32.dll")
	appBarMessage            = shell32.NewProc("SHAppBarMessage")
	notificationState        = shell32.NewProc("SHQueryUserNotificationState")
	coCreateInstance         = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")
	sysFreeString            = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysFreeString")
	clsidAutomation          = windows.GUID{Data1: 0xff48dba4, Data2: 0x60ef, Data3: 0x4201, Data4: [8]byte{0xaa, 0x87, 0x54, 0x10, 0x3e, 0xef, 0x59, 0x4e}}
	iidAutomation            = windows.GUID{Data1: 0x30cbe57d, Data2: 0xd9d0, Data3: 0x452a, Data4: [8]byte{0xab, 0x13, 0x7a, 0xc5, 0xac, 0x48, 0x25, 0xee}}
	meterClass, meterTitle   = windows.StringToUTF16Ptr("OfframpMeter"), windows.StringToUTF16Ptr("Offramp meter")
	trayClass, trayAreaClass = windows.StringToUTF16Ptr("Shell_TrayWnd"), windows.StringToUTF16Ptr("TrayNotifyWnd")
	meterFace                = windows.StringToUTF16("Segoe UI Variable Text")
	widestName, widestSpeed  = "Direct", "99.9M"
)

type meterState struct {
	lines [2]meterLine
	on    bool
}

type painted struct {
	lines [2]meterLine
	light bool
	dpi   int
	at    application.Rect
}

type Meter struct {
	log         *log.Logger
	state       atomic.Pointer[meterState]
	hwnd        atomic.Uintptr
	buttons     atomic.Pointer[[]taskButton]
	ask         chan struct{}
	ready, done chan struct{}
	logged      sync.Once
	last        painted
	shown       bool
	atTray      bool
	asked       time.Time
}

func startMeter(logger *log.Logger) *Meter {
	m := &Meter{log: logger, ask: make(chan struct{}, 1), ready: make(chan struct{}), done: make(chan struct{})}
	go m.watchButtons()
	go m.run()
	return m
}

func (m *Meter) Show(v View) {
	lines, on := meterText(v)
	m.state.Store(&meterState{lines, on})
	m.post(meterRefresh)
}

func (m *Meter) Close() {
	<-m.ready
	m.post(w32.WM_CLOSE)
	select {
	case <-m.done:
	case <-time.After(time.Second):
	}
}

func (m *Meter) post(message uint32) {
	if hwnd := m.hwnd.Load(); hwnd != 0 {
		w32.PostMessage(hwnd, message, 0, 0)
	}
}

func (m *Meter) fail(reason any) {
	m.logged.Do(func() { m.log.Printf("taskbar meter: %v", reason) })
}

func (m *Meter) guard() {
	if r := recover(); r != nil {
		m.fail(fmt.Sprintf("%v\n%s", r, debug.Stack()))
		m.post(w32.WM_CLOSE)
	}
}

func (m *Meter) run() {
	runtime.LockOSThread()
	defer close(m.done)
	var once sync.Once
	ready := func() { once.Do(func() { close(m.ready) }) }
	defer ready()
	defer m.guard()

	proc := syscall.NewCallback(func(hwnd uintptr, message uint32, wParam, lParam uintptr) uintptr {
		defer m.guard()
		switch message {
		case meterRefresh:
			m.update()
			return 0
		case w32.WM_TIMER:
			killTimer.Call(hwnd, raiseTimer)
			m.raise()
			return 0
		case w32.WM_DESTROY:
			w32.PostQuitMessage(0)
			return 0
		}
		return w32.DefWindowProc(hwnd, message, wParam, lParam)
	})
	instance := w32.GetModuleHandle("")
	class := w32.WNDCLASSEX{WndProc: proc, Instance: instance, ClassName: meterClass}
	class.Size = uint32(unsafe.Sizeof(class))
	w32.RegisterClassEx(&class)
	hwnd := w32.CreateWindowEx(w32.WS_EX_LAYERED|w32.WS_EX_TRANSPARENT|w32.WS_EX_TOPMOST|w32.WS_EX_TOOLWINDOW|w32.WS_EX_NOACTIVATE,
		meterClass, meterTitle, w32.WS_POPUP, 0, 0, 0, 0, 0, 0, instance, nil)
	if hwnd == 0 {
		m.fail("create window failed")
		return
	}
	m.hwnd.Store(hwnd)

	hook, _, err := setWinEventHook.Call(3, 3, 0, syscall.NewCallback(func(uintptr, uint32, uintptr, int32, int32, uint32, uint32) uintptr {
		defer m.guard()
		m.update()
		m.raise()
		setTimer.Call(m.hwnd.Load(), raiseTimer, raiseDelay, 0)
		return 0
	}), 0, 0, 2)
	if hook == 0 {
		m.fail(fmt.Errorf("watch the foreground window: %w", err))
	} else {
		defer unhookWinEvent.Call(hook)
	}
	ready()
	m.update()

	var message w32.MSG
	for w32.GetMessage(&message, 0, 0, 0) > 0 {
		w32.TranslateMessage(&message)
		w32.DispatchMessage(&message)
	}
}

func (m *Meter) raise() {
	if m.shown {
		w32.SetWindowPos(m.hwnd.Load(), ^uintptr(0), 0, 0, 0, 0, w32.SWP_NOMOVE|w32.SWP_NOSIZE|w32.SWP_NOACTIVATE)
	}
}

func (m *Meter) hide() {
	if m.shown {
		w32.ShowWindow(m.hwnd.Load(), w32.SW_HIDE)
		m.shown, m.last = false, painted{}
	}
}

func box(r w32.RECT) application.Rect {
	return application.Rect{X: int(r.Left), Y: int(r.Top), Width: int(r.Right - r.Left), Height: int(r.Bottom - r.Top)}
}

func windowBox(hwnd uintptr) application.Rect {
	if r := w32.GetWindowRect(hwnd); r != nil {
		return box(*r)
	}
	return application.Rect{}
}

func taskbar() (uintptr, application.Rect) {
	bar := w32.FindWindowW(trayClass, nil)
	if bar == 0 || !w32.IsWindowVisible(bar) {
		return 0, application.Rect{}
	}
	area, _, _ := findWindowEx.Call(bar, 0, uintptr(unsafe.Pointer(trayAreaClass)), 0)
	if area == 0 || !w32.IsWindowVisible(area) {
		return bar, application.Rect{}
	}
	return bar, windowBox(area)
}

func fullScreen(monitor application.Rect) bool {
	var state int32
	notificationState.Call(uintptr(unsafe.Pointer(&state)))
	front := w32.GetForegroundWindow()
	switch {
	case state == 3:
		return true
	case front == 0:
		return false
	}
	switch w32.GetClassName(front) {
	case "Progman", "WorkerW", "Shell_TrayWnd":
		return false
	}
	return covers(windowBox(front), monitor)
}

func autoHidden() bool {
	data := struct {
		size           uint32
		hwnd           uintptr
		callback, edge uint32
		rect           w32.RECT
		lParam         uintptr
	}{}
	data.size = uint32(unsafe.Sizeof(data))
	state, _, _ := appBarMessage.Call(4, uintptr(unsafe.Pointer(&data)))
	return state&1 != 0
}

func lightTaskbar() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("SystemUsesLightTheme")
	return err == nil && value != 0
}

func (m *Meter) update() {
	state := m.state.Load()
	bar, tray := taskbar()
	if state == nil || !state.on || bar == 0 {
		m.hide()
		return
	}
	var info w32.MONITORINFO
	info.CbSize = uint32(unsafe.Sizeof(info))
	if !w32.GetMonitorInfo(w32.MonitorFromPoint(0, 0, 1), &info) {
		m.hide()
		return
	}
	dpi := int(w32.GetDpiForWindow(bar))
	screen := meterScreen{Monitor: box(info.RcMonitor), Bar: windowBox(bar), Tray: tray, AutoHide: autoHidden()}
	if found := m.buttons.Load(); found != nil {
		screen.Buttons = *found
	}
	screen.FullScreen = fullScreen(screen.Monitor)
	if dpi == 0 || screen.AutoHide || screen.FullScreen || tray.Width == 0 {
		m.hide()
		return
	}
	if time.Since(m.asked) >= buttonsEvery {
		m.asked = time.Now()
		select {
		case m.ask <- struct{}{}:
		default:
		}
	}
	if err := m.paint(state.lines, screen, lightTaskbar(), dpi); err != nil {
		m.fail(err)
		m.hide()
	}
}

func (m *Meter) paint(lines [2]meterLine, screen meterScreen, light bool, dpi int) error {
	scale := func(v int) int { return (v*dpi + 48) / 96 }
	dc := w32.CreateCompatibleDC(0)
	if dc == 0 {
		return fmt.Errorf("create drawing context")
	}
	defer w32.DeleteDC(dc)
	font := w32.LOGFONT{Height: int32(-scale(12)), Weight: 400, CharSet: 1, Quality: 4}
	copy(font.FaceName[:], meterFace)
	handle := w32.CreateFontIndirect(&font)
	if handle == 0 {
		return fmt.Errorf("create font")
	}
	defer w32.DeleteObject(w32.HGDIOBJ(handle))
	defer w32.SelectObject(dc, w32.SelectObject(dc, w32.HGDIOBJ(handle)))

	draw := func(text string, r *w32.RECT, format uint32) {
		chars := windows.StringToUTF16(text)
		drawText.Call(uintptr(dc), uintptr(unsafe.Pointer(&chars[0])), uintptr(len(chars)-1), uintptr(unsafe.Pointer(r)), uintptr(format|0x800|0x20))
	}
	measure := func(text string) int {
		var r w32.RECT
		draw(text, &r, 0x400)
		return int(r.Right)
	}
	mark, gap, between := scale(3), scale(5), scale(6)
	line, icon, space := scale(16), scale(arrowBox), scale(2)
	name, speed := measure(widestName), icon+space+measure(widestSpeed)
	nameAt := mark + gap
	downAt := nameAt + name + between
	upAt := downAt + speed + between
	width, height := upAt+speed, 2*line

	at, atTray, ok := meterPlace(screen, width, height, scale(8), m.atTray)
	m.atTray = atTray
	if !ok {
		m.hide()
		return nil
	}
	next := painted{lines, light, dpi, at}
	if next == m.last {
		m.raise()
		return nil
	}

	header := w32.BITMAPINFO{BmiHeader: w32.BITMAPINFOHEADER{BiWidth: int32(width), BiHeight: int32(-height), BiPlanes: 1, BiBitCount: 32}}
	header.BmiHeader.BiSize = uint32(unsafe.Sizeof(header.BmiHeader))
	var bits unsafe.Pointer
	bitmap := w32.CreateDIBSection(dc, &header, 0, &bits, 0, 0)
	if bitmap == 0 || bits == nil {
		return fmt.Errorf("create picture")
	}
	defer w32.DeleteObject(w32.HGDIOBJ(bitmap))
	defer w32.SelectObject(dc, w32.SelectObject(dc, w32.HGDIOBJ(bitmap)))

	ink, road, red := uint32(0xffffff), uint32(0x8493ae), uint32(0xf0443e)
	if light {
		ink, road = 0x1b1b1b, 0x66758f
	}
	w32.SetBkMode(dc, w32.TRANSPARENT)
	w32.SetTextColor(dc, 0xffffff)
	cell := func(text string, left, right, row int) {
		draw(text, &w32.RECT{Left: int32(left), Top: int32(row * line), Right: int32(right), Bottom: int32((row + 1) * line)}, 0x4)
	}
	for row, l := range lines {
		cell(l.Name, nameAt, downAt, row)
		if l.Note != "" {
			cell(l.Note, downAt, width, row)
			continue
		}
		cell(l.Down, downAt+icon+space, upAt, row)
		cell(l.Up, upAt+icon+space, width, row)
	}
	gdiFlush.Call()
	pix := unsafe.Slice((*uint32)(bits), width*height)
	tint(pix, ink)
	for row, l := range lines {
		colour := road
		if row == 1 {
			colour = red
		}
		fill(pix, width, application.Rect{Y: row*line + scale(2), Width: mark, Height: line - 2*scale(2)}, colour)
		if l.Note == "" {
			top := row*line + (line-icon)/2
			arrow(pix, width, downAt, top, icon, false, ink)
			arrow(pix, width, upAt, top, icon, true, ink)
		}
	}

	hwnd := m.hwnd.Load()
	position, size, origin := w32.POINT{X: int32(at.X), Y: int32(at.Y)}, w32.SIZE{CX: int32(width), CY: int32(height)}, w32.POINT{}
	blend := w32.BLENDFUNCTION{SourceConstantAlpha: 255, AlphaFormat: 1}
	if !w32.UpdateLayeredWindow(hwnd, 0, &position, &size, dc, &origin, 0, &blend, 2) {
		return fmt.Errorf("draw window")
	}
	m.last = next
	if !m.shown {
		w32.ShowWindow(hwnd, w32.SW_SHOWNOACTIVATE)
		m.shown = true
	}
	m.raise()
	return nil
}

type comObject struct{ table *[64]uintptr }

func (o *comObject) call(method int, args ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.table[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(result) < 0 {
		return fmt.Errorf("read the taskbar buttons: 0x%08x", uint32(result))
	}
	return nil
}

func (o *comObject) release() { syscall.SyscallN(o.table[2], uintptr(unsafe.Pointer(o))) }

func (m *Meter) watchButtons() {
	defer m.guard()
	runtime.LockOSThread()
	defer func() {
		m.buttons.Store(nil)
		m.post(meterRefresh)
	}()
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
		m.fail(fmt.Errorf("start COM: %w", err))
		return
	}
	var automation, buttons *comObject
	result, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidAutomation)), 0, 1, uintptr(unsafe.Pointer(&iidAutomation)), uintptr(unsafe.Pointer(&automation)))
	if int32(result) < 0 {
		m.fail(fmt.Sprintf("start UI Automation: 0x%08x", uint32(result)))
		return
	}
	isButton := struct {
		kind  uint16
		_     [3]uint16
		value int64
		_     uintptr
	}{kind: 3, value: 50000}
	if err := automation.call(23, 30003, uintptr(unsafe.Pointer(&isButton)), uintptr(unsafe.Pointer(&buttons))); err != nil {
		m.fail(err)
		return
	}
	for range m.ask {
		found, err := taskButtons(automation, buttons)
		if err != nil {
			m.fail(err)
		}
		if last := m.buttons.Swap(&found); last == nil || !slices.Equal(*last, found) {
			m.post(meterRefresh)
		}
	}
}

func taskButtons(automation, buttons *comObject) ([]taskButton, error) {
	bar, tray := taskbar()
	if tray.Width == 0 {
		return nil, nil
	}
	var root, found *comObject
	if err := automation.call(6, bar, uintptr(unsafe.Pointer(&root))); err != nil || root == nil {
		return nil, err
	}
	defer root.release()
	if err := root.call(6, 4, uintptr(unsafe.Pointer(buttons)), uintptr(unsafe.Pointer(&found))); err != nil || found == nil {
		return nil, err
	}
	defer found.release()
	var count int32
	if err := found.call(3, uintptr(unsafe.Pointer(&count))); err != nil {
		return nil, err
	}
	var list []taskButton
	for i := range count {
		var element *comObject
		if err := found.call(4, uintptr(i), uintptr(unsafe.Pointer(&element))); err != nil {
			return nil, err
		}
		var r w32.RECT
		var id *uint16
		err := errors.Join(element.call(43, uintptr(unsafe.Pointer(&r))), element.call(29, uintptr(unsafe.Pointer(&id))))
		element.release()
		name := windows.UTF16PtrToString(id)
		sysFreeString.Call(uintptr(unsafe.Pointer(id)))
		if err != nil {
			return nil, err
		}
		if r.Right > r.Left {
			list = append(list, taskButton{int(r.Left), int(r.Right), name == "WidgetsButton"})
		}
	}
	return list, nil
}
