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

// One sender that opens connections and says nothing keeps a bounded number of
// them, and a client that speaks still gets through.
func TestAFloodOfSilentConnectionsIsBounded(t *testing.T) {
	addr, client := wrapped(t, httpserver.RedirectOptions{Timeout: time.Minute})
	const flood = 200
	silent := make([]net.Conn, flood)
	for i := range silent {
		silent[i] = dial(t, addr)
		defer func() { _ = silent[i].Close() }()
	}
	resp := get(t, client, "https://localhost:"+portOf(t, addr)+"/ping")
	_ = resp.Body.Close()

	open := 0
	for _, conn := range silent {
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
		if _, err := conn.Read(make([]byte, 1)); errors.Is(err, os.ErrDeadlineExceeded) {
			open++
		}
	}
	if open == 0 || open > 64 {
		t.Fatalf("%d of %d silent connections are still open; want some, and at most 64", open, flood)
	}
}
