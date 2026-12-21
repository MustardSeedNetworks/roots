// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// certPollInterval is how often [Listener] looks at the certificate files. A
// change is served once two polls in a row see the same files, so a renewed
// pair is live within two to three intervals.
const certPollInterval = 2 * time.Second

// Listener is the TLS listener [Listen] returns. It serves the certificate
// through GetCertificate and replaces it without a restart: on [Listener.Reload],
// and when its files change on disk. Connections already open keep the pair
// they handshook with; the next handshake gets the new one.
//
// The file poll compares each file's modification time and size, and reloads
// once two polls in a row agree, so a renewal that writes the certificate and
// the key separately is read after both have landed. It stops when the
// listener is closed.
//
// A reload only loads and checks the files; it never writes them. A pair that
// fails to load, or that a restart would not accept, is logged and the
// previous pair keeps serving.
type Listener struct {
	net.Listener

	certs   *certSource
	stop    chan struct{}
	stopped chan struct{}
	once    sync.Once
}

// Reload reads the certificate files now and serves them if they load and
// check out; otherwise the previous pair keeps serving and the error is
// returned (and logged). Roots installs no signal handler: a product that
// wants SIGHUP to reload wires it to this. Windows has no SIGHUP and relies on
// the file poll.
func (l *Listener) Reload() error { return l.certs.reload() }

// Fingerprint is the SHA-256 fingerprint ([Fingerprint]) of the certificate
// being served now, which after a reload is not what the process started with.
func (l *Listener) Fingerprint() string {
	return Fingerprint(l.certs.current.Load().Certificate[0])
}

// Close stops the file poll and closes the listener.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.stop) })
	<-l.stopped
	return l.Listener.Close()
}

// certSource holds the pair being served and replaces it.
type certSource struct {
	logger            *slog.Logger
	certPath, keyPath string
	// load reads and checks the pair. It never writes, so a reload cannot
	// trigger the poll that started it.
	load    func() (tls.Certificate, error)
	current atomic.Pointer[tls.Certificate]

	mu sync.Mutex
	// attempted is the state of the files at the last load, successful or
	// not: the poll does not retry a pair that already failed.
	attempted fileState
}

// fileState is what the poll compares: a missing or unreadable file is a
// state of its own.
type fileState struct{ cert, key fileStamp }

type fileStamp struct {
	exists  bool
	modTime int64
	size    int64
}

func stamp(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{exists: true, modTime: info.ModTime().UnixNano(), size: info.Size()}
}

func (s *certSource) state() fileState {
	return fileState{cert: stamp(s.certPath), key: stamp(s.keyPath)}
}

func (s *certSource) getCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	return s.current.Load(), nil
}

func (s *certSource) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(s.state())
}

func (s *certSource) reloadLocked(state fileState) error {
	s.attempted = state
	cert, err := s.load()
	if err != nil {
		err = fmt.Errorf("reload certificate %s: %w", s.certPath, err)
		s.logger.Error("TLS certificate reload failed; still serving the previous certificate", "error", err)
		return err
	}
	s.current.Store(&cert)
	s.logger.Info("reloaded TLS certificate",
		"cert_file", s.certPath,
		"valid_until", cert.Leaf.NotAfter.UTC().Format(time.RFC3339),
		"sha256", Fingerprint(cert.Leaf.Raw))
	return nil
}

// watch polls the files until stop closes, reloading once a change settles.
func (s *certSource) watch(stop <-chan struct{}, stopped chan<- struct{}, interval time.Duration) {
	defer close(stopped)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s.mu.Lock()
	pending := s.attempted
	s.mu.Unlock()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		now := s.state()
		if now != pending {
			pending = now
			continue
		}
		s.mu.Lock()
		if now != s.attempted {
			_ = s.reloadLocked(now)
		}
		s.mu.Unlock()
	}
}

// validityProblem reports why a parsed leaf is outside its validity window
// now, or "" when it is inside it.
func validityProblem(cert tls.Certificate) string {
	now := time.Now()
	switch {
	case now.Before(cert.Leaf.NotBefore):
		return "not valid until " + cert.Leaf.NotBefore.UTC().Format(time.RFC3339)
	case now.After(cert.Leaf.NotAfter):
		return "expired " + cert.Leaf.NotAfter.UTC().Format(time.RFC3339)
	}
	return ""
}

// loadOperatorPair loads an operator's pair for a reload and refuses one that
// is not valid now: a reload must not swap a working pair for a worse one.
func loadOperatorPair(certFile, keyFile string) (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("load certificate %s: %w", certFile, err)
	}
	if problem := validityProblem(cert); problem != "" {
		return tls.Certificate{}, fmt.Errorf("certificate %s: %s", certFile, problem)
	}
	return cert, nil
}
