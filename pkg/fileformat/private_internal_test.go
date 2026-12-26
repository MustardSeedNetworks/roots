// SPDX-License-Identifier: BUSL-1.1

package fileformat

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The disk can fail before the new file is in its place, or after that when the directory
// is flushed. Only then is the copy all that is left of the old file.
func TestTheCopyStaysOnlyIfTheOldFileIsGone(t *testing.T) {
	t.Parallel()
	errDisk := errors.New("disk")
	for name, inPlace := range map[string]bool{"before": false, "after": true, "after the copy": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "a.json")
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			kept, err := replacePrivate(path, []byte("new"), 10, func(to string, data []byte) error {
				if name == "before" && to == path {
					return errDisk
				}
				if writeErr := os.WriteFile(to+".tmp", data, 0o600); writeErr != nil {
					return writeErr
				}
				if renameErr := os.Rename(to+".tmp", to); renameErr != nil {
					return renameErr
				}
				if (name == "after") == (to == path) {
					return errDisk
				}
				return nil
			})
			if !errors.Is(err, errDisk) || (kept.Path != "") != inPlace {
				t.Errorf("replaced: %+v, %v", kept, err)
			}
			want := "old"
			if inPlace {
				want = "new"
			}
			if data, readErr := os.ReadFile(path); readErr != nil || string(data) != want {
				t.Errorf("the file is %q, %v; want %s", data, readErr, want)
			}
			files, err := filepath.Glob(path + "*")
			if err != nil || (len(files) == 2) != inPlace {
				t.Errorf("left: %q, %v", files, err)
			}
		})
	}
}
