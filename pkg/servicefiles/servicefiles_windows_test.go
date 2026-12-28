// SPDX-License-Identifier: BUSL-1.1

package servicefiles_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/httpserver"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/servicefiles"
)

// startedByHand is a service's data folder after a daemon that this administrator
// ran by hand made its certificate there. It returns the certificate folder and the
// certificate.
func startedByHand(t *testing.T) (dir string, cert []byte) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("the test process is not an elevated administrator")
	}
	if err := securedir.OwnFilesAsAdministrators(); err != nil {
		t.Fatal(err)
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(programData, "roots-certs-"+rand.Text())
	t.Cleanup(func() { _ = os.RemoveAll(data) })
	if err = securedir.Ensure(data, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(data, "certs")
	certPath, keyPath := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
	if _, err = httpserver.EnsureCertificate(nil, certPath, keyPath, httpserver.CertOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = securedir.Verify(data, securedir.Options{}); err == nil {
		t.Fatal("the service accepts what the hand start left; the test shows nothing")
	}
	cert, err = os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	return dir, cert
}

// layout is that of a service that keeps its certificates in certs, in its data folder.
func layout(certs string) servicefiles.Layout {
	data := filepath.Dir(certs)
	return servicefiles.Layout{Dirs: []string{data}, Backups: data, Certs: certs}
}

// guest is the Guest account every Windows has.
func guest(t *testing.T) string {
	t.Helper()
	name, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	machine, _, _, err := windows.LookupSID("", name)
	if err != nil {
		t.Fatal(err)
	}
	return machine.String() + "-501"
}

func TestRestore(t *testing.T) {
	for _, who := range []string{"this administrator", "another administrator"} {
		t.Run(who, func(t *testing.T) {
			dir, cert := startedByHand(t)
			certPath, keyPath := filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key")
			if who == "another administrator" {
				other := windowstest.AnotherAdministrator(t)
				windowstest.Give(t, keyPath, "D:P(A;;FA;;;SY)(A;;RC;;;BA)(A;;FA;;;"+other+")")
				windowstest.Give(t, certPath, "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"+other+")")
				windowstest.Give(t, dir, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;OICI;FA;;;"+other+")")
				windowstest.DropBackupPrivileges(t)
				if _, err := os.ReadFile(keyPath); err == nil {
					t.Fatal("this administrator can read the key; the test shows nothing")
				}
			}
			restored, err := layout(dir).Restore()
			want := []string{"certs", `certs\server.crt`, `certs\server.key`}
			if err != nil || !slices.Equal(restored, want) {
				t.Fatalf("Restore = %v, %v; want %v", restored, err, want)
			}
			if err = securedir.Verify(filepath.Dir(dir), securedir.Options{}); err != nil {
				t.Errorf("the service still refuses it: %v", err)
			}
			descriptor, err := windows.GetNamedSecurityInfo(keyPath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
			if err != nil {
				t.Fatal(err)
			}
			if got := windowstest.GrantedACEs(t, descriptor); !slices.Equal(got, []string{"S-1-5-18 0x1f01ff", "S-1-5-32-544 0x20000"}) {
				t.Errorf("the key grants %v; want SYSTEM alone to have it", got)
			}
			if after, readErr := os.ReadFile(certPath); readErr != nil || !bytes.Equal(after, cert) {
				t.Errorf("the certificate changed (%v)", readErr)
			}
			windowstest.DropBackupPrivileges(t)
			if restored, err = layout(dir).Restore(); err != nil || restored != nil {
				t.Errorf("second Restore = %v, %v; want nothing to do", restored, err)
			}
		})
	}
}

// Somebody who is no administrator could have made what is there up.
func TestRestoreRefusesAnybodyElse(t *testing.T) {
	dir, _ := startedByHand(t)
	windowstest.Give(t, filepath.Join(dir, "server.crt"), "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"+guest(t)+")")
	restored, err := layout(dir).Restore()
	if !errors.Is(err, securedir.ErrUnsafeAccess) || !strings.Contains(err.Error(), "server.crt") {
		t.Errorf("Restore: %v; want the certificate refused", err)
	}
	if want := []string{"certs", `certs\server.key`}; !slices.Equal(restored, want) {
		t.Errorf("restored %v; want %v", restored, want)
	}
}

func TestRestoreWithoutCertificates(t *testing.T) {
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(programData, "roots-absent-"+rand.Text(), "certs")
	if restored, err := layout(dir).Restore(); err != nil || restored != nil {
		t.Errorf("Restore = %v, %v; want nothing to do", restored, err)
	}
}

// The commands that make a link the administrators' own help where the whole folder is a
// link. The service refuses one further down whoever owns it.
func TestRestoreHasCommandsOnlyForALinkThatTheServiceFollows(t *testing.T) {
	dir, _ := startedByHand(t)
	link := filepath.Join(filepath.Dir(dir), "link")
	for _, args := range [][]string{
		{"cmd", "/c", "mklink", "/J", link, dir},
		{"icacls", link, "/grant", "*" + guest(t) + ":F", "/L"},
	} {
		if out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	for name, tc := range map[string]struct {
		layout   servicefiles.Layout
		commands bool
	}{
		"the service's folder": {servicefiles.Layout{Dirs: []string{link}, Backups: dir, Certs: dir}, true},
		"the backups":          {servicefiles.Layout{Backups: link, Certs: dir}, false},
		"the certificates":     {servicefiles.Layout{Backups: dir, Certs: link}, false},
	} {
		_, err := tc.layout.Restore()
		if !errors.Is(err, securedir.ErrReparsePoint) || !strings.Contains(err.Error(), link) {
			t.Errorf("%s: %v; want the link refused by name", name, err)
		}
		if got := strings.Contains(servicefiles.Advice(err), "icacls"); got != tc.commands {
			t.Errorf("%s: the advice has commands: %v; want %v\n%s", name, got, tc.commands, servicefiles.Advice(err))
		}
	}
}
