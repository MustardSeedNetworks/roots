// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
)

var errUndone = errors.New("nothing was installed, because Windows has just undone " +
	"an earlier upgrade that was interrupted. Start this installer again to finish")

// checkVersions fails if [checkUndone] will not see every version. The package goes on
// to that all the same, and its log says so.
func checkVersions(s setup) error {
	if _, err := s.versions(s.UpgradeCode); err != nil {
		return fmt.Errorf("another version may be installed that could not be read: %w", err)
	}
	return nil
}

// checkUndone ends an install that Windows would put beside another version. The
// package runs it only when Windows found none to replace. Windows looks for them
// before it undoes an upgrade that was cut off, which puts the replaced version back
// on record. The next try finds that version.
func checkUndone(s setup) error {
	// One that cannot be read is no reason to stop, or every later try would end here
	// too. checkVersions says it.
	versions, _ := s.versions(s.UpgradeCode)
	for _, version := range versions {
		// Windows never finds the same version either, so a later try would end here too.
		if version != s.Version {
			return errUndone
		}
	}
	return nil
}
