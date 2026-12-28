// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
	"github.com/MustardSeedNetworks/roots/internal/startsign"
	"github.com/MustardSeedNetworks/roots/internal/stopreason"
)

func (h windowsHost) launch() error { return h.svc.Start() }

func (h windowsHost) look() (seen, error) {
	if h.svc == nil {
		return seen{}, errors.New("the service is gone")
	}
	status, err := h.svc.Query()
	if err != nil {
		return seen{}, fmt.Errorf("ask how the service is: %w", err)
	}
	now := seen{Stopped: status.State == svc.Stopped, Running: status.State == svc.Running, PID: int(status.ProcessId)}
	if now.PID == 0 {
		return now, nil
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, status.ProcessId)
	if err != nil {
		return now, nil // it has just ended, which the next look says
	}
	defer func() { _ = windows.CloseHandle(process) }()
	if now.Created, err = startsign.Created(process); err != nil {
		return seen{}, err
	}
	// Without what the service says it counts as silent. The next read may succeed.
	now.Sign, _ = startsign.Read(h.name)
	return now, nil
}

func (h windowsHost) command() (string, error) {
	if h.svc == nil {
		return "", nil
	}
	config, err := h.svc.Config()
	if err != nil {
		return "", fmt.Errorf("read what the service runs: %w", err)
	}
	return config.BinaryPathName, nil
}

// explain adds the service's own reason for a stop. A service whose account may not write
// the sign looks as if it hung.
func (h windowsHost) explain(why error) error {
	if errors.Is(why, errSilent) && h.svc != nil {
		config, err := h.svc.Config()
		if err == nil && config.ServiceStartName != "" && !strings.EqualFold(config.ServiceStartName, "LocalSystem") {
			return fmt.Errorf("%w. It runs as %s, and only SYSTEM and administrators can tell the installer how the start goes", why, config.ServiceStartName)
		}
		_, err = startsign.Read(h.name)
		return errors.Join(why, err)
	}
	reason, err := stopreason.Read(h.name)
	if err != nil {
		return errors.Join(why, fmt.Errorf("why it stopped cannot be read: %w", err))
	}
	note, err := h.startNote()
	if reason.Text == "" || err != nil || note == nil || reason.At.Before(note.At) {
		return why // it is about another start
	}
	return fmt.Errorf("%w\n%s", why, reason)
}

func (h windowsHost) noteStart() error {
	command, err := h.command()
	if err != nil {
		return err
	}
	if err = errors.Join(keptsettings.DropSign(h.name), keptsettings.DropDataChanged(h.name)); err != nil {
		return err
	}
	return h.writeStartNote(startNote{Command: command, At: time.Now()})
}

func (h windowsHost) writeStartNote(n startNote) error {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	return keptsettings.NoteStart(h.name, data)
}

func (h windowsHost) startNote() (*startNote, error) { return startNoteOf(h.name) }

func startNoteOf(service string) (*startNote, error) {
	data, err := keptsettings.StartNote(service)
	if err != nil || data == nil {
		return nil, err
	}
	var n startNote
	if err = json.Unmarshal(data, &n); err != nil {
		return nil, fmt.Errorf("the note about the start of service %s is damaged: %w", service, err)
	}
	return &n, nil
}

// dropStartNote also forgets what the service said and recorded about that start.
func (h windowsHost) dropStartNote() error {
	return errors.Join(keptsettings.DropStartNote(h.name), keptsettings.DropDataChanged(h.name), keptsettings.DropSign(h.name))
}

func (h windowsHost) dataChanged() (bool, error) { return keptsettings.DataChanged(h.name) }
