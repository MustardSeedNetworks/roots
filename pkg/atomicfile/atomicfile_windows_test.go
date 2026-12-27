// SPDX-License-Identifier: BUSL-1.1

package atomicfile_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/heldfile"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// read opens a new file with old in it as [os.ReadFile] does, which keeps others from
// replacing it.
func read(t *testing.T, old string) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return reader
}

func TestWriteFileWaitsForAReader(t *testing.T) {
	reader := read(t, "old")
	began := time.Now()
	time.AfterFunc(300*time.Millisecond, func() { _ = reader.Close() })
	if err := atomicfile.WriteFile(reader.Name(), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took < 300*time.Millisecond {
		t.Errorf("took %s, so the reader was not in the way and this shows nothing", took)
	}
	if got, err := os.ReadFile(reader.Name()); err != nil || string(got) != "new" {
		t.Errorf("read %q, %v", got, err)
	}
}

func TestWriteFileGivesUpOnAReaderThatStays(t *testing.T) {
	reader := read(t, "old")
	defer reader.Close()
	began := time.Now()
	if err := atomicfile.WriteFile(reader.Name(), []byte("new"), 0o600); !errors.Is(err, windows.ERROR_ACCESS_DENIED) &&
		!errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Errorf("WriteFile = %v, want that the file is in use", err)
	}
	if took := time.Since(began); took < heldfile.Moment || took > 2*heldfile.Moment {
		t.Errorf("gave up after %s, want about %s", took, heldfile.Moment)
	}
	if got, err := os.ReadFile(reader.Name()); err != nil || string(got) != "old" {
		t.Errorf("read %q, %v, want the old file", got, err)
	}
	if entries, err := os.ReadDir(filepath.Dir(reader.Name())); err != nil || len(entries) != 1 {
		t.Errorf("left %v, %v, want the old file alone", entries, err)
	}
}

// Every save goes through while the file is read all the time, and every read that gets
// the file finds one save's whole.
func TestWriteFileWhileTheFileIsRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	content := func(i int) []byte { return bytes.Repeat([]byte{byte('a' + i%26)}, 64<<10) }
	if err := atomicfile.WriteFile(path, content(0), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			got, err := os.ReadFile(path)
			if err == nil && (len(got) != 64<<10 || strings.Trim(string(got), string(got[:1])) != "") {
				t.Errorf("read a file of %d bytes that is no save's", len(got))
			}
		}
	}()
	for i := range 200 {
		if err := atomicfile.WriteFile(path, content(i), 0o600); err != nil {
			t.Errorf("save %d: %v", i, err)
		}
	}
	close(stop)
	<-stopped
}
