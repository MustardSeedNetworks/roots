// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package runas_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/runas"
)

// Accounts that need not exist: ownership is a number.
const (
	serviceUID = 61001
	serviceGID = 61002
	otherUID   = 61003
)

const helperEnv = "RUNAS_TEST_DIRS"

// TestMain runs OwnerOf in a process of its own when asked to, since giving up
// root is for good, and reports what the process then is.
func TestMain(m *testing.M) {
	dirs, isHelper := os.LookupEnv(helperEnv)
	if !isHelper {
		os.Exit(m.Run())
	}
	if err := runas.OwnerOf(strings.Split(dirs, ":")...); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	groups, _ := os.Getgroups()
	mask := syscall.Umask(0)
	fmt.Printf("umask=%#o tmpdir=%q %s ", mask, os.Getenv("TMPDIR"), traceable())
	groups = slices.DeleteFunc(groups, func(g int) bool { return g == os.Getgid() })
	fmt.Printf("uid=%d euid=%d gid=%d egid=%d groups=%v regained=%v\n", os.Getuid(), os.Geteuid(), os.Getgid(),
		os.Getegid(), groups, syscall.Setuid(0) == nil || syscall.Setgid(0) == nil || syscall.Setgroups([]int{0}) == nil)
	os.Exit(0)
}

// asRoot runs OwnerOf on dirs in a root process with extra groups, as sudo may
// leave them.
func asRoot(t *testing.T, dirs ...string) (string, bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0])
	cmd.Env = append(os.Environ(), helperEnv+"="+strings.Join(dirs, ":"), "TMPDIR=/root")
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Groups: []uint32{0, 4, 27}}}
	out, err := cmd.CombinedOutput()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out)), err == nil
}

// install is a root-owned directory only root can write, as /var/lib is.
func install(t *testing.T) string {
	t.Helper()
	if os.Geteuid() != 0 {
		t.Skip("needs root")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func mkdir(t *testing.T, path string, uid, gid int) string {
	t.Helper()
	if err := errors.Join(os.Mkdir(path, 0o750), os.Chown(path, uid, gid)); err != nil {
		t.Fatal(err)
	}
	return path
}

func share(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// The account is taken on whole: user, group and no groups beside it.
func TestServiceAccountIsBecome(t *testing.T) {
	base := install(t)
	state := mkdir(t, filepath.Join(base, "state"), serviceUID, serviceGID)
	data := mkdir(t, filepath.Join(state, "data"), serviceUID, serviceGID)
	config := mkdir(t, filepath.Join(base, "config"), serviceUID, serviceGID)
	linked := filepath.Join(base, "linked")
	if err := os.Symlink("state", linked); err != nil {
		t.Fatal(err)
	}
	want := "umask=022 tmpdir=\"\" " + untraceable + fmt.Sprintf(" uid=%[1]d euid=%[1]d gid=%[2]d egid=%[2]d groups=[] regained=false", serviceUID, serviceGID)
	for name, dirs := range map[string][]string{
		"its directories":     {config, data},
		"one not there yet":   {filepath.Join(state, "new", "data")},
		"through root's link": {filepath.Join(linked, "data")},
	} {
		if got, ok := asRoot(t, dirs...); !ok || got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// What the account can put in its own directory never decides who the process
// becomes, and never leaves it root there.
func TestServiceAccountCannotRedirect(t *testing.T) {
	base := install(t)
	state := mkdir(t, filepath.Join(base, "state"), serviceUID, serviceGID)
	config := mkdir(t, filepath.Join(base, "config"), serviceUID, serviceGID)
	others := mkdir(t, filepath.Join(base, "others"), otherUID, otherUID)
	roots := mkdir(t, filepath.Join(base, "roots"), 0, 0)
	shared := share(t, mkdir(t, filepath.Join(base, "shared"), 0, 0), 0o770)
	sticky := share(t, mkdir(t, filepath.Join(base, "sticky"), 0, 0), 0o777|os.ModeSticky)
	mkdir(t, filepath.Join(sticky, "data"), otherUID, otherUID)
	for name, target := range map[string]string{"to-other": others, "to-root": roots} {
		link := filepath.Join(state, name)
		if err := errors.Join(os.Symlink(target, link), os.Lchown(link, serviceUID, serviceGID)); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		dirs []string
		want error
	}{
		"a link to another account's": {[]string{filepath.Join(state, "to-other")}, runas.ErrOwnersDiffer},
		"a link to root's":            {[]string{filepath.Join(state, "to-root")}, runas.ErrOwnersDiffer},
		"two accounts":                {[]string{config, others}, runas.ErrOwnersDiffer},
		"root and the account":        {[]string{roots, config}, runas.ErrOwnersDiffer},
		"another's in a sticky one":   {[]string{config, filepath.Join(sticky, "data")}, runas.ErrOwnersDiffer},
		"a shared directory":          {[]string{filepath.Join(shared, "data")}, runas.ErrUnsafePath},
	} {
		if got, ok := asRoot(t, tc.dirs...); ok || !strings.HasPrefix(got, tc.want.Error()) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// An account that cannot be looked up takes its directory's group, but not root's.
func TestUnknownAccountDoesNotKeepRootsGroup(t *testing.T) {
	base := install(t)
	state := mkdir(t, filepath.Join(base, "state"), serviceUID, 0)
	if got, ok := asRoot(t, state); ok || !strings.Contains(got, "does not know the group of user id 61001") {
		t.Errorf("got %s, want a refusal", got)
	}
	if err := os.Chown(state, serviceUID, serviceGID); err != nil {
		t.Fatal(err)
	}
	if got, ok := asRoot(t, state); !ok || !strings.Contains(got, fmt.Sprintf("gid=%[1]d egid=%[1]d", serviceGID)) {
		t.Errorf("with a group of its own: %s", got)
	}
}

func TestNoServiceAccountLeavesRoot(t *testing.T) {
	base := install(t)
	got, ok := asRoot(t, mkdir(t, filepath.Join(base, "data"), 0, 0), filepath.Join(base, "new"))
	if !ok || !strings.Contains(got, "uid=0 euid=0") {
		t.Errorf("got %s", got)
	}
}

// Without root: the owner goes on as it is, and nobody else may.
func TestOwnerOfWithoutRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("needs an ordinary account")
	}
	if err := runas.OwnerOf(t.TempDir()); err != nil {
		t.Errorf("the owner is refused: %v", err)
	}
	if err := runas.OwnerOf("/"); !errors.Is(err, runas.ErrNotOwner) || !strings.Contains(err.Error(), "root") {
		t.Errorf("got %v, want a refusal that names root", err)
	}
	if err := runas.OwnerOf(); err != nil {
		t.Errorf("no directories: %v", err)
	}
}

// The first account on the path decides, whatever its directory leads to.
func TestControllerNamesTheServiceAccount(t *testing.T) {
	base := install(t)
	state := mkdir(t, filepath.Join(base, "state"), serviceUID, serviceGID)
	roots := mkdir(t, filepath.Join(base, "roots"), 0, 0)
	shared := share(t, mkdir(t, filepath.Join(base, "shared"), 0, 0), 0o777)
	link := filepath.Join(state, "to-root")
	if err := errors.Join(os.Symlink(roots, link), os.Lchown(link, serviceUID, serviceGID),
		os.Symlink(state, filepath.Join(roots, "to-state"))); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		roots:                            "",
		filepath.Join(roots, "missing"):  "",
		state:                            fmt.Sprintf("user id %d", serviceUID),
		filepath.Join(state, "missing"):  fmt.Sprintf("user id %d", serviceUID),
		link:                             fmt.Sprintf("user id %d", serviceUID),
		filepath.Join(roots, "to-state"): fmt.Sprintf("user id %d", serviceUID),
	} {
		if got, err := runas.Controller(path); err != nil || got != want {
			t.Errorf("%s: %q, %v; want %q", path, got, err, want)
		}
	}
	if _, err := runas.Controller(shared); !errors.Is(err, runas.ErrUnsafePath) {
		t.Errorf("a shared directory: %v, want ErrUnsafePath", err)
	}
}
