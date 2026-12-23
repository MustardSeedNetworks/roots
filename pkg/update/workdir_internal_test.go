// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStateSizeLeavesOutWhatIsNotCopied(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dataDir, "logs"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int{"db": 1000, "logs/big": 5000, "list.json": 300} {
		if err := os.WriteFile(filepath.Join(dataDir, name), make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := stateSize(dataDir, []string{"logs", "list.json"}); err != nil || got != 1000 {
		t.Errorf("stateSize = %d, %v; want 1000", got, err)
	}
}
