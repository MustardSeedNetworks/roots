// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/eventlog"

	"github.com/MustardSeedNetworks/roots/internal/rootstore"
)

// eventID is the one that eventcreate's message file, which the products' sources
// use, shows as the bare text.
const eventID = 1

func programFiles() (string, error) {
	return windows.KnownFolderPath(windows.FOLDERID_ProgramFilesX64, 0)
}

func programData() (string, error) { return windows.KnownFolderPath(windows.FOLDERID_ProgramData, 0) }

func inSystem(name string) (string, error) {
	dir, err := windows.GetSystemDirectory()
	return filepath.Join(dir, name), err
}

// thisComputer is the [system] that the steps run on.
type thisComputer struct{ Product }

func systemOf(p Product) system { return thisComputer{p} }

func (c thisComputer) serviceProgram() (string, error) {
	var path string
	err := openHost(c.Service, func(h windowsHost) error {
		if h.svc == nil {
			return nil
		}
		config, err := h.svc.Config()
		if err != nil {
			return err
		}
		command, err := windows.DecomposeCommandLine(config.BinaryPathName)
		if err == nil && len(command) > 0 {
			path = command[0]
		}
		return err
	})
	return path, err
}

func (thisComputer) trusted(fingerprint string) (string, error) {
	return rootstore.Trusted(func(der []byte) bool { return fingerprintOf(der) == fingerprint })
}

func (thisComputer) running(want func(path string) bool) ([]process, error) { return processes(want) }
func (thisComputer) isUpdate(p process) (bool, error)                       { return isUpdate(p) }
func (thisComputer) kill(p process) error                                   { return kill(p) }
func (thisComputer) isStarted(file string) bool                             { return isStarted(file) }
func (thisComputer) inUse(file string) bool                                 { return inUse(file) }

func (thisComputer) report(source, text string) error { return reportEvent(source, text) }

func (thisComputer) taskExists(name string) (bool, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE,
		`SOFTWARE\Microsoft\Windows NT\CurrentVersion\Schedule\TaskCache\Tree\`+name, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, key.Close()
}

func (thisComputer) taskEnabled(name string) (bool, error) {
	definition, err := schtasks("/Query", "/TN", name, "/XML")
	if err != nil {
		return false, err
	}
	// A trigger has such an element too, and comes before the settings.
	_, settings, _ := strings.Cut(definition, "<Settings>")
	return !strings.Contains(settings, "<Enabled>false</Enabled>"), nil
}

func (thisComputer) enableTask(name string, on bool) error {
	state := "/DISABLE"
	if on {
		state = "/ENABLE"
	}
	_, err := schtasks("/Change", "/TN", name, state)
	return err
}

func (thisComputer) createTask(name, definition string) error {
	_, err := schtasks("/Create", "/F", "/TN", name, "/XML", definition)
	return err
}

func (thisComputer) deleteTask(name string) error {
	_, err := schtasks("/Delete", "/F", "/TN", name)
	return err
}

func schtasks(args ...string) (string, error) {
	program, err := inSystem("schtasks.exe")
	if err != nil {
		return "", err
	}
	var out strings.Builder
	code, err := ask(&out, program, args...)
	if err == nil && code != 0 {
		err = fmt.Errorf("schtasks %s: %s", args[0], strings.TrimSpace(out.String()))
	}
	return out.String(), err
}

func reportEvent(source, text string) error {
	log, err := eventlog.Open(source)
	if err != nil {
		return err
	}
	return errors.Join(log.Error(eventID, text), log.Close())
}

// ownerOf names the account that owns the folder, for a text.
func ownerOf(dir string) string {
	const unknown = "an account that could not be read"
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return unknown
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		return unknown
	}
	account, domain, _, err := owner.LookupAccount("")
	if err != nil { // it was deleted, or is of a domain that does not answer
		return owner.String()
	}
	return domain + `\` + account
}
