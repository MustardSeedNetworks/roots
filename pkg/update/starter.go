// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// An administrator waits for both. askTimeout bounds one question to the system.
// runTimeout is longer: a task that did start must not be told as one that did
// not only because the answer was late.
const (
	askTimeout = 5 * time.Second
	runTimeout = 30 * time.Second
)

// StarterState is why the updater would not take a request.
type StarterState string

const (
	// StarterMissing is a starter that is not installed: the package brings it.
	StarterMissing StarterState = "missing"
	// StarterOff is one that somebody stopped or disabled.
	StarterOff StarterState = "off"
	// StarterFailed is one that is installed and enabled and did not start.
	StarterFailed StarterState = "failed"
)

// StarterError says that a request would wait for an updater that does not start. A
// product can answer it as JSON, so that its page has a text for each state. Error
// may hold what the system's command printed: it is for the log, and pages use the
// fields.
type StarterError struct {
	State StarterState `json:"state"`
	// Name is what does not start: a systemd unit, a launchd job or a scheduled task.
	Name string `json:"name"`
	// Fix is the command that turns the starter on or starts it again. It is
	// empty for one that is missing.
	Fix string `json:"fix,omitempty"`
	// Log is the command that shows why it failed, for [StarterFailed].
	Log string `json:"log,omitempty"`
	// Shell is where Fix and Log are run.
	Shell securedir.Shell `json:"shell,omitempty"`
	err   error
}

func (e *StarterError) Error() string {
	text := fmt.Sprintf("%q, which starts the updater, is %s", e.Name, e.State)
	if e.err != nil {
		text += ": " + e.err.Error()
	}
	return text
}

func (e *StarterError) Unwrap() error { return e.err }

// Starter is what runs the update verb on a request: a systemd path unit, a
// launchd job, or a scheduled task. The first two watch the request file and
// would leave it waiting, without a word, while they are not there.
type Starter struct {
	product Product
	log     *slog.Logger
	goos    string
	run     Runner
	// jobs holds the files of the launchd jobs.
	jobs string
	// system finds the folder schtasks.exe and the files of the tasks are in.
	system func() (string, error)
	silent atomic.Bool
}

// NewStarter returns p's starter on this computer.
func NewStarter(p Product, log *slog.Logger) *Starter {
	return &Starter{
		product: p, log: log, goos: runtime.GOOS, run: ExecRunner,
		jobs: "/Library/LaunchDaemons", system: systemDirectory,
	}
}

// Check reports whether the starter would take a request, with a [*StarterError]
// if it would not. Call it before a request is saved. A system that gives no
// usable answer is no error: it must not block an updater that works. The log
// says so once, until there is an answer again. Only systemd says before a request
// that a starter has failed; elsewhere it is ready until Start fails.
func (s *Starter) Check(ctx context.Context) error {
	asking, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	found, err := s.look(asking)
	switch {
	case ctx.Err() != nil:
		return nil // the caller went away, which says nothing about the system
	case err == nil:
		s.silent.Store(false)
	case !s.silent.Swap(true):
		s.log.WarnContext(ctx, "the system does not say whether the updater can start",
			"event", "update.starter_unknown", "error", err)
	}
	if found == nil {
		return nil
	}
	if found.Fix != "" {
		found.Shell = securedir.ShellPOSIX
		if s.goos == "windows" {
			found.Shell = securedir.ShellPowerShellAdmin
		}
	}
	return found
}

// Start has the starter take the request that was just saved. Only Windows needs
// it: there is no file watch there. A service that runs as LocalSystem may do it.
// If it fails the caller withdraws the request; a run that starts after all finds
// none and installs only what is due without one.
func (s *Starter) Start(ctx context.Context) error {
	if s.goos != "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	task := s.product.WindowsTask
	system, err := s.system()
	if err == nil {
		_, err = s.run(ctx, filepath.Join(system, "schtasks.exe"), "/Run", "/TN", task)
	}
	if err != nil {
		return &StarterError{
			State: StarterFailed, Name: task, err: err,
			Fix:   `schtasks /Run /TN "` + task + `"`,
			Log:   `schtasks /Query /TN "` + task + `" /V /FO LIST`,
			Shell: securedir.ShellPowerShellAdmin,
		}
	}
	return nil
}

func (s *Starter) look(ctx context.Context) (*StarterError, error) {
	switch s.goos {
	case "linux":
		return s.lookSystemd(ctx)
	case "darwin":
		return s.lookLaunchd(ctx)
	case "windows":
		return s.lookTask(ctx)
	default:
		return nil, fmt.Errorf("no updater is known for %s", s.goos)
	}
}

var errNoStarterName = errors.New("the product does not name what starts its updater on this system")

func (s *Starter) lookSystemd(ctx context.Context) (*StarterError, error) {
	if s.product.Name == "" {
		return nil, errNoStarterName
	}
	unit, service := s.product.Name+"-update.path", s.product.Name+"-update.service"
	shown, err := systemdState(ctx, s.run, "/usr/bin/systemctl", unit)
	if err != nil {
		return nil, err
	}
	enable := "sudo systemctl enable --now " + unit
	load, active := shown["LoadState"], shown["ActiveState"]
	switch {
	case load == "not-found":
		return &StarterError{State: StarterMissing, Name: unit}, nil
	case load == "masked":
		return &StarterError{
			State: StarterOff, Name: unit, Fix: "sudo systemctl unmask " + unit + " && " + enable,
		}, nil
	case load == "loaded" && active == "active":
		return nil, nil
	case load == "loaded" && active == "inactive":
		return &StarterError{State: StarterOff, Name: unit, Fix: enable}, nil
	case load == "loaded" && active == "failed":
		// The service's start limit is what fails the path unit, and would again.
		return &StarterError{
			State: StarterFailed, Name: unit,
			Fix: "sudo systemctl reset-failed " + unit + " " + service + " && sudo systemctl restart " + unit,
			Log: "sudo journalctl -u " + unit + " -u " + service,
		}, nil
	default:
		return nil, fmt.Errorf("systemd says %q and %q about %s", load, active, unit)
	}
}

// launchdUnknown is the exit status of launchctl print for a job that is not loaded.
const launchdUnknown = 113

func (s *Starter) lookLaunchd(ctx context.Context) (*StarterError, error) {
	if s.product.LaunchdLabel == "" {
		return nil, errNoStarterName
	}
	job := s.product.LaunchdLabel + ".update"
	_, err := s.run(ctx, "/bin/launchctl", "print", "system/"+job)
	if err == nil {
		return nil, nil
	}
	if exit, ok := errors.AsType[exitCoder](err); !ok || exit.ExitCode() != launchdUnknown {
		return nil, err
	}
	plist := filepath.Join(s.jobs, job+".plist")
	if missing, statErr := missingFile(job, plist); missing != nil || statErr != nil {
		return missing, statErr
	}
	// It is there and not loaded: disabled, or taken out with bootout.
	return &StarterError{
		State: StarterOff, Name: job,
		Fix: "sudo launchctl enable system/" + job + " && sudo launchctl bootstrap system " + plist,
	}, nil
}

func (s *Starter) lookTask(ctx context.Context) (*StarterError, error) {
	task := s.product.WindowsTask
	if task == "" {
		return nil, errNoStarterName
	}
	system, err := s.system()
	if err != nil {
		return nil, err
	}
	// What schtasks says is in the language of the computer, and it ends with 1
	// whatever is wrong, so the task's own file says whether there is one.
	if missing, statErr := missingFile(task, filepath.Join(system, "Tasks", task)); missing != nil || statErr != nil {
		return missing, statErr
	}
	out, err := s.run(ctx, filepath.Join(system, "schtasks.exe"), "/Query", "/TN", task, "/XML")
	if err != nil {
		return nil, err
	}
	enabled, err := taskEnabled(out)
	if err != nil || enabled {
		return nil, err
	}
	return &StarterError{State: StarterOff, Name: task, Fix: `schtasks /Change /TN "` + task + `" /ENABLE`}, nil
}

// taskEnabled reads a task's definition. Its triggers can be switched off one by
// one too, which is no matter here.
func taskEnabled(definition []byte) (bool, error) {
	var task struct {
		XMLName  xml.Name `xml:"Task"`
		Settings struct {
			Enabled string `xml:"Enabled"`
		} `xml:"Settings"`
	}
	// It says UTF-16 and schtasks prints it in the console's encoding, in which an
	// author's name need not be valid UTF-8. What is read here is the same in all.
	d := xml.NewDecoder(bytes.NewReader(bytes.ToValidUTF8(definition, []byte("?"))))
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if err := d.Decode(&task); err != nil {
		return false, fmt.Errorf("read the definition of the update task: %w", err)
	}
	if task.Settings.Enabled == "" {
		return true, nil // the default
	}
	return strconv.ParseBool(strings.TrimSpace(task.Settings.Enabled))
}

// missingFile reports name as missing if there is no file at path, and an error if
// that cannot be told.
func missingFile(name, path string) (*StarterError, error) {
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &StarterError{State: StarterMissing, Name: name}, nil
	}
	return nil, err
}
