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

// checkPrivateDir refuses dir unless it is a real directory. Ownership is
// left to its ACL, which it inherits from the ProgramData directory the
// privileged verb creates it in.
func checkPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", dir)
	}
	return nil
}
