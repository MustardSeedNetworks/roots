// SPDX-License-Identifier: BUSL-1.1

// Package credstore keeps the one account of a single-admin product (password
// hash, TOTP secret, passkeys) in a sealed file that survives restarts. See
// ADR 0005.
//
// The record is encrypted with AES-256-GCM under a key of its own, generated
// from crypto/rand and kept in credential.key beside the data: it is neither
// derived from the device nor from a session secret. That protects a copy of
// the data file taken without the key and detects any modification. It does
// not stop whoever can read the whole directory, and it does not detect
// rollback to an older valid file.
//
// An existing store that cannot be read is an error, never an empty store:
// an unclaimed daemon is claimable, so the two states must not be confusable.
package credstore

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const (
	sealedName = "credentials.sealed"
	keyName    = "credential.key"
)

// Files names the files a store keeps in its directory, for an installer that
// restores their access with [securedir.RestoreAccess].
func Files() []string { return []string{sealedName, keyName} }

var (
	// ErrUnclaimed means the store holds no account yet.
	ErrUnclaimed = errors.New("credstore: no account")

	// ErrKeyMissing means a sealed file exists but the key file does not hold
	// the key that sealed it. The record cannot be recovered; delete the sealed
	// file and run first-time setup again.
	ErrKeyMissing = errors.New("credstore: sealed file present but its key is missing")

	// ErrCorrupt means a file failed authentication or is malformed.
	ErrCorrupt = errors.New("credstore: store is corrupt or was modified")

	// ErrInvalid means an account was refused before it was written.
	ErrInvalid = errors.New("credstore: invalid account")

	// ErrClaimed means Claim found an account already in the store.
	ErrClaimed = errors.New("credstore: account already claimed")

	// ErrSessionEnded means the account's epoch has moved past the session a
	// change was asked for from, so nothing was written.
	ErrSessionEnded = errors.New("credstore: the session that asked for the change has ended")
)

// Options configures Open.
type Options struct {
	// Trust is passed to every securedir call: on Windows it names who besides
	// SYSTEM and Administrators may own and read the files. Use ProcessTrust.
	Trust securedir.Options
}

// Store is safe for concurrent use. One process must own a directory at a
// time; pkg/instance provides that.
type Store struct {
	mu    sync.Mutex
	dir   string
	trust securedir.Options
	write func(path string, data []byte, opts securedir.Options) error

	ring   *keyring
	plain  []byte
	acct   *Account
	broken error
}

// Open prepares dir, which must be dedicated to this store, and loads it. A
// missing directory is created private; an existing one must already be
// private. An unclaimed store writes nothing until the first Update.
func Open(dir string, opts Options) (*Store, error) {
	canonical, err := securedir.Canonical(dir, opts.Trust)
	if err != nil {
		return nil, fmt.Errorf("credstore: %w", err)
	}
	if _, statErr := os.Lstat(canonical); errors.Is(statErr, fs.ErrNotExist) {
		err = securedir.Ensure(canonical, opts.Trust)
	} else {
		err = securedir.Verify(canonical, opts.Trust)
	}
	if err != nil {
		return nil, fmt.Errorf("credstore: %w", err)
	}
	s := &Store{dir: canonical, trust: opts.Trust, write: securedir.WriteFile}
	if err = s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Account returns a copy of the account, or ErrUnclaimed.
func (s *Store) Account() (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return Account{}, s.broken
	}
	if s.acct == nil {
		return Account{}, ErrUnclaimed
	}
	return s.acct.clone()
}

// Claimed reports whether the store holds an account: the "first-run setup is
// complete" predicate that roots' callout gate, update.NewChecker, update.Due
// and passwordpolicy.NewHIBP take. A store it cannot read is an error, which
// those callers treat as not complete.
func (s *Store) Claimed() (bool, error) {
	_, err := s.Account()
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrUnclaimed):
		return false, nil
	}
	return false, err
}

// ClaimedAt is Claimed for a process that only asks, such as a root update
// verb beside the daemon that owns dir: a missing directory is unclaimed and
// is not created, so the asker never leaves a directory the owner cannot use.
func ClaimedAt(dir string, opts Options) (bool, error) {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	s, err := Open(dir, opts)
	if err != nil {
		return false, err
	}
	return s.Claimed()
}

// Update is the one way to change the account. fn receives a copy, the zero
// Account while unclaimed, and returns the error that aborts the update. The
// result is validated and written before it replaces the stored account, so a
// failure leaves the account unchanged. The store sets UserHandle and Epoch
// itself: a new account gets a fresh handle and epoch 1, and the epoch moves
// up when the password hash changes. Whatever fn sets in those two fields is
// ignored. A change made from a session starts with [Account.InSession].
func (s *Store) Update(fn func(*Account) error) error {
	return s.update(fn, false)
}

// ClearSecondFactors removes the TOTP secret and every passkey and bumps the
// epoch, for an operator who lost their authenticator. A recovery that also
// sets a new password does this inside one Update instead, so the password and
// the factors change in a single write.
func (s *Store) ClearSecondFactors() error {
	return s.update(func(a *Account) error {
		a.TOTPSecret = ""
		a.Passkeys = nil
		return nil
	}, true)
}

// Claim creates the account on an unclaimed store, from a password hash the
// product derived (under its own lockout guard and password policy). It is
// ErrClaimed when the store already holds an account, so first-time setup can
// never replace one.
func (s *Store) Claim(username, passwordHash string) error {
	return s.update(func(a *Account) error {
		if a.PasswordHash != "" {
			return ErrClaimed
		}
		a.Username, a.PasswordHash = username, passwordHash
		return nil
	}, false)
}

// ResetPassword is the recovery write: the new password hash and the removal
// of every second factor in one write, so a crash cannot leave a recovered
// password beside the old factors. The epoch moves up even when the hash is
// unchanged, which ends every session. It is ErrUnclaimed on an empty store.
func (s *Store) ResetPassword(passwordHash string) error {
	return s.update(func(a *Account) error {
		a.PasswordHash = passwordHash
		a.TOTPSecret = ""
		a.Passkeys = nil
		return nil
	}, true)
}

func (s *Store) update(fn func(*Account) error, bumpEpoch bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return s.broken
	}
	var next Account
	if s.acct != nil {
		var err error
		if next, err = s.acct.clone(); err != nil {
			return err
		}
	} else if bumpEpoch {
		return ErrUnclaimed
	}
	if err := fn(&next); err != nil {
		return err
	}
	if s.acct == nil {
		handle, err := newUserHandle()
		if err != nil {
			return err
		}
		next.UserHandle, next.Epoch = handle, 1
	} else {
		next.UserHandle, next.Epoch = s.acct.UserHandle, s.acct.Epoch
		if bumpEpoch || next.PasswordHash != s.acct.PasswordHash {
			next.Epoch++
		}
	}
	plain, err := next.encode()
	if err != nil {
		return err
	}
	ring := s.ring
	if ring == nil {
		k, keyErr := newKey()
		if keyErr != nil {
			return keyErr
		}
		ring = &keyring{Current: k}
		if err = s.writeKeyring(*ring); err != nil {
			return s.resync(err)
		}
	}
	if err = s.writeSealed(*ring, plain); err != nil {
		return s.resync(err)
	}
	s.ring, s.plain, s.acct = ring, plain, &next
	return nil
}

// RotateKey replaces the data-encryption key and reseals the account under
// it. The key file briefly holds both keys so that a crash at any step leaves
// a store that opens; see ADR 0005. It is ErrUnclaimed when there is nothing
// to protect yet.
func (s *Store) RotateKey() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.broken != nil {
		return s.broken
	}
	if s.acct == nil {
		return ErrUnclaimed
	}
	fresh, err := newKey()
	if err != nil {
		return err
	}
	both := keyring{Current: fresh, Previous: &s.ring.Current}
	if err = s.writeKeyring(both); err != nil {
		return s.resync(err)
	}
	if err = s.writeSealed(both, s.plain); err != nil {
		return s.resync(err)
	}
	only := keyring{Current: fresh}
	if err = s.writeKeyring(only); err != nil {
		return s.resync(err)
	}
	s.ring = &only
	return nil
}

// resync is the answer to a failed write: the rename may have happened even
// though the call failed, so memory is replaced by what is on disk. If the
// disk cannot be read either, the store refuses every further call.
func (s *Store) resync(cause error) error {
	if err := s.load(); err != nil {
		s.broken = err
		return fmt.Errorf("%w (and the store could not be reloaded: %w)", cause, err)
	}
	return cause
}

func (s *Store) writeKeyring(r keyring) error {
	data, err := r.encode()
	if err != nil {
		return err
	}
	if err = s.write(filepath.Join(s.dir, keyName), data, s.trust); err != nil {
		return fmt.Errorf("credstore: write key file: %w", err)
	}
	return nil
}

func (s *Store) writeSealed(r keyring, plain []byte) error {
	sealed, err := seal(r.Current, plain)
	if err != nil {
		return err
	}
	if err = s.write(filepath.Join(s.dir, sealedName), sealed, s.trust); err != nil {
		return fmt.Errorf("credstore: write sealed file: %w", err)
	}
	return nil
}

// load replaces the in-memory state with the files on disk.
func (s *Store) load() error {
	sealed, sealedErr := s.read(sealedName, maxRecordBytes+1<<10)
	keyData, keyErr := s.read(keyName, 1<<10)
	sealedAbsent, keyAbsent := errors.Is(sealedErr, fs.ErrNotExist), errors.Is(keyErr, fs.ErrNotExist)
	for _, err := range []error{sealedErr, keyErr} {
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	s.ring, s.plain, s.acct = nil, nil, nil
	if !keyAbsent {
		ring, err := decodeKeyring(keyData)
		if err != nil {
			return err
		}
		s.ring = &ring
	}
	if sealedAbsent {
		return nil
	}
	if s.ring == nil {
		return ErrKeyMissing
	}
	plain, err := open(*s.ring, sealed)
	if err != nil {
		return err
	}
	acct, err := decodeAccount(plain)
	if err != nil {
		return err
	}
	s.plain, s.acct = plain, &acct
	return nil
}

// read returns a file's content, fs.ErrNotExist when it is absent. securedir
// refuses a link in its place.
func (s *Store) read(name string, limit int64) ([]byte, error) {
	f, err := securedir.OpenFile(filepath.Join(s.dir, name), os.O_RDONLY, s.trust)
	if err != nil {
		return nil, fmt.Errorf("credstore: open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("credstore: read %s: %w", name, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s is too large", ErrCorrupt, name)
	}
	return data, nil
}
