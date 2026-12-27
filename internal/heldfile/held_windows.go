// SPDX-License-Identifier: BUSL-1.1

package heldfile

import (
	"errors"

	"golang.org/x/sys/windows"
)

// Held reports whether err can come from a file that something else has open. Access
// denied is one of them: Windows says it of a file whose name is to be replaced, and of
// a directory that holds an open file. A folder that is closed to this account says it too.
func Held(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
