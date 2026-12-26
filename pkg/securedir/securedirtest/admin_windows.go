// SPDX-License-Identifier: BUSL-1.1

package securedirtest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func runAdminOnly(m *testing.M) int {
	dir, err := adminOnlyTemp()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "securedirtest: %v (these tests need an elevated shell)\n", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	return m.Run()
}

// adminOnlyTemp makes a directory that only administrators can change, and makes it this
// process's temporary directory.
func adminOnlyTemp() (string, error) {
	if err := securedir.OwnFilesAsAdministrators(); err != nil {
		return "", err
	}
	name := fmt.Sprintf("securedirtest-%d", os.Getpid())
	dir := filepath.Join(os.TempDir(), name)
	if err := makeAdminOnly(dir); err != nil {
		shared, folderErr := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
		if folderErr != nil {
			return "", folderErr
		}
		dir = filepath.Join(shared, name)
		if err = makeAdminOnly(dir); err != nil {
			return "", err
		}
	}
	return dir, errors.Join(os.Setenv("TMP", dir), os.Setenv("TEMP", dir))
}

// makeAdminOnly makes dir, and leaves nothing when others can change it or replace it.
func makeAdminOnly(dir string) error {
	err := securedir.Ensure(dir, securedir.Options{})
	if err == nil {
		err = securedir.Verify(dir, securedir.Options{})
	}
	if err != nil {
		_ = os.RemoveAll(dir)
	}
	return err
}
