// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// leftFile is where the user can read what an uninstall left behind: the window of
// Windows Installer has only a text that was fixed when the package was built, and
// names this file. In Program Files only administrators can make one, and everyone can
// read it: Windows goes by the folder there, not by the mode.
func (p Product) leftFile(programs string) string {
	return filepath.Join(programs, p.Name+" - left after removal.txt")
}

// finish ends an install or an uninstall that can no longer be undone.
func finish(s setup) error {
	programs := filepath.Dir(s.own)
	text, err := s.whatIsLeft()
	if text == "" {
		if removeErr := os.Remove(s.leftFile(programs)); !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	} else {
		text = fmt.Sprintf("%s %s was removed on %s, but this stayed:\n\n%s\n", s.Name, s.Version, time.Now().Format(time.DateTime), text)
		err = errors.Join(err, os.WriteFile(s.leftFile(programs), []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o600), s.report(s.Service, text))
	}
	return errors.Join(err, drop(s.own))
}

// finishInstall is finish for an install. If an uninstall went on after an install that
// was cut off, Windows finishes that one first, and the uninstall still needs the folder.
func finishInstall(s setup) error {
	if program, err := s.serviceProgram(); err != nil || program == "" {
		return err
	}
	return finish(s)
}

// whatIsLeft is nothing while a version of the product is installed.
func (s setup) whatIsLeft() (string, error) {
	program, err := s.serviceProgram()
	if program != "" {
		return "", err
	}
	placed, ownErr := verified(s.own)
	if ownErr == nil && !placed {
		ownErr = errors.New("the first one did not")
	}
	f, foundErr := s.found()
	if ownErr = errors.Join(ownErr, foundErr); ownErr != nil {
		return fmt.Sprintf("The installer's own steps did not all run (%v), so its scheduled tasks and its trusted certificate can still be there. "+
			"Install %s again and then remove it", ownErr, s.Name), err
	}
	var texts []string
	for _, step := range slices.Sorted(maps.Keys(f.Left)) {
		texts = append(texts, f.Left[step])
	}
	return strings.Join(texts, "\n\n"), err
}

// report fails when finish has left its file. It runs after the uninstall, which it
// can no longer undo, and as the user.
func report(p Product, _ io.Writer) error {
	programs, err := programFiles()
	if err != nil {
		return err
	}
	return p.reportLeft(programs)
}

func (p Product) reportLeft(programs string) error {
	_, err := os.Stat(p.leftFile(programs))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return errors.Join(fmt.Errorf("%s is removed, but something of it stayed, see %s", p.Name, p.leftFile(programs)), err)
}
