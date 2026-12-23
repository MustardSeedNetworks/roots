// SPDX-License-Identifier: BUSL-1.1

package update

// TestDataDirTrust lets the black-box tests trust their own temporary
// directory.
var TestDataDirTrust = testDataDirTrust

// SetOneByOne makes u move entries where it could swap directories.
func SetOneByOne(u *Updater) { u.oneByOne = true }

// SetVerifyDir makes u judge its service directories with verify, as if it
// updated a Windows service.
func SetVerifyDir(u *Updater, verify func(dir string) error) { u.verifyDir = verify }

// SetAfterStep calls fn after each change a rollback by u makes.
func SetAfterStep(u *Updater, fn func()) { u.AfterStep = fn }
