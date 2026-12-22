// SPDX-License-Identifier: BUSL-1.1

package setupcode

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/credstore"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newManager(t *testing.T, ttl time.Duration) (*Manager, *clock) {
	t.Helper()
	m, err := New(filepath.Join(t.TempDir(), "setup"), ttl, Options{Trust: trust(t)})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := &clock{t: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)}
	m.now = c.now
	return m, c
}

func readCode(t *testing.T, iss Issued) string {
	t.Helper()
	b, err := os.ReadFile(iss.Path)
	if err != nil {
		t.Fatalf("read code file: %v", err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

func ok(context.Context) error { return nil }

func TestNewRejectsBadTTL(t *testing.T) {
	t.Parallel()
	for _, ttl := range []time.Duration{0, -time.Second, MaxTTL + time.Nanosecond} {
		if _, err := New(filepath.Join(t.TempDir(), "s"), ttl, Options{Trust: trust(t)}); !errors.Is(err, ErrTTL) {
			t.Errorf("ttl %v: error = %v, want ErrTTL", ttl, err)
		}
	}
	if _, err := New(filepath.Join(t.TempDir(), "s"), DefaultTTL, Options{Trust: trust(t)}); err != nil {
		t.Errorf("DefaultTTL refused: %v", err)
	}
}

func TestNewRequiresAbsoluteDir(t *testing.T) {
	t.Parallel()
	if _, err := New("relative/setup", DefaultTTL, Options{Trust: trust(t)}); !errors.Is(err, ErrDir) {
		t.Fatalf("relative directory: error = %v, want ErrDir", err)
	}
}

func TestPrepareRemovesStaleCodeFile(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "setup")
	first, err := New(dir, DefaultTTL, Options{Trust: trust(t)})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := first.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Prepare(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(iss.Path); err != nil {
		t.Fatalf("Prepare removed the outstanding code: %v", err)
	}
	restarted, err := New(dir, DefaultTTL, Options{Trust: trust(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err = restarted.Prepare(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(iss.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stale code file survived restart: %v", err)
	}
}

func TestIssueWritesPrivateGroupedCode(t *testing.T) {
	t.Parallel()
	m, c := newManager(t, DefaultTTL)
	iss, err := m.Issue()
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if want := c.now().Add(DefaultTTL); !iss.ExpiresAt.Equal(want) {
		t.Errorf("ExpiresAt = %v, want %v", iss.ExpiresAt, want)
	}
	code := readCode(t, iss)
	if len(code) != codeLen+codeLen/groupSize-1 {
		t.Fatalf("code %q has length %d", code, len(code))
	}
	for i, r := range strings.ReplaceAll(code, "-", "") {
		if !strings.ContainsRune(alphabet, r) {
			t.Fatalf("code %q: character %d (%q) is outside the alphabet", code, i, r)
		}
	}
	if runtime.GOOS != "windows" {
		fi, statErr := os.Stat(iss.Path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("code file mode = %o, want 600", perm)
		}
		di, statErr := os.Stat(filepath.Dir(iss.Path))
		if statErr != nil {
			t.Fatal(statErr)
		}
		if perm := di.Mode().Perm(); perm != 0o700 {
			t.Errorf("directory mode = %o, want 700", perm)
		}
	}
}

func TestIssueGivesDifferentCodes(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	seen := map[string]bool{}
	for range 50 {
		iss, err := m.Issue()
		if err != nil {
			t.Fatal(err)
		}
		code := readCode(t, iss)
		if seen[code] {
			t.Fatalf("code %q issued twice", code)
		}
		seen[code] = true
	}
}

func TestRedeem(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		prepare func(m *Manager, c *clock)
		code    func(real string) string
		want    error
	}{
		{"exact", nil, func(r string) string { return r }, nil},
		{"lower case without hyphens", nil, func(r string) string {
			return strings.ToLower(strings.ReplaceAll(r, "-", ""))
		}, nil},
		{"surrounding spaces", nil, func(r string) string { return "  " + r + " \n" }, nil},
		{"wrong code", nil, func(string) string { return "AAAAA-AAAAA-AAAAA-AAAAA" }, ErrMismatch},
		{"empty", nil, func(string) string { return "" }, ErrMismatch},
		{"prefix only", nil, func(r string) string { return r[:11] }, ErrMismatch},
		{"one too many", nil, func(r string) string { return r + "A" }, ErrMismatch},
		{"just before expiry", func(_ *Manager, c *clock) { c.advance(DefaultTTL - time.Nanosecond) },
			func(r string) string { return r }, nil},
		{"at expiry", func(_ *Manager, c *clock) { c.advance(DefaultTTL) },
			func(r string) string { return r }, ErrExpired},
		{"long after expiry", func(_ *Manager, c *clock) { c.advance(48 * time.Hour) },
			func(r string) string { return r }, ErrExpired},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, c := newManager(t, DefaultTTL)
			iss, err := m.Issue()
			if err != nil {
				t.Fatal(err)
			}
			real := readCode(t, iss)
			if tc.prepare != nil {
				tc.prepare(m, c)
			}
			var claimed bool
			err = m.Redeem(t.Context(), tc.code(real), func(context.Context) error {
				claimed = true
				return nil
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("Redeem error = %v, want %v", err, tc.want)
			}
			if claimed != (tc.want == nil) {
				t.Fatalf("claim ran = %v, want %v", claimed, tc.want == nil)
			}
		})
	}
}

func TestRedeemWithNothingIssued(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	if err := m.Redeem(t.Context(), "anything", ok); !errors.Is(err, ErrNoCode) {
		t.Fatalf("error = %v, want ErrNoCode", err)
	}
}

func TestRedeemIsSingleUse(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	iss, _ := m.Issue()
	code := readCode(t, iss)
	if err := m.Redeem(t.Context(), code, ok); err != nil {
		t.Fatalf("first Redeem: %v", err)
	}
	if err := m.Redeem(t.Context(), code, ok); !errors.Is(err, ErrNoCode) {
		t.Fatalf("second Redeem error = %v, want ErrNoCode", err)
	}
	if _, err := os.Stat(iss.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("code file survived a successful claim: %v", err)
	}
}

func TestFailedClaimKeepsCodeValid(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	iss, _ := m.Issue()
	code := readCode(t, iss)
	rejected := errors.New("policy rejected the password")
	if err := m.Redeem(t.Context(), code, func(context.Context) error { return rejected }); !errors.Is(err, rejected) {
		t.Fatalf("error = %v, want the claim's own error", err)
	}
	if _, err := os.Stat(iss.Path); err != nil {
		t.Fatalf("code file removed by a failed claim: %v", err)
	}
	if err := m.Redeem(t.Context(), code, ok); err != nil {
		t.Fatalf("retry with the same code: %v", err)
	}
}

func TestMismatchDoesNotBurnCode(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	iss, _ := m.Issue()
	code := readCode(t, iss)
	for range 5 {
		if err := m.Redeem(t.Context(), "WRONG", ok); !errors.Is(err, ErrMismatch) {
			t.Fatalf("error = %v, want ErrMismatch", err)
		}
	}
	if err := m.Redeem(t.Context(), code, ok); err != nil {
		t.Fatalf("correct code after typos: %v", err)
	}
}

func TestExpiredCodeIsDiscarded(t *testing.T) {
	t.Parallel()
	m, c := newManager(t, DefaultTTL)
	iss, _ := m.Issue()
	code := readCode(t, iss)
	c.advance(DefaultTTL)
	if err := m.Redeem(t.Context(), code, ok); !errors.Is(err, ErrExpired) {
		t.Fatalf("error = %v, want ErrExpired", err)
	}
	if _, err := os.Stat(iss.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expired code file survived: %v", err)
	}
	if err := m.Redeem(t.Context(), code, ok); !errors.Is(err, ErrNoCode) {
		t.Fatalf("after expiry error = %v, want ErrNoCode", err)
	}
	if _, err := m.Issue(); err != nil {
		t.Fatalf("reissue after expiry: %v", err)
	}
}

func TestReissueInvalidatesPreviousCode(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	first, _ := m.Issue()
	oldCode := readCode(t, first)
	second, _ := m.Issue()
	if err := m.Redeem(t.Context(), oldCode, ok); !errors.Is(err, ErrMismatch) {
		t.Fatalf("old code error = %v, want ErrMismatch", err)
	}
	if err := m.Redeem(t.Context(), readCode(t, second), ok); err != nil {
		t.Fatalf("new code: %v", err)
	}
}

func TestConcurrentRedeemClaimsOnce(t *testing.T) {
	t.Parallel()
	m, _ := newManager(t, DefaultTTL)
	iss, _ := m.Issue()
	code := readCode(t, iss)

	const workers = 32
	var claims, rejected atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		wg.Go(func() {
			<-start
			err := m.Redeem(t.Context(), code, func(context.Context) error {
				claims.Add(1)
				return nil
			})
			if errors.Is(err, ErrNoCode) {
				rejected.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if claims.Load() != 1 || rejected.Load() != workers-1 {
		t.Fatalf("claims = %d, rejected = %d; want 1 and %d", claims.Load(), rejected.Load(), workers-1)
	}
}

// The FR-F6 contract: a daemon that started with a directory it cannot trust
// issues a working code once the directory is repaired, with no restart.
func TestIssueRecoversOnceTheDirectoryIsRepaired(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("directory mode is a unix check; Windows ACLs are covered in securedir")
	}
	for name, repair := range map[string]func(string) error{
		"mode restored":     func(dir string) error { return chmod(dir, 0o700) },
		"directory removed": os.RemoveAll,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "setup")
			if err := os.Mkdir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := chmod(dir, worldWritable); err != nil {
				t.Fatal(err)
			}
			m, err := New(dir, DefaultTTL, Options{Trust: trust(t)})
			if err != nil {
				t.Fatalf("New on a directory to repair: %v", err)
			}
			if _, err = m.Issue(); !errors.Is(err, securedir.ErrUnsafeAccess) {
				t.Fatalf("Issue before the repair: error = %v, want ErrUnsafeAccess", err)
			}
			if _, live := m.Outstanding(); live {
				t.Fatal("a failed Issue left a code outstanding")
			}

			if err = repair(dir); err != nil {
				t.Fatal(err)
			}
			iss, err := m.Issue()
			if err != nil {
				t.Fatalf("Issue after the repair: %v", err)
			}
			if err = m.Redeem(t.Context(), readCode(t, iss), ok); err != nil {
				t.Fatalf("Redeem: %v", err)
			}
		})
	}
}

func TestIssueRefusesUntrustedDirectory(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("directory mode is a unix check; Windows ACLs are covered in securedir")
	}
	dir := filepath.Join(t.TempDir(), "setup")
	m, err := New(dir, DefaultTTL, Options{Trust: trust(t)})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Prepare(); err != nil {
		t.Fatal(err)
	}
	if err = chmod(dir, worldWritable); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Issue(); !errors.Is(err, securedir.ErrUnsafeAccess) {
		t.Fatalf("Issue in a world-writable directory: error = %v, want ErrUnsafeAccess", err)
	}
	if err = m.Prepare(); !errors.Is(err, securedir.ErrUnsafeAccess) {
		t.Fatalf("Prepare on a world-writable directory: error = %v, want ErrUnsafeAccess", err)
	}
}

func TestNormalize(t *testing.T) {
	t.Parallel()
	if got := normalize(" ab-cd\tef\r\n"); got != "ABCDEF" {
		t.Fatalf("normalize = %q", got)
	}
}

const worldWritable fs.FileMode = 0o777

func chmod(path string, perm fs.FileMode) error { return os.Chmod(path, perm) }

func TestFileName(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "recovery")
	m, err := New(dir, DefaultTTL, Options{Trust: trust(t), FileName: "recovery-token"})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := m.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(iss.Path) != "recovery-token" {
		t.Errorf("code file = %q, want recovery-token", iss.Path)
	}
	for _, bad := range []string{"a/b", "../x", "..", ".", string(filepath.Separator) + "x"} {
		if _, err := New(filepath.Join(t.TempDir(), "s"), DefaultTTL, Options{Trust: trust(t), FileName: bad}); !errors.Is(err, ErrFileName) {
			t.Errorf("FileName %q: error = %v, want ErrFileName", bad, err)
		}
	}
}

func TestOutstanding(t *testing.T) {
	t.Parallel()
	m, c := newManager(t, DefaultTTL)
	if _, live := m.Outstanding(); live {
		t.Fatal("outstanding before Issue")
	}
	iss, _ := m.Issue()
	got, live := m.Outstanding()
	if !live || got != iss {
		t.Fatalf("Outstanding = %+v, %v; want %+v, true", got, live, iss)
	}
	c.advance(DefaultTTL)
	if _, live = m.Outstanding(); live {
		t.Fatal("outstanding after expiry")
	}
	iss, _ = m.Issue()
	if err := m.Redeem(t.Context(), readCode(t, iss), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, live = m.Outstanding(); live {
		t.Fatal("outstanding after redeem")
	}
}

// trust is the process identity on Windows, where a temporary directory sits
// under a user profile that securedir does not trust by default.
func trust(t *testing.T) securedir.Options {
	t.Helper()
	opts, err := credstore.ProcessTrust()
	if err != nil {
		t.Fatalf("ProcessTrust: %v", err)
	}
	return opts
}
