// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows/svc/mgr"
)

func TestNoVersionIsInstalled(t *testing.T) {
	versions, err := systemOf(widget).versions(widget.UpgradeCode)
	if err != nil || len(versions) != 0 {
		t.Errorf("versions = %q, %v", versions, err)
	}
}

// The tasks as Windows' own scheduler has them.
func TestTheScheduledTasks(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	s, _, _ := setupTest(t)
	s.Service, s.UpdateTask, s.BootTask = name, name+" Update", name+" Update after start"
	s.system = systemOf(s.Product)
	t.Cleanup(func() {
		for _, task := range s.tasks() {
			if exists, err := s.taskExists(task.name); err != nil || exists {
				t.Error(errors.Join(err, s.deleteTask(task.name)))
			}
		}
	})
	program, err := s.serviceProgram()
	if err != nil || s.isOurs(program) != nil {
		t.Fatalf("serviceProgram = %q, %v", program, err)
	}
	for range 2 {
		if err = setTasks(s); err != nil {
			t.Fatal(err)
		}
	}
	for task, trigger := range map[string]string{s.UpdateTask: "<DaysInterval>1</DaysInterval>", s.BootTask: "<Delay>PT2M</Delay>"} {
		definition, err := schtasks("/Query", "/TN", task, "/XML")
		if err != nil {
			t.Fatal(err)
		}
		if task == s.BootTask {
			for _, want := range []string{"<TimeTrigger>", "<Interval>PT5M</Interval>", "<MultipleInstancesPolicy>IgnoreNew<"} {
				if !strings.Contains(definition, want) {
					t.Errorf("%s has no %q:\n%s", task, want, definition)
				}
			}
			if strings.Contains(definition, "<Duration>") {
				t.Errorf("the repeated run ends some day:\n%s", definition)
			}
		}
		for _, want := range []string{trigger, "<UserId>S-1-5-18</UserId>", "<RunLevel>HighestAvailable</RunLevel>",
			"<DisallowStartIfOnBatteries>false<", "<StopIfGoingOnBatteries>false<", `cmd.exe</Command>`, program + ".old.json"} {
			if !strings.Contains(definition, want) {
				t.Errorf("%s has no %q:\n%s", task, want, definition)
			}
		}
	}
	if err = s.enableTask(s.BootTask, false); err != nil {
		t.Fatal(err)
	}
	enabled := func(when string, update, boot bool) {
		t.Helper()
		onUpdate, updateErr := s.taskEnabled(s.UpdateTask)
		onBoot, bootErr := s.taskEnabled(s.BootTask)
		if err := errors.Join(updateErr, bootErr); err != nil || onUpdate != update || onBoot != boot {
			t.Errorf("%s: %t, %t, %v; want %t, %t", when, onUpdate, onBoot, err, update, boot)
		}
	}
	enabled("set", true, false)
	if err = setTasks(s); err != nil {
		t.Fatal(err)
	}
	enabled("set again", true, false)
	if err = pauseTasks(s); err != nil {
		t.Fatal(err)
	}
	enabled("paused", false, false)
	if err = resumeTasks(s); err != nil {
		t.Fatal(err)
	}
	enabled("resumed", true, false)
	for range 2 {
		if err = removeTasks(s); err != nil {
			t.Fatal(err)
		}
	}
	if left := mustFind(t, s).Left; len(left) != 0 {
		t.Errorf("left = %v", left)
	}
	for _, task := range s.tasks() {
		if exists, err := s.taskExists(task.name); exists || err != nil {
			t.Errorf("%s is still there: %t, %v", task.name, exists, err)
		}
	}
}

// The scheduler starts the run again and again without a restart of the computer, also once
// an upgrade has registered the task anew.
func TestTheRunAfterAStartComesAgain(t *testing.T) {
	dir := trustedDir(t) // needs the same rights
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := inSystem("cmd.exe")
	if err != nil {
		t.Fatal(err)
	}
	runs := t.TempDir()
	if strings.Contains(runs, " ") {
		t.Skipf("the task cannot name %s", runs)
	}
	boot := task{
		name: filepath.Base(dir) + " after start", args: "update " + runs,
		trigger: strings.Replace(afterStart, "PT5M", "PT1M", 1), // the shortest there is
	}
	definition, err := boot.definition(cmd, program, true)
	if err != nil {
		t.Fatal(err)
	}
	file, system := filepath.Join(dir, "task.xml"), thisComputer{}
	if err = os.WriteFile(file, definition, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := system.deleteTask(boot.name); err != nil {
			t.Error(err)
		}
	})
	count := func() int {
		entries, err := os.ReadDir(runs)
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}
	for _, when := range []string{"installed", "upgraded"} {
		if err = system.createTask(boot.name, file); err != nil {
			t.Fatal(err)
		}
		before := count()
		for until := time.Now().Add(150 * time.Second); count() < before+2; time.Sleep(time.Second) {
			if time.Now().After(until) {
				t.Fatalf("%s: it ran %d times in two and a half minutes, want at least two", when, count()-before)
			}
		}
	}
}

func TestFindRefusesAServiceThatRunsAnotherProgram(t *testing.T) {
	name, _ := serviceTest(t, "runs", startAuto)
	s, _, _ := setupTest(t)
	s.Service = name
	s.system = systemOf(s.Product)
	if err := find(s); err != nil {
		t.Error(err)
	}
	onHost(t, name, func(h windowsHost) error {
		config, err := h.svc.Config()
		if err != nil {
			return err
		}
		config.BinaryPathName = `"` + filepath.Join(os.Getenv("SystemRoot"), "explorer.exe") + `" run`
		return h.svc.UpdateConfig(mgr.Config{ServiceType: config.ServiceType, StartType: config.StartType,
			ErrorControl: config.ErrorControl, BinaryPathName: config.BinaryPathName, DisplayName: config.DisplayName})
	})
	if err := find(s); err == nil || !strings.Contains(err.Error(), "not the product's") {
		t.Errorf("find with another program = %v", err)
	}
}
