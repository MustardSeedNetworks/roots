// SPDX-License-Identifier: BUSL-1.1

package update

// systemState is on the same volume as /usr/local, so the state still goes live
// in one step from there.
const systemState = "/var/db"
