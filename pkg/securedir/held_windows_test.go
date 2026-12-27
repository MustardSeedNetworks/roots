// SPDX-License-Identifier: BUSL-1.1

package securedir

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSavesWaitForAReader(t *testing.T) {
	for name, save := range map[string]func(path string, opts Options) error{
		"WriteFile": func(path string, opts Options) error {
			return WriteFile(path, []byte("new"), opts)
		},
		"ReplaceFile": func(path string, _ Options) error {
			return ReplaceFile(path, nil, func(w io.Writer) error {
				_, err := w.Write([]byte("new"))
				return err
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, opts := filepath.Join(t.TempDir(), "data"), userOpts(t)
			if err := Ensure(dir, opts); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "settings.json")
			if err := WriteFile(path, []byte("old"), opts); err != nil {
				t.Fatal(err)
			}
			reader, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			time.AfterFunc(300*time.Millisecond, func() { _ = reader.Close() })
			if err = save(path, opts); err != nil {
				t.Fatal(err)
			}
			if took := time.Since(began); took < 300*time.Millisecond {
				t.Errorf("took %s, so the reader was not in the way and this shows nothing", took)
			}
			if got, readErr := os.ReadFile(path); readErr != nil || string(got) != "new" {
				t.Errorf("read %q, %v", got, readErr)
			}
		})
	}
}

// A file that [OpenFile] reads is replaced at once, and the reader keeps what it opened.
func TestWriteFileDoesNotWaitForOpenFile(t *testing.T) {
	dir, opts := filepath.Join(t.TempDir(), "data"), userOpts(t)
	if err := Ensure(dir, opts); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	if err := WriteFile(path, []byte("old"), opts); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenFile(path, os.O_RDONLY, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err = WriteFile(path, []byte("new"), opts); err != nil {
		t.Fatal(err)
	}
	if got, readErr := io.ReadAll(reader); readErr != nil || string(got) != "old" {
		t.Errorf("the reader has %q, %v", got, readErr)
	}
	if got, readErr := os.ReadFile(path); readErr != nil || string(got) != "new" {
		t.Errorf("read %q, %v", got, readErr)
	}
}
