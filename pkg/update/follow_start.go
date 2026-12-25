// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"

	"github.com/MustardSeedNetworks/roots/internal/stopreason"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/winservice"
)

// How long a service that an installer started may be silent. A sign of life, a
// new state or a step that gets on, starts the count again.
const (
	// followRunning is for one that runs and does not answer. It counts as
	// started then, as it does for Windows: a product may need longer for its data,
	// and taking the installation back would not help. It is as long as an update
	// waits, which does undo such a release.
	followRunning = HealthTimeout
	// followPending is for one that does not come to run, which has failed. Windows
	// Installer itself gives up after about 4 minutes, so this takes nothing from
	// a start that works today.
	followPending = 5 * time.Minute
)

const (
	followPoll = 250 * time.Millisecond
	// recentStop is how old the reason of a stop may be that [StartedService.Explain]
	// shows. An older one is about another start.
	recentStop = 2 * time.Minute
	// maxLine is how long a line in the installer's log may be, in characters.
	// Windows Installer takes one of 2000 whole.
	maxLine = 2000
)

// StartedService is a Windows service that an installer has just started without
// waiting for it. Its two verbs only read: they start, stop and change nothing,
// and of the product's data they open the instance lock's file alone. They need
// no more rights than the service manager and that file ask for.
type StartedService struct {
	// Name is the service's name.
	Name string
	// LockDir is where the service holds its instance lock.
	LockDir string
	// Version is the release that was installed.
	Version string
}

// serviceStatus is what the service manager says.
type serviceStatus struct {
	State    winservice.State
	PID      int
	ExitCode uint32
}

func (s serviceStatus) String() string {
	if s.State == winservice.Stopped {
		return fmt.Sprintf("%s (exit code %d)", s.State, s.ExitCode)
	}
	return fmt.Sprintf("%s (process %d)", s.State, s.PID)
}

// Follow waits until the service answers as this release or has failed, writes
// the outcome to out in one line and returns the exit code for the installer:
//
//   - 0: the service answers, or it runs and has been silent for a minute. The
//     line says which.
//   - 1: it stopped, did not come to run, or cannot be followed.
//
// It follows the process it finds at first. When the service manager starts the
// service again after a failure, that is another process and no success. A restart
// from before the first look cannot be seen, so an installer calls this right
// after the start.
//
// Until the service has said where it listens there is nothing to ask, and only
// what that very process wrote in the lock counts. An answer with another
// certificate or version than its own is none.
func (s StartedService) Follow(ctx context.Context, out io.Writer) int {
	status, done, err := openStatus(s.Name)
	if err != nil {
		return s.outcome(out, "", err)
	}
	defer done()
	note, err := startWatch{
		status:    status,
		published: func() (instance.Info, error) { return instance.Published(s.LockDir) },
		ask: func(ctx context.Context, holder instance.Info) error {
			targets, targetErr := healthTargets(holder)
			if targetErr != nil {
				return targetErr
			}
			return askTargets(ctx, targets, holder.Certificate, s.Version)
		},
	}.follow(ctx)
	return s.outcome(out, note, err)
}

// outcome writes the line and returns the exit code of Follow.
func (s StartedService) outcome(out io.Writer, note string, err error) int {
	if err != nil {
		_, _ = fmt.Fprintf(out, "%s did not start: %s\n", s.Name, oneLine(err.Error()))
		return 1
	}
	_, _ = fmt.Fprintf(out, "%s %s\n", s.Name, oneLine(note))
	return 0
}

// Explain writes to out, for the installer's log, how the service is and what it
// gave as its reason if it stopped by itself in the last two minutes. The advice
// that comes with a reason has lines of its own.
func (s StartedService) Explain(out io.Writer) {
	line := func(format string, args ...any) {
		_, _ = fmt.Fprintf(out, "%s: %s\n", s.Name, oneLine(fmt.Sprintf(format, args...)))
	}
	switch now, err := statusOf(s.Name); {
	case err != nil:
		line("its state is not known: %v", err)
	case now.State == winservice.StartPending || now.State == winservice.StopPending:
		line("the service is %s. If it stays like that, %s", now, endIt(now.PID))
	default:
		line("the service is %s", now)
	}
	switch reason, err := stopreason.Read(s.Name); {
	case err != nil:
		line("why it last stopped cannot be read: %v", err)
	case time.Since(reason.At) > recentStop:
		line("it gave no reason for a stop in the last %s", recentStop)
	default:
		for text := range strings.Lines(reason.String()) {
			line("%s", text)
		}
	}
}

func statusOf(name string) (serviceStatus, error) {
	status, done, err := openStatus(name)
	if err != nil {
		return serviceStatus{}, err
	}
	defer done()
	return status()
}

func endIt(pid int) string {
	return fmt.Sprintf("restart this computer, or end process %d in Task Manager, and run the installer again", pid)
}

// startWatch is what follow looks at.
type startWatch struct {
	status    func() (serviceStatus, error)
	published func() (instance.Info, error)
	ask       func(context.Context, instance.Info) error
}

// follow returns what to say about a service that has started, or why it has not.
func (w startWatch) follow(ctx context.Context) (string, error) {
	begun := time.Now()
	sign := begun
	var process, port int
	var state winservice.State
	var doing instance.Starting
	answer := errors.New("it has not said where it listens")
	for {
		now, err := w.status()
		switch {
		case err != nil:
			return "", err
		case now.State == winservice.Stopped:
			return "", fmt.Errorf("the service is %s", now)
		case process == 0:
			process = now.PID
		case now.PID != process:
			return "", fmt.Errorf("process %d ended, and the service was started again", process)
		}
		if now.State != state {
			state, sign = now.State, time.Now()
		}
		if said, readErr := w.published(); readErr == nil && process != 0 && said.PID == process {
			if said.Starting.Step != "" && said.Starting != doing {
				doing, sign = said.Starting, time.Now()
				answer = &StartingError{doing}
			}
			if said.Port != port {
				port, sign = said.Port, time.Now()
			}
			if port != 0 {
				if answer = w.ask(ctx, said); answer == nil {
					return "runs and answers", nil
				}
			}
		}

		silent, limit := time.Since(sign), followPending
		if state == winservice.Running {
			limit = followRunning
		}
		overdue := time.Since(begun) >= StartLimit
		switch {
		case ctx.Err() != nil:
			return "", ctx.Err()
		case silent < limit && !overdue:
		case state == winservice.Running:
			return fmt.Sprintf("runs, but could not be confirmed to answer: %v", answer), nil
		default:
			return "", fmt.Errorf("after %s the service is still %s; %s",
				time.Since(begun).Round(time.Second), now, endIt(process))
		}
		select {
		case <-ctx.Done():
		case <-time.After(followPoll):
		}
	}
}

// oneLine is text as one line for the installer's log, of printable characters.
// Windows Installer takes what is in square brackets for one of its properties and
// drops it, or the whole line, so they become round ones.
func oneLine(text string) string {
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	shown := []rune(strings.Map(func(r rune) rune {
		switch {
		case r == '[':
			return '('
		case r == ']':
			return ')'
		case unicode.IsPrint(r):
			return r
		}
		return ' '
	}, strings.Join(lines, " | ")))
	if len(shown) > maxLine {
		return string(shown[:maxLine]) + "..."
	}
	return string(shown)
}
