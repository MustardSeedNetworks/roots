// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A run passes over a folder with a link in it, so an update that was cut off there
// has to be told, with the link. Without the link it is finished again.
func TestALinkInTheWayOfFinishingIsNamed(t *testing.T) {
	c, u := asked(t)
	dir := staging(t, u)
	if err := os.Rename(filepath.Join(dir, disposableName), filepath.Join(dir, attemptName)); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "tokens.json")
	if err := os.Symlink(filepath.Join(t.TempDir(), "tokens.json"), link); err != nil {
		t.Skipf("no links here: %v", err)
	}
	if err := c.Run(t.Context(), Args{Scheduled: true}); err == nil {
		t.Error("--scheduled = nil with an update nobody can finish")
	}
	st, _, err := LoadStatus(u.DataDir)
	if err != nil || !strings.Contains(st.Error, link) || !strings.Contains(st.Error, "Remove that link") {
		t.Errorf("the status says %q (%v), want the link and what to do", st.Error, err)
	}
	if err = os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if !u.unfinished() {
		t.Error("without the link the update is not found")
	}
}
