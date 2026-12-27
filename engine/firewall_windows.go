package engine

import (
	"fmt"
	"net/netip"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

func Rules(sublayer wf.SublayerID, appID string, luid uint64) ([]*wf.Rule, error) {
	var rules []*wf.Rule
	add := func(name string, layer wf.LayerID, weight uint64, action wf.Action, hard bool, match ...*wf.Match) error {
		id, err := windows.GenerateGUID()
		if err != nil {
			return err
		}
		rules = append(rules, &wf.Rule{
			ID:         wf.RuleID(id),
			Name:       "splittunnel " + name,
			Layer:      layer,
			Sublayer:   sublayer,
			Weight:     weight,
			Conditions: match,
			Action:     action,
			HardAction: hard,
		})
		return nil
	}
	if err := add("permit self", wf.LayerALEAuthConnectV4, 1000, wf.ActionPermit, true,
		&wf.Match{Field: wf.FieldALEAppID, Op: wf.MatchTypeEqual, Value: appID}); err != nil {
		return nil, err
	}
	if err := add("permit adapter", wf.LayerALEAuthConnectV4, 1000, wf.ActionPermit, true,
		&wf.Match{Field: wf.FieldIPLocalInterface, Op: wf.MatchTypeEqual, Value: luid}); err != nil {
		return nil, err
	}
	if err := add("block IPv6", wf.LayerALEAuthConnectV6, 1000, wf.ActionBlock, false); err != nil {
		return nil, err
	}
	for _, p := range []string{"::1/128", "fe80::/10", "fc00::/7", "ff00::/8"} {
		if err := add("permit "+p, wf.LayerALEAuthConnectV6, 2000, wf.ActionPermit, false,
			&wf.Match{Field: wf.FieldIPRemoteAddress, Op: wf.MatchTypePrefix, Value: netip.MustParsePrefix(p)}); err != nil {
			return nil, err
		}
	}
	return rules, nil
}

func openFirewall(exe string, luid uint64) (session *wf.Session, err error) {
	appID, err := wf.AppID(exe)
	if err != nil {
		return nil, fmt.Errorf("app id: %w", err)
	}
	session, err = wf.New(&wf.Options{Name: "splittunnel", Dynamic: true})
	if err != nil {
		return nil, fmt.Errorf("session: %w", err)
	}
	defer func() {
		if err != nil {
			session.Close()
			session = nil
		}
	}()
	guid, err := windows.GenerateGUID()
	if err != nil {
		return session, err
	}
	sublayer := wf.SublayerID(guid)
	if err = session.AddSublayer(&wf.Sublayer{ID: sublayer, Name: "splittunnel", Weight: 0xFFFF}); err != nil {
		return session, fmt.Errorf("sublayer: %w", err)
	}
	rules, err := Rules(sublayer, appID, luid)
	if err != nil {
		return session, err
	}
	for _, r := range rules {
		if err = session.AddRule(r); err != nil {
			return session, fmt.Errorf("%s: %w", r.Name, err)
		}
	}
	return session, nil
}
