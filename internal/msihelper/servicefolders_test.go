// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// serviceData is the data folder of a service that has run, with a file in it.
func serviceData(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(trustedDir(t), "Data")
	for _, dir := range []string{dir, filepath.Join(dir, "data"), filepath.Join(dir, "certs")} {
		if err := securedir.Ensure(dir, securedir.Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := securedir.WriteFile(filepath.Join(dir, "service.db"), []byte("rows"), securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAFirstInstallHasNoFolderToCheck(t *testing.T) {
	dir := filepath.Join(trustedDir(t), "Data")
	if err := checkFolders(setup{data: dir, out: &strings.Builder{}}); err != nil {
		t.Error(err)
	}
	if _, err := os.Lstat(dir); err == nil {
		t.Error("the check made the folder")
	}
}

func TestTheServiceStartsOnGoodFolders(t *testing.T) {
	var out strings.Builder
	if err := checkFolders(setup{data: serviceData(t), out: &out}); err != nil || out.Len() > 0 {
		t.Errorf("%v, said %q", err, &out)
	}
}

// A folder that others could change may hold what they put there.
func TestFoldersThatTheServiceRefusesEndTheInstall(t *testing.T) {
	dir := serviceData(t)
	letOthersChange(t, filepath.Join(dir, "certs"))
	err := checkFolders(setup{data: dir, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), "nothing was installed") || !strings.Contains(err.Error(), "certs") {
		t.Errorf("%v; want the certificate folder refused", err)
	}
	// Another product's service starts on a folder in it, and never looks at this one.
	if err = checkFolders(setup{Product: Product{ServiceDirs: []string{"data"}}, data: dir, out: &strings.Builder{}}); err != nil {
		t.Errorf("a folder that the service does not check: %v", err)
	}
}

// A wrong name in the package would check nothing, and look as if all were well.
func TestAFolderThatIsNotThereIsNamed(t *testing.T) {
	var windows fakeSystem
	dir := serviceData(t)
	s := setup{Product: Product{ServiceDirs: []string{"data", "elsewhere"}}, system: &windows, data: dir, out: &strings.Builder{}}
	if err := checkFolders(s); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(windows.events, "\n"); !strings.Contains(got, filepath.Join(dir, "elsewhere")+" is not there") {
		t.Errorf("the event log has %q", got)
	}
}

func TestEachFolderOfTheServiceIsChecked(t *testing.T) {
	dir := serviceData(t)
	logs := filepath.Join(dir, "logs", "old")
	if err := securedir.Ensure(logs, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	letOthersChange(t, logs)
	err := checkFolders(setup{Product: Product{ServiceDirs: []string{"data", "logs"}}, data: dir, out: &strings.Builder{}})
	if err == nil || !strings.Contains(err.Error(), "logs") {
		t.Errorf("%v; want the second folder refused", err)
	}
}
