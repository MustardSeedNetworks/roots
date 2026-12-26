// SPDX-License-Identifier: BUSL-1.1

package httpserver_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
)

// pemPair is a generated leaf covering localhost and loopback.
type pemPair struct {
	cert, key []byte
	der       []byte
}

func newPEMPair(t *testing.T, notBefore, notAfter time.Time, names ...string) pemPair {
	t.Helper()
	if len(names) == 0 {
		names = []string{"localhost"}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	template := x509.Certificate{
		SerialNumber: serial,
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		DNSNames:     names,
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pemPair{
		cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		key:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		der:  der,
	}
}

func validPair(t *testing.T) pemPair {
	t.Helper()
	return newPEMPair(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
}

// stampNext gives path a modification time no poll has seen, so a rewrite
// that keeps the size is still a change on a filesystem with coarse times.
func stampNext(t *testing.T, path string, step int) {
	t.Helper()
	mod := time.Now().Add(time.Duration(step) * time.Minute)
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

// install overwrites the pair in place, which keeps each file's permissions
// (and on Windows its DACL), as a renewal does.
func install(t *testing.T, certPath, keyPath string, pair pemPair, step int) {
	t.Helper()
	writeFile(t, certPath, pair.cert)
	writeFile(t, keyPath, pair.key)
	stampNext(t, certPath, step)
	stampNext(t, keyPath, step)
}

// syncBuffer is a log sink the poll goroutine writes while the test reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) count(msg string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), msg)
}

// operatorListener listens on an operator pair in a fresh directory and serves
// "ok" on it.
func operatorListener(t *testing.T, pair pemPair, poll time.Duration, logs io.Writer) (ln *httpserver.Listener, certPath, keyPath string) {
	t.Helper()
	dir := t.TempDir()
	certPath, keyPath = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	install(t, certPath, keyPath, pair, 0)
	if logs == nil {
		logs = io.Discard
	}
	ln, err := httpserver.ListenPolling(context.Background(), httpserver.Config{
		BeforeServing: noUpdate,
		Addr:          "127.0.0.1:0",
		Explicit:      true,
		CertFile:      certPath,
		KeyFile:       keyPath,
		Logger:        slog.New(slog.NewTextHandler(logs, nil)),
	}, poll)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln, certPath, keyPath
}

// tlsDial dials addr trusting every pair given and returns the connection
// with its handshake done.
func tlsDial(t *testing.T, addr string, trusted ...pemPair) (*tls.Conn, error) {
	t.Helper()
	pool := x509.NewCertPool()
	for _, p := range trusted {
		pool.AppendCertsFromPEM(p.cert)
	}
	dialer := &tls.Dialer{Config: &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS13}}
	conn, err := dialer.DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	return conn.(*tls.Conn), nil
}

// servedDER is the leaf a new handshake gets.
func servedDER(t *testing.T, addr string, trusted ...pemPair) []byte {
	t.Helper()
	conn, err := tlsDial(t, addr, trusted...)
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	defer func() { _ = conn.Close() }()
	return conn.ConnectionState().PeerCertificates[0].Raw
}

// roundTrip sends one HTTP/1.1 request on conn and returns the body.
func roundTrip(t *testing.T, conn net.Conn) string {
	t.Helper()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// A reload serves the new pair to the next handshake while a connection made
// on the old pair keeps working.
func TestListenerReloadSwapsUnderLiveConnections(t *testing.T) {
	first, second := validPair(t), validPair(t)
	ln, certPath, keyPath := operatorListener(t, first, time.Hour, nil)
	addr := ln.Addr().String()

	live, err := tlsDial(t, addr, first)
	if err != nil {
		t.Fatalf("handshake: %v", err)
	}
	defer func() { _ = live.Close() }()
	if body := roundTrip(t, live); body != "ok" {
		t.Fatalf("body = %q", body)
	}

	install(t, certPath, keyPath, second, 1)
	if err = ln.Reload(); err != nil {
		t.Fatalf("Reload: %v", err)
	}
	if got := servedDER(t, addr, first, second); !bytes.Equal(got, second.der) {
		t.Error("a new handshake after Reload did not get the new certificate")
	}
	if got, want := ln.Fingerprint(), sha256Fingerprint(second.der); got != want {
		t.Errorf("Fingerprint = %s, want the new certificate's %s", got, want)
	}
	if body := roundTrip(t, live); body != "ok" {
		t.Errorf("the connection made before the reload answered %q", body)
	}
	if got := live.ConnectionState().PeerCertificates[0].Raw; !bytes.Equal(got, first.der) {
		t.Error("the connection made before the reload changed certificate")
	}
}

// A pair that does not load, or that is not valid now, is refused and the
// previous pair keeps serving.
func TestListenerReloadKeepsThePairWhenTheNewOneIsBad(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name  string
		plant func(t *testing.T, certPath, keyPath string)
	}{
		{"mismatched key", func(t *testing.T, certPath, keyPath string) {
			install(t, certPath, keyPath, pemPair{cert: validPair(t).cert, key: validPair(t).key}, 1)
		}},
		{"expired", func(t *testing.T, certPath, keyPath string) {
			install(t, certPath, keyPath, newPEMPair(t, now.Add(-2*time.Hour), now.Add(-time.Hour)), 1)
		}},
		{"not yet valid", func(t *testing.T, certPath, keyPath string) {
			install(t, certPath, keyPath, newPEMPair(t, now.Add(time.Hour), now.Add(2*time.Hour)), 1)
		}},
		{"garbage", func(t *testing.T, certPath, _ string) {
			writeFile(t, certPath, []byte("not a certificate"))
		}},
		{"missing key", func(t *testing.T, _, keyPath string) {
			if err := os.Remove(keyPath); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := validPair(t)
			logs := &syncBuffer{}
			ln, certPath, keyPath := operatorListener(t, first, time.Hour, logs)
			tt.plant(t, certPath, keyPath)
			if err := ln.Reload(); err == nil {
				t.Fatal("Reload accepted a bad pair")
			}
			if got := servedDER(t, ln.Addr().String(), first); !bytes.Equal(got, first.der) {
				t.Error("the previous pair stopped serving")
			}
			if got := logs.count("TLS certificate reload failed"); got != 1 {
				t.Errorf("logged the failure %d times, want 1", got)
			}
		})
	}
}

// replaceFile swaps data in at path in one rename, with modification time mod,
// so the poll never sees a half-written file. On Windows the rename is denied
// while the poll has the file open (Go opens without FILE_SHARE_DELETE), so it
// is retried, as a renewer replacing the files there has to.
func replaceFile(t *testing.T, path string, data []byte, mod time.Time) {
	t.Helper()
	tmp := path + ".new"
	writeFile(t, tmp, data)
	if err := os.Chtimes(tmp, mod, mod); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := os.Rename(tmp, path)
		if err == nil {
			return
		}
		if !errors.Is(err, fs.ErrPermission) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(time.Millisecond)
	}
}

// The poll serves a changed pair without a Reload call, and logs a bad pair
// once however many polls retry it.
func TestListenerPollReloadsChangedFiles(t *testing.T) {
	first, second := validPair(t), validPair(t)
	logs := &syncBuffer{}
	ln, certPath, keyPath := operatorListener(t, first, 10*time.Millisecond, logs)
	addr := ln.Addr().String()

	install(t, certPath, keyPath, second, 1)
	waitFor(t, "the poll to serve the new pair", func() bool {
		return bytes.Equal(servedDER(t, addr, first, second), second.der)
	})

	const failed = "TLS certificate reload failed"
	before := logs.count(failed)
	replaceFile(t, certPath, []byte("not a certificate"), time.Now().Add(2*time.Minute))
	waitFor(t, "the poll to try the bad pair", func() bool { return logs.count(failed) > before })
	logged := logs.count(failed)
	time.Sleep(100 * time.Millisecond) // about ten more polls of the same bad pair
	if got := logs.count(failed); got != logged {
		t.Errorf("the same bad pair was logged %d more times", got-logged)
	}
	if got := servedDER(t, addr, first, second); !bytes.Equal(got, second.der) {
		t.Error("a bad pair replaced the one being served")
	}
}

// A failed pair is retried even when the fix changes neither the files' time
// nor their size, as a chown or chmod after a renewal does not.
func TestListenerPollRetriesAFailedPairWithTheSameStamp(t *testing.T) {
	first, second := validPair(t), validPair(t)
	logs := &syncBuffer{}
	ln, certPath, keyPath := operatorListener(t, first, 10*time.Millisecond, logs)
	addr := ln.Addr().String()

	// Same length as the good certificate, but with no CERTIFICATE block.
	broken := bytes.Replace(second.cert, []byte("BEGIN CERTIFICATE"), []byte("BEGIN CERTIFICATX"), 1)
	mod := time.Now().Add(time.Minute)
	replaceFile(t, keyPath, second.key, mod)
	replaceFile(t, certPath, broken, mod)
	waitFor(t, "the poll to try the broken pair", func() bool {
		return logs.count("TLS certificate reload failed") > 0
	})

	replaceFile(t, certPath, second.cert, mod)
	waitFor(t, "the poll to retry and serve the fixed pair", func() bool {
		return bytes.Equal(servedDER(t, addr, first, second), second.der)
	})
}

// Handshakes racing reloads each get a whole pair, old or new (run with -race).
func TestListenerConcurrentHandshakesDuringReload(t *testing.T) {
	pairs := []pemPair{validPair(t), validPair(t)}
	ln, certPath, keyPath := operatorListener(t, pairs[0], time.Millisecond, nil)
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				conn, err := tlsDial(t, addr, pairs...)
				if err != nil {
					t.Errorf("handshake during reload: %v", err)
					return
				}
				_ = conn.Close()
			}
		})
	}
	for i := range 50 {
		install(t, certPath, keyPath, pairs[i%2], i+1)
		if err := ln.Reload(); err != nil {
			t.Errorf("Reload %d: %v", i, err)
		}
	}
	cancel()
	wg.Wait()
}

// Reloading a self-signed pair in CertDir accepts what a restart would load
// and writes nothing; a pair a restart would replace is refused.
func TestListenerReloadsTheManagedPairWithoutWriting(t *testing.T) {
	dir := t.TempDir()
	ln, err := httpserver.ListenPolling(context.Background(), httpserver.Config{
		BeforeServing: noUpdate,
		Addr:          "127.0.0.1:0",
		Explicit:      true,
		CertDir:       dir,
		Cert:          httpserver.CertOptions{DNSNames: []string{"localhost"}},
	}, time.Hour)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	certPath := filepath.Join(dir, httpserver.DefaultCertFileName)
	keyPath := filepath.Join(dir, httpserver.DefaultKeyFileName)
	started := ln.Fingerprint()
	before, err := os.Stat(certPath)
	if err != nil {
		t.Fatal(err)
	}

	if err = ln.Reload(); err != nil {
		t.Fatalf("Reload of the pair Listen wrote: %v", err)
	}
	after, err := os.Stat(certPath)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || ln.Fingerprint() != started {
		t.Error("Reload rewrote or replaced an unchanged pair")
	}

	elsewhere := newPEMPair(t, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), "elsewhere.test")
	install(t, certPath, keyPath, elsewhere, 1)
	if err = ln.Reload(); err == nil || !strings.Contains(err.Error(), "does not cover localhost") {
		t.Errorf("Reload of a pair not covering localhost = %v, want refused", err)
	}

	renewed := validPair(t)
	install(t, certPath, keyPath, renewed, 2)
	if err = ln.Reload(); err != nil {
		t.Fatalf("Reload of a covering pair: %v", err)
	}
	if got, want := ln.Fingerprint(), sha256Fingerprint(renewed.der); got != want {
		t.Errorf("Fingerprint = %s, want %s", got, want)
	}
}

// Close stops the poll before it returns, and a second Close does not hang.
func TestListenerCloseStopsThePoll(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	install(t, certPath, keyPath, validPair(t), 0)
	ln, err := httpserver.ListenPolling(context.Background(), httpserver.Config{
		BeforeServing: noUpdate,
		Addr:          "127.0.0.1:0", Explicit: true, CertFile: certPath, KeyFile: keyPath,
	}, time.Millisecond)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if err = ln.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	done := make(chan struct{})
	go func() {
		_ = ln.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a second Close hung")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
