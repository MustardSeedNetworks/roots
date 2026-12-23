// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"fmt"
	"net"
	"net/netip"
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

func addConns(p *pendingConns, n int, from func(i int) string) ([]*fakeConn, []*pendingConn) {
	conns, places := make([]*fakeConn, n), make([]*pendingConn, n)
	for i := range conns {
		conns[i] = &fakeConn{from: from(i)}
		places[i] = p.add(conns[i])
	}
	return conns, places
}

func one(address string) func(int) string { return func(int) string { return address } }

func TestOneSenderTakesOnlyItsOwnPlaces(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		from func(int) string
		want int
	}{
		"ipv4":             {one("192.0.2.1"), maxPendingPerSender},
		"one ipv6 network": {func(i int) string { return fmt.Sprintf("2001:db8::%x", i+1) }, maxPendingPerSender},
		"loopback":         {one("127.0.0.1"), maxPending - 1},
		"ipv6 loopback":    {one("::1"), maxPending - 1},
	} {
		var p pendingConns
		other, _ := addConns(&p, 1, one("192.0.2.9"))
		flood, _ := addConns(&p, 1000, tt.from)
		if open(flood) != tt.want || !flood[0].closed || flood[999].closed || other[0].closed {
			t.Errorf("%s: %d open, want %d; the other sender's closed: %t", name, open(flood), tt.want, other[0].closed)
		}
	}
}

func TestTheSenderWithTheMostMakesRoom(t *testing.T) {
	t.Parallel()
	var p pendingConns
	few, _ := addConns(&p, 3, one("192.0.2.9"))
	many, _ := addConns(&p, maxPendingPerSender, one("192.0.2.1"))
	addConns(&p, maxPending-maxPendingPerSender, func(i int) string { return fmt.Sprintf("198.51.100.%d", i) })
	if len(p.conns) != maxPending || open(many) != maxPendingPerSender-3 || open(few) != 3 {
		t.Fatalf("%d pending, %d of the busiest sender, %d of the other", len(p.conns), open(many), open(few))
	}
}

// Those that speak give up their place, however many come from one address.
func TestConnectionsThatSpeakAreNeverDropped(t *testing.T) {
	t.Parallel()
	var p pendingConns
	silent, _ := addConns(&p, maxPendingPerSender-1, one("192.0.2.1"))
	for range 100 {
		conns, places := addConns(&p, 1, one("192.0.2.1"))
		if !p.remove(places[0]) || conns[0].closed {
			t.Fatal("a connection that spoke was dropped")
		}
	}
	if open(silent) != maxPendingPerSender-1 || p.held[senderOf(silent[0].RemoteAddr())] != maxPendingPerSender-1 {
		t.Fatalf("%d open, held %v", open(silent), p.held)
	}
}

func TestAPlaceIsGivenUpOnce(t *testing.T) {
	t.Parallel()
	var p pendingConns
	conns, places := addConns(&p, 2, one("192.0.2.1"))
	if !p.remove(places[0]) || p.remove(places[0]) {
		t.Fatal("remove does not say whether the place was held")
	}
	p.closeAll()
	if conns[0].closed || !conns[1].closed || p.remove(places[1]) || len(p.held) != 0 {
		t.Fatal("closeAll closes what is pending, and only that")
	}
}
