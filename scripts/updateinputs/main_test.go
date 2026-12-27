// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A small module with the shape of this one: the program uses pkg/update, that uses
// pkg/used and another module, and nothing uses pkg/other.
var files = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.26\n\nrequire (\n\texample.com/dep v1.0.0\n\texample.com/tool v1.0.0\n)\n\n" +
		"replace example.com/dep => ./dep\n\nreplace example.com/tool => ./tool\n",
	"dep/go.mod":                            "module example.com/dep\n\ngo 1.26\n",
	"dep/dep.go":                            "package dep\n",
	"tool/go.mod":                           "module example.com/tool\n\ngo 1.26\n",
	"tool/tool.go":                          "package tool\n",
	"pkg/update/testdata/killtest/main.go":  "package main\n\nimport _ \"example.com/m/pkg/update\"\n\nfunc main() {}\n",
	"pkg/update/update.go":                  "package update\n\nimport (\n\t_ \"embed\"\n\n\t_ \"example.com/dep\"\n\t_ \"example.com/m/pkg/used\"\n)\n\n//go:embed note.txt\nvar note string\n",
	"pkg/update/note.txt":                   "note\n",
	"pkg/update/update_windows.go":          "package update\n",
	"pkg/update/update_darwin.go":           "package update\n",
	"pkg/update/update_linux.go":            "package update\n",
	"pkg/update/records_test.go":            "package update\n",
	"pkg/update/update_test.go":             "package update\n",
	"pkg/used/used.go":                      "package used\n",
	"pkg/used/README.md":                    "used\n",
	"pkg/other/other.go":                    "package other\n\nimport _ \"example.com/tool\"\n",
	"docs/update-recovery.md":               "steps\n",
	"docs/other.md":                         "other\n",
	"scripts/recovery-steps.sh":             "#\n",
	"scripts/test-update-kill.sh":           "#\n",
	"scripts/test-update-recovery-macos.sh": "#\n",
	".github/workflows/ci.yml":              "#\n",
	".github/.release-please-manifest.json": "{}\n",
}

func TestWhatAChangeRuns(t *testing.T) {
	more := func(names ...string) map[string]string {
		change := map[string]string{}
		for _, name := range names {
			change[name] = files[name] + "\n"
			if strings.HasSuffix(name, ".go") {
				change[name] = files[name] + "\n// more\n"
			}
		}
		return change
	}
	const cutOff, recovery, both, neither = "cut-off", "recovery", "cut-off recovery", ""
	for name, c := range map[string]struct {
		change map[string]string // "" deletes the file
		queue  string
		pr     string
	}{
		"the updater":                      {more("pkg/update/update.go"), both, recovery},
		"a file built into it":             {more("pkg/update/note.txt"), both, recovery},
		"a package it uses":                {more("pkg/used/used.go"), both, recovery},
		"the test program":                 {more("pkg/update/testdata/killtest/main.go"), both, recovery},
		"a file for Linux":                 {more("pkg/update/update_linux.go"), cutOff, neither},
		"a file for macOS":                 {more("pkg/update/update_darwin.go"), recovery, recovery},
		"a file for Windows":               {more("pkg/update/update_windows.go"), neither, neither},
		"a new file":                       {map[string]string{"pkg/used/new.go": "package used\n"}, both, recovery},
		"a file less":                      {map[string]string{"pkg/update/update_linux.go": ""}, cutOff, neither},
		"a package nothing uses":           {more("pkg/other/other.go"), neither, neither},
		"documents only":                   {more("docs/other.md", "pkg/used/README.md"), neither, neither},
		"tests only":                       {more("pkg/update/update_test.go"), neither, neither},
		"the test that runs beside it":     {more("pkg/update/records_test.go"), cutOff, neither},
		"the recovery steps":               {more("docs/update-recovery.md"), both, recovery},
		"the script that prints the steps": {more("scripts/recovery-steps.sh"), both, recovery},
		"the script for Linux":             {more("scripts/test-update-kill.sh"), cutOff, cutOff},
		"the script for macOS":             {more("scripts/test-update-recovery-macos.sh"), recovery, recovery},
		"the workflow":                     {more(".github/workflows/ci.yml"), both, both},
		"a release":                        {more(".github/.release-please-manifest.json"), both, neither},
		"a module it uses":                 {map[string]string{"go.mod": strings.Replace(files["go.mod"], "dep v1.0.0", "dep v1.1.0", 1)}, both, recovery},
		"a module it does not use":         {map[string]string{"go.mod": strings.Replace(files["go.mod"], "tool v1.0.0", "tool v1.1.0", 1)}, neither, neither},
		"the version of Go":                {map[string]string{"go.mod": strings.Replace(files["go.mod"], "go 1.26", "go 1.26.0", 1)}, both, recovery},
		// It uses pkg/other from this change on, without anybody naming it anywhere.
		"a package it did not use before": {map[string]string{
			"pkg/used/used.go": "package used\n\nimport _ \"example.com/m/pkg/other\"\n"}, both, recovery},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			before, now := tree(t, nil), tree(t, c.change)
			for event, want := range map[string]string{"merge_group": c.queue, "pull_request": c.pr} {
				got, err := decide(t.Context(), event, slices.Collect(maps.Keys(c.change)), before, now, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				var runs []string
				if got.cutOff {
					runs = append(runs, cutOff)
				}
				if got.recovery {
					runs = append(runs, recovery)
				}
				if strings.Join(runs, " ") != want {
					t.Errorf("%s runs %q, want %q", event, runs, want)
				}
			}
		})
	}
}

func TestWhatCannotBeReadIsNoReasonToSkip(t *testing.T) {
	t.Parallel()
	whole := tree(t, nil)
	broken := tree(t, map[string]string{"pkg/update/update.go": "package update\n\nimport _ \"example.com/m/pkg/gone\"\n"})
	if _, err := decide(t.Context(), "merge_group", nil, whole, broken, io.Discard); err == nil {
		t.Error("a program that cannot be read now is not reported")
	}
	if got, err := decide(t.Context(), "merge_group", nil, broken, whole, io.Discard); err != nil || got != (answer{true, true}) {
		t.Errorf("after a base that cannot be read: %+v, %v", got, err)
	}
	for _, event := range []string{"push", ""} {
		if _, err := decide(t.Context(), event, nil, whole, whole, io.Discard); err == nil {
			t.Errorf("event %q is not reported", event)
		}
	}
	for _, base := range []string{"", "no-such-commit"} {
		if _, err := compare(t.Context(), "merge_group", base); err == nil {
			t.Errorf("base %q is not reported", base)
		}
	}
}

// The files the tests read besides the program are named by hand, so each must be there.
func TestTheNamedFilesExist(t *testing.T) {
	t.Parallel()
	for _, name := range append(slices.Concat(cutOffFiles, recoveryFiles), releaseManifest) {
		if _, err := os.Stat(filepath.Join("../..", name)); err != nil {
			t.Error(err)
		}
	}
	found, err := sources(t.Context(), "../..", "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pkg/update/update.go", "pkg/release/trusted_root.json", "module golang.org/x/crypto", "go"} {
		if found[name] == "" {
			t.Errorf("%s does not count among %d inputs", name, len(found))
		}
	}
	for name := range maps.Keys(found) {
		if strings.HasSuffix(name, "_test.go") {
			t.Errorf("%s counts", name)
		}
	}
}

// tree writes the module, with a change to it, into a folder of its own.
func tree(t *testing.T, change map[string]string) string {
	t.Helper()
	root := t.TempDir()
	all := maps.Clone(files)
	maps.Copy(all, change)
	for name, content := range all {
		if content == "" {
			continue
		}
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
