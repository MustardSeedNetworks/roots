// SPDX-License-Identifier: BUSL-1.1

package ifpolicy

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// maxFileBytes bounds what a load reads. A real policy is a few lines.
const maxFileBytes = 64 << 10

const (
	filePerm = 0o644
	dirPerm  = 0o755
)

var (
	// ErrUntrusted marks a file someone other than the operator account
	// could have written; it approves nothing.
	ErrUntrusted = errors.New("interface policy file is not trusted")
	// ErrMalformed marks a file that does not parse or contradicts itself;
	// it approves nothing and is never edited.
	ErrMalformed = errors.New("interface policy file is malformed")
	// ErrConflict means an edit would leave entries that contradict each
	// other; the file is left as it was.
	ErrConflict = errors.New("the entry contradicts the policy file")
	// ErrAbsent means the file does not hold the entry a removal or change
	// names.
	ErrAbsent = errors.New("the policy file does not hold that entry")
	// ErrOtherInterface means a change names two interfaces: a change edits
	// one interface's approval, and approving another is an addition.
	ErrOtherInterface = errors.New("a change keeps the interface it changes")
)

// Outcome is what an edit did to the file.
type Outcome string

const (
	// Added means the entry was appended.
	Added Outcome = "added"
	// Present means the file already said this; nothing was written.
	Present Outcome = "present"
	// Changed means a replace or change rewrote the file.
	Changed Outcome = "changed"
	// Removed means the entry was withdrawn.
	Removed Outcome = "removed"
)

// File is one policy file and the grammar of its entries.
type File[E any] struct {
	// Path is the file's absolute location, fixed per product and OS.
	Path string
	// Trust says whose files count as the operator's.
	Trust Trust
	// Codec reads and reconciles entries.
	Codec Codec[E]
}

// Load reads and parses the file. A file that does not exist holds nothing
// and is not an error.
func (f File[E]) Load() ([]E, error) {
	lines, err := readLines(f.Path, f.Trust)
	if err != nil {
		return nil, err
	}
	return f.parseLines(lines)
}

// Add appends entry unless a line already holds it. It refuses one that
// contradicts the file with [ErrConflict].
func (f File[E]) Add(entry E) (Outcome, error) {
	line, err := checkEntry(f.Codec, entry)
	if err != nil {
		return "", err
	}
	return f.edit(func(lines []string, _ []E) ([]string, Outcome, error) {
		if slices.ContainsFunc(lines, f.holds(line)) {
			return lines, Present, nil
		}
		return append(lines, line), Added, nil
	})
}

// Replace records entry the way the codec's Transition decides, replacing
// what it contradicts, and returns what it replaced.
func (f File[E]) Replace(entry E) (Outcome, Approval[E], error) {
	if _, err := checkEntry(f.Codec, entry); err != nil {
		return "", Approval[E]{}, err
	}
	var approval Approval[E]
	outcome, err := f.edit(func(lines []string, entries []E) ([]string, Outcome, error) {
		var kept []string
		var err error
		approval, kept, err = f.transitionLines(lines, entries, entry)
		return kept, Changed, err
	})
	if err != nil {
		return "", Approval[E]{}, err
	}
	return outcome, approval, nil
}

// Remove withdraws entry's line, keeping comments and every other approval.
// It wraps [ErrAbsent] when no line holds it.
func (f File[E]) Remove(entry E) (Outcome, error) {
	return f.edit(func(lines []string, _ []E) ([]string, Outcome, error) {
		kept, err := f.without(lines, entry)
		return kept, Removed, err
	})
}

// Change swaps from for to on the same interface, as an administrator editing
// one approval means it: from goes, then to joins what is left the way the
// codec's Transition decides. Replaced lists from first.
func (f File[E]) Change(from, to E) (Outcome, Approval[E], error) {
	if f.Codec.Interface(from) != f.Codec.Interface(to) {
		return "", Approval[E]{}, fmt.Errorf("%w: %s to %s",
			ErrOtherInterface, f.Codec.Format(from), f.Codec.Format(to))
	}
	if _, err := checkEntry(f.Codec, to); err != nil {
		return "", Approval[E]{}, err
	}
	var approval Approval[E]
	outcome, err := f.edit(func(lines []string, _ []E) ([]string, Outcome, error) {
		kept, err := f.without(lines, from)
		if err != nil {
			return nil, "", err
		}
		entries, err := f.parseLines(kept)
		if err != nil {
			return nil, "", err
		}
		approval, kept, err = f.transitionLines(kept, entries, to)
		if err != nil {
			return nil, "", err
		}
		approval.Replaced = append([]E{from}, approval.Replaced...)
		return kept, Changed, nil
	})
	if err != nil {
		return "", Approval[E]{}, err
	}
	return outcome, approval, nil
}

// edit runs change on the file's current lines under the file's lock and
// writes what it returns. Lines equal to the current ones write nothing and
// report [Present], whatever change named, so a no-op is never reported as a
// change. The current file must be trusted and well formed, and the result
// must be consistent, so a bad edit never replaces a good file.
func (f File[E]) edit(change func(lines []string, entries []E) ([]string, Outcome, error)) (Outcome, error) {
	dir := filepath.Dir(f.Path)
	// #nosec G301 -- the product's service account reads the operator's policy
	// file through this directory, and it is neither the owner nor the group.
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	unlock, err := lockFile(f.Path, f.Trust)
	if err != nil {
		return "", err
	}
	defer unlock()

	lines, err := readLines(f.Path, f.Trust)
	if err != nil {
		return "", err
	}
	current := trimTrailingBlank(lines)
	entries, err := f.parseLines(current)
	if err != nil {
		return "", err
	}
	updated, outcome, err := change(slices.Clone(current), entries)
	if err != nil {
		return "", err
	}
	if slices.Equal(updated, current) {
		return Present, nil
	}
	if err = f.consistent(updated); err != nil {
		return "", err
	}
	data := []byte(strings.Join(updated, "\n") + "\n")
	if len(data) > maxFileBytes {
		return "", fmt.Errorf("%w: the file would grow past %d bytes, which no load reads", ErrConflict, maxFileBytes)
	}
	if err = writeAtomic(f.Path, data); err != nil {
		return "", err
	}
	return outcome, nil
}

// transitionLines applies the codec's Transition to the file's lines.
func (f File[E]) transitionLines(lines []string, entries []E, entry E) (Approval[E], []string, error) {
	approval := f.Codec.Transition(entries, entry)
	result, err := checkEntry(f.Codec, approval.Result)
	if err != nil {
		return Approval[E]{}, nil, err
	}
	// A transition edits the approved interface only: the helper checked
	// that interface against the host, and nothing else.
	iface := f.Codec.Interface(entry)
	for _, touched := range append([]E{approval.Result}, approval.Replaced...) {
		if f.Codec.Interface(touched) != iface {
			return Approval[E]{}, nil, fmt.Errorf("%w: approving %s would edit %s",
				ErrOtherInterface, f.Codec.Format(entry), f.Codec.Format(touched))
		}
	}
	kept := slices.DeleteFunc(lines, func(line string) bool {
		return slices.ContainsFunc(approval.Replaced, func(old E) bool { return f.holds(f.Codec.Format(old))(line) })
	})
	if !slices.ContainsFunc(kept, f.holds(result)) {
		kept = append(kept, result)
	}
	return approval, kept, nil
}

// without is lines less the one holding entry.
func (f File[E]) without(lines []string, entry E) ([]string, error) {
	text := f.Codec.Format(entry)
	kept := slices.DeleteFunc(slices.Clone(lines), f.holds(text))
	if len(kept) == len(lines) {
		return nil, fmt.Errorf("%w: %s", ErrAbsent, text)
	}
	return kept, nil
}

// holds matches a file line that holds the entry whose canonical text is
// text. A comment never matches, even one that names the entry.
func (f File[E]) holds(text string) func(string) bool {
	return func(line string) bool {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			return false
		}
		entry, err := f.Codec.Parse(line)
		return err == nil && f.Codec.Format(entry) == text
	}
}

// consistent checks an edit's result: every entry line parses and the codec
// finds no contradiction. A failure is [ErrConflict]; the file is not written.
func (f File[E]) consistent(lines []string) error {
	entries, err := f.entries(lines)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	if err = f.Codec.Validate(entries); err != nil {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return nil
}

// parseLines reads one entry per line, skipping blanks and comments, and
// refuses the whole file when any line is bad or the entries contradict.
func (f File[E]) parseLines(lines []string) ([]E, error) {
	entries, err := f.entries(lines)
	if err == nil {
		err = f.Codec.Validate(entries)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrMalformed, f.Path, err)
	}
	return entries, nil
}

// entries parses every line that is not blank or a comment.
func (f File[E]) entries(lines []string) ([]E, error) {
	var entries []E
	for i, line := range lines {
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		entry, err := f.Codec.Parse(text)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func untrusted(path string, reason error) error {
	return fmt.Errorf("%w: %s: %w", ErrUntrusted, path, reason)
}

// readLines returns the file's raw lines after the trust check, or nil for a
// file that does not exist.
func readLines(path string, trust Trust) ([]string, error) {
	file, err := openTrusted(path, trust)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, ErrUntrusted) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > maxFileBytes {
		return nil, fmt.Errorf("%w: %s is larger than %d bytes", ErrMalformed, path, maxFileBytes)
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), nil
}

func trimTrailingBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// writeAtomic replaces path with data through a temporary file in the same
// directory. Its fixed name is safe because only the lock holder writes.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("open %s: %w", dir, err)
	}
	defer func() { _ = root.Close() }()

	name := filepath.Base(path)
	temp := "." + name + ".tmp"
	if removeErr := root.Remove(temp); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
		return fmt.Errorf("clear %s: %w", temp, removeErr)
	}
	file, err := createReadableTemp(root, dir, temp)
	if err != nil {
		return fmt.Errorf("create %s: %w", temp, err)
	}
	if err = writeAndClose(file, data); err != nil {
		_ = root.Remove(temp)
		return fmt.Errorf("write %s: %w", temp, err)
	}
	if err = root.Rename(temp, name); err != nil {
		_ = root.Remove(temp)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}

func writeAndClose(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
