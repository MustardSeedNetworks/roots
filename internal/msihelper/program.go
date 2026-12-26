// SPDX-License-Identifier: BUSL-1.1

package msihelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// system is what the steps need of Windows.
type system interface {
	// versions are those of the packages with that upgrade code that are installed
	// for the whole computer. With an error they are those that could be read.
	versions(upgradeCode string) ([]string, error)
	// serviceProgram is the program that the service runs, and "" without a service.
	serviceProgram() (string, error)
	taskExists(name string) (bool, error)
	taskEnabled(name string) (bool, error)
	enableTask(name string, on bool) error
	// createTask makes the task that definition, an XML file, describes.
	createTask(name, definition string) error
	deleteTask(name string) error
	// trusted is the thumbprint of the certificate with that fingerprint if this
	// computer trusts it, and otherwise "".
	trusted(fingerprint string) (string, error)
	// running are the programs whose path want accepts.
	running(want func(path string) bool) ([]process, error)
	// isUpdate is whether p is the product's own update. It is an error while the
	// arguments of p cannot be read, as those of one that is just starting.
	isUpdate(p process) (bool, error)
	// isStarted is whether file runs or is about to, which can be before running
	// has it. Somebody who changes the file looks the same, one who reads it does not.
	isStarted(file string) bool
	kill(p process) error
	inUse(file string) bool
	report(source, text string) error
}

// setup is one step's work for the product.
type setup struct {
	Product
	system
	// own is the program's own folder, see [Product.folder].
	own string
	// data is the folder that the service keeps its data in.
	data string
	out  io.Writer
}

// findings are what a step learns that a later one needs, when Windows cannot tell
// any more. They are in the program's own folder, survive an install that was cut
// off, and go with the folder.
type findings struct {
	// Program is where the product's program is.
	Program string `json:"program,omitempty"`
	// Paused are the tasks that were switched on before an uninstall.
	Paused []string `json:"paused,omitempty"`
	// Certificates are the fingerprints of those that the product had trusted.
	Certificates []string `json:"certificates,omitempty"`
	// Left is what stays behind, and how to remove it, by the step that found it.
	Left map[string]string `json:"left,omitempty"`
}

const findingsName = "findings.json"

func (s setup) say(format string, args ...any) { _, _ = fmt.Fprintf(s.out, format+"\n", args...) }

func (s setup) found() (findings, error) {
	var f findings
	data, err := readOwn(s.own)
	if err != nil || data == nil {
		return f, err
	}
	if err = json.Unmarshal(data, &f); err != nil {
		return f, fmt.Errorf("read %s: %w", filepath.Join(s.own, findingsName), err)
	}
	return f, nil
}

// readOwn returns nil if no step has found anything yet.
func readOwn(dir string) ([]byte, error) {
	file, err := securedir.OpenFile(filepath.Join(dir, findingsName), os.O_RDONLY, securedir.Options{})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func (s setup) change(change func(f *findings)) error {
	f, err := s.found()
	if err != nil {
		return err
	}
	change(&f)
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return securedir.WriteFile(filepath.Join(s.own, findingsName), data, securedir.Options{})
}

// leave notes what the step could not remove, and nothing any more if text is "".
func (s setup) leave(step, text string) error {
	if text != "" {
		s.say("%s", text)
	}
	return s.change(func(f *findings) {
		delete(f.Left, step)
		if text != "" {
			if f.Left == nil {
				f.Left = map[string]string{}
			}
			f.Left[step] = text
		}
	})
}

// find notes where the product's program is, before the service is deleted. It goes by
// the service, which only an administrator can change and which Windows runs as SYSTEM
// already, and not by the package's properties, which msiexec's command line can set.
func find(s setup) error {
	before, err := s.found()
	if err != nil {
		return err
	}
	program, err := s.lookFor(before.Program)
	// A refusal must not leave the later steps with what an earlier try found.
	return errors.Join(err, s.change(func(f *findings) { f.Program = program }))
}

// lookFor is the program that the service runs, or else the one that an uninstall
// noted which was cut off.
func (s setup) lookFor(noted string) (string, error) {
	program, err := s.serviceProgram()
	if err != nil {
		return "", fmt.Errorf("read which program the service %q runs: %w", s.Service, err)
	}
	from := fmt.Sprintf("the service %q", s.Service)
	if program == "" {
		if program, from = noted, "an uninstall that was cut off"; program == "" {
			s.say("There is no service %q, so the installer does not know of a program here", s.Service)
			return "", nil
		}
	}
	if err = s.isOurs(program); err != nil {
		return "", fmt.Errorf("%s names a program that is not the product's: %w", from, err)
	}
	return program, nil
}

// isOurs refuses all but the full path of the product's program on this computer.
func (s setup) isOurs(program string) error {
	if !filepath.IsAbs(program) || strings.HasPrefix(program, `\\`) || filepath.Clean(program) != program || !strings.EqualFold(filepath.Base(program), s.Program) {
		return fmt.Errorf("%q is not the full path of a %s on this computer", program, s.Program)
	}
	return nil
}

// program is what [find] noted.
func (s setup) program() (string, error) {
	f, err := s.found()
	if err != nil {
		return "", err
	}
	if f.Program == "" {
		return "", fmt.Errorf("the installer could not make sure where %s is, see above in its log", s.Program)
	}
	return f.Program, s.isOurs(f.Program)
}

// process is a running program.
type process struct {
	id   uint32
	path string
}

// runsProduct accepts the program at exe, and the copy beside it that an update
// moves out of the way and goes on running as.
func runsProduct(exe string) func(path string) bool {
	return func(path string) bool {
		return strings.EqualFold(path, exe) || len(path) > len(exe) && strings.EqualFold(path[:len(exe)+1], exe+".")
	}
}
