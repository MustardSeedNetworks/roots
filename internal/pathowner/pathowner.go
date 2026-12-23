// SPDX-License-Identifier: BUSL-1.1

//go:build unix

// Package pathowner says who can change what a path leads to.
package pathowner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Account is an owner of files.
type Account struct{ UID, GID int }

// Reach is how far a path goes before someone else can change it.
type Reach struct {
	// Last is the deepest directory on the path that only trusted accounts can
	// change and write, with links resolved.
	Last string
	// Owner is the first account on the path that is not trusted. It can change
	// everything after Last. Nil when there is none.
	Owner *Account
	// Entry is what Owner owns, or Shared, and Rest leads on from there. Both are
	// empty without either.
	Entry, Rest string
	// Shared is a trusted account's directory, not sticky, that others may
	// write. The walk ends there.
	Shared string
}

// maxLinks is the kernel's own limit on links in one path.
const maxLinks = 40

// othersWrite is write permission for the group or for everyone.
const othersWrite = 0o022

// Walk follows path from the root directory while trusted accounts own what is
// on it, and through their links. It ends early at a name that does not exist.
func Walk(path string, trusted func(uid int) bool) (Reach, error) {
	if !filepath.IsAbs(path) {
		dir, err := os.Getwd()
		if err != nil {
			return Reach{}, err
		}
		path = dir + "/" + path
	}
	at, rest := "/", parts(path)
	safe := []string{"/"} // the directories down to at that others cannot write
	reach := func(owner *Account, shared string) (Reach, error) {
		return Reach{Last: safe[len(safe)-1], Owner: owner, Shared: shared}, nil
	}
	for links := 0; len(rest) > 0; {
		name := rest[0]
		rest = rest[1:]
		if name == ".." { // of the resolved directory, as the kernel does it
			at = filepath.Dir(at)
			for len(safe[len(safe)-1]) > len(at) {
				safe = safe[:len(safe)-1]
			}
			continue
		}
		next := filepath.Join(at, name)
		info, err := os.Lstat(next)
		if errors.Is(err, fs.ErrNotExist) {
			return reach(nil, "")
		}
		if err != nil {
			return Reach{}, err
		}
		owner, err := Of(next, info)
		if err != nil {
			return Reach{}, err
		}
		writable := info.Mode().Perm()&othersWrite != 0
		switch {
		case !trusted(owner.UID):
			found, err := reach(&owner, "")
			found.Entry, found.Rest = next, filepath.Join(rest...)
			return found, err
		case info.Mode()&fs.ModeSymlink != 0:
			if links++; links > maxLinks {
				return Reach{}, &os.PathError{Op: "resolve", Path: path, Err: syscall.ELOOP}
			}
			target, err := os.Readlink(next)
			if err != nil {
				return Reach{}, err
			}
			if filepath.IsAbs(target) {
				at, safe = "/", safe[:1]
			}
			rest = append(parts(target), rest...)
		case writable && info.Mode()&fs.ModeSticky == 0:
			found, err := reach(nil, next)
			found.Entry, found.Rest = next, filepath.Join(rest...)
			return found, err
		default:
			at = next
			if info.IsDir() && !writable {
				safe = append(safe, next)
			}
		}
	}
	return reach(nil, "")
}

func parts(path string) []string {
	return slices.DeleteFunc(strings.Split(path, "/"), func(name string) bool { return name == "" || name == "." })
}

// Of is the owner of the file that info, from path, describes.
func Of(path string, info fs.FileInfo) (Account, error) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Account{}, fmt.Errorf("%s: the file system does not report owners", path)
	}
	return Account{UID: int(st.Uid), GID: int(st.Gid)}, nil
}
