// SPDX-License-Identifier: BUSL-1.1

package update

// TestDataDirTrust lets the black-box tests trust their own temporary
// directory.
var TestDataDirTrust = testDataDirTrust

// SetAfterStep calls fn after each change a rollback by u makes.
func SetAfterStep(u *Updater, fn func()) { u.afterStep = fn }
