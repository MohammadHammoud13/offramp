package engine

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

type Health int

const (
	HealthUnknown Health = iota
	HealthOK
	HealthLost
	HealthStuck
)

type Traffic struct {
	Path                                 string
	Open                                 int
	VPNDown, VPNUp, DirectDown, DirectUp uint64
}

type Snapshot struct {
	Running  bool
	VPNName  string
	VPN      Health
	Internet bool
	Bypass   bool
	Apps     []Traffic
}

type counters struct {
	path                                 string
	vpnDown, vpnUp, directDown, directUp atomic.Uint64
}

type record struct {
	ctx      context.Context
	cancel   context.CancelFunc
	app      string
	asked    netip.AddrPort
	target   netip.AddrPort
	route    Route
	counters *counters
	down, up *atomic.Uint64
}

type Control struct {
	mu         sync.Mutex
	self       string
	direct     []string
	vpnFolders []string
	bypass     bool
	running    bool
	pair       Pair
	changed    chan struct{}
	reroute    chan struct{}
	health     Health
	offline    bool
	records    map[*record]struct{}
	apps       map[string]*counters
}

var errNoNameServer = errors.New("no name server on the normal adapter")

func NewControl(direct, vpnFolders []string) *Control {
	return &Control{direct: slices.Clone(direct), vpnFolders: slices.Clone(vpnFolders), changed: make(chan struct{}, 1), reroute: make(chan struct{}, 1), records: map[*record]struct{}{}, apps: map[string]*counters{}}
}

func (c *Control) SetDirect(direct []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.direct = slices.Clone(direct)
	c.cancelChanged()
}

func (c *Control) SetVPNFolders(folders []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vpnFolders = slices.Clone(folders)
	c.cancelChanged()
}

func (c *Control) SetBypass(on bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.bypass = on
	c.cancelChanged()
	signal(c.reroute)
}

func (c *Control) SetPair(p Pair) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pair = p
	signal(c.changed)
	signal(c.reroute)
}

func signal(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (c *Control) takenFrom() uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.bypass {
		return 0
	}
	return c.pair.VPN
}

func (c *Control) adapters() Pair {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.pair
	p.DNS = netip.Addr{}
	return p
}

func (c *Control) vpnDown() (n uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.apps {
		n += a.vpnDown.Load()
	}
	return n
}

func (c *Control) setHealth(vpn Health, internet bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.health, c.offline = vpn, !internet
}

func (c *Control) setRunning(self string, running bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.self, c.running = self, running
}

func (c *Control) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	open := map[*counters]int{}
	for r := range c.records {
		open[r.counters]++
	}
	s := Snapshot{Running: c.running, VPNName: c.pair.VPNName, VPN: c.health, Internet: !c.offline, Bypass: c.bypass}
	for _, n := range c.apps {
		s.Apps = append(s.Apps, Traffic{n.path, open[n], n.vpnDown.Load(), n.vpnUp.Load(), n.directDown.Load(), n.directUp.Load()})
	}
	slices.SortFunc(s.Apps, func(a, b Traffic) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	return s
}

func (c *Control) plan(app string, dst netip.AddrPort) (Route, netip.AddrPort, error) {
	addr := dst.Addr().Unmap()
	route := Decide(app, c.self, c.direct, c.vpnFolders, addr)
	lookup := addr.IsPrivate() && dst.Port() == 53
	switch {
	case !c.bypass || InVPNFolder(app, c.vpnFolders) || route == Drop || route == Direct && !lookup:
		return route, dst, nil
	case !addr.IsPrivate():
		return Direct, dst, nil
	case !lookup:
		return VPN, dst, nil
	case !c.pair.DNS.IsValid() && route == VPN:
		return Drop, dst, errNoNameServer
	case !c.pair.DNS.IsValid():
		return route, dst, nil
	}
	return Direct, netip.AddrPortFrom(c.pair.DNS, 53), nil
}

func (c *Control) open(ctx context.Context, app string, dst netip.AddrPort) (*record, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	route, target, err := c.plan(app, dst)
	if route == Drop {
		return nil, err
	}
	key := strings.ToLower(filepath.Clean(app))
	n := c.apps[key]
	if n == nil {
		n = &counters{path: app}
		c.apps[key] = n
	}
	r := &record{app: app, asked: dst, target: target, route: route, counters: n, down: &n.vpnDown, up: &n.vpnUp}
	if route == Direct {
		r.down, r.up = &n.directDown, &n.directUp
	}
	r.ctx, r.cancel = context.WithCancel(ctx)
	c.records[r] = struct{}{}
	return r, nil
}

func (c *Control) close(r *record) {
	r.cancel()
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.records, r)
}

func (c *Control) cancelChanged() {
	for r := range c.records {
		if route, target, _ := c.plan(r.app, r.asked); route != r.route || target != r.target {
			r.cancel()
		}
	}
}
