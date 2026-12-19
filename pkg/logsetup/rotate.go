// SPDX-License-Identifier: BUSL-1.1

package logsetup

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/natefinch/lumberjack.v2"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// Log files are owner-only: they hold addresses, usernames and request detail.
const (
	logDirMode  os.FileMode = 0o700
	logFileMode os.FileMode = 0o600
)

// Rotation bounds a log file. The numbers are the product's policy.
type Rotation struct {
	// MaxSizeMB is the size at which the file is rotated.
	MaxSizeMB int
	// MaxBackups is how many rotated files are kept; 0 keeps all of them.
	MaxBackups int
	// MaxAgeDays is how long a rotated file is kept; 0 keeps it regardless.
	MaxAgeDays int
	// Compress gzips rotated files.
	Compress bool
	// Trust, when set, creates the file through [securedir.OpenFile], which
	// refuses a link at the file and a directory that is not private: for a
	// service whose installer secured the log directory (the Windows service
	// account). The directory must then exist. When nil, a missing directory
	// is created owner-only and an existing one is left as the operator set
	// it, so a log path under /var/log never changes /var/log.
	Trust *securedir.Options
}

// RotatingFile creates the log file at path, owner-only, and returns a writer
// that appends to it and rotates it by rot. The file is created here rather
// than on the first write, so a location the daemon cannot write fails at
// startup instead of on the first log line, and lumberjack never creates the
// directory itself (it would make it world-readable). Rotated files keep the
// file's owner-only mode.
func RotatingFile(path string, rot Rotation) (*lumberjack.Logger, error) {
	if err := createLogFile(path, rot.Trust); err != nil {
		return nil, err
	}
	return &lumberjack.Logger{
		Filename:   path,
		MaxSize:    rot.MaxSizeMB,
		MaxBackups: rot.MaxBackups,
		MaxAge:     rot.MaxAgeDays,
		Compress:   rot.Compress,
	}, nil
}

func createLogFile(path string, trust *securedir.Options) error {
	const flag = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	var file *os.File
	var err error
	if trust != nil {
		file, err = securedir.OpenFile(path, flag, *trust)
	} else {
		if err = os.MkdirAll(filepath.Dir(path), logDirMode); err != nil {
			return fmt.Errorf("create log directory: %w", err)
		}
		file, err = os.OpenFile(path, flag, logFileMode)
	}
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("close log file: %w", err)
	}
	return nil
}
