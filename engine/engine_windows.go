package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	adapterName = "SplitTunnel"
	flushEvery  = 10 * time.Second
)

func LockInstance() (func() error, error) {
	name, err := windows.UTF16PtrFromString(`Global\splittunnel`)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateMutex(nil, false, name)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return nil, errors.New("splittunnel is already running")
	}
	if err != nil {
		return nil, fmt.Errorf("single instance lock: %w", err)
	}
	return func() error { return windows.CloseHandle(h) }, nil
}

func Run(ctx context.Context, c *Control, out io.Writer, verbose bool) (err error) {
	c.SetBypass(false)
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("run needs administrator rights")
	}
	undo := func(f func() error) {
		err = errors.Join(err, f())
	}
	release, err := LockInstance()
	if err != nil {
		return err
	}
	defer undo(release)
	self, err := SelfPath()
	if err != nil {
		return err
	}

	dev, err := tun.CreateTUN(adapterName, mtu)
	if err != nil {
		return fmt.Errorf("adapter: %w", err)
	}
	defer undo(dev.Close)
	luid := winipcfg.LUID(dev.(*tun.NativeTun).LUID())
	row, err := luid.IPInterface(windows.AF_INET)
	if err != nil {
		return fmt.Errorf("IP interface: %w", err)
	}
	row.DadTransmits = 0
	row.NLMTU = mtu
	if err := row.Set(); err != nil {
		return fmt.Errorf("IP interface set: %w", err)
	}
	if err := luid.AddIPAddress(netip.MustParsePrefix("10.255.77.1/30")); err != nil {
		return fmt.Errorf("address: %w", err)
	}

	session, err := openFirewall(self, uint64(luid))
	if err != nil {
		return fmt.Errorf("firewall: %w", err)
	}
	defer undo(session.Close)

	log := NewLog(out, verbose)
	changes := make(chan struct{}, 1)
	changed := func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	}
	onInterface, err := winipcfg.RegisterInterfaceChangeCallback(func(winipcfg.MibNotificationType, *winipcfg.MibIPInterfaceRow) { changed() })
	if err != nil {
		return fmt.Errorf("interface changes: %w", err)
	}
	defer undo(onInterface.Unregister)
	onRoute, err := winipcfg.RegisterRouteChangeCallback(func(winipcfg.MibNotificationType, *winipcfg.MibIPforwardRow2) { changed() })
	if err != nil {
		return fmt.Errorf("route changes: %w", err)
	}
	defer undo(onRoute.Unregister)
	watcher := NewWatcher(readAdapters, uint64(luid), log.Printf)
	watcher.notify = c.SetPair
	defer c.SetPair(Pair{})
	watcher.Refresh()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	followed := make(chan struct{})
	go func() {
		defer close(followed)
		watcher.Follow(ctx, changes)
	}()
	defer func() {
		cancel()
		<-followed
	}()

	relayCtx, stopRelay := context.WithCancel(context.Background())
	defer stopRelay()
	c.setRunning(self, false)
	wait, err := StartRelay(relayCtx, dev, c, OwnerPath, Dialer(watcher.Pair), log.Report)
	if err != nil {
		return err
	}
	relayDone := make(chan error, 1)
	go func() { relayDone <- wait() }()
	stopped := false
	defer func() {
		stopRelay()
		if !stopped {
			err = errors.Join(err, <-relayDone)
		}
		log.Flush()
	}()

	add := func(p netip.Prefix) error { return luid.AddRoute(p, netip.IPv4Unspecified(), 0) }
	remove := func(p netip.Prefix) error { return luid.DeleteRoute(p, netip.IPv4Unspecified()) }
	for _, p := range []string{"0.0.0.0/2", "64.0.0.0/2", "128.0.0.0/2", "192.0.0.0/2"} {
		prefix := netip.MustParsePrefix(p)
		if err := add(prefix); err != nil {
			return fmt.Errorf("route %s: %w", p, err)
		}
		defer func() {
			if !stopped {
				undo(func() error { return remove(prefix) })
			}
		}()
	}
	c.setRunning(self, true)
	defer c.setRunning(self, false)
	log.Printf("running, press Ctrl+C to stop")
	workCtx, stopWork := context.WithCancel(ctx)
	var work sync.WaitGroup
	defer func() {
		stopWork()
		work.Wait()
	}()
	work.Go(func() { watchHealth(workCtx, c, c.vpnDown, Dialer(watcher.Pair), log.Printf) })
	work.Go(func() { holdNameServerRoutes(workCtx, c, vpnNameServers, add, remove, log.Printf) })

	ticker := time.NewTicker(flushEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-relayDone:
			stopped = true
			return errors.Join(errors.New("relay stopped"), err)
		case <-ticker.C:
			log.Flush()
		}
	}
}

type App struct {
	Path        string
	Connections int
	Route       string
}

func Apps(direct, vpnFolders []string) ([]App, error) {
	self, err := SelfPath()
	if err != nil {
		return nil, err
	}
	rows, err := tcpRows()
	if err != nil {
		return nil, err
	}
	apps := map[string]*App{}
	paths := map[uint32]string{}
	for _, r := range rows {
		if r.state != tcpEstablished || r.remote.Addr().IsLoopback() {
			continue
		}
		path, known := paths[r.pid]
		if !known {
			path, _ = imagePath(r.pid)
			paths[r.pid] = path
		}
		route := Decide(path, self, direct, vpnFolders, r.remote.Addr()).String()
		if path == "" {
			path, route = fmt.Sprintf("unknown (pid %d)", r.pid), "unknown"
		}
		a := apps[path]
		if a == nil {
			a = &App{Path: path, Route: route}
			apps[path] = a
		}
		if !strings.Contains(a.Route, route) {
			a.Route += "," + route
		}
		a.Connections++
	}
	out := make([]App, 0, len(apps))
	for _, a := range apps {
		out = append(out, *a)
	}
	slices.SortFunc(out, func(a, b App) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return out, nil
}
