// SPDX-License-Identifier: BUSL-1.1

package fileformat

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/internal/regularfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// Private is a stored file in a directory that [securedir] checks each time: only the
// accounts in Trust may be able to change the file, the directory and those above it.
//
// [Private.Write] and [Private.Replace] look at the file first and change it after that.
// Two that write the same file, in one process or in two, need a lock of the caller's
// around the whole call.
type Private struct {
	Format Format
	// Path is absolute and has no link in it, see [securedir.Canonical].
	Path  string
	Trust securedir.Options
	// Limit is the largest file that is read, in bytes. It must be above zero.
	Limit int64
}

// Read reads the file into v. A missing one is [fs.ErrNotExist]. Any other error is
// [ErrNewer] or [ErrUnreadable]; the second one is also for a file that this account may not
// read, that others could have changed, that is a link or that is larger than Limit.
func (p Private) Read(v any) error {
	if p.Limit <= 0 {
		return errNoLimit
	}
	file, err := securedir.OpenFile(p.Path, os.O_RDONLY, p.Trust)
	if errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	defer file.Close()
	data, err := regularfile.ReadAll(file, p.Limit)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if err = p.Format.Decode(data, v); err != nil {
		return fmt.Errorf("%s: %w", p.Path, err)
	}
	return nil
}

var errNoLimit = errors.New("fileformat: a file without a size limit")

// Write replaces the file with v, a struct or a pointer to one, in one step, or creates it. It does not replace one that
// [Private.Read] would refuse to read into v's type, and returns that error: only
// [Private.Replace] does, when a person asked for it.
func (p Private) Write(v any) error {
	data, err := p.Format.Encode(v)
	if err != nil {
		return err
	}
	err = p.Read(reflect.New(reflect.TypeOf(v)).Interface())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return securedir.WriteFile(p.Path, data, p.Trust)
}

// Replace writes v whatever is there, and leaves a copy of the old file beside it. It is
// for a person who enters the whole content again, never for a save in the background or one
// that changes a part of the content.
func (p Private) Replace(v any) (Kept, error) {
	data, err := p.Format.Encode(v)
	if err != nil {
		return Kept{}, err
	}
	return ReplacePrivate(p.Path, data, p.Limit, p.Trust)
}

// Kept is what became of a file that was replaced. Both fields are empty if there was none.
type Kept struct {
	// Path is the copy.
	Path string
	// Err is why there is no copy: the account may not read the file, or it is a link or
	// larger than the limit. It is not kept under another name then, because a service opens
	// every file in its directories when it starts, and would refuse to. Log it.
	Err error
}

// ReplacePrivate is [Private.Replace] for content in a form of its own, such as sealed.
// trust and limit are as in [Private].
// Until the new file is there the old one stays in its place. After an error there is a copy
// only if the new file is there all the same, as when the disk fails at the very end.
func ReplacePrivate(path string, data []byte, limit int64, trust securedir.Options) (Kept, error) {
	if limit <= 0 {
		return Kept{}, errNoLimit
	}
	// The old file is read through this directory, so it is checked before that.
	if err := securedir.VerifyDir(filepath.Dir(path), trust); err != nil {
		return Kept{}, err
	}
	return replacePrivate(path, data, limit, func(path string, data []byte) error {
		return securedir.WriteFile(path, data, trust)
	})
}

func replacePrivate(path string, data []byte, limit int64, write func(path string, data []byte) error) (Kept, error) {
	dir, err := opendir.Open(filepath.Dir(path))
	if err != nil {
		return Kept{}, err
	}
	defer dir.Close()

	name := filepath.Base(path)
	before, _ := dir.Lstat(name) // an error shows again below, or there is no file
	var (
		kept     Kept
		writeErr error
	)
	aside, err := keepBeside(dir, name, limit, func(aside string, old []byte) error {
		writeErr = write(filepath.Join(filepath.Dir(path), aside), old)
		return writeErr
	})
	switch {
	case writeErr != nil:
		if err = dir.Remove(aside); !errors.Is(err, fs.ErrNotExist) {
			writeErr = errors.Join(writeErr, err)
		}
		return Kept{}, fmt.Errorf("the old file cannot be kept, so nothing was changed: %w", writeErr)
	case err == nil:
		kept.Path = filepath.Join(filepath.Dir(path), aside)
	case !errors.Is(err, fs.ErrNotExist):
		kept.Err = err
	}
	if err = write(path, data); err != nil {
		if kept.Path == "" {
			return Kept{}, err
		}
		if after, statErr := dir.Lstat(name); statErr == nil && os.SameFile(before, after) {
			return Kept{}, errors.Join(err, dir.Remove(aside))
		}
		return kept, err
	}
	return kept, nil
}
