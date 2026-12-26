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
// the key separately is read after both have landed. After a failed load it
// keeps trying on every poll, logging again only when the files or the error
// change. It stops when the listener is closed. On Windows a renewal that
// replaces a file by rename can be denied for the moment a load has it open,
// and should retry.
//
// A reload only loads and checks the files; it never writes them. A pair that
// fails to load, or that a restart would not accept, is logged and the
// previous pair keeps serving.
type Listener struct {
	net.Listener

	certs   *certSource
	before  func() error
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

// Fingerprint is the fingerprint ([FingerprintChain]) of the certificate being
// served now, which after a reload is not what the process started with.
func (l *Listener) Fingerprint() string {
	return FingerprintChain(l.certs.current.Load().Certificate)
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
	// served is the state of the files when the pair being served was loaded.
	served fileState
	// failed is the last load that failed, until one succeeds. While it is
	// set the poll keeps trying: a fix that changes only ownership or
	// permissions moves neither the time nor the size.
	failed *loadFailure
}

type loadFailure struct {
	state fileState
	err   string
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
	return s.reloadLocked(s.state(), false)
}

// reloadLocked loads the pair and serves it if it checks out. A poll passes
// quiet, so a failure it has already logged for these files is not logged
// again on every poll.
func (s *certSource) reloadLocked(state fileState, quiet bool) error {
	cert, err := s.load()
	if err != nil {
		err = fmt.Errorf("reload certificate %s: %w", s.certPath, err)
		failure := loadFailure{state: state, err: err.Error()}
		if !quiet || s.failed == nil || *s.failed != failure {
			s.logger.Error("TLS certificate reload failed; still serving the previous certificate", "error", err)
		}
		s.failed = &failure
		return err
	}
	s.served, s.failed = state, nil
	s.current.Store(&cert)
	s.logger.Info("reloaded TLS certificate",
		"cert_file", s.certPath,
		"valid_until", cert.Leaf.NotAfter.UTC().Format(time.RFC3339),
		"sha256", FingerprintChain(cert.Certificate))
	return nil
}

// watch polls the files until stop closes, reloading once a change settles
// and retrying while the last load failed.
func (s *certSource) watch(stop <-chan struct{}, stopped chan<- struct{}, interval time.Duration) {
	defer close(stopped)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	s.mu.Lock()
	pending := s.served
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
		if now != s.served || s.failed != nil {
			_ = s.reloadLocked(now, true)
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
