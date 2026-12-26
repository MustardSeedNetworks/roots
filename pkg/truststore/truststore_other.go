// SPDX-License-Identifier: BUSL-1.1

//go:build !linux && !darwin && !windows

package truststore

import "context"

func installPlatform(_ context.Context, _ string, _ certData) (Result, error) {
	return Result{}, ErrUnsupportedPlatform
}

func uninstallPlatform(_ context.Context, _ string, _ certData) (Result, error) {
	return Result{}, ErrUnsupportedPlatform
}

func trustedPlatform(_ context.Context, _, _ string) ([]certData, []string, error) {
	return nil, nil, ErrUnsupportedPlatform
}
