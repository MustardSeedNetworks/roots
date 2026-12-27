// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update_test

import (
	"os"
	"path/filepath"
	"testing"
)

// linkedFolder makes a folder and a link to it that an administrator could have made.
func linkedFolder(t *testing.T) (link, folder string) {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root, whose links alone are followed")
	}
	folder, link = filepath.Join(t.TempDir(), "widget"), filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(folder, 0o750); err != nil {
		t.Fatal(err)
	}
	makeLink(t, link, folder)
	return link, folder
}

func makeLink(t *testing.T, link, folder string) {
	t.Helper()
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
}

// spoilLink lets another account change where link leads.
var spoilLink = map[string]func(t *testing.T, link, folder string){
	"the service's own link": func(t *testing.T, link, _ string) {
		t.Helper()
		if err := os.Lchown(link, 1, 1); err != nil {
			t.Fatal(err)
		}
	},
	"others can change the link": func(t *testing.T, link, _ string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(link))
	},
	"others can change the target": func(t *testing.T, _, folder string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(folder))
	},
}
