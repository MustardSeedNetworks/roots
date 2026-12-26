// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// downloading fetches the asset from the source, and takes it as it is.
type downloading struct{}

func (downloading) Verify(string, string, string) error { return nil }

func (downloading) Fetch(ctx context.Context, src release.Source, tag, asset, dir string) (string, error) {
	body, err := src.Open(ctx, tag, asset)
	if err != nil {
		return "", err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, asset)
	return path, os.WriteFile(path, data, 0o600)
}

// A source that goes silent fails the run before anything is touched, whichever
// step it stops at, and the next run installs.
func TestAStalledDownloadIsAFailedRunThatTheNextOneRepeats(t *testing.T) {
	// The process's one signal handler has to start outside the tests' clock.
	_, stop := signal.NotifyContext(t.Context(), os.Interrupt)
	stop()
	silent := func(_ http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		panic(http.ErrAbortHandler)
	}
	halfway := func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "half a pack")
		_ = http.NewResponseController(w).Flush()
		silent(w, r)
	}
	for name, tc := range map[string]struct {
		stallAt string // the end of the path that is answered by answer
		answer  http.HandlerFunc
		noTLS   bool
		after   time.Duration
	}{
		"in the TLS handshake":                 {noTLS: true, after: 30 * time.Second},
		"before the release list":              {stallAt: "/latest", answer: silent, after: 30 * time.Second},
		"in the release list":                  {stallAt: "/latest", answer: halfway, after: 2 * time.Minute},
		"before the package":                   {stallAt: "/widget-1.3.0", answer: silent, after: 30 * time.Second},
		"in the package":                       {stallAt: "/widget-1.3.0", answer: halfway, after: 2 * time.Minute},
		"in the package of the release it has": {stallAt: "/widget-1.2.0", answer: halfway, after: 2 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"automatic","source":"https://mirror.example.com"}`)
			database := filepath.Join(dataDir, "widget.db")
			if err := os.WriteFile(database, []byte("results"), 0o600); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				c, _, _ := testCLI(t, dataDir)
				var stalling atomic.Bool
				stalling.Store(true)
				srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch {
					case stalling.Load() && strings.HasSuffix(r.URL.Path, tc.stallAt):
						tc.answer(w, r)
					case strings.HasSuffix(r.URL.Path, "/latest"):
						_, _ = io.WriteString(w, "v1.3.0")
					default:
						_, _ = io.WriteString(w, "a package")
					}
				}))
				srv.EnableHTTP2 = true // as GitHub answers
				c.updater = func(_ context.Context, spec string) (*Updater, error) {
					gate, err := CalloutGate(c.DataDir, c.SetupComplete)
					if err != nil {
						return nil, err
					}
					tr, reach := downloadTransport(), srv.Client().Transport.(*http.Transport)
					tr.Proxy, tr.TLSClientConfig = nil, reach.TLSClientConfig
					tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
						conn, err := reach.DialTLSContext(ctx, network, address)
						if err != nil {
							return nil, err
						}
						return conn.(*tls.Conn).NetConn(), nil // tr does the TLS itself
					}
					if stalling.Load() && tc.noTLS {
						tr.DialContext = func(context.Context, string, string) (net.Conn, error) {
							near, far := net.Pipe()
							go func() { _, _ = io.Copy(io.Discard, far) }()
							return near, nil
						}
					}
					src, err := release.ParseSource(spec, c.Product.Repository, &http.Client{Transport: gate.Transport(tr)})
					return &Updater{
						Product: c.Product, Verifier: downloading{}, Source: src, Method: plainInstall{},
						DataDir: c.DataDir, LockDir: c.DataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth, Log: c.Log,
					}, err
				}

				start := time.Now()
				err := c.Run(t.Context(), Args{Scheduled: true})
				if !errors.Is(err, release.ErrStalled) || time.Since(start) != tc.after {
					t.Errorf("Run = %v after %s, want a stall after %s", err, time.Since(start), tc.after)
				}
				st, _, err := LoadStatus(dataDir)
				if err != nil || st.Outcome != OutcomeFailed || !strings.Contains(st.Error, "the download stalled") {
					t.Errorf("status = %+v, %v; want a failure that says the download stalled", st, err)
				}
				if c.unfinished() || st.CutShort(time.Now().Add(time.Hour)) {
					t.Error("the run counts as one that was cut off")
				}
				if got, err := os.ReadFile(database); err != nil || string(got) != "results" {
					t.Errorf("the database holds %q, %v", got, err)
				}

				stalling.Store(false)
				if err = c.Run(t.Context(), Args{Scheduled: true}); err != nil {
					t.Errorf("the next run = %v", err)
				}
				if st, _, err = LoadStatus(dataDir); err != nil || st.Outcome != OutcomeInstalled || st.To != "1.3.0" {
					t.Errorf("status after the next run = %+v, %v", st, err)
				}
			})
		})
	}
}
