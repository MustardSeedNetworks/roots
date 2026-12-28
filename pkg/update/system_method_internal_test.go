// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// answering is a system's method that has some of the extras.
type answering struct {
	plainInstall

	locks string
}

func (m answering) packageLocks(context.Context) []string { return []string{m.locks} }

func (answering) markLog(context.Context) func() readLog {
	return func() readLog {
		return func(context.Context) ([]byte, error) { return []byte("no room for the database\n"), nil }
	}
}

func (answering) Whole(context.Context, string) error { return fs.ErrNotExist }

// A product's own method hides what only some methods have, and no answer looks like one.
func TestTheSystemsMethodAnswersBehindAProducts(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	writeSettingsFile(t, dataDir, `{"mode":"check"}`)
	c, _, _ := testCLI(t, dataDir)
	method := answering{plainInstall{fail: fs.ErrPermission}, filepath.Join(t.TempDir(), "lock")}
	var run *Updater
	c.updater = func(context.Context, string) (*Updater, error) {
		run = &Updater{
			Product: c.Product, Verifier: method, Source: latestSource{tag: "v1.3.0"}, Method: method,
			DataDir: dataDir, LockDir: dataDir, DataDirTrust: c.DataDirTrust, Running: c.Running, Health: c.DaemonHealth,
		}
		return run, nil
	}
	c.Extend = func(_ context.Context, u *Updater) func() error {
		u.Method = second{Method: u.Method, installed: new([]string)}
		return func() error { return nil }
	}
	if err := c.Run(t.Context(), Args{}); err == nil {
		t.Fatal("the update did not fail")
	}
	if _, wrapped := run.Method.(second); !wrapped {
		t.Fatalf("Method = %T", run.Method)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, UndoneLogName))
	if err != nil || !strings.Contains(string(raw), "no room for the database") {
		t.Errorf("the service's last lines are not kept: %s, %v", raw, err)
	}
	if _, ok := run.systemMethod().(packageLocker); !ok {
		t.Error("nobody is asked whether another program is installing")
	}
	if _, ok := run.systemMethod().(wholeTeller); !ok {
		t.Error("nobody is asked whether the installation is whole")
	}
}

// The packages' own methods name the locks. A request that waited is over only where one does.
func TestARequestHasWaitedWhereTheMethodKnowsTheLocks(t *testing.T) {
	ask := askInstaller
	askInstaller = nil // Windows Installer names no lock, and is asked instead
	t.Cleanup(func() { askInstaller = ask })
	for name, tc := range map[string]struct {
		method Method
		over   bool
	}{
		"a method with locks":    {answering{locks: filepath.Join(t.TempDir(), "lock")}, true},
		"a method without locks": {plainInstall{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "data")
			writeSettingsFile(t, dataDir, `{"mode":"check"}`)
			c, _, _ := testCLI(t, dataDir)
			c.updater = func(context.Context, string) (*Updater, error) {
				return &Updater{Product: c.Product, Method: tc.method, DataDir: dataDir}, nil
			}
			req := Request{Action: ActionInstall, Trigger: TriggerRequest, RequestedAt: time.Now().UTC(), By: "admin"}
			if err := errors.Join(SaveRequest(dataDir, req), SaveStatus(dataDir, Status{At: time.Now().UTC(), Outcome: OutcomePackagesBusy})); err != nil {
				t.Fatal(err)
			}
			if _, over := c.hasWaited(t.Context()); over != tc.over {
				t.Errorf("over = %v, want %v", over, tc.over)
			}
		})
	}
}

// Each new extra would be hidden in the same way.
func TestExtrasAreAskedOfTheSystemsMethodOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	// That one is the product's to answer, and wholeTeller only shows there that nothing hides it.
	products := strings.NewReplacer("u.Method.(OwnPart)", "", "unwrapped := u.Method.(wholeTeller)", "")
	asked := regexp.MustCompile(`\.Method\.\(|HasService\(\w+\.Method\)`)
	extras := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		extras += strings.Count(string(source), "systemMethod().(")
		for _, found := range asked.FindAllString(products.Replace(string(source)), -1) {
			t.Errorf("%s: %s asks a method that a product may have wrapped; ask systemMethod()", name, found)
		}
	}
	if extras == 0 {
		t.Error("the test does not see where extras are asked for")
	}
}
