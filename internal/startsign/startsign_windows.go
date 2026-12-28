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
	s := &service{
		sign: Sign{PID: os.Getpid(), Created: created},
		say: func(sign Sign) error {
			if err != nil {
				return err // without the time nobody could tell whose sign it is
			}
			data, err := json.Marshal(sign)
			if err != nil {
				return err
			}
			return keptsettings.SaySign(name, data)
		},
		mark: func() error { return keptsettings.MarkDataChanged(name) },
	}
	current.Store(s)
	s.next(func(*Sign) {})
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
	data, err := keptsettings.SaidSign(name)
	if err != nil || data == nil {
		return Sign{}, err
	}
	var sign Sign
	if err = json.Unmarshal(data, &sign); err != nil {
		return Sign{}, fmt.Errorf("what service %s says about its start: %w", name, err)
	}
	return sign, nil
}
