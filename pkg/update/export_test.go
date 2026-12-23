// SPDX-License-Identifier: BUSL-1.1

package update

import "os"

// TestDataDirTrust lets the black-box tests trust their own temporary
// directory.
var TestDataDirTrust = testDataDirTrust

// SetOneByOne makes u move entries where it could swap directories.
func SetOneByOne(u *Updater) { u.oneByOne = true }

// SetVerifyDir makes u judge its service directories with verify, as if it
// updated a Windows service.
func SetVerifyDir(u *Updater, verify func(dir string) error) { u.verifyDir = verify }

// SetNoExchange makes u's file system refuse to swap two directories.
func SetNoExchange(u *Updater) { u.noExchange = true }

// SetAfterStep calls fn after each change a rollback by u makes.
func SetAfterStep(u *Updater, fn func()) { u.AfterStep = fn }

// PlannedMoves is what a restore would move, entry by entry, out of u's data
// directory and in from ready.
func PlannedMoves(u *Updater, ready, live *os.Root) (incoming, outgoing []string, err error) {
	return u.plannedMoves(ready, live)
}
