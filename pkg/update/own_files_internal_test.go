// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
)

// A name that is missing in ownFiles would count as the product's data.
func TestOwnFilesNamesEveryOne(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	constant, found := regexp.MustCompile(`(?m)^(?:const)?\s*\w+\s+= "(update-[a-z.-]+)"`), 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, match := range constant.FindAllStringSubmatch(string(source), -1) {
			found++
			if !isOwnFile(match[1]) || !isOwnFile(match[1]+fileformat.UnreadMark+"20261227T080000Z") {
				t.Errorf("%s: %s is not in ownFiles", name, match[1])
			}
		}
	}
	if found != len(ownFiles) {
		t.Errorf("found %d names in the source, and ownFiles has %d", found, len(ownFiles))
	}
	for _, name := range []string{SettingsName, "update-plan.json", "update-status.json.old"} {
		if isOwnFile(name) {
			t.Errorf("%s counts as the updater's own", name)
		}
	}
}
