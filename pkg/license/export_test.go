// SPDX-License-Identifier: BUSL-1.1

package license

// CurrentUserTrust lets the external tests trust the account running them,
// as a per-user state directory under t.TempDir() needs on Windows.
var CurrentUserTrust = currentUserTrust
