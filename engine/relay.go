package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/tun"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
	"gvisor.dev/gvisor/pkg/waiter"
)

const (
	nicID      = 1
	mtu        = 1420
	udpIdle    = 30 * time.Second
	tcpIdle    = 5 * time.Minute
	appTimeout = 15 * time.Second
)

var ownSubnet = netip.MustParsePrefix("10.255.77.0/30")

type OwnerFunc func(network string, src, dst netip.AddrPort) (app string, err error)

type DialFunc func(ctx context.Context, network string, route Route, dst netip.AddrPort) (net.Conn, error)

type Flow struct {
	Network, App string
	Dst          netip.AddrPort
	Route        Route
	Err          error
	Took         time.Duration
}

var errChanged = errors.New("closed by a settings change")

type relay struct {
	ctx    context.Context
	c      *Control
	owner  OwnerFunc
	dial   DialFunc
	report func(Flow)

	mu      sync.Mutex
	stopped bool
	wg      sync.WaitGroup
}

func StartRelay(ctx context.Context, dev tun.Device, c *Control, owner OwnerFunc, dial DialFunc, report func(Flow)) (wait func() error, err error) {
	s := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(1024, mtu, "")
	for _, step := range []func() tcpip.Error{
		func() tcpip.Error { return s.CreateNIC(nicID, link) },
		func() tcpip.Error { return s.SetPromiscuousMode(nicID, true) },
		func() tcpip.Error { return s.SetSpoofing(nicID, true) },
	} {
		if err := step(); err != nil {
			s.Destroy()
			return nil, fmt.Errorf("netstack: %v", err)
		}
	}
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nicID}})

	ctx, cancel := context.WithCancel(ctx)
	r := &relay{ctx: ctx, c: c, owner: owner, dial: dial, report: report}
	s.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s, 0, 512, r.tcp).HandlePacket)
	s.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s, r.udp).HandlePacket)

	var readErr error
	var pumps sync.WaitGroup
	pumps.Go(func() {
		defer cancel()
		bufs, sizes := [][]byte{make([]byte, 65535)}, []int{0}
		for {
			if _, err := dev.Read(bufs, sizes, 0); err != nil {
				if ctx.Err() == nil {
					readErr = fmt.Errorf("adapter read: %w", err)
				}
				return
			}
			p := bufs[0][:sizes[0]]
			if len(p) < 20 || p[0]>>4 != 4 || p[16] >= 224 || ownSubnet.Contains(netip.AddrFrom4([4]byte(p[16:20]))) {
				continue
			}
			pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(bytes.Clone(p))})
			link.InjectInbound(header.IPv4ProtocolNumber, pkt)
			pkt.DecRef()
		}
	})
	pumps.Go(func() {
		for {
			pkt := link.ReadContext(ctx)
			if pkt == nil {
				return
			}
			view := pkt.ToView()
			pkt.DecRef()
			dev.Write([][]byte{view.AsSlice()}, 0)
			view.Release()
		}
	})
	done := make(chan error, 1)
	go func() {
		<-ctx.Done()
		r.mu.Lock()
		r.stopped = true
		r.mu.Unlock()
		closeErr := dev.Close()
		pumps.Wait()
		s.Close()
		r.wg.Wait()
		s.Wait()
		link.Close()
		done <- errors.Join(readErr, closeErr)
	}()
	return func() error { return <-done }, nil
}

func (r *relay) begin() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return false
	}
	r.wg.Add(1)
	return true
}

func (r *relay) classify(network string, id stack.TransportEndpointID) (Flow, *record) {
	src := netip.AddrPortFrom(id.Remote.Addr().Unmap(), id.Remote.Port())
	dst := netip.AddrPortFrom(id.Local.Addr().Unmap(), id.Local.Port())
	app, err := r.owner(network, src, dst)
	rec, planErr := r.c.open(r.ctx, app, dst)
	f := Flow{Network: network, App: app, Dst: dst}
	if rec == nil {
		if err == nil {
			err = planErr
		}
		if err == nil {
			err = errors.New("dropped")
		} else {
			err = fmt.Errorf("dropped: %w", err)
		}
		f.Err = err
	} else {
		f.Route = rec.route
	}
	return f, rec
}

func (r *relay) connect(network string, rec *record) (net.Conn, error) {
	out, err := r.dial(rec.ctx, network, rec.route, rec.target)
	if rec.ctx.Err() == nil {
		return out, err
	}
	if err == nil {
		out.Close()
	}
	return nil, errChanged
}

func (r *relay) done(f Flow, start time.Time, err error) {
	if r.ctx.Err() != nil {
		return
	}
	f.Err, f.Took = err, time.Since(start)
	r.report(f)
}

func (r *relay) tcp(req *tcp.ForwarderRequest) {
	if !r.begin() {
		req.Complete(false)
		return
	}
	defer r.wg.Done()
	start := time.Now()
	f, rec := r.classify("tcp", req.ID())
	if rec == nil {
		r.done(f, start, f.Err)
		req.Complete(false)
		return
	}
	defer r.c.close(rec)
	out, err := r.connect("tcp", rec)
	if err != nil {
		r.done(f, start, err)
		req.Complete(true)
		return
	}
	var wq waiter.Queue
	giveUp := time.AfterFunc(appTimeout, func() { wq.Notify(waiter.WritableEvents) })
	ep, terr := req.CreateEndpoint(&wq)
	giveUp.Stop()
	if terr != nil {
		r.done(f, start, fmt.Errorf("app did not answer: %v", terr))
		req.Complete(true)
		out.Close()
		return
	}
	req.Complete(false)
	r.done(f, start, nil)
	r.pipe(rec, gonet.NewTCPConn(&wq, ep), out, tcpIdle)
}

func (r *relay) udp(req *udp.ForwarderRequest) bool {
	start := time.Now()
	f, rec := r.classify("udp", req.ID())
	if rec == nil {
		r.done(f, start, f.Err)
		return false
	}
	var wq waiter.Queue
	ep, terr := req.CreateEndpoint(&wq)
	if terr != nil {
		r.c.close(rec)
		r.done(f, start, fmt.Errorf("endpoint: %v", terr))
		return true
	}
	in := gonet.NewUDPConn(&wq, ep)
	if !r.begin() {
		r.c.close(rec)
		in.Close()
		return true
	}
	go func() {
		defer r.wg.Done()
		defer r.c.close(rec)
		out, err := r.connect("udp", rec)
		r.done(f, start, err)
		if err != nil {
			in.Close()
			return
		}
		r.pipe(rec, in, out, udpIdle)
	}()
	return true
}

func (r *relay) pipe(rec *record, a, b net.Conn, idle time.Duration) {
	closeBoth := func() {
		a.Close()
		b.Close()
	}
	defer closeBoth()
	defer context.AfterFunc(rec.ctx, closeBoth)()
	timer := time.AfterFunc(idle, closeBoth)
	defer timer.Stop()
	copyTo := func(dst, src net.Conn, count *atomic.Uint64) {
		buf := make([]byte, 65535)
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if rec.ctx.Err() != nil {
					closeBoth()
					return
				}
				timer.Reset(idle)
				written, werr := dst.Write(buf[:n])
				count.Add(uint64(written))
				if werr != nil {
					closeBoth()
					return
				}
			}
			if err != nil {
				if half, ok := dst.(interface{ CloseWrite() error }); ok && err == io.EOF {
					half.CloseWrite()
				} else {
					closeBoth()
				}
				return
			}
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() { copyTo(a, b, rec.down) })
	copyTo(b, a, rec.up)
	wg.Wait()
}

type Log struct {
	mu      sync.Mutex
	w       io.Writer
	verbose bool
	repeats map[string]int
}

func NewLog(w io.Writer, verbose bool) *Log {
	return &Log{w: w, verbose: verbose, repeats: map[string]int{}}
}

func (l *Log) Printf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.printf(format, args...)
}

func (l *Log) printf(format string, args ...any) {
	fmt.Fprintf(l.w, time.Now().Format("15:04:05.000 ")+format+"\n", args...)
}

func (l *Log) Report(f Flow) {
	app := "?"
	if f.App != "" {
		app = filepath.Base(f.App)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	result := "ok"
	if f.Err != nil {
		err := f.Err
		var op *net.OpError
		if !l.verbose && errors.As(err, &op) {
			err = op.Err
		}
		result = "error: " + err.Error()
		key := app + " " + result
		if n, seen := l.repeats[key]; seen {
			l.repeats[key] = n + 1
			return
		}
		l.repeats[key] = 0
	}
	dst := ""
	if l.verbose {
		dst = " -> " + f.Dst.String()
	}
	l.printf("%s %s %v %s %dms%s", f.Network, app, f.Route, result, f.Took.Milliseconds(), dst)
}

func (l *Log) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for key, n := range l.repeats {
		if n == 0 {
			delete(l.repeats, key)
			continue
		}
		l.printf("%s (%d more)", key, n)
		l.repeats[key] = 0
	}
}
