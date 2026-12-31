package main

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"splittunnel/engine"
)

type control interface {
	SetDirect([]string)
	SetVPNFolders([]string)
	SetBypass(bool)
	Snapshot() engine.Snapshot
}

type Service struct {
	path, self     string
	control        control
	run            func(context.Context) error
	lock           func() (func() error, error)
	apps           func([]string, []string) ([]engine.App, error)
	pick           func(string) (string, error)
	visible        func() bool
	popupVisible   func() bool
	send           func(string)
	meter          func(View)
	endMeter       func()
	now            func() time.Time
	wait, retryFor time.Duration
	every          time.Duration
	log            *log.Logger
	command        func(string, ...string) ([]byte, error)
	exe, sid, home string
	allowed        bool
	startupMu      sync.Mutex

	mu          sync.Mutex
	config      engine.Config
	configError string
	notice      string
	sort        string
	reason      string
	memory      Memory
	notifier    Notifier
	active      bool
	quitting    bool
	cancel      context.CancelFunc
	done        chan struct{}
	online      []string
	appsFailed  bool
	stopReading context.CancelFunc
	readingDone chan struct{}
	startupOn   bool
}

const (
	notExe  = "Only an .exe file can be added."
	notSelf = "Offramp itself cannot be added."
)

var errHeld = errors.New("engine lock is held")

func (s *Service) init(path, self string, c control, run func(context.Context) error, logger *log.Logger) {
	s.path, s.self, s.control, s.run, s.log = path, self, c, run, logger
	s.lock, s.apps = engine.LockInstance, engine.Apps
	s.visible = func() bool { return true }
	s.popupVisible, s.now = s.visible, time.Now
	s.wait, s.retryFor = 500*time.Millisecond, 10*time.Second
	s.every = time.Second
	s.command = runHidden
	s.load()
}

func (s *Service) load() {
	config, err := engine.LoadConfig(s.path)
	if err != nil {
		s.config, s.configError = engine.Config{}, strings.TrimPrefix(err.Error(), s.path+": ")
		s.log.Print("config.json cannot be read")
		return
	}
	s.config, s.configError = config, ""
	s.control.SetDirect(config.Direct)
	s.control.SetVPNFolders(config.VPNFolders)
}

func (s *Service) start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startReading()
	s.startLocked()
}

func (s *Service) startReading() {
	if s.stopReading != nil || s.quitting {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.stopReading, s.readingDone = cancel, done
	tick := time.NewTicker(s.every)
	go func() {
		defer close(done)
		defer tick.Stop()
		for {
			snapshot, now := s.control.Snapshot(), s.now()
			s.mu.Lock()
			s.memory.Read(snapshot, now)
			kind := s.notifier.Read(snapshot, now)
			if s.quitting {
				kind = ""
			}
			s.feed(snapshot)
			s.mu.Unlock()
			if kind != "" && s.send != nil {
				go s.send(kind)
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
}

func (s *Service) status(snapshot engine.Snapshot) View {
	return s.memory.status(Input{Snapshot: snapshot, Config: s.config, ConfigError: s.configError, Active: s.active})
}

func (s *Service) feed(snapshot engine.Snapshot) {
	if s.meter != nil {
		s.meter(s.status(snapshot))
	}
}

func (s *Service) Menu() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status(s.control.Snapshot())
}

func (s *Service) startLocked() {
	if s.active || s.quitting || s.configError != "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.active, s.reason, s.cancel, s.done = true, "", cancel, done
	go func() {
		defer close(done)
		defer cancel()
		err := s.hold(ctx)
		if err == nil {
			err = s.run(ctx)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.active = false
		if err != nil {
			s.log.Printf("engine stopped: %v", err)
		}
		switch {
		case s.quitting:
			if err == nil {
				s.log.Print("engine stopped")
			}
		case errors.Is(err, errHeld):
			s.reason = alreadyRunning
		case err == nil:
			s.reason = "The engine stopped."
		default:
			text := err.Error()
			s.reason = strings.ToUpper(text[:1]) + text[1:]
		}
	}()
}

func (s *Service) hold(ctx context.Context) error {
	for start := time.Now(); ; {
		release, err := s.lock()
		if err == nil {
			return release()
		}
		if time.Since(start) >= s.retryFor {
			return errors.Join(errHeld, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(s.wait):
		}
	}
}

func (s *Service) stop() {
	s.mu.Lock()
	if !s.quitting {
		s.log.Print("quit")
	}
	s.quitting = true
	cancel, done := s.cancel, s.done
	stopReading, readingDone := s.stopReading, s.readingDone
	s.mu.Unlock()
	if readingDone != nil {
		stopReading()
		<-readingDone
	}
	if s.endMeter != nil {
		s.endMeter()
	}
	if done != nil {
		cancel()
		<-done
	}
}

func (s *Service) reopen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notice = ""
}

func (s *Service) build() View {
	v := s.memory.Build(s.input())
	v.StartupOn, v.StartupAllowed, v.StartupHome = s.startupOn, s.allowed, s.home
	return v
}

func (s *Service) input() Input {
	apps, err := s.apps(s.config.Direct, s.config.VPNFolders)
	switch {
	case err == nil:
		s.online = make([]string, len(apps))
		for i, a := range apps {
			s.online[i] = a.Path
		}
	case !s.appsFailed:
		s.log.Printf("list online apps: %v", err)
	}
	s.appsFailed = err != nil
	return Input{
		Snapshot: s.control.Snapshot(), Config: s.config, ConfigError: s.configError, Notice: s.notice,
		Active: s.active, Reason: s.reason, Online: s.online, Self: s.self, Sort: s.sort,
	}
}

func (s *Service) View(sort string) *View {
	if !s.visible() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sort = sort
	v := s.build()
	return &v
}

func (s *Service) Popup(sort string) *Popup {
	if !s.popupVisible() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sort = sort
	p := s.memory.Popup(s.input())
	return &p
}

func (s *Service) save(next engine.Config, undone string) bool {
	err := engine.SaveConfig(s.path, next)
	if err == nil {
		s.config, s.notice = next, ""
		return true
	}
	reason := strings.TrimPrefix(err.Error(), s.path+": ")
	if errors.Is(err, fs.ErrPermission) {
		reason = "Windows would not let Offramp write config.json"
	}
	s.notice = "Change not saved. " + strings.TrimRight(reason, ". \r\n") + undone + "."
	s.log.Print("change not saved")
	return false
}

func samely(path string) func(string) bool {
	return func(p string) bool { return key(p) == key(path) }
}

func (s *Service) has(path string) bool {
	return slices.ContainsFunc(s.config.Direct, samely(path))
}

func (s *Service) set(path string, direct bool, undone string) {
	next := s.config
	next.Direct = slices.DeleteFunc(slices.Clone(next.Direct), samely(path))
	if direct {
		next.Direct = append(next.Direct, path)
	}
	if s.save(next, undone) {
		s.control.SetDirect(next.Direct)
	}
}

func (s *Service) SetDirect(path string, direct bool) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configError == "" {
		s.set(path, direct, ", so the checkbox went back")
	}
	return s.build()
}

func (s *Service) SetMeter(show bool) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configError == "" {
		next := s.config
		next.HideMeter = !show
		s.save(next, ", so the checkbox went back")
		s.feed(s.control.Snapshot())
	}
	return s.build()
}

func (s *Service) SetBypass(on bool) View {
	s.control.SetBypass(on)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.build()
}

func (s *Service) Retry() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		if s.configError != "" {
			s.load()
		}
		s.notice = ""
		s.startLocked()
	}
	return s.build()
}

func (s *Service) choose(title string) (string, error) {
	s.mu.Lock()
	locked := s.configError != ""
	s.mu.Unlock()
	if locked {
		return "", nil
	}
	path, err := s.pick(title)
	if err != nil && err.Error() == "cancelled by user" {
		return "", nil
	}
	return path, err
}

func (s *Service) Add() (View, error) {
	path, err := s.choose("Add app")
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	focus := ""
	if path != "" && s.configError == "" {
		s.notice = ""
		switch {
		case !strings.EqualFold(filepath.Ext(path), ".exe"):
			s.notice = notExe
		case engine.InVPNFolder(path, s.config.VPNFolders):
			s.notice = "That program is in a VPN folder, so it already connects directly."
		case key(path) == key(s.self):
			s.notice = notSelf
		default:
			focus = filepath.Clean(path)
			if !s.has(path) {
				s.set(focus, true, "")
			}
		}
	}
	v := s.build()
	for _, r := range v.Rows {
		if focus != "" && key(r.Path) == key(focus) {
			v.Focus = r.Path
		}
	}
	return v, nil
}

func (s *Service) setFolders(folders []string) {
	next := s.config
	next.VPNFolders = folders
	if s.save(next, "") {
		s.control.SetVPNFolders(folders)
	}
}

func (s *Service) AddVPN() (View, error) {
	path, err := s.choose("Add VPN")
	if err != nil {
		return View{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if path != "" && s.configError == "" {
		s.notice = ""
		switch {
		case !strings.EqualFold(filepath.Ext(path), ".exe"):
			s.notice = notExe
		case key(path) == key(s.self):
			s.notice = notSelf
		case engine.InVPNFolder(path, s.config.VPNFolders):
			s.notice = "That program is already covered by a VPN folder in the list."
		default:
			s.setFolders(append(slices.Clone(s.config.VPNFolders), filepath.Dir(filepath.Clean(path))))
		}
	}
	return s.build(), nil
}

func (s *Service) RemoveVPN(path string) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.configError == "" {
		s.setFolders(slices.DeleteFunc(slices.Clone(s.config.VPNFolders), samely(path)))
	}
	return s.build()
}
