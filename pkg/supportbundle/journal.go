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

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// A record of a commit lies in the swap's directory from before its first
// rename until after its last, and its name says what is left to do. The name
// changes with a rename, which works on a full disk.
//
// No step loses content: a file is only ever moved between its own name and its
// side names, until recordClean says that the side files are no longer needed,
// which is only after every file was seen in its place. So each phase can be
// repeated from the start, whatever part of it was done.
const (
	recordInstall = ".restore-install" // put every new file in place
	recordUndo    = ".restore-undo"    // put every original back
	recordClean   = ".restore-clean"   // remove the side files
)

// maxRecordBytes bounds a record. A NIAC library is the largest swap: 20,000
// files with names of up to 1 KiB, each of them named three times. A test lowers it.
var maxRecordBytes = 96 << 20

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
	Aside   string `json:"aside,omitempty"`
	Existed bool   `json:"existed,omitempty"`
	// Original is empty when there was no file, and New for a removal.
	Original stamp `json:"original,omitzero"`
	New      stamp `json:"new,omitzero"`
}

// stamp describes a file for [swapItem.holdsNew]. That a new file and its original
// have the same size and time does no harm: the side files tell them apart, and
// after those the numbers. A rename changes no part of a stamp on NTFS, ReFS and the
// file systems of Unix; on FAT it may change the number.
type stamp struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"modTime"` // in nanoseconds
	// ID is the file's number in its file system, 0 when that is not known. Two files
	// that are there at the same time never share it, however alike they are. A few
	// file systems number their files anew when they are mounted, and a data directory
	// that was copied has other numbers.
	ID uint64 `json:"id,omitempty"`
}

func (s stamp) looksLike(other stamp) bool { return s.Size == other.Size && s.ModTime == other.ModTime }

// stampOf returns the stamp of name, and whether there is such a file.
func stampOf(dir *os.Root, name string) (stamp, bool, error) {
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return stamp{}, false, nil
	}
	if err != nil {
		return stamp{}, false, err
	}
	return stamp{Size: info.Size(), ModTime: info.ModTime().UnixNano(), ID: fileID(dir, name, info)}, true, nil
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
		return fmt.Errorf("supportbundle: inspect %s: %w", filepath.Clean(c.home.Name()), err)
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
			Original: it.original, New: it.fresh,
		})
	}
	// Refused now, while nothing has changed, rather than by Recover halfway.
	if err = checkReach(c.home, slices.Collect(maps.Keys(known))); err != nil {
		return err
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("supportbundle: encode the restore's record: %w", err)
	}
	if len(data) > maxRecordBytes { // readRecord would refuse it
		return fmt.Errorf("supportbundle: the record of this restore would take %d bytes, more than the %d allowed: "+
			"it has too many files, or their names are too long", len(data), maxRecordBytes)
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
		return "", fmt.Errorf("supportbundle: inspect %s: %w", filepath.Clean(dir.Name()), err)
	}
	if os.SameFile(info, home) {
		return ".", nil
	}
	where, err := filepath.Abs(dir.Name())
	if err == nil {
		where, err = filepath.EvalSymlinks(where)
	}
	if err != nil {
		return "", fmt.Errorf("supportbundle: resolve %s: %w", filepath.Clean(dir.Name()), err)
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
		return fmt.Errorf("supportbundle: the restore could not be undone, so the backup will be applied at the next start: %w", err)
	}
	if err = errors.Join(err, c.undo()); err != nil {
		return err
	}
	return c.finish()
}

// finish is what is left once every file is in its place.
func (c *commit) finish() error {
	if err := c.mark(recordClean); err != nil {
		return err
	}
	return c.clean()
}

// errLeftover reports side files of a restore that has ended, which could not be
// removed.
var errLeftover = errors.New("copies of an earlier restore's files could not be removed")

// errStagedGone reports a new file that something else removed, so that the
// restore can no longer be finished, only undone.
var errStagedGone = errors.New("the restored file has disappeared")

// errOriginalGone reports an original that something else removed, so that the
// restore cannot be undone.
var errOriginalGone = errors.New("the original has disappeared")

// errCannotTell reports a file that may be the original or the new one.
var errCannotTell = errors.New("a file beside it has disappeared, and nothing tells whether this is the original or the restored one")

func (c *commit) install() error {
	for _, it := range c.items {
		if err := it.install(); err != nil {
			return err
		}
	}
	// Asked again, since the first ones may have gone during the rest.
	for _, it := range c.items {
		if err := it.checkInstalled(); err != nil {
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
	for _, it := range c.items {
		if err := it.checkUndone(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(append(errs, c.syncDirs())...)
}

// clean removes the side files, then the record. The restore has ended by then:
// errLeftover is no failure of it. The record stays, and the next start tries
// again. An original whose restored file has gone since is the only copy left. It
// stays, and that is a failure.
func (c *commit) clean() error {
	for _, it := range c.items {
		if it.staged == "" || !it.existed {
			continue
		}
		there, err := exists(it.dir, it.name)
		if err != nil || there {
			continue
		}
		if waiting, asideErr := exists(it.dir, it.aside); asideErr == nil && waiting {
			return fmt.Errorf("supportbundle: %s: %w; the original is at %s, move it back", it.name, errStagedGone, it.aside)
		}
	}
	var left []error
	for _, it := range c.items {
		for _, side := range []string{it.staged, it.aside} {
			if side == "" {
				continue
			}
			if err := it.dir.Remove(side); err != nil && !errors.Is(err, fs.ErrNotExist) {
				left = append(left, err)
			}
			_ = step()
		}
	}
	if len(left) == 0 {
		left = append(left, c.forget(c.name))
		_ = step()
	}
	if err := errors.Join(left...); err != nil {
		return fmt.Errorf("supportbundle: %w: %w", errLeftover, err)
	}
	return nil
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
		waiting, err := exists(it.dir, it.staged)
		if err != nil {
			return err
		}
		if !waiting {
			return it.checkInstalled()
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

// checkInstalled refuses a new file that is not in place.
func (it *swapItem) checkInstalled() error {
	if it.staged == "" {
		return nil
	}
	there, err := exists(it.dir, it.name)
	if err == nil && !there {
		err = errStagedGone
	}
	if err == nil && it.existed {
		var fresh bool
		if fresh, err = it.holdsNew(); err == nil && !fresh {
			err = errStagedGone
		}
	}
	if err != nil {
		return fmt.Errorf("supportbundle: install %s: %w", it.name, err)
	}
	return nil
}

// checkUndone refuses an original that is not in place.
func (it *swapItem) checkUndone() error {
	if !it.existed {
		return nil
	}
	there, err := exists(it.dir, it.name)
	if err == nil && !there {
		err = errOriginalGone
	}
	if err == nil {
		var fresh bool
		if fresh, err = it.holdsNew(); err == nil && fresh {
			err = errOriginalGone
		}
	}
	if err != nil {
		return fmt.Errorf("supportbundle: put back %s: %w", it.name, err)
	}
	return nil
}

// holdsNew reports whether the file at the item's name, which is there and had an
// original, is the new one. Each of the two is either there or at its own side
// name, so a side file that is still there answers it. Without either, something
// else has removed one of them, and only then are the files themselves compared.
func (it *swapItem) holdsNew() (bool, error) {
	if aside, err := exists(it.dir, it.aside); err != nil || aside {
		return aside, err
	}
	if it.staged == "" {
		return false, nil
	}
	if staged, err := exists(it.dir, it.staged); err != nil || staged {
		return false, err
	}
	found, _, err := stampOf(it.dir, it.name)
	if err != nil {
		return false, err
	}
	return isNew(found, it.original, it.fresh)
}

// isNew reports whether found is fresh and not original. Its number decides, unless
// the rest speaks for the other one: then the numbers are not those of the
// time the record was written. When no number fits, the rest decides.
func isNew(found, original, fresh stamp) (bool, error) {
	likeOriginal, likeFresh := found.looksLike(original), found.looksLike(fresh)
	if found.ID != 0 && original.ID != fresh.ID {
		switch found.ID {
		case original.ID:
			likeOriginal, likeFresh = likeOriginal || !likeFresh, false
		case fresh.ID:
			likeOriginal, likeFresh = false, likeFresh || !likeOriginal
		}
	}
	if likeOriginal == likeFresh {
		return false, errCannotTell
	}
	return likeFresh, nil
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
// being undone, or whose new files are not all there any more, is undone. The files are then all from the backup or all from
// before it. Until then a file can be missing, or an old database journal lie
// beside a restored database, so nothing may open, create or copy any of them
// first. If Recover fails, a later call goes on where it stopped.
//
// dir is what [NewReplacement] was given. [instance.Acquire] calls Recover, so only a
// product whose swap has another directory than its lock calls it itself, when
// nothing else can be working in dir.
//
// [instance.Acquire]: https://pkg.go.dev/github.com/MustardSeedNetworks/roots/pkg/instance#Acquire
func Recover(dir string) error {
	if err := finishEarlier(dir); !errors.Is(err, errLeftover) {
		return err
	}
	return nil
}

// finishEarlier is Recover, and returns errLeftover when copies of the earlier
// restore's files remain, with their record.
func finishEarlier(dir string) error {
	home, err := opendir.Folder(dir)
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
		err = resume(home, name)
		switch {
		case err == nil:
		case errors.Is(err, errLeftover):
			return err
		case errors.Is(err, errOriginalGone), errors.Is(err, errCannotTell):
			return fmt.Errorf("%w in %s (%s): %w. %s", ErrUnfinished, dir, name, err, giveUpAdvice(home))
		case name == recordClean && !errors.Is(err, errStagedGone):
			return fmt.Errorf("%w: %s: %w", errLeftover, filepath.Join(dir, name), err)
		default:
			return fmt.Errorf("%w in %s (%s): %w. %s", ErrUnfinished, dir, name, err, unfinishedAdvice)
		}
	}
	return nil
}

// ErrUnfinished reports a restore that was cut off and not finished since. Files
// can be missing or belong to different states, so the product must not open its
// data, nor create any.
var ErrUnfinished = errors.New("a restore was cut off before its files were all in place")

// unfinishedAdvice follows the reason, which says what to put right.
const unfinishedAdvice = "Put that right (free disk space, a file another program has open, access rights) " +
	"and start again, which goes on where it stopped. Do not delete the files named .restore-*. " +
	"If a data directory was moved, put it back where it was"

// giveUpAdvice is for a restore that can neither be finished nor undone.
func giveUpAdvice(home *os.Root) string {
	name := recordUndo
	if there, err := exists(home, recordInstall); err == nil && there {
		name = recordInstall
	}
	return "The files are of two states now, so do not start the service on them. Delete " +
		filepath.Join(home.Name(), name) + ", then restore a backup, and only then start the service"
}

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
	doc, err := readRecord(home, name)
	if err != nil {
		return err
	}
	if err = securedir.EnableBackupPrivileges(); err != nil {
		return err
	}
	c := &commit{home: home, name: name}
	dirs, err := doc.open(home)
	defer dirs.close(home)
	if err != nil {
		return err
	}
	for _, file := range doc.Files {
		it := &swapItem{
			dir: dirs[file.Dir], name: file.Name, staged: file.Staged, aside: file.Aside,
			existed: file.Existed, original: file.Original, fresh: file.New,
		}
		if err = it.checkRecorded(); err != nil {
			return err
		}
		c.items = append(c.items, it)
	}
	switch name {
	case recordInstall:
		if err = c.install(); errors.Is(err, errStagedGone) {
			return c.rollback()
		}
	case recordUndo:
		err = c.undo()
	}
	if err != nil {
		return err
	}
	return c.finish()
}

func readRecord(home *os.Root, name string) (record, error) {
	var doc record
	listed, err := home.Lstat(name)
	if err != nil {
		return doc, err
	}
	if !listed.Mode().IsRegular() {
		return doc, fmt.Errorf("%w %s: it is a link or not a regular file", ErrUnsafeTarget, name)
	}
	file, err := home.Open(name)
	if err != nil {
		return doc, err
	}
	defer func() { _ = file.Close() }()
	if err = checkWriter(file); err != nil {
		return doc, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(maxRecordBytes)+1))
	if err != nil {
		return doc, err
	}
	if len(data) > maxRecordBytes {
		return doc, fmt.Errorf("%s is larger than any restore's record", name)
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		return doc, fmt.Errorf("read %s: %w", name, err)
	}
	return doc, nil
}

type recordDirs []*os.Root

func (d recordDirs) close(home *os.Root) {
	for _, dir := range d {
		if dir != home {
			_ = dir.Close()
		}
	}
}

// open opens the record's directories, and refuses those that checkReach
// does. What is judged is the directory that was opened, and every file is
// reached through it.
func (r record) open(home *os.Root) (recordDirs, error) {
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
	if err := checkReach(home, dirs); err != nil {
		return dirs, err
	}
	for _, file := range r.Files {
		if file.Dir < 0 || file.Dir >= len(dirs) {
			return dirs, errors.New("the restore's record names a directory it does not list")
		}
	}
	return dirs, nil
}

// openRecorded opens the directory where, which recordDir has written without
// links. One that is there now was put there since.
func openRecorded(where string) (*os.Root, error) {
	if !filepath.IsAbs(where) {
		return nil, fmt.Errorf("%w %q: it is not a full path", ErrUnsafeTarget, where)
	}
	dir, err := opendir.Folder(where)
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

// checkRecorded refuses a file that [Replacement.Write] and [Replacement.Remove] would refuse,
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
