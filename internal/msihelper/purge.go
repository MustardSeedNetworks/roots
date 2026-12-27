// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// purgeTimeout is for files that a program which has just ended still holds.
var purgeTimeout = 15 * time.Second

// One look is not enough for stopPrograms. A command line that runs the program several
// times starts the next copy a moment after one has ended, and the first start of a new
// file takes Windows a moment before there is a process. So it looks again until none
// has come for quietTime, and for no longer than startersTimeout.
const (
	lookAgain       = 100 * time.Millisecond
	quietTime       = 2 * time.Second
	startersTimeout = 10 * time.Second
)

// maxSaid is how many of the files that stayed are named in the log.
const maxSaid = 20

// purgeUpdater removes the updater's copies of the data, which are beside the data
// folder. Only a folder that nobody but the system and administrators can change is
// the updater's. A file or a link goes
// without a question, because it holds no copy of the data. What stays is reported,
// whoever owns it.
func purgeUpdater(s setup) error {
	const step = "PurgeUpdater"
	parent := filepath.Dir(s.data)
	allStay := func(why error) error {
		return s.leave(step, fmt.Sprintf("The updater's copies of the data in %s were not removed (%v). An administrator "+
			"should look for folders there whose names begin with .%s-, and at what is in them before deleting them", parent, why, s.updater()))
	}
	if err := onlyAdministratorsChange(parent); err != nil {
		return allStay(err)
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return allStay(err)
	}
	defer root.Close()
	entries, err := os.ReadDir(parent)
	if err != nil {
		return allStay(err)
	}
	theirs := s.updatersNames()
	var left []string
	end := time.Now().Add(purgeTimeout)
	for _, entry := range entries {
		path := filepath.Join(parent, entry.Name())
		if !theirs.MatchString(entry.Name()) {
			continue
		}
		if entry.IsDir() { // a junction is none
			if err = onlyAdministratorsChange(path); err != nil {
				left = append(left, leftAlone(path, err))
				continue
			}
		}
		if err = s.remove(root, entry.Name(), end); err != nil {
			left = append(left, notRemoved(path, err))
		}
	}
	return s.leave(step, strings.Join(left, "\n"))
}

// onlyAdministratorsChange judges a folder on the way to something in it, and not by
// what is in it. The name is one that nobody can have put a link at.
func onlyAdministratorsChange(dir string) error {
	inside := filepath.Join(dir, rand.Text())
	real, err := securedir.Canonical(inside, securedir.Options{})
	if err == nil && !strings.EqualFold(real, inside) {
		err = fmt.Errorf("it leads to %s", filepath.Dir(real))
	}
	return err
}

// updatersNames matches the names of what the updater makes beside the data.
func (p Product) updatersNames() *regexp.Regexp {
	name := regexp.QuoteMeta(p.updater())
	return regexp.MustCompile(`(?i)^(\.` + name + `-(rollback|moving|updating|update-.+|taken-.+)|\.\.` + name + `-taken-\w+\.tmp-\w+)$`)
}

// updater is the product's name in what the updater makes.
func (p Product) updater() string { return strings.TrimSuffix(p.Program, filepath.Ext(p.Program)) }

// purgeData removes the data folder, when nothing is left that writes to it. It goes
// whoever could change what is in it, but only if the system or administrators own it:
// anyone can make a folder of that name.
func purgeData(s setup) error {
	if err := onlyAdministratorsChange(filepath.Dir(s.data)); err != nil {
		return s.leave("PurgeData", leftAlone(s.data, err))
	}
	real, err := securedir.Canonical(s.data, securedir.Options{})
	if err != nil {
		return s.leave("PurgeData", leftAlone(s.data, err))
	}
	if !strings.EqualFold(real, s.data) {
		return s.leave("PurgeData", fmt.Sprintf("%s was not removed, because it leads to %s. %s", s.data, real, s.stillIn(real)))
	}
	if err = onlyAdministratorsChange(s.data); errors.Is(err, securedir.ErrUntrustedOwner) {
		return s.leave("PurgeData", fmt.Sprintf("%s belongs to %s, so it was left. "+
			"An administrator should look at what is in it before deleting it", s.data, ownerOf(s.data)))
	} else if err != nil && !errors.Is(err, securedir.ErrUnsafeAccess) {
		return s.leave("PurgeData", leftAlone(s.data, err))
	}
	behind := s.behindLink(filepath.Join(s.data, "data"))
	program, programErr := s.program()
	if programErr != nil {
		s.say("Only programs in the data folder are ended: %v", programErr)
	}
	s.end(func(path string) bool {
		inData := len(path) > len(s.data) && strings.EqualFold(path[:len(s.data)+1], s.data+string(filepath.Separator))
		return inData || programErr == nil && runsProduct(program)(path)
	}, func(process) bool { return true })
	root, err := os.OpenRoot(filepath.Dir(s.data))
	if err != nil {
		return s.leave("PurgeData", notRemoved(s.data, err))
	}
	defer root.Close()
	if err = s.remove(root, filepath.Base(s.data), time.Now().Add(purgeTimeout)); err != nil {
		return s.leave("PurgeData", strings.TrimSpace(notRemoved(s.data, err)+"\n"+behind))
	}
	return s.leave("PurgeData", behind)
}

// behindLink says where the data stay if the folder that some products keep them in is a
// link, and "" if it is none. The purge takes the link and leaves what it leads to.
func (s setup) behindLink(folder string) string {
	target, err := os.Readlink(folder)
	if err != nil {
		return ""
	}
	real, err := securedir.Canonical(folder, securedir.Options{})
	if err != nil { // somebody else may have made it, and it can lead to anything
		return fmt.Sprintf("%s led to %s, which was not removed (%v). It can hold data of the product. "+
			"An administrator should look at what is in it before deleting it", folder, target, err)
	}
	return fmt.Sprintf("%s led to %s. %s", folder, real, s.stillIn(real))
}

// stillIn says what stays in dir, which a link led to, and beside it.
func (s setup) stillIn(dir string) string {
	text := "The data are still there, and an administrator has to delete them there by hand"
	entries, err := os.ReadDir(filepath.Dir(dir))
	if err != nil {
		return fmt.Sprintf("%s. So are the updater's copies, folders beside it whose names begin with .%s-, if there are any (%v)", text, s.updater(), err)
	}
	var copies []string
	for _, entry := range entries {
		if s.updatersNames().MatchString(entry.Name()) {
			copies = append(copies, filepath.Join(filepath.Dir(dir), entry.Name()))
		}
	}
	if len(copies) > 0 {
		text += ", with the updater's copies of them: " + strings.Join(copies, ", ")
	}
	return text
}

// remove tries until end. It follows no link: it goes by the folder that root holds
// open, and removes links as such.
func (s setup) remove(root *os.Root, name string, end time.Time) error {
	// A file that a program holds cannot even be looked at, and is tried like the rest.
	if _, err := root.Lstat(name); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for ; ; time.Sleep(200 * time.Millisecond) {
		err := root.RemoveAll(name)
		if err == nil {
			s.say("Removed %s", filepath.Join(root.Name(), name))
			return nil
		}
		if time.Now().After(end) {
			said := 0
			_ = fs.WalkDir(root.FS(), name, func(rest string, _ fs.DirEntry, _ error) error {
				if said++; said > maxSaid {
					s.say("and more")
					return fs.SkipAll
				}
				s.say("Not removed: %s", filepath.Join(root.Name(), filepath.FromSlash(rest)))
				return nil
			})
			return err
		}
	}
}

func unlessMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// leftAlone names no command, because somebody has to look at the folder first.
func leftAlone(path string, why error) string {
	if target, err := os.Readlink(path); err == nil {
		why = fmt.Errorf("it leads to %s: %w", target, why)
	}
	return fmt.Sprintf("%s was not removed (%v). It can hold data of the product. "+
		"An administrator should look at what is in it before deleting it", path, why)
}

func notRemoved(path string, why error) string {
	if info, err := os.Lstat(path); err == nil && !info.IsDir() {
		return fmt.Sprintf("%s could not be removed (%v). Delete it by hand", path, why)
	}
	return fmt.Sprintf(`%s could not be removed (%v). Remove it with: rmdir /s /q "%s"`, path, why, path)
}

// end ends the running programs that want and also accept, and says so.
func (s setup) end(want func(path string) bool, also func(p process) bool) {
	running, err := s.running(want)
	if err != nil {
		s.say("Which programs are running could not be read: %v", err)
	}
	for _, p := range running {
		if also(p) {
			s.endOne(p)
		}
	}
}

func (s setup) endOne(p process) (ended bool) {
	s.say("Ending %s (pid %d)", p.path, p.id)
	err := s.kill(p)
	if err != nil {
		s.say("It could not be ended: %v", err)
	}
	return err == nil
}

// stopPrograms ends the copies of the product's program that are no service: they
// hold the program's file and the data. The product's own update is left alone,
// which runs this installer. Where none runs or is about to, one look is all.
func stopPrograms(s setup) error {
	program, err := s.program()
	if err != nil {
		s.say("No program was ended: %v", err)
		return nil
	}
	began := time.Now()
	quiet := began.Add(quietTime)
	var endedAny bool
	stays := map[process]bool{} // those that could not be ended
	for {
		running, err := s.running(func(path string) bool { return strings.EqualFold(path, program) })
		if err != nil {
			s.say("Which programs are running could not be read: %v", err)
			return nil
		}
		// Not once one was ended: the look could keep the next copy from starting.
		starting := !endedAny && len(running) == 0 && s.isStarted(program)
		var unclear []process
		for _, p := range running {
			update, err := s.isUpdate(p)
			switch {
			case err != nil:
				unclear = append(unclear, p)
			case update || stays[p]:
			case s.endOne(p):
				endedAny, quiet = true, time.Now().Add(quietTime)
			default:
				stays[p] = true
			}
		}
		now := time.Now()
		if len(unclear) == 0 && (now.After(quiet) || !endedAny && !starting) {
			if starting {
				s.say("Something else has %s open", program)
			}
			return nil
		}
		if now.Sub(began) > startersTimeout {
			for _, p := range unclear {
				s.say("%s (pid %d) was left running: its arguments cannot be read, so it could be the product's update", p.path, p.id)
			}
			if endedAny && now.Before(quiet) {
				s.say("%s is started again each time it is ended, so a copy can still be running", program)
			}
			return nil
		}
		time.Sleep(lookAgain)
	}
}

// waitForFiles waits until the programs in the product's folder can be replaced.
// Windows can hold one for a moment after it ended, and the installer would ask for
// a restart then.
func waitForFiles(s setup) error {
	program, err := s.program()
	if err != nil {
		s.say("The product's files were not waited for: %v", err)
		return nil
	}
	entries, err := os.ReadDir(filepath.Dir(program))
	if err != nil {
		return unlessMissing(err)
	}
	end := time.Now().Add(purgeTimeout)
	for _, entry := range entries {
		if !strings.EqualFold(filepath.Ext(entry.Name()), ".exe") {
			continue
		}
		for s.inUse(filepath.Join(filepath.Dir(program), entry.Name())) {
			if time.Now().After(end) {
				s.say("%s is still in use", entry.Name())
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	return nil
}
