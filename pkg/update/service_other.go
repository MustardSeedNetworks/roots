// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import "context"

// newServiceController has nothing to control outside Windows: the .deb,
// .rpm and macOS installs restart their service through systemd or launchd.
func newServiceController(string) serviceController { return nil }

// StartWindowsTask has nothing to do outside Windows: a systemd path unit or a
// launchd WatchPaths job starts the verb when a request is written.
func StartWindowsTask(context.Context, string) error { return nil }
