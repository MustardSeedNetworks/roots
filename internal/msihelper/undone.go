// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var errUndone = errors.New("nothing was installed, because Windows has just undone " +
	"an earlier upgrade that was interrupted. Start this installer again to finish")

// entry is one version on Windows' record.
type entry struct {
	product string // its product code, a GUID in braces
	version string
}

// foundCodes is what WIX_UPGRADE_DETECTED holds.
var foundCodes = regexp.MustCompile(`^(?:\{[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12}\}(?:;|$))*$`)

// checkVersions fails if [checkUndone] will not see every version, or not which ones the
// package replaces. The package goes on to that all the same, and its log says so.
func checkVersions(p Product, s system, found string) error {
	if !foundCodes.MatchString(found) {
		return fmt.Errorf("%q does not list product codes", found)
	}
	if _, err := s.versions(p.UpgradeCode); err != nil {
		return fmt.Errorf("another version may be installed that could not be read: %w", err)
	}
	return nil
}

// checkUndone ends an install that Windows would put beside another version. The
// package replaces the versions in found, by their product codes. Windows looks for
// them before it undoes an upgrade that was cut off, which puts the version from before
// that back on record. The next try finds that one.
//
// It returns errUndone or nil: whenever this step fails, the package shows that text.
func checkUndone(p Product, s system, found string) error {
	// What cannot be read is no reason to stop, or every later try would end here too.
	// checkVersions says it.
	if !foundCodes.MatchString(found) {
		return nil
	}
	replaced := strings.Split(strings.ToUpper(found), ";")
	installed, _ := s.versions(p.UpgradeCode)
	for _, e := range installed {
		// Windows never finds the same version, so a later try would end here too.
		if e.version != p.Version && !slices.Contains(replaced, strings.ToUpper(e.product)) {
			return errUndone
		}
	}
	return nil
}
