// SPDX-License-Identifier: BUSL-1.1

package securedirtest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
	"github.com/MustardSeedNetworks/roots/pkg/securedir/securedirtest"
)

func TestMain(m *testing.M) { os.Exit(securedirtest.RunAdminOnly(m)) }

func TestRunAdminOnlyGivesATempDirThatVerifies(t *testing.T) {
	if err := securedir.Verify(os.TempDir(), securedir.Options{}); err != nil {
		t.Errorf("the temporary directory: %v", err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := securedir.Verify(filepath.Dir(file), securedir.Options{Files: []string{"file"}}); err != nil {
		t.Errorf("a file of a test: %v", err)
	}
	t.Logf("temporary directory: %s", os.TempDir())
}

// The temporary directory of a user, who can change everything in it.
func TestRunAdminOnlyLeavesATempDirThatOthersCanChange(t *testing.T) {
	open := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "icacls", open, "/grant", "*S-1-5-32-545:(OI)(CI)F").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v\n%s", err, out)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), program,
		"-test.run=^TestRunAdminOnlyGivesATempDirThatVerifies$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), "TMP="+open, "TEMP="+open)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	_, line, found := strings.Cut(string(out), "temporary directory: ")
	used, _, _ := strings.Cut(line, "\n")
	used = strings.TrimSpace(used)
	if !found || strings.HasPrefix(strings.ToLower(used), strings.ToLower(open)) {
		t.Errorf("the tests ran in %q, which others can change", used)
	}
	if _, err = os.Stat(used); !os.IsNotExist(err) {
		t.Errorf("%s is still there after the tests: %v", used, err)
	}
	if left, err := os.ReadDir(open); err != nil || len(left) != 0 {
		t.Errorf("left in the first directory: %v, %v", left, err)
	}
}
