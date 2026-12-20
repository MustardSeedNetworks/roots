// SPDX-License-Identifier: BUSL-1.1

//go:build !darwin && !windows

package openurl

import "context"

func open(context.Context, string) error { return ErrUnsupported }
