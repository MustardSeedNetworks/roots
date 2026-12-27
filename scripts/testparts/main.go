// SPDX-License-Identifier: BUSL-1.1

// Command testparts runs a go test command, and one package of it in several processes
// at a time. Most tests of pkg/update cannot share a process with another one at the
// same moment.
//
//	go run ./scripts/testparts -parts 3 -split ./pkg/update go test -race ./...
//
// The parts are dealt from the list of tests that the package gives itself. The command
// stands there in full because ci-conformance reads which packages a job tests.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

func main() {
	parts := flag.Int("parts", 0, "how many processes run at a time")
	split := flag.String("split", "", "the package that runs in parts")
	flag.Parse()
	if err := run(context.Background(), *split, *parts, flag.Args()); err != nil {
		fmt.Fprintln(os.Stderr, "testparts:", err)
		os.Exit(1)
	}
}

// run runs command, with split in parts after the other packages, whether those passed or not.
func run(ctx context.Context, split string, parts int, command []string) error {
	flags, packages, err := testCommand(command)
	if err != nil {
		return err
	}
	whole, err := goList(ctx, packages)
	if err != nil {
		return err
	}
	alone, err := goList(ctx, []string{split})
	if err != nil {
		return err
	}
	if len(alone) != 1 || !slices.Contains(whole, alone[0]) {
		return fmt.Errorf("%q is not one package of %v", split, packages)
	}
	others := slices.DeleteFunc(whole, func(name string) bool { return name == alone[0] })
	return errors.Join(runWhole(ctx, flags, others), runInParts(ctx, flags, alone[0], parts))
}

// testCommand takes the command apart. Every flag has its value behind an equals sign.
func testCommand(command []string) (flags, packages []string, err error) {
	if len(command) < 3 || command[0] != "go" || command[1] != "test" {
		return nil, nil, fmt.Errorf("%q is not a go test command with packages", strings.Join(command, " "))
	}
	for _, arg := range command[2:] {
		if strings.HasPrefix(arg, "-") {
			flags = append(flags, arg)
		} else {
			packages = append(packages, arg)
		}
	}
	return flags, packages, nil
}

func goList(ctx context.Context, packages []string) ([]string, error) {
	list := goCommand(ctx, slices.Concat([]string{"list"}, packages)...)
	list.Stderr = os.Stderr
	out, err := list.Output()
	if err != nil {
		return nil, fmt.Errorf("list the packages of %v: %w", packages, err)
	}
	return strings.Fields(string(out)), nil
}

func goTest(ctx context.Context, flags []string, args ...string) *exec.Cmd {
	return goCommand(ctx, slices.Concat([]string{"test"}, flags, args)...)
}

func goCommand(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "go", args...)
}

func runWhole(ctx context.Context, flags, packages []string) error {
	if len(packages) == 0 {
		return nil
	}
	cmd := goTest(ctx, flags, packages...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the other packages: %w", err)
	}
	return nil
}

func runInParts(ctx context.Context, flags []string, pkg string, parts int) error {
	list := goTest(ctx, flags, "-list=.", pkg)
	list.Stderr = os.Stderr
	out, err := list.Output()
	if err != nil {
		return fmt.Errorf("list the tests of %s: %w\n%s", pkg, err, out)
	}
	dealt, err := deal(names(string(out)), parts)
	if err != nil {
		return err
	}

	type result struct {
		started []string
		err     error
	}
	results := make([]result, len(dealt))
	var running sync.WaitGroup
	for i, part := range dealt {
		running.Go(func() {
			// Without a prefix: the updater cuts a message that names long folders.
			temp, err := os.MkdirTemp("", "")
			if err != nil {
				results[i].err = err
				return
			}
			defer os.RemoveAll(temp)
			cmd := goTest(ctx, flags, "-v", "-timeout=20m", "-run="+only(part), pkg)
			cmd.Env = append(os.Environ(), "TMPDIR="+temp, "TEMP="+temp, "TMP="+temp)
			results[i].started, results[i].err = runPart(cmd, i+1)
		})
	}
	running.Wait()
	var failed []error
	var started []string
	for _, part := range results {
		failed = append(failed, part.err)
		started = append(started, part.started...)
	}
	return errors.Join(append(failed, onceEach(started, slices.Concat(dealt...)))...)
}

// names returns what -test.run can run: benchmarks take another flag.
func names(list string) []string {
	var found []string
	for line := range strings.Lines(list) {
		name := strings.TrimSpace(line)
		if strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Example") || strings.HasPrefix(name, "Fuzz") {
			found = append(found, name)
		}
	}
	return found
}

// deal gives every test to one of the parts. The list is in the order of the
// source, so tests of one file, which take about as long, spread over all parts.
func deal(tests []string, parts int) ([][]string, error) {
	if parts < 1 || len(tests) < parts {
		return nil, fmt.Errorf("%d tests cannot fill %d parts", len(tests), parts)
	}
	dealt := make([][]string, parts)
	for i, test := range tests {
		dealt[i%parts] = append(dealt[i%parts], test)
	}
	return dealt, nil
}

// only returns the pattern that these tests match and no other.
func only(tests []string) string {
	quoted := make([]string, len(tests))
	for i, test := range tests {
		quoted[i] = regexp.QuoteMeta(test)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// runPart returns the tests that started, also when some failed.
func runPart(cmd *exec.Cmd, number int) ([]string, error) {
	start := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil {
		var text strings.Builder
		for line := range strings.Lines(string(out)) {
			fmt.Fprintf(&text, "part %d: %s", number, line)
		}
		fmt.Println(text.String())
		return startedIn(out), fmt.Errorf("part %d: %w", number, err)
	}
	started, skipped := startedIn(out), skippedIn(out)
	fmt.Println(summary(number, started, skipped, time.Since(start)))
	return started, nil
}

// summary is all that is printed of a part that passed, so it names what did not run.
func summary(number int, started, skipped []string, took time.Duration) string {
	line := fmt.Sprintf("part %d: %d tests ok", number, len(started)-len(skipped))
	if len(skipped) > 0 {
		line += fmt.Sprintf(", %d skipped: %s", len(skipped), strings.Join(skipped, ", "))
	}
	return line + fmt.Sprintf(", %.0f s", took.Seconds())
}

// skippedIn returns the tests that skipped, without their cases.
func skippedIn(out []byte) []string {
	var tests []string
	for line := range strings.Lines(string(out)) {
		if rest, ok := strings.CutPrefix(line, "--- SKIP: "); ok {
			name, _, _ := strings.Cut(rest, " ")
			tests = append(tests, name)
		}
	}
	return tests
}

// startedIn returns the tests that the output of -test.v names a start of.
func startedIn(out []byte) []string {
	var tests []string
	for line := range strings.Lines(string(out)) {
		if name, ok := strings.CutPrefix(line, "=== RUN   "); ok && !strings.Contains(name, "/") {
			tests = append(tests, strings.TrimSpace(name))
		}
	}
	return tests
}

// onceEach refuses a test that no part ran, and one that ran more than once.
func onceEach(started, tests []string) error {
	times := map[string]int{}
	for _, test := range started {
		times[test]++
	}
	var wrong []error
	for _, test := range tests {
		if times[test] != 1 {
			wrong = append(wrong, fmt.Errorf("%s ran %d times", test, times[test]))
		}
	}
	return errors.Join(wrong...)
}
