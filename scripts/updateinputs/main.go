// SPDX-License-Identifier: BUSL-1.1

// Updateinputs says whether a change can affect the two tests that cut an update off:
// Update Cut Off on Linux (sixteen jobs, about 300 runner minutes) and Update Recovery on
// macOS. It compares what goes into them at the base of the change with what goes into
// them now.
//
//	go run ./scripts/updateinputs -event merge_group -base COMMIT >> "$GITHUB_OUTPUT"
//
// Which files the test program is built from comes from Go and not from a list of paths,
// so a package that the updater starts to use counts from that change on.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const (
	program    = "./pkg/update/testdata/killtest"
	workflow   = ".github/workflows/ci.yml"
	killScript = "scripts/test-update-kill.sh"
	// The queue tests a release's commit in full, whatever else it changes.
	releaseManifest = ".github/.release-please-manifest.json"
)

// What the tests read besides the program.
var (
	recoverySteps = []string{"docs/update-recovery.md", "scripts/recovery-steps.sh"}
	// TestDamagedRecords runs beside the script. The other test files of pkg/update do not
	// count: Build & Test runs them, and a part of this test, on every change.
	cutOffFiles   = append([]string{workflow, killScript, "pkg/update/records_test.go"}, recoverySteps...)
	recoveryFiles = append([]string{workflow, "scripts/test-update-recovery-macos.sh"}, recoverySteps...)
)

type answer struct{ cutOff, recovery bool }

func main() {
	event := flag.String("event", "", "the GitHub event: pull_request or merge_group")
	base := flag.String("base", "", "the commit the change goes on top of")
	flag.Parse()
	got, err := compare(context.Background(), *event, *base)
	if err != nil {
		fmt.Fprintln(os.Stderr, "updateinputs:", err)
		os.Exit(1)
	}
	said := fmt.Sprintf("cut-off=%t\nrecovery=%t\n", got.cutOff, got.recovery)
	fmt.Fprint(os.Stderr, said) // for the log: the job sends the rest to a file
	fmt.Print(said)
}

// compare checks base out beside this tree and decides on the difference.
func compare(ctx context.Context, event, base string) (got answer, err error) {
	if base == "" {
		return got, errors.New("no base commit")
	}
	names, err := run(ctx, ".", nil, "git", "diff", "--name-only", "--no-renames", "-z", base, "HEAD")
	if err != nil {
		return got, err
	}
	tmp, err := os.MkdirTemp("", "updateinputs")
	if err != nil {
		return got, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	before := filepath.Join(tmp, "base")
	if _, err = run(ctx, ".", nil, "git", "worktree", "add", "--detach", "--quiet", before, base); err != nil {
		return got, err
	}
	defer func() {
		_, removeErr := run(ctx, ".", nil, "git", "worktree", "remove", "--force", before)
		err = errors.Join(err, removeErr)
	}()
	changed := strings.FieldsFunc(string(names), func(r rune) bool { return r == 0 })
	return decide(ctx, event, changed, before, ".", os.Stderr)
}

// decide takes the names of the changed files, and the tree before and after the change.
func decide(ctx context.Context, event string, changed []string, before, now string, log io.Writer) (answer, error) {
	// A pull request runs Update Cut Off only to show that a change to the test itself
	// works. The queue runs it before anything lands.
	cutOff, recovery := []string{workflow, killScript}, recoveryFiles
	queue := event == "merge_group"
	switch {
	case queue:
		cutOff, recovery = append(slices.Clone(cutOffFiles), releaseManifest), append(slices.Clone(recoveryFiles), releaseManifest)
	case event != "pull_request":
		return answer{}, fmt.Errorf("no rule for the event %q", event)
	}
	named := func(files []string) bool {
		return slices.ContainsFunc(changed, func(name string) bool {
			found := slices.Contains(files, name)
			if found {
				fmt.Fprintln(log, "changed:", name)
			}
			return found
		})
	}
	got := answer{cutOff: named(cutOff), recovery: named(recovery)}
	var err error
	if queue && !got.cutOff {
		if got.cutOff, err = programChanged(ctx, before, now, "linux", "amd64", log); err != nil {
			return answer{}, err
		}
	}
	if !got.recovery {
		if got.recovery, err = programChanged(ctx, before, now, "darwin", "arm64", log); err != nil {
			return answer{}, err
		}
	}
	return got, nil
}

// programChanged says whether the test program is built from anything else than before.
func programChanged(ctx context.Context, before, now, goos, goarch string, log io.Writer) (bool, error) {
	is, err := sources(ctx, now, goos, goarch)
	if err != nil {
		return false, err
	}
	was, err := sources(ctx, before, goos, goarch)
	if err != nil {
		// A base that Go cannot read is no reason to leave the test out.
		fmt.Fprintf(log, "%s: the program of the base cannot be read, so it counts as changed: %v\n", goos, err)
		return true, nil
	}
	either := maps.Clone(was)
	maps.Copy(either, is)
	differs := false
	for _, name := range slices.Sorted(maps.Keys(either)) {
		old, had := was[name]
		content, has := is[name]
		if had != has || old != content {
			fmt.Fprintf(log, "%s: %s differs\n", goos, name)
			differs = true
		}
	}
	return differs, nil
}

type goPackage struct {
	Dir      string
	Standard bool
	Module   *goModule

	GoFiles, CgoFiles, CFiles, HFiles, MFiles, SFiles, SysoFiles, EmbedFiles []string
}

type goModule struct {
	Path, Version, GoVersion string
	Main                     bool
	Replace                  *goModule
}

// sources are the files of this module that the program is built from, each with its
// content, and the versions of the other modules and of Go.
func sources(ctx context.Context, repo, goos, goarch string) (map[string]string, error) {
	repo, err := filepath.Abs(repo)
	if err != nil {
		return nil, err
	}
	if repo, err = filepath.EvalSymlinks(repo); err != nil {
		return nil, err
	}
	out, err := run(ctx, repo, []string{"GOOS=" + goos, "GOARCH=" + goarch, "CGO_ENABLED=0"}, "go", "list", "-deps", "-json", program)
	if err != nil {
		return nil, err
	}
	found := map[string]string{}
	for list := json.NewDecoder(bytes.NewReader(out)); ; {
		var p goPackage
		if err := list.Decode(&p); errors.Is(err, io.EOF) {
			return found, nil
		} else if err != nil {
			return nil, err
		}
		if p.Standard {
			continue
		}
		if p.Module == nil {
			return nil, fmt.Errorf("%s belongs to no module", p.Dir)
		}
		if !p.Module.Main {
			found["module "+p.Module.Path] = version(p.Module)
			continue
		}
		found["go"] = p.Module.GoVersion
		for _, name := range slices.Concat(p.GoFiles, p.CgoFiles, p.CFiles, p.HFiles, p.MFiles, p.SFiles, p.SysoFiles, p.EmbedFiles) {
			path := filepath.Join(p.Dir, name)
			content, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(repo, path)
			if err != nil {
				return nil, err
			}
			found[filepath.ToSlash(rel)] = string(content)
		}
	}
}

func version(m *goModule) string {
	if m.Replace != nil {
		return m.Version + " => " + m.Replace.Path + " " + m.Replace.Version
	}
	return m.Version
}

func run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	var said bytes.Buffer
	cmd.Stderr = &said
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(said.String()))
	}
	return out, nil
}
