// SPDX-License-Identifier: BUSL-1.1

// widget is a packaged service that exists to be killed while it updates
// itself: scripts/test-update-kill.sh installs it from a real .deb or .rpm in
// a container running systemd and cuts the container off mid-update, and
// scripts/test-update-recovery-macos.sh installs it from a real .pkg.
//
// Its state has a schema. A release raises an older schema to its own and
// refuses a newer one, which is what makes an old release on new state, or the
// reverse of a half-finished restore, visible as a service that does not start.
// It starts as the products do: the instance lock comes before [update.CheckState],
// and nothing is saved before [httpserver.Start] has returned but the raised schema.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/buildinfo"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// Set by the linker.
var (
	version = "0.0.0"
	// broken is neverServes, neverHealthy or empty.
	broken  = ""
	dataDir = "/var/lib/widget"
	// certDir holds server.crt, which the scripts trust.
	certDir = "/var/lib/widget-certs"
)

const (
	// served is where a release writes down whose access rules it came up on.
	served   = "/var/log/widget-served"
	releases = "/opt/releases"
	addr     = "127.0.0.1:9123"
	// saved is what the service saves once it serves, in the data directory.
	saved = "saved"
	// cutAt is written by the script and says after which change to the updater's records
	// the host is to be cut off, and with "named" after it that the names are on the disk
	// by then. The update stops there and makes cutNow. Both go with the boot. With
	// "untouched" instead of a number it stops when it has begun and installed nothing yet.
	cutAt  = "/run/widget-cut-at"
	cutNow = "/run/widget-cut-now"
	// patient is written by the script and makes the update wait long for the new release to
	// be healthy, so that the cut comes before it is undone. It goes with the boot too.
	patient = "/run/widget-patient"

	neverServes  = "never-serves"
	neverHealthy = "never-healthy"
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
	case len(os.Args) == 2 && os.Args[1] == "settle":
		err = asProduct(update.Args{Settle: true})
	case len(os.Args) == 2 && os.Args[1] == "scheduled":
		err = asProduct(update.Args{Scheduled: true})
	case len(os.Args) == 2 && os.Args[1] == "ask":
		// The page's button to install.
		err = errors.Join(
			update.SaveSettings(dataDir, update.Settings{Mode: update.ModeCheck}),
			update.SaveRequest(dataDir, update.Request{
				Action: update.ActionInstall, Trigger: update.TriggerRequest, RequestedAt: time.Now(), By: "test",
			}))
	default:
		err = errors.New("usage: widget serve|update|rollback|settle|scheduled|ask")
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
	lock, err := instance.Acquire(dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()
	if err = update.CheckState(product(), dataDir); err != nil {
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
		if err = save(name, strconv.Itoa(schema())+"\n"); err != nil {
			return err
		}
	}
	if err = recordAccess(names); err != nil {
		return err
	}
	if broken == neverServes {
		return errors.New("this release never comes up")
	}
	ln, err := httpserver.Listen(context.Background(), httpserver.Config{
		Addr: addr, Explicit: true, CertDir: certDir, BeforeServing: product().Answering(dataDir),
	})
	if err != nil {
		return err
	}
	if bound, ok := ln.Addr().(*net.TCPAddr); ok {
		err = lock.Publish(bound.AddrPort(), ln.Fingerprint())
	}
	if err != nil {
		return errors.Join(err, ln.Close())
	}
	serving, err := httpserver.Start(&http.Server{Handler: handler(), ReadHeaderTimeout: time.Second}, ln)
	if err != nil {
		return err
	}
	if err = save(filepath.Join(dataDir, saved), version+"\n"); err != nil {
		return err
	}
	return <-serving.Err()
}

// save leaves alone what is there already: on a full disk that is all a start can do.
func save(path, content string) error {
	if have, err := os.ReadFile(path); err == nil && string(have) == content {
		return nil
	}
	return atomicfile.WriteFile(path, []byte(content), 0o600)
}

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, version) })
	mux.HandleFunc(buildinfo.Path, func(w http.ResponseWriter, _ *http.Request) {
		if broken == neverHealthy {
			http.Error(w, "not healthy", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(buildinfo.Info{Product: "widget", Version: version, UIBuildHash: "none"})
	})
	return mux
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
	patience := 8 * time.Second
	if _, statErr := os.Stat(patient); statErr == nil {
		patience = 2 * time.Minute
	}
	installed, err := (&update.Updater{
		Product: product(), Verifier: local{}, Source: local{}, Method: method, DataDir: dataDir, LockDir: dataDir,
		Running: version, GOARCH: runtime.GOARCH, HealthTimeout: patience,
		Health:       health(),
		AfterRestore: keepAccess, AfterStep: stopToBeCut(),
	}).Run(context.Background())
	slog.Info("update ended", "installed", installed, "error", err)
	if errors.Is(err, update.ErrNotNewer) || errors.Is(err, update.ErrRolledBack) {
		return nil
	}
	return err
}

// asProduct is `update` with args as the products have it.
func asProduct(args update.Args) error {
	return update.CLI{
		Product: product(), Running: version, DataDir: dataDir, LockDir: dataDir, Out: os.Stdout,
		SetupComplete: func() (bool, error) { return true, nil },
		DaemonHealth:  health(),
		Extend: func(_ context.Context, u *update.Updater) func() error {
			u.Verifier, u.Source, u.HealthTimeout, u.AfterRestore = local{}, local{}, 8*time.Second, keepAccess
			return func() error { return nil }
		},
	}.Run(context.Background(), args)
}

func health() func(context.Context, string) error {
	return update.ServiceHealth(dataDir, func() (string, error) {
		return "", errors.New("the service does not say which certificate it serves")
	})
}

// stopToBeCut returns what stops the update as cutAt says, or nil.
func stopToBeCut() func() {
	raw, err := os.ReadFile(cutAt)
	if err != nil {
		return nil
	}
	number, how, _ := strings.Cut(strings.TrimSpace(string(raw)), " ")
	if number == "untouched" {
		return func() {
			if begun, _ := filepath.Glob("/var/lib/.widget-update-*/attempt.json"); len(begun) > 0 {
				waitForCut()
			}
		}
	}
	left, err := strconv.Atoi(number)
	if err != nil {
		panic(err)
	}
	before := records()
	return func() {
		now := records()
		if now == before {
			return
		}
		if before, left = now, left-1; left > 0 {
			return
		}
		if how == "named" {
			commitNames()
		}
		waitForCut()
	}
}

func waitForCut() {
	if err := os.WriteFile(cutNow, nil, 0o600); err != nil {
		panic(err)
	}
	time.Sleep(time.Hour)
}

// commitNames flushes a file of its own. ext4 then puts all names on the disk that were
// given so far, but not what is in a file that was not flushed.
func commitNames() {
	file, err := os.Create("/var/log/widget-commit")
	if err == nil {
		err = errors.Join(file.Sync(), file.Close())
	}
	if err != nil {
		panic(err)
	}
}

// records tells one state of the updater's own files from another.
func records() string {
	var all strings.Builder
	for _, pattern := range []string{dataDir + "/update-*", "/var/lib/.widget-*/*.json", "/var/lib/.widget-*/held-room", "/var/lib/.widget-*/state.*"} {
		names, err := filepath.Glob(pattern)
		if err != nil {
			panic(err)
		}
		for _, name := range names {
			if info, statErr := os.Lstat(name); statErr == nil {
				fmt.Fprintln(&all, name, info.Size(), info.ModTime().UnixNano())
			}
		}
	}
	return all.String()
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
