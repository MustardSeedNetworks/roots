// SPDX-License-Identifier: BUSL-1.1

// Command testparts runs one package's tests in several processes at a time. Most
// tests of pkg/update cannot share a process with another one at the same moment.
//
//	go run ./scripts/testparts -parts 3 [-race] ./pkg/update
//
// The parts are dealt from the list of tests that the package gives itself.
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
	"strconv"
	"strings"
	"sync"
	"time"
)

func main() {
	parts := flag.Int("parts", 0, "how many processes run at a time")
	race := flag.Bool("race", false, "build with the race detector")
	flag.Parse()
	if err := run(context.Background(), flag.Arg(0), *parts, *race); err != nil {
		fmt.Fprintln(os.Stderr, "testparts:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, pkg string, parts int, race bool) error {
	raced := "-race=" + strconv.FormatBool(race)
	list := exec.CommandContext(ctx, "go", "test", raced, "-list=.", pkg)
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
			cmd := exec.CommandContext(ctx, "go", "test", raced, "-v", "-timeout=20m", "-run="+only(part), pkg)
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
	started := startedIn(out)
	fmt.Printf("part %d: %d tests ok, %.0f s\n", number, len(started), time.Since(start).Seconds())
	return started, nil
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
