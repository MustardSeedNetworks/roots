// SPDX-License-Identifier: BUSL-1.1

package fileformat_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

const limit = 1000

func privateFile(t *testing.T) fileformat.Private {
	t.Helper()
	dir, err := securedir.Canonical(filepath.Join(t.TempDir(), "data"), securedir.Options{})
	if err == nil {
		err = securedir.Ensure(dir, securedir.Options{})
	}
	if err != nil {
		t.Fatal(err)
	}
	return fileformat.Private{Format: second, Path: filepath.Join(dir, "a.json"), Limit: limit}
}

func beside(t *testing.T, p fileformat.Private) []string {
	t.Helper()
	found, err := filepath.Glob(p.Path + fileformat.UnreadMark + "*")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestPrivateFile(t *testing.T) {
	t.Parallel()
	p := privateFile(t)
	if err := p.Read(&settings{}); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Read = %v", err)
	}
	for _, name := range []string{"first", "second"} {
		if err := p.Write(settings{name}); err != nil {
			t.Fatal(err)
		}
		var got settings
		if err := p.Read(&got); err != nil || got.Name != name {
			t.Errorf("Read = %+v, %v, want %s", got, err, name)
		}
	}
	for n, name := range []string{"third", "in the same second"} {
		if kept, err := p.Replace(&settings{name}); err != nil || kept.Err != nil || len(beside(t, p)) != n+1 {
			t.Errorf("Replace = %+v, %v, kept %q", kept, err, beside(t, p))
		}
	}
	if err := p.Write(&settings{"pointer"}); err != nil {
		t.Errorf("Write of a pointer = %v", err)
	}
	for _, none := range []any{nil, (*settings)(nil)} {
		if err := p.Write(none); err == nil {
			t.Error("wrote nothing at all")
		}
	}
	if err := securedir.Verify(filepath.Dir(p.Path), securedir.Options{}); err != nil {
		t.Errorf("no service starts on that: %v", err)
	}
}

func TestReplacingWhatIsNotThere(t *testing.T) {
	t.Parallel()
	p := privateFile(t)
	if kept, err := p.Replace(settings{"new"}); err != nil || kept != (fileformat.Kept{}) {
		t.Errorf("Replace = %+v, %v", kept, err)
	}
	p.Path = filepath.Join(filepath.Dir(p.Path), "missing", "a.json")
	if _, err := p.Replace(settings{"new"}); err == nil {
		t.Error("replaced in a directory that is not there")
	}
}

func TestAPrivateFileNeedsALimit(t *testing.T) {
	t.Parallel()
	p := privateFile(t)
	p.Limit = 0
	_, err := p.Replace(settings{"new"})
	if p.Read(&settings{}) == nil || p.Write(settings{"new"}) == nil || err == nil {
		t.Error("used without a limit")
	}
	if _, err = os.Lstat(p.Path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("there is a file: %v", err)
	}
}

// Others can change the directory, so what is in it is not even read.
func TestReplacingInAnOpenDirectory(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a mode opens nothing there")
	}
	p := privateFile(t)
	content(`{"format":3}`)(t, p.Path)
	open := fs.FileMode(0o777)
	if err := os.Chmod(filepath.Dir(p.Path), open); err != nil {
		t.Fatal(err)
	}
	if kept, err := p.Replace(settings{"new"}); !errors.Is(err, securedir.ErrUnsafeAccess) || kept != (fileformat.Kept{}) {
		t.Errorf("Replace = %+v, %v", kept, err)
	}
	if data, err := os.ReadFile(p.Path); err != nil || string(data) != `{"format":3}` || len(beside(t, p)) != 0 {
		t.Errorf("not left alone: %q, %v, %q", data, err, beside(t, p))
	}
}

// Whatever cannot be read stays as it is until somebody asks for it to be replaced.
func TestAPrivateFileThatCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		put  func(t *testing.T, path string)
		want error
		kept bool
	}{
		"later":     {content(`{"format":3,"name":"old"}`), fileformat.ErrNewer, true},
		"damaged":   {content(`{"format":2,"na`), fileformat.ErrUnreadable, true},
		"no number": {content(`{"name":"old"}`), fileformat.ErrUnreadable, true},
		"empty":     {content(``), fileformat.ErrUnreadable, true},
		"too large": {content(`{"format":2,"name":"` + strings.Repeat("x", limit) + `"}`), fileformat.ErrUnreadable, false},
		"a link":    {link, fileformat.ErrUnreadable, false},
		"two names": {twoNames, fileformat.ErrUnreadable, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := privateFile(t)
			tc.put(t, p.Path)
			before, err := os.Lstat(p.Path)
			if err != nil {
				t.Fatal(err)
			}
			old, err := os.ReadFile(p.Path)
			if err != nil {
				t.Fatal(err)
			}

			if err = p.Read(&settings{}); !errors.Is(err, tc.want) {
				t.Errorf("Read = %v, want %v", err, tc.want)
			}
			if err = p.Write(settings{"new"}); !errors.Is(err, tc.want) {
				t.Errorf("Write = %v, want %v", err, tc.want)
			}
			if after, statErr := os.Lstat(p.Path); statErr != nil || !os.SameFile(before, after) || len(beside(t, p)) != 0 {
				t.Errorf("not left alone: %v, %q", statErr, beside(t, p))
			}
			// Windows looks the two up only when they are compared, by their path.
			if data, readErr := os.ReadFile(p.Path); readErr != nil || string(data) != string(old) {
				t.Errorf("the file is now %q, %v", data, readErr)
			}

			kept, err := p.Replace(settings{"new"})
			if err != nil || (kept.Path != "") != tc.kept || (kept.Err == nil) != tc.kept {
				t.Fatalf("Replace = %+v, %v, want a copy: %v", kept, err, tc.kept)
			}
			var got settings
			if err = p.Read(&got); err != nil || got.Name != "new" {
				t.Errorf("Read = %+v, %v", got, err)
			}
			if tc.kept {
				if data, readErr := os.ReadFile(kept.Path); readErr != nil || string(data) != string(old) {
					t.Errorf("the copy is %q, %v", data, readErr)
				}
			}
			if err = securedir.Verify(filepath.Dir(p.Path), securedir.Options{}); err != nil {
				t.Errorf("no service starts on that: %v", err)
			}
		})
	}
}

func content(s string) func(*testing.T, string) {
	return func(t *testing.T, path string) {
		t.Helper()
		if err := securedir.WriteFile(path, []byte(s), securedir.Options{}); err != nil {
			t.Fatal(err)
		}
	}
}

// A link to nothing is no missing file.
func TestALinkToNothingIsNotMissing(t *testing.T) {
	t.Parallel()
	p := privateFile(t)
	if err := os.Symlink(filepath.Join(t.TempDir(), "nothing"), p.Path); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if err := p.Read(&settings{}); !errors.Is(err, fileformat.ErrUnreadable) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read = %v", err)
	}
	if err := p.Write(settings{"new"}); !errors.Is(err, fileformat.ErrUnreadable) {
		t.Errorf("Write = %v", err)
	}
	if info, err := os.Lstat(p.Path); err != nil || info.Mode().IsRegular() {
		t.Errorf("the link is gone: %v", err)
	}
}

// elsewhere is a file outside the directory of path.
func elsewhere(t *testing.T, path string) string {
	t.Helper()
	target := filepath.Join(filepath.Dir(filepath.Dir(path)), "elsewhere")
	content(`{"format":2,"name":"old"}`)(t, target)
	return target
}

func link(t *testing.T, path string) {
	t.Helper()
	if err := os.Symlink(elsewhere(t, path), path); err != nil {
		t.Skipf("no links here: %v", err)
	}
}

func twoNames(t *testing.T, path string) {
	t.Helper()
	if err := os.Link(elsewhere(t, path), path); err != nil {
		t.Fatal(err)
	}
}

// The directory stands in the way of the new file, so nothing may be left beside it.
func TestAFailedReplacementLeavesNothing(t *testing.T) {
	t.Parallel()
	p := privateFile(t)
	if err := os.MkdirAll(filepath.Join(p.Path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if kept, err := p.Replace(settings{"new"}); err == nil || kept != (fileformat.Kept{}) {
		t.Errorf("Replace = %+v, %v", kept, err)
	}
	if _, err := os.Lstat(filepath.Join(p.Path, "x")); err != nil || len(beside(t, p)) != 0 {
		t.Errorf("not left alone: %v, %q", err, beside(t, p))
	}
}
