// SPDX-License-Identifier: BUSL-1.1

// widget is a packaged service that exists to be killed while it updates
// itself: scripts/test-update-kill.sh installs it from a real .deb or .rpm in
// a container running systemd and cuts the container off mid-update.
//
// Its state has a schema. A release raises an older schema to its own and
// refuses a newer one, which is what makes an old release on new state, or the
// reverse of a half-finished restore, visible as a service that does not start.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// Set by the linker.
var (
	version = "0.0.0"
	broken  = ""
)

const (
	dataDir  = "/var/lib/widget"
	releases = "/opt/releases"
	addr     = "127.0.0.1:9123"
)

func main() {
	var err error
	switch {
	case len(os.Args) == 2 && os.Args[1] == "serve":
		err = serve()
	case len(os.Args) == 2 && os.Args[1] == "update":
		err = selfUpdate()
	default:
		err = errors.New("usage: widget serve|update")
	}
	if err != nil {
		slog.Error("widget", "version", version, "error", err)
		os.Exit(1)
	}
}

func schema() int {
	major, _, _ := strings.Cut(version, ".")
	n, _ := strconv.Atoi(major)
	return n
}

// serve checks every state file, so state of two versions is refused.
func serve() error {
	names, err := filepath.Glob(filepath.Join(dataDir, "part*", "schema"))
	if err != nil {
		return err
	}
	if len(names) != 40 {
		return fmt.Errorf("the state has %d parts, want 40", len(names))
	}
	for _, name := range names {
		data, readErr := os.ReadFile(name)
		if readErr != nil {
			return readErr
		}
		have, convErr := strconv.Atoi(strings.TrimSpace(string(data)))
		if convErr != nil || have > schema() {
			return fmt.Errorf("%s has schema %q and this release reads %d", name, data, schema())
		}
	}
	for _, name := range names {
		if err = os.WriteFile(name, []byte(strconv.Itoa(schema())+"\n"), 0o600); err != nil {
			return err
		}
	}
	if broken != "" {
		return errors.New("this release never comes up")
	}
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, version) })
	server := &http.Server{Addr: addr, ReadHeaderTimeout: time.Second}
	return server.ListenAndServe()
}

func selfUpdate() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	product := update.Product{Name: "widget", Repository: "example/widget", LaunchdLabel: "com.widget", DarwinBinary: "/widget"}
	method, err := update.Detect(context.Background(), update.ExecRunner, product, "linux", exe)
	if err != nil {
		return err
	}
	installed, err := (&update.Updater{
		Product: product, Verifier: local{}, Source: local{}, Method: method, DataDir: dataDir,
		Running: version, GOARCH: "amd64", Health: healthy, HealthTimeout: 8 * time.Second,
	}).Run(context.Background())
	slog.Info("update ended", "installed", installed, "error", err)
	if errors.Is(err, update.ErrNotNewer) || errors.Is(err, update.ErrRolledBack) {
		return nil
	}
	return err
}

func healthy(ctx context.Context, want string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	if err == nil && string(got) != want {
		err = fmt.Errorf("%s is running, want %s", got, want)
	}
	return err
}

// local serves the releases the script built. Signatures are pkg/release's to
// test.
type local struct{}

func (local) Latest(context.Context) (string, error) {
	latest, err := os.ReadFile(filepath.Join(releases, "latest"))
	return strings.TrimSpace(string(latest)), err
}

func (local) Open(context.Context, string, string) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}

func (local) Fetch(_ context.Context, _ release.Source, tag, asset, dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(releases, tag, asset))
	if err != nil {
		return "", err
	}
	// On the disk before it returns, as pkg/release's downloads are.
	path := filepath.Join(dir, asset)
	return path, atomicfile.WriteFile(path, data, 0o600)
}

func (local) Verify(_, dir, asset string) error {
	_, err := os.Stat(filepath.Join(dir, asset))
	return err
}
