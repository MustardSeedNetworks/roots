// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package supportbundle

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

// othersWrite is write permission for the group or for everyone.
const othersWrite = 0o022

// checkReach refuses a restore that reaches further than whoever can put a file
// into home under the record's name. Beside root and this process's own account
// that is the first other account on the path of home, and every directory has to
// be that account's. A root process refuses a home that a group or everyone can
// write to: who that is cannot be told from the directory. A user's own process
// does not, because the group of a user is often the user's alone.
func checkReach(home *os.Root, dirs []*os.Root) error {
	place, self := filepath.Clean(home.Name()), os.Geteuid()
	reach, err := pathowner.Walk(home.Name(), func(uid int) bool { return uid == 0 || uid == self })
	if err != nil {
		return fmt.Errorf("supportbundle: who can write to %s: %w", place, err)
	}
	if by := reach.Owner; by != nil {
		return checkBelong(dirs, by.UID)
	}
	if self != 0 {
		return nil
	}
	info, err := home.Stat(".")
	if err != nil {
		return fmt.Errorf("supportbundle: inspect %s: %w", place, err)
	}
	shared := reach.Shared
	if shared == "" && info.Mode().Perm()&othersWrite != 0 {
		shared = place // sticky, which keeps nobody from adding a file
	}
	if shared != "" {
		return fmt.Errorf("%w: %s is root's, and other accounts can write there", ErrUnsafeTarget, shared)
	}
	return nil
}

func checkBelong(dirs []*os.Root, uid int) error {
	for _, dir := range dirs {
		own, err := rootOwner(dir)
		if err != nil {
			return err
		}
		if own.uid != uid {
			return fmt.Errorf("%w %s: it belongs to uid %d, and the restore's record is in the hands of uid %d",
				ErrUnsafeTarget, filepath.Clean(dir.Name()), own.uid, uid)
		}
	}
	return nil
}
