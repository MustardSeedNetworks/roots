// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// openAsAScannerDoes keeps others from renaming or removing path until it is closed.
func openAsAScannerDoes(t *testing.T, path string) windows.Handle {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	file, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAMarkThatIsHeldOpenIsWaitedFor(t *testing.T) {
	for name, lets := range map[string]bool{"for a moment": true, "for good": false} {
		t.Run(name, func(t *testing.T) {
			f := markedAndCut(t, notServing)
			file := openAsAScannerDoes(t, filepath.Join(f.dataDir, unansweredFile))
			closed := make(chan error, 1)
			if lets {
				time.AfterFunc(300*time.Millisecond, func() { closed <- windows.CloseHandle(file) })
			}
			err := f.answer()
			if (err == nil) != lets {
				t.Errorf("Answering = %v, want it to serve: %v", err, lets)
			}
			if !lets {
				closed <- windows.CloseHandle(file)
				if left := f.marks(t); !slices.Equal(left, []string{unansweredFile}) {
					t.Errorf("marks: %v, want the mark where it was", left)
				}
			}
			if err = <-closed; err != nil {
				t.Fatal(err)
			}
		})
	}
}
