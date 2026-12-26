// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package update

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// The mark is read from the directory that was judged, never through a link.
func TestReadPrivateFollowsNoLink(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := makePrivateDir(dir, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(dir, attemptName), attempt{From: "1.2.0", To: "1.3.0"}); err != nil {
		t.Fatal(err)
	}
	link := dir + "-link"
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	var a attempt
	if err := readPrivate(dir, attemptName, securedir.Options{}, &a); err != nil {
		t.Fatal(err)
	}
	if err := readPrivate(link, attemptName, securedir.Options{}, &a); err == nil {
		t.Error("it read a mark through a link")
	}
	if err := unix.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := readPrivate(dir, attemptName, securedir.Options{}, &a); err == nil {
		t.Error("it read a mark in a directory others can enter")
	}
}
