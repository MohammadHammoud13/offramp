package engine

import (
	"context"
	"errors"
	"fmt"
	"math/bits"
	"net"
	"net/netip"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	ipUnicastIF = 31
	debounce    = 200 * time.Millisecond
)

type Adapter struct {
	Index    uint32
	LUID     uint64
	Name     string
	Up       bool
	Hardware bool
	Metric   uint32
	DNS      []netip.Addr
}

type Entry struct {
	Index  uint32
	Prefix netip.Prefix
	Metric uint32
}

type Pair struct {
	Normal, VPN uint32
	VPNName     string
	DNS         netip.Addr
}

func Choose(adapters []Adapter, routes []Entry, own uint64) Pair {
	var p Pair
	var bestNormal, bestVPN uint64
	for _, a := range adapters {
		if !a.Up || a.LUID == own {
			continue
		}
		full, low, high := uint64(0), uint64(0), uint64(0)
		for _, r := range routes {
			if r.Index != a.Index {
				continue
			}
			total := uint64(r.Metric) + uint64(a.Metric) + 1
			var best *uint64
			switch r.Prefix {
			case netip.MustParsePrefix("0.0.0.0/0"):
				best = &full
			case netip.MustParsePrefix("0.0.0.0/1"):
				best = &low
			case netip.MustParsePrefix("128.0.0.0/1"):
				best = &high
			default:
				continue
			}
			if *best == 0 || total < *best {
				*best = total
			}
		}
		if a.Hardware {
			if full != 0 && (bestNormal == 0 || full < bestNormal) {
				p.Normal, bestNormal = a.Index, full
				p.DNS = nameServer(a.DNS)
			}
			continue
		}
		metric := full
		if low != 0 && high != 0 && (metric == 0 || min(low, high) < metric) {
			metric = min(low, high)
		}
		if metric != 0 && (bestVPN == 0 || metric < bestVPN) {
			p.VPN, p.VPNName, bestVPN = a.Index, a.Name, metric
		}
	}
	return p
}

func usable(servers []netip.Addr) []netip.Addr {
	return slices.DeleteFunc(slices.Clone(servers), func(s netip.Addr) bool {
		return !s.Is4() || s.IsLoopback() || s.IsUnspecified()
	})
}

func nameServer(servers []netip.Addr) netip.Addr {
	if s := usable(servers); len(s) > 0 {
		return s[0]
	}
	return netip.Addr{}
}

func nameServers() map[winipcfg.LUID][]netip.Addr {
	addresses, err := winipcfg.GetAdaptersAddresses(windows.AF_INET, winipcfg.GAAFlagSkipUnicast|winipcfg.GAAFlagSkipAnycast|winipcfg.GAAFlagSkipMulticast|winipcfg.GAAFlagSkipFriendlyName)
	if err != nil {
		return nil
	}
	servers := map[winipcfg.LUID][]netip.Addr{}
	for _, a := range addresses {
		for s := a.FirstDNSServerAddress; s != nil; s = s.Next {
			if ip, ok := netip.AddrFromSlice(s.Address.IP()); ok {
				servers[a.LUID] = append(servers[a.LUID], ip.Unmap())
			}
		}
	}
	return servers
}

func vpnNameServers(index uint32) []netip.Addr {
	if index == 0 {
		return nil
	}
	luid, err := winipcfg.LUIDFromIndex(index)
	if err != nil {
		return nil
	}
	return usable(nameServers()[luid])
}

func readAdapters() ([]Adapter, []Entry, error) {
	ifs, err := winipcfg.GetIfTable2Ex(winipcfg.MibIfEntryNormal)
	if err != nil {
		return nil, nil, fmt.Errorf("interfaces: %w", err)
	}
	rows, err := winipcfg.GetIPInterfaceTable(windows.AF_INET)
	if err != nil {
		return nil, nil, fmt.Errorf("IP interfaces: %w", err)
	}
	forward, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	if err != nil {
		return nil, nil, fmt.Errorf("routes: %w", err)
	}
	servers := nameServers()
	metrics := map[winipcfg.LUID]uint32{}
	for _, r := range rows {
		metrics[r.InterfaceLUID] = r.Metric
	}
	var adapters []Adapter
	for i := range ifs {
		row := &ifs[i]
		metric, ok := metrics[row.InterfaceLUID]
		if !ok {
			continue
		}
		adapters = append(adapters, Adapter{
			Index:    row.InterfaceIndex,
			LUID:     uint64(row.InterfaceLUID),
			Name:     row.Alias(),
			Up:       row.OperStatus == winipcfg.IfOperStatusUp,
			Hardware: row.InterfaceAndOperStatusFlags&winipcfg.IAOSFHardwareInterface != 0,
			Metric:   metric,
			DNS:      servers[row.InterfaceLUID],
		})
	}
	routes := make([]Entry, len(forward))
	for i := range forward {
		routes[i] = Entry{forward[i].InterfaceIndex, forward[i].DestinationPrefix.Prefix(), forward[i].Metric}
	}
	return adapters, routes, nil
}

type Watcher struct {
	read    func() ([]Adapter, []Entry, error)
	own     uint64
	printf  func(string, ...any)
	pair    atomic.Pointer[Pair]
	notify  func(Pair)
	started bool
}

func NewWatcher(read func() ([]Adapter, []Entry, error), own uint64, printf func(string, ...any)) *Watcher {
	w := &Watcher{read: read, own: own, printf: printf}
	w.pair.Store(&Pair{})
	return w
}

func (w *Watcher) Pair() Pair { return *w.pair.Load() }

func (w *Watcher) Refresh() {
	adapters, routes, err := w.read()
	var p Pair
	if err != nil {
		w.printf("cannot read adapters: %v", err)
	} else {
		p = Choose(adapters, routes, w.own)
	}
	old := w.Pair()
	w.pair.Store(&p)
	if w.notify != nil {
		w.notify(p)
	}
	switch {
	case p.VPN == old.VPN && p.VPNName == old.VPNName:
		if !w.started && p.VPN == 0 && err == nil {
			w.printf("VPN not found")
		}
	case old.VPN == 0:
		w.printf("VPN found: %s (interface %d)", p.VPNName, p.VPN)
	case p.VPN == 0:
		if err == nil {
			w.printf("VPN lost")
		}
	default:
		w.printf("VPN changed: %s (interface %d)", p.VPNName, p.VPN)
	}
	w.started = true
}

func (w *Watcher) Follow(ctx context.Context, changes <-chan struct{}) {
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-changes:
			timer.Reset(debounce)
		case <-timer.C:
			w.Refresh()
		}
	}
}

func Dialer(pair func() Pair) DialFunc {
	return func(ctx context.Context, network string, route Route, dst netip.AddrPort) (net.Conn, error) {
		p := pair()
		var index uint32
		switch route {
		case Direct:
			index = p.Normal
		case VPN:
			index = p.VPN
		}
		if index == 0 {
			return nil, fmt.Errorf("no %v adapter", route)
		}
		d := net.Dialer{
			Timeout: 10 * time.Second,
			Control: func(_, _ string, c syscall.RawConn) error {
				var optErr error
				err := c.Control(func(fd uintptr) {
					optErr = windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIF, int(bits.ReverseBytes32(index)))
				})
				return errors.Join(err, optErr)
			},
		}
		return d.DialContext(ctx, network+"4", dst.String())
	}
}
