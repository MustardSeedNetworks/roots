// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package runas

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"strconv"
	"syscall"

	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

const (
	rootUID = 0
	rootGID = 0
	// othersWrite is write permission for the group and for everyone.
	othersWrite = 0o022
)

// account is an owner of files.
type account pathowner.Account

func (a account) String() string {
	if u, err := user.LookupId(strconv.Itoa(a.UID)); err == nil {
		return u.Username
	}
	return "user id " + strconv.Itoa(a.UID)
}

func ownerOf(dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	owner, err := commonOwner(dirs)
	if err != nil {
		return err
	}
	switch os.Geteuid() {
	case owner.UID:
		return nil
	case rootUID:
		return become(owner)
	default:
		return fmt.Errorf("%w, %s", ErrNotOwner, owner)
	}
}

func commonOwner(dirs []string) (account, error) {
	owner, err := controller(dirs[0])
	if err != nil {
		return account{}, err
	}
	for _, dir := range dirs[1:] {
		found, err := controller(dir)
		if err != nil {
			return account{}, err
		}
		if found.UID != owner.UID {
			return account{}, fmt.Errorf("%w: %s belongs to %s, %s to %s", ErrOwnersDiffer, dirs[0], owner, dir, found)
		}
	}
	return owner, nil
}

// controller is the first account but root that can change what is on the path
// to dir, or root when there is none.
func controller(dir string) (account, error) {
	first, err := firstBesideRoot(dir)
	if err != nil || first == nil {
		return account{}, err
	}
	return first.of(dir)
}

func controllerOf(path string) (string, error) {
	first, err := firstBesideRoot(path)
	if err != nil || first == nil {
		return "", err
	}
	return first.String(), nil
}

// firstBesideRoot is the first account but root on path, or nil.
func firstBesideRoot(path string) (*account, error) {
	reach, err := pathowner.Walk(path, func(uid int) bool { return uid == rootUID })
	switch {
	case err != nil:
		return nil, err
	case reach.Shared != "":
		return nil, fmt.Errorf("%w: %s", ErrUnsafePath, reach.Shared)
	}
	return (*account)(reach.Owner), nil
}

// of returns a, with the group it logs in with, if dir is a's directory or does
// not exist yet.
func (a account) of(dir string) (account, error) {
	info, err := os.Stat(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return account{}, err
	}
	if err == nil {
		found, err := pathowner.Of(dir, info)
		if err != nil {
			return account{}, err
		}
		if found.UID != a.UID {
			return account{}, fmt.Errorf("%w: %s belongs to %s, inside a directory of %s",
				ErrOwnersDiffer, dir, account(found), a)
		}
	}
	if u, err := user.LookupId(strconv.Itoa(a.UID)); err == nil {
		if gid, err := strconv.Atoi(u.Gid); err == nil {
			a.GID = gid
		}
	}
	return a, nil
}

// become gives up root. Groups, then group, then user: once the user changes,
// the rest cannot. Go applies each to every thread of the process.
func become(owner account) error {
	home, group := "", ""
	if u, err := user.LookupId(strconv.Itoa(owner.UID)); err == nil {
		home, group = u.HomeDir, u.Gid
	}
	if owner.GID == rootGID && group != strconv.Itoa(rootGID) {
		return fmt.Errorf("runas: the system does not know the group of %s, and its directory has root's: "+
			"give the directory the account's own group", owner)
	}
	// The account may have more groups than the system lets a process hold. It
	// then keeps none, which is less than it is entitled to and never more.
	if err := syscall.Setgroups(groupsOf(owner)); err != nil {
		if err = syscall.Setgroups(nil); err != nil {
			return fmt.Errorf("runas: drop the caller's groups: %w", err)
		}
	}
	if err := syscall.Setgid(owner.GID); err != nil {
		return fmt.Errorf("runas: become the group of %s: %w", owner, err)
	}
	if err := syscall.Setuid(owner.UID); err != nil {
		return fmt.Errorf("runas: become %s: %w", owner, err)
	}
	if syscall.Setuid(rootUID) == nil || os.Getuid() != owner.UID || os.Geteuid() != owner.UID {
		return fmt.Errorf("runas: %s could still become root", owner)
	}
	if err := keepPrivate(); err != nil {
		return fmt.Errorf("runas: keep other processes of %s out: %w", owner, err)
	}
	return useOwnEnvironment(home)
}

// useOwnEnvironment replaces what sudo left of the caller's: files that go to a
// home or a temporary directory of root's could not be written.
func useOwnEnvironment(home string) error {
	syscall.Umask(syscall.Umask(othersWrite) | othersWrite)
	if err := os.Unsetenv("TMPDIR"); err != nil {
		return err
	}
	if home == "" {
		return nil
	}
	return os.Setenv("HOME", home)
}

// groupsOf are the groups the account is a member of, so that the process reads
// what the service can. A macOS build without cgo does not know the accounts of
// a directory service; it then keeps no groups.
func groupsOf(owner account) []int {
	u, err := user.LookupId(strconv.Itoa(owner.UID))
	if err != nil {
		return nil
	}
	ids, err := u.GroupIds()
	if err != nil {
		return nil
	}
	groups := make([]int, 0, len(ids))
	for _, id := range ids {
		if gid, err := strconv.Atoi(id); err == nil {
			groups = append(groups, gid)
		}
	}
	return groups
}
