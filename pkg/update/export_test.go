// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// TestDataDirTrust lets the black-box tests trust their own temporary
// directory.
var TestDataDirTrust = testDataDirTrust

// ErrEarlierUndone is a package that Windows Installer did not get to.
var ErrEarlierUndone = errEarlierUndone

// WorkPlace is the directory the updater keeps its folders in.
func WorkPlace(dataDir string) (string, error) { return workPlace(dataDir) }

// ErrInstallerAtWork is a package that never got its turn.
var ErrInstallerAtWork = errInstallerAtWork

// SetRequest makes the run by u one that somebody asked for on the command line.
func SetRequest(u *Updater, req Request) { u.request = &req }

// Installing has Windows Installer at work whenever at says so.
func Installing(at func() bool) (done func()) {
	askInstaller = func() (bool, error) { return at(), nil }
	return func() { askInstaller = nil }
}

// NextStart makes what follows another start of the program.
func NextStart() { thisStart = rand.Text() }

// DiskFull reports whether err is a disk without room.
func DiskFull(err error) bool { return diskFull(err) }

// SetLink makes u's data directory one that the link at path led to.
func SetLink(u *Updater, path string) { u.link = path }

// SetOneByOne makes u move entries where it could swap directories.
func SetOneByOne(u *Updater) { u.oneByOne = true }

// SetVerifyDir makes u judge its service directories with verify, as if it
// updated a Windows service.
func SetVerifyDir(u *Updater, verify func(dir string) error) { u.verifyDir = verify }

// SetNoExchange makes u's file system refuse to swap two directories.
func SetNoExchange(u *Updater) { u.noExchange = true }

// TakeRealRoom has updates hold their room on the disk until t is over. No other test may
// run meanwhile.
func TakeRealRoom(t *testing.T) {
	t.Helper()
	was := takeRoom
	takeRoom = reserve
	t.Cleanup(func() { takeRoom = was })
}

// SetFault makes keeping a copy at a path fail where fault says so.
func SetFault(u *Updater, fault func(path string) error) { u.fault = fault }

// SetPackageLocks makes locks what the package manager of u locks, or nil: it has no lock.
func SetPackageLocks(u *Updater, locks func() []string) {
	if locks == nil {
		u.packageLocks = nil
		return
	}
	u.packageLocks = func(context.Context) []string { return locks() }
}

// SetProgram makes own the program that u runs from and installed the one the service starts.
func SetProgram(u *Updater, own, installed string) { u.ownProgram, u.installedProgram = own, installed }

// SetInstalled is what the installed program answers when u asks for its version.
func SetInstalled(u *Updater, ask func() (string, error)) { u.askInstalled = ask }

// SetCopied calls fn after each entry that an update by u copies.
func SetCopied(u *Updater, fn func()) { u.copied = fn }

// FreeSpace is what the system says is free at place.
func SaveOutcome(dataDir string, st Status) error { return saveOutcome(dataDir, st) }

func FreeSpace(place string) (uint64, error) { return freeSpace(place) }

// WriteOutDeleted has the file system of dir count what was written and deleted.
func WriteOutDeleted(dir string) error { return writeOutDeleted(dir) }

// SetFreeSpace is what u believes is free.
func SetFreeSpace(u *Updater, free uint64) {
	u.freeSpace = func(string) (uint64, error) { return free, nil }
}

// CountTooMuch has u believe that hidden bytes more are free than the system says.
func CountTooMuch(u *Updater, hidden uint64) {
	u.freeSpace = func(place string) (uint64, error) {
		free, err := freeSpace(place)
		return free + hidden, err
	}
}

// SetHolderWait bounds how long u waits for a process that has the data.
func SetHolderWait(u *Updater, wait time.Duration) { u.holderWait = wait }

// HolderDeadline is until when a run waits for such a process.
func HolderDeadline(began, now time.Time) time.Time { return holderDeadline(began, now, holderWait) }

// SetAfterStep calls fn after each change a rollback by u makes.
func SetAfterStep(u *Updater, fn func()) { u.AfterStep = fn }

// PlannedMoves is what a restore would move, entry by entry, out of u's data
// directory and in from ready.
func PlannedMoves(u *Updater, ready, live *os.Root) (incoming, outgoing []string, err error) {
	return u.plannedMoves(ready, live)
}

// RunUpdate is how a message names the command that runs an update.
func (p Product) RunUpdate() string { return p.runUpdate() }

// UpdateRunning asks whether another process runs an update.
func (u *Updater) UpdateRunning() (bool, error) {
	if err := u.findPlace(); err != nil {
		return false, err
	}
	return u.updateRunning()
}

// HoldRunning is an update by u that is under way until release is called.
func HoldRunning(u *Updater) (release func(), err error) {
	if err = u.findPlace(); err != nil {
		return nil, err
	}
	return u.holdRunning()
}

// RunPrivileged is Run for a process that need not be root.
func (c CLI) RunPrivileged(ctx context.Context, args Args) error {
	c.privileged = func() bool { return true }
	return c.Run(ctx, args)
}

// RunScheduled is what the timer runs, around u.
func RunScheduled(ctx context.Context, u *Updater) error {
	if err := SaveSettings(u.DataDir, Settings{Mode: ModeAutomatic}); err != nil {
		return err
	}
	return CLI{
		Product: u.Product, Running: u.Running, DataDir: u.DataDir, DataDirTrust: u.DataDirTrust,
		SetupComplete: func() (bool, error) { return true, nil }, Log: u.log(), Out: io.Discard,
		updater: func(context.Context, string) (*Updater, error) { return u, nil },
	}.RunPrivileged(ctx, Args{Scheduled: true})
}

// HeldBack is the release that u goes by as undone.
func (u *Updater) HeldBack() (UndoneUpdate, bool) {
	undone, found := u.undone()
	return undone.UndoneUpdate, found
}

// CheckKeptState is checkKeptState.
var CheckKeptState = checkKeptState

// MakePrivateDir creates a directory as the updater does.
func MakePrivateDir(path string, trust securedir.Options) error { return makePrivateDir(path, trust) }

// LoggedMethod is a method whose service writes a log.
type LoggedMethod struct {
	Method
	Log interface {
		String() string
		WriteString(text string) (int, error)
	}
	// Stopping is what the service writes when it is stopped.
	Stopping string
	// Unread is why the log cannot be read.
	Unread error
}

// Stop implements [Method].
func (m LoggedMethod) Stop(ctx context.Context) error {
	_, err := m.Log.WriteString(m.Stopping)
	return errors.Join(err, m.Method.Stop(ctx))
}

func (m LoggedMethod) markLog(context.Context) func() readLog {
	start := len(m.Log.String())
	return func() readLog {
		end := len(m.Log.String())
		return func(ctx context.Context) ([]byte, error) {
			if _, bounded := ctx.Deadline(); !bounded {
				return nil, errors.New("reading the log may take for ever")
			}
			return []byte(m.Log.String()[start:end]), m.Unread
		}
	}
}

// SetUpdater makes c run u in place of one for the installed package, as an
// administrator would.
func SetUpdater(c *CLI, u *Updater) {
	c.privileged = func() bool { return true }
	c.updater = func(context.Context, string) (*Updater, error) { return u, nil }
}

// TakeSame is takeSame.
var TakeSame = takeSame

// CheckNoLinks is what refuses a link where there is no Windows service.
func CheckNoLinks(u *Updater) error { return u.checkNoLinks() }

// SameData is sameData.
func SameData(one, other string, stays []string) (bool, error) { return sameData(one, other, stays) }
