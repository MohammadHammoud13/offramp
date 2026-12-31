package main

import (
	"context"
	"embed"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"

	"splittunnel/engine"
)

//go:embed page
var page embed.FS

type Shell struct {
	app      *application.App
	window   *application.WebviewWindow
	popup    *application.WebviewWindow
	menu     *application.WebviewWindow
	notifier *notifications.NotificationService
	notifyOK error
	log      *log.Logger
	service  *Service
	tray     *application.SystemTray
	push     func(notifications.NotificationOptions) error
	lostAt   atomic.Int64
	above    atomic.Int64
}

const (
	popupWidth  = 320
	popupHeight = 337
	popupGap    = 8
	clickToShut = 500 * time.Millisecond
)

func (s *Shell) notify(kind string) {
	if s.notifyOK != nil {
		s.log.Printf("notification skipped (%s): %v", kind, s.notifyOK)
		return
	}
	n := notices[kind]
	if err := s.push(notifications.NotificationOptions{ID: "offramp-" + kind, Title: n.title, Body: n.body}); err != nil {
		s.log.Printf("notification failed (%s): %v", kind, err)
		return
	}
	s.log.Printf("notification sent (%s)", kind)
}

func (s *Shell) place() {
	screen := s.app.Screen.GetPrimary()
	if screen != nil {
		if bottom := int(s.above.Load()); bottom > 0 {
			s.popup.SetBounds(stacked(screen.WorkArea, bottom, popupWidth, popupHeight))
			return
		}
		s.popup.SetSize(popupWidth, min(popupHeight, screen.WorkArea.Height-2*popupGap))
	}
	err := s.tray.PositionWindow(s.popup, popupGap)
	if err == nil {
		return
	}
	if screen == nil {
		s.log.Printf("place pop-up: %v", err)
		return
	}
	area, b := screen.WorkArea, s.popup.Bounds()
	b.X, b.Y = area.X+area.Width-b.Width-popupGap, area.Y+area.Height-b.Height-popupGap
	s.popup.SetBounds(b)
}

func (s *Shell) reveal() {
	s.above.Store(0)
	if screen := s.app.Screen.GetPrimary(); screen != nil {
		s.above.Store(int64(above(screen.WorkArea, screen.PhysicalWorkArea, screen.ScaleFactor, flyout())))
	}
	s.place()
	s.popup.Show().Focus()
}

func (s *Shell) openMenu() {
	if s.menu.IsVisible() {
		s.menu.Focus()
		return
	}
	height := menuHeight(s.service.Menu().SwitchShown)
	s.popup.Hide()
	if screen := s.app.Screen.GetPrimary(); screen != nil {
		s.menu.SetBounds(beside(screen.WorkArea, anchor(screen.WorkArea), menuWidth, height))
	}
	s.menu.Show().Focus()
}

func (s *Shell) flyoutWindow(name, url string, width, height int, lost func()) *application.WebviewWindow {
	w := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:          name,
		Title:         "Offramp " + name,
		Width:         width,
		Height:        height,
		URL:           url,
		Frameless:     true,
		AlwaysOnTop:   true,
		Hidden:        true,
		DisableResize: true,
		HideOnEscape:  true,
		Windows:       application.WindowsWindow{HiddenOnTaskbar: true},
	})
	s.track(w, name)
	w.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) {
		if w.IsVisible() {
			lost()
			w.Hide()
		}
	})
	return w
}

func (s *Shell) toggle() {
	switch trayClick(s.popup.IsVisible(), time.Since(time.Unix(0, s.lostAt.Load())) < clickToShut, s.window.IsVisible()) {
	case closePopup:
		s.popup.Hide()
	case showWindow:
		s.show()
	case openPopup:
		s.reveal()
	}
}

func (s *Shell) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	s.notifier.OnNotificationResponse(func(r notifications.NotificationResult) {
		s.log.Printf("notification clicked (error: %v)", r.Error)
		s.show()
	})
	if err := s.notifier.ServiceStartup(ctx, options); err != nil {
		s.notifyOK = fmt.Errorf("start notification service: %w", err)
		s.log.Printf("notification failed: %v", s.notifyOK)
	}
	return nil
}

func (s *Shell) ServiceShutdown() error {
	if s.notifyOK != nil {
		return nil
	}
	if err := s.notifier.ServiceShutdown(); err != nil {
		return fmt.Errorf("stop notification service: %w", err)
	}
	return nil
}

func (s *Shell) Open() {
	s.popup.Hide()
	s.menu.Hide()
	s.show()
}

func (s *Shell) Apps() {
	s.menu.Hide()
	s.reveal()
}

func (s *Shell) Quit() {
	s.popup.Hide()
	s.menu.Hide()
	s.window.Hide()
	go func() {
		s.service.stop()
		s.app.Quit()
	}()
}

func (s *Shell) show() {
	if s.window == nil {
		return
	}
	if s.window.IsMinimised() {
		s.window.UnMinimise()
	}
	s.window.Show()
	s.window.Focus()
}

func (s *Shell) track(w *application.WebviewWindow, name string) {
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		w.Hide()
		e.Cancel()
	})
	w.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { s.log.Print(name + " shown") })
	w.OnWindowEvent(events.Common.WindowHide, func(*application.WindowEvent) { s.log.Print(name + " hidden") })
}

func openLog(dir string) (*os.File, error) {
	path := filepath.Join(dir, "offramp.log")
	_ = os.Rename(path, filepath.Join(dir, "offramp.old.log"))
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find program path: %w", err)
	}
	icon, err := page.ReadFile("page/icon.ico")
	if err != nil {
		return fmt.Errorf("read icon: %w", err)
	}

	self, err := engine.SelfPath()
	if err != nil {
		return fmt.Errorf("find program path: %w", err)
	}

	s := &Shell{notifier: notifications.New(), log: log.New(os.Stderr, "", log.LstdFlags|log.Lmicroseconds)}
	s.push = s.notifier.SendNotification
	control := engine.NewControl(nil, nil)
	var file *os.File
	run := func(ctx context.Context) error { return engine.Run(ctx, control, file, false) }
	s.service = &Service{}
	s.app = application.New(application.Options{
		Name:       "Offramp",
		Services:   []application.Service{application.NewService(s), application.NewService(s.service)},
		Assets:     application.AssetOptions{Handler: application.BundledAssetFileServer(page)},
		OnShutdown: s.service.stop,
		Windows:    application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "offramp",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				s.log.Print("second start")
				s.show()
			},
		},
	})

	file, err = openLog(filepath.Dir(exe))
	if err != nil {
		return fmt.Errorf("create log: %w", err)
	}
	defer file.Close()
	s.log.SetOutput(file)
	if err := debug.SetCrashOutput(file, debug.CrashOptions{}); err != nil {
		s.log.Printf("crash output: %v", err)
	}
	s.log.Printf("started, elevated: %t", windows.GetCurrentProcessToken().IsElevated())

	tray := slices.Contains(os.Args[1:], "--tray")
	if tray {
		s.log.Print("started in the tray")
	}
	s.window = s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Offramp",
		Hidden:    tray,
		Width:     760,
		Height:    640,
		MinWidth:  520,
		MinHeight: 480,
		URL:       "/",
	})
	s.track(s.window, "window")
	s.window.OnWindowEvent(events.Common.WindowHide, func(*application.WindowEvent) { s.service.reopen() })
	s.service.init(filepath.Join(filepath.Dir(exe), "config.json"), self, control, run, s.log)
	s.service.visible = s.window.IsVisible
	s.service.popupVisible = func() bool { return s.popup != nil && s.popup.IsVisible() }
	s.service.send = s.notify
	s.service.pick = func() (string, error) {
		return s.app.Dialog.OpenFile().SetTitle("Add app").AddFilter("Programs (*.exe)", "*.exe").AttachToWindow(s.window).PromptForSingleSelection()
	}
	s.service.pickFolder = func() (string, error) {
		return s.app.Dialog.OpenFile().SetTitle("Add VPN folder").CanChooseDirectories(true).CanChooseFiles(false).AttachToWindow(s.window).PromptForSingleSelection()
	}
	meter := startMeter(s.log)
	s.service.meter, s.service.endMeter = meter.Show, meter.Close
	s.service.start()
	s.service.setupStartup(exe)
	go s.service.readStartup()

	s.popup = s.flyoutWindow("pop-up", "/popup.html", popupWidth, popupHeight, func() { s.lostAt.Store(time.Now().UnixNano()) })
	s.menu = s.flyoutWindow("menu", "/menu.html", menuWidth, menuHeight(false), func() {})

	s.tray = s.app.SystemTray.New()
	s.tray.SetIcon(icon)
	s.tray.SetTooltip("Offramp")
	s.tray.OnClick(s.toggle)
	s.tray.OnRightClick(s.openMenu)

	if ok, _, err := allowMessage.Call(uintptr(w32.RegisterWindowMessage(windows.StringToUTF16Ptr("TaskbarCreated"))), 1); ok == 0 {
		s.log.Printf("taskbar message not allowed: %v", err)
	}

	if err := s.app.Run(); err != nil {
		s.log.Printf("run: %v", err)
		return fmt.Errorf("run: %w", err)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
