// SPDX-License-Identifier: BUSL-1.1

package update

const systemState = "/var/lib"

// keptBack is nothing: what a file system keeps for root is not counted as free.
func keptBack(uint64) uint64 { return 0 }
