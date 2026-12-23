// SPDX-License-Identifier: BUSL-1.1

package setupcode

import "os"

// removeOwn removes dir. Only administrators can change what is on the path to
// it on Windows.
func removeOwn(dir string) error { return os.RemoveAll(dir) }
