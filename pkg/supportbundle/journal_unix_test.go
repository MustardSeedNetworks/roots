// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package supportbundle

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

// The account of a service owns its directory, so it can write a record there
// that names any other. Root, running a command beside the service, must not
// follow it.
func TestAServiceAccountsRecordLeadsOnlyIntoItsDirectories(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const service = 12345
	install := newInstall(t)
	dirs := map[string]string{}
	for _, name := range []string{"config", "data"} {
		resolved, err := filepath.EvalSymlinks(filepath.Join(install, name))
		if err != nil {
			t.Fatal(err)
		}
		dirs[name] = resolved
	}
	staged := ".app.db.restore-" + random26
	if err := os.WriteFile(filepath.Join(dirs["data"], staged), []byte("planted"), 0o600); err != nil {
		t.Fatal(err)
	}
	recordOf(t, dirs["config"], record{Dirs: []string{".", dirs["data"]}, Files: []recordFile{{
		Dir: 1, Name: "app.db", Staged: staged, Aside: ".app.db.pre-restore-" + random26, Existed: true,
	}}})
	give := func(paths ...string) {
		for _, path := range paths {
			if err := os.Lchown(path, service, service); err != nil {
				t.Fatal(err)
			}
		}
	}
	give(dirs["config"])
	before := filesUnder(t, install)
	// The service can also give a file of root's the record's name.
	for _, writer := range []string{"root", "the service"} {
		if writer != "root" {
			give(filepath.Join(dirs["config"], recordInstall))
		}
		if err := Recover(dirs["config"]); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("Recover = %v with a record of %s, want a refusal: the directory is root's", err, writer)
		}
		if got := filesUnder(t, install); !maps.Equal(got, before) {
			t.Errorf("the refusal changed the files to %v", got)
		}
	}

	give(dirs["data"], filepath.Join(dirs["data"], staged), filepath.Join(dirs["data"], "app.db"))
	if err := Recover(dirs["config"]); err != nil {
		t.Fatalf("Recover = %v, and both directories are the service's", err)
	}
	info, err := os.Lstat(filepath.Join(dirs["data"], "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	if uid, _, _ := ownerOf(info); uid != service {
		t.Errorf("the restored file belongs to uid %d, want the service's %d", uid, service)
	}
}

// Recover would refuse to finish such a restore, so it does not begin.
func TestARestoreAcrossAServiceAccountAndRootDoesNotBegin(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	install := newInstall(t)
	if err := os.Lchown(filepath.Join(install, "config"), 12345, 12345); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app.json", "keyring"} {
		if err := os.Lchown(filepath.Join(install, "config", name), 12345, 12345); err != nil {
			t.Fatal(err)
		}
	}
	if err := restoreAll(t, install); !errors.Is(err, ErrUnsafeTarget) {
		t.Errorf("Commit = %v, want a refusal: the data directory is root's", err)
	}
	if got := filesUnder(t, install); !maps.Equal(got, filesBefore) {
		t.Errorf("the refusal left %v", got)
	}
}
