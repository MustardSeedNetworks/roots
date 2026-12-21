// SPDX-License-Identifier: BUSL-1.1

// Package update installs a newer product release in place: the mechanism
// behind each product's update verb, Settings toggle and update notice.
//
// The contract (msn-owner-decisions §29, §34 and §36) is on by default, from
// GitHub releases: the daemon looks for a newer release and shows it, with its
// changelog, and an administrator installs it. Installing unattended is its
// own opt-in, and Off is the air-gapped choice; the first-run wizard records
// it ([SaveSetupChoice]) and Settings changes it. Every update connection
// passes [CalloutGate] (pkg/callout): before first-run setup is complete, or
// while updates are off, no part of the product makes an update request. The
// daemon, which runs unprivileged, only looks up releases (Checker) and writes
// the settings and install requests. A privileged verb, run by a root-owned
// timer or path trigger, verifies a release offline with pkg/release, copies
// the state directory, installs it with the method that owns the running
// binary, and rolls back to the verified previous release if the new one is
// not healthy (Updater). It keeps the previous release and state as a
// rollback point, which an administrator's rollback request restores. Only a
// newer release is ever installed, except by that request, and never while
// the product's run lock is held.
//
// [CLI] is the privileged verb itself: flag checks, the privilege check, the
// mode change, the scheduled run and the manual install. Product policy stays
// in each product: its Product (names and paths), its flag parsing and exit
// codes, what holds the run lock, how its health is read, and the words of its
// output ([Messages]).
package update
