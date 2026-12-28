// SPDX-License-Identifier: BUSL-1.1

package update

// systemState is on the same volume as /usr/local, so the state still goes live
// in one step from there.
const systemState = "/var/db"

// keptBack is what APFS counts as free and gives to nobody, of a disk of total bytes. It is
// written down nowhere. Measured on macOS 27.4, once a disk took no more byte: 10 MB of
// 480 MB, 30 of 1500, 32 of 4000 and 32 of 12000. This is a little more than each. It is left
// out on other file systems of macOS too, where it only asks for that much too much.
func keptBack(total uint64) uint64 { return min(total/45, 33<<20) }
