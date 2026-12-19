// SPDX-License-Identifier: BUSL-1.1

// Package update installs a newer product release in place: the mechanism
// behind each product's update verb, Settings toggle and update notice.
//
// The contract (msn-owner-decisions 2026-09-12 and 2026-12-14) is opt-in and
// off by default. Checking for a release and installing it automatically are
// separate opt-ins, persisted in the data directory. Every update connection
// passes [CalloutGate] (pkg/callout): before first-run setup is complete, or
// while both opt-ins are off, no part of the product makes an update request. The daemon, which runs
// unprivileged, only looks up the newest release (Checker) and writes the
// opt-in and install requests. A privileged verb, run by a root-owned timer
// or path trigger, verifies a release offline with pkg/release, copies the
// state directory, installs it with the method that owns the running binary,
// and rolls back to the verified previous release if the new one is not
// healthy (Updater). Only a newer release is ever installed, and never while
// the product's run lock is held.
//
// Product policy stays in each product: its Product (names and paths), what
// holds the run lock, and how its health is read.
package update
