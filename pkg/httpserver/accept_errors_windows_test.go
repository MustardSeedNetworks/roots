// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"golang.org/x/sys/windows"
)

func TestRunningOutOfSocketsDoesNotEndTheListener(t *testing.T) {
	t.Parallel()
	for _, errno := range []syscall.Errno{windows.WSAEMFILE, windows.WSAENOBUFS} {
		ln := httpserver.RetryAccept(failingListener(t, errno, 2), nil)
		conn := dial(t, ln.Addr().String())
		defer func() { _ = conn.Close() }()
		accepted, err := ln.Accept()
		if err != nil {
			t.Errorf("Accept after %v = %v", errno, err)
			continue
		}
		_ = accepted.Close()
	}
}
