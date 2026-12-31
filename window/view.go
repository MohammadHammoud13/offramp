package main

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"splittunnel/engine"
)

const (
	alreadyRunning = "The engine is already running in another program. Close it, then try again."
	noVPNWarning   = "Apps on the VPN have no internet until it is back. Direct apps may fail to open new sites."
	noNetWarning   = "Neither the VPN nor your direct connection is answering. This is a network problem, not a VPN one."
	leakWarning    = "Your VPN apps are connecting directly. Sites can see your real address."
	backWarning    = "The VPN is back, but your VPN apps still connect directly. Turn the switch off to put them back."
)

type Input struct {
	Snapshot    engine.Snapshot
	Config      engine.Config
	ConfigError string
	Notice      string
	Active      bool
	Reason      string
	Online      []string
	Self        string
	Sort        string
}

type Total struct{ Down, Up, Text, Used string }

type Row struct {
	Path, Name, Note string
	Checked, Exit    bool
	Route            string
	Down, Status     string
	Used             string
	used             uint64
}

type View struct {
	State, Detail, VPNName string
	Warnings               []string
	Retry, Locked          bool
	SwitchShown, SwitchOn  bool
	ShowMeter              bool
	StartupOn              bool
	StartupAllowed         bool
	StartupHome            string
	VPNFolders             []string
	VPN, Direct            Total
	Rows                   []Row
	Focus                  string
}

type Popup struct {
	State, Note         string
	VPNUsed, DirectUsed string
	Rows                []Row
}

const lingers = 30 * time.Second

type app struct {
	path   string
	at, on time.Time
}

type Memory struct {
	seen    map[string]app
	popped  map[string]app
	vpnName string
	at      time.Time
	last    map[string]engine.Traffic

	down                                 map[string]float64
	vpnDown, vpnUp, directDown, directUp float64
}

func key(path string) string { return strings.ToLower(filepath.Clean(path)) }

func listed(path, self string, vpnFolders []string) bool {
	return filepath.IsAbs(path) && !engine.InVPNFolder(path, vpnFolders) && key(path) != key(self)
}

func perSecond(bytes float64) string {
	kb := math.Round(bytes / 1e3)
	if bytes > 0 {
		kb = max(kb, 1)
	}
	if kb < 1000 {
		return fmt.Sprintf("%.0f KB/s", kb)
	}
	if math.Round(bytes/1e5) < 1000 {
		return fmt.Sprintf("%.1f MB/s", bytes/1e6)
	}
	return fmt.Sprintf("%.0f MB/s", bytes/1e6)
}

func amount(bytes uint64) string {
	n := float64(bytes)
	switch kb := math.Round(n / 1e3); {
	case bytes == 0:
		return "0 KB"
	case kb < 1000:
		return fmt.Sprintf("%.0f KB", max(kb, 1))
	case math.Round(n/1e5) < 10000:
		return fmt.Sprintf("%.1f MB", n/1e6)
	}
	return fmt.Sprintf("%.1f GB", n/1e9)
}

func order(by string) func(a, b Row) int {
	return func(a, b Row) int {
		if a.Checked != b.Checked {
			if a.Checked {
				return -1
			}
			return 1
		}
		if by == "used" {
			if c := cmp.Compare(b.used, a.used); c != 0 {
				return c
			}
		}
		return byName(a, b)
	}
}

func byName(a, b Row) int {
	return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Path, b.Path))
}

func (m *Memory) Read(s engine.Snapshot, now time.Time) {
	if s.VPNName != "" {
		m.vpnName = s.VPNName
	}
	seconds := now.Sub(m.at).Seconds()
	last := m.last
	m.at, m.last = now, map[string]engine.Traffic{}
	m.down, m.vpnDown, m.vpnUp, m.directDown, m.directUp = map[string]float64{}, 0, 0, 0, 0
	for _, a := range s.Apps {
		k := key(a.Path)
		m.last[k] = a
		if last == nil || seconds <= 0 {
			continue
		}
		p := last[k]
		rate := func(now, then uint64) float64 { return float64(since(now, then)) / seconds }
		v, d := rate(a.VPNDown, p.VPNDown), rate(a.DirectDown, p.DirectDown)
		m.down[k] += v + d
		m.vpnDown += v
		m.directDown += d
		m.vpnUp += rate(a.VPNUp, p.VPNUp)
		m.directUp += rate(a.DirectUp, p.DirectUp)
	}
}

func since(now, then uint64) uint64 {
	if now < then {
		return 0
	}
	return now - then
}

func (m *Memory) status(in Input) View {
	s := in.Snapshot
	v := View{State: "Off", Detail: "Checkboxes have no effect while Offramp is off", VPNName: cmp.Or(s.VPNName, m.vpnName), ShowMeter: !in.Config.HideMeter, VPNFolders: in.Config.VPNFolders, VPN: Total{Text: "Off"}, Direct: Total{Text: "Off"}}
	if in.Notice != "" {
		v.Warnings = append(v.Warnings, in.Notice)
	}
	switch {
	case in.ConfigError != "":
		v.Locked, v.Retry = true, true
		v.Warnings = append(v.Warnings, "config.json cannot be read: "+in.ConfigError+". Fix the file, then try again.")
	case !in.Active:
		v.Retry = true
		if in.Reason != "" {
			v.Warnings = append(v.Warnings, in.Reason)
		}
	case !s.Running:
		v.State, v.Detail = "Starting", "Setting up the tunnel"
	default:
		v.State = "On"
		v.VPN = Total{Down: perSecond(m.vpnDown), Up: perSecond(m.vpnUp)}
		v.Direct = Total{Down: perSecond(m.directDown), Up: perSecond(m.directUp)}
		health(&v, s)
	}
	var vpn, direct uint64
	for _, a := range s.Apps {
		vpn += a.VPNDown + a.VPNUp
		direct += a.DirectDown + a.DirectUp
	}
	v.VPN.Used, v.Direct.Used = amount(vpn), amount(direct)
	return v
}

func (m *Memory) Build(in Input) View {
	s := in.Snapshot

	checked, online := map[string]bool{}, map[string]bool{}
	found := map[string]string{}
	see := func(path string, set map[string]bool) {
		if !listed(path, in.Self, in.Config.VPNFolders) {
			return
		}
		k := key(path)
		set[k] = true
		if _, ok := found[k]; !ok {
			found[k] = filepath.Clean(path)
		}
	}
	for _, p := range in.Config.Direct {
		see(p, checked)
	}
	for _, p := range in.Online {
		see(p, online)
	}
	used := map[string]uint64{}
	for _, a := range s.Apps {
		used[key(a.Path)] += a.VPNDown + a.VPNUp + a.DirectDown + a.DirectUp
		if a.Open > 0 {
			see(a.Path, online)
		}
	}

	if m.seen == nil {
		m.seen = map[string]app{}
	}
	for k, p := range found {
		a, ok := m.seen[k]
		if !ok {
			a.path = p
		}
		if checked[k] || online[k] {
			a.at = m.at
		}
		if online[k] {
			a.on = m.at
		}
		m.seen[k] = a
	}

	v := m.status(in)

	for k, a := range m.seen {
		if !listed(a.path, in.Self, in.Config.VPNFolders) || !checked[k] && !online[k] && m.at.Sub(a.at) >= lingers {
			delete(m.seen, k)
			continue
		}
		p := a.path
		r := Row{Path: p, Name: filepath.Base(p), Note: filepath.Dir(p), Checked: checked[k], Route: "VPN", used: used[k]}
		if strings.EqualFold(r.Name, "msedgewebview2.exe") {
			r.Note = "Shared by several apps, so one checkbox changes them all"
		}
		switch {
		case r.Checked:
			r.Route, r.Exit = "Direct", true
		case v.SwitchOn:
			r.Route, r.Exit = "Direct, for now", true
		}
		switch {
		case !online[k]:
			r.Status = "Not online now"
		case v.State == "On":
			r.Down = perSecond(m.down[k])
		}
		if r.used > 0 || online[k] && v.State == "On" {
			r.Used = amount(r.used)
		}
		v.Rows = append(v.Rows, r)
	}
	slices.SortFunc(v.Rows, order(in.Sort))
	return v
}

func (m *Memory) Popup(in Input) Popup {
	window := m.seen
	m.seen = m.popped
	v := m.Build(in)
	m.popped, m.seen = m.seen, window
	if v.State != "On" {
		return Popup{State: v.State, Note: v.Detail, VPNUsed: v.VPN.Used, DirectUsed: v.Direct.Used}
	}
	p := Popup{State: v.Detail, VPNUsed: v.VPN.Used, DirectUsed: v.Direct.Used}
	for _, r := range v.Rows {
		on := m.popped[key(r.Path)].on
		switch {
		case !r.Exit:
			continue
		case r.Status == "":
		case !on.IsZero() && m.at.Sub(on) < lingers:
			r.Status, r.Down = "", perSecond(0)
		default:
			continue
		}
		p.Rows = append(p.Rows, r)
	}
	if len(p.Rows) == 0 {
		p.Note = "Every online app is using the VPN."
	}
	return p
}

func health(v *View, s engine.Snapshot) {
	named := func(text string) string {
		if v.VPNName == "" {
			return text
		}
		return text + ": " + v.VPNName
	}
	bad := s.VPN == engine.HealthLost || s.VPN == engine.HealthStuck
	v.SwitchOn = s.Bypass
	v.SwitchShown = s.Bypass || bad && s.Internet
	switch {
	case s.VPN == engine.HealthUnknown:
		v.Detail = "Checking the VPN"
	case s.VPN == engine.HealthOK:
		v.Detail = named("VPN connected")
	case !s.Internet:
		v.Detail = "No internet connection"
		v.VPN, v.Direct = Total{Text: "No internet"}, Total{Text: "No internet"}
		v.Warnings = append(v.Warnings, noNetWarning)
		return
	case s.VPN == engine.HealthStuck:
		v.Detail, v.VPN = named("VPN not answering"), Total{Text: "Not answering"}
	default:
		v.Detail, v.VPN = "VPN not connected", Total{Text: "Not connected"}
	}
	switch {
	case s.Bypass && s.VPN == engine.HealthOK:
		v.Warnings = append(v.Warnings, backWarning)
	case s.Bypass:
		v.Warnings = append(v.Warnings, leakWarning)
	case bad:
		v.Warnings = append(v.Warnings, noVPNWarning)
	}
}
