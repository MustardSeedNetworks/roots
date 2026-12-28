// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// exit is a command that ended with this status; -1 is one that was killed.
type exit int

func (e exit) Error() string { return fmt.Sprintf("exit status %d", int(e)) }
func (e exit) ExitCode() int { return int(e) }

const errExit1 = exit(1)

// answers is a package manager that answers each command with what is under its last words.
func answers(t *testing.T, said map[string]string, failing ...string) Runner {
	t.Helper()
	return answersEnding(t, errExit1, said, failing...)
}

// answersEnding has the failing commands end with status.
func answersEnding(t *testing.T, status exit, said map[string]string, failing ...string) Runner {
	t.Helper()
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		command := strings.TrimPrefix(name+" "+strings.Join(args, " "), "env LC_ALL=C ")
		for prefix, out := range said {
			if !strings.HasPrefix(command, prefix) {
				continue
			}
			for _, fails := range failing {
				if fails == prefix {
					return []byte(out), status
				}
			}
			return []byte(out), nil
		}
		t.Errorf("unexpected command %q", command)
		return nil, errExit1
	}
}

// The answers are those of the released packages of the four products, healthy and cut off.
func TestDebIsWholeByItsRecord(t *testing.T) {
	for name, tc := range map[string]struct {
		record, verify string
		failing        []string
		whole          bool
	}{
		"healthy":                {record: "install ok installed 1.3.0", whole: true},
		"changed configuration":  {record: "install ok installed 1.3.0", verify: "??5?????? c /etc/widget.conf\n", whole: true},
		"documents left out":     {record: "install ok installed 1.3.0", verify: "missing     /usr/share/doc/widget/LICENSE\n", whole: true},
		"cut off while unpacked": {record: "install reinstreq half-installed 1.3.0"},
		"cut off in its script":  {record: "install ok half-configured 1.3.0"},
		"waiting for triggers":   {record: "install ok triggers-pending 1.3.0"},
		"removed":                {record: "deinstall ok config-files 1.3.0"},
		"on hold":                {record: "hold ok installed 1.3.0", whole: true},
		"another release":        {record: "install ok installed 1.2.0"},
		"changed program":        {record: "install ok installed 1.3.0", verify: "??5??????   /usr/bin/widget\n"},
		"missing program":        {record: "install ok installed 1.3.0", verify: "missing     /usr/bin/widget\n"},
		"not on record":          {record: "dpkg-query: no packages found matching widget\n", failing: []string{"dpkg-query"}},
		"cannot verify":          {record: "install ok installed 1.3.0", failing: []string{"dpkg --verify"}},
		"not understood":         {record: "install ok installed 1.3.0", verify: "dpkg: error: something new\n"},
	} {
		t.Run(name, func(t *testing.T) {
			run := answers(t, map[string]string{"dpkg-query": tc.record, "dpkg --verify": tc.verify}, tc.failing...)
			err := debMethod{systemd{run: run, unit: "widget"}}.Whole(t.Context(), "1.3.0")
			if (err == nil) != tc.whole {
				t.Errorf("Whole = %v, want whole %v", err, tc.whole)
			}
		})
	}
}

func TestRpmIsWholeByItsRecord(t *testing.T) {
	const healthy = "........P    /usr/bin/widget\n.M.......    /var/lib/widget\n.M.......    /var/log/widget\n"
	for name, tc := range map[string]struct {
		record, verify string
		failing        []string
		whole          bool
	}{
		"nothing differs":       {record: "1.3.0 ", whole: true},
		"healthy":               {record: "1.3.0 ", verify: healthy, failing: []string{"rpm -V"}, whole: true},
		"changed configuration": {record: "1.3.0 ", verify: "S.5....T.  c /etc/widget.conf\n", failing: []string{"rpm -V"}, whole: true},
		"cut off in its script": {record: "1.2.0 1.3.0 "},
		"another release":       {record: "1.2.0 "},
		"changed program":       {record: "1.3.0 ", verify: "S.5....T.    /usr/bin/widget\n", failing: []string{"rpm -V"}},
		"one that cannot be read": {
			record: "1.3.0 ", verify: "..?......    /usr/bin/widget\n", failing: []string{"rpm -V"},
		},
		"changed mode of the program": {record: "1.3.0 ", verify: ".M.......    /usr/bin/widget\n", failing: []string{"rpm -V"}},
		"changed mode elsewhere": {
			record: "1.3.0 ", verify: ".M.......    /usr/lib/systemd/system/widget.service\n", failing: []string{"rpm -V"},
		},
		"changed owner of the data": {record: "1.3.0 ", verify: ".M...U...    /var/lib/widget\n", failing: []string{"rpm -V"}},
		"capabilities elsewhere":    {record: "1.3.0 ", verify: "........P    /usr/lib/widget/helper\n", failing: []string{"rpm -V"}},
		"missing program":           {record: "1.3.0 ", verify: healthy + "missing     /usr/lib/widget/helper\n", failing: []string{"rpm -V"}},
		"not on record":             {record: "package widget is not installed\n", failing: []string{"rpm -q"}},
		"cannot verify":             {record: "1.3.0 ", failing: []string{"rpm -V"}},
		"not understood":            {record: "1.3.0 ", verify: "error: rpmdb: something new\n", failing: []string{"rpm -V"}},
	} {
		t.Run(name, func(t *testing.T) {
			run := answers(t, map[string]string{"rpm -q": tc.record, "rpm -V": tc.verify}, tc.failing...)
			err := rpmMethod{systemd: systemd{run: run, unit: "widget"}, exe: "/usr/bin/widget"}.Whole(t.Context(), "1.3.0")
			if (err == nil) != tc.whole {
				t.Errorf("Whole = %v, want whole %v", err, tc.whole)
			}
		})
	}
}

// A list that was cut off has not said everything.
func TestAListThatWasCutOffIsNoAnswer(t *testing.T) {
	run := answersEnding(t, -1, map[string]string{
		"dpkg-query": "install ok installed 1.3.0", "dpkg --verify": "",
		"rpm -q": "1.3.0 ", "rpm -V": "........P    /usr/bin/widget\n",
	}, "dpkg --verify", "rpm -V")
	host := systemd{run: run, unit: "widget"}
	for _, method := range []wholeTeller{debMethod{host}, rpmMethod{systemd: host, exe: "/usr/bin/widget"}} {
		if err := method.Whole(t.Context(), "1.3.0"); err == nil {
			t.Errorf("%T takes an unfinished list for a whole installation", method)
		}
	}
}

func TestMacIsWholeByItsReceipt(t *testing.T) {
	const (
		owner = "volume: /\npath: /usr/local/widget/widget\n\npkgid: com.widget.pkg\npkg-version: 1.3.0\ninstall-time: 1\nmode: 100755\n"
		info  = "package-id: com.widget.pkg\nversion: 1.3.0\nvolume: /\nlocation: \ninstall-time: 1\n"
		files = "./usr/local/widget/widget\t100755\t0/0\t7\t4711\n"
	)
	for name, tc := range map[string]struct {
		owner, info, files, content, sum string
		failing                          []string
		whole                            bool
	}{
		"healthy":         {whole: true},
		"another release": {info: strings.Replace(info, "1.3.0", "1.2.0", 1)},
		"elsewhere":       {info: strings.Replace(info, "location: ", "location: opt", 1)},
		"no receipt":      {owner: "volume: /\npath: /usr/local/widget/widget\n"},
		"two receipts":    {owner: owner + "\npkgid: com.other.pkg\n"},
		"changed, same size": {
			sum: "4712 7 /usr/local/widget/widget\n",
		},
		"changed size":        {content: "program that grew"},
		"missing file":        {files: files + "./usr/local/widget/LICENSE\t100644\t0/0\t7\t4711\n"},
		"no files listed":     {files: "\n"},
		"list not understood": {files: "./usr/local/widget/widget 100755\n"},
		"list cannot be read": {failing: []string{"lsbom -f /var/db/receipts/com.widget.pkg.bom"}},
	} {
		t.Run(name, func(t *testing.T) {
			or := func(value, otherwise string) string {
				if value == "" {
					return otherwise
				}
				return value
			}
			root := t.TempDir()
			program := filepath.Join(root, "usr", "local", "widget", "widget")
			if err := os.MkdirAll(filepath.Dir(program), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(program, []byte(or(tc.content, "program")), 0o600); err != nil {
				t.Fatal(err)
			}
			run := answers(t, map[string]string{
				"pkgutil --file-info": or(tc.owner, owner), "pkgutil --pkg-info com.widget.pkg": or(tc.info, info),
				"lsbom -f /var/db/receipts/com.widget.pkg.bom": or(tc.files, files),
				"cksum": or(tc.sum, "4711 7 /usr/local/widget/widget\n"),
			}, tc.failing...)
			err := darwinMethod{run: run, exe: "/usr/local/widget/widget", root: root}.Whole(t.Context(), "1.3.0")
			if (err == nil) != tc.whole {
				t.Errorf("Whole = %v, want whole %v", err, tc.whole)
			}
		})
	}
}

// recordedInstaller is Windows Installer with a record that the test sets.
type recordedInstaller struct {
	fakeInstaller

	releases             map[string]string
	local, working       bool
	stateErr, workingErr error
}

func (r recordedInstaller) Installed() ([]string, error) {
	return slices.Sorted(maps.Keys(r.releases)), nil
}
func (r recordedInstaller) Property(code, _ string) (string, error) { return r.releases[code], nil }
func (r recordedInstaller) Local(string) (bool, error)              { return r.local, r.stateErr }
func (r recordedInstaller) Working() (bool, error)                  { return r.working, r.workingErr }

func TestWindowsIsWholeByItsRecord(t *testing.T) {
	only := map[string]string{"{1}": "1.3.0"}
	broken := errors.New("no answer")
	for name, tc := range map[string]struct {
		installer recordedInstaller
		whole     bool
		want      error
	}{
		"healthy":                    {recordedInstaller{releases: only, local: true}, true, nil},
		"cut off, no entry":          {recordedInstaller{local: true}, false, errNotOnRecord},
		"another release":            {recordedInstaller{releases: map[string]string{"{1}": "1.2.0"}, local: true}, false, errNotOnRecord},
		"the release before as well": {recordedInstaller{releases: map[string]string{"{1}": "1.3.0", "{2}": "1.2.0"}, local: true}, false, nil},
		"on record only":             {recordedInstaller{releases: only}, false, nil},
		"no state":                   {recordedInstaller{releases: only, local: true, stateErr: broken}, false, broken},
		"it is working":              {recordedInstaller{releases: only, local: true, working: true}, false, errPackagesBusy},
		"nobody knows if it works":   {recordedInstaller{releases: only, local: true, workingErr: broken}, false, broken},
	} {
		t.Run(name, func(t *testing.T) {
			err := msiMethod{installer: tc.installer}.Whole(t.Context(), "1.3.0")
			if (err == nil) != tc.whole || tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("Whole = %v, want whole %v and %v", err, tc.whole, tc.want)
			}
			if texts, _ := textsFor(err); (codesOf(texts) == textPackagesBusy) != errors.Is(tc.want, errPackagesBusy) {
				t.Errorf("Whole = %v, with the codes %+v", err, texts)
			}
		})
	}
}
