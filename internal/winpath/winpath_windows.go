// SPDX-License-Identifier: BUSL-1.1

// Package winpath asks Windows what the name of a file or folder is.
package winpath

import (
	"strings"

	"golang.org/x/sys/windows"
)

// Name calls ask with a buffer that is large enough for its answer.
func Name(ask func(buf *uint16, size uint32) (uint32, error)) (string, error) {
	size := uint32(windows.MAX_PATH)
	for {
		buf := make([]uint16, size)
		n, err := ask(&buf[0], size)
		if err != nil {
			return "", err
		}
		if n < size {
			return windows.UTF16ToString(buf), nil
		}
		size = n + 1
	}
}

// Plain is path without the prefix that turns off its interpretation.
func Plain(path string) string {
	if share, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + share
	}
	return strings.TrimPrefix(path, `\\?\`)
}
