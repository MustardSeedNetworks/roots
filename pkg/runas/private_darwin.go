// SPDX-License-Identifier: BUSL-1.1

package runas

// keepPrivate has nothing to do: macOS lets nobody but root trace a process that
// has changed its user.
func keepPrivate() error { return nil }
