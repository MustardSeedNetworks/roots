// SPDX-License-Identifier: BUSL-1.1

package update

import "path/filepath"

// workPlace is beside the data directory on Windows. What the verb makes there
// is a securedir tree, which only administrators can open, move or replace.
func workPlace(dataDir string) (string, error) { return filepath.Dir(dataDir), nil }

// roomApart asks for nothing: both are always on one volume.
func roomApart(string, string) (free uint64, separate bool, err error) { return 0, false, nil }
