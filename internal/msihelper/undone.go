// SPDX-License-Identifier: BUSL-1.1

package msihelper

import "errors"

var errUndone = errors.New("nothing was installed, because Windows has just undone " +
	"an earlier upgrade that was interrupted. Start this installer again to finish")

// checkUndone ends an install that Windows would put beside another version. The
// package runs it only when Windows found none to replace. Windows looks for them
// before it undoes an upgrade that was cut off, which puts the replaced version back
// on record. The next try finds that version.
func checkUndone(s setup) error {
	versions, err := s.versions(s.UpgradeCode)
	if err != nil {
		// To stop here would stop every later try too.
		if err = s.report(s.Service, "The installer could not check for other versions: "+err.Error()); err != nil {
			s.say("%v", err)
		}
		return nil
	}
	for _, version := range versions {
		// Windows never finds the same version either, so a later try would end here too.
		if version != s.Version {
			return errUndone
		}
	}
	return nil
}
