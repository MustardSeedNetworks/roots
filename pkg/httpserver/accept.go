// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const (
	acceptPauseMin = 5 * time.Millisecond
	acceptPauseMax = time.Second
	acceptWarnings = time.Minute
)

// RetryAccept wraps ln so that Accept does not fail for an error that passes,
// such as too many open files: it pauses and tries again, as [net/http.Server]
// does. What Accept still returns is final, a closed listener included. It is
// for a loop of a product's own over Accept; [Listen] has it built in.
//
// A deadline set on ln is such an error too, so it does not end the loop. Close
// does, also during a pause.
//
// logger, when non-nil, gets a warning about such errors, at most one a minute.
func RetryAccept(ln net.Listener, logger *slog.Logger) net.Listener {
	return &retryingListener{Listener: ln, logger: logger, closed: make(chan struct{})}
}

type retryingListener struct {
	net.Listener
	logger *slog.Logger
	warned atomic.Int64 // when, in Unix nanoseconds
	closed chan struct{}
	once   sync.Once
}

func (l *retryingListener) Accept() (net.Conn, error) {
	for pause := acceptPauseMin; ; pause = min(2*pause, acceptPauseMax) {
		conn, err := l.Listener.Accept()
		if err == nil || !passes(err) {
			return conn, err
		}
		l.warn(err)
		select {
		case <-l.closed:
			return nil, net.ErrClosed
		case <-time.After(pause):
		}
	}
}

// passes is whether err may be gone at the next Accept. Go calls only some of
// those errors temporary.
func passes(err error) bool {
	var temporary interface{ Temporary() bool }
	return errors.As(err, &temporary) && temporary.Temporary() ||
		slices.ContainsFunc(outOfSockets, func(e syscall.Errno) bool { return errors.Is(err, e) })
}

func (l *retryingListener) warn(err error) {
	now, last := time.Now().UnixNano(), l.warned.Load()
	if l.logger == nil || last != 0 && now-last < int64(acceptWarnings) || !l.warned.CompareAndSwap(last, now) {
		return
	}
	l.logger.Warn("cannot accept connections for now, trying again",
		"event", "listener.accept_retry", "address", l.Addr().String(), "error", err)
}

func (l *retryingListener) Close() error {
	err := l.Listener.Close()
	l.once.Do(func() { close(l.closed) })
	return err
}

const (
	// maxPending and maxPendingPerSender bound the connections that have not
	// shown yet whether they speak TLS. A client does that with its first packet,
	// so ordinary use has a handful of them, also behind one shared address.
	// Together they stay well below 1024, the smallest usual limit of open files.
	maxPending          = 256
	maxPendingPerSender = 64
	// ipv6SenderBits is the IPv6 network that a host commonly has to itself.
	ipv6SenderBits = 64
)

// pendingConns are the connections whose first byte is awaited, or whose
// plaintext request is being answered. When there is no place left, an old one
// makes room for the new one: the sender's own oldest if it has all it may have,
// and otherwise the oldest of the sender with the most. Making the new one wait
// instead would let a sender that says nothing keep everybody out until the
// timeout, while a client that speaks gives up its place at once.
type pendingConns struct {
	mu    sync.Mutex
	conns []*pendingConn // oldest first
	held  map[netip.Prefix]int
}

type pendingConn struct {
	net.Conn
	sender netip.Prefix // not valid for anything but TCP
}

// limited is whether the places of c's sender are limited. A local proxy has all
// its clients at the loopback address, and another kind of socket has no address
// to tell senders apart.
func (c *pendingConn) limited() bool { return c.sender.IsValid() && !c.sender.Addr().IsLoopback() }

func (p *pendingConns) add(conn net.Conn) *pendingConn {
	c := &pendingConn{conn, senderOf(conn.RemoteAddr())}
	if old := p.place(c); old != nil {
		_ = old.Close()
	}
	return c
}

// place gives c a place, and returns the connection that lost its own for it.
func (p *pendingConns) place(c *pendingConn) *pendingConn {
	p.mu.Lock()
	defer p.mu.Unlock()
	var old *pendingConn
	switch {
	case c.limited() && p.held[c.sender] >= maxPendingPerSender:
		old = p.conns[slices.IndexFunc(p.conns, func(o *pendingConn) bool { return o.sender == c.sender })]
	case len(p.conns) >= maxPending:
		old = p.conns[0]
		for _, o := range p.conns {
			if p.held[o.sender] > p.held[old.sender] {
				old = o
			}
		}
	}
	if old != nil {
		p.drop(old)
	}
	if p.held == nil {
		p.held = map[netip.Prefix]int{}
	}
	p.conns = append(p.conns, c)
	p.held[c.sender]++
	return old
}

// remove gives up c's place. It is false if c had to make room, or was closed
// with the listener.
func (p *pendingConns) remove(c *pendingConn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.drop(c)
}

func (p *pendingConns) drop(c *pendingConn) bool {
	i := slices.Index(p.conns, c)
	if i < 0 {
		return false
	}
	p.conns = slices.Delete(p.conns, i, i+1)
	if p.held[c.sender]--; p.held[c.sender] == 0 {
		delete(p.held, c.sender)
	}
	return true
}

func (p *pendingConns) closeAll() {
	p.mu.Lock()
	conns := p.conns
	p.conns, p.held = nil, nil
	p.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func senderOf(remote net.Addr) netip.Prefix {
	tcp, ok := remote.(*net.TCPAddr)
	if !ok {
		return netip.Prefix{}
	}
	addr := tcp.AddrPort().Addr().Unmap()
	bits := addr.BitLen()
	if addr.Is6() && !addr.IsLoopback() {
		bits = ipv6SenderBits
	}
	sender, _ := addr.Prefix(bits)
	return sender
}
