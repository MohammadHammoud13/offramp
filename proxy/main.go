package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"splittunnel/engine"
)

const (
	address          = "127.0.0.1:18793"
	statusHost       = "offramp.invalid"
	handshakeTimeout = 10 * time.Second
	dialTimeout      = 10 * time.Second

	replyOK          = 0
	replyNotAllowed  = 2
	replyUnreachable = 4
	replyBadCommand  = 7
	replyBadAddress  = 8
)

var sharedRange = netip.MustParsePrefix("100.64.0.0/10")

func engineRunning() bool {
	name, err := windows.UTF16PtrFromString(`Global\splittunnel`)
	if err != nil {
		return false
	}
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name)
	if err == nil {
		windows.CloseHandle(h)
	}
	return err == nil || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

func browsers() ([]string, error) {
	var paths []string
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_ProgramFiles, windows.FOLDERID_ProgramFilesX86} {
		dir, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			return nil, err
		}
		paths = append(paths, filepath.Join(dir, `Google\Chrome\Application\chrome.exe`))
	}
	return paths, nil
}

func allowed(app string, browsers []string) bool {
	for _, b := range browsers {
		if strings.EqualFold(filepath.Clean(app), b) {
			return true
		}
	}
	return false
}

func public(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() && !sharedRange.Contains(a)
}

func dial(ctx context.Context, host string, port uint16) (net.Conn, error) {
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return nil, err
	}
	err = errors.New("no public IPv4 address")
	for _, a := range addrs {
		a = a.Unmap()
		if !public(a) {
			continue
		}
		var d net.Dialer
		conn, dialErr := d.DialContext(ctx, "tcp4", netip.AddrPortFrom(a, port).String())
		if dialErr == nil {
			return conn, nil
		}
		err = dialErr
	}
	return nil, err
}

func reply(conn net.Conn, code byte) error {
	_, err := conn.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

func request(conn net.Conn) (host string, port uint16, err error) {
	buf := make([]byte, 257)
	read := func(n int) ([]byte, error) {
		_, err := io.ReadFull(conn, buf[:n])
		return buf[:n], err
	}
	b, err := read(2)
	if err != nil {
		return "", 0, err
	}
	if b[0] != 5 {
		return "", 0, errors.New("not SOCKS5")
	}
	if b, err = read(int(b[1])); err != nil {
		return "", 0, err
	}
	if !strings.Contains(string(b), "\x00") {
		conn.Write([]byte{5, 0xff})
		return "", 0, errors.New("the client wants a password")
	}
	if _, err = conn.Write([]byte{5, 0}); err != nil {
		return "", 0, err
	}
	if b, err = read(4); err != nil {
		return "", 0, err
	}
	command, kind := b[1], b[3]
	if command != 1 {
		reply(conn, replyBadCommand)
		return "", 0, errors.New("only CONNECT is supported")
	}
	switch kind {
	case 1:
		if b, err = read(4); err != nil {
			return "", 0, err
		}
		host = netip.AddrFrom4([4]byte(b)).String()
	case 3:
		if b, err = read(1); err != nil {
			return "", 0, err
		}
		if b, err = read(int(b[0])); err != nil {
			return "", 0, err
		}
		host = string(b)
	default:
		reply(conn, replyBadAddress)
		return "", 0, errors.New("only IPv4 and names are supported")
	}
	if b, err = read(2); err != nil {
		return "", 0, err
	}
	return host, binary.BigEndian.Uint16(b), nil
}

func status(conn net.Conn) {
	if reply(conn, replyOK) != nil {
		return
	}
	if _, err := conn.Read(make([]byte, 4096)); err != nil {
		return
	}
	body := "off"
	if engineRunning() {
		body = "on"
	}
	fmt.Fprintf(conn, "HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nCache-Control: no-store\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
}

func pipe(a, b net.Conn) {
	var wg sync.WaitGroup
	copyTo := func(dst, src net.Conn) {
		if _, err := io.Copy(dst, src); err != nil {
			a.Close()
			b.Close()
			return
		}
		dst.(*net.TCPConn).CloseWrite()
	}
	wg.Go(func() { copyTo(a, b) })
	copyTo(b, a)
	wg.Wait()
}

func serve(conn net.Conn, browsers []string) error {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(handshakeTimeout))
	app, err := engine.OwnerPath("tcp", conn.RemoteAddr().(*net.TCPAddr).AddrPort(), conn.LocalAddr().(*net.TCPAddr).AddrPort())
	if err != nil {
		return fmt.Errorf("cannot tell which program is asking: %w", err)
	}
	if !allowed(app, browsers) {
		return fmt.Errorf("refused %q, which is not Chrome", filepath.Base(app))
	}
	host, port, err := request(conn)
	if err != nil {
		return err
	}
	if host == statusHost && port == 80 {
		status(conn)
		return nil
	}
	if !engineRunning() {
		reply(conn, replyNotAllowed)
		return errors.New("refused a site, because Offramp is not running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()
	out, err := dial(ctx, host, port)
	if err != nil {
		conn.SetDeadline(time.Now().Add(handshakeTimeout))
		reply(conn, replyUnreachable)
		return errors.New("a picked site could not be reached")
	}
	defer out.Close()
	conn.SetDeadline(time.Time{})
	if err := reply(conn, replyOK); err != nil {
		return err
	}
	pipe(conn, out)
	return nil
}

func run() error {
	paths, err := browsers()
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		return err
	}
	log.Printf("listening on %s for Chrome only, press Ctrl+C to stop", address)
	if !engineRunning() {
		log.Print("Offramp is not running, so picked sites are refused until it is")
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		go func() {
			if err := serve(conn, paths); err != nil && !errors.Is(err, io.EOF) {
				log.Print(err)
			}
		}()
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
