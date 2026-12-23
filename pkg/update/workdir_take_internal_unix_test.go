// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// oldFolder is an updater whose place is on the file system of placeOn, and an
// update that 0.76.0 left unfinished beside its data.
func oldFolder(t *testing.T, homeOn, placeOn string) (u *Updater, dir string) {
	t.Helper()
	temp := func(on string) string {
		dir, err := os.MkdirTemp(on, "update-test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
		return dir
	}
	home := temp(homeOn)
	u = &Updater{Product: Product{Name: "widget"}, DataDir: filepath.Join(home, "data"), place: temp(placeOn)}
	dir = filepath.Join(home, u.stagingPrefix()+"OLD")
	folder(t, dir, "genuine")
	return u, dir
}

func letGroupIn(t *testing.T, dir string) {
	t.Helper()
	if err := unix.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
}

func folder(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(dir, attemptName), attempt{From: "1.2.0", To: "1.3.0"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "content"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// eachPlace runs test with the place on the data's own file system and, where
// this host has one to use, on another.
func eachPlace(t *testing.T, test func(t *testing.T, homeOn, placeOn string)) {
	t.Run("same file system", func(t *testing.T) { test(t, t.TempDir(), t.TempDir()) })
	t.Run("another file system", func(t *testing.T) {
		const memory = "/dev/shm"
		place := t.TempDir()
		var a, b unix.Stat_t
		if unix.Stat(memory, &a) != nil || unix.Stat(place, &b) != nil || a.Dev == b.Dev {
			t.Skip("this host has no second file system to use")
		}
		test(t, memory, place)
	})
}

func TestTakeOldFolder(t *testing.T) {
	eachPlace(t, func(t *testing.T, homeOn, placeOn string) {
		u, dir := oldFolder(t, homeOn, placeOn)
		if err := u.takeOldFolders(); err != nil {
			t.Fatal(err)
		}
		work, _, found := u.cutShortUpdate()
		if got, err := os.ReadFile(filepath.Join(work, "content")); !found || err != nil || string(got) != "genuine" {
			t.Errorf("found %v in the place: %q, %v", found, got, err)
		}
		if exists(dir) || exists(filepath.Join(u.place, ".widget-moving")) {
			t.Error("something of it stayed behind")
		}
	})
}

// The folder that was judged is the one that arrives, whatever has its name by
// then: after it was found, and after it was opened.
func TestServiceAccountCannotSwapAnOldFolder(t *testing.T) {
	swaps := map[string]func(t *testing.T, dir, forged string){
		"a link": func(t *testing.T, dir, forged string) {
			if err := os.Symlink(forged, dir); err != nil {
				t.Fatal(err)
			}
		},
		"another directory": func(t *testing.T, dir, forged string) {
			if err := os.Rename(forged, dir); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, swap := range swaps {
		t.Run(name, func(t *testing.T) {
			eachPlace(t, func(t *testing.T, homeOn, placeOn string) {
				u, dir := oldFolder(t, homeOn, placeOn)
				forged := filepath.Join(filepath.Dir(dir), "forged")
				folder(t, forged, "forged")
				if os.Geteuid() == 0 {
					for _, path := range []string{forged, filepath.Join(forged, attemptName)} {
						if err := os.Chown(path, 61001, 61001); err != nil {
							t.Fatal(err)
						}
					}
				} else { // Without root both are this account's, so the mode tells them apart.
					letGroupIn(t, forged)
				}
				found, err := u.oldFolders()
				if err != nil || len(found) != 1 {
					t.Fatalf("found %v, %v", found, err)
				}

				open, err := u.openOldFolder(dir)
				if err != nil {
					t.Fatal(err)
				}
				defer open.Close()
				if err = os.Rename(dir, dir+".aside"); err != nil {
					t.Fatal(err)
				}
				swap(t, dir, forged)

				if err = u.takeFolder(dir); err == nil {
					t.Error("it took what was put there after the folder was found")
				}
				to := filepath.Join(u.place, filepath.Base(dir))
				if exists(to) {
					t.Fatal("the forged folder arrived")
				}
				// And after it was opened: the copy is of the open folder.
				if err = u.carryFolder(open, dir, to); err != nil {
					t.Fatal(err)
				}
				if got, readErr := os.ReadFile(filepath.Join(to, "content")); string(got) != "genuine" {
					t.Errorf("the copy holds %q, %v", got, readErr)
				}
			})
		})
	}
}

// The mark is read from the directory that was judged, never through a link.
func TestReadPrivateFollowsNoLink(t *testing.T) {
	u, dir := oldFolder(t, t.TempDir(), t.TempDir())
	link := filepath.Join(filepath.Dir(dir), u.stagingPrefix()+"LINK")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	var a attempt
	if err := readPrivate(link, attemptName, u.DataDirTrust, &a); err == nil {
		t.Error("it read a mark through a link")
	}
	letGroupIn(t, dir)
	if err := readPrivate(dir, attemptName, u.DataDirTrust, &a); err == nil {
		t.Error("it read a mark in a directory others can enter")
	}
}
