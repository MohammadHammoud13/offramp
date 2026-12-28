package main

import (
	"time"

	"splittunnel/engine"
)

const (
	lasting  = 5 * time.Second
	downText = "Your VPN apps have no internet. Click to open Offramp, where you can let them connect directly for now."
)

var notices = map[string]struct{ title, body string }{
	"lost":  {"The VPN is lost", downText},
	"stuck": {"The VPN is stuck", downText},
	"back":  {"The VPN is back", "Your VPN apps still connect directly. Click to open Offramp and turn that off."},
}

type Notifier struct {
	seen, told, toldBack bool
	down, quiet, back    time.Time
	good                 time.Time
}

func held(since *time.Time, holds bool, now time.Time) bool {
	switch {
	case !holds:
		*since = time.Time{}
		return false
	case since.IsZero():
		*since = now
	}
	return now.Sub(*since) >= lasting
}

func (n *Notifier) Read(s engine.Snapshot, now time.Time) string {
	if !s.Running {
		*n = Notifier{}
		return ""
	}
	ok := s.VPN == engine.HealthOK
	bad := s.VPN == engine.HealthLost || s.VPN == engine.HealthStuck
	if held(&n.down, bad, now) {
		n.toldBack = false
	}
	if ok {
		n.seen = true
	}
	if held(&n.good, ok, now) {
		n.told = false
	}
	if bad && s.Bypass {
		n.told = true
	}
	if held(&n.quiet, bad && s.Internet && !s.Bypass, now) && n.seen && !n.told {
		n.told = true
		if s.VPN == engine.HealthStuck {
			return "stuck"
		}
		return "lost"
	}
	if held(&n.back, ok && s.Bypass, now) && !n.toldBack {
		n.toldBack = true
		return "back"
	}
	return ""
}
