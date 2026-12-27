// SPDX-License-Identifier: BUSL-1.1

//go:build unix

package ifpolicy_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/ifpolicy"
)

const (
	fileName = "interface-policy.conf"
	filePerm = os.FileMode(0o644)
)

func TestJudgeTrust(t *testing.T) {
	const root, other = 0, 501
	tests := []struct {
		name  string
		mode  fs.FileMode
		uid   uint32
		match string
	}{
		{name: "root 0644", mode: 0o644, uid: root},
		{name: "root 0600", mode: 0o600, uid: root},
		{name: "root 0444", mode: 0o444, uid: root},
		{name: "owned by another user", mode: 0o644, uid: other, match: "owned by uid 501"},
		{name: "group writable", mode: 0o664, uid: root, match: "group or others write"},
		{name: "world writable", mode: 0o646, uid: root, match: "group or others write"},
		{name: "directory", mode: fs.ModeDir | 0o755, uid: root, match: "not a regular file"},
		{name: "symlink", mode: fs.ModeSymlink | 0o777, uid: root, match: "not a regular file"},
		{name: "named pipe", mode: fs.ModeNamedPipe | 0o644, uid: root, match: "not a regular file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertErrContains(t, ifpolicy.JudgeTrust(tt.mode, tt.uid, root), tt.match)
		})
	}
}

// trustSelf makes the files a test creates count as the operator's.
func trustSelf() ifpolicy.Trust { return ifpolicy.ProcessTrust() }

// otherUID owns none of the files a test creates.
const otherUID = 4_000_000_000

func modeFile(path string) ifpolicy.File[mode] {
	return ifpolicy.File[mode]{Path: path, Trust: trustSelf(), Codec: modes{}}
}

// writeFile writes content to a fresh policy file; "" leaves it absent.
func writeFile(t *testing.T, content string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), fileName)
	if content == "" {
		return path
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	setMode(t, path, perm)
	return path
}

// setMode sets a test file's mode exactly, whatever the umask: the tests
// need files that are deliberately readable or writable by others.
func setMode(t *testing.T, path string, perm os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
		wantErr error
		match   string
	}{
		{name: "a missing file holds nothing"},
		{
			name:    "comments, blanks, CRLF and surrounding space",
			content: "# lab NICs\r\n\r\neth0=access:200\r\n  eth1=direct  \n# eth2=trunk:200\neth3=trunk:200,201\n",
			want:    []string{"eth0=access:200", "eth1=direct", "eth3=trunk:200,201"},
		},
		{name: "a bad line names itself", content: "eth0=direct\nbogus\n", wantErr: ifpolicy.ErrMalformed, match: "line 2"},
		{
			name: "a contradiction refuses the file", content: "eth0=direct\neth0=access:200\n",
			wantErr: ifpolicy.ErrMalformed, match: "cannot combine direct",
		},
		{
			name: "oversized", content: strings.Repeat("# padding\n", ifpolicy.MaxFileBytes/8),
			wantErr: ifpolicy.ErrMalformed, match: "larger than",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := modeFile(writeFile(t, tt.content, 0o644)).Load()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Load() = %v, want %v", err, tt.wantErr)
			}
			assertErrContains(t, err, tt.match)
			if formatted := formatAll(got); !slices.Equal(formatted, tt.want) {
				t.Fatalf("Load() = %v, want %v", formatted, tt.want)
			}
		})
	}
}

func TestLoadRefusesUntrustedFile(t *testing.T) {
	tests := []struct {
		name  string
		perm  os.FileMode
		trust ifpolicy.Trust
		match string
	}{
		{name: "writable by others", perm: 0o666, trust: trustSelf(), match: "writable by group or others"},
		{name: "owned by someone else", perm: 0o644, trust: ifpolicy.TrustUID(otherUID), match: "owned by uid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := ifpolicy.File[mode]{Path: writeFile(t, "eth0=direct\n", tt.perm), Trust: tt.trust, Codec: modes{}}
			_, err := file.Load()
			if !errors.Is(err, ifpolicy.ErrUntrusted) {
				t.Fatalf("Load() = %v, want ErrUntrusted", err)
			}
			assertErrContains(t, err, tt.match)
		})
	}
	t.Run("a directory", func(t *testing.T) {
		if _, err := modeFile(t.TempDir()).Load(); err == nil {
			t.Fatal("Load(directory) = nil error")
		}
	})
}

// The production owner is root; as anyone else this proves the other half,
// that a file the invoking user owns is refused.
func TestLoadOfAMissingDirectoryHoldsNothing(t *testing.T) {
	got, err := modeFile(filepath.Join(t.TempDir(), "gone", fileName)).Load()
	if err != nil || len(got) != 0 {
		t.Fatalf("Load() = %v, %v; want nothing and no error", got, err)
	}
}

// The file is only as safe as its directory: in one others can write, the
// file could be swapped for another trusted-looking one.
func TestAFileInAWritableDirectoryIsRefused(t *testing.T) {
	path := writeFile(t, "eth0=direct\n", filePerm)
	setMode(t, filepath.Dir(path), 0o777)
	file := modeFile(path)
	if _, err := file.Load(); !errors.Is(err, ifpolicy.ErrUntrusted) {
		t.Fatalf("Load() = %v, want ErrUntrusted", err)
	}
	if _, err := file.Add(must("eth1=direct")); err == nil {
		t.Fatal("Add() in a writable directory = nil error")
	}
	assertFile(t, path, "eth0=direct\n")
}

// A FIFO at the policy path is refused, not opened and waited on: a blocked
// open would hold the edit lock and stall every other writer.
func TestAFIFOAtThePolicyPathIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), fileName)
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := modeFile(path).Load(); !errors.Is(err, ifpolicy.ErrUntrusted) {
		t.Fatalf("Load(FIFO) = %v, want ErrUntrusted", err)
	}
}

// strayCodec widens an approval onto another interface, which the helper
// never checked against the host.
type strayCodec struct{ modes }

func (strayCodec) Transition(_ []mode, entry mode) ifpolicy.Approval[mode] {
	return ifpolicy.Approval[mode]{Result: mode{Iface: entry.Iface + "x", Kind: "direct"}}
}

func TestATransitionMayNotEditAnotherInterface(t *testing.T) {
	path := writeFile(t, "eth0=direct\n", filePerm)
	file := ifpolicy.File[mode]{Path: path, Trust: trustSelf(), Codec: strayCodec{}}
	if _, _, err := file.Replace(must("eth1=direct")); !errors.Is(err, ifpolicy.ErrOtherInterface) {
		t.Fatalf("Replace() = %v, want ErrOtherInterface", err)
	}
	assertFile(t, path, "eth0=direct\n")
}

func TestAnEditMayNotGrowTheFilePastWhatALoadReads(t *testing.T) {
	path := writeFile(t, strings.Repeat("# padding\n", ifpolicy.MaxFileBytes/10-1), filePerm)
	before, _ := os.ReadFile(path)
	if _, err := modeFile(path).Add(must("eth0=trunk:1,2,3,4,5,6,7,8,9,10")); !errors.Is(err, ifpolicy.ErrConflict) {
		t.Fatalf("Add() = %v, want ErrConflict", err)
	}
	assertFile(t, path, string(before))
}

func TestOperatorTrustIsRoot(t *testing.T) {
	file := ifpolicy.File[mode]{Path: writeFile(t, "eth0=direct\n", 0o644), Trust: ifpolicy.OperatorTrust(), Codec: modes{}}
	_, err := file.Load()
	if os.Geteuid() == 0 {
		if err != nil {
			t.Fatalf("Load(root-owned 0644) = %v, want trusted", err)
		}
		return
	}
	if !errors.Is(err, ifpolicy.ErrUntrusted) {
		t.Fatalf("Load(file owned by uid %d) = %v, want ErrUntrusted", os.Getuid(), err)
	}
}

func TestEdits(t *testing.T) {
	type op func(ifpolicy.File[mode]) (ifpolicy.Outcome, error)
	add := func(text string) op {
		return func(f ifpolicy.File[mode]) (ifpolicy.Outcome, error) { return f.Add(must(text)) }
	}
	replace := func(text string) op {
		return func(f ifpolicy.File[mode]) (ifpolicy.Outcome, error) {
			outcome, _, err := f.Replace(must(text))
			return outcome, err
		}
	}
	remove := func(text string) op {
		return func(f ifpolicy.File[mode]) (ifpolicy.Outcome, error) { return f.Remove(must(text)) }
	}
	change := func(from, to string) op {
		return func(f ifpolicy.File[mode]) (ifpolicy.Outcome, error) {
			outcome, _, err := f.Change(must(from), must(to))
			return outcome, err
		}
	}
	tests := []struct {
		name     string
		existing string
		op       op
		want     ifpolicy.Outcome
		wantErr  error
		wantFile string // "" means the file must not exist
	}{
		{name: "add creates the file", op: add("en10=direct"), want: ifpolicy.Added, wantFile: "en10=direct\n"},
		{
			name: "add keeps comments and appends", existing: "# lab\neth0=access:200\n\n# spare\n", op: add("eth1=direct"),
			want: ifpolicy.Added, wantFile: "# lab\neth0=access:200\n\n# spare\neth1=direct\n",
		},
		{name: "add of a held entry writes nothing", existing: "en10=direct\n", op: add("en10=direct"), want: ifpolicy.Present, wantFile: "en10=direct\n"},
		{
			name: "add refuses a contradiction whole", existing: "en10=access:200\n", op: add("en10=direct"),
			wantErr: ifpolicy.ErrConflict, wantFile: "en10=access:200\n",
		},
		{
			name: "add of a commented-out entry appends", existing: "#eth0=direct\n", op: add("eth0=direct"),
			want: ifpolicy.Added, wantFile: "#eth0=direct\neth0=direct\n",
		},
		{
			name: "replace switches the interface", existing: "# lab\neth0=access:200\n", op: replace("eth0=direct"),
			want: ifpolicy.Changed, wantFile: "# lab\neth0=direct\n",
		},
		{
			name: "replace widens a trunk", existing: "eth1=trunk:200\n", op: replace("eth1=trunk:201"),
			want: ifpolicy.Changed, wantFile: "eth1=trunk:200,201\n",
		},
		{
			name: "replace with what the file holds writes nothing", existing: "eth1=trunk:200,201\n", op: replace("eth1=trunk:200"),
			want: ifpolicy.Present, wantFile: "eth1=trunk:200,201\n",
		},
		{
			name: "remove withdraws one entry", existing: "eth0=direct\neth1=trunk:200\n", op: remove("eth1=trunk:200"),
			want: ifpolicy.Removed, wantFile: "eth0=direct\n",
		},
		{
			name: "remove leaves a comment naming the entry", existing: "#eth0=direct\neth1=direct\n", op: remove("eth0=direct"),
			wantErr: ifpolicy.ErrAbsent, wantFile: "#eth0=direct\neth1=direct\n",
		},
		{name: "remove from a missing file", op: remove("eth0=direct"), wantErr: ifpolicy.ErrAbsent},
		{
			name: "change narrows a trunk", existing: "eth1=trunk:200,201\n", op: change("eth1=trunk:200,201", "eth1=trunk:200"),
			want: ifpolicy.Changed, wantFile: "eth1=trunk:200\n",
		},
		{
			name: "change to what it already says writes nothing", existing: "eth1=trunk:200\n", op: change("eth1=trunk:200", "eth1=trunk:200"),
			want: ifpolicy.Present, wantFile: "eth1=trunk:200\n",
		},
		{
			name: "change of an entry the file does not hold", existing: "eth0=direct\n", op: change("eth0=access:200", "eth0=direct"),
			wantErr: ifpolicy.ErrAbsent, wantFile: "eth0=direct\n",
		},
		{
			name: "change across interfaces", existing: "eth0=direct\n", op: change("eth0=direct", "eth1=direct"),
			wantErr: ifpolicy.ErrOtherInterface, wantFile: "eth0=direct\n",
		},
		{
			name: "a malformed file is never edited", existing: "eth0=direct\nbogus\n", op: add("eth1=direct"),
			wantErr: ifpolicy.ErrMalformed, wantFile: "eth0=direct\nbogus\n",
		},
		{
			name: "an untrusted file is never edited", existing: "eth0=direct\n", op: add("eth1=direct"),
			wantErr: ifpolicy.ErrUntrusted, wantFile: "eth0=direct\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			perm := os.FileMode(0o644)
			if errors.Is(tt.wantErr, ifpolicy.ErrUntrusted) {
				perm = 0o666
			}
			path := writeFile(t, tt.existing, perm)
			got, err := tt.op(modeFile(path))
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Fatalf("outcome = %q, %v; want %q, %v", got, err, tt.want, tt.wantErr)
			}
			assertFile(t, path, tt.wantFile)
			assertNoTemp(t, filepath.Dir(path))
		})
	}
}

func TestChangeAndReplaceReportWhatTheyReplaced(t *testing.T) {
	file := modeFile(writeFile(t, "eth0=access:200\neth1=trunk:200\n", 0o644))
	_, approval, err := file.Replace(must("eth0=direct"))
	if err != nil || formatAll(approval.Replaced)[0] != "eth0=access:200" || len(approval.Replaced) != 1 {
		t.Fatalf("Replace() = %+v, %v; want eth0=access:200 replaced", approval, err)
	}
	_, approval, err = file.Change(must("eth1=trunk:200"), must("eth1=access:300"))
	if err != nil || !slices.Equal(formatAll(approval.Replaced), []string{"eth1=trunk:200"}) ||
		(modes{}).Format(approval.Result) != "eth1=access:300" {
		t.Fatalf("Change() = %+v, %v; want trunk:200 replaced by access:300", approval, err)
	}
}

func TestEditWritesReadableOwnerOnlyWritable(t *testing.T) {
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	file := modeFile(filepath.Join(t.TempDir(), "sub", fileName))
	if _, err := file.Add(must("eth0=direct")); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	info, err := os.Stat(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %04o, want 0644 so the service account can read it under any umask", info.Mode().Perm())
	}
	lock, err := os.Stat(filepath.Join(filepath.Dir(file.Path), "."+fileName+".lock"))
	if err != nil || lock.Mode().Perm() != 0o600 {
		t.Errorf("lock = %v, %v; want mode 0600 so no one else can hold it", lock, err)
	}
	if _, err = file.Load(); err != nil {
		t.Errorf("Load() of an edited file = %v, want trusted", err)
	}
}

func TestEditMakesDirectoriesTheServiceCanOpen(t *testing.T) {
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })
	existing := t.TempDir()
	setMode(t, existing, 0o700)
	made := filepath.Join(existing, "etc", "widget-policy")
	file := modeFile(filepath.Join(made, fileName))

	if _, err := file.Add(must("eth0=direct")); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]os.FileMode{
		existing: 0o700, filepath.Dir(made): 0o755, made: 0o755,
	} {
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s mode = %04o, want %04o", dir, info.Mode().Perm(), want)
		}
	}
}

func TestALooseLockFileIsTightened(t *testing.T) {
	path := writeFile(t, "eth0=direct\n", 0o644)
	lock := filepath.Join(filepath.Dir(path), "."+fileName+".lock")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	setMode(t, lock, filePerm)
	if _, err := modeFile(path).Add(must("eth1=direct")); err != nil {
		t.Fatalf("Add() = %v", err)
	}
	if info, _ := os.Stat(lock); info.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode = %04o, want 0600", info.Mode().Perm())
	}
}

func TestALinkedLockFileIsRefused(t *testing.T) {
	path := writeFile(t, "eth0=direct\n", 0o644)
	target := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(filepath.Dir(path), "."+fileName+".lock")); err != nil {
		t.Fatal(err)
	}
	if _, err := modeFile(path).Add(must("eth1=direct")); err == nil {
		t.Fatal("Add() through a symlinked lock = nil error")
	}
	assertFile(t, path, "eth0=direct\n")
}

func TestUnchangedEditDoesNotRewrite(t *testing.T) {
	path := writeFile(t, "# keep\neth0=direct\n", 0o644)
	before, _ := os.Stat(path)
	if outcome, err := modeFile(path).Add(must("eth0=direct")); err != nil || outcome != ifpolicy.Present {
		t.Fatalf("Add() = %q, %v; want present", outcome, err)
	}
	after, _ := os.Stat(path)
	if !os.SameFile(before, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Error("an unchanged edit rewrote the file")
	}
}

// Two root writers at once (the CLI and the helper, or two helper instances)
// must not lose either edit: each writer re-reads the file under the lock.
// Each goroutine opens its own lock descriptor, so they contend exactly as
// separate processes do (niac-go#3500).
func TestConcurrentWritersLoseNothing(t *testing.T) {
	const writers = 24
	path := writeFile(t, "# shared\n", 0o644)
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Go(func() {
			if _, err := modeFile(path).Add(must(fmt.Sprintf("eth%d=direct", i))); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("Add() = %v", err)
	}
	got, err := modeFile(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != writers {
		t.Fatalf("file holds %d of %d entries; concurrent writers lost edits: %v", len(got), writers, formatAll(got))
	}
}

func TestAHeldLockIsReportedBusy(t *testing.T) {
	if testing.Short() {
		t.Skip("waits out the lock timeout")
	}
	path := writeFile(t, "eth0=direct\n", 0o644)
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(path), "."+fileName+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if _, err = modeFile(path).Add(must("eth1=direct")); !errors.Is(err, ifpolicy.ErrBusy) {
		t.Fatalf("Add() under a held lock = %v, want ErrBusy", err)
	}
	assertFile(t, path, "eth0=direct\n")
}

func TestNamesFile(t *testing.T) {
	file := ifpolicy.File[string]{Path: writeFile(t, "", 0), Trust: trustSelf(), Codec: ifpolicy.Names{}}
	for _, name := range []string{"eth0", "en16", "eth0"} {
		if _, err := file.Add(name); err != nil {
			t.Fatalf("Add(%s) = %v", name, err)
		}
	}
	if outcome, _, err := file.Replace("eth1"); err != nil || outcome != ifpolicy.Changed {
		t.Fatalf("Replace(eth1) = %q, %v", outcome, err)
	}
	if _, err := file.Remove("en16"); err != nil {
		t.Fatal(err)
	}
	assertFile(t, file.Path, "eth0\neth1\n")
}

// The way out for a later grammar, see the package's description.
func TestALineWithAControlCharacterRefusesTheFile(t *testing.T) {
	const later = "format\t2\neth0\n"
	file := ifpolicy.File[string]{Path: writeFile(t, later, 0o600), Trust: trustSelf(), Codec: ifpolicy.Names{}}
	if names, err := file.Load(); !errors.Is(err, ifpolicy.ErrMalformed) || len(names) != 0 {
		t.Errorf("Load = %q, %v; want nothing and ErrMalformed", names, err)
	}
	if _, err := file.Add("eth1"); !errors.Is(err, ifpolicy.ErrMalformed) {
		t.Errorf("Add = %v, want ErrMalformed", err)
	}
	if _, err := file.Remove("eth0"); !errors.Is(err, ifpolicy.ErrMalformed) {
		t.Errorf("Remove = %v, want ErrMalformed", err)
	}
	assertFile(t, file.Path, later)
}

func formatAll(entries []mode) []string {
	var out []string
	for _, entry := range entries {
		out = append(out, modes{}.Format(entry))
	}
	return out
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if want == "" {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file = %q, %v; want none", data, err)
		}
		return
	}
	if err != nil || string(data) != want {
		t.Fatalf("file = %q (%v), want %q", data, err, want)
	}
}

func assertNoTemp(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Errorf("temporary file %s left behind", entry.Name())
		}
	}
}

func assertErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("err = %v, want none", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want containing %q", err, want)
	}
}
