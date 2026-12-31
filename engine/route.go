package engine

import (
	"net/netip"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

type Route int

const (
	Drop Route = iota
	Direct
	VPN
)

func (r Route) String() string { return [...]string{"drop", "direct", "vpn"}[r] }

func samePath(a, b string) bool { return strings.EqualFold(filepath.Clean(a), filepath.Clean(b)) }

func inside(path, folder string) bool {
	clean, dir := filepath.Clean(path), filepath.Clean(folder)
	if !strings.HasSuffix(dir, `\`) {
		dir += `\`
	}
	return len(clean) > len(dir) && strings.EqualFold(clean[:len(dir)], dir)
}

func InVPNFolder(path string, folders []string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return inside(path, f) })
}

func tooBroad(folder string) (bool, error) {
	clean := filepath.Clean(folder)
	if strings.Trim(clean[len(filepath.VolumeName(clean)):], `\`) == "" {
		return true, nil
	}
	for _, id := range []*windows.KNOWNFOLDERID{
		windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86, windows.FOLDERID_Windows, windows.FOLDERID_ProgramData,
		windows.FOLDERID_UserProfiles, windows.FOLDERID_Profile, windows.FOLDERID_LocalAppData, windows.FOLDERID_RoamingAppData,
	} {
		system, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			return false, err
		}
		switch {
		case samePath(clean, system) || inside(system, clean):
			return true, nil
		case id == windows.FOLDERID_Windows && inside(clean, system):
			return true, nil
		case id == windows.FOLDERID_ProgramFiles:
			if apps := filepath.Join(system, "WindowsApps"); samePath(clean, apps) || inside(apps, clean) {
				return true, nil
			}
		}
	}
	return false, nil
}

func defaultVPNFolders() ([]string, error) {
	files, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return nil, err
	}
	return []string{filepath.Join(files, "Proton", "VPN")}, nil
}

func Decide(app, self string, direct, vpnFolders []string, dst netip.Addr) Route {
	if app == "" || samePath(app, self) {
		return Drop
	}
	if InVPNFolder(app, vpnFolders) {
		if dst.Unmap().IsPrivate() {
			return VPN
		}
		return Direct
	}
	for _, d := range direct {
		if samePath(app, d) {
			return Direct
		}
	}
	return VPN
}
