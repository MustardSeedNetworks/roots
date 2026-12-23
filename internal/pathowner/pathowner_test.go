// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package pathowner_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/internal/pathowner"
)

func trusted(uid int) bool { return uid == 0 || uid == os.Geteuid() }

func TestWalk(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return base + "/" + name }
	for name, mode := range map[string]os.FileMode{
		"own": 0o700, "own/deeper": 0o700, "shared": 0o770, "sticky": 0o777 | os.ModeSticky, "sticky/own": 0o700,
	} {
		if err := errors.Join(os.MkdirAll(at(name), 0o700), os.Chmod(at(name), mode)); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		"absolute": at("own"), "relative": "own/../own", "loop": "loop", "up": "own/deeper",
	} {
		if err := os.Symlink(target, at(link)); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]pathowner.Reach{
		"own/deeper":        {Last: at("own/deeper")},
		"own/missing/under": {Last: at("own")},
		"absolute/deeper":   {Last: at("own/deeper")},
		"relative/deeper":   {Last: at("own/deeper")},
		// The directory above where the link leads, not above the link.
		"up/..":         {Last: at("own")},
		"up/../deeper":  {Last: at("own/deeper")},
		"sticky/own/..": {Last: base},
		"shared/any":    {Last: base, Shared: at("shared"), Entry: at("shared"), Rest: "any"},
		"sticky":        {Last: base},
		"sticky/own":    {Last: at("sticky/own")},
	} {
		if got, err := pathowner.Walk(at(path), trusted); err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", path, got, err, want)
		}
	}
	if _, err = pathowner.Walk(at("loop"), trusted); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("a loop: %v", err)
	}
}

func TestWalkStopsAtAnotherAccount(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the test's own files are root's")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := pathowner.Walk(base, func(uid int) bool { return uid == 0 })
	if err != nil || got.Owner == nil || got.Owner.UID != os.Geteuid() || got.Shared != "" ||
		filepath.Join(got.Entry, got.Rest) != base {
		t.Errorf("got %+v, %v; want it to stop at this account", got, err)
	}
}
