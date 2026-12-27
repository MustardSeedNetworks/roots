// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package supportbundle

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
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

// The service's account cannot be told from a directory of root's that its group
// can write to, and it can put a record there all the same.
func TestAServiceAccountsWayIntoRootsDirectoryIsRefused(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	for name, mode := range map[string]os.FileMode{"its group": 0o770, "everyone": 0o777 | os.ModeSticky} {
		install := newInstall(t)
		config := filepath.Join(install, "config")
		if err := os.Chmod(config, mode); err != nil {
			t.Fatal(err)
		}
		if err := restoreAll(t, install); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("%s: Commit = %v, want a refusal", name, err)
		}
		recordOf(t, config, record{Dirs: []string{"."}, Files: []recordFile{{
			Name: "app.json", Aside: ".app.json.pre-restore-" + random26, Existed: true,
		}}})
		if err := Recover(config); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("%s: Recover = %v, want a refusal", name, err)
		}
		if err := os.Remove(filepath.Join(config, recordInstall)); err != nil {
			t.Fatal(err)
		}
		if got := filesUnder(t, install); !maps.Equal(got, filesBefore) {
			t.Errorf("%s: the refusal left %v", name, got)
		}
	}
}

// A file of root's in the service's directory is not for a restore to move or
// remove, under whichever of its names the record has it.
func TestAServiceAccountsRecordMovesNoFileOfRoots(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	const service = 12345
	staged, aside := ".app.db.restore-"+random26, ".app.db.pre-restore-"+random26
	for _, planted := range []string{"app.db", staged, aside} {
		dir := t.TempDir()
		for _, name := range []string{"app.db", staged, aside} {
			file := filepath.Join(dir, name)
			err := os.WriteFile(file, []byte(name), 0o600)
			if err == nil && name != planted {
				err = os.Lchown(file, service, service)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		recordOf(t, dir, record{Dirs: []string{"."}, Files: []recordFile{{
			Name: "app.db", Staged: staged, Aside: aside, Existed: true,
		}}})
		if err := os.Lchown(dir, service, service); err != nil {
			t.Fatal(err)
		}
		before := filesUnder(t, dir)
		if err := Recover(dir); !errors.Is(err, ErrUnsafeTarget) {
			t.Errorf("Recover = %v with %s of root's, want a refusal", err, planted)
		}
		if got := filesUnder(t, dir); !maps.Equal(got, before) {
			t.Errorf("the refusal changed the files to %v", got)
		}
	}
}

// A restore fails, and the record cannot be marked for the undoing either. The
// error says what the next start does, and it does that.
func TestARestoreThatCannotBeUndoneSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs a directory the test user cannot write to")
	}
	dir := newInstall(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		step = func() error { return nil }
		_ = errors.Join(root.Chmod("config", 0o700), root.Close())
	})
	steps := 0
	step = func() error {
		if steps++; steps < 3 {
			return nil
		}
		return errors.Join(errors.New("this step fails"), root.Chmod("config", 0o500))
	}
	if err = restoreAll(t, dir); err == nil || !strings.Contains(err.Error(), "applied at the next start") {
		t.Errorf("Commit = %v, want it to name what the next start does", err)
	}
	step = func() error { return nil }
	if err = errors.Join(root.Chmod("config", 0o700), Recover(filepath.Join(dir, "config"))); err != nil {
		t.Fatal(err)
	}
	if got := filesUnder(t, dir); !maps.Equal(got, filesAfter) {
		t.Errorf("after the next start = %v, want %v", got, filesAfter)
	}
}
