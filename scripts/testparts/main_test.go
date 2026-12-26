// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"slices"
	"strings"
	"testing"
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

// Runs a package of two tests. A file makes the first one fail, while the second goes on.
func TestAPackageRunsInParts(t *testing.T) {
	t.Chdir(t.TempDir())
	write(t, "go.mod", "module example.test/small\n\ngo 1.27\n")
	write(t, "small.go", "package small\n")
	write(t, "small_test.go", `package small

import ("os"; "testing"; "time")

func TestOne(t *testing.T) {
	if _, err := os.Stat("broken"); err == nil { t.Error("it is broken") }
}

func TestTwo(t *testing.T) {
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile("last", nil, 0o600); err != nil { t.Error(err) }
}
`)
	if err := run(t.Context(), ".", 2, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("last"); err != nil {
		t.Errorf("the second part did not run: %v", err)
	}
	if err := os.Remove("last"); err != nil {
		t.Fatal(err)
	}

	write(t, "broken", "")
	if err := run(t.Context(), ".", 2, false); err == nil || !strings.Contains(err.Error(), "part 1") || strings.Contains(err.Error(), "part 2") {
		t.Errorf("with a first part that fails: %v", err)
	}
	if _, err := os.Stat("last"); err != nil {
		t.Errorf("the second part did not run to its end: %v", err)
	}
	if err := run(t.Context(), ".", 3, false); err == nil {
		t.Error("three parts of two tests were run")
	}
}

func write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
