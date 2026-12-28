// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// OpenDataDir opens the data directory as an os.Root. A link in its place is
// followed only as [RealDataDir] does. The service account can own the directory
// and its parent, so it could swap the directory for a link to steer the
// privileged verb; a check by path before opening would race that swap, and
// [opendir.Open] catches it. Every file the verb reads or writes there goes
// through the returned Root.
func OpenDataDir(dataDir string) (*os.Root, error) {
	root, err := opendir.Open(dataDir)
	if errors.Is(err, opendir.ErrNotDirectory) {
		folder, linkErr := RealDataDir(dataDir)
		if linkErr != nil {
			return nil, linkErr
		}
		root, err = opendir.Open(folder)
	}
	if err != nil {
		return nil, fmt.Errorf("the data directory: %w", err)
	}
	return root, nil
}

// RealDataDir returns the directory that an administrator's link in the place of the
// data directory leads to. A product asks once, before it opens anything there, and
// works on the answer: an update exchanges the directory itself and keeps its files
// beside it, which must not happen to the link.
//
// Only a link of root's, or on Windows of the system's or an administrator's, is
// followed, and only where nobody else can change the way there. Any other is
// refused: whoever can change it could steer a privileged command. For a link that is
// refused on Windows, [securedir.RepairAdvice] has what its maker runs. A path that is
// no link, or cannot be looked at, is returned without a separator at its end. One with
// ".." is refused.
func RealDataDir(dataDir string) (string, error) {
	dataDir, err := opendir.Clean(dataDir)
	if err != nil {
		return "", fmt.Errorf("the data directory: %w", err)
	}
	if info, _ := os.Lstat(dataDir); info == nil || info.IsDir() {
		return dataDir, nil
	}
	path, err := filepath.Abs(dataDir)
	if err != nil {
		return "", fmt.Errorf("the data directory: %w", err)
	}
	// No other account is trusted here, not even the service's own.
	folder, err := securedir.Canonical(path, securedir.Options{})
	if err != nil {
		return "", fmt.Errorf("the data directory: refusing %s: %w: %w", dataDir, opendir.ErrNotDirectory, err)
	}
	info, err := os.Lstat(folder)
	if err != nil {
		return "", fmt.Errorf("the data directory: the link %s leads to a folder that cannot be used: %w", dataDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("the data directory: refusing %s: %w", dataDir, opendir.ErrNotDirectory)
	}
	return folder, nil
}
