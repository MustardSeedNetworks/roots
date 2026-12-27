// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"path/filepath"
	"strings"
)

// VerifyProgram reports whether ordinary users can replace the program at path, for a
// service that is about to run a program it did not install itself. It fails closed as
// [Verify] does, but asks less: a program is not private, its folder may hold anything
// else, and an administrator's own account may own both, as it does after an installer
// they ran.
//
// Start the program with no more rights than it needs.
//
// Nobody else may add a file to the program's folder, replace one of the folders above
// it, or change the program or a library beside it, which Windows loads into it. A program
// that uses Cygwin also reads settings from the etc folder beside its own, so nobody else
// may change or create that one.
//
// [ErrUnsafeAccess], [ErrUntrustedOwner] and [ErrReparsePoint] mean that somebody else can
// replace it. Any other error means that it could not be checked.
//
// Windows only; elsewhere it does nothing. The path must be absolute.
func VerifyProgram(path string) error {
	_, err := VerifyProgramFor(path, "", false)
	return err
}

// VerifyProgramFor is [VerifyProgram] for a program that is to run as the account sid. Some
// installers leave a program readable for administrators only. If the account may not read
// this one, the answer is [ErrNotReadable].
//
// With allow, a program that passed is made readable instead: of the folder and of what
// Windows loads from it, whatever the account may not read yet gets one more entry that lets
// it read and start it. All other entries stay as they are. changed says whether anything
// was missing.
func VerifyProgramFor(path, sid string, allow bool) (changed bool, err error) {
	if err = requireAbs(path); err != nil {
		return false, err
	}
	if changed, err = verifyProgram(filepath.Clean(path), sid, allow); err != nil {
		return changed, &printableError{err}
	}
	return changed, nil
}

// loadedWith reports whether Windows can read the file name, which lies beside program,
// when it starts program: the program, what is named after it, such as its manifest, and
// every library.
func loadedWith(program, name string) bool {
	name = strings.ToLower(name)
	return strings.HasPrefix(name, strings.ToLower(program)) || filepath.Ext(name) == ".dll"
}
