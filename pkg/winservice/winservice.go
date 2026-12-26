// SPDX-License-Identifier: BUSL-1.1

// Package winservice hosts a daemon as a Windows service: it registers the
// service with the service control manager (SCM), starts, stops, queries and
// removes it, and runs the SCM control loop that turns a stop or shutdown
// request into a cancelled context.
//
// The product supplies everything product-specific (names, the arguments the
// SCM runs the binary with, the install directory, the account) in a
// [Service], and owns all command-line parsing and operator-facing text. This
// package prints nothing.
//
// A service runs whatever binary its registration names, under its account
// (LocalSystem unless the product picks another), so [Service.Install]
// refuses a binary that is not inside [Service.InstallDir]: registering one an
// unprivileged user can replace would hand that user the service's account.
//
// Off Windows every method returns [ErrUnsupported], so a product can call the
// package from code shared across platforms.
package winservice

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/keptsettings"
)

var (
	// ErrUnsupported means the platform has no Windows service manager.
	ErrUnsupported = errors.New("winservice: Windows services are not supported on this platform")
	// ErrNotInstalled means no service with the configured name is registered.
	ErrNotInstalled = errors.New("winservice: service is not installed")
	// ErrNotService means [Service.Run] was called from a console rather than
	// by the service control manager.
	ErrNotService = errors.New("winservice: not started by the service control manager")
	// ErrOutsideInstallDir means the running binary is not inside
	// [Service.InstallDir], so [Service.Install] refused to register it.
	ErrOutsideInstallDir = errors.New("winservice: binary is outside the install directory")
)

// StateTimeout bounds how long Start, Stop and Uninstall wait for the SCM to
// report the requested state, and how long the control loop gives the run
// function to return once its context is cancelled.
const StateTimeout = 30 * time.Second

// StartType is when the SCM starts the service.
type StartType int

const (
	// StartAutomatic starts the service at boot, delayed until the other
	// automatic services have started.
	StartAutomatic StartType = iota
	// StartManual starts the service only when asked.
	StartManual
)

// needsOperator marks the end of a service that starting it again cannot change.
type needsOperator struct{ error }

func (e needsOperator) Unwrap() error { return e.error }

// NeedsOperator marks err as one that comes back at every start until somebody
// does something, such as data of a later version or a folder that others can
// write to. A service that ends with it in [Service.Run] stays stopped, whatever
// its [Recovery], and the reason is in the event log once. Leave out what can pass
// by itself, such as a locked database, a port in use or a disk that is not there
// yet. It is what exit status 78 with RestartPreventExitStatus is under systemd.
func NeedsOperator(err error) error {
	if err == nil {
		return nil
	}
	return needsOperator{err}
}

// Recovery is what the SCM does when the service fails: its process dies, or
// it stops with a failure exit code. The zero value configures no recovery.
type Recovery struct {
	// RestartDelay is how long the SCM waits before each restart. Zero means
	// no restarts.
	RestartDelay time.Duration
	// MaxRestarts is how many failures within ResetPeriod are restarted
	// before the service is left stopped. Zero restarts every failure.
	MaxRestarts int
	// ResetPeriod is how long without a failure before the SCM forgets the
	// earlier ones.
	ResetPeriod time.Duration
}

// Service describes one Windows service. The zero value is not usable: Name
// and InstallDir are required.
type Service struct {
	// Name is the service's key in the SCM and its event log source.
	Name        string
	DisplayName string
	Description string
	// Args follow the executable on the command line the SCM runs; they are
	// how the binary knows to call [Service.Run].
	Args []string
	// InstallDir is the absolute directory the binary must be inside, for
	// example %ProgramFiles%\<product>.
	InstallDir string
	// Account is the account the service runs as, such as a virtual account
	// `NT SERVICE\<Name>`. Empty means LocalSystem.
	Account   string
	StartType StartType
	Recovery  Recovery
	// Environment is the service's own environment, KEY=value entries the SCM
	// adds to the process at start. It is stored under HKLM, which every
	// local user can read, so it must hold no secrets.
	Environment []string
}

func (s Service) validate() error {
	switch {
	case s.Name == "" || strings.ContainsAny(s.Name, `/\`):
		return fmt.Errorf("winservice: invalid service name %q", s.Name)
	case !filepath.IsAbs(s.InstallDir):
		return fmt.Errorf("winservice: install directory %q must be an absolute path", s.InstallDir)
	case s.StartType != StartAutomatic && s.StartType != StartManual:
		return fmt.Errorf("winservice: unknown start type %d", s.StartType)
	case s.Recovery.RestartDelay < 0 || s.Recovery.MaxRestarts < 0 || s.Recovery.ResetPeriod < 0:
		return errors.New("winservice: recovery settings must not be negative")
	}
	for _, kv := range s.Environment {
		if key, _, ok := strings.Cut(kv, "="); !ok || key == "" {
			return fmt.Errorf("winservice: environment entry %q is not KEY=value", kv)
		}
	}
	return nil
}

// InstalledEnvironment returns the environment that the service called name was
// given for itself, by [Service.Install] or by an administrator, as KEY=value
// entries. Windows passes it to the service's process alone, so another program
// that works on the service's files, such as its update, has to ask for it.
//
// While an update is being undone, the service is without it for a moment or not
// registered at all. If that was cut short, it is the one the update keeps.
//
// Without such a service, or without an environment of its own, it is empty. An
// error means that there may be settings which could not be read; acting on the
// defaults then could reach the wrong files. Off Windows it is always empty.
func InstalledEnvironment(name string) ([]string, error) {
	env, err := installedEnvironment(name)
	if err != nil {
		return nil, fmt.Errorf("read the settings of the %s service, the value Environment in %s: %w. "+
			"Run the command in PowerShell as administrator. If it fails there too, "+
			"correct that value, a list of KEY=value lines (REG_MULTI_SZ), or remove it",
			name, `HKLM\`+servicesKey+name, err)
	}
	if len(env) == 0 {
		return keptsettings.Environment(name)
	}
	return env, nil
}

// servicesKey is where the SCM keeps its services, below HKEY_LOCAL_MACHINE.
const servicesKey = `SYSTEM\CurrentControlSet\Services\`

// Setting returns the value of key in env, or "" when it has none. Windows does
// not tell the case of a name apart.
func Setting(env []string, key string) string {
	for _, kv := range env {
		if name, value, ok := strings.Cut(kv, "="); ok && strings.EqualFold(name, key) {
			return value
		}
	}
	return ""
}

// within reports whether path is strictly inside root. filepath.Rel compares
// case-insensitively on Windows and, unlike a prefix test, rejects a sibling
// such as root + "evil".
func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != "." && !filepath.IsAbs(rel) &&
		rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// State is a service's state as the SCM reports it. The values are the
// Win32 SERVICE_* state codes.
type State uint32

const (
	Stopped         State = 1
	StartPending    State = 2
	StopPending     State = 3
	Running         State = 4
	ContinuePending State = 5
	PausePending    State = 6
	Paused          State = 7
)

func (s State) String() string {
	switch s {
	case Stopped:
		return "Stopped"
	case StartPending:
		return "Starting"
	case StopPending:
		return "Stopping"
	case Running:
		return "Running"
	case ContinuePending:
		return "Resuming"
	case PausePending:
		return "Pausing"
	case Paused:
		return "Paused"
	}
	return fmt.Sprintf("Unknown (%d)", uint32(s))
}
