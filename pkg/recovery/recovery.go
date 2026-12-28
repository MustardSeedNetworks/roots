// SPDX-License-Identifier: BUSL-1.1

// Package recovery lets an operator with access to the host reset a forgotten
// password on a daemon that cannot show a login page they can use.
//
// The flow needs filesystem access, which is the point: whoever can write into
// the private recovery directory already owns the machine's service account.
//
//  1. The operator creates the trigger file (see [TriggerName]) in the
//     directory.
//  2. The daemon calls [Manager.Poll], sees it, removes it and writes a
//     one-time token to a 0600 file, using [setupcode] for the token itself:
//     single use, expiring, constant-time.
//  3. The operator reads the token and submits it with a new password.
//  4. [Manager.Recover] checks the token and only then calls the caller's
//     [Apply], which runs the password policy and the hash and sets the new
//     hash and clears the account's second factors in one durable write. The
//     token is spent only if Apply succeeds.
//
// Recovery clears TOTP and passkeys (owner decision, 2026-11-28): a path that
// kept them would hand filesystem access the password but not the account, and
// one that preserved them would be useless to someone who lost the
// authenticator. The user enrols again afterwards.
//
// Hold the [instance] lock on the data directory while a process polls or
// recovers. The directory must be dedicated to recovery.
package recovery

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/setupcode"
)

const (
	// DefaultTTL is how long a token works, the same fleet value as a setup
	// code.
	DefaultTTL = setupcode.DefaultTTL

	// TriggerName is the file the operator creates to ask for a token.
	TriggerName = "recover"

	// TokenName is the file the token is written to.
	TokenName = "recovery-token"
)

// The token errors are the setupcode ones, re-exported so a product handling a
// recovery request imports one package.
var (
	// ErrNoToken means no token is outstanding: none was requested, or it was
	// used.
	ErrNoToken = setupcode.ErrNoCode

	// ErrExpired means the token is past its lifetime. Create the trigger
	// again.
	ErrExpired = setupcode.ErrExpired

	// ErrMismatch means the token does not match. It stays valid.
	ErrMismatch = setupcode.ErrMismatch

	// ErrLeftover means recovery succeeded and the token is spent, but its file
	// could not be removed.
	ErrLeftover = setupcode.ErrLeftover
)

// Apply performs the recovery once the token has matched. It runs the password
// policy and derives the hash here, not before Recover: the token check is
// cheap and constant-time, so a caller without the token never reaches the
// expensive hash. Run the hash under lockout.Guard.Hash, which bounds it by
// the login's concurrency caps. Then, in one durable write, replace the
// password hash and remove the TOTP secret and every passkey, and invalidate
// existing sessions (the credential store does this by bumping its epoch when
// the hash changes). Never clear factors and set the hash in two writes: a
// crash between them leaves a recovered password beside the old second
// factors. An error, a rejected password included, leaves the token valid.
//
// With the credential store:
//
//	func(ctx context.Context) error {
//		if _, err := passwordpolicy.Check(ctx, plaintext, policy); err != nil {
//			return err
//		}
//		var hash string
//		if err := guard.Hash(ctx, client, func() (err error) {
//			hash, err = password.Hash(plaintext)
//			return err
//		}); err != nil {
//			return err
//		}
//		return store.Update(func(a *credstore.Account) error {
//			a.PasswordHash = hash
//			a.TOTPSecret = ""
//			a.Passkeys = nil
//			return nil
//		})
//	}
//
// A product with its own database does the equivalent in one transaction.
type Apply func(ctx context.Context) error

// Options configures a [Manager].
type Options struct {
	// Trust is passed to every securedir call.
	Trust securedir.Options
}

// Manager issues and redeems recovery tokens.
type Manager struct {
	tokens  *setupcode.Manager
	trigger string
	trust   securedir.Options
	ttl     time.Duration

	mu sync.Mutex
	// asked is when the trigger was removed for a token that has not been
	// issued yet, or zero.
	asked time.Time
}

// New prepares dir, creating it private when missing and refusing it unless it
// is already private. ttl is how long a token lives, normally [DefaultTTL].
func New(dir string, ttl time.Duration, opts Options) (*Manager, error) {
	tokens, err := setupcode.New(dir, ttl, setupcode.Options{Trust: opts.Trust, FileName: TokenName})
	if err != nil {
		return nil, fmt.Errorf("recovery: %w", err)
	}
	if err = tokens.Prepare(); err != nil {
		return nil, fmt.Errorf("recovery: %w", err)
	}
	canonical, err := securedir.Canonical(dir, opts.Trust)
	if err != nil {
		return nil, fmt.Errorf("recovery: %w", err)
	}
	return &Manager{tokens: tokens, trigger: filepath.Join(canonical, TriggerName), trust: opts.Trust, ttl: ttl}, nil
}

// TriggerPath is the file the operator creates to request a token.
func (m *Manager) TriggerPath() string { return m.trigger }

// Outstanding reports the token that can still be redeemed, if any, so a login
// page can keep offering recovery while the operator reads the token file.
// Poll reports a token only on the request that issued it.
func (m *Manager) Outstanding() (setupcode.Issued, bool) { return m.tokens.Outstanding() }

// Poll looks for the trigger. When it is there, Poll removes it and then issues
// a token, so one request opens one window; the operator creates the trigger
// again for another. It returns the new token's location, or false when there
// was no trigger. A token that is still valid is left alone and reported with
// false, so polling never invalidates a token the operator is reading. Cheap
// enough to call on every login-page request.
//
// A trigger that is a link, that cannot be removed, or that sits in a directory
// securedir does not trust, is an error, is left in place and gives no token.
// If the removal or the token cannot be written to the disk, later polls try
// again for as long as a token would live, and return the error until then.
func (m *Manager) Poll() (setupcode.Issued, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, live := m.tokens.Outstanding(); live {
		return setupcode.Issued{}, false, nil
	}
	taken, err := m.takeTrigger()
	if err != nil {
		return setupcode.Issued{}, false, err
	}
	if taken {
		m.asked = time.Now()
	}
	if m.asked.IsZero() || time.Since(m.asked) >= m.ttl {
		return setupcode.Issued{}, false, nil
	}
	if err = m.syncDir(); err != nil {
		return setupcode.Issued{}, false, err
	}
	issued, err := m.tokens.Issue()
	if err != nil {
		return setupcode.Issued{}, false, fmt.Errorf("recovery: %w", err)
	}
	m.asked = time.Time{}
	return issued, true, nil
}

// takeTrigger removes the trigger and reports whether there was one.
func (m *Manager) takeTrigger() (bool, error) {
	f, err := securedir.OpenFile(m.trigger, os.O_RDONLY, m.trust)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recovery: trigger: %w", err)
	}
	if err = f.Close(); err != nil {
		return false, fmt.Errorf("recovery: close trigger: %w", err)
	}
	return m.removeTrigger()
}

// removeTrigger reports false for a trigger that the operator has taken back.
func (m *Manager) removeTrigger() (bool, error) {
	err := os.Remove(m.trigger)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("recovery: remove trigger: %w", err)
	}
	return true, nil
}

// syncDir puts the removal of the trigger on the disk, so a power cut cannot bring
// it back once its token was used. Windows cannot flush a directory; NTFS logs its
// changes in order, and the token's file is flushed after this one.
func (m *Manager) syncDir() error {
	dir, err := opendir.Folder(filepath.Dir(m.trigger))
	if err != nil {
		return fmt.Errorf("recovery: %w", err)
	}
	if err = errors.Join(atomicfile.SyncDir(dir, "."), dir.Close()); err != nil {
		return fmt.Errorf("recovery: remove trigger: %w", err)
	}
	return nil
}

// Recover checks token and, if it is the outstanding one, calls apply. The
// token is spent only when apply returns nil. Errors from the token are the
// Err values above; apply's error is returned unchanged.
func (m *Manager) Recover(ctx context.Context, token string, apply Apply) error {
	return m.tokens.Redeem(ctx, token, func(ctx context.Context) error {
		return apply(ctx)
	})
}
