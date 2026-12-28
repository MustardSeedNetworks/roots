// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

var widget = Product{
	Name: "The Widget", Version: "1.2.3-rc.1+4", Service: "msihelper-test", Program: "widget.exe",
	Data: "Widget", ServiceDirs: []string{"data", "logs"}, BackupDir: "backups",
	UpgradeCode: "5B0E7C1D-94F2-4A68-8D3B-C2E1A70F6B95",
	UpdateTask:  "Widget Update", UpdateTaskArgs: "update --scheduled",
	BootTask: "Widget Update after start", BootTaskArgs: "update --settle",
}

func encoded(t *testing.T, p Product) string {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func encode(text string) string { return base64.StdEncoding.EncodeToString([]byte(text)) }

func TestDecode(t *testing.T) {
	if p, err := Decode(encode(encoded(t, widget))); err != nil || !reflect.DeepEqual(p, widget) {
		t.Errorf("Decode = %+v, %v", p, err)
	}
	changed := func(change func(p *Product)) string {
		p := widget
		change(&p)
		return encode(encoded(t, p))
	}
	if _, err := Decode(changed(func(p *Product) { p.BootTaskArgs = "--version" })); err != nil {
		t.Errorf("arguments that begin with dashes: %v", err)
	}
	for name, encoded := range map[string]string{
		"not set by the build": "",
		"not base64":           "{}",
		"unknown field":        encode(`{"name":"P","version":"1","service":"P","path":"C:\\"}`),
		"no version":           changed(func(p *Product) { p.Version = "" }),
		"a path":               changed(func(p *Product) { p.Name = `..\P` }),
		"dots":                 changed(func(p *Product) { p.Version = ".." }),
		"a key":                changed(func(p *Product) { p.Service = `P\Parameters` }),
		"a program elsewhere":  changed(func(p *Product) { p.Program = `C:\widget.exe` }),
		"data elsewhere":       changed(func(p *Product) { p.Data = ".." }),
		"a service elsewhere":  changed(func(p *Product) { p.ServiceDirs = []string{"data", `..\data`} }),
		"an unnamed folder":    changed(func(p *Product) { p.ServiceDirs = []string{""} }),
		"backups elsewhere":    changed(func(p *Product) { p.BackupDir = ".." }),
		"no upgrade code":      changed(func(p *Product) { p.UpgradeCode = "" }),
		"a code in braces":     changed(func(p *Product) { p.UpgradeCode = "{" + p.UpgradeCode + "}" }),
		"a task's command":     changed(func(p *Product) { p.BootTaskArgs = "update & format" }),
	} {
		if p, err := Decode(encoded); err == nil {
			t.Errorf("%s: Decode = %+v, want an error", name, p)
		}
	}
}

func TestMainRefusesWhatIsNoStep(t *testing.T) {
	product := encode(encoded(t, widget))
	for _, args := range [][]string{nil, {"Place", "elsewhere"}, {"CheckUndone"}, {`C:\Windows`}, {""}} {
		var out strings.Builder
		if code := Main(product, args, &out); code != 1 || !strings.Contains(out.String(), "step") {
			t.Errorf("Main(%q) = %d, %q", args, code, out.String())
		}
	}
}

// programs is a stand-in for Program Files, and exe for the program in the package.
func programs(t *testing.T) (dir, exe string) {
	t.Helper()
	temp := trustedDir(t)
	dir = filepath.Join(temp, "programs")
	if err := securedir.Ensure(dir, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(temp, "MSI1.tmp")
	if err := os.WriteFile(exe, []byte("program"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, exe
}

func TestPlaceAndDrop(t *testing.T) {
	parent, exe := programs(t)
	older := Product{Name: "P", Version: "1"}.folder(parent)
	newer := Product{Name: "P", Version: "2"}.folder(parent)
	var out strings.Builder
	for _, dir := range []string{older, newer} {
		if err := place(dir, exe, &out); err != nil {
			t.Fatal(err)
		}
		if err := securedir.Verify(dir, securedir.Options{Files: []string{programName}}); err != nil {
			t.Error(err)
		}
	}
	if out.Len() != 0 {
		t.Errorf("a first install says %q", out.String())
	}
	for range 2 { // the installer can ask again
		if err := drop(older); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(older); !os.IsNotExist(err) {
		t.Errorf("after drop: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(newer, programName)); string(got) != "program" {
		t.Errorf("the other version's program: %q, %v", got, err)
	}
}

func TestPlaceReplacesWhatACutOffInstallLeft(t *testing.T) {
	parent, exe := programs(t)
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	if err := place(dir, exe, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{programName: "pro", "task.xml": "<Task"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	if err := place(dir, exe, &out); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, programName)); string(got) != "program" {
		t.Errorf("program = %q, %v", got, err)
	}
	if entries, err := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("entries = %v, %v", entries, err)
	}
	if !strings.Contains(out.String(), "cut off") {
		t.Errorf("out = %q", out.String())
	}
}

func TestPlaceLeavesNothingWhenItCannotCopy(t *testing.T) {
	parent, exe := programs(t)
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	if err := place(dir, exe+".missing", &strings.Builder{}); err == nil {
		t.Error("place without a program succeeded")
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Errorf("the folder stayed: %v", err)
	}
}

func TestALinkInTheWayIsRefusedAndLeftAlone(t *testing.T) {
	parent, exe := programs(t)
	elsewhere := filepath.Join(filepath.Dir(parent), "elsewhere")
	kept := filepath.Join(elsewhere, "kept")
	if err := securedir.Ensure(elsewhere, securedir.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := Product{Name: "P", Version: "1"}.folder(parent)
	link(t, elsewhere, dir)
	if err := place(dir, exe, &strings.Builder{}); err == nil {
		t.Error("place followed a link")
	}
	if err := drop(dir); err == nil {
		t.Error("drop followed a link")
	}
	if entries, err := os.ReadDir(elsewhere); len(entries) != 1 || err != nil {
		t.Errorf("behind the link: %v, %v", entries, err)
	}
}
