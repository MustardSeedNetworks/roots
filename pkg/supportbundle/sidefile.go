// SPDX-License-Identifier: BUSL-1.1

package supportbundle

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// A side file is a hidden name beside a destination: ".<name>.<tag>-<random>".
// The random part is what crypto/rand.Text returns, so a leftover from an
// interrupted restore, or a name someone planted, is never reused.
const (
	stagedTag  = "restore"
	asideTag   = "pre-restore"
	randomLen  = 26
	randomChar = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

func sideName(name, tag string) string {
	return path.Join(path.Dir(name), "."+path.Base(name)+"."+tag+"-"+rand.Text())
}

// SideFile reports whether the last element of name is a file of a [Replacement]'s own:
// a staged file, an original set aside during a commit, or a commit's record. A
// product skips these when it lists a directory to back it up or to decide what a
// restore removes, and an archive entry may never be one.
func SideFile(name string) bool {
	base := path.Base(name)
	_, _, ok := parseSide(base)
	return ok || slices.Contains(recordNames, base)
}

// parseSide splits a side file's base name into the destination's base name
// and the tag.
func parseSide(base string) (dest, tag string, ok bool) {
	rest, isHidden := strings.CutPrefix(base, ".")
	if !isHidden || len(rest) < randomLen+1 {
		return "", "", false
	}
	random := rest[len(rest)-randomLen:]
	for i := range len(random) {
		if !strings.ContainsRune(randomChar, rune(random[i])) {
			return "", "", false
		}
	}
	rest, ok = strings.CutSuffix(rest[:len(rest)-randomLen], "-")
	if !ok {
		return "", "", false
	}
	for _, tag = range []string{asideTag, stagedTag} {
		if dest, ok = strings.CutSuffix(rest, "."+tag); ok && dest != "" {
			return dest, tag, true
		}
	}
	return "", "", false
}

// sweep removes the side files an interrupted restore left beside name. A
// staged file is always safe to remove. An original set aside is removed only
// while name exists, since the live file then supersedes it; when name is
// missing the set-aside file may be the only copy, so sweep refuses and names
// it for the operator.
func sweep(dir *os.Root, name string, exists bool) error {
	parent, base := path.Dir(name), path.Base(name)
	entries, err := fs.ReadDir(dir.FS(), parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("supportbundle: list %s: %w", parent, err)
	}
	for _, entry := range entries {
		dest, tag, ok := parseSide(entry.Name())
		if !ok || dest != base {
			continue
		}
		side := path.Join(parent, entry.Name())
		if tag == asideTag && !exists {
			return fmt.Errorf("%w %s: an interrupted restore left the original at %s; move it back or delete it",
				ErrUnsafeTarget, name, side)
		}
		if err = dir.Remove(side); err != nil {
			return fmt.Errorf("supportbundle: remove the leftover %s: %w", side, err)
		}
	}
	return nil
}
