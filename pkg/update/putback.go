// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
)

// A Windows package can only replace a program that does not run, and the verb is
// that program. So it is moved aside, and until the package is on there is nothing
// under its name: no service starts, and neither does the task that finishes an
// update after a cut. The one that was moved aside is still there and still runs.
// The package's scheduled tasks start it if a record of it is there, and it puts
// the recorded program back and hands over to it.
//
// The record and the programs are in the product's folder under Program Files,
// where only administrators write.

// programRecord says which program belongs under the product's name while an update
// or a rollback is unfinished.
type programRecord struct {
	Version string `json:"version"`
	// Firewall is whether the package had opened the firewall.
	Firewall bool `json:"firewall"`
}

// programRecordPath matches what the package removes with the product, exe.old*.
func programRecordPath(exe string) string { return exe + ".old.json" }

// keptProgram is where the recorded program is. The scheduled tasks start it by this
// name.
func keptProgram(exe string) string { return oldBinaries(exe)[0] }

const maxProgramRecord = 4 << 10

func readProgramRecord(exe string) (record programRecord, found bool, err error) {
	path := programRecordPath(exe)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return programRecord{}, false, nil
	}
	if err == nil && (!info.Mode().IsRegular() || info.Size() > maxProgramRecord) {
		err = errors.New("it is no record of the updater")
	}
	var encoded []byte
	if err == nil {
		encoded, err = os.ReadFile(path)
	}
	if err == nil {
		err = json.Unmarshal(encoded, &record)
	}
	if err == nil && record.Version == "" {
		err = errors.New("it names no version")
	}
	if err != nil {
		return programRecord{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	return record, true, nil
}

func writeProgramRecord(exe string, record programRecord) error {
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(programRecordPath(exe), encoded, 0o600)
}

func forgetProgram(exe string) error {
	if err := os.Remove(programRecordPath(exe)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// forgetProgram ends the method's record of the program, if it keeps one.
func (u *Updater) forgetProgram() error {
	if method, ok := u.systemMethod().(interface{ ForgetProgram() error }); ok {
		return method.ForgetProgram()
	}
	return nil
}

// tidyPrograms removes what earlier runs moved aside. A record that outlived its
// update goes first, so that it neither keeps a program nor brings one back.
func (c CLI) tidyPrograms(exe string) {
	if c.nothingUnfinished() {
		_ = forgetProgram(exe)
	}
	removeOldBinaries(exe)
}

// nothingUnfinished is false too if that cannot be told.
func (c CLI) nothingUnfinished() bool {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return false
	}
	dir, err := u.unfinishedFolder()
	return err == nil && dir == ""
}

// movedFrom returns the installed name of a program that was moved aside.
func movedFrom(exe string) (string, bool) {
	end := strings.LastIndex(exe, ".old")
	if end < 0 || !slices.Contains(oldBinaries(exe[:end]), exe) {
		return "", false
	}
	return exe[:end], true
}

// putBackTimeout is how long a program may take to say its version. A computer that
// has just started is busy.
const putBackTimeout = 2 * time.Minute

// putBack is what the verb does as a program that was moved aside. If the installed
// program is missing or does not run, the recorded one takes its place. Then the
// installed program does what this one was called for. Only the scheduled tasks call
// it, so it takes only what they ask.
func (c CLI) putBack(ctx context.Context, exe string, args Args) error {
	var flag string
	switch args {
	case Args{Settle: true}:
		flag = "--settle"
	case Args{Scheduled: true}:
		flag = "--scheduled"
	default:
		return fmt.Errorf("this program was replaced; run %s instead", exe)
	}
	err := c.ensureProgram(ctx, exe)
	if errors.Is(err, ErrUpdateRunning) {
		c.Log.InfoContext(ctx, "an update is under way; nothing to put back", "event", "update.skipped", "reason", "running")
		return nil
	}
	if err != nil {
		err = fmt.Errorf("%w; install the newest package of %s, the data is kept", err, c.Product.Name)
		c.tellAdministrator(ctx, true, err.Error())
		return err
	}
	if c.nothingUnfinished() {
		// The program handed over to could begin an update, and that needs this one's name.
		// Another run may still end the update after this look. Then that one fails, once.
		c.tidyPrograms(exe)
		c.Log.InfoContext(ctx, "the update that was cut off has ended meanwhile; nothing to put back",
			"event", "update.skipped", "reason", "settled")
		return nil
	}
	cmd := exec.CommandContext(ctx, exe, "update", flag)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// ensureProgram leaves a program that runs under the name exe. It holds the updater's
// lock meanwhile: during an update the program is missing for good reason.
func (c CLI) ensureProgram(ctx context.Context, exe string) error {
	u, err := lookAt(c.Product, c.DataDir, c.Running, c.DataDirTrust)
	if err != nil {
		return err
	}
	ended, err := u.holdRunning()
	if err != nil {
		return err
	}
	defer ended()
	_, broken := reportedVersion(ctx, exe)
	if broken == nil || errors.Is(broken, context.DeadlineExceeded) || errors.Is(broken, context.Canceled) {
		return nil // one that is slow, or was not given the time, is not known to be broken
	}
	version, err := u.restoreProgram(ctx, exe)
	if err != nil {
		return fmt.Errorf("%s does not run (%w), and it was left alone: %w", exe, broken, err)
	}
	c.tellAdministrator(ctx, false, fmt.Sprintf(
		"An update was cut off, and %s did not run (%v). %s is back in its place, and the update is being finished.",
		exe, broken, version))
	return nil
}

func (c CLI) tellAdministrator(ctx context.Context, failed bool, message string) {
	if failed {
		c.Log.ErrorContext(ctx, message, "event", "update.program_missing")
	} else {
		c.Log.WarnContext(ctx, message, "event", "update.program_restored")
	}
	if err := writeEvent(cmp.Or(c.Product.WindowsService, c.Product.Name), failed, message); err != nil {
		c.Log.WarnContext(ctx, "the event log could not be written", "event", "update.event_log_failed", "error", err)
	}
}

// restoreProgram puts the recorded program under the name exe and returns its version.
// Without an unfinished update it changes nothing: someone may have installed or
// removed the product since.
func (u *Updater) restoreProgram(ctx context.Context, exe string) (string, error) {
	if !u.unfinished() {
		return "", errors.New("no unfinished update is on record")
	}
	record, found, err := readProgramRecord(exe)
	if err != nil {
		return "", err
	}
	if !found {
		return "", errors.New("the update left no record of the program")
	}
	kept := keptProgram(exe)
	if err = checkProgram(ctx, kept, record.Version); err != nil {
		return "", err
	}
	next := exe + ".new"
	if err = copyProgram(kept, next); err != nil {
		return "", errors.Join(fmt.Errorf("copy %s: %w", kept, err), os.RemoveAll(next))
	}
	if err = rename(next, exe); err != nil {
		return "", errors.Join(err, os.Remove(next))
	}
	return record.Version, checkProgram(ctx, exe, record.Version)
}

func checkProgram(ctx context.Context, path, want string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file", path)
	}
	got, err := reportedVersion(ctx, path)
	if err != nil {
		return fmt.Errorf("%s does not run: %w", path, err)
	}
	if got != want {
		return fmt.Errorf("%s is %s, and the unfinished update needs %s", path, got, want)
	}
	return nil
}

// reportedVersion runs the program at path and returns the version it reports.
func reportedVersion(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, putBackTimeout)
	defer cancel()
	build, err := buildOf(ctx, path)
	if err != nil && ctx.Err() != nil {
		return "", fmt.Errorf("it did not say its version in time: %w", ctx.Err())
	}
	if err == nil && build.Version == "" {
		err = errors.New("it reports no version")
	}
	return strings.TrimPrefix(build.Version, "v"), err
}

func copyProgram(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = flush.File(out)
	}
	return errors.Join(err, out.Close())
}
