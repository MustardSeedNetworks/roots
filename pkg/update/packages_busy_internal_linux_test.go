// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A process sees that its own file was replaced the way dpkg and rpm do it.
func TestAProgramSeesThatItWasReplaced(t *testing.T) {
	const child = "UPDATE_TEST_REPLACE_PROGRAM"
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv(child) != "" {
		if new(Updater).programReplaced() {
			t.Error("it counts as replaced at once")
		}
		if err = os.Rename(exe+".new", exe); err != nil {
			t.Fatal(err)
		}
		if !new(Updater).programReplaced() {
			t.Error("the new file was not noticed")
		}
		return
	}
	copied := filepath.Join(t.TempDir(), "widget")
	for _, name := range []string{copied, copied + ".new"} {
		if out, copyErr := exec.CommandContext(t.Context(), "cp", exe, name).CombinedOutput(); copyErr != nil {
			t.Fatalf("%v\n%s", copyErr, out)
		}
	}
	cmd := exec.CommandContext(t.Context(), copied, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), child+"=1")
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		t.Errorf("%v\n%s", runErr, out)
	}
}
