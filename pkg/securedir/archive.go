// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

const archiveSuffix = ".tar.gz"

// RestoreArchives is [RestoreAccess] for every .tar.gz file directly in dir, the
// backups and support bundles that commands wrote there. It takes each on its own,
// so one that is refused does not keep the others from being restored. The error
// joins every refusal. Windows only; elsewhere it does nothing. The path must be
// absolute.
func RestoreArchives(dir string, opts Options) ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, nil
	}
	if err := requireAbs(dir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("securedir: look for archives: %w", err)
	}
	var restored []string
	var refused error
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), archiveSuffix) {
			continue
		}
		names, restoreErr := RestoreAccess(dir, []string{entry.Name()}, opts)
		restored = append(restored, names...)
		refused = errors.Join(refused, restoreErr)
	}
	return restored, refused
}
