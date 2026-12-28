// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/internal/startsign"
)

const startManual startType = 3

func text(s string) value { return value{Kind: 1, Data: []byte(s)} }

// delays is a REG_DWORD of 1.
var delays = value{Kind: 4, Data: []byte{1, 0, 0, 0}}

func with(s settings, name, to string) settings {
	s = maps.Clone(s)
	s[name] = text(to)
	return s
}

// What the operator set, and what a package makes.
var (
	operators = settings{environment: text("DATA=D:"), "FailureActions": text("operator's")}
	defaults  = settings{"FailureActions": text("package's"), delayedStart: delays}
)

// computer is a fake Windows with an installer that does what was measured: it
// resumes an upgrade that was cut off with the first step again. If that one fails, it
// undoes both.
type computer struct {
	svc   *serviceState
	older bool // whose service it is
	kept  *notes
	// delays is what Windows itself knows of the delayed start.
	delays bool
	// neverRan is what Windows knows of a service that has not run since the computer
	// started, also of one that an installer has just made.
	neverRan    bool
	leftStopped bool
	// held is the start type of a service that an upgrade has disabled.
	held *startType
	// restarts is a restart that Windows has planned for later than an upgrade waits.
	restarts bool
	// planned is one after a failure during the upgrade. It comes when that is over.
	planned bool
	// broken are the methods that fail. cutAt ends everything before a step, as a
	// power cut does.
	broken []string
	cutAt  string
	// suspended is what undoes the upgrades that were cut off, the last step first.
	suspended []undoing
	// resumed has Windows say that it goes on with an install, though none was cut off.
	resumed bool
	// same is the package that is installed already: Windows removes, makes and starts
	// nothing for it.
	same   bool
	bare   bool // the older version ran without the operator's environment
	failed []error
	// started is the note about the start, changed that the service began to change its
	// data. pid is of its process, and processes counts them.
	started        *startNote
	changed        bool
	pid, processes int
	told           []string
}

var errBroken = errors.New("broken")

func (c *computer) broke(method string) error {
	if slices.Contains(c.broken, method) {
		return errBroken
	}
	return nil
}

func (c *computer) readNotes() (*notes, error) {
	if c.kept == nil {
		return nil, c.broke("readNotes")
	}
	n := *c.kept
	return &n, c.broke("readNotes")
}

func (c *computer) writeNotes(n notes) error {
	if err := c.broke("writeNotes"); err != nil {
		return err
	}
	c.kept = &n
	return nil
}

func (c *computer) dropNotes() error { c.kept = nil; return nil }

func (c *computer) leaveStopped() error { c.leftStopped = true; return nil }

func (c *computer) dropStopped() error { c.leftStopped = false; return nil }

func (c *computer) service() (*serviceState, error) {
	if c.svc == nil {
		return nil, nil
	}
	s := *c.svc
	if c.held != nil && s.Start == startDisabled {
		s.Start, s.Running = *c.held, true
	}
	if !s.Running && c.neverRan {
		s.Running = shouldRun(true, true, false, c.leftStopped, neverStarted, s.Start)
	}
	return &s, nil
}

func (c *computer) apply(s settings) error {
	if err := c.broke("apply"); err != nil {
		return err
	}
	if err := c.broke("apply in undo"); err != nil && c.older {
		return err
	}
	c.svc.Settings = maps.Clone(s)
	return nil
}

func (c *computer) setStart(s startType, delayed bool) error {
	if err := c.broke("start type after the start"); err != nil && c.older && c.svc.Running {
		return err
	}
	c.svc.Start, c.held, c.delays = s, nil, s == startAuto && delayed
	c.svc.Settings = maps.Clone(c.svc.Settings)
	delete(c.svc.Settings, delayedStart)
	if delayed {
		c.svc.Settings[delayedStart] = delays
	}
	return nil
}

func (c *computer) launch() error {
	if c.svc.Start == startDisabled {
		return errors.New("a disabled service cannot be started")
	}
	c.processes++
	c.pid, c.neverRan = c.processes, false
	c.changed = c.broke("changes the data") != nil
	c.svc.Running = c.broke("start") == nil && c.broke("launch") == nil
	return nil
}

func (c *computer) look() (seen, error) {
	now := seen{Stopped: !c.svc.Running, Running: c.svc.Running, PID: c.pid, Created: 1}
	now.Sign = startsign.Sign{PID: c.pid, Created: 1, Serves: true}
	return now, nil
}

func (c *computer) command() (string, error) {
	switch {
	case c.svc == nil:
		return "", nil
	case c.older:
		return "older", nil
	}
	return "newer", nil
}

func (c *computer) explain(why error) error { return why }

func (c *computer) noteStart() error {
	command, _ := c.command()
	c.changed = false
	return c.writeStartNote(startNote{Command: command})
}

func (c *computer) startNote() (*startNote, error) {
	if c.started == nil {
		return nil, nil
	}
	n := *c.started
	return &n, nil
}

func (c *computer) writeStartNote(n startNote) error { c.started = &n; return nil }

func (c *computer) dropStartNote() error { c.started, c.changed = nil, false; return nil }

func (c *computer) dataChanged() (bool, error) { return c.changed, nil }

func (c *computer) tell(text string) { c.told = append(c.told, text) }

func (c *computer) start() error {
	if c.svc.Start == startDisabled {
		return errors.New("a disabled service cannot be started")
	}
	if err := c.broke("start"); err != nil {
		return err
	}
	c.svc.Running, c.neverRan = true, false
	c.bare = c.bare || c.older && len(c.svc.Settings[environment].Data) == 0
	return nil
}

func (c *computer) stop() error {
	if !c.svc.Running {
		return nil
	}
	if slices.Contains(c.broken, "hangs") { // it is ended, and disabled for that
		c.disable()
	}
	if err := c.broke("stop"); err != nil {
		return err
	}
	c.svc.Running = false
	return nil
}

func (c *computer) stopForUpgrade(io.Writer) error {
	if c.restarts {
		c.disable()
		if c.cutAt == "disabled" {
			c.cutAt = ""
			c.svc.Running, c.neverRan, c.leftStopped = false, true, false
			panic(cutOff{})
		}
	}
	return c.stop()
}

func (c *computer) disable() {
	if start := c.svc.Start; start != startDisabled {
		c.svc.Start, c.held = startDisabled, &start
	}
}

func (c *computer) heldOff() (bool, error) { return c.held != nil, nil }

func (c *computer) tidyHeldOff() error { return nil }

func (c *computer) dropHeldOff() error { c.held = nil; return nil }

type cutOff struct{}

// undoing is what a rollback does for one step.
type undoing struct {
	name string
	do   func() error
}

// upgrade runs the package's steps in their order. It fails before the step failAt,
// if there is one, and then undoes what it did.
func (c *computer) upgrade(failAt string) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, cut := r.(cutOff); !cut {
				panic(r)
			}
			ok = false
		}
	}()
	step := func(do func(host, io.Writer) error) func() error {
		return func() error { return do(c, io.Discard) }
	}
	nothing := func() error { return nil }
	undoes := undo
	if c.resumed || len(c.suspended) > 0 {
		undoes = undoResumed
	}
	var removed *serviceState
	created := false
	steps := []struct {
		name     string
		do, undo func() error
	}{
		{"undo", nothing, step(undoes)},
		{"keep", step(keep), nothing},
		{"remove", func() error {
			if c.older && !c.same {
				removed, c.svc, c.older = c.svc, nil, false
			}
			return nil
		}, func() error {
			if removed != nil {
				c.svc, c.older = &serviceState{Settings: defaults, Start: removed.Start}, true
				c.delays, c.neverRan = removed.Start == startAuto, true
			}
			return nil
		}},
		{"create", func() error {
			if c.svc == nil {
				created = true
				c.svc, c.delays, c.neverRan = &serviceState{Settings: defaults, Start: startAuto}, true, true
			}
			return nil
		}, func() error {
			if created {
				c.svc, c.planned = nil, false
			}
			return nil
		}},
		{"unwrite", nothing, func() error {
			if err := c.broke("unwrite"); err != nil { // its program did not start
				return err
			}
			return unwrite(c, io.Discard)
		}},
		{"write", step(write), nothing},
		{"start", func() error {
			started, err := launch(c, io.Discard)
			if err != nil || !started {
				return err
			}
			return follow(c, io.Discard, c.tell)
		}, step(stopStarted)},
		{"check", func() error {
			if c.broke("fails later") != nil && c.started != nil {
				_, c.planned = c.svc.Settings[recovery]
				c.svc.Running = false
			}
			return stillServes(c, c.tell)
		}, nothing},
		{"settle", step(settle), nothing},
		{"end", nothing, nothing},
	}
	cut := func(at string, left []undoing) {
		if c.cutAt == at {
			c.cutAt, c.suspended = "", left
			// What was running is not after the computer started again.
			if c.svc != nil {
				c.svc.Running = false
			}
			c.neverRan, c.leftStopped, c.planned = true, false, false
			panic(cutOff{})
		}
	}
	undos := slices.Clone(c.suspended)
	for _, s := range steps {
		cut(s.name, undos)
		err := errBroken
		if s.name != failAt {
			c.suspended = undos // should the step itself be cut off
			err = s.do()
		}
		undos = slices.Insert(undos, 0, undoing{s.name, s.undo})
		if err == nil {
			continue
		}
		for i, done := range undos {
			cut("undo of "+done.name, undos[i:])
			if err = done.do(); err != nil {
				c.failed = append(c.failed, err)
			}
		}
		c.suspended = nil
		return false
	}
	c.suspended = nil
	for range 2 { // Windows runs the end of a cut-off install as well
		if err := forget(c, io.Discard); err != nil {
			c.failed = append(c.failed, err)
		}
	}
	return true
}

// try is one run of the installer.
type try struct {
	failAt, cutAt string
	broken        []string
	// before is what happens to the computer first.
	before func(c *computer)
	// resumed is a computer that says it goes on with an install, without one.
	resumed bool
	// same is a run of the package that is installed already.
	same bool
	// restarts is a service that Windows will start again after a failure.
	restarts bool
}

func restart(c *computer) {
	if c.svc != nil && c.svc.Start == startAuto {
		_ = c.start()
	}
}

func setEnvironment(c *computer) { c.svc.Settings = with(c.svc.Settings, environment, "DATA=E:") }

func TestTheOperatorsSettingsAcrossUpgrades(t *testing.T) {
	good := try{}
	theirs := with(operators, environment, "DATA=E:")
	// Windows forgot the delay when the service was disabled.
	leftOff := serviceState{settings{"FailureActions": defaults["FailureActions"]}, startDisabled, false}
	fails := try{broken: []string{"fails later"}}
	undoFails := try{failAt: "start", broken: []string{"apply"}}
	withDelay := func(start startType) serviceState {
		s := maps.Clone(operators)
		s[delayedStart] = delays
		return serviceState{s, start, false}
	}
	was := func(start startType, running bool) serviceState { return serviceState{operators, start, running} }
	auto, off := was(startAuto, true), was(startDisabled, false)
	for _, test := range []struct {
		row     string
		before  serviceState
		tries   []try
		older   bool // whose service it is afterwards
		after   serviceState
		kept    stage
		mayBare bool
	}{
		{row: "G1", before: auto, tries: []try{good}, after: auto},
		{row: "G2", before: was(startAuto, false), tries: []try{good}, after: was(startAuto, false)},
		{row: "G2 failed", before: was(startAuto, false), tries: []try{{failAt: "end"}}, older: true, after: was(startAuto, false)},
		{row: "G2 failed twice", before: was(startAuto, false), tries: []try{{failAt: "end"}, {failAt: "end"}}, older: true, after: was(startAuto, false)},
		{row: "G2 failed, then good", before: was(startAuto, false), tries: []try{{failAt: "end"}, good}, after: was(startAuto, false)},
		{row: "its delayed start is still to come", before: was(startAuto, false),
			tries: []try{{before: func(c *computer) { c.neverRan = true }, failAt: "end"}, good}, after: auto},
		{row: "G3 manual", before: was(startManual, false), tries: []try{good}, after: was(startManual, false)},
		{row: "G3 disabled", before: off, tries: []try{good}, after: off},
		{row: "G4 manual", before: was(startManual, true), tries: []try{good}, after: was(startManual, true)},
		{row: "G4 disabled", before: was(startDisabled, true), tries: []try{good}, after: was(startDisabled, true)},
		{row: "G4 manual, failed", before: was(startManual, true), tries: []try{{failAt: "end"}}, older: true, after: was(startManual, true)},
		{row: "G4 disabled, failed early", before: was(startDisabled, true), tries: []try{{failAt: "create"}}, older: true, after: was(startDisabled, true)},
		{row: "G4 disabled, failed", before: was(startDisabled, true), tries: []try{{failAt: "start"}}, older: true, after: was(startDisabled, true)},
		{row: "G4 disabled, failed late", before: was(startDisabled, true), tries: []try{{failAt: "end"}}, older: true, after: was(startDisabled, true)},
		{row: "the older service does not start", before: was(startManual, true), tries: []try{{broken: []string{"start"}}}, older: true,
			after: was(startManual, false)},
		{row: "the older service was disabled, and does not start", before: was(startDisabled, true), tries: []try{{broken: []string{"start"}}},
			older: true, after: off},
		{row: "its start type cannot be set", before: was(startDisabled, true), tries: []try{{failAt: "end", broken: []string{"start type after the start"}}},
			older: true, after: was(startAuto, true)},
		{row: "the older service does not start, and somebody repairs it", before: auto, tries: []try{{broken: []string{"start"}},
			{before: func(c *computer) { setEnvironment(c); c.svc.Start, c.svc.Running = startManual, true }}}, after: serviceState{theirs, startManual, true}},
		{row: "the same again", before: auto, tries: []try{{same: true}}, older: true, after: auto},
		{row: "the same again, stopped", before: was(startAuto, false), tries: []try{{same: true}}, older: true, after: was(startAuto, false)},
		{row: "the same again, disabled but running", before: was(startDisabled, true), tries: []try{{same: true}}, older: true, after: was(startDisabled, true)},
		{row: "the same again, and it does not start", before: auto, tries: []try{{same: true, broken: []string{"start"}}}, older: true, after: was(startAuto, false)},
		{row: "F1", before: auto, tries: []try{{broken: []string{"writeNotes"}}}, older: true, after: auto},
		{row: "F2", before: auto, tries: []try{{failAt: "create"}}, older: true, after: auto},
		{row: "F2 off", before: off, tries: []try{{failAt: "create"}}, older: true, after: off},
		{row: "F4", before: auto, tries: []try{{failAt: "start"}}, older: true, after: auto},
		{row: "F4 late", before: was(startManual, false), tries: []try{{failAt: "end"}}, older: true, after: was(startManual, false)},
		{row: "F5", before: auto, tries: []try{undoFails}, older: true, kept: stageNoted,
			after: leftOff},
		{row: "F7 good", before: auto, tries: []try{{broken: []string{"hangs"}}}, after: auto},
		{row: "F7 failed", before: auto, tries: []try{{failAt: "create", broken: []string{"hangs"}}}, older: true, after: auto},
		{row: "F7 cannot be ended", before: auto, tries: []try{{broken: []string{"hangs", "stop"}}}, older: true, after: auto},
		{row: "R1", before: auto, tries: []try{undoFails, good}, after: auto},
		{row: "R1 off", before: off, tries: []try{undoFails, good}, after: off},
		{row: "R2", before: auto, tries: []try{undoFails, {failAt: "start"}}, older: true, after: auto},
		{row: "R3", before: auto, tries: []try{undoFails, undoFails}, older: true, kept: stageNoted,
			after: leftOff},
		{row: "R4 good", before: auto, tries: []try{undoFails, {before: setEnvironment}}, after: serviceState{theirs, startAuto, true}},
		{row: "R4 failed", before: auto, tries: []try{undoFails, {before: setEnvironment, failAt: "start"}}, older: true,
			after: serviceState{theirs, startAuto, true}},
		{row: "C1", before: auto, tries: []try{{cutAt: "remove"}, good}, after: auto},
		{row: "C1 failed", before: auto, tries: []try{{cutAt: "remove"}, {failAt: "start"}}, older: true, after: auto},
		{row: "C2", before: off, tries: []try{{cutAt: "create"}, good}, after: off},
		{row: "C4 good", before: was(startManual, true), tries: []try{{cutAt: "start"}, good}, after: was(startManual, true)},
		{row: "C5", before: off, tries: []try{{cutAt: "end"}, good}, after: off},
		{row: "C3 failed", before: auto, tries: []try{{cutAt: "create"}, {failAt: "start"}}, older: true, after: auto},
		{row: "C4 failed", before: auto, tries: []try{{cutAt: "start"}, {failAt: "end"}}, older: true, after: auto},
		{row: "C5 failed", before: auto, tries: []try{{cutAt: "end"}, {failAt: "end"}}, older: true, after: auto},
		{row: "C5 failed off", before: off, tries: []try{{cutAt: "end"}, {failAt: "end"}}, older: true, after: off},
		{row: "cut off before anything was noted, then failed", before: auto, tries: []try{{cutAt: "keep"}, {failAt: "end"}}, older: true, after: auto},
		{row: "cut off, failed, failed", before: auto, tries: []try{{cutAt: "end"}, {failAt: "end"}, {failAt: "end"}}, older: true, after: auto},
		{row: "cut off, failed, failed, good", before: off, tries: []try{{cutAt: "end"}, {failAt: "end"}, {failAt: "start"}, good}, after: off},
		{row: "cut off twice, then failed", before: auto, tries: []try{{cutAt: "end"}, {cutAt: "start"}, {failAt: "end"}}, older: true, after: auto},
		{row: "cut off twice, failed, good", before: auto, tries: []try{{cutAt: "create"}, {cutAt: "end"}, {failAt: "end"}, good}, after: auto},
		{row: "resumes nothing, good", before: auto, tries: []try{{resumed: true}}, after: auto},
		{row: "resumes nothing, failed", before: auto, tries: []try{{resumed: true, failAt: "end"}}, older: true, after: auto},
		{row: "resumes nothing after F5, failed", before: auto, tries: []try{undoFails, {resumed: true, failAt: "end"}}, older: true, kept: stageRestored, after: auto},
		{row: "resumes nothing after F5, failed, then changed", before: auto, tries: []try{undoFails, {resumed: true, failAt: "end"},
			{before: func(c *computer) { setEnvironment(c); c.svc.Start = startManual }}}, after: serviceState{theirs, startManual, true}},
		{row: "resumes nothing after F5, failed, good", before: auto, tries: []try{undoFails, {resumed: true, failAt: "end"}, good}, after: auto},
		{row: "resumes nothing after F5, failed twice", before: auto, tries: []try{undoFails, {resumed: true, failAt: "end"}, {failAt: "end"}}, older: true, after: auto},
		{row: "C5 turned on since", before: off, tries: []try{{cutAt: "end"},
			{before: func(c *computer) { c.svc.Start, c.svc.Running = startAuto, true }}}, after: auto},
		{row: "C6", before: off, tries: []try{{cutAt: "settle"}, {before: restart}}, after: off},
		{row: "C6 turned off since", before: auto, tries: []try{{cutAt: "settle"},
			{before: func(c *computer) { c.svc.Start = startManual }}}, after: was(startManual, true)},
		{row: "C7 good", before: auto, tries: []try{{failAt: "start", cutAt: "undo of undo"}, good}, after: auto},
		{row: "C7 failed", before: off, tries: []try{{failAt: "start", cutAt: "undo of undo"}, {failAt: "start"}}, older: true, after: off},
		{row: "C8", before: auto, tries: []try{{failAt: "start", cutAt: "undo of undo"}, {before: setEnvironment}},
			after: serviceState{theirs, startAuto, true}},
		{row: "C9 good", before: auto, tries: []try{{failAt: "start", cutAt: "undo of undo"}, {before: restart}}, after: auto, mayBare: true},
		{row: "C9 failed", before: auto, tries: []try{{failAt: "start", cutAt: "undo of undo"}, {before: restart, failAt: "start"}},
			older: true, after: auto, mayBare: true},
		{row: "F5 with Unwrite not run", before: auto, tries: []try{{failAt: "start", broken: []string{"apply in undo", "unwrite"}}, good}, after: auto},
		{row: "F7 in Settle", before: was(startManual, false), tries: []try{{broken: []string{"hangs"}}}, after: was(startManual, false)},
		{row: "delayed", before: withDelay(startAuto), tries: []try{good}, after: withDelay(startAuto)},
		{row: "delayed, failed", before: withDelay(startAuto), tries: []try{{failAt: "end"}}, older: true, after: withDelay(startAuto)},
		{row: "delayed, manual", before: withDelay(startManual), tries: []try{good}, after: withDelay(startManual)},
		{row: "delayed, disabled, failed", before: withDelay(startDisabled), tries: []try{{failAt: "start"}}, older: true, after: withDelay(startDisabled)},
		{row: "delayed, after F5", before: withDelay(startAuto), tries: []try{{failAt: "start", broken: []string{"apply in undo"}}, {failAt: "start"}},
			older: true, after: withDelay(startAuto)},
		{row: "delayed, C5", before: withDelay(startDisabled), tries: []try{{cutAt: "end"}, good}, after: withDelay(startDisabled)},
		{row: "disabled for it", before: auto, tries: []try{{restarts: true}}, after: auto},
		{row: "disabled for it, manual", before: was(startManual, true), tries: []try{{restarts: true}}, after: was(startManual, true)},
		{row: "disabled for it, delayed", before: withDelay(startAuto), tries: []try{{restarts: true}}, after: withDelay(startAuto)},
		{row: "disabled for it, disabled before", before: was(startDisabled, true), tries: []try{{restarts: true}}, after: was(startDisabled, true)},
		{row: "disabled for it, failed", before: was(startManual, true), tries: []try{{restarts: true, failAt: "remove"}}, older: true, after: was(startManual, true)},
		{row: "disabled for it, failed late", before: auto, tries: []try{{restarts: true, failAt: "end"}}, older: true, after: auto},
		{row: "disabled for it, cut off", before: was(startManual, true), tries: []try{{restarts: true, cutAt: "disabled"}, good}, after: was(startManual, true)},
		{row: "disabled for it, cut off, delayed", before: withDelay(startAuto), tries: []try{{restarts: true, cutAt: "disabled"}, good}, after: withDelay(startAuto)},
		{row: "disabled for it, cut off before the removal", before: auto, tries: []try{{restarts: true, cutAt: "remove"}, good}, after: auto},
		{row: "disabled for it, cut off, failed", before: was(startManual, true), tries: []try{{restarts: true, cutAt: "remove"}, {failAt: "end"}}, older: true,
			after: was(startManual, true)},
		{row: "disabled for it, cut off, disabled before", before: was(startDisabled, true), tries: []try{{restarts: true, cutAt: "remove"}, good},
			after: was(startDisabled, true)},
		{row: "fails after it served", before: auto, tries: []try{fails}, older: true, after: auto},
		{row: "fails, and did not run", before: was(startAuto, false), tries: []try{fails}, after: was(startAuto, false)},
		{row: "fails, and did not run, manual", before: was(startManual, false), tries: []try{fails}, after: was(startManual, false)},
		{row: "fails, and did not run, cut off", before: was(startManual, false),
			tries: []try{{broken: []string{"fails later"}, cutAt: "settle"}, fails}, after: was(startManual, false)},
		{row: "fails, and did not run, cut off, failed", before: was(startManual, false),
			tries: []try{{broken: []string{"fails later"}, cutAt: "settle"}, {failAt: "end"}}, older: true, after: was(startManual, false)},
		{row: "cut off twice", before: off, tries: []try{{cutAt: "settle"}, {cutAt: "settle", before: restart}, {before: restart}}, after: off},
		{row: "cut off, then cut off again after the removal", before: was(startManual, true),
			tries: []try{{cutAt: "create"}, {cutAt: "write"}, good}, after: was(startManual, true)},
	} {
		t.Run(test.row, func(t *testing.T) {
			before := test.before
			c := &computer{svc: &before, older: true}
			for _, one := range test.tries {
				if one.before != nil {
					one.before(c)
				}
				c.broken, c.cutAt, c.resumed, c.same, c.restarts = one.broken, one.cutAt, one.resumed, one.same, one.restarts
				c.upgrade(one.failAt)
				if c.cutAt != "" {
					t.Fatalf("never came to %q", c.cutAt)
				}
				if c.planned && c.svc != nil && c.svc.Start != startDisabled {
					c.svc.Running = true
				}
				c.planned = false
			}
			if c.svc == nil || c.older != test.older || !c.svc.Settings.equal(test.after.Settings) ||
				c.svc.Start != test.after.Start || c.svc.Running != test.after.Running {
				t.Errorf("service of the older version %t: %+v\nwant %t: %+v", c.older, c.svc, test.older, test.after)
			}
			if want := c.svc != nil && c.svc.Start == startAuto && c.svc.Settings[delayedStart].number() != 0; c.delays != want {
				t.Errorf("Windows delays the start: %t, want %t", c.delays, want)
			}
			switch {
			case test.kept == "" && c.kept != nil:
				t.Errorf("notes stayed: %+v", c.kept)
			case test.kept != "" && (c.kept == nil || c.kept.Stage != test.kept || !c.kept.Settings.equal(test.before.Settings) ||
				c.kept.Start != test.before.Start || c.kept.Running != test.before.Running):
				t.Errorf("notes = %+v, want what was noted first", c.kept)
			}
			if c.held != nil {
				t.Errorf("the service still counts as disabled by an upgrade, from start type %d", *c.held)
			}
			if c.bare && !test.mayBare {
				t.Error("the older version ran without its settings")
			}
		})
	}
}

func TestAFirstInstallHasNothingToKeep(t *testing.T) {
	for row, failAt := range map[string]string{"G5": "", "F6": "start"} {
		c := &computer{}
		ok := c.upgrade(failAt)
		if ok != (failAt == "") || c.kept != nil || len(c.failed) != 0 {
			t.Errorf("%s: ok %t, notes %+v, %v", row, ok, c.kept, c.failed)
		}
		if ok && (!c.svc.Settings.equal(defaults) || !c.svc.Running) {
			t.Errorf("%s: %+v", row, c.svc)
		}
	}
}

func TestShouldRun(t *testing.T) {
	const crashed = 1067
	for name, test := range map[string]struct {
		readable, stopped, updating, left bool
		exitCode                          uint32
		start                             startType
		want                              bool
	}{
		"runs":                              {true, false, false, false, 0, startAuto, true},
		"stopped by somebody":               {true, true, false, false, 0, startAuto, false},
		"stopped by the product's update":   {true, true, true, false, 0, startAuto, true},
		"ended with an error":               {true, true, false, false, crashed, startAuto, true},
		"waits for its delayed start":       {true, true, false, false, neverStarted, startAuto, true},
		"stopped, by a failed upgrade too":  {true, true, false, true, neverStarted, startAuto, false},
		"ended with an error since":         {true, true, false, true, crashed, startAuto, true},
		"manual and never started":          {true, true, false, false, neverStarted, startManual, false},
		"disabled and never started":        {true, true, false, false, neverStarted, startDisabled, false},
		"the state cannot be read":          {false, false, false, false, 0, startManual, true},
		"disabled, and ended with an error": {true, true, false, false, 1, startDisabled, true},
	} {
		if got := shouldRun(test.readable, test.stopped, test.updating, test.left, test.exitCode, test.start); got != test.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}

func TestC9WithoutAnySettingsOfTheOperators(t *testing.T) {
	c := &computer{svc: &serviceState{defaults, startAuto, false}, older: true, cutAt: "undo of undo"}
	c.upgrade("start")
	restart(c)
	// The rollback that was cut off is finished, or the next try fails at once.
	if err := undo(c, io.Discard); err != nil || c.svc.Running || c.svc.Start != startAuto || c.kept != nil {
		t.Errorf("undo = %v, service %+v, notes %+v", err, c.svc, c.kept)
	}
}

func TestF6SaysNothingOfAnEarlierVersion(t *testing.T) {
	c := &computer{broken: []string{"readNotes"}}
	if err := undo(c, io.Discard); err != nil {
		t.Errorf("undo of a first install = %v", err)
	}
}

func TestF3WriteFails(t *testing.T) {
	c := &computer{svc: &serviceState{operators, startAuto, true}, older: true}
	n := notes{serviceState: *c.svc, Stage: stageNoted}
	c.kept, c.broken = &n, []string{"apply"}
	if err := write(c, io.Discard); !errors.Is(err, errBroken) || c.kept.Stage != stageNoted {
		t.Errorf("write = %v, notes %+v", err, c.kept)
	}
}

func TestC3TheNotesOutliveAnUndoingWithoutAService(t *testing.T) {
	c := &computer{kept: &notes{serviceState: serviceState{operators, startAuto, true}, Stage: stageNoted}}
	if err := undo(c, io.Discard); err != nil || c.kept == nil || !c.kept.Settings.equal(operators) {
		t.Errorf("undo = %v, notes %+v", err, c.kept)
	}
}

func TestF5SaysWhatToDo(t *testing.T) {
	c := &computer{svc: &serviceState{operators, startAuto, true}, older: true, broken: []string{"apply"}}
	c.upgrade("start")
	said := errors.Join(c.failed...).Error()
	if !strings.Contains(said, "Install the newer version again") || strings.Contains(said, "D:") {
		t.Errorf("said %q", said)
	}
}

func TestU1TheRemovalDiscardsTheNotes(t *testing.T) {
	manual := startManual
	c := &computer{kept: &notes{Stage: stageNoted}, held: &manual}
	for range 2 {
		if err := discard(c, io.Discard); err != nil || c.kept != nil || c.held != nil {
			t.Errorf("discard = %v, notes %+v", err, c.kept)
		}
	}
}
