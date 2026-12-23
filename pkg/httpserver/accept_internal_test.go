// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
	"testing"
)

type fakeConn struct {
	net.Conn
	from   string
	closed bool
}

func (c *fakeConn) RemoteAddr() net.Addr {
	return net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(c.from), 1))
}

func (c *fakeConn) Close() error { c.closed = true; return nil }

func open(conns []*fakeConn) int {
	n := 0
	for _, c := range conns {
		if !c.closed {
			n++
		}
	}
	return n
}

func TestPendingConnsMakeRoom(t *testing.T) {
	t.Parallel()
	add := func(p *pendingConns, n int, from func(i int) string) []*fakeConn {
		conns := make([]*fakeConn, n)
		for i := range conns {
			conns[i] = &fakeConn{from: from(i)}
			p.add(conns[i])
		}
		return conns
	}
	one := func(address string) func(int) string { return func(int) string { return address } }

	t.Run("one sender takes only its own places", func(t *testing.T) {
		t.Parallel()
		for name, from := range map[string]func(int) string{
			"ipv4":             one("192.0.2.1"),
			"one ipv6 network": func(i int) string { return fmt.Sprintf("2001:db8::%x", i+1) },
		} {
			var p pendingConns
			other := add(&p, 1, one("192.0.2.9"))
			flood := add(&p, 1000, from)
			if open(flood) != maxPendingPerSender || !flood[0].closed || flood[999].closed || other[0].closed {
				t.Errorf("%s: %d open, the other sender's closed: %t", name, open(flood), other[0].closed)
			}
		}
	})
	t.Run("the sender with the most makes room", func(t *testing.T) {
		t.Parallel()
		var p pendingConns
		add(&p, 3, one("192.0.2.9"))
		many := add(&p, maxPendingPerSender, one("192.0.2.1"))
		add(&p, 1000, func(i int) string { return fmt.Sprintf("198.51.%d.%d", i/250, i%250) })
		if len(p.conns) != maxPending || open(many) >= maxPendingPerSender {
			t.Fatalf("%d pending, %d of the busiest sender", len(p.conns), open(many))
		}
		last := add(&p, 1, one("192.0.2.77"))
		if last[0].closed || slices.IndexFunc(p.conns, func(c pendingConn) bool { return c.Conn == last[0] }) < 0 {
			t.Fatal("the newest connection got no place")
		}
	})
	t.Run("a place is given up once", func(t *testing.T) {
		t.Parallel()
		var p pendingConns
		conns := add(&p, 2, one("192.0.2.1"))
		if !p.remove(conns[0]) || p.remove(conns[0]) {
			t.Fatal("remove does not say whether the place was held")
		}
		p.closeAll()
		if conns[0].closed || !conns[1].closed || p.remove(conns[1]) {
			t.Fatal("closeAll closes what is pending, and only that")
		}
	})
}
