// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package update

import (
	"errors"
	"io"
)

// newServiceController has nothing to control outside Windows: the .deb,
// .rpm and macOS installs restart their service through systemd or launchd.
func newServiceController(string) serviceController { return nil }

func settleLeftUpgrade(string, io.Writer) error { return nil }

func systemDirectory() (string, error) { return "", errors.ErrUnsupported }
