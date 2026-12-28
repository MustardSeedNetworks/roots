// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
)

// The installer starts the new version's service itself and waits until it serves. If it
// does not, the installer takes the upgrade back, unless the service has begun to change
// the data: the older version may not be able to use them then, so the new one stays.

const followPoll = 250 * time.Millisecond

var errSilent = fmt.Errorf("it says nothing about its start for %s", startsign.Silence)

// startNote says that this installation has started the service. It is on the disk, for an
// undoing that comes after the computer has started again.
type startNote struct {
	// Command is what the service runs, and so whose service it is.
	Command string    `json:"command"`
	At      time.Time `json:"at"`
	// PID and Created are of the process that serves, once it does.
	PID     int   `json:"pid,omitempty"`
	Created int64 `json:"created,omitempty"`
	// Down is set if the new version stays although its service does not serve.
	Down bool `json:"down,omitempty"`
}

// seen is one look at a service.
type seen struct {
	Stopped, Running bool
	PID              int
	Created          int64 // 0 if the process ended before it could be asked
	Sign             startsign.Sign
}

// startAndFollow holds the lock of the upgrades only for the start: others give up on it
// long before a service has changed a large database.
func startAndFollow(p Product, out io.Writer) error {
	started := false
	err := inUpgrade(p.Service, out, func() error {
		return withHost(p.Service, func(h host) (err error) {
			started, err = launch(h, out)
			return err
		})
	})
	if err != nil || !started {
		return err
	}
	return withHost(p.Service, func(h host) error { return follow(h, out, tellEvent(p, out)) })
}

func checkStarted(p Product, out io.Writer) error {
	return withHost(p.Service, func(h host) error { return stillServes(h, tellEvent(p, out)) })
}

// tellEvent writes a text to the installer's log and to the event log. It cannot fail: an
// error would have Windows undo an installation that has to stay.
func tellEvent(p Product, out io.Writer) func(string) {
	return func(text string) {
		text = fmt.Sprintf("Installer of %s %s: %s", p.Name, p.Version, text)
		_, _ = fmt.Fprintln(out, text)
		if err := reportEvent(p.Service, text); err != nil {
			_, _ = fmt.Fprintln(out, "This could not be written to the event log:", err)
		}
	}
}

// launch starts the service, unless it was stopped or disabled before the upgrade.
func launch(h host, out io.Writer) (started bool, err error) {
	n, now, err := read(h)
	if err != nil {
		return false, err
	}
	if now == nil {
		return false, errors.New("there is no service to start")
	}
	if n != nil && !n.Running {
		_, _ = fmt.Fprintln(out, "The service was stopped before the upgrade and stays stopped, so nobody has tried the new version yet")
		return false, nil
	}
	// After a cut, Windows can have started it with the computer.
	if err = h.stop(); err != nil {
		return false, fmt.Errorf("stop the service before its start: %w", err)
	}
	if err = h.noteStart(); err != nil {
		return false, fmt.Errorf("note that the installer starts the service: %w", err)
	}
	if err = h.launch(); err != nil {
		return false, fmt.Errorf("start the service: %w", err)
	}
	return true, nil
}

func follow(h host, out io.Writer, tell func(string)) error {
	served, err := followStart(h.look)
	if err != nil {
		return failed(h, tell, err)
	}
	note, err := h.startNote()
	if err != nil || note == nil {
		return errors.Join(errors.New("the note about the start is gone"), err)
	}
	note.PID, note.Created = served.PID, served.Created
	if err = h.writeStartNote(*note); err != nil {
		return fmt.Errorf("note which process serves: %w", err)
	}
	_, _ = fmt.Fprintln(out, "The service runs and serves")
	return nil
}

// followStart looks until the process that was started serves. That one only: when Windows
// starts the service again after a failure it is another.
func followStart(look func() (seen, error)) (seen, error) {
	begun := time.Now()
	alive := begun
	var first, last seen
	for ; ; time.Sleep(followPoll) {
		now, err := look()
		switch {
		case err != nil:
			return seen{}, err
		case now.Stopped:
			return seen{}, errors.New("it stopped")
		case first.PID == 0:
			first = now
		case now.PID != first.PID || now.Created != 0 && first.Created != 0 && now.Created != first.Created:
			return seen{}, fmt.Errorf("its process %d ended, and Windows has started it again", first.PID)
		}
		if now.Created == 0 || now.Sign.PID != now.PID || now.Sign.Created != now.Created {
			now.Sign = startsign.Sign{} // another process said that
		}
		if now.Running && now.Sign.Serves {
			return now, nil
		}
		if now.Running != last.Running || now.Sign != last.Sign {
			last, alive = now, time.Now()
		}
		at := ""
		if last.Sign.Step != "" {
			at = ". It was at: " + last.Sign.Step
		}
		switch {
		case time.Since(alive) >= startsign.Silence:
			return seen{}, fmt.Errorf("%w%s", errSilent, at)
		case time.Since(begun) >= startsign.Limit:
			return seen{}, fmt.Errorf("it is still starting after %s%s", startsign.Limit, at)
		}
	}
}

// stillServes looks once more before the upgrade is final.
func stillServes(h host, tell func(string)) error {
	note, err := h.startNote()
	if err != nil {
		return fmt.Errorf("read whether the installer has started the service: %w", err)
	}
	if note == nil || note.Down {
		return nil
	}
	now, err := h.look()
	if err == nil && (!now.Running || now.PID != note.PID || now.Created != note.Created) {
		err = errors.New("it served, and then its process ended")
	}
	if err != nil {
		return failed(h, tell, err)
	}
	return nil
}

// failed returns the error that has Windows undo the installation, or tells why and returns
// nil if the new version has to stay. A first installation never has to: there is no older
// version, and its data stay in any case.
func failed(h host, tell func(string), why error) error {
	why = fmt.Errorf("the service did not come up: %w", h.explain(why))
	n, notesErr := h.readNotes()
	changed, changedErr := h.dataChanged()
	// If nobody can tell whether the data have changed, the older version must not run on them.
	if n == nil && notesErr == nil || !changed && changedErr == nil {
		return why
	}
	note, err := h.startNote()
	if err == nil && note != nil {
		note.Down = true
		err = h.writeStartNote(*note)
	}
	tell(fmt.Sprintf("%v\nThe new version stays installed, because it has begun to change the data and the earlier version "+
		"may not be able to use them. Do not install the earlier version again. Put right what the reason says and start the service, "+
		"or run the new installer again", errors.Join(why, notesErr, changedErr, err)))
	return nil
}

// stopStarted is for an undoing: Windows takes only its own starts back. Whatever process
// the service has by now runs the program that is about to go. After a cut, or when the
// operator cancels, Windows undoes also an upgrade that has begun to change the data.
func stopStarted(h host, out io.Writer) error {
	note, err := h.startNote()
	if err != nil || note == nil {
		return err
	}
	switch command, commandErr := h.command(); {
	case commandErr != nil:
		return commandErr
	case command == note.Command:
		if err = h.stop(); err != nil {
			return fmt.Errorf("stop the new version's service: %w", err)
		}
		_, _ = fmt.Fprintln(out, "The new version's service is stopped")
	case command != "":
		_, _ = fmt.Fprintln(out, "The service is another one than the installer has started, and is left alone")
	}
	n, notesErr := h.readNotes()
	changed, changedErr := h.dataChanged()
	if err = h.dropStartNote(); err != nil {
		return err
	}
	if (n != nil || notesErr != nil) && (changed || changedErr != nil) {
		return errors.New("the new version had begun to change the data when its installation was undone. " +
			"The earlier version is installed again and may not be able to use them. If it does not start, run the new installer again")
	}
	return nil
}

// reportStart fails if the new version stays without its service running. It runs when
// nothing can be undone any more, and as the user.
func reportStart(p Product, _ io.Writer) error {
	note, err := startNoteOf(p.Service)
	if err != nil {
		return fmt.Errorf("read whether the service came up: %w", err)
	}
	if note != nil && note.Down {
		return fmt.Errorf("%s %s is installed, but its service is not running or still starting. The event log says why", p.Name, p.Version)
	}
	return nil
}
