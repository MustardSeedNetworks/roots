// SPDX-License-Identifier: BUSL-1.1

// Package setupcode proves that whoever is claiming a fresh daemon can read its
// data directory.
//
// An unclaimed daemon has no credential, so the first person to reach its setup
// page would otherwise own it. [Manager.Issue] writes a one-time code to a
// file that only the daemon's account (and the operator with access to the
// host) can read; the setup request must quote it. The code is never sent over
// the network by the daemon, and a cross-site form cannot read the file.
//
// A code works once and only before it expires. [Manager.Redeem] runs the claim
// while holding the code, and consumes it only when the claim succeeds, so two
// concurrent requests cannot both claim, and a password the policy rejects can
// be retried with the same code. The comparison is constant-time.
//
// Hold the [instance] lock on the data directory while a process issues or
// redeems a code, so a headless setup cannot race a running daemon.
//
// The directory must be dedicated to setup codes and must not be a directory
// another package verifies (such as the credential store's): [securedir] judges
// everything under it.
package setupcode

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const (
	// DefaultTTL is the fleet-wide lifetime of a code. Long enough to ssh in,
	// read the file and finish the setup form, including a retry or two after
	// a rejected password; short enough that a daemon left unclaimed on a
	// shared network does not stay claimable. Products pass it unless they have
	// a stated reason not to.
	DefaultTTL = 15 * time.Minute

	// MaxTTL is the longest lifetime New accepts. A code that outlives a
	// working session is a standing credential.
	MaxTTL = time.Hour

	// DefaultFileName is the code file's name inside the directory.
	DefaultFileName = "setup-code"

	// 20 characters over a 32-symbol alphabet is 100 bits: far past what a
	// rate-limited, expiring online guess can reach, and short enough to read
	// aloud or type from a console.
	codeLen   = 20
	groupSize = 5

	// alphabet is 32 symbols, so a masked random byte is uniform. It leaves out
	// 0, 1, I and O, which are mistaken for each other when copied by eye.
	alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

var (
	// ErrNoCode means no code is outstanding: none was issued, or it was used.
	ErrNoCode = errors.New("setupcode: no setup code is outstanding")

	// ErrExpired means the outstanding code is past its lifetime. It is
	// discarded; the product issues a new one.
	ErrExpired = errors.New("setupcode: setup code has expired")

	// ErrMismatch means the code does not match. It stays valid, so a typing
	// mistake does not burn it.
	ErrMismatch = errors.New("setupcode: setup code does not match")

	// ErrLeftover means the claim succeeded and the code is spent, but its
	// file could not be removed. The file no longer holds a usable code.
	ErrLeftover = errors.New("setupcode: claimed, but the code file was not removed")

	// ErrFileName means Options.FileName is not a plain file name.
	ErrFileName = errors.New("setupcode: file name must be a plain name")

	// ErrDir means the directory is not an absolute path.
	ErrDir = errors.New("setupcode: directory must be an absolute path")

	// ErrTTL means a lifetime outside (0, MaxTTL].
	ErrTTL = errors.New("setupcode: lifetime must be positive and at most one hour")
)

// Options configures a [Manager].
type Options struct {
	// Trust is passed to every securedir call. Products use the same value as
	// for their other private directories (credstore.ProcessTrust on Windows).
	Trust securedir.Options

	// FileName is the code file's name, a plain name with no separators. Empty
	// means [DefaultFileName]. Other one-time-code flows (password recovery)
	// reuse this package with their own name and directory.
	FileName string
}

// Issued describes a freshly written code.
type Issued struct {
	// Path is the file the operator reads the code from.
	Path string

	// ExpiresAt is when the code stops working.
	ExpiresAt time.Time
}

// Manager issues and redeems one setup code at a time.
type Manager struct {
	configured string // the directory as the product named it
	name       string
	ttl        time.Duration
	trust      securedir.Options
	now        func() time.Time

	mu      sync.Mutex
	dir     string // canonical, set once the directory was prepared
	code    string
	expires time.Time
}

// New returns a manager for codes in dir, which must be absolute. It does not
// touch the disk: [Manager.Issue] prepares the directory each time, so a daemon
// that starts with an unusable one issues a code as soon as it is repaired,
// without a restart.
func New(dir string, ttl time.Duration, opts Options) (*Manager, error) {
	if ttl <= 0 || ttl > MaxTTL {
		return nil, ErrTTL
	}
	name := cmp.Or(opts.FileName, DefaultFileName)
	if name != filepath.Base(name) || name == "." || name == ".." {
		return nil, ErrFileName
	}
	if !filepath.IsAbs(dir) {
		return nil, ErrDir
	}
	return &Manager{configured: dir, name: name, ttl: ttl, trust: opts.Trust, now: time.Now}, nil
}

// Prepare makes the directory ready now, creating it private when missing and
// refusing it unless it is already private, and removes a code file left by an
// earlier process: its code died with that process, so the file would only
// mislead the operator. Issue needs no Prepare before it; a product that
// issues later, on request, calls it at startup to find a fault early.
func (m *Manager) Prepare() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.prepareDir(); err != nil {
		return err
	}
	if m.code != "" {
		return nil
	}
	if err := os.Remove(m.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("setupcode: remove stale code: %w", err)
	}
	return nil
}

// prepareDir creates or verifies the directory. Callers hold m.mu.
func (m *Manager) prepareDir() error {
	canonical, err := securedir.Canonical(m.configured, m.trust)
	if err != nil {
		return fmt.Errorf("setupcode: %w", err)
	}
	if _, statErr := os.Lstat(canonical); errors.Is(statErr, fs.ErrNotExist) {
		err = securedir.Ensure(canonical, m.trust)
	} else {
		err = securedir.Verify(canonical, m.trust)
	}
	if err != nil {
		return fmt.Errorf("setupcode: %w", err)
	}
	m.dir = canonical
	return nil
}

func (m *Manager) path() string { return filepath.Join(m.dir, m.name) }

// Issue prepares the directory, writes a new code, replacing any outstanding
// one, and returns where to read it. After a failure the next Issue tries again
// from the start. The file is written through [securedir.WriteFile], so it is never
// readable by an untrusted principal, even briefly.
func (m *Manager) Issue() (Issued, error) {
	code, err := generate()
	if err != nil {
		return Issued{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if err = m.prepareDir(); err != nil {
		return Issued{}, err
	}
	if err = securedir.WriteFile(m.path(), []byte(display(code)+"\n"), m.trust); err != nil {
		return Issued{}, fmt.Errorf("setupcode: write code: %w", err)
	}
	m.code = code
	m.expires = m.now().Add(m.ttl)
	return Issued{Path: m.path(), ExpiresAt: m.expires}, nil
}

// Outstanding reports the code that can still be redeemed, if any.
func (m *Manager) Outstanding() (Issued, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.code == "" || !m.now().Before(m.expires) {
		return Issued{}, false
	}
	return Issued{Path: m.path(), ExpiresAt: m.expires}, true
}

// Redeem checks code and, if it is the outstanding one, calls claim while still
// holding it. The code is spent only when claim returns nil; any other result
// leaves it valid until it expires. A mismatch returns [ErrMismatch], an
// expired code discards itself and returns [ErrExpired], and with nothing
// outstanding the result is [ErrNoCode]. claim's own error is returned
// unchanged.
//
// claim must be the write that makes the daemon claimed. Redeem serialises
// callers, so when it is, the second of two concurrent requests finds the code
// gone.
//
// If claim succeeds and the file cannot be removed, the result wraps
// [ErrLeftover]: the claim happened and the code is dead.
func (m *Manager) Redeem(ctx context.Context, code string, claim func(context.Context) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.code == "" {
		return ErrNoCode
	}
	if !m.now().Before(m.expires) {
		return errors.Join(ErrExpired, m.discard())
	}
	if subtle.ConstantTimeCompare([]byte(normalize(code)), []byte(m.code)) != 1 {
		return ErrMismatch
	}
	if err := claim(ctx); err != nil {
		return err
	}
	if err := m.discard(); err != nil {
		return fmt.Errorf("%w: %w", ErrLeftover, err)
	}
	return nil
}

// discard forgets the code and removes its file. Callers hold m.mu.
func (m *Manager) discard() error {
	m.code = ""
	if err := os.Remove(m.path()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("setupcode: remove code file: %w", err)
	}
	return nil
}

func generate() (string, error) {
	raw := make([]byte, codeLen)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("setupcode: generate code: %w", err)
	}
	for i, b := range raw {
		raw[i] = alphabet[b&(byte(len(alphabet))-1)]
	}
	return string(raw), nil
}

// display groups a code for reading: XXXXX-XXXXX-XXXXX-XXXXX.
func display(code string) string {
	groups := make([]string, 0, codeLen/groupSize)
	for i := 0; i < len(code); i += groupSize {
		groups = append(groups, code[i:i+groupSize])
	}
	return strings.Join(groups, "-")
}

// normalize accepts the grouped form, lower case, and stray spaces, which is
// what a person produces when copying from a terminal.
func normalize(s string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s))
}
