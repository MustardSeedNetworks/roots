// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// A record of a commit lies in the swap's directory from before its first
// rename until after its last, and its name says what is left to do. The name
// changes with a rename, which works on a full disk.
//
// No step loses content: a file is only ever moved between its own name and its
// side names, until recordClean says that the side files are no longer needed.
// So each phase can be repeated from the start, whatever part of it was done.
const (
	recordInstall = ".restore-install" // put every new file in place
	recordUndo    = ".restore-undo"    // put every original back
	recordClean   = ".restore-clean"   // remove the side files
)

// maxRecordBytes bounds a record. A NIAC library is the largest swap: 20,000
// files with names of up to 1 KiB.
const maxRecordBytes = 64 << 20

var recordNames = []string{recordInstall, recordUndo, recordClean}

// step runs after every change to the file system. A test ends the process there,
// or has the change count as failed.
var step = func() error { return nil }

type record struct {
	// Dirs are the directories of the files, the swap's own as ".".
	Dirs  []string     `json:"dirs"`
	Files []recordFile `json:"files"`
}

type recordFile struct {
	Dir     int    `json:"dir"`
	Name    string `json:"name"`
	Staged  string `json:"staged,omitempty"`
	Aside   string `json:"aside"`
	Existed bool   `json:"existed,omitempty"`
}

// commit is a swap's renames with their record in home.
type commit struct {
	home  *os.Root
	name  string // the record's name now; empty before there is one
	items []*swapItem
}

// begin writes the record. Nothing may be renamed before it is on the disk.
func (c *commit) begin() error {
	doc := record{Dirs: []string{"."}}
	homeInfo, err := c.home.Stat(".")
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", c.home.Name(), err)
	}
	known := map[*os.Root]int{}
	for _, it := range c.items {
		at, ok := known[it.dir]
		if !ok {
			where, dirErr := recordDir(it.dir, homeInfo)
			if dirErr != nil {
				return dirErr
			}
			if at = slices.Index(doc.Dirs, where); at < 0 {
				at = len(doc.Dirs)
				doc.Dirs = append(doc.Dirs, where)
			}
			known[it.dir] = at
		}
		doc.Files = append(doc.Files, recordFile{
			Dir: at, Name: it.name, Staged: it.staged, Aside: it.aside, Existed: it.existed,
		})
	}
	// Refused now, while nothing has changed, rather than by Recover halfway.
	if err = checkOwners(c.home, slices.Collect(maps.Keys(known)), owner{}); err != nil {
		return err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("supportbundle: encode the restore's record: %w", err)
	}
	if err = c.syncDirs(); err != nil {
		return err
	}
	// Readable by the service's account when root writes it. Only the paths of
	// the files are in it.
	if err = atomicfile.WriteFileIn(c.home, recordInstall, data, 0o644); err != nil {
		// It may be there all the same, if only the directory was not flushed.
		err = fmt.Errorf("supportbundle: record the restore: %w", err)
		if forgetErr := c.forget(recordInstall); forgetErr != nil {
			c.name = recordInstall
			return errors.Join(err, forgetErr)
		}
		return err
	}
	c.name = recordInstall
	return step()
}

// recordDir is the name a later process opens dir by.
func recordDir(dir *os.Root, home fs.FileInfo) (string, error) {
	info, err := dir.Stat(".")
	if err != nil {
		return "", fmt.Errorf("supportbundle: inspect %s: %w", dir.Name(), err)
	}
	if os.SameFile(info, home) {
		return ".", nil
	}
	where, err := filepath.Abs(dir.Name())
	if err == nil {
		where, err = filepath.EvalSymlinks(where)
	}
	if err != nil {
		return "", fmt.Errorf("supportbundle: resolve %s: %w", dir.Name(), err)
	}
	return where, checkSame(dir, where)
}

// checkSame refuses a path that is not, or no longer, the opened directory's.
func checkSame(dir *os.Root, where string) error {
	opened, err := dir.Stat(".")
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", where, err)
	}
	if named, statErr := os.Lstat(where); statErr != nil || !os.SameFile(opened, named) {
		return fmt.Errorf("%w %s: another directory took its place", ErrUnsafeTarget, where)
	}
	return nil
}

// mark says durably what is left to do from here on.
func (c *commit) mark(name string) error {
	if c.name == name {
		return nil
	}
	if err := rename(c.home, c.name, name); err != nil {
		return fmt.Errorf("supportbundle: record the restore: %w", err)
	}
	c.name = name
	return errors.Join(syncDir(c.home, "."), step())
}

// rollback undoes a commit that failed.
func (c *commit) rollback() error {
	err := c.mark(recordUndo)
	if c.name != recordUndo {
		return fmt.Errorf("supportbundle: the restore is not undone, the next start finishes it: %w", err)
	}
	if err = errors.Join(err, c.undo()); err != nil {
		return err
	}
	if err = c.mark(recordClean); err != nil {
		return err
	}
	c.clean()
	return nil
}

func (c *commit) install() error {
	for _, it := range c.items {
		if err := it.install(); err != nil {
			return err
		}
	}
	return c.syncDirs()
}

func (c *commit) undo() error {
	var errs []error
	for _, it := range slices.Backward(c.items) {
		if err := it.undo(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, c.syncDirs())...)
}

// clean removes the side files, then the record. The restore has ended by then,
// so what cannot be removed is no failure: the record stays, and the next start
// tries again.
func (c *commit) clean() {
	left := false
	for _, it := range c.items {
		for _, side := range []string{it.staged, it.aside} {
			if side == "" {
				continue
			}
			if err := it.dir.Remove(side); err != nil && !errors.Is(err, fs.ErrNotExist) {
				left = true
			}
			_ = step()
		}
	}
	if !left {
		_ = c.forget(c.name)
		_ = step()
	}
}

func (c *commit) forget(name string) error {
	if err := c.home.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("supportbundle: remove the restore's record %s: %w", name, err)
	}
	return nil
}

// syncDirs flushes the directories of the files, and those above them, which the
// swap may have created.
func (c *commit) syncDirs() error {
	type place struct {
		dir  *os.Root
		name string
	}
	seen := map[place]bool{}
	for _, it := range c.items {
		for at := (place{it.dir, path.Dir(it.name)}); !seen[at]; at.name = path.Dir(at.name) {
			seen[at] = true
			if err := syncDir(at.dir, at.name); err != nil {
				return err
			}
		}
	}
	return nil
}

// install puts the new file in place, or takes a removed one away.
func (it *swapItem) install() error {
	if it.staged != "" {
		if waiting, err := exists(it.dir, it.staged); err != nil || !waiting {
			return err // not waiting: it is in place
		}
	}
	if it.existed {
		if err := it.move(it.name, it.aside); err != nil {
			return fmt.Errorf("supportbundle: move aside %s: %w", it.name, err)
		}
	}
	if it.staged == "" {
		return nil
	}
	if err := it.rename(it.staged, it.name); err != nil {
		return fmt.Errorf("supportbundle: install %s: %w", it.name, err)
	}
	return nil
}

// undo takes the new file away again and puts the original back.
func (it *swapItem) undo() error {
	if it.existed {
		if moved, err := exists(it.dir, it.aside); err != nil || !moved {
			return err // not moved: the original is in place
		}
	}
	if it.staged != "" {
		if err := it.move(it.name, it.staged); err != nil {
			return fmt.Errorf("supportbundle: take back %s: %w", it.name, err)
		}
	}
	if !it.existed {
		return nil
	}
	if err := it.rename(it.aside, it.name); err != nil {
		return fmt.Errorf("supportbundle: put back %s (the original is at %s): %w", it.name, it.aside, err)
	}
	return nil
}

// move is rename, and does nothing where that was done before: to is there, or
// from is not.
func (it *swapItem) move(from, to string) error {
	if done, err := exists(it.dir, to); err != nil || done {
		return err
	}
	if waiting, err := exists(it.dir, from); err != nil || !waiting {
		return err
	}
	return it.rename(from, to)
}

func (it *swapItem) rename(from, to string) error {
	if err := rename(it.dir, from, to); err != nil {
		return err
	}
	return step()
}

func exists(dir *os.Root, name string) (bool, error) {
	_, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Recover ends a restore into dir that was cut off, by a power failure for
// instance: one that had begun to replace files is finished, and one that was
// being undone is undone. The files are then all from the backup or all from
// before it. Until then a file can be missing, or an old database journal lie
// beside a restored database, so nothing may open, create or copy any of them
// first. If Recover fails, a later call goes on where it stopped.
//
// dir is what [NewSwap] was given. [instance.Acquire] calls Recover, so only a
// product whose swap has another directory than its lock calls it itself, when
// nothing else can be working in dir.
//
// [instance.Acquire]: https://pkg.go.dev/github.com/MustardSeedNetworks/roots/pkg/instance#Acquire
func Recover(dir string) error {
	home, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("supportbundle: %w", err)
	}
	defer func() { _ = home.Close() }()
	for _, name := range recordNames {
		listed, statErr := exists(home, name)
		if statErr != nil {
			return fmt.Errorf("supportbundle: %w", statErr)
		}
		if !listed {
			continue
		}
		if err = resume(home, name); err != nil && name != recordClean {
			return fmt.Errorf("%w: %s could not be finished either (%s): %w", ErrUnfinished, dir, name, err)
		}
	}
	return nil
}

// ErrUnfinished reports a restore that was cut off and not finished since. Files
// can be missing or belong to different states, so the product must not open its
// data, nor create any.
var ErrUnfinished = errors.New("a restore was cut off before its files were all in place")

// Unfinished returns [ErrUnfinished] when dir needs [Recover], and changes
// nothing. It is for a command that copies the data without the instance lock.
func Unfinished(dir string) error {
	for _, name := range []string{recordInstall, recordUndo} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if err == nil {
			return fmt.Errorf("%w in %s: starting the service finishes it", ErrUnfinished, dir)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("supportbundle: %w", err)
		}
	}
	return nil
}

// resume does what the record name asks for.
func resume(home *os.Root, name string) error {
	doc, writer, err := readRecord(home, name)
	if err != nil {
		return err
	}
	if err = securedir.EnableBackupPrivileges(); err != nil {
		return err
	}
	c := &commit{home: home, name: name}
	dirs, err := doc.open(home, writer)
	defer dirs.close(home)
	if err != nil {
		return err
	}
	for _, file := range doc.Files {
		it := &swapItem{
			dir: dirs[file.Dir], name: file.Name, staged: file.Staged, aside: file.Aside, existed: file.Existed,
		}
		if err = it.checkRecorded(); err != nil {
			return err
		}
		c.items = append(c.items, it)
	}
	switch name {
	case recordInstall:
		err = c.install()
	case recordUndo:
		err = c.undo()
	}
	if err == nil {
		err = c.mark(recordClean)
	}
	if err != nil {
		return err
	}
	c.clean()
	return nil
}

func readRecord(home *os.Root, name string) (record, owner, error) {
	var doc record
	listed, err := home.Lstat(name)
	if err != nil {
		return doc, owner{}, err
	}
	if !listed.Mode().IsRegular() {
		return doc, owner{}, fmt.Errorf("%w %s: it is a link or not a regular file", ErrUnsafeTarget, name)
	}
	file, err := home.Open(name)
	if err != nil {
		return doc, owner{}, err
	}
	defer func() { _ = file.Close() }()
	writer, err := recordWriter(file)
	if err != nil {
		return doc, owner{}, err
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRecordBytes+1))
	if err != nil {
		return doc, owner{}, err
	}
	if len(data) > maxRecordBytes {
		return doc, owner{}, fmt.Errorf("%s is larger than any restore's record", name)
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return doc, owner{}, fmt.Errorf("read %s: %w", name, err)
	}
	return doc, writer, nil
}

type recordDirs []*os.Root

func (d recordDirs) close(home *os.Root) {
	for _, dir := range d {
		if dir != home {
			_ = dir.Close()
		}
	}
}

// open opens the record's directories, and refuses those that checkOwners
// does. What is judged is the directory that was opened, and every file is
// reached through it.
func (r record) open(home *os.Root, writer owner) (recordDirs, error) {
	dirs := recordDirs{home}
	if len(r.Dirs) == 0 || r.Dirs[0] != "." {
		return dirs, errors.New("the restore's record does not start with its own directory")
	}
	for _, where := range r.Dirs[1:] {
		dir, err := openRecorded(where)
		if err != nil {
			return dirs, err
		}
		dirs = append(dirs, dir)
	}
	if err := checkOwners(home, dirs, writer); err != nil {
		return dirs, err
	}
	for _, file := range r.Files {
		if file.Dir < 0 || file.Dir >= len(dirs) {
			return dirs, errors.New("the restore's record names a directory it does not list")
		}
	}
	return dirs, nil
}

// checkOwners refuses a restore that reaches further than the accounts that could
// have made its record: the one that wrote it, and the owner of home, who can put
// any file there under the record's name. Root and this process's own account may
// reach anything. For another account every directory has to be its own.
func checkOwners(home *os.Root, dirs []*os.Root, writer owner) error {
	keeper, err := rootOwner(home)
	if err != nil {
		return err
	}
	for _, by := range []owner{keeper, writer} {
		if !by.known || by.uid == 0 || by.uid == os.Geteuid() {
			continue
		}
		for _, dir := range dirs {
			own, ownErr := rootOwner(dir)
			if ownErr != nil {
				return ownErr
			}
			if own.uid != by.uid {
				return fmt.Errorf("%w %s: it belongs to uid %d, and the restore's record is in the hands of uid %d",
					ErrUnsafeTarget, dir.Name(), own.uid, by.uid)
			}
		}
	}
	return nil
}

// openRecorded opens the directory where, which recordDir has written without
// links. One that is there now was put there since.
func openRecorded(where string) (*os.Root, error) {
	if !filepath.IsAbs(where) {
		return nil, fmt.Errorf("%w %q: it is not a full path", ErrUnsafeTarget, where)
	}
	dir, err := os.OpenRoot(where)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(where)
	if err == nil && resolved != where {
		err = fmt.Errorf("%w %s: there is a link in the path", ErrUnsafeTarget, where)
	}
	if err == nil {
		err = checkSame(dir, where)
	}
	if err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	return dir, nil
}

// checkRecorded refuses a file that [Swap.Write] and [Swap.Remove] would refuse,
// and side files that are not its own.
func (it *swapItem) checkRecorded() error {
	if err := checkName(it.name); err != nil {
		return err
	}
	for side, tag := range map[string]string{it.staged: stagedTag, it.aside: asideTag} {
		if side == "" && (tag == stagedTag || !it.existed) {
			continue
		}
		dest, sideTag, ok := parseSide(path.Base(side))
		if !ok || sideTag != tag || path.Join(path.Dir(side), dest) != it.name {
			return fmt.Errorf("%w %s: %q is not a side file of it", ErrUnsafeTarget, it.name, side)
		}
	}
	own, err := rootOwner(it.dir)
	if err == nil {
		err = checkParents(it.dir, it.name, own)
	}
	for _, name := range []string{it.name, it.staged, it.aside} {
		if err == nil && name != "" {
			_, err = checkTarget(it.dir, name, own)
		}
	}
	return err
}
