// SPDX-License-Identifier: BUSL-1.1

package runas

import "golang.org/x/sys/unix"

// keepPrivate keeps other processes of the account from tracing this one, which
// still holds files it opened as root. The kernel does so by itself while
// fs.suid_dumpable is 0, its default. With 1 or 2, set by the administrator, a
// few instructions remain between the change of user and this call.
func keepPrivate() error { return unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0) }
