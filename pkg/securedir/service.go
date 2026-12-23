// SPDX-License-Identifier: BUSL-1.1

package securedir

import "os"

// An administrator's command (setup, backup, restore, an update) works on files
// that belong to the service. What it leaves in the service's directory has to
// be the service's, or the service refuses it or cannot open it at its next
// start, and it has to read files that are kept from the administrator. The
// functions here are that part of a command.

// OwnFilesAsAdministrators makes the files this process creates belong to
// Administrators when it runs with an administrator's rights on Windows.
// Windows gives a new file the token's default owner, which is the
// administrator's own account when the shell (Git Bash) or the "default owner
// for objects created by members of the Administrators group" policy says so,
// and Verify refuses that owner. A product calls it first in main. It does
// nothing without those rights, as LocalSystem, and off Windows.
func OwnFilesAsAdministrators() error { return ownFilesAsAdministrators() }

// HandToDirOwner gives the file name in dir to dir's owner when this process is
// root and root owns the file, so a command run with sudo leaves nothing the
// service account cannot open. Anything else is left alone: another account's
// file, a link, a file with a second name, and what is not a plain file, since
// the account that owns the directory could have put it there. It does nothing
// on Windows, where a file takes its access from its directory.
func HandToDirOwner(dir *os.Root, name string) error { return handToDirOwner(dir, name) }

// EnableBackupPrivileges turns on the backup and restore privileges an elevated
// Windows token holds but leaves off. With them an administrator can read,
// rename and remove a file that denies Administrators its content (see
// [Options.ExcludeAdministrators]). A token without them is no error: only a
// file that needs them then fails, by name. It does nothing off Windows, where
// root needs no such step.
func EnableBackupPrivileges() error { return enableBackupPrivileges() }

// OpenForBackup opens the file or directory name under dir to read it, with
// [EnableBackupPrivileges]. It does not wait for the other end of a pipe that
// has taken the file's place, so a caller that lists first and opens then has to
// check what it was given.
func OpenForBackup(dir *os.Root, name string) (*os.File, error) {
	if err := enableBackupPrivileges(); err != nil {
		return nil, err
	}
	return openForBackup(dir, name)
}

// CreateKey creates name under dir, which must not exist, as a private key only
// the service can read: mode 0600 on unix, and on Windows the access control
// WriteFile gives a file with [Options.ExcludeAdministrators], attached at
// creation, so an administrator who restores a key can write it once and not
// read it back. trust is what the service checks its directory with.
func CreateKey(dir *os.Root, name string, trust Options) (*os.File, error) {
	trust.ExcludeAdministrators = true
	set, err := newTrustSet(trust)
	if err != nil {
		return nil, err
	}
	return createKey(dir, name, set)
}
