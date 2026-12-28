// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/pkg/update"
)

func command(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}

// linkedFolder makes a folder and a junction to it that an administrator could have
// made, outside any user's own folders.
func linkedFolder(t *testing.T) (link, folder string) {
	t.Helper()
	if !update.Privileged() {
		t.Skip("needs an administrator, whose links alone are followed")
	}
	programData, err := windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(programData, "roots-test-"+rand.Text())
	if err = os.Mkdir(base, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	command(t, "icacls", base, "/inheritance:r", "/grant", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F")
	command(t, "icacls", base, "/setowner", "*S-1-5-32-544")
	folder, link = filepath.Join(base, "target", "widget"), filepath.Join(base, "link", "data")
	for _, dir := range []string{filepath.Dir(folder), folder, filepath.Dir(link)} {
		if err = os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		command(t, "icacls", dir, "/setowner", "*S-1-5-32-544")
	}
	makeLink(t, link, folder)
	return link, folder
}

func makeLink(t *testing.T, link, folder string) {
	t.Helper()
	command(t, "cmd", "/c", "mklink", "/J", link, folder)
	command(t, "icacls", link, "/setowner", "*S-1-5-32-544", "/L")
}

// Windows leaves out a dot or a space at the end of a name in some calls and not in others.
func TestALinksNameWithADotAtItsEndIsRefused(t *testing.T) {
	link, _ := linkedFolder(t)
	for _, path := range []string{link + ".", link + " "} {
		if folder, err := update.RealDataDir(path); err == nil {
			t.Errorf("RealDataDir(%q) = %s; want it refused", path, folder)
		}
		if root, err := update.OpenDataDir(path); err == nil {
			t.Errorf("OpenDataDir follows %q", path)
			_ = root.Close()
		}
	}
}

// The message about a refused link has the commands that make it an administrator's, and
// they are all it takes: also straight below %ProgramData%, where everything new gets
// rights for the account that made it.
func TestTheMessageAboutARefusedLinkRepairsIt(t *testing.T) {
	private, folder := linkedFolder(t)
	programData := filepath.Dir(filepath.Dir(filepath.Dir(private)))
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	account := "*" + user.User.Sid.String()
	if err = os.WriteFile(filepath.Join(folder, "kept"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, made := range map[string]struct{ kind, in string }{
		"a junction below ProgramData":        {"/J", programData},
		"a symbolic link below ProgramData":   {"/D", programData},
		"a junction in a private folder":      {"/J", filepath.Dir(private)},
		"a symbolic link in a private folder": {"/D", filepath.Dir(private)},
	} {
		t.Run(name, func(t *testing.T) {
			link := filepath.Join(made.in, "roots test "+rand.Text())
			command(t, "cmd", "/c", "mklink", made.kind, link, folder)
			t.Cleanup(func() { _ = os.Remove(link) })
			command(t, "icacls", link, "/grant", account+":F", "/L")
			command(t, "icacls", link, "/setowner", account, "/L")
			verb := update.CLI{Product: update.Product{Name: "widget"}, Running: "0.28.0", DataDir: link, LockDir: link}
			unfinished := verb.RunPrivileged(t.Context(), update.Args{Unfinished: true})
			mode := verb.RunPrivileged(t.Context(), update.Args{ModeSet: true, Mode: update.ModeOff})
			f := newFixture(t, "0.28.0", "v0.29.0")
			f.updater.ServiceDirs = []string{link}
			update.SetVerifyDir(f.updater, func(string) error { return nil })
			_, checked := f.updater.Run(t.Context())
			block := commandsIn(unfinished)
			if block == "" || commandsIn(mode) != block || commandsIn(checked) != block || !errors.Is(checked, update.ErrServiceDir) {
				t.Fatalf("--unfinished = %v\n--mode = %v\nan update = %v; want all to have the commands", unfinished, mode, checked)
			}
			// The commands do not help where the service refuses every link.
			verb.ServiceDirs = []string{filepath.Dir(link)}
			for _, args := range []update.Args{{Unfinished: true}, {ModeSet: true, Mode: update.ModeOff}} {
				if inside := verb.RunPrivileged(t.Context(), args); commandsIn(inside) != "" || !strings.Contains(fmt.Sprint(inside), "If you did not make the link, remove it. If you made it, put what it leads to in its place") {
					t.Errorf("for a link inside of the service's folder %+v = %v; want no commands", args, inside)
				}
			}
			t.Log(unfinished)
			out, err := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-NonInteractive", "-Command", block).CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if printed := strings.Split(strings.TrimSpace(string(out)), "\n"); printed[len(printed)-1] != folder {
				t.Errorf("the commands say %q; want %s in the last line", out, folder)
			}
			if got, linkErr := update.RealDataDir(link); linkErr != nil || !sameFolder(t, got, folder) {
				t.Errorf("after the commands RealDataDir = %q, %v; want %s", got, linkErr, folder)
			}
			_, remove, _ := strings.Cut(unfinished.Error(), "\n[IO.Directory]")
			remove, _, _ = strings.Cut(remove, "\n")
			command(t, "powershell", "-NoProfile", "-NonInteractive", "-Command", "[IO.Directory]"+remove)
			if _, err = os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the link is still there: %v", err)
			}
			if _, err = os.Stat(filepath.Join(folder, "kept")); err != nil {
				t.Errorf("what is behind the link went with it: %v", err)
			}
		})
	}
}

// commandsIn is the lines of err that are commands.
func commandsIn(err error) string {
	var block []string
	for line := range strings.Lines(fmt.Sprint(err)) {
		if strings.HasPrefix(line, "icacls ") || strings.HasPrefix(line, "(Get-Item ") {
			block = append(block, strings.TrimSpace(line))
		}
	}
	return strings.Join(block, "\n")
}

// spoilLink lets another account change where link leads.
var spoilLink = map[string]func(t *testing.T, link, folder string){
	"another account's link": func(t *testing.T, link, _ string) {
		t.Helper()
		command(t, "icacls", link, "/setowner", "*S-1-5-32-545", "/L")
	},
	"others can change the link": func(t *testing.T, link, _ string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(link))
	},
	"others can change the target": func(t *testing.T, _, folder string) {
		t.Helper()
		letAnyoneWrite(t, filepath.Dir(folder))
	},
}
