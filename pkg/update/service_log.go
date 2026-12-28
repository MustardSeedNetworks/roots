// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/MustardSeedNetworks/roots/pkg/redact"
	"github.com/MustardSeedNetworks/roots/pkg/runas"
)

// "It did not come up within a minute" says nothing about why. The service has
// usually said it in its log, which is gone from view once the previous release
// runs again. So the last lines the new release wrote are kept, once the previous
// release is back: the way back does not wait for a log.
//
// They are for who may install updates, and no redaction is certain. So they are
// not in the error, in the updater's log or in [UndoneUpdate], and only
// [LoadUndoneLog] returns them.

// UndoneLogName is where they are kept in the data directory. The service, which
// runs as an account of its own, cannot read them anywhere else. It wrote them, so
// they tell it nothing new.
const UndoneLogName = "update-undone-log.json"

// NeverExported names what a product leaves out of its backups and its support
// bundles, directly in the data directory. Who gets those need not be somebody who
// may install updates.
func NeverExported() []string { return []string{UndoneLogName, UndoneLogName + ".tmp"} }

// undoneLog belongs to the [UndoneUpdate] of the same time.
type undoneLog struct {
	At    time.Time `json:"at"`
	Lines []string  `json:"lines"`
}

// LoadUndoneLog reads the last lines that the release of [LoadUndoneUpdate] wrote
// to its log, as plain text. A secret that nothing names can still be in them, such
// as a passphrase of words or a line of a private key: show them only to somebody
// who may install updates, and never as HTML. There are none on Windows.
func LoadUndoneLog(dataDir, running string) ([]string, error) {
	undone, found, err := LoadUndoneUpdate(dataDir, running)
	if err != nil || !found {
		return nil, err
	}
	var log undoneLog
	if found, err = readFile(dataDir, UndoneLogName, &log); err != nil || !found {
		return nil, err
	}
	if !log.At.Equal(undone.At) {
		return nil, nil // of an earlier update
	}
	return log.Lines, nil
}

const (
	logLines     = 5
	logLineRunes = 200
	// logWindow is how much of the end of a log is looked at.
	logWindow = 32 << 10
	// logTimeout bounds asking for it.
	logTimeout = 10 * time.Second
)

type (
	// serviceLogger is a [Method] that can find the service's log. markLog is
	// called when the previous release has stopped, and what it returns when the new
	// one has failed.
	serviceLogger interface {
		markLog(ctx context.Context) (failed func() readLog)
	}
	// readLog reads what was written between the two, or the end of that.
	readLog func(ctx context.Context) ([]byte, error)
)

// markLog is the method's, for one that has it.
func (u *Updater) markLog(ctx context.Context) func() readLog {
	if method, ok := u.systemMethod().(serviceLogger); ok {
		return method.markLog(ctx)
	}
	return func() readLog { return nil }
}

// keepLog adds the end of the service's log to what the UI knows of the update that
// was undone, in place of what an earlier failure left. The service can write where
// that is, so whatever has the name goes, and nothing in it is followed.
func (u *Updater) keepLog(ctx context.Context, read readLog) {
	if err := u.dropShown(UndoneLogName); err != nil {
		u.log().WarnContext(ctx, "an earlier end of the service's log is still there", "event", "update.service_log_not_dropped", "error", err)
		return
	}
	undone, found := u.undone()
	if read == nil || !found || ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, logTimeout)
	defer cancel()
	text, err := read(ctx)
	log := undoneLog{At: undone.At, Lines: LogLines(u.Redact, text)}
	for data, tooLong := json.Marshal(log); tooLong == nil && len(data) >= maxFileBytes && len(log.Lines) > 0; data, tooLong = json.Marshal(log) {
		log.Lines = log.Lines[1:]
	}
	if len(log.Lines) > 0 {
		err = errors.Join(err, writeFile(u.DataDir, UndoneLogName, log))
	}
	if err != nil {
		u.log().WarnContext(ctx, "the end of the service's log could not be kept", "event", "update.service_log_not_kept", "error", err)
	}
}

// A product's log is written for its administrator, so it can name more than an
// error does. These lines are shown elsewhere, and lose more than they have to
// rather than too little: what follows the name of a credential, the path of a URL
// (a webhook's secret is there), an account at a host, the setup code's file, and
// anything long that looks like a token.
var (
	namedSecret = regexp.MustCompile(`(?i)(\b|_)((?:setup|recovery|backup)[ _-]?codes?|licen[sc]e[ _-]?keys?|` +
		`pre-?shared[ _-]?keys?|psk|communit(?:y|ies))("?\s*[:=]\s*"?|\s+(?:is\s+)?)(?:\[[^\]]*\]|[^\s,;"]+)`)
	urlRest   = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://[^\s/?#"'<>]+)[/?#][^\s"'<>]*`)
	account   = regexp.MustCompile(`[^\s@"'=/]+@([A-Za-z0-9.:\[-])`)
	setupFile = regexp.MustCompile(`(?i)[^\s"'=]*(?:setup[_-]?code|[/\\](?:auth-)?setup[/\\])[^\s"']*`)
	longRun   = regexp.MustCompile(`[A-Za-z0-9_+=-]{20,}`)
	// terminalCode is what a program writes to steer a terminal: a sequence such as
	// a colour, a string such as a link's address, or a single code. One can be cut
	// short by the end of its line.
	terminalCode = regexp.MustCompile(`(?:\x1b\[|\x{9b})[0-?]*[ -/]*[@-~]?|` +
		`(?:\x1b[\]PX^_]|[\x{90}\x{98}\x{9d}-\x{9f}])[^\x07\x1b\x{9c}\n]*(?:\x07|\x1b\\|\x{9c})?|` +
		`\x1b[ -/]*[0-~]?`)
	// writtenCode is a line end or another character that does not show, as a
	// structured log writes it.
	writtenCode = regexp.MustCompile(`(?i)\\+(?:[abfnrtv]|x[0-9a-f]{2}|u[0-9a-f]{4})`)
	// notASCII also covers what counts as a letter and shows nothing.
	notASCII = regexp.MustCompile(`[^\x00-\x7f]`)
)

// withheld stands for the lines when they are left out.
const withheld = "The log lines are left out because they may contain secrets. Read them in the service log on the host."

// withoutHidden is text with instead in the place of terminal codes and other
// characters that do not show. Any space but a line end is a plain one.
func withoutHidden(text, instead string) string {
	var b strings.Builder
	for _, r := range terminalCode.ReplaceAllString(text, instead) {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteString(instead)
		}
	}
	return b.String()
}

func scrub(redactor *redact.Redactor, text string) string {
	text = redactor.Cause(text)
	text = urlRest.ReplaceAllString(text, "${1}/"+redact.Placeholder)
	text = namedSecret.ReplaceAllString(text, "${1}${2}${3}"+redact.Placeholder)
	text = account.ReplaceAllString(text, redact.Placeholder+"@${1}")
	text = setupFile.ReplaceAllString(text, redact.Placeholder)
	return longRun.ReplaceAllStringFunc(text, func(run string) string {
		if strings.ContainsAny(run, "0123456789") && strings.ContainsFunc(run, unicode.IsLetter) {
			return redact.Placeholder
		}
		return run
	})
}

// LogLines are the lines an undone update keeps of text, the end of the service's
// log: the last few, without the secrets that can be recognized, or one sentence
// instead if what does not show may hide any. A product's test
// shows with it what goes from the lines it writes itself, and what stays. The
// service wrote them, and perhaps a peer of it, so nothing in them may steer a
// terminal.
func LogLines(redactor *redact.Redactor, text []byte) []string {
	if redactor == nil {
		redactor = redact.New(redact.Options{})
	}
	// Bytes that are no text do not show either.
	valid := strings.ToValidUTF8(string(text), "\x00")
	joined := withoutHidden(valid, "")
	scrubbed := scrub(redactor, joined)
	// What does not show can stand inside the name of a credential, which is found
	// only without it, or between two words, which are found only apart.
	without := notASCII.ReplaceAllString(joined, "")
	apart := notASCII.ReplaceAllString(withoutHidden(valid, " "), " ")
	if without != apart && (scrubbed != joined || scrub(redactor, without) != without || scrub(redactor, apart) != apart) {
		return []string{withheld}
	}
	// The letter of a written one runs into the word after it.
	if scrub(redactor, writtenCode.ReplaceAllString(joined, " ")) != writtenCode.ReplaceAllString(scrubbed, " ") {
		return []string{withheld}
	}
	var lines []string
	for line := range strings.Lines(scrubbed) {
		runes := []rune(strings.TrimSpace(line))
		if len(runes) > logLineRunes {
			runes = append(runes[:logLineRunes-1], '…')
		}
		if len(runes) > 0 {
			lines = append(lines, string(runes))
		}
	}
	return lines[max(0, len(lines)-logLines):]
}

// markLog goes by the time. systemd's own words about the unit would crowd out the
// service's, so they count only if there is nothing else: it may not have run.
func (s systemd) markLog(context.Context) func() readLog {
	start := time.Now()
	return func() readLog {
		end := time.Now()
		return func(ctx context.Context) ([]byte, error) {
			for _, whose := range []string{"_SYSTEMD_UNIT=" + s.unit + ".service", "--unit=" + s.unit} {
				out, err := s.run(ctx, "journalctl", whose, "--since="+journalTime(start), "--until="+journalTime(end),
					"--lines="+strconv.Itoa(4*logLines), "--output=cat", "--no-pager", "--quiet")
				if err != nil || len(bytes.TrimSpace(out)) > 0 {
					return out, err
				}
			}
			return nil, nil
		}
	}
}

func journalTime(at time.Time) string {
	return fmt.Sprintf("@%d.%06d", at.Unix(), at.Nanosecond()/1000)
}

// markLog goes by the product's own log and by what launchd catches, a crash for
// one: it comes last.
func (m darwinMethod) markLog(ctx context.Context) func() readLog {
	files := []string{m.log}
	out, err := m.run(ctx, "plutil", "-extract", "StandardErrorPath", "raw", "-o", "-", m.plist)
	if err == nil {
		files = append(files, strings.TrimSpace(string(out)))
	}
	return markFiles(files...)
}

// markFiles notes how long the files are. One that is shorter later was started
// anew. They are read as soon as the new release has failed, which takes no waiting
// for a few kilobytes: going back may put an earlier log in their place. A file that
// cannot be read now is left out then, or its old lines would pass for new ones.
func markFiles(paths ...string) func() readLog {
	type mark struct {
		path string
		end  int64
	}
	var marks []mark
	var unread []error
	for _, path := range paths {
		if path == "" {
			continue
		}
		_, end, err := runas.ReadTail(path, 0, 0)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			unread = append(unread, err)
			continue
		}
		marks = append(marks, mark{path, end})
	}
	return func() readLog {
		var text []byte
		problems := slices.Clone(unread)
		for _, m := range marks {
			tail, _, err := runas.ReadTail(m.path, m.end, logWindow)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				problems = append(problems, err)
			}
			if len(tail) == logWindow { // it begins in the middle of a line
				_, tail, _ = bytes.Cut(tail, []byte("\n"))
			}
			text = append(append(text, tail...), '\n')
		}
		return func(context.Context) ([]byte, error) { return text, errors.Join(problems...) }
	}
}
