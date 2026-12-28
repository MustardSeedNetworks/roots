// SPDX-License-Identifier: BUSL-1.1

// Package msihelper is the small program inside a product's Windows installer
// package that does what the package cannot say in tables. It runs as SYSTEM.
//
// The package starts it for one step at a time and passes the name of the step, and to
// two of them the product codes that Windows found. It passes nothing else: what the
// product is called and where its things are was fixed when the program was built.
// After an install that was cut off, Windows runs the steps again from the beginning,
// and those that clean up more than once. So every step can be repeated, and can find
// the work of an earlier try half done.
package msihelper

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Product is what the program knows about the product whose package it is in.
type Product struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// UpgradeCode is what all versions of the package have in common, without braces.
	UpgradeCode string `json:"upgradeCode"`
	// Service is the name of the Windows service, and of its event log source.
	Service string `json:"service"`
	// Program is the file name of the product's program.
	Program string `json:"program"`
	// Data is the name of its folder in ProgramData.
	Data string `json:"data"`
	// ServiceDirs are the folders in Data that the service checks when it starts, none for
	// Data itself. The first has the certificates, in its folder certs. BackupDir is the
	// folder in it that commands write backups to, "" for the first one itself.
	ServiceDirs []string `json:"serviceDirs"`
	BackupDir   string   `json:"backupDir"`
	// UpdateTask and BootTask are the scheduled tasks for its updates, "" for none.
	UpdateTask     string `json:"updateTask"`
	UpdateTaskArgs string `json:"updateTaskArgs"`
	BootTask       string `json:"bootTask"`
	BootTaskArgs   string `json:"bootTaskArgs"`
}

// plainName fits into a path or a registry key without changing where it leads.
var plainName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9 ._+-]*[A-Za-z0-9])?$`)

var guid = regexp.MustCompile(`^[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12}$`)

// Decode reads a product from the base64 of its JSON, the form in which it goes
// through the linker's -X flag.
func Decode(encoded string) (Product, error) {
	var p Product
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return p, fmt.Errorf("the product this was built for: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&p); err != nil {
		return p, fmt.Errorf("the product this was built for: %w", err)
	}
	names := map[string]string{"name": p.Name, "version": p.Version, "service": p.Service, "program": p.Program, "data": p.Data}
	for _, t := range p.tasks() {
		// Arguments may begin with dashes, which a name may not.
		names["task"], names["arguments of "+t.name] = t.name, strings.TrimLeft(t.args, "-")
	}
	for i, dir := range p.ServiceDirs {
		names[fmt.Sprintf("service folder %d", i+1)] = dir
	}
	if p.BackupDir != "" {
		names["backup folder"] = p.BackupDir
	}
	for field, value := range names {
		if !plainName.MatchString(value) {
			return p, fmt.Errorf("the product this was built for: its %s %q is not a plain name", field, value)
		}
	}
	if !guid.MatchString(p.UpgradeCode) {
		return p, fmt.Errorf("the product this was built for: its upgrade code %q is not a GUID without braces. "+
			"The windows-msi action of MustardSeedNetworks/.github passes it on from 3.0.0", p.UpgradeCode)
	}
	return p, nil
}

// step does one thing for the package and writes to out what the person who reads
// the installer's log should know.
type step func(p Product, out io.Writer) error

// steps are the names that the package uses.
var steps = map[string]step{
	"Place":  placeHere,
	"Drop":   dropFolder,
	"Finish": inSetup(finish),
	"Report": report,

	"FinishInstall": inSetup(finishInstall),

	"KeepService":     onService(keep),
	"WriteService":    onService(write),
	"StartAndFollow":  startAndFollow,
	"StopStarted":     onService(stopStarted),
	"CheckStarted":    checkStarted,
	"ReportStart":     reportStart,
	"SettleService":   onService(settle),
	"UnwriteService":  onService(unwrite),
	"UndoService":     onService(undo),
	"UndoResumed":     onService(undoResumed),
	"ForgetService":   onService(forget),
	"DiscardSettings": both(onService(discard), inSetup(dropRequest)),

	"FindProgram":  inSetup(find),
	"CheckFolders": inSetup(checkFolders),

	"CheckUpdate": inSetup(checkUpdate),
	"ResumeTasks": inSetup(resumeTasks),
	"SetTasks":    inSetup(setTasks),
	"RemoveTasks": inSetup(removeTasks),
	"Untrust":     inSetup(untrust),

	"UntrustUndone": inSetup(untrustUndone),

	"StopPrograms": inSetup(stopPrograms),
	"WaitForFiles": inSetup(waitForFiles),
	"PurgeUpdater": inSetup(purgeUpdater),
	"PurgeData":    inSetup(purgeData),
}

// stepsWithFound also take the product codes of the versions that Windows found.
var stepsWithFound = map[string]func(p Product, s system, found string) error{
	"CheckVersions": checkVersions,
	"CheckUndone":   checkUndone,
}

func onService(do func(h host, out io.Writer) error) step {
	return func(p Product, out io.Writer) error {
		return inUpgrade(p.Service, out, func() error {
			return withHost(p.Service, func(h host) error { return do(h, out) })
		})
	}
}

// both does the second also if the first one fails.
func both(first, second step) step {
	return func(p Product, out io.Writer) error { return errors.Join(first(p, out), second(p, out)) }
}

func inSetup(do func(s setup) error) step {
	return func(p Product, out io.Writer) error {
		programs, err := programFiles()
		if err != nil {
			return err
		}
		data, err := programData()
		if err != nil {
			return err
		}
		return do(setup{Product: p, system: systemOf(p), own: p.folder(programs), data: filepath.Join(data, p.Data), out: out})
	}
}

// exitRefused is the only exit code of CheckUpdate that holds an uninstall back. The
// package compares with it, so that a program that is missing or may not run never does.
const exitRefused = 77

// Main runs the step that args names and returns the exit code. The installer's log
// gets what a step writes only when the program runs from its own folder, so a
// failure goes to the event log too.
func Main(encoded string, args []string, out io.Writer) int {
	p, err := Decode(encoded)
	if err != nil {
		_, _ = fmt.Fprintln(out, err)
		return 1
	}
	if err = run(p, args, out); err != nil {
		refused := errors.Is(err, errUnfinished)
		text := fmt.Sprintf("Installer of %s %s: %v", p.Name, p.Version, err)
		_, _ = fmt.Fprintln(out, text)
		if err = reportEvent(p.Service, text); err != nil {
			_, _ = fmt.Fprintln(out, "This could not be written to the event log:", err)
		}
		if refused {
			return exitRefused
		}
		return 1
	}
	return 0
}

func run(p Product, args []string, out io.Writer) error {
	if len(args) == 2 {
		if do, ok := stepsWithFound[args[0]]; ok {
			return do(p, systemOf(p), args[1])
		}
	}
	if len(args) != 1 {
		return errors.New("this program belongs to the installer, which names one step")
	}
	do, ok := steps[args[0]]
	if !ok {
		return fmt.Errorf("there is no step %q, only %s", args[0], strings.Join(slices.Sorted(maps.Keys(steps)), ", "))
	}
	return do(p, out)
}

// placeHere puts this program into its own folder in Program Files, where the
// other steps run it from: what a program inside the package writes is lost.
func placeHere(p Product, out io.Writer) error {
	programs, err := programFiles()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return place(p.folder(programs), exe, out)
}

func dropFolder(p Product, _ io.Writer) error {
	programs, err := programFiles()
	if err != nil {
		return err
	}
	return drop(p.folder(programs))
}
