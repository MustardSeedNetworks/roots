// SPDX-License-Identifier: BUSL-1.1

package securedir_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/securedir/securedirtest"
)

// The service's directory is private, in one that everybody can list, as under
// ProgramData.
func TestAUserWithoutRightsHasTheirOwnDirectory(t *testing.T) {
	securedirtest.WithoutAdministratorsRights(t, func() string {
		service := filepath.Join(securedir.SharedDir(t), "service")
		if err := os.Mkdir(service, 0o700); err != nil {
			t.Fatal(err)
		}
		securedir.SetDACL(t, service, "D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
		return service
	}, func(service string) {
		if _, err := os.Stat(service); err != nil {
			t.Errorf("the directory above does not show it: %v", err)
		}
		for _, own := range []string{t.TempDir(), filepath.Join(t.TempDir(), "new")} {
			if securedir.MayBeSameFile(own, service) {
				t.Errorf("their own directory %s counts as the service's", own)
			}
		}
		if _, err := securedir.SameFile(t.TempDir(), service); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("SameFile = %v, want no permission", err)
		}
	})
}

// Commands look at the directories above the one they are given.
func TestAUserWithoutRightsCanListWhatIsAboveTheirTempDir(t *testing.T) {
	securedirtest.WithoutAdministratorsRights(t, func() string { return "" }, func(string) {
		for dir := t.TempDir(); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if _, err := os.ReadDir(dir); err != nil {
				t.Error(err)
			}
		}
	})
}
