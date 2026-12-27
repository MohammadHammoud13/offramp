package engine

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi = windows.NewLazySystemDLL("iphlpapi.dll")
	tcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	udpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpTableOwnerPIDAll = 5
	udpTableOwnerPID    = 1
	tcpEstablished      = 5
)

func table(proc *windows.LazyProc, family, class uint32, rowSize int) ([][]byte, error) {
	size := uint32(4096)
	for range 8 {
		buf := make([]byte, size)
		ret, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
		if ret == 0 {
			n := int(binary.LittleEndian.Uint32(buf))
			if n > (len(buf)-4)/rowSize {
				return nil, errors.New("owner table is truncated")
			}
			out := make([][]byte, n)
			for i := range out {
				out[i] = buf[4+i*rowSize : 4+(i+1)*rowSize]
			}
			return out, nil
		}
		if windows.Errno(ret) != windows.ERROR_INSUFFICIENT_BUFFER {
			return nil, windows.Errno(ret)
		}
		size += 4096
	}
	return nil, errors.New("owner table keeps growing")
}

func endpoint(addr, port []byte) netip.AddrPort {
	a, _ := netip.AddrFromSlice(addr)
	return netip.AddrPortFrom(a, binary.BigEndian.Uint16(port))
}

type tcpRow struct {
	state, pid    uint32
	local, remote netip.AddrPort
}

func tcpRows() ([]tcpRow, error) {
	rows, err := table(tcpTable, windows.AF_INET, tcpTableOwnerPIDAll, 24)
	if err != nil {
		return nil, err
	}
	out := make([]tcpRow, len(rows))
	for i, r := range rows {
		out[i] = tcpRow{binary.LittleEndian.Uint32(r), binary.LittleEndian.Uint32(r[20:]), endpoint(r[4:8], r[8:10]), endpoint(r[12:16], r[16:18])}
	}
	return out, nil
}

func tcpOwnerPID(src, dst netip.AddrPort) (uint32, error) {
	rows, err := tcpRows()
	for _, r := range rows {
		if r.local == src && r.remote == dst {
			return r.pid, nil
		}
	}
	return 0, err
}

func udpOwnerPID(src netip.AddrPort) (uint32, error) {
	rows, err := table(udpTable, windows.AF_INET, udpTableOwnerPID, 12)
	if err != nil {
		return 0, err
	}
	var wildcard uint32
	for _, r := range rows {
		local := endpoint(r[0:4], r[4:6])
		pid := binary.LittleEndian.Uint32(r[8:])
		if local == src {
			return pid, nil
		}
		if local.Addr().IsUnspecified() && local.Port() == src.Port() {
			wildcard = pid
		}
	}
	if wildcard != 0 {
		return wildcard, nil
	}
	rows, err = table(udpTable, windows.AF_INET6, udpTableOwnerPID, 28)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		local := endpoint(r[0:16], r[20:22])
		if local.Addr().IsUnspecified() && local.Port() == src.Port() {
			return binary.LittleEndian.Uint32(r[24:]), nil
		}
	}
	return 0, nil
}

func imagePath(pid uint32) (string, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return "", err
	}
	return windows.UTF16ToString(buf[:n]), nil
}

func OwnerPath(network string, src, dst netip.AddrPort) (string, error) {
	var pid uint32
	var err error
	if network == "tcp" {
		pid, err = tcpOwnerPID(src, dst)
	} else {
		pid, err = udpOwnerPID(src)
	}
	if err != nil || pid == 0 {
		return "", err
	}
	return imagePath(pid)
}

func SelfPath() (string, error) { return imagePath(windows.GetCurrentProcessId()) }
