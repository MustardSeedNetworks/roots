// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package heldfile

// Held is for Windows: elsewhere an open file can be replaced, moved and removed.
func Held(error) bool { return false }
