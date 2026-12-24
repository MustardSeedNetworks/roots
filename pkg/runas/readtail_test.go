// SPDX-License-Identifier: BUSL-1.1

package runas_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/runas"
)

func TestReadTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.log")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		from, limit int64
		want        string
	}{
		{0, 100, "0123456789"}, {4, 100, "456789"}, {4, 2, "89"}, {10, 100, ""}, {0, 0, ""},
		{11, 100, "0123456789"}, {11, 3, "789"}, // it was longer before
	} {
		if got, end, err := runas.ReadTail(path, c.from, c.limit); err != nil || string(got) != c.want || end != 10 {
			t.Errorf("after %d, at most %d: %q, %d, %v; want %q, 10", c.from, c.limit, got, end, err, c.want)
		}
	}
	for _, bad := range [][2]int64{{-1, 1}, {0, -1}} {
		if _, _, err := runas.ReadTail(path, bad[0], bad[1]); err == nil {
			t.Errorf("after %d, at most %d: no error", bad[0], bad[1])
		}
	}
	if _, _, err := runas.ReadTail(path+".1", 0, 1); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
	if _, _, err := runas.ReadTail(filepath.Dir(path), 0, 1); !errors.Is(err, runas.ErrNotServiceFile) {
		t.Errorf("a folder: %v", err)
	}
}
