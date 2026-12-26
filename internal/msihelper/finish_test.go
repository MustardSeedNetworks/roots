// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// finishTest finishes, and returns what the user can read then.
func finishTest(t *testing.T, s setup) string {
	t.Helper()
	if err := finish(s); err != nil {
		t.Fatal(err)
	}
	if isThere(s.own) {
		t.Error("the installer's own folder is still there")
	}
	programs := filepath.Dir(s.own)
	text, err := os.ReadFile(s.leftFile(programs))
	reported := s.reportLeft(programs)
	if (err == nil) != (reported != nil) || err == nil && !strings.Contains(reported.Error(), s.leftFile(programs)) {
		t.Errorf("the file: %v, but reported %v", err, reported)
	}
	return string(text)
}

func TestFinishNamesWhatStayed(t *testing.T) {
	s, f, _ := setupTest(t)
	f.service = ""
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	again := func(left ...string) {
		t.Helper()
		if err = place(s.own, exe, &strings.Builder{}); err != nil {
			t.Fatal(err)
		}
		for i, text := range left {
			if err = s.leave([]string{"Untrust", "PurgeData"}[i], text); err != nil {
				t.Fatal(err)
			}
		}
	}
	again("a certificate", "the data")
	text := finishTest(t, s)
	if !strings.HasPrefix(text, s.Name+" "+s.Version+" was removed on 2") || !strings.HasSuffix(text, "the data\r\n\r\na certificate\r\n") {
		t.Errorf("the file has %q", text)
	}
	if len(f.events) != 1 || !strings.Contains(f.events[0], "a certificate") {
		t.Errorf("events = %q", f.events)
	}
	again()
	if text = finishTest(t, s); text != "" {
		t.Errorf("after a clean removal it has %q", text)
	}
	if text = finishTest(t, s); !strings.Contains(text, "did not all run (the first one did not)") {
		t.Errorf("without the installer's own folder it has %q", text)
	}
	again("a certificate")
	f.service = filepath.Join(s.data, "gone.exe") // Windows still lists the service
	if text = finishTest(t, s); !strings.HasSuffix(text, "a certificate\r\n") {
		t.Errorf("while a program has the removed service open, it has %q", text)
	}
	again("a certificate")
	f.service = exe
	if text = finishTest(t, s); text != "" {
		t.Errorf("after an install it has %q", text)
	}
}

func TestAnUninstallFinishesAfterTheInstallThatWasCutOff(t *testing.T) {
	s, f, _ := setupTest(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = place(s.own, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	f.service = ""
	if err = finishInstall(s); err != nil || !isThere(s.own) {
		t.Fatalf("the install that was cut off: %v, the folder is there: %t", err, isThere(s.own))
	}
	if text := finishTest(t, s); text != "" {
		t.Errorf("the uninstall left %q", text)
	}
	if err = place(s.own, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	f.service = exe
	if err = finishInstall(s); err != nil || isThere(s.own) {
		t.Errorf("an install: %v, the folder is there: %t", err, isThere(s.own))
	}
}

func TestUntrustUndoneSaysWhatToRun(t *testing.T) {
	s, _, out := setupTest(t)
	if err := errors.Join(find(s), untrustUndone(s)); err != nil || strings.Contains(out.String(), "install-ca") {
		t.Errorf("without a certificate: %v, says %s", err, out)
	}
	if err := s.change(func(f *findings) { f.Certificates = []string{"one"} }); err != nil {
		t.Fatal(err)
	}
	if err := untrustUndone(s); err != nil || !strings.Contains(out.String(), s.Program+`" install-ca again`) {
		t.Errorf("err %v, says %s", err, out)
	}
}
