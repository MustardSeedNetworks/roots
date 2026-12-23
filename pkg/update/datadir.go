// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"fmt"
	"os"

	"github.com/MustardSeedNetworks/roots/internal/opendir"
)

// OpenDataDir opens the data directory as an os.Root, refusing it when its
// final component is a link or not a directory. The service account owns the
// directory and its parent, so it could swap the directory for a link to
// steer the privileged verb; a check by path before opening would race that
// swap, and [opendir.Open] catches it. Every file the verb reads or writes there
// goes through the returned Root.
func OpenDataDir(dataDir string) (*os.Root, error) {
	root, err := opendir.Open(dataDir)
	if err != nil {
		return nil, fmt.Errorf("the data directory: %w", err)
	}
	return root, nil
}
