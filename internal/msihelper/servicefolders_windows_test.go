// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/windowstest"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/servicefiles"
)

// leftByHand writes a file as a program does that this administrator runs by hand.
func leftByHand(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(filepath.Base(path)), 0o600); err != nil {
		t.Fatal(err)
	}
	windowstest.Give(t, path, "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;"+user.User.Sid.String()+")")
}

func TestWhatACommandLeftIsRepaired(t *testing.T) {
	for _, p := range []Product{{}, {BackupDir: "data"}, {ServiceDirs: []string{"data"}}} {
		first := strings.Join(p.ServiceDirs, "")
		t.Run(first+","+p.BackupDir, func(t *testing.T) {
			dir := serviceData(t)
			own := filepath.Join(dir, first)
			if err := securedir.Ensure(filepath.Join(own, "certs"), securedir.Options{}); err != nil {
				t.Fatal(err)
			}
			files := []string{
				filepath.Join(own, p.BackupDir, "backup.tar.gz"),
				filepath.Join(own, "certs", "server.crt"), filepath.Join(own, "certs", "server.key"),
			}
			for _, file := range files {
				leftByHand(t, file)
			}
			if err := securedir.Verify(own, securedir.Options{}); err == nil {
				t.Fatal("the service accepts what the command left; the test shows nothing")
			}
			var out strings.Builder
			if err := checkFolders(setup{Product: p, data: dir, out: &out}); err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				if !strings.Contains(out.String(), filepath.Base(file)) {
					t.Errorf("%s was not said to be repaired: %s", file, &out)
				}
			}
			if err := securedir.Verify(own, securedir.Options{}); err != nil {
				t.Errorf("the service still refuses it: %v", err)
			}
			if data, err := os.ReadFile(files[0]); err != nil || string(data) != "backup.tar.gz" {
				t.Errorf("the backup is now %q (%v)", data, err)
			}
		})
	}
}

// A program without raised rights could have written it, so nobody but the administrator
// can say that it is right.
func TestNoOtherFileIsRepaired(t *testing.T) {
	dir := serviceData(t)
	leftByHand(t, filepath.Join(dir, "update.json"))
	err := checkFolders(setup{data: dir, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), "update.json") || !strings.Contains(err.Error(), "\n") {
		t.Errorf("%v; want update.json refused, with what to do about it", err)
	}
	if securedir.Verify(dir, securedir.Options{}) == nil {
		t.Error("the file was repaired")
	}
}

func TestALinkIsRefused(t *testing.T) {
	dir := serviceData(t)
	link(t, trustedDir(t), filepath.Join(dir, "elsewhere"))
	err := checkFolders(setup{data: dir, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), servicefiles.LinkAdvice) {
		t.Errorf("%v; want the link refused, with what to do about it", err)
	}
}

// letAccountsChange is the folder's access after somebody gave it to accounts, which the
// files in it do not have.
func letAccountsChange(t *testing.T, dir, account string) {
	t.Helper()
	windowstest.Give(t, dir, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)(A;;0x1301bf;;;"+account+")")
	if securedir.Verify(dir, securedir.Options{}) == nil {
		t.Fatal("the folder is right already; the test shows nothing")
	}
}

func TestAnAdministratorsAccessToTheFolderIsTakenBack(t *testing.T) {
	for _, dirs := range [][]string{nil, {"data", "certs"}} {
		data := serviceData(t)
		folder := data
		if len(dirs) > 0 {
			folder = filepath.Join(data, dirs[1])
		}
		letAccountsChange(t, folder, windowstest.AnotherAdministrator(t))
		if err := checkFolders(setup{Product: Product{ServiceDirs: dirs}, data: data, out: &strings.Builder{}}); err != nil {
			t.Error(err)
		}
		if err := securedir.Verify(folder, securedir.Options{}); err != nil {
			t.Errorf("the service still refuses it: %v", err)
		}
	}
}

// Anybody could have put something there. A refusal leaves the folder as it was.
func TestAFolderThatUsersCanChangeIsRefusedAndLeft(t *testing.T) {
	dir := serviceData(t)
	letAccountsChange(t, dir, "BU")
	before := access(t, dir)
	err := checkFolders(setup{data: dir, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), "nothing was installed") {
		t.Errorf("%v; want the folder refused", err)
	}
	if after := access(t, dir); after != before {
		t.Errorf("the access was %s and is %s", before, after)
	}
}

func access(t *testing.T, dir string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	return sd.String()
}

// An administrator can keep the data on another disk.
func TestTheDataBehindAnAdministratorsLink(t *testing.T) {
	data := serviceData(t)
	at := filepath.Join(serviceData(t), "moved")
	link(t, data, at)
	leftByHand(t, filepath.Join(data, "certs", "server.key"))
	s := setup{data: at, out: &strings.Builder{}}
	if err := checkFolders(s); err != nil {
		t.Errorf("a file that a command left: %v", err)
	}
	if err := securedir.Verify(data, securedir.Options{}); err != nil {
		t.Errorf("the service still refuses it: %v", err)
	}
	leftByHand(t, filepath.Join(data, "update.json"))
	if err := checkFolders(s); err == nil || !strings.Contains(err.Error(), "update.json") {
		t.Errorf("%v; want update.json refused", err)
	}
}

// Program Files hands down an entry for whoever makes something in it.
func TestALinkInAFolderThatIsNotPrivateIsRefused(t *testing.T) {
	at := filepath.Join(trustedDir(t), "Data")
	link(t, serviceData(t), at)
	err := checkFolders(setup{data: at, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), "is a link that trusted principals do not exclusively control") {
		t.Errorf("%v; want the link refused", err)
	}
}
