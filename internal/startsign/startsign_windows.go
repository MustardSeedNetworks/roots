// SPDX-License-Identifier: BUSL-1.1

package startsign

import (
	"encoding/json"
	"fmt"
	"os"

	"golang.org/x/sys/windows"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

// Begin makes this process the service by that name, and says that it is there.
func Begin(name string) {
	created, err := Created(windows.CurrentProcess())
	own := Process{PID: os.Getpid(), Created: created}
	write := func(what any, to func(string, []byte) error) error {
		if err != nil {
			return err // without the time nobody could tell whose it is
		}
		data, err := json.Marshal(what)
		if err != nil {
			return err
		}
		return to(name, data)
	}
	s := &service{
		sign: Sign{Process: own},
		say:  func(sign Sign) error { return write(sign, keptsettings.SaySign) },
		mark: func() error { return write(own, keptsettings.MarkDataChanged) },
	}
	current.Store(s)
	_ = s.next(func(*Sign) {})
}

// Created is when process was, in Windows' own units.
func Created(process windows.Handle) (int64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return 0, fmt.Errorf("read when the process was created: %w", err)
	}
	return int64(created.HighDateTime)<<32 | int64(created.LowDateTime), nil
}

// Read is what the service by that name said last, or the zero value.
func Read(name string) (Sign, error) {
	return read[Sign](name, keptsettings.SaidSign)
}

// Changed is the process that recorded [DataChanges] for the service by that name, or
// the zero value.
func Changed(name string) (Process, error) {
	return read[Process](name, keptsettings.DataChanged)
}

func read[T any](name string, from func(string) ([]byte, error)) (T, error) {
	var said, none T
	data, err := from(name)
	if err != nil || data == nil {
		return none, err
	}
	if err = json.Unmarshal(data, &said); err != nil {
		return none, fmt.Errorf("what service %s says about its start: %w", name, err)
	}
	return said, nil
}
