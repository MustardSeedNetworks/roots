// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import (
	"errors"
	"io"
	"time"
)

// newServiceController has nothing to control outside Windows: the .deb,
// .rpm and macOS installs restart their service through systemd or launchd.
func newServiceController(string) serviceController { return nil }

// sinceBoot is only asked where the packages have no other way to keep the repeated run away
// from the start of the computer.
var sinceBoot = func() time.Duration { return afterBoot }

func settleLeftUpgrade(string, io.Writer) error { return nil }

func systemDirectory() (string, error) { return "", errors.ErrUnsupported }
