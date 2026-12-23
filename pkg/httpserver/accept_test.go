// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"errors"
	"net"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// failing answers the first calls of Accept with err, as a process with too many
// open files does.
type failing struct {
	net.Listener
	err  error
	left atomic.Int32
}

func (f *failing) Accept() (net.Conn, error) {
	if f.left.Add(-1) >= 0 {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept", f.err)}
	}
	return f.Listener.Accept()
}

func failingListener(t *testing.T, err error, times int32) *failing {
	t.Helper()
	f := &failing{Listener: listenLoopback(t), err: err}
	f.left.Store(times)
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestTemporaryAcceptErrorsDoNotEndTheListener(t *testing.T) {
	t.Parallel()
	ln := httpserver.PlaintextRedirect(failingListener(t, syscall.EMFILE, 2), httpserver.RedirectOptions{})
	defer func() { _ = ln.Close() }()
	client := dial(t, ln.Addr().String())
	defer func() { _ = client.Close() }()
	if _, err := client.Write([]byte{0x16}); err != nil {
		t.Fatal(err)
	}
	conn, err := ln.Accept()
	if err != nil {
		t.Fatalf("Accept = %v; want the connection that came after the errors", err)
	}
	_ = conn.Close()
}

// A server that cannot accept again must hear it, so that its process ends.
func TestAPermanentAcceptErrorEndsTheListener(t *testing.T) {
	t.Parallel()
	ln := httpserver.PlaintextRedirect(failingListener(t, syscall.EINVAL, 1), httpserver.RedirectOptions{})
	defer func() { _ = ln.Close() }()
	if _, err := ln.Accept(); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("Accept = %v; want EINVAL", err)
	}
}

func TestClosingEndsTheWaitAfterATemporaryError(t *testing.T) {
	t.Parallel()
	ln := httpserver.PlaintextRedirect(failingListener(t, syscall.EMFILE, 1<<30), httpserver.RedirectOptions{})
	time.AfterFunc(50*time.Millisecond, func() { _ = ln.Close() })
	ended := make(chan error, 1)
	go func() {
		_, err := ln.Accept()
		ended <- err
	}()
	select {
	case err := <-ended:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Accept = %v; want net.ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Accept did not end")
	}
}

// silentAndOpen dials the listener that many times, says nothing, lets a client
// that speaks through, and counts the silent connections that are left.
func silentAndOpen(t *testing.T, silent int, dialOne func() net.Conn, speak func()) int {
	t.Helper()
	conns := make([]net.Conn, silent)
	for i := range conns {
		conns[i] = dialOne()
		defer func() { _ = conns[i].Close() }()
	}
	speak()
	open := 0
	for _, conn := range conns {
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Millisecond))
		if _, err := conn.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
			open++
		}
	}
	return open
}

// Loopback has no limit of its own, and the limit for all holds.
func TestAFloodOfSilentConnectionsIsBounded(t *testing.T) {
	addr, client := wrapped(t, httpserver.RedirectOptions{Timeout: time.Minute})
	open := silentAndOpen(t, 400, func() net.Conn { return dial(t, addr) }, func() {
		_ = get(t, client, "https://localhost:"+portOf(t, addr)+"/ping").Body.Close()
	})
	if open < 200 || open > 256 {
		t.Fatalf("%d of 400 silent connections are still open; want at most 256, and not far fewer", open)
	}
}
