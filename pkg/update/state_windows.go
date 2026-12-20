// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"fmt"
	"io/fs"
	"os"
)

// ShareWithDataDir does nothing on Windows: the lock file inherits the data
// directory's ACL.
func ShareWithDataDir(string, string) error { return nil }

// shareInDataDir does nothing on Windows: a new file inherits the data
// directory's ACL.
func shareInDataDir(*os.Root, string) error { return nil }

// copyOwner does nothing on Windows: a new file inherits its directory's ACL,
// which is the data directory's own.
func copyOwner(*os.Root, string, fs.FileInfo) error { return nil }

// rollbackSupported is false until the rollback point is a pkg/securedir
// tree; see rollback.go.
const rollbackSupported = false

// checkPrivateDir trusts nothing on Windows, where no rollback point is kept.
func checkPrivateDir(dir string) error {
	return fmt.Errorf("%s: no rollback point is kept on Windows", dir)
}
