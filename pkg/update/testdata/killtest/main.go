// SPDX-License-Identifier: BUSL-1.1

// widget is a packaged service that exists to be killed while it updates
// itself: scripts/test-update-kill.sh installs it from a real .deb or .rpm in
// a container running systemd and cuts the container off mid-update, and
// scripts/test-update-recovery-macos.sh installs it from a real .pkg.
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
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// Set by the linker.
var (
	version = "0.0.0"
	broken  = ""
	ending  = "0" // seconds that serve takes to end
	dataDir = "/var/lib/widget"
)

const (
	// served is where a release writes down whose access rules it came up on.
	served   = "/var/log/widget-served"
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
	case len(os.Args) == 2 && os.Args[1] == "rollback":
		var point update.RollbackPoint
		if point, _, err = update.LoadRollbackPoint(dataDir, version); err == nil {
			err = update.SaveRequest(dataDir, update.Request{
				Action: update.ActionRollback, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "test",
				Version: point.Version,
			})
		}
		if err == nil {
			err = selfUpdate()
		}
	default:
		err = errors.New("usage: widget serve|update|rollback")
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
	if err := update.CheckState(product(), dataDir); err != nil {
		return err
	}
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
	if err = recordAccess(names); err != nil {
		return err
	}
	if broken != "" {
		return errors.New("this release never comes up")
	}
	http.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, version) })
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGTERM)
		<-stop
		wait, _ := strconv.Atoi(ending)
		time.Sleep(time.Duration(wait) * time.Second)
		os.Exit(0)
	}()
	server := &http.Server{Addr: addr, ReadHeaderTimeout: time.Second}
	return server.ListenAndServe()
}

// recordAccess appends every access rule the state holds to the served file.
func recordAccess(names []string) error {
	log, err := os.OpenFile(served, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	for _, name := range names {
		rule, readErr := os.ReadFile(filepath.Join(filepath.Dir(name), "access"))
		if readErr != nil {
			return readErr
		}
		if _, err = fmt.Fprintf(log, "%s %s", version, rule); err != nil {
			return err
		}
	}
	return log.Sync()
}

// keepAccess is the hook: the older state gets the rules in force now. It
// takes its time, so that a kill can land in it.
func keepAccess(_ context.Context, newer, prepared string) error {
	time.Sleep(time.Second)
	names, err := filepath.Glob(filepath.Join(prepared, "part*"))
	if err != nil {
		return err
	}
	for _, name := range names {
		rule, readErr := os.ReadFile(filepath.Join(newer, filepath.Base(name), "access"))
		if readErr != nil {
			return readErr
		}
		if err = os.WriteFile(filepath.Join(name, "access"), rule, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func product() update.Product {
	return update.Product{Name: "widget", Repository: "example/widget", LaunchdLabel: "com.widget", DarwinBinary: "/usr/local/widget/widget"}
}

func selfUpdate() error {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return err
	}
	method, err := update.Detect(context.Background(), update.ExecRunner, product(), runtime.GOOS, exe, version)
	if err != nil {
		return err
	}
	installed, err := (&update.Updater{
		Product: product(), Verifier: local{}, Source: local{}, Method: method, DataDir: dataDir,
		Running: version, GOARCH: runtime.GOARCH, Health: healthy, HealthTimeout: 8 * time.Second,
		AfterRestore: keepAccess,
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
