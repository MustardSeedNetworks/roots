// SPDX-License-Identifier: BUSL-1.1

//go:build !windows

package supportbundle

import (
	"os"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

func rename(dir *os.Root, from, to string) error { return dir.Rename(from, to) }

func syncDir(dir *os.Root, name string) error { return atomicfile.SyncDir(dir, name) }

// checkWriter accepts any record: what counts is who can put one there, which
// checkReach asks.
func checkWriter(*os.File) error { return nil }
