// SPDX-License-Identifier: BUSL-1.1

// Package securedir creates, checks and writes into private directories for
// daemons that run as a privileged account (LocalSystem or a service account
// on Windows, root on unix) and keep their state in a machine-wide location
// such as %ProgramData%.
//
// Every function fails closed: a path it cannot positively show to be private
// is an error, never a warning. The holes it exists to close are the ones that
// keep recurring in per-product copies of this code: a pre-existing directory
// squatted by an unprivileged user, an ACL edit that adds trustees without
// removing the squatter's, a directory created without any descriptor, a
// junction or symlink swapped in for the directory, a validator that skips ACE
// types it does not recognise, and a parent directory nobody looked at.
//
// A directory is private when it is owned by a trusted principal, is not a
// link, and nobody outside the trusted set can write, delete or re-ACL it.
// The trusted set on Windows is SYSTEM, BUILTIN\Administrators and
// NT SERVICE\TrustedInstaller plus Options.ExtraTrustedSIDs; on unix it is
// root and the effective user plus Options.ExtraTrustedUIDs.
//
// Ensure is for the installer or first start, which holds the privilege to
// take over a directory. Verify is for service start, where the process only
// needs to know the directory is still safe to trust. WriteFile is the only
// write path, so a file never exists under a looser descriptor than the one
// it will keep.
package securedir

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/internal/heldfile"
)

var (
	// ErrUntrustedOwner means the path is owned by a principal outside the
	// trusted set. The owner can always rewrite the ACL, so no ACL can make
	// such a path private; it has to be removed and recreated.
	ErrUntrustedOwner = errors.New("securedir: owner is not trusted")

	// ErrReparsePoint means the path is a symbolic link, junction or other
	// reparse point. Following it would act on whatever it currently points at.
	ErrReparsePoint = errors.New("securedir: path is a link or reparse point")

	// ErrUnsafeAccess means a principal outside the trusted set can modify the
	// path, or its access control could not be shown to be safe: a NULL DACL,
	// or an ACE of a type this package does not understand. A path that has to be
	// a regular file and is none is refused with it too.
	ErrUnsafeAccess = errors.New("securedir: access is not restricted to trusted principals")

	// ErrNotReadable means that the account a program is to run as may not read it, or that
	// an entry refuses that to somebody, whose group the account could be in.
	ErrNotReadable = errors.New("securedir: the account may not read and start the program")
)

// SecondName explains a refused file with more than one hard link. A backup made
// with hard links gives every file one, in the original too.
const SecondName = "this file has a second name, usually because a backup or copy was made with hard links. " +
	"Remove that copy, or make a real one"

// Options tunes what counts as trusted and what Verify checks.
type Options struct {
	// ExtraTrustedSIDs are additional principals, as SID strings such as
	// "S-1-5-80-...", that may own and have full access to the directory and
	// its files: typically the service's virtual account. Ensure and WriteFile
	// grant them full control; Verify accepts them. Windows only; validated
	// everywhere but unused on unix.
	ExtraTrustedSIDs []string

	// ExtraTrustedUIDs are additional unix accounts that may own the
	// directory, its files and its ancestors, beside root and the effective
	// user: the service account, for a root process that reads a directory
	// that account owns. Look the account up by name; a UID taken from the
	// directory's own owner would make the check vacuous. Verify and OpenFile
	// accept them; Ensure and WriteFile still create entries owned by the
	// effective user. Unix only; validated everywhere but unused on Windows.
	ExtraTrustedUIDs []int

	// ExcludeAdministrators gives BUILTIN\Administrators read-control alone on
	// files WriteFile and OpenFile create, so only SYSTEM and ExtraTrustedSIDs
	// can read their content: for a private key that the service account alone
	// should hold. Read-control lets an elevated console read the file's owner
	// and DACL, which Verify needs to walk the directory holding it. OpenFile
	// refuses a file that grants Administrators anything more. Windows only;
	// directories are unaffected.
	ExcludeAdministrators bool

	// Files are paths relative to the directory that Verify requires to exist.
	// They get no extra scrutiny, since Verify already walks everything under
	// the directory; this is the assertion that the expected files are there.
	// Ignored by Ensure, WriteFile and OpenFile.
	Files []string
}

// Well-known trusted principals.
const (
	sidSystem         = "S-1-5-18"
	sidAdministrators = "S-1-5-32-544"
	// NT SERVICE\TrustedInstaller owns and writes much of the system tree,
	// parents of data directories included.
	sidTrustedInstaller = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
)

// trustSet is the validated, normalised principal set derived from Options.
type trustSet struct {
	trusted map[string]struct{}
	noAdmin bool
	// extras are the caller's additions, in order, deduplicated; they are what
	// Ensure and WriteFile grant beyond SYSTEM and Administrators.
	extras []string
	// uids are the unix owners trusted beside root and the effective user.
	uids map[int]struct{}
	// also, when set, is asked about a principal that is not in trusted.
	also func(sid string) bool
}

func newTrustSet(opts Options) (trustSet, error) {
	set := trustSet{trusted: map[string]struct{}{
		sidSystem:           {},
		sidAdministrators:   {},
		sidTrustedInstaller: {},
	}}
	set.noAdmin = opts.ExcludeAdministrators
	for _, raw := range opts.ExtraTrustedSIDs {
		sid := strings.ToUpper(strings.TrimSpace(raw))
		if !validSID(sid) {
			return trustSet{}, fmt.Errorf("securedir: invalid trusted SID %q", raw)
		}
		if _, dup := set.trusted[sid]; dup {
			continue
		}
		set.trusted[sid] = struct{}{}
		set.extras = append(set.extras, sid)
	}
	for _, uid := range opts.ExtraTrustedUIDs {
		if uid < 0 {
			return trustSet{}, fmt.Errorf("securedir: invalid trusted UID %d", uid)
		}
		if set.uids == nil {
			set.uids = make(map[int]struct{}, len(opts.ExtraTrustedUIDs))
		}
		set.uids[uid] = struct{}{}
	}
	return set, nil
}

func (s trustSet) has(sid string) bool {
	_, ok := s.trusted[sid]
	return ok || s.also != nil && s.also(sid)
}

// validSID accepts "S-1-<authority>-<sub>[-<sub>...]" with every component a
// decimal number. It exists so a value from configuration cannot smuggle SDDL
// syntax into the descriptor string built from it.
func validSID(s string) bool {
	rest, ok := strings.CutPrefix(s, "S-1-")
	if !ok {
		return false
	}
	parts := strings.Split(rest, "-")
	if len(parts) < 2 || len(parts) > 16 {
		return false
	}
	for _, p := range parts {
		if _, err := strconv.ParseUint(p, 10, 32); err != nil || p == "" || p[0] == '+' {
			return false
		}
	}
	return true
}

// afterPin, when set by a test, runs once the directory has been opened and
// checked and before the file operation that uses it. It is how the tests
// swap the path for a link at the worst moment and show the operation still
// lands in the directory that was checked.
var afterPin func()

// plainName reports whether name is a single path element that can be created
// or opened inside a directory.
func plainName(name string) error {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return fmt.Errorf("securedir: %q is not a plain file name", name)
	}
	return nil
}

func requireAbs(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("securedir: path %q is not absolute", path)
	}
	return nil
}

// checkFiles validates Options.Files entries before any filesystem access.
func checkFiles(files []string) error {
	for _, rel := range files {
		if !filepath.IsLocal(rel) || filepath.Clean(rel) == "." {
			return fmt.Errorf("securedir: file %q is not a plain relative path inside the directory", rel)
		}
	}
	return nil
}

// Canonical returns the real absolute path for path, with every link in it
// resolved. The other functions here never follow a link: a link anywhere in
// the path they are given, at any depth, is an [ErrReparsePoint]. A product
// therefore calls Canonical once at startup and passes the result to Ensure,
// Verify, WriteFile and OpenFile.
//
// Canonical does not use the standard library's link resolver. It walks the path one component at a time
// from the root (the volume root on Windows). Every directory it passes through
// must have a trusted owner and grant nobody untrusted the right to delete,
// rename or re-ACL what is inside it (the ancestor rules of [Verify]), so the
// directory it is about to look into is one a user could not have tampered
// with. A link is followed only when the link itself is owned by root (on
// Windows SYSTEM, Administrators, TrustedInstaller or an ExtraTrustedSIDs
// entry) and the directory holding it passed that check; that is what lets the
// macOS /var and /tmp links through while a link an unprivileged user planted
// is refused with [ErrReparsePoint]. The final component is not required to
// pass the ancestor rules, since [Ensure] and [Verify] judge it. Components
// that do not exist yet are kept as written, so it can be used before Ensure
// creates them.
//
// The path must be absolute.
func Canonical(path string, opts Options) (string, error) {
	trust, err := newTrustSet(opts)
	if err != nil {
		return "", err
	}
	if err = requireAbs(path); err != nil {
		return "", err
	}
	return canonical(filepath.Clean(path), trust)
}

// Ensure makes path an existing private directory.
//
// A missing directory is created together with any missing ancestors, each
// with a complete protected descriptor set at creation, so there is no moment
// at which it exists under an inherited or default ACL. An existing directory
// is refused with [ErrReparsePoint] or [ErrUntrustedOwner] when it is a link
// or owned by someone outside the trusted set, and so is one with anything
// under it that Verify would refuse: it is not taken over and re-owned over
// content that was never trusted. Otherwise its access control is
// replaced wholesale, not merged, through a handle that was checked, so a
// squatter's entries do not survive and there is no path-based window between
// the check and the change.
//
// Ancestors that already exist are not modified; Verify is what looks at the
// parent. The path must be absolute.
func Ensure(path string, opts Options) error {
	trust, err := newTrustSet(opts)
	if err != nil {
		return err
	}
	if err := requireAbs(path); err != nil {
		return err
	}
	return ensure(filepath.Clean(path), trust)
}

// Verify reports whether path is a private directory that is safe to trust,
// and fails closed when it cannot tell: a missing directory, an owner outside
// the trusted set, a link, a NULL DACL, an ACE of an unknown type, or an
// untrusted principal holding write, delete, delete-child, change-permissions
// or take-ownership access are all errors. The parent directory is checked
// too: it must not let untrusted principals delete or rename the directory.
// Creating new entries in the parent is allowed, because a shared parent such
// as %ProgramData% grants that to every user by default and it cannot replace
// a directory that already exists. Everything under the directory, at any
// depth, is walked without following links and must be a plain file or
// directory with a trusted owner and no untrusted write, delete or
// change-permissions grant. Options.Files are then required to exist.
//
// Verify never modifies anything. The path must be absolute. Unusual characters
// in the names it reports are escaped.
func Verify(path string, opts Options) error {
	trust, err := newTrustSet(opts)
	if err != nil {
		return err
	}
	if err := requireAbs(path); err != nil {
		return err
	}
	if err := checkFiles(opts.Files); err != nil {
		return err
	}
	if err := verify(filepath.Clean(path), opts.Files, trust); err != nil {
		return &printableError{err}
	}
	return nil
}

// VerifyDir checks the directory path and every ancestor above it as [Verify] does, and
// nothing that is in it. [WriteFile] and [OpenFile] do the same first. It is for a caller
// that then goes through the directory with an [os.Root].
func VerifyDir(path string, opts Options) error {
	trust, err := newTrustSet(opts)
	if err != nil {
		return err
	}
	if err = requireAbs(path); err != nil {
		return err
	}
	return verifyDir(filepath.Clean(path), trust)
}

// WriteFile atomically writes data to path, which must be a plain file name
// inside an existing directory: a temporary file is created next to it with
// owner-only access already in place, filled, flushed and renamed over the
// target. A reader sees the old content or the new, never a partial file, and
// the data is never readable by an untrusted principal, even briefly.
//
// The directory and every ancestor above it are checked the way [Verify]
// checks them, and the write goes through the handle that was checked, never
// back through the path. The path must be absolute.
func WriteFile(path string, data []byte, opts Options) error {
	trust, err := newTrustSet(opts)
	if err != nil {
		return err
	}
	if err := requireAbs(path); err != nil {
		return err
	}
	return writeFile(filepath.Clean(path), data, trust)
}

// CreateFile creates path, which must not exist, as a file only this process's
// account and the system's administrators can open, whatever the directory
// holding it grants. It is for an archive or export with secrets in it that an
// operator puts where they like: unlike WriteFile and OpenFile it asks nothing
// of the directory. The access control is attached at creation, so the file is
// never open to anyone else: mode 0600 on unix, and on Windows, where a mode
// means nothing and a new file takes its directory's ACL, a protected
// descriptor granting SYSTEM, Administrators and the account. An existing
// file, or a link, is an error matching [fs.ErrExist]. A volume that keeps no
// access control, such as a FAT memory stick, gives none.
//
// serviceDirs are the directories the product's installed service verifies when it
// starts, and only Windows needs them. Within one, however path names it, the
// account gets no access of its own: the service would refuse the file, and not
// start.
func CreateFile(path string, serviceDirs []string) (*os.File, error) {
	return createFile(path, serviceDirs)
}

// CreateNextFile is [CreateFile] for a name the product makes up itself, such as
// one with the time in it: the file is stem+ext, or the first of stem-2+ext,
// stem-3+ext and so on that nothing has. It returns the path it created.
func CreateNextFile(stem, ext string, serviceDirs []string) (*os.File, string, error) {
	path := stem + ext
	for number := 2; ; number++ {
		file, err := CreateFile(path, serviceDirs)
		if err == nil {
			return file, path, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, "", err
		}
		path = fmt.Sprintf("%s-%d%s", stem, number, ext)
	}
}

// ReplaceFile is [CreateFile] for a file that may already exist: write fills a
// new file beside path, which takes path's name once it is complete. Nothing
// of the old file survives, its access control included, and if write or
// anything after it fails the old file is left as it was. A link at path is
// refused with [ErrReparsePoint], since whoever can write to the directory
// could have planted it, and so is anything else that is not a regular file.
func ReplaceFile(path string, serviceDirs []string, write func(io.Writer) error) error {
	base := filepath.Base(path)
	if err := plainName(base); err != nil {
		return err
	}
	switch info, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("securedir: %w", err)
	case info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		return fmt.Errorf("%w: %s", ErrReparsePoint, path)
	case !info.Mode().IsRegular():
		return fmt.Errorf("%w: %s is not a regular file", ErrUnsafeAccess, path)
	}

	tmp := filepath.Join(filepath.Dir(path), "."+base+".tmp-"+rand.Text())
	file, err := createFile(tmp, serviceDirs)
	if err != nil {
		return err
	}
	if err = write(file); err == nil {
		err = flush.File(file)
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = heldfile.Wait(heldfile.Moment, func() error { return os.Rename(tmp, path) })
	}
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("securedir: write %s: %w", path, err)
	}
	return nil
}

// OpenFile opens a file directly inside a private directory and refuses a
// symbolic link or reparse point at the file, with [ErrReparsePoint], rather
// than following it: O_NOFOLLOW on unix, FILE_FLAG_OPEN_REPARSE_POINT on
// Windows. Use it for log and configuration files that something less trusted
// than the service might have replaced. A file it creates is owner-only (0600,
// or a protected descriptor granting the trusted set), with the descriptor
// attached at creation. flag takes the usual os.O_* values.
//
// The directory and its ancestors are checked as in [WriteFile], and the open
// goes through the handle that was checked. The path must be absolute and name
// a file directly inside the directory.
func OpenFile(path string, flag int, opts Options) (*os.File, error) {
	trust, err := newTrustSet(opts)
	if err != nil {
		return nil, err
	}
	if err := requireAbs(path); err != nil {
		return nil, err
	}
	return openFile(filepath.Clean(path), flag, trust)
}

// RestoreAccess gives the named files in dir the access WriteFile gives a new
// one, where a principal outside the trusted set also has access or owns them.
// It is for an installer that finds files a command left open to the account of
// the administrator who ran it, which the service then refuses. It returns the
// names it changed.
//
// It changes nothing unless every named file that is there is a regular file with
// one name in a directory [Verify] would accept, and everybody else who could
// change it is an administrator of this computer now: anybody else could have
// written what it holds. An account whose groups cannot be read, such as one of a
// domain that does not answer, counts as anybody else. [RepairAdvice] says
// what to do about a file this refuses.
//
// A file or a directory that is not there is left out. The content is neither read
// nor judged. Windows only; elsewhere it does nothing. The path must be absolute.
func RestoreAccess(dir string, names []string, opts Options) ([]string, error) {
	trust, err := newTrustSet(opts)
	if err != nil {
		return nil, err
	}
	if err := requireAbs(dir); err != nil {
		return nil, err
	}
	for _, name := range names {
		if err := plainName(name); err != nil {
			return nil, err
		}
	}
	return restoreAccess(filepath.Clean(dir), names, trust)
}

// RestoreDirAccess gives the directory dir the access [Ensure] gives a new one, by
// the rule of [RestoreAccess]: only where everybody else who has access to it is an
// administrator of this computer. It reports whether it changed dir, and judges
// nothing in it. A dir that is not there is left out. Windows only; elsewhere it
// does nothing. The path must be absolute.
func RestoreDirAccess(dir string, opts Options) (bool, error) {
	trust, err := newTrustSet(opts)
	if err != nil {
		return false, err
	}
	if err := requireAbs(dir); err != nil {
		return false, err
	}
	return restoreDirAccess(filepath.Clean(dir), trust)
}
