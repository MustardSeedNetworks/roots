// SPDX-License-Identifier: BUSL-1.1

// Command testparts runs one package's tests in several processes at a time. Most
// tests of pkg/update cannot share a process with another one at the same moment.
//
//	go run ./scripts/testparts -parts 3 [-race] [-coverprofile file] ./pkg/update
//
// The parts are dealt from the list of tests that the built package gives itself.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func main() {
	parts := flag.Int("parts", 0, "how many processes run at a time")
	race := flag.Bool("race", false, "build with the race detector")
	cover := flag.String("coverprofile", "", "add the coverage to this file, which go test wrote before")
	flag.Parse()
	if err := run(context.Background(), flag.Arg(0), *parts, *race, *cover); err != nil {
		fmt.Fprintln(os.Stderr, "testparts:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, pkg string, parts int, race bool, cover string) error {
	work, err := os.MkdirTemp("", "testparts-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	program := filepath.Join(work, "tests.exe")
	build := []string{"test", "-c", "-o", program, "-race=" + strconv.FormatBool(race)}
	if cover != "" {
		build = append(build, "-covermode=atomic")
	}
	build = append(build, pkg)
	if out, buildErr := exec.CommandContext(ctx, "go", build...).CombinedOutput(); buildErr != nil {
		return fmt.Errorf("build %s: %w\n%s", pkg, buildErr, out)
	}
	list := exec.CommandContext(ctx, program, "-test.list=.")
	list.Dir, list.Stderr = pkg, os.Stderr
	out, err := list.Output()
	if err != nil {
		return fmt.Errorf("list the tests: %w", err)
	}
	dealt, err := deal(names(string(out)), parts)
	if err != nil {
		return err
	}

	ended := make(chan error)
	for i, part := range dealt {
		go func() { ended <- runPart(ctx, program, pkg, profile(work, cover, i), i+1, part) }()
	}
	var failed []error
	for range dealt {
		failed = append(failed, <-ended)
	}
	if err = errors.Join(failed...); err != nil || cover == "" {
		return err
	}
	return addProfiles(cover, work, parts)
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

func runPart(ctx context.Context, program, pkg, cover string, number int, tests []string) error {
	quoted := make([]string, len(tests))
	for i, test := range tests {
		quoted[i] = regexp.QuoteMeta(test)
	}
	args := []string{"-test.v", "-test.timeout=20m", "-test.run=^(" + strings.Join(quoted, "|") + ")$"}
	if cover != "" {
		args = append(args, "-test.coverprofile="+cover)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = pkg
	start := time.Now()
	out, err := cmd.CombinedOutput()
	if err != nil {
		fmt.Printf("%s\n", out)
		return fmt.Errorf("part %d: %w", number, err)
	}
	if left := notRun(out, tests); len(left) > 0 {
		return fmt.Errorf("part %d ran without %s", number, strings.Join(left, ", "))
	}
	fmt.Printf("part %d: %d tests ok, %.0f s\n", number, len(tests), time.Since(start).Seconds())
	return nil
}

// notRun returns the tests that the output of -test.v names no start of.
func notRun(out []byte, tests []string) []string {
	started := map[string]bool{}
	for line := range bytes.Lines(out) {
		if name, ok := bytes.CutPrefix(line, []byte("=== RUN   ")); ok {
			started[strings.TrimSpace(string(name))] = true
		}
	}
	var left []string
	for _, test := range tests {
		if !started[test] {
			left = append(left, test)
		}
	}
	return left
}

func profile(work, cover string, part int) string {
	if cover == "" {
		return ""
	}
	return filepath.Join(work, "cover-"+strconv.Itoa(part))
}

// addProfiles appends each part's profile to the one at path. go tool cover adds
// up the counts of a block that is there more than once.
func addProfiles(path, work string, parts int) error {
	all, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer all.Close()
	for i := range parts {
		body, readErr := os.ReadFile(profile(work, path, i))
		if readErr != nil {
			return readErr
		}
		_, blocks, _ := bytes.Cut(body, []byte("\n")) // the first line names the mode
		if _, err = all.Write(blocks); err != nil {
			return err
		}
	}
	return all.Close()
}
