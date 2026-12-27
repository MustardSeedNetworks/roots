// SPDX-License-Identifier: BUSL-1.1

package iperf3

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

func dirWithProgram(t *testing.T) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if err = root.WriteFile(program, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(dir, program)
}

func TestFindTakesTheFirstSafeProgram(t *testing.T) {
	unsafeDir, unsafePath := dirWithProgram(t)
	unreadableDir, unreadablePath := dirWithProgram(t)
	goneDir, gonePath := dirWithProgram(t)
	safeDir, safePath := dirWithProgram(t)
	secondDir, _ := dirWithProgram(t)
	closedDir, closedPath := dirWithProgram(t)
	denied := errors.New("access is denied")
	verify := func(path string) error {
		return map[string]error{
			unsafePath:     fmt.Errorf("%w: everybody", securedir.ErrUnsafeAccess),
			unreadablePath: denied,
			closedPath:     fmt.Errorf("%w: everything", securedir.ErrNotReadable),
			gonePath:       os.ErrNotExist,
		}[path]
	}
	for name, dirs := range map[string][]string{
		"the first":                {safeDir, secondDir},
		"after a folder without":   {t.TempDir(), safeDir},
		"after one that is unsafe": {unsafeDir, safeDir},
		"after an unreadable one":  {unreadableDir, safeDir},
		"not in a relative folder": {".", "", safeDir},
	} {
		if got, err := find(dirs, verify); err != nil || got != safePath {
			t.Errorf("%s: find = %q, %v; want %q", name, got, err, safePath)
		}
	}

	if _, err := find([]string{t.TempDir(), goneDir}, verify); !errors.Is(err, ErrNotInstalled) {
		t.Errorf("find without a program = %v; want ErrNotInstalled", err)
	}
	_, err := find([]string{unsafeDir, unreadableDir}, verify)
	replaceable, ok := errors.AsType[*ReplaceableError](err)
	if !ok || replaceable.Path != unsafePath || !errors.Is(err, securedir.ErrUnsafeAccess) || errors.Is(err, ErrNotInstalled) {
		t.Errorf("find with an unsafe program = %v; want a ReplaceableError for %q", err, unsafePath)
	}
	_, err = find([]string{closedDir, unsafeDir}, verify)
	if closed, isClosed := errors.AsType[*NotStartableError](err); !isClosed || closed.Path != closedPath {
		t.Errorf("find with a program the account may not read = %v; want a NotStartableError for %q", err, closedPath)
	}
	_, err = find([]string{unreadableDir}, verify)
	if _, ok = errors.AsType[*ReplaceableError](err); ok || !errors.Is(err, denied) || errors.Is(err, ErrNotInstalled) {
		t.Errorf("find with a program that cannot be checked = %v; want that it could not be checked", err)
	}
}

func TestCommandRunsInTheFolderOfTheProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), program)
	cmd, err := Command(t.Context(), path, "-c", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != path || cmd.Dir != filepath.Dir(path) || !slices.Equal(cmd.Args, []string{path, "-c", "192.0.2.1"}) {
		t.Errorf("Command = %q %q in %q", cmd.Path, cmd.Args, cmd.Dir)
	}
}
