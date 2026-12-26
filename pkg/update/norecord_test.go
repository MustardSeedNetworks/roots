// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"os"
	"path/filepath"
	"testing"
)

// The mark that the older data are back is damaged, and before the updater runs again a
// release has started on them and saved something. The undoing may begin anew, but what was
// saved is live, or kept where the outcome says.
func TestUndoingAgainKeepsWhatWasSavedInBetween(t *testing.T) {
	for _, running := range []string{"0.28.0", "0.29.0"} {
		t.Run(running, func(t *testing.T) {
			f := failingUpdate(t)
			var restored []string
			cutWhen(t, f, func() bool {
				var err error
				restored, err = filepath.Glob(filepath.Join(filepath.Dir(f.dataDir), ".widget-update-*", "restored.json"))
				return err == nil && len(restored) == 1
			})
			if err := os.WriteFile(restored[0], nil, 0o600); err != nil {
				t.Fatal(err)
			}
			f.installByHand(t, running, "saved in between")
			_, err := f.updater.Run(t.Context())
			if f.read(t, "installed") != "v0.28.0" || f.unfinished() {
				t.Errorf("Run = %v, and %s is on, unfinished = %v", err, f.read(t, "installed"), f.unfinished())
			}
			kept := filepath.Join(filepath.Dir(f.dataDir), replacedData)
			if live := f.read(t, "widget.db"); live != "saved in between" && !holdsSaved(kept, "saved in between") {
				t.Errorf("Run = %v; %q is live, and what was saved is not in %s", err, live, kept)
			}
		})
	}
}
