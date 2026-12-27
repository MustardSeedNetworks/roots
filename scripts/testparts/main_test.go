// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestThePartsAreTheWholeList(t *testing.T) {
	tests := names("TestOne\nTestTwo\nBenchmarkCopy\nExampleRun\nFuzzRead\nTestThree\nok  \tpkg/update\t0.1s\n")
	want := []string{"TestOne", "TestTwo", "ExampleRun", "FuzzRead", "TestThree"}
	if !slices.Equal(tests, want) {
		t.Fatalf("names = %v, want %v", tests, want)
	}
	for parts := 1; parts <= len(tests); parts++ {
		dealt, err := deal(tests, parts)
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for i, part := range dealt {
			if len(part) == 0 {
				t.Errorf("part %d of %d is empty", i+1, parts)
			}
			all = append(all, part...)
		}
		slices.Sort(all)
		if !slices.Equal(all, slices.Sorted(slices.Values(want))) {
			t.Errorf("%d parts hold %v", parts, all)
		}
	}
}

func TestAnEmptyPartIsRefused(t *testing.T) {
	for _, parts := range []int{-1, 0, 3} {
		if dealt, err := deal([]string{"TestOne", "TestTwo"}, parts); err == nil {
			t.Errorf("%d parts of two tests = %v", parts, dealt)
		}
	}
}

func TestEveryTestStartsOnce(t *testing.T) {
	out := "=== RUN   TestOne\n=== RUN   TestTwo/a_case\n--- PASS: TestOne (0.00s)\nPASS\n"
	started := startedIn([]byte(out))
	if err := onceEach(started, []string{"TestOne"}); err != nil {
		t.Error(err)
	}
	if err := onceEach(started, []string{"TestOne", "TestTwo"}); err == nil || !strings.Contains(err.Error(), "TestTwo ran 0 times") {
		t.Errorf("a test that did not start: %v", err)
	}
	if err := onceEach(append(started, started...), []string{"TestOne"}); err == nil || !strings.Contains(err.Error(), "TestOne ran 2 times") {
		t.Errorf("a test in two parts: %v", err)
	}
}

func TestWhatSkippedIsNamed(t *testing.T) {
	out := []byte("=== RUN   TestOne\n--- SKIP: TestOne (0.00s)\n    x_test.go:9: needs root\n" +
		"=== RUN   TestTwo\n=== RUN   TestTwo/a_case\n--- PASS: TestTwo (0.10s)\n    --- SKIP: TestTwo/a_case (0.00s)\n" +
		"=== RUN   TestThree\n--- SKIP: TestThree (0.00s)\nPASS\n")
	got := summary(1, startedIn(out), skippedIn(out), 9*time.Second)
	if want := "part 1: 1 tests ok, 2 skipped: TestOne, TestThree, 9 s"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
	if got, want := summary(2, []string{"TestOne"}, nil, 0), "part 2: 1 tests ok, 0 s"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// Runs two packages, one of them in parts. A file makes the first test of a package fail,
// while everything else goes on.
func TestOnePackageRunsInParts(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "go.mod", "module example.test/small\n\ngo 1.27\n")
	for _, name := range []string{"split", "whole"} {
		if err := os.Mkdir(name, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, name+"/x_test.go", "package "+name+`

import ("os"; "testing"; "time")

func TestOne(t *testing.T) {
	if _, err := os.Stat("broken"); err == nil { t.Error("it is broken") }
}

func TestTwo(t *testing.T) {
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile("last", nil, 0o600); err != nil { t.Error(err) }
}
`)
	}
	command := []string{"go", "test", "-count=1", "./..."}
	ended := func() {
		t.Helper()
		for _, last := range []string{"split/last", "whole/last"} {
			if err := os.Remove(last); err != nil {
				t.Errorf("a test did not run to its end: %v", err)
			}
		}
	}

	if err := run(t.Context(), "./split", 2, command); err != nil {
		t.Fatal(err)
	}
	ended()

	for broken, want := range map[string]string{"split": "part 1", "whole": "the other packages"} {
		write(t, broken+"/broken", "")
		err := run(t.Context(), "./split", 2, command)
		if err == nil || !strings.HasPrefix(err.Error(), want) || strings.Contains(err.Error(), "\n") {
			t.Errorf("with a failure in %s: %v, want only %q", broken, err, want)
		}
		ended()
		if err = os.Remove(broken + "/broken"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestWhatCannotBeSplitIsRefused(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "go.mod", "module example.test/small\n\ngo 1.27\n")
	for _, name := range []string{"a", "b"} {
		if err := os.Mkdir(name, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, name+"/x_test.go", "package "+name+"\n\nimport \"testing\"\n\nfunc TestOne(*testing.T) {}\n")
	}
	for name, tc := range map[string]struct {
		split   string
		parts   int
		command string
	}{
		"no command":                  {"./a", 1, ""},
		"no package":                  {"./a", 1, "go test -race"},
		"another command":             {"./a", 1, "go vet ./..."},
		"no package to split":         {"", 1, "go test ./..."},
		"two packages to split":       {"./...", 1, "go test ./..."},
		"a package not in it":         {"./a", 1, "go test ./b"},
		"more parts than tests":       {"./a", 2, "go test ./..."},
		"a package that is not there": {"./c", 1, "go test ./..."},
	} {
		if err := run(t.Context(), tc.split, tc.parts, strings.Fields(tc.command)); err == nil {
			t.Errorf("%s was run", name)
		}
	}
	if err := run(t.Context(), "./a", 1, []string{"go", "test", "./..."}); err != nil {
		t.Errorf("one part of one test: %v", err)
	}
}

func write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
