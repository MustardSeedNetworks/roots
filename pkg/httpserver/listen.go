// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/servicefiles"
)

// DefaultCertFileName and DefaultKeyFileName are the names [Listen] uses
// inside Config.CertDir when the operator configured no certificate.
const (
	DefaultCertFileName = servicefiles.CertName
	DefaultKeyFileName  = servicefiles.KeyName
)

// Config describes the one listener the products bind.
type Config struct {
	// Addr is the address to listen on, "host:port".
	Addr string

	// Explicit marks Addr as operator-supplied. An operator who names a port
	// is asking for that port, so the canonical-port fallback does not run and
	// a collision is reported instead of hidden. Leave it false for the
	// product's own default port.
	Explicit bool

	// MinVersion is the minimum TLS version. Zero means TLS 1.3, which is what
	// seed, stem and niac already require; [tls.VersionTLS12] is the floor the
	// fleet allows and anything below it is refused.
	MinVersion uint16

	// CertFile and KeyFile are an operator's certificate. When either is
	// empty, [Listen] uses CertDir and generates a self-signed pair there.
	CertFile string
	KeyFile  string

	// CertDir holds the generated self-signed pair. Empty means the working
	// directory's "certs"; a relative path is taken relative to the working
	// directory too. [Listen] makes it absolute before the directory is
	// secured, so the pair lands where the operator would look for it.
	CertDir string

	// Cert describes the certificate to generate when none is configured.
	Cert CertOptions

	// BeforeServing is called by [Start] once everything that can fail is done and before
	// the first request is served; on an error nothing is served. It is required, and is
	// update.Product.Answering: without it an update that was cut off would take data that
	// people have worked with for data of a release that never answered.
	BeforeServing func() error

	// Logger records the fallback warning, a generated or replaced
	// self-signed certificate, and plaintext redirects.
	Logger *slog.Logger
}

// Listen binds the product's HTTPS listener: the canonical-port fallback, the
// TLS configuration, the self-signed default, and the same-port plaintext
// redirect, in one call.
//
// The returned listener already serves TLS, so the caller passes it to
// [net/http.Server.Serve] rather than ServeTLS, and reads the port it actually
// got from Addr — the fallback windows of the four products overlap, so the
// bound port is the only honest source for a log line or a /__version answer.
// The certificate it serves follows its files on disk; see [Listener].
//
// A product that deliberately serves plaintext (trellis on loopback, until an
// operator credential exists) calls [Bind] instead and wraps it itself. This
// call is the TLS one; it does not take a "no TLS" mode.
func Listen(ctx context.Context, cfg Config) (*Listener, error) {
	return listen(ctx, cfg, certPollInterval)
}

func listen(ctx context.Context, cfg Config, pollInterval time.Duration) (*Listener, error) {
	if cfg.BeforeServing == nil {
		return nil, errors.New("httpserver: Config.BeforeServing is missing")
	}
	tlsConfig, certs, tlsErr := cfg.tlsConfig()
	if tlsErr != nil {
		return nil, tlsErr
	}

	bindFunc := Bind
	if cfg.Explicit {
		bindFunc = BindExact
	}
	raw, bindErr := bindFunc(ctx, cfg.Logger, cfg.Addr)
	if bindErr != nil {
		return nil, bindErr
	}

	redirecting := PlaintextRedirect(raw, RedirectOptions{
		Host:   raw.Addr().String(),
		Logger: cfg.Logger,
	})
	ln := &Listener{
		Listener: tls.NewListener(redirecting, tlsConfig),
		certs:    certs,
		before:   cfg.BeforeServing,
		stop:     make(chan struct{}),
		stopped:  make(chan struct{}),
	}
	go certs.watch(ln.stop, ln.stopped, pollInterval)
	return ln, nil
}

func (cfg Config) tlsConfig() (*tls.Config, *certSource, error) {
	minVersion := cfg.MinVersion
	if minVersion == 0 {
		minVersion = tls.VersionTLS13
	}
	if minVersion < tls.VersionTLS12 {
		return nil, nil, fmt.Errorf("minimum TLS version %#04x is below the fleet floor of TLS 1.2", minVersion)
	}

	certs, certErr := cfg.certSource()
	if certErr != nil {
		return nil, nil, certErr
	}
	// ServeTLS would add NextProtos itself; Serve on this pre-wrapped listener
	// cannot, so without them every client falls back to HTTP/1.1.
	return &tls.Config{
		GetCertificate: certs.getCertificate,
		MinVersion:     minVersion,
		NextProtos:     []string{"h2", "http/1.1"},
	}, certs, nil
}

// certSource loads the pair the listener starts with and says how to reload it.
func (cfg Config) certSource() (*certSource, error) {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if cfg.CertFile != "" && cfg.KeyFile != "" {
		certs := &certSource{
			logger:   logger,
			certPath: cfg.CertFile,
			keyPath:  cfg.KeyFile,
			load:     func() (tls.Certificate, error) { return loadOperatorPair(cfg.CertFile, cfg.KeyFile) },
		}
		// The files are stamped before they are read, so a change that lands
		// in between is seen by the first poll rather than missed.
		certs.served = certs.state()
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load certificate %s: %w", cfg.CertFile, err)
		}
		certs.current.Store(&cert)
		return certs, nil
	}

	dir := cfg.CertDir
	if dir == "" {
		dir = "certs"
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve certificate directory %s: %w", cfg.CertDir, err)
	}
	// EnsureCertificate may write the pair; it is stamped afterwards so that
	// write is not taken for a change.
	cert, pair, err := ensureCertificate(cfg.Logger, filepath.Join(dir, DefaultCertFileName), filepath.Join(dir, DefaultKeyFileName), cfg.Cert)
	if err != nil {
		return nil, err
	}
	certs := &certSource{logger: logger, certPath: pair.certPath, keyPath: pair.keyPath, load: pair.reload}
	certs.served = certs.state()
	certs.current.Store(&cert)
	return certs, nil
}
