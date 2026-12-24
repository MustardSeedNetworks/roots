// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// serviceMethod is a method that has a service to restart.
type serviceMethod struct{ *fakeMethod }

func (serviceMethod) HasService() bool { return true }

// One file of the administrator's own, as Git Bash made them, is what the
// service refuses at its next start. The account running the update is trusted
// by the updater, and must not be here.
func TestAFileOfAnotherAccountRefusesTheUpdate(t *testing.T) {
	if !windows.GetCurrentProcessToken().IsElevated() {
		if os.Getenv("CI") != "" {
			t.Fatal("CI must run this elevated: nothing else covers the check on real files")
		}
		t.Skip("needs an elevated administrator")
	}
	// As the products' main does. Git Bash gives new files to the user instead.
	if err := securedir.OwnFilesAsAdministrators(); err != nil {
		t.Fatal(err)
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(programData, "roots-update-test-"+rand.Text())
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	dataDir := filepath.Join(parent, "data")
	if err = securedir.Ensure(dataDir, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "0.28.0", "v0.29.0")
	f.dataDir, f.method.dataDir, f.updater.DataDir = dataDir, dataDir, dataDir
	f.updater.Method = serviceMethod{f.method}
	f.updater.Health = func(context.Context, string) error { return nil }
	user, err := windows.StringToSid(update.TestDataDirTrust(t).ExtraTrustedSIDs[0])
	if err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	own := func(path string, owner *windows.SID) {
		t.Helper()
		if ownErr := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
			windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil); ownErr != nil {
			t.Fatal(ownErr)
		}
	}
	installed, database := filepath.Join(dataDir, "installed"), filepath.Join(dataDir, "widget.db")
	for _, path := range []string{installed, database} {
		writeFile(t, path, "v0.28.0")
		own(path, admins)
	}
	powershell := func(command string) {
		t.Helper()
		out, runErr := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-Command",
			command+"; exit $LASTEXITCODE").CombinedOutput()
		if runErr != nil {
			t.Fatalf("%s: %v: %s", command, runErr, out)
		}
	}

	for name, spoil := range map[string]func(){
		"owner":  func() { own(database, user) },
		"access": func() { powershell("icacls '" + database + "' /grant '*S-1-1-0:(M)'") },
	} {
		spoil()
		_, err = f.updater.Run(t.Context())
		if !errors.Is(err, update.ErrServiceDir) || len(f.method.calls) > 0 {
			t.Fatalf("%s: Run = %v, calls %v; want a refusal and a service left alone", name, err, f.method.calls)
		}
		_, command, ok := strings.Cut(err.Error(), "try again: ")
		if !ok || !strings.Contains(command, database) {
			t.Fatalf("%s: the refusal has no repair for %s: %v", name, database, err)
		}
		powershell(command)
		if err = securedir.Verify(dataDir, securedir.Options{}); err != nil {
			t.Fatalf("%s: after %s: %v", name, command, err)
		}
	}
}
