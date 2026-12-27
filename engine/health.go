package engine

import (
	"context"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

const (
	checkEvery   = 10 * time.Second
	checkTimeout = 10 * time.Second
	dataFresh    = 10 * time.Second
	stuckAfter   = 3
)

var checkTargets = []netip.AddrPort{netip.MustParseAddrPort("1.1.1.1:443"), netip.MustParseAddrPort("8.8.8.8:443")}

type probe struct {
	route   Route
	result  chan bool
	cancel  context.CancelFunc
	started time.Time
}

func (p *probe) start(ctx context.Context, wg *sync.WaitGroup, dial DialFunc) {
	if p.result != nil || time.Since(p.started) < checkEvery {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	result := make(chan bool, 1)
	p.result, p.cancel, p.started = result, cancel, time.Now()
	wg.Go(func() {
		defer cancel()
		var answered atomic.Bool
		var dials sync.WaitGroup
		for _, target := range checkTargets {
			dials.Go(func() {
				conn, err := dial(ctx, "tcp", p.route, target)
				if err == nil {
					answered.Store(true)
					cancel()
					conn.Close()
				}
			})
		}
		dials.Wait()
		result <- answered.Load()
	})
}

func (p *probe) stop() {
	if p.cancel != nil {
		p.cancel()
	}
	p.result, p.started = nil, time.Time{}
}

func watchHealth(ctx context.Context, c *Control, received func() uint64, dial DialFunc, printf func(string, ...any)) {
	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.setHealth(HealthUnknown, true)
	defer c.setHealth(HealthUnknown, true)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()

	vpn, normal := probe{route: VPN}, probe{route: Direct}
	state, internet, failures := HealthUnknown, true, 0
	shownState, shownInternet := state, internet
	var seen Pair
	var total uint64
	var lastData time.Time
	for {
		p := c.adapters()
		if p != seen {
			seen = p
			vpn.stop()
			normal.stop()
			failures, lastData, total = 0, time.Time{}, received()
		}
		if n := received(); n > total {
			total, lastData = n, time.Now()
		}
		switch {
		case p.VPN == 0:
			state = HealthLost
		case !lastData.IsZero() && time.Since(lastData) < dataFresh:
			vpn.stop()
			state, failures = HealthOK, 0
		default:
			vpn.start(ctx, &wg, dial)
		}
		switch {
		case state == HealthOK && failures == 0:
			normal.stop()
			internet = true
		case state == HealthUnknown && failures == 0:
		case p.Normal == 0:
			internet = false
		default:
			normal.start(ctx, &wg, dial)
		}

		c.setHealth(state, internet)
		if state != shownState {
			switch {
			case state == HealthStuck:
				printf("VPN not answering")
			case state == HealthOK && shownState != HealthUnknown:
				printf("VPN answering again")
			}
			shownState = state
		}
		if internet != shownInternet {
			if internet {
				printf("normal internet answering again")
			} else {
				printf("normal internet not answering")
			}
			shownInternet = internet
		}

		select {
		case <-ctx.Done():
			return
		case <-c.changed:
		case <-tick.C:
		case ok := <-vpn.result:
			vpn.result = nil
			switch {
			case c.adapters() != seen:
			case ok:
				state, failures = HealthOK, 0
			default:
				if failures++; failures >= stuckAfter {
					state = HealthStuck
				}
			}
		case ok := <-normal.result:
			normal.result = nil
			if c.adapters() == seen {
				internet = ok
			}
		}
	}
}
