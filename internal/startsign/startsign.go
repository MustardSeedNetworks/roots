// SPDX-License-Identifier: BUSL-1.1

// Package startsign is how a Windows service tells the installer that started it how
// its start goes. The installer knows neither where the service keeps its data nor
// where it listens, so the service says it in the registry, in a value that only
// administrators can write and that is gone when the computer starts again.
//
// Only a process that Windows runs as a service says anything. For any other the
// functions here do nothing.
package startsign

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Process is one run of a service. Windows gives a number again once its process has
// ended, and the time tells the two apart.
type Process struct {
	PID     int   `json:"pid"`
	Created int64 `json:"created"`
}

// Sign is what a service says about its start.
type Sign struct {
	Process // the one that says it

	// Beat grows with each sign: two reads that differ show that the start gets on.
	Beat int64 `json:"beat"`
	// Step is what the service is doing, for people, or empty.
	Step string `json:"step,omitempty"`
	// Serves is set once the service answers, and stays.
	Serves bool `json:"serves,omitempty"`
}

// service is the one that this process is.
type service struct {
	say  func(Sign) error
	mark func() error

	mu     sync.Mutex
	sign   Sign
	silent bool // a write has failed, which is logged once
}

const (
	// Together much less than an installer waits for the next sign.
	servesRetries = 5
	servesPause   = time.Second
)

var current atomic.Pointer[service]

// Step says that the service is at step, or gets on with it. After [Serves] it says
// nothing more: the start is over.
func Step(step string) {
	if s := current.Load(); s != nil {
		_ = s.next(func(sign *Sign) { sign.Step = step })
	}
}

// Serves says that the service answers, which ends its start. An installer undoes an
// upgrade without that word, so it is tried again beside the service's work.
func Serves() {
	s := current.Load()
	if s == nil || s.serves() == nil {
		return
	}
	go func() {
		for range servesRetries {
			time.Sleep(servesPause)
			if s.serves() == nil {
				return
			}
		}
	}()
}

// DataChanges records on the disk that the service is about to change its data in a way
// that the release before it may not be able to use. An installer does not put that
// release back then. If it cannot be recorded, the data must stay as they are.
func DataChanges() error {
	if s := current.Load(); s != nil {
		return s.mark()
	}
	return nil
}

func (s *service) serves() error {
	return s.next(func(sign *Sign) { sign.Step, sign.Serves = "", true })
}

// next says the changed sign, which counts only once it is written. An error never stops
// the service: one that cannot write still runs, and only the installer goes without it.
func (s *service) next(change func(*Sign)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sign.Serves {
		return nil
	}
	sign := s.sign
	change(&sign)
	sign.Beat++
	if err := s.say(sign); err != nil {
		if !s.silent {
			s.silent = true
			slog.Warn("the service could not say how its start goes: "+
				"without a word from it an installer that waits takes the upgrade back", "error", err)
		}
		return err
	}
	s.sign = sign
	return nil
}
