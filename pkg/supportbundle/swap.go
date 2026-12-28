// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// Replacement replaces a set of live files as one change. [Replacement.Write] stages each
// new file beside the one it replaces and [Replacement.Remove] marks one for
// deletion; nothing live changes until [Replacement.Commit], which moves every
// original aside, installs the staged files by rename and, if any step fails,
// puts every original back. A restore that fails therefore leaves the files
// exactly as they were, apart from the commit's own renames being undone. One
// that is cut off, by a power failure for instance, is ended by [Recover].
//
// Destinations are given as a name under an [os.Root], so a product whose
// files live in several directories opens a root on each. Staging beside the
// destination keeps every rename inside one directory and one filesystem.
//
// Staged files sit beside their destinations under hidden names that
// [SideFile] recognises, so a product that lists a directory to back it up or
// to decide what a restore removes skips them.
//
// Make one with [NewReplacement]. Defer [Replacement.Abort], which removes whatever was
// staged and does nothing once Commit has run.
type Replacement struct {
	home    string // where the commit's record goes
	items   []*swapItem
	created []createdDir
	done    bool
}

type swapItem struct {
	dir     *os.Root
	name    string
	staged  string // the staged file; empty for a removal
	aside   string // where the original goes during Commit; empty without one
	existed bool
	// original describes the file that was there when Commit began, and fresh the
	// staged one.
	original, fresh stamp
}

type createdDir struct {
	dir  *os.Root
	name string
}

// NewReplacement starts a swap that keeps the record of its commit in dir, after ending
// one there that was cut off ([Recover]). dir has to exist when the swap commits,
// and every later start and restore has to name it too: it is the directory
// whose instance lock the caller holds, since taking that lock calls Recover.
//
// It fails while copies of an earlier restore's files cannot be removed: the next
// record would take the place of the one that knows them.
//
// On Windows a product calls [securedir.OwnFilesAsAdministrators] first, so that
// the service trusts a record that an administrator's command left.
func NewReplacement(dir string) (*Replacement, error) {
	if err := finishEarlier(dir); err != nil {
		return nil, err
	}
	return &Replacement{home: dir}, nil
}

// Write stages body as the new content of name under dir, with mode as its
// permission bits. A missing parent directory is created owner-only. The
// staged file and any directory created for it take the owner of dir itself,
// so a restore run as root leaves files the service account can read.
//
// Write refuses a destination that is a link or not a regular file, one
// under a link, and one where the file or a directory above it is owned by
// anyone but dir's owner. Side files a crashed restore left beside the
// destination are removed first; if the destination is missing and an
// original set aside by an interrupted commit is still there, Write refuses
// and names it rather than lose it.
func (s *Replacement) Write(dir *os.Root, name string, body io.Reader, mode fs.FileMode) error {
	if mode&^fs.ModePerm != 0 {
		return fmt.Errorf("supportbundle: mode %v for %s is not plain permission bits", mode, name)
	}
	return s.stage(dir, name, body, mode, func(staged string) (*os.File, error) {
		return dir.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	})
}

// WriteKey is [Replacement.Write] for a private key only the service may read. On
// Windows the staged file is created with that access control
// ([securedir.CreateKey]), so the key is never in dir under the directory's
// own; a service that finds a wider one refuses the key. trust is what the
// service checks its directory with. An elevated administrator can replace a
// key they cannot read, and a failed Commit puts it back as it was.
func (s *Replacement) WriteKey(dir *os.Root, name string, body io.Reader, trust securedir.Options) error {
	return s.stage(dir, name, body, 0o600, func(staged string) (*os.File, error) {
		return securedir.CreateKey(dir, staged, trust)
	})
}

// stage is Write with the staged file created by create.
func (s *Replacement) stage(
	dir *os.Root, name string, body io.Reader, mode fs.FileMode, create func(staged string) (*os.File, error),
) error {
	if err := s.admit(dir, name); err != nil {
		return err
	}
	own, err := rootOwner(dir)
	if err != nil {
		return err
	}
	if err = s.makeParents(dir, name, own); err != nil {
		return err
	}
	existed, err := checkTarget(dir, name, own)
	if err != nil {
		return err
	}
	if err = sweep(dir, name, existed); err != nil {
		return err
	}
	staged := sideName(name, stagedTag)
	if err = writeStaged(dir, staged, body, mode, own, create); err != nil {
		_ = dir.Remove(staged)
		return err
	}
	s.items = append(s.items, &swapItem{dir: dir, name: name, staged: staged, existed: existed})
	return nil
}

// Remove marks name under dir for deletion at commit, under the same checks
// as [Replacement.Write]. A name that does not exist is not an error.
func (s *Replacement) Remove(dir *os.Root, name string) error {
	if err := s.admit(dir, name); err != nil {
		return err
	}
	own, err := rootOwner(dir)
	if err != nil {
		return err
	}
	if err = checkParents(dir, name, own); err != nil {
		return err
	}
	existed, err := checkTarget(dir, name, own)
	if err == nil {
		err = sweep(dir, name, existed)
	}
	if err != nil || !existed {
		return err
	}
	s.items = append(s.items, &swapItem{dir: dir, name: name, existed: true})
	return nil
}

// databaseLogs are the endings of what SQLite keeps beside a database. It applies
// what it finds there to the database it opens, whichever they came from.
var databaseLogs = []string{"-wal", "-shm", "-journal"}

// RemoveDatabaseLogs marks for deletion what SQLite keeps beside the database
// name, except the files that the swap writes: a log from the backup holds rows
// that its database lacks. It comes after every Write, and fails for a database
// that the swap does not write, whose log holds rows of its own.
func (s *Replacement) RemoveDatabaseLogs(dir *os.Root, name string) error {
	if !s.writes(dir, name) {
		return fmt.Errorf("supportbundle: the swap does not write %s, whose logs were to be removed", name)
	}
	for _, ending := range databaseLogs {
		if s.writes(dir, name+ending) {
			continue
		}
		if err := s.Remove(dir, name+ending); err != nil {
			return err
		}
	}
	return nil
}

// writes goes by the exact name. Where another case is another file, one does not
// stand for the other; where it is not, admit refuses the second.
func (s *Replacement) writes(dir *os.Root, name string) bool {
	return slices.ContainsFunc(s.items, func(it *swapItem) bool {
		return it.dir == dir && it.name == name && it.staged != ""
	})
}

// admit refuses a call after Commit or Abort, an unsafe name (a side file
// included), and a second change to the same file. It also lets an elevated
// administrator move and remove files that are kept from Administrators.
func (s *Replacement) admit(dir *os.Root, name string) error {
	if s.done {
		return errors.New("supportbundle: swap already committed or aborted")
	}
	if err := checkName(name); err != nil {
		return err
	}
	if slices.ContainsFunc(s.items, func(it *swapItem) bool { return it.dir == dir && strings.EqualFold(it.name, name) }) {
		return fmt.Errorf("supportbundle: %s is already part of this swap", name)
	}
	return securedir.EnableBackupPrivileges()
}

// Commit installs every staged file and removes every marked one. If any step
// fails, each original is moved back and the error says so; an error from the
// rollback itself is joined to it, with the name an original was left under,
// and the next [Recover] tries again. Once Commit returns, the swap is finished
// either way.
func (s *Replacement) Commit() error {
	if s.done {
		return errors.New("supportbundle: swap already committed or aborted")
	}
	defer s.Abort()
	if s.home == "" {
		return errors.New("supportbundle: the swap was not made with NewReplacement")
	}
	if err := s.checkAgain(); err != nil {
		return err
	}
	if len(s.items) == 0 {
		return nil
	}
	home, err := opendir.Folder(s.home)
	if err != nil {
		return fmt.Errorf("supportbundle: %w", err)
	}
	defer func() { _ = home.Close() }()

	c := &commit{home: home, items: s.items}
	err = c.begin()
	if c.name == "" {
		return err
	}
	s.items = nil // the record accounts for the side files from here on
	if err == nil {
		err = c.install()
	}
	if err == nil {
		err = c.mark(recordClean)
	}
	if err != nil {
		return errors.Join(err, c.rollback())
	}
	s.created = nil
	if err = c.clean(); errors.Is(err, errLeftover) {
		return nil // the next start tries again
	}
	return err
}

// checkAgain catches a link planted, or a file replaced, while the swap was being
// staged, before the first rename.
func (s *Replacement) checkAgain() error {
	for _, it := range s.items {
		own, err := rootOwner(it.dir)
		if err == nil {
			err = checkParents(it.dir, it.name, own)
		}
		if err == nil {
			it.existed, err = checkTarget(it.dir, it.name, own)
		}
		if err != nil {
			return err
		}
		if it.existed {
			it.aside = sideName(it.name, asideTag)
			if it.original, _, err = stampOf(it.dir, it.name); err == nil && it.staged != "" {
				it.fresh, _, err = stampOf(it.dir, it.staged)
			}
			if err != nil {
				return fmt.Errorf("supportbundle: inspect %s: %w", it.name, err)
			}
		}
	}
	return nil
}

// Abort removes every staged file and every directory Write created that is
// still empty. It does nothing after Commit, and is safe to call twice.
func (s *Replacement) Abort() {
	if s.done {
		return
	}
	s.done = true
	for _, it := range s.items {
		if it.staged != "" {
			_ = it.dir.Remove(it.staged)
		}
	}
	for i := len(s.created) - 1; i >= 0; i-- {
		_ = s.created[i].dir.Remove(s.created[i].name)
	}
}

// makeParents creates the missing directories above name, owner-only and
// owned by own, and refuses an existing one that is a link, not a directory,
// or owned by anyone else. Each is created by one Mkdir through dir, so none
// of them can be redirected.
func (s *Replacement) makeParents(dir *os.Root, name string, own owner) error {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[:i], "/")
		info, err := dir.Lstat(parent)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if err = dir.Mkdir(parent, 0o700); err != nil {
				return fmt.Errorf("supportbundle: create %s: %w", parent, err)
			}
			s.created = append(s.created, createdDir{dir: dir, name: parent})
			if err = own.give(dir, parent); err != nil {
				return err
			}
		case err != nil:
			return fmt.Errorf("supportbundle: inspect %s: %w", parent, err)
		default:
			if err = checkParent(info, name, parent, own); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkParents is makeParents without the creating. [os.Root] would follow a
// link that stays inside it; a restore follows none.
func checkParents(dir *os.Root, name string, own owner) error {
	parts := strings.Split(name, "/")
	for i := 1; i < len(parts); i++ {
		parent := strings.Join(parts[:i], "/")
		info, err := dir.Lstat(parent)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return fmt.Errorf("supportbundle: inspect %s: %w", parent, err)
		}
		if err = checkParent(info, name, parent, own); err != nil {
			return err
		}
	}
	return nil
}

func checkParent(info fs.FileInfo, name, parent string, own owner) error {
	if !info.IsDir() {
		return fmt.Errorf("%w %s: %s is a link or not a directory", ErrUnsafeTarget, name, parent)
	}
	return own.check(info, name, parent)
}

// checkTarget reports whether name exists, and refuses it when it is a link,
// is not a regular file, or belongs to anyone but own: replacing that would
// act on what the link points at, or on a file another account put there.
func checkTarget(dir *os.Root, name string, own owner) (bool, error) {
	info, err := dir.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("supportbundle: inspect %s: %w", name, err)
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("%w %s: it is a link or not a regular file", ErrUnsafeTarget, name)
	}
	return true, own.check(info, name, name)
}

// writeStaged creates staged with exactly mode, whatever the umask, fills it
// from body and flushes it, so the rename at commit installs complete content.
func writeStaged(
	dir *os.Root, staged string, body io.Reader, mode fs.FileMode, own owner, create func(string) (*os.File, error),
) error {
	file, err := create(staged)
	if err != nil {
		return fmt.Errorf("supportbundle: stage %s: %w", staged, err)
	}
	_, err = io.Copy(file, body)
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("supportbundle: stage %s: %w", staged, err)
	}
	return own.give(dir, staged)
}

// owner is the account every file a swap touches must belong to: the owner of
// the directory the root was opened on. Anchoring on the root rather than on
// each file's own directory means a subdirectory another account owns is
// refused, not trusted and handed a private key.
type owner struct {
	uid, gid int
	known    bool
}

func rootOwner(dir *os.Root) (owner, error) {
	info, err := dir.Lstat(".")
	if err != nil {
		return owner{}, fmt.Errorf("supportbundle: inspect %s: %w", filepath.Clean(dir.Name()), err)
	}
	uid, gid, known := ownerOf(info)
	return owner{uid: uid, gid: gid, known: known}, nil
}

func (o owner) check(info fs.FileInfo, name, what string) error {
	uid, _, known := ownerOf(info)
	if o.known && known && uid != o.uid {
		return fmt.Errorf("%w %s: %s belongs to uid %d, not uid %d, the owner of the directory restored into",
			ErrUnsafeTarget, name, what, uid, o.uid)
	}
	return nil
}

// give hands name to o when it belongs to someone else: a restore run as root
// must not leave a file the service account cannot read. Where the platform
// reports no owner it does nothing.
func (o owner) give(dir *os.Root, name string) error {
	info, err := dir.Lstat(name)
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", name, err)
	}
	if uid, _, known := ownerOf(info); !known || !o.known || uid == o.uid {
		return nil
	}
	if err = dir.Lchown(name, o.uid, o.gid); err != nil {
		return fmt.Errorf("supportbundle: give %s to uid %d: %w", name, o.uid, err)
	}
	return nil
}
