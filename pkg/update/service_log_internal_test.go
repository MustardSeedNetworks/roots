// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSystemdAsksTheJournalForTheTimeBetween(t *testing.T) {
	asks := regexp.MustCompile(`^journalctl \S+ --since=@(\d+\.\d{6}) --until=@(\d+\.\d{6}) --lines=20 --output=cat --no-pager --quiet$`)
	for own, want := range map[string]string{"line\n": "line\n", "": "it did not run\n"} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			s := systemd{unit: "widget", run: func(_ context.Context, name string, args ...string) ([]byte, error) {
				asked := name + " " + strings.Join(args, " ")
				if m := asks.FindStringSubmatch(asked); m == nil ||
					"@"+m[1] != journalTime(start) || "@"+m[2] != journalTime(start.Add(time.Minute)) {
					t.Errorf("asked %q", asked)
				}
				switch args[0] {
				case "_SYSTEMD_UNIT=widget.service":
					return []byte(own), nil
				case "--unit=widget":
					return []byte("it did not run\n"), nil
				}
				return nil, errors.New("unexpected: " + asked)
			}}
			failed := s.markLog(t.Context())
			time.Sleep(time.Minute)
			read := failed()
			time.Sleep(time.Minute) // the previous release is back
			if out, err := read(t.Context()); err != nil || string(out) != want {
				t.Errorf("read %q, %v; want %q", out, err, want)
			}
		})
	}
}

func TestALogLineLosesItsSecrets(t *testing.T) {
	for _, line := range []string{
		"GET https://host/x?token=PLANT&a=b", "https://u:PLANT@host/x", "posting to https://hooks.example/T0/PLANT: 404",
		"setup code: PLANT-1234", "the setup code is PLANT-1234", "setup_code=PLANT", `{"setupCode":"PLANT"}`,
		`msg="setup code written" path=/var/lib/PLANT/setup-code`, "read it in /var/lib/widget/auth-setup/PLANT", `in C:\ProgramData\Widget\setup\PLANT`, "recovery code PLANT", "MSN1.PLANTabc.PLANTsig",
		"license key PLANT refused", "license_key=PLANT", "community PLANT refused", "communities=[PLANT PLANT2]",
		`"community": "PLANT"`, "SNMP v2c PLANT@10.0.0.1", "csrf token PLANT", "Cookie: session=PLANT", "wpa_psk=PLANT",
		"pre-shared key PLANT", "accepted msn_PLANT0123456789abcdef",
		"\x1b[34mcommunity PLANT refused\x1b[0m", "\x1b[1;31msetup code\x1b[0m PLANT", "comm\x1b[0munity PLANT", "community \x1b[31m PLANT",
		"set\x1b]0;title\x07up code PLANT", "\x1b(Bpsk PLANT", "\u009b31mpsk PLANT", "\x1bcsetup code PLANT",
		"comm\x07unity PLANT", "set\x00up code PLANT", "comm\u200bunity PLANT", "community\u00a0PLANT",
		"done\x07community PLANT", "done\x1b[0mcommunity PLANT", "comm\x07unity PLANT1 done\x07community PLANT2",
	} {
		if got := LogLines(nil, []byte(line)); len(got) != 1 || strings.Contains(got[0], "PLANT") {
			t.Errorf("%q became %q", line, got)
		}
	}
	for _, line := range []string{
		"listen tcp 0.0.0.0:8443: bind: address already in use", "open /var/lib/widget/widget.db: permission denied",
		"migration 54: no such column: samples.rssi", "panic: runtime error: index out of range [3] with length 3",
	} {
		if got := LogLines(nil, []byte(line)); len(got) != 1 || got[0] != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

func TestALogLineLosesItsTerminalCodes(t *testing.T) {
	for line, want := range map[string]string{
		"\x1b[34mDaemon started\x1b[0m\n\x1b[34m\nstopping\x1b[0m\n": "Daemon started|stopping",
		"cut short\x1b[3\nnext":                                      "cut short|next",
		"cut short\x1b]8;;https://host\nnext":                        "cut short|next",
		"see \x1b]8;;https://host/x\x1b\\the page\x1b]8;;\x1b\\ now": "see the page now",
		"\x1b]0;title\x07\x1b7ready\x1b8\x1b[2K\x1b[?25h":            "ready",
		"items[3] = [31m]":                                           "items[3] = [31m]",
	} {
		if got := strings.Join(LogLines(nil, []byte(line)), "|"); got != want {
			t.Errorf("%q became %q, want %q", line, got, want)
		}
	}
}

// Text with a secret and something that does not show is left out whole; without a
// secret it stays readable, colours or not.
func TestLogLinesAreLeftOutOnlyForASecret(t *testing.T) {
	begin, end := "-----BEGIN "+"PRIVATE KEY-----", "-----END "+"PRIVATE KEY-----"
	for text, want := range map[string]string{
		"before\ndone\x07community PLANT\nafter":             withheld,
		"done\x07community\nPLANT":                           withheld,
		"comm\u034funity PLANT":                              withheld,
		"El servicio se detuvo: la dirección ya está en uso": "El servicio se detuvo: la dirección ya está en uso",
		"comm\xffunity PLANT":                                withheld,
		"setup\x1b[0m code:\nPLANT":                          withheld,
		"\x1b[34mcommunity PLANT refused\x1b[0m":             withheld,
		"-----BEGIN\x07" + "PRIVATE KEY-----\nPLANT\n" + end: withheld,
		"\x1b[31m" + begin + "\nPLANT\n" + end + " " + begin + "\x1b[0m\nPLANT\n" + end + "\nafter": withheld,
		`level=ERROR error="refused\ncommunity PLANT"`:                                              withheld,
		`msg="refused\\ncommunity PLANT"`:                                                           withheld,
		`msg="{\"error\":\"refused\\ncommunity PLANT\"}"`:                                           withheld,
		`{"error":"refused\u001Bcommunity PLANT"}`:                                                  withheld,
		`{"error":"refused\u0007password=PLANT"}`:                                                   withheld,
		`level=ERROR error="refused\nbind: address in use"`:                                         `level=ERROR error="refused\nbind: address in use"`,
		`msg="failed\nsee C:\\temp\\new" community PLANT`:                                           `msg="failed\nsee C:\\temp\\new" community [REDACTED]`,
		"community PLANT refused":                                                                   "community [REDACTED] refused",
		"community\tPLANT refused\r\n":                                                              "community [REDACTED] refused",
		"\x1b[31mERROR: \x1b[0mlisten tcp 0.0.0.0:8443: bind: address already in use\nstopped":      "ERROR: listen tcp 0.0.0.0:8443: bind: address already in use|stopped",
	} {
		if got := strings.Join(LogLines(nil, []byte(text)), "|"); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
	if len(withheld) > logLineRunes {
		t.Errorf("the sentence has %d characters, more than a line may have", len(withheld))
	}
}

// What no rule can know gets through. Only who may install updates is shown the
// lines, and that is what protects these.
func TestALogLineKeepsWhatNothingNames(t *testing.T) {
	for _, line := range []string{
		"cannot join with correct-horse-battery-staple", // a passphrase of words
		"Zm9v/YmFy/cXV4/Zm9v/YmFy/cXV4",                 // a line of a PEM body can be like this
	} {
		if got := LogLines(nil, []byte(line)); len(got) != 1 || got[0] != line {
			t.Errorf("%q became %q: the documented limit is not one any more", line, got)
		}
	}
}

// launchd's file comes after the product's own: a crash is in there.
func TestLaunchdReadsBothLogs(t *testing.T) {
	dir := t.TempDir()
	own, caught := filepath.Join(dir, "widget.log"), filepath.Join(dir, "widget.error.log")
	m := darwinMethod{plist: "/widget.plist", log: own, run: func(_ context.Context, name string, args ...string) ([]byte, error) {
		if got := name + " " + strings.Join(args, " "); got != "plutil -extract StandardErrorPath raw -o - /widget.plist" {
			return nil, errors.New("unexpected: " + got)
		}
		return []byte(caught + "\n"), nil
	}}
	appendFile(t, own, "before\n")
	failed := m.markLog(t.Context()) // the other file is not there yet
	appendFile(t, own, "after\n")
	appendFile(t, caught, "panic\n")
	read := failed()
	if err := os.Remove(own); err != nil { // going back can do that
		t.Fatal(err)
	}
	text, err := read(t.Context())
	if got := strings.Join(LogLines(nil, text), ","); err != nil || got != "after,panic" {
		t.Errorf("read %q, %v; want after,panic", got, err)
	}
}

func TestAFileLogIsReadFromTheMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "widget.log")
	appendFile(t, path, strings.Repeat("an earlier line\n", 10))
	failed := markFiles(path, "")
	expect := func(want string) {
		t.Helper()
		text, err := failed()(t.Context())
		if got := strings.Join(LogLines(nil, text), ","); err != nil || got != want {
			t.Errorf("read %q, %v; want %q", got, err, want)
		}
	}
	expect("")
	appendFile(t, path, "one\ntwo\n")
	expect("one,two")
	if err := os.WriteFile(path, []byte("started anew\n"), 0o600); err != nil { // rotated
		t.Fatal(err)
	}
	expect("started anew")
	appendFile(t, path, strings.Repeat("x", 2*logWindow)+"\nthe end\n")
	expect("the end")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	expect("")
}

// Old lines do not pass for new ones when the file could not be read at the mark.
func TestAFileThatCouldNotBeMarkedIsLeftOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "widget.log")
	if err := os.Mkdir(path, 0o700); err != nil { // no file, so it is not read
		t.Fatal(err)
	}
	failed := markFiles(path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	appendFile(t, path, "an earlier line\n")
	if text, err := failed()(t.Context()); len(LogLines(nil, text)) != 0 || err == nil {
		t.Errorf("read %q, %v; want nothing and why", text, err)
	}
}

func TestACancelledRunReadsNoLog(t *testing.T) {
	u := &Updater{Product: Product{Name: "widget"}, DataDir: t.TempDir(), DataDirTrust: testDataDirTrust(t), place: t.TempDir()}
	if err := u.holdUndone(t.Context(), "0.29.0", errors.New("no answer")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	u.keepLog(ctx, func(context.Context) ([]byte, error) {
		t.Error("the log was read")
		return nil, nil
	})
}
