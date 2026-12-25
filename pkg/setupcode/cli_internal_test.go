// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/openurl"
)

var cliNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

// testCLI is a CLI over dir with a fake clock that each sleep advances.
func testCLI(dir string, claimed bool, opened *string) *CLI {
	c := &CLI{
		Program: "niac",
		Port:    8445,
		Dir:     func() (string, error) { return dir, nil },
		Claimed: func() (bool, error) { return claimed, nil },
		Open: func(_ context.Context, url string) error {
			*opened = url
			return nil
		},
	}
	clock := cliNow
	c.now = func() time.Time { return clock }
	c.sleep = func(_ context.Context, d time.Duration) error {
		clock = clock.Add(d)
		return nil
	}
	return c
}

func writeCode(t *testing.T, dir string, at time.Time) {
	t.Helper()
	path := filepath.Join(dir, DefaultFileName)
	if err := os.WriteFile(path, []byte("ABCDE-FGHJK\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestCLILink(t *testing.T) {
	const link = "https://localhost:8445/setup#code=ABCDEFGHJK"
	for _, tc := range []struct {
		name     string
		args     []string
		claimed  bool
		codeAge  time.Duration // negative: no code file
		wantOut  string
		wantOpen string
		wantErr  error
		wantExit int
	}{
		{"prints", nil, false, time.Minute, link + "\n", "", nil, ExitOK},
		{"host and port", []string{"--host", "10.0.0.5", "--port", "9000"}, false, 0,
			"https://10.0.0.5:9000/setup#code=ABCDEFGHJK\n", "", nil, ExitOK},
		{"opens without printing the code", []string{"--open"}, false, 0,
			"Opened the niac setup page in the console user's browser.\n", link, nil, ExitOK},
		{"claimed", []string{"--open", "--wait", "1m"}, true, 0, "", "", ErrAlreadySetUp, ExitAlreadySetUp},
		{"expired", nil, false, DefaultTTL + time.Second, "", "", ErrNoFreshCode, ExitNoFreshCode},
		{"missing after wait", []string{"--wait", "2s"}, false, -1, "", "", ErrNoFreshCode, ExitNoFreshCode},
		{"stray argument", []string{"now"}, false, 0, "", "", ErrUsage, ExitUsage},
		{"bad port", []string{"--port", "70000"}, false, 0, "", "", ErrUsage, ExitUsage},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.codeAge >= 0 {
				writeCode(t, dir, cliNow.Add(-tc.codeAge))
			}
			var opened string
			var out bytes.Buffer
			err := testCLI(dir, tc.claimed, &opened).Link(t.Context(), &out, tc.args)
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
				t.Fatalf("Link = %v; want %v", err, tc.wantErr)
			}
			if got := ExitCode(err); got != tc.wantExit {
				t.Fatalf("ExitCode = %d; want %d", got, tc.wantExit)
			}
			if out.String() != tc.wantOut || opened != tc.wantOpen {
				t.Fatalf("printed %q, opened %q; want %q, %q", out.String(), opened, tc.wantOut, tc.wantOpen)
			}
		})
	}
}

// The service writes its code a moment after the installer starts it.
func TestCLILinkWaitsForTheCode(t *testing.T) {
	dir := t.TempDir()
	var opened string
	c := testCLI(dir, false, &opened)
	sleeps := 0
	advance := c.sleep
	c.sleep = func(ctx context.Context, d time.Duration) error {
		if sleeps++; sleeps == 3 {
			writeCode(t, dir, c.now())
		}
		return advance(ctx, d)
	}
	var out bytes.Buffer
	if err := c.Link(t.Context(), &out, []string{"--wait", "30s"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "#code=ABCDEFGHJK") || sleeps != 3 {
		t.Fatalf("printed %q after %d sleeps", out.String(), sleeps)
	}
}

func TestCLILinkNoConsole(t *testing.T) {
	dir := t.TempDir()
	writeCode(t, dir, cliNow)
	var opened string
	c := testCLI(dir, false, &opened)
	c.Open = func(context.Context, string) error { return openurl.ErrNoConsoleUser }
	var out bytes.Buffer
	err := c.Link(t.Context(), &out, []string{"--open"})
	if ExitCode(err) != ExitNoConsole || out.Len() != 0 {
		t.Fatalf("Link = %v (exit %d), printed %q; want exit %d and nothing printed",
			err, ExitCode(err), out.String(), ExitNoConsole)
	}
	if strings.Contains(err.Error(), "ABCDE") {
		t.Fatalf("error %q leaks the code", err)
	}
}

func TestCLIHelp(t *testing.T) {
	var out bytes.Buffer
	var opened string
	c := testCLI(t.TempDir(), false, &opened)
	c.Claimed = func() (bool, error) { t.Fatal("help read the account"); return false, nil }
	if err := c.Link(t.Context(), &out, []string{"-h"}); err != nil || !strings.Contains(out.String(), "-open") {
		t.Fatalf("Link -h = %v, printed %q", err, out.String())
	}
}

func TestCLIReset(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "auth-setup")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeCode(t, dir, cliNow)
	var opened string
	c := testCLI(dir, false, &opened)
	var out bytes.Buffer
	if err := c.Reset(t.Context(), &out, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory still there: %v", err)
	}
	out.Reset()
	if err := c.Reset(t.Context(), &out, nil); err != nil || out.Len() != 0 {
		t.Fatalf("second Reset = %v, printed %q; want a silent no-op", err, out.String())
	}

	// A link in place of the directory goes, and its target stays.
	target := filepath.Join(root, "elsewhere")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, dir); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	if err := c.Reset(t.Context(), &out, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("Reset followed the link: %v", err)
	}
}

func TestCLIResetRestoresAccess(t *testing.T) {
	refused := errors.New("state can be changed by somebody else")
	for name, tc := range map[string]struct {
		dir      string
		restored []string
		err      error
		want     string
	}{
		"a file changed":                     {restored: []string{"state"}, want: "Restored the access of state for the "},
		"nothing to change":                  {},
		"refused":                            {err: refused},
		"the code directory cannot be found": {dir: "none", restored: []string{"state"}, want: "Restored the access of state for the "},
	} {
		t.Run(name, func(t *testing.T) {
			var opened string
			c := testCLI(filepath.Join(t.TempDir(), "auth-setup"), false, &opened)
			failed := tc.err
			c.Repairs = []func() ([]string, error){func() ([]string, error) { return tc.restored, failed }}
			var reported error
			c.report = func(_ string, cause error) { reported = cause }
			lost := errors.New("no data directory")
			if tc.dir != "" {
				c.Dir = func() (string, error) { return "", lost }
				tc.err = lost
			}
			var out bytes.Buffer
			if err := c.Reset(t.Context(), &out, nil); !errors.Is(err, tc.err) || tc.err == nil && err != nil {
				t.Errorf("Reset = %v; want %v", err, tc.err)
			}
			if !errors.Is(reported, failed) || failed == nil && reported != nil {
				t.Errorf("reported %v; want %v", reported, failed)
			}
			if !strings.HasPrefix(out.String(), tc.want) || tc.want == "" && out.Len() != 0 {
				t.Errorf("printed %q; want %q", out.String(), tc.want)
			}
		})
	}
}

// A product's Dir refuses a data directory over the very file that is restored.
func TestCLIResetRestoresAccessFirst(t *testing.T) {
	var opened string
	c := testCLI(filepath.Join(t.TempDir(), "auth-setup"), false, &opened)
	dir, restored := c.Dir, false
	c.Repairs = []func() ([]string, error){func() ([]string, error) { restored = true; return nil, nil }}
	c.Dir = func() (string, error) {
		if !restored {
			return "", errors.New("a file can be changed by somebody else")
		}
		return dir()
	}
	if err := c.Reset(t.Context(), io.Discard, nil); err != nil {
		t.Errorf("Reset = %v", err)
	}
}

// One repair that fails keeps neither the others nor what it did itself back.
func TestCLIResetMakesEveryRepair(t *testing.T) {
	var opened string
	c := testCLI(filepath.Join(t.TempDir(), "auth-setup"), false, &opened)
	first, last := errors.New("first refused"), errors.New("last refused")
	c.Repairs = []func() ([]string, error){
		func() ([]string, error) { return []string{"license"}, first },
		func() ([]string, error) { return []string{"backup.tar.gz"}, nil },
		func() ([]string, error) { return nil, last },
	}
	var reported []error
	c.report = func(_ string, cause error) { reported = append(reported, cause) }
	var out bytes.Buffer
	if err := c.Reset(t.Context(), &out, nil); !errors.Is(err, first) || !errors.Is(err, last) {
		t.Errorf("Reset = %v; want both refusals", err)
	}
	if len(reported) != 1 || !errors.Is(reported[0], first) || !errors.Is(reported[0], last) {
		t.Errorf("reported %v; want one entry with both refusals", reported)
	}
	for _, name := range []string{"license", "backup.tar.gz"} {
		if !strings.Contains(out.String(), "Restored the access of "+name+" for the ") {
			t.Errorf("printed %q; want %s in it", out.String(), name)
		}
	}
}
