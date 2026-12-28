package engine

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"time"

	"golang.org/x/sys/windows"
)

const serverPoll = 500 * time.Millisecond

func holdNameServerRoutes(ctx context.Context, c *Control, servers func(uint32) []netip.Addr, add, remove func(netip.Prefix) error, printf func(string, ...any)) {
	tick := time.NewTicker(serverPoll)
	defer tick.Stop()
	var held, wanted []netip.Addr
	failing := false
	apply := func() {
		var next []netip.Addr
		var failure error
		for _, s := range held {
			if slices.Contains(wanted, s) {
				next = append(next, s)
			} else if err := remove(netip.PrefixFrom(s, 32)); err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
				next, failure = append(next, s), err
			}
		}
		for _, s := range wanted {
			if slices.Contains(next, s) {
				continue
			}
			if err := add(netip.PrefixFrom(s, 32)); err != nil && !errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
				failure = err
			} else {
				next = append(next, s)
			}
		}
		switch {
		case len(held) == 0 && len(next) > 0:
			printf("name lookups to the VPN's servers now go through the engine")
		case len(held) > 0 && len(next) == 0:
			printf("name lookups to the VPN's servers no longer go through the engine")
		}
		if failure != nil && !failing {
			printf("cannot change a name server route: %v", failure)
		}
		held, failing = next, failure != nil
	}
	current := func() []netip.Addr { return servers(c.takenFrom()) }
	for {
		wanted = current()
		apply()
		for waiting := true; waiting; {
			select {
			case <-ctx.Done():
				wanted = nil
				apply()
				return
			case <-c.reroute:
				waiting = false
			case <-tick.C:
				waiting = !failing && slices.Equal(wanted, current())
			}
		}
	}
}
