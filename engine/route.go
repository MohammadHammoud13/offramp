package engine

import (
	"net/netip"
	"path/filepath"
	"strings"
)

type Route int

const (
	Drop Route = iota
	Direct
	VPN
)

func (r Route) String() string { return [...]string{"drop", "direct", "vpn"}[r] }

const protonDir = `C:\Program Files\Proton\VPN\`

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func Decide(app, self string, direct []string, dst netip.Addr) Route {
	if app == "" || samePath(app, self) {
		return Drop
	}
	for _, d := range direct {
		if samePath(app, d) {
			return Direct
		}
	}
	clean := filepath.Clean(app)
	if len(clean) > len(protonDir) && strings.EqualFold(clean[:len(protonDir)], protonDir) && !dst.Unmap().IsPrivate() {
		return Direct
	}
	return VPN
}
