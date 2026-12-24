// SPDX-License-Identifier: BUSL-1.1

package hostservice_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/hostservice"
)

func TestCheckDataDir(t *testing.T) {
	own, other := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(own, link); err != nil {
		t.Fatal(err)
	}
	service := hostservice.Service{Unit: "widget.service", Label: "com.widget", DataDir: own}

	t.Setenv("XPC_SERVICE_NAME", "com.widget")
	for _, dir := range []string{own, own + "/", link} {
		if err := service.CheckDataDir(dir); err != nil {
			t.Errorf("the service in %s: %v", dir, err)
		}
	}
	for _, dir := range []string{other, filepath.Join(other, "missing"), "."} {
		err := service.CheckDataDir(dir)
		if !errors.Is(err, hostservice.ErrMovedData) || !strings.Contains(err.Error(), "mount the disk at "+own) {
			t.Errorf("the service in %s: %v, want it refused with the way out", dir, err)
		}
	}

	t.Chdir(other)
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = service.CheckDataDir("."); err == nil || !strings.Contains(err.Error(), "its data is in "+here+",") {
		t.Errorf("the service in its working directory: %v, want it named", err)
	}

	t.Setenv("XPC_SERVICE_NAME", "com.widget.update")
	if err := service.CheckDataDir(other); err != nil {
		t.Errorf("another program in %s: %v", other, err)
	}
}
