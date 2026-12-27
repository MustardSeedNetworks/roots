// SPDX-License-Identifier: BUSL-1.1

// Package runas lets a command that an administrator runs as root do its work on
// a service's data as the account that owns the data.
//
// A service account can replace anything in its own directories, a file by a
// link for one. A command that opens, creates or changes files there as root
// lends that account root's reach. As the account itself it can do no more than
// the account could anyway, and what it writes belongs to the service.
//
// The order a command follows:
//
//  0. Read a file of the service's that says where its data is, such as a
//     config, with [ReadFile].
//  1. Open the administrator's own files, such as an archive to read or write:
//     the service account may not reach them.
//  2. Refuse a change while an update has to be finished (update.CheckFinished).
//     Its record is root's.
//  3. Call [OwnerOf]. Until then the command only reads, since the paths may
//     come from a file the account can write.
//  4. Keep updates away (update.HoldData), then take the instance lock.
//  5. Do the work.
package runas

import (
	"errors"
	"fmt"
	"io"
	"os"
)

var (
	// ErrOwnersDiffer refuses directories that do not all belong to one account.
	ErrOwnersDiffer = errors.New("runas: the directories do not belong to one account")
	// ErrNotOwner refuses a caller that is neither root nor the owner.
	ErrNotOwner = errors.New("runas: run this as root or as the account that owns the data")
	// ErrUnsafePath refuses a directory of root's that others may write, on the
	// path to one that matters.
	ErrUnsafePath = errors.New("runas: other accounts can change this directory of root's")
)

// OwnerOf makes a root process continue, for good, as the account that owns dirs:
// every directory the command works in. A directory that does not exist yet
// counts as its nearest existing parent does.
//
// The account is the first one on the path from the root directory, not the
// owner of what the path leads to: that account could put a link to anyone's
// directory there. OwnerOf refuses dirs that lead to different accounts.
//
// An account the system does not know, such as a bare number in a container, gets
// its directory's group, whatever group that is. OwnerOf refuses it if that is root's.
//
// The process also gets the account's groups and home directory, no TMPDIR, and
// a umask that keeps others from writing. PATH stays the caller's.
//
// It changes nothing when only root can write the whole path, when the caller is
// the account already, and on Windows, where the fleet's MSI installs every
// service as LocalSystem (.github/actions/windows-msi/product.wxs in
// MustardSeedNetworks/.github). A service with an account of its own there would
// need its own version.
//
// After an error the process may have given up a part of its rights, and has to
// end without doing the work.
func OwnerOf(dirs ...string) error { return ownerOf(dirs) }

// Controller names the account other than root that can change what path leads to.
// It is empty when only root can, and always on Windows, as for [OwnerOf]. A
// directory of root's that others may write is [ErrUnsafePath]. A daemon that
// belongs to a service account asks it before it starts as root, and stays root
// only where that account has no say.
func Controller(path string) (account string, err error) { return controllerOf(path) }

// ErrNotServiceFile refuses a file that a service account could have led root to.
var ErrNotServiceFile = errors.New("runas: not a regular file of the service's own")

// ReadFile reads the file at path, of up to limit bytes, for a command that is
// still root: a config that says where the data is, or what a running service
// published.
//
// Where another account can change any part of the path, root reads only a file
// inside that account's directory that the account could have read itself: a file
// that only root could read is never returned or described. That goes by the
// owner, the groups and the mode, not by access lists or SELinux. A link that
// leads out is refused, whoever made it. Links that only root can change are
// followed.
//
// It never waits for a pipe and refuses all that is not a regular file, whoever
// calls it. On Windows, where the fleet's services are LocalSystem ([OwnerOf]), it
// follows only the links that [securedir.Canonical] does: administrators or the
// system control the link and every folder on the way to it. That is how an
// administrator keeps the data on another disk. It refuses every other link, a drive
// made with subst or mapped to a share, and perhaps a volume that is mounted only on
// a folder. Where the path has no link, owners are not checked there.
//
// The content is whatever the owner of the file wrote. The caller checks it.
func ReadFile(path string, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, fmt.Errorf("runas: read %s: a limit of %d bytes", path, limit)
	}
	file, err := openFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", path, limit)
	}
	return data, nil
}

// ReadTail reads what the file at path has after its first from bytes, or the last
// limit bytes of that, for a log. If the file is shorter than from it was started
// anew, and all of it counts. end is how long the file is. What [ReadFile] says of
// the path goes here too, also which links it follows on Windows.
func ReadTail(path string, from, limit int64) (data []byte, end int64, err error) {
	if from < 0 || limit < 0 {
		return nil, 0, fmt.Errorf("runas: read %s: %d bytes after %d", path, limit, from)
	}
	file, err := openFile(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	end = info.Size()
	if end < from {
		from = 0
	}
	from = max(from, end-limit)
	data, err = io.ReadAll(io.NewSectionReader(file, from, end-from))
	return data, end, err
}

// regular returns file if it is a regular one that own accepts, and closes it
// otherwise.
func regular(path string, file *os.File, own func(os.FileInfo) bool) (*os.File, error) {
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || !own(info)) {
		err = fmt.Errorf("%w: %s", ErrNotServiceFile, path)
	}
	if err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

func anyFile(os.FileInfo) bool { return true }
