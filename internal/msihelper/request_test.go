// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requestIn has an update wait in dir, beside another file.
func requestIn(t *testing.T, dir ...string) string {
	t.Helper()
	path := filepath.Join(makeDir(t, dir...), updateRequest)
	writeFile(t, path)
	return path
}

func TestARemovalDropsTheUpdateThatWaits(t *testing.T) {
	for name, below := range map[string][]string{
		"no data":                  nil,
		"in the product's folder":  {"."},
		"in the folder data of it": {"data"},
		"in both":                  {".", "data"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, out := setupTest(t)
			var waiting []string
			for _, dir := range below {
				waiting = append(waiting, requestIn(t, s.data, dir))
			}
			if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
				t.Fatalf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
			}
			for _, path := range waiting {
				dir := filepath.Dir(path)
				if isThere(path) || !isThere(filepath.Join(dir, "file")) || !strings.Contains(out.String(), "waited in "+dir+"\n") {
					t.Errorf("%s: still there %t, says %s", dir, isThere(path), out)
				}
			}
			out.Reset()
			if err := dropRequest(s); err != nil || !strings.Contains(out.String(), "No update waited in "+s.data+" or ") {
				t.Errorf("the second time: %v, says %s", err, out)
			}
		})
	}
}

// What stays is named, and does not keep the other one from going.
func TestARequestThatStaysIsNamed(t *testing.T) {
	for name, spoil := range map[string]func(t *testing.T, dir string){
		"an empty folder": func(t *testing.T, dir string) {
			t.Helper()
			if err := os.Mkdir(filepath.Join(dir, updateRequest), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"others can change it": func(t *testing.T, dir string) {
			t.Helper()
			writeFile(t, filepath.Join(dir, updateRequest))
			letOthersChange(t, dir)
		},
		"a link to nowhere": func(t *testing.T, dir string) {
			t.Helper()
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			link(t, dir+"-elsewhere", dir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := setupTest(t)
			goes := requestIn(t, s.data)
			below := makeDir(t, s.data, "data")
			spoil(t, below)
			if err := dropRequest(s); err != nil || isThere(goes) || !isThere(below) ||
				!strings.Contains(mustFind(t, s).Left["DiscardSettings"], "wait in "+below+" (") {
				t.Errorf("dropRequest = %v, the other one there %t, left %v", err, isThere(goes), mustFind(t, s).Left)
			}
			if err := os.RemoveAll(below); err != nil {
				t.Fatal(err)
			}
			if err := dropRequest(s); err != nil || len(mustFind(t, s).Left) != 0 {
				t.Errorf("once it is gone: %v, left %v", err, mustFind(t, s).Left)
			}
		})
	}
}

// A link in the place of the request goes itself, and not what it leads to.
func TestDroppingARequestFollowsNoLink(t *testing.T) {
	s, _, _ := setupTest(t)
	makeDir(t, s.data)
	elsewhere := makeDir(t, filepath.Dir(s.data), "elsewhere")
	link(t, elsewhere, filepath.Join(s.data, updateRequest))
	if err := dropRequest(s); err != nil || isThere(filepath.Join(s.data, updateRequest)) || !isThere(filepath.Join(elsewhere, "file")) {
		t.Errorf("dropRequest = %v, left %v", err, mustFind(t, s).Left)
	}
}
