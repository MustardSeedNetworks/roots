// SPDX-License-Identifier: BUSL-1.1

package instance_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/instance"
)

// Whatever else has the lock file's name is refused and left as it is.
func TestOnlyALockFileIsTaken(t *testing.T) {
	const content = "not a lock file, and longer than the record the holder writes into one: 0123456789\n"
	for name, plant := range map[string]func(lockPath, victim string) error{
		"link out of the directory": func(lockPath, victim string) error { return os.Symlink(victim, lockPath) },
		"hard link":                 func(lockPath, victim string) error { return os.Link(victim, lockPath) },
		"link within the directory": func(lockPath, _ string) error {
			beside := filepath.Join(filepath.Dir(lockPath), "state")
			if err := os.WriteFile(beside, []byte(content), 0o600); err != nil {
				return err
			}
			return os.Symlink("state", lockPath)
		},
		"directory": func(lockPath, _ string) error { return os.Mkdir(lockPath, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			dir, victim := filepath.Join(base, "data"), filepath.Join(base, "victim")
			if err := errors.Join(os.Mkdir(dir, 0o700), os.WriteFile(victim, []byte(content), 0o600)); err != nil {
				t.Fatal(err)
			}
			lockPath := filepath.Join(dir, instance.LockFileName)
			if err := plant(lockPath, victim); err != nil {
				t.Skipf("this account cannot make one here: %v", err)
			}

			if lock, err := instance.Acquire(dir); !errors.Is(err, instance.ErrNotLockFile) {
				t.Errorf("Acquire = %v, %v; want ErrNotLockFile", lock, err)
			}
			if _, held, err := instance.Probe(dir); held || !errors.Is(err, instance.ErrNotLockFile) {
				t.Errorf("Probe = held %v, %v; want ErrNotLockFile", held, err)
			}
			for _, path := range []string{victim, filepath.Join(dir, "state")} {
				got, err := os.ReadFile(path)
				if err == nil && string(got) != content {
					t.Errorf("%s was written to: %q", path, got)
				}
			}
		})
	}
}

// A link to nothing must not make a file where it points.
func TestALinkToNothingMakesNoFile(t *testing.T) {
	base := t.TempDir()
	dir, target := filepath.Join(base, "data"), filepath.Join(base, "made")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, instance.LockFileName)); err != nil {
		t.Skipf("this account cannot make links: %v", err)
	}
	if _, err := instance.Acquire(dir); !errors.Is(err, instance.ErrNotLockFile) {
		t.Errorf("Acquire = %v, want ErrNotLockFile", err)
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a file was made through the link: %v", err)
	}
}
