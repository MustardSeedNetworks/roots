// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// task is one that the package registers for the product's updates.
type task struct {
	name, args, trigger string
}

const (
	everyNight = `<CalendarTrigger><StartBoundary>2024-01-01T03:00:00</StartBoundary>` +
		`<ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger>`
	// afterStart also comes every five minutes from then on, without an end. That is a
	// trigger of its own, because a new task's would wait for the next start of the computer.
	afterStart = `<BootTrigger><Delay>PT2M</Delay></BootTrigger>` +
		`<TimeTrigger><Repetition><Interval>PT5M</Interval></Repetition>` +
		`<StartBoundary>2024-01-01T00:00:00</StartBoundary></TimeTrigger>`
)

func (p Product) tasks() []task {
	var tasks []task
	if p.UpdateTask != "" {
		tasks = append(tasks, task{p.UpdateTask, p.UpdateTaskArgs, everyNight})
	}
	if p.BootTask != "" {
		tasks = append(tasks, task{p.BootTask, p.BootTaskArgs, afterStart})
	}
	return tasks
}

// definition is the task as schtasks reads it. It also starts, and goes on, while a
// laptop runs on battery: ending an update halfway would be worse.
//
// An update moves the program aside, as <program>.old, and until the new package is
// on there is none under its own name. <program>.old.json is there while an update
// is unfinished. The task then starts the program that was moved aside, which puts
// itself back if need be and hands over.
func (t task) definition(cmd, program string, on bool) ([]byte, error) {
	line := strings.NewReplacer("PROGRAM", program, "ARGS", t.args).Replace(
		`/d /c if exist "PROGRAM.old" (if exist "PROGRAM.old.json" ("PROGRAM.old" ARGS) else "PROGRAM" ARGS) else "PROGRAM" ARGS`)
	var command, arguments bytes.Buffer
	if err := errors.Join(xml.EscapeText(&command, []byte(cmd)), xml.EscapeText(&arguments, []byte(line))); err != nil {
		return nil, err
	}
	text := `<?xml version="1.0" encoding="UTF-16"?>` +
		`<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">` +
		`<Triggers>` + t.trigger + `</Triggers>` +
		`<Principals><Principal id="Author"><UserId>S-1-5-18</UserId><RunLevel>HighestAvailable</RunLevel></Principal></Principals>` +
		`<Settings><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>` +
		`<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><ExecutionTimeLimit>PT72H</ExecutionTimeLimit><Enabled>` + strconv.FormatBool(on) + `</Enabled></Settings>` +
		`<Actions Context="Author"><Exec><Command>` + command.String() + `</Command><Arguments>` + arguments.String() +
		`</Arguments></Exec></Actions></Task>`
	const byteOrderMark = 0xFEFF
	return binary.Append(nil, binary.LittleEndian, append([]uint16{byteOrderMark}, utf16.Encode([]rune(text))...))
}

// setTasks runs after the package has registered the service, which so names the
// program that this package installed. A task that somebody switched off stays off, but
// not one that an uninstall switched off which was cut off since.
func setTasks(s setup) error {
	program, err := s.serviceProgram()
	if err != nil {
		return err
	}
	if err = s.isOurs(program); err != nil {
		return fmt.Errorf("the service %q: %w", s.Service, err)
	}
	// The path is in the command more than once, so that one percent sign makes pairs
	// too, but cmd leaves what is no variable's name as it is.
	if strings.Count(program, "%") > 1 {
		return fmt.Errorf("the scheduled tasks cannot start %s, because of the percent signs in its path. "+
			"Install into another folder", program)
	}
	cmd, err := inSystem("cmd.exe")
	if err != nil {
		return err
	}
	paused, err := s.pausedBefore()
	if err != nil {
		return err
	}
	file := filepath.Join(s.own, "task.xml")
	for _, t := range s.tasks() {
		definition, err := t.definition(cmd, program, s.isOn(t.name) || slices.Contains(paused, t.name))
		if err != nil {
			return err
		}
		if err = securedir.WriteFile(file, definition, securedir.Options{}); err != nil {
			return err
		}
		if err = s.createTask(t.name, file); err != nil {
			return fmt.Errorf("register the scheduled task %q: %w", t.name, err)
		}
	}
	return s.eachVersion(func(s setup) error { return s.change(func(f *findings) { f.Paused = nil }) })
}

// isOn is true too for a task that is not there or cannot be read.
func (s setup) isOn(name string) bool {
	exists, err := s.taskExists(name)
	if err != nil || !exists {
		return true
	}
	on, err := s.taskEnabled(name)
	return on || err != nil
}

// pausedBefore are the tasks that an uninstall of any version switched off and did
// not come to remove.
func (s setup) pausedBefore() (paused []string, err error) {
	err = s.eachVersion(func(s setup) error {
		f, err := s.found()
		paused = append(paused, f.Paused...)
		return err
	})
	return paused, err
}

// eachVersion calls do for each version of the product whose installer's own folder
// is there with findings in it.
func (s setup) eachVersion(do func(s setup) error) error {
	programs, prefix := filepath.Dir(s.own), s.folder("")
	entries, err := os.ReadDir(programs)
	if err != nil {
		return err
	}
	prefix = strings.TrimSuffix(prefix, s.Version)
	for _, entry := range entries {
		s.own = filepath.Join(programs, entry.Name())
		if !strings.HasPrefix(entry.Name(), prefix) {
			continue
		}
		if data, readErr := readOwn(s.own); readErr != nil || data == nil {
			continue // no version of the product made it, or there is nothing in it
		}
		if err = do(s); err != nil {
			return err
		}
	}
	return nil
}

func removeTasks(s setup) error {
	var left []string
	for _, t := range s.tasks() {
		exists, err := s.taskExists(t.name)
		if exists {
			err = s.deleteTask(t.name)
		}
		if err != nil {
			left = append(left, fmt.Sprintf(`The scheduled task %q could not be removed (%v). Remove it with: schtasks /Delete /TN "%s" /F`,
				t.name, err, t.name))
		}
	}
	return s.leave("RemoveTasks", strings.Join(left, "\n"))
}

// pauseTasks switches off those tasks that are on. A try that was cut off noted
// them already, and finds them off.
func pauseTasks(s setup) error {
	var failed error
	for _, t := range s.tasks() {
		exists, err := s.taskExists(t.name)
		on := false
		if err == nil && exists {
			on, err = s.taskEnabled(t.name)
		}
		if err == nil && on {
			err = s.change(func(f *findings) { f.Paused = append(f.Paused, t.name) })
			if err == nil {
				err = s.enableTask(t.name, false)
			}
		}
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("switch off the scheduled task %q: %w", t.name, err))
		}
	}
	return failed
}

// resumeTasks switches on again what [pauseTasks] switched off.
func resumeTasks(s setup) error {
	f, err := s.found()
	if err != nil {
		return err
	}
	var failed error
	for _, name := range f.Paused {
		if err = s.enableTask(name, true); err != nil {
			failed = errors.Join(failed, fmt.Errorf("switch on the scheduled task %q: %w", name, err))
		}
	}
	if failed != nil {
		return failed
	}
	return s.change(func(f *findings) { f.Paused = nil })
}
