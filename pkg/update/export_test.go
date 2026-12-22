// SPDX-License-Identifier: BUSL-1.1

package update

// TestDataDirTrust lets the black-box tests trust their own temporary
// directory.
var TestDataDirTrust = testDataDirTrust

// SetOneByOne makes u move entries where it could swap directories.
func SetOneByOne(u *Updater) { u.oneByOne = true }

// SetAfterStep calls fn after each change a rollback by u makes.
func SetAfterStep(u *Updater, fn func()) { u.AfterStep = fn }
