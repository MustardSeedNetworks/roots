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
//  1. Open the administrator's own files, such as an archive to read or write:
//     the service account may not reach them.
//  2. Refuse a change while an update has to be finished (update.CheckFinished).
//     Its record is root's.
//  3. Call [OwnerOf]. Until then the command only reads, since the paths may
//     come from a file the account can write.
//  4. Keep updates away (update.HoldData), then take the instance lock.
//  5. Do the work.
package runas

import "errors"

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
