// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package setupcode

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

// removeOwn removes dir, which an installer asks for as root. It works through a
// handle on the first directory of the service's account and stays in there. It
// cannot become the account for this: what it removes may be root's.
//
// RemoveAll unlinks a link in place of dir rather than following it, and
// follows none inside it.
func removeOwn(dir string) error {
	reach, err := pathowner.Walk(dir, func(uid int) bool { return uid == 0 || uid == os.Geteuid() })
	switch {
	case err != nil:
		return err
	case reach.Shared != "":
		return fmt.Errorf("other accounts can change %s", reach.Shared)
	case reach.Owner == nil || reach.Rest == "":
		return os.RemoveAll(dir)
	}
	parent, err := opendir.Folder(filepath.Dir(reach.Entry))
	if err != nil {
		return err
	}
	defer parent.Close()
	own, err := opendir.In(parent, filepath.Base(reach.Entry))
	if err != nil {
		return err
	}
	defer own.Close()
	return own.RemoveAll(reach.Rest)
}
