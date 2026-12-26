// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package httpserver_test

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

const fewFilesDir = "ROOTS_TEST_FEW_FILES_DIR"

// reporting says once that the process ran out of files.
type reporting struct {
	net.Listener
	once sync.Once
}

func (r *reporting) Accept() (net.Conn, error) {
	conn, err := r.Listener.Accept()
	if errors.Is(err, syscall.EMFILE) {
		r.once.Do(func() { fmt.Println("full") })
	}
	return conn, err
}

func serveTLS(ln net.Listener, cert tls.Certificate) *httpserver.Serving {
	return httpserver.Serve(&http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "served")
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}, tls.NewListener(httpserver.PlaintextRedirect(ln, httpserver.RedirectOptions{Timeout: time.Minute}),
		&tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}))
}

// TestServeWithFewFiles is the process of the test below.
func TestServeWithFewFiles(t *testing.T) {
	dir := os.Getenv(fewFilesDir)
	if dir == "" {
		t.Skip("helper process")
	}
	cert, err := httpserver.EnsureCertificate(nil, filepath.Join(dir, httpserver.DefaultCertFileName),
		filepath.Join(dir, httpserver.DefaultKeyFileName), httpserver.CertOptions{DNSNames: []string{"localhost"}})
	if err != nil {
		t.Fatal(err)
	}
	raw := listenLoopback(t)
	serveTLS(&reporting{Listener: raw}, cert)
	if err = syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: 40, Max: 40}); err != nil {
		t.Fatal(err)
	}
	fmt.Println("listening " + raw.Addr().String())
	_, _ = io.Copy(io.Discard, os.Stdin) // until the test ends
}

func TestAProcessThatRanOutOfFilesAnswersAgain(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestServeWithFewFiles$")
	cmd.Env = append(os.Environ(), fewFilesDir+"="+dir)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close(); _ = cmd.Wait() }()
	lines := bufio.NewScanner(stdout)
	next := func(want string) string {
		t.Helper()
		if !lines.Scan() || !strings.HasPrefix(lines.Text(), want) {
			t.Fatalf("the process said %q; want %q", lines.Text(), want)
		}
		return strings.TrimPrefix(lines.Text(), want)
	}
	addr := next("listening ")

	silent := make([]net.Conn, 50)
	for i := range silent {
		silent[i] = dial(t, addr)
	}
	next("full")
	for _, conn := range silent {
		_ = conn.Close()
	}

	client := trusting(t, filepath.Join(dir, httpserver.DefaultCertFileName))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://localhost:"+portOf(t, addr)+"/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, getErr := client.Do(req)
		if getErr == nil {
			_ = resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer after the files were released: %v", getErr)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The connections of a unix socket have no address, and are not all one sender.
func TestAUnixSocketHasNoLimitForOneSender(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "roots") // t.TempDir is too long for a socket's name
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	raw, err := new(net.ListenConfig).Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln := httpserver.PlaintextRedirect(raw, httpserver.RedirectOptions{Timeout: time.Minute})
	defer func() { _ = ln.Close() }()
	dialOne := func() net.Conn {
		conn, dialErr := new(net.Dialer).DialContext(t.Context(), "unix", path)
		if dialErr != nil {
			t.Fatal(dialErr)
		}
		return conn
	}
	open := silentAndOpen(t, 100, dialOne, func() {
		speaking := dialOne()
		defer func() { _ = speaking.Close() }()
		if _, writeErr := speaking.Write([]byte{0x16}); writeErr != nil {
			t.Fatal(writeErr)
		}
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			t.Fatal(acceptErr)
		}
		_ = conn.Close()
	})
	if open != 100 {
		t.Fatalf("%d of 100 silent connections are still open", open)
	}
}
