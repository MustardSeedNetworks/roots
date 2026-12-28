// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/internal/flush"
	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// The install table: how the running binary was installed decides how a
// release is applied and how the service restarts. The operator never
// chooses it, and an install that matches no row is refused.

// ErrUnsupportedInstall reports a binary that no install method owns, such as
// one run from a build tree.
var ErrUnsupportedInstall = errors.New("this binary was not installed by a release package")

// maxMemberBytes bounds each file unpacked from a release zip, like the limit
// pkg/release puts on a download, so an archive cannot fill the disk.
const maxMemberBytes = 1 << 30

// maxOldBinaries bounds the replaced executables that can still be running.
const maxOldBinaries = 8

// darwinStopTimeout bounds how long launchd may take to end the daemon. It
// kills one that ignores SIGTERM after ExitTimeOut: 5 seconds unless the plist
// sets it, and 60 at most (measured on macOS 26).
const (
	darwinStopTimeout = time.Minute
	darwinStopPoll    = 250 * time.Millisecond
)

// Runner executes an external command and returns its combined output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs commands with os/exec.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// Method applies a verified release artifact for one install type.
type Method interface {
	// Name identifies the install type in messages and events.
	Name() string
	// Asset is the release asset this install type takes for version
	// (without the leading v) on goarch.
	Asset(version, goarch string) (string, error)
	// Apply installs the artifact at path. It checks no signature, and with rpm not even the
	// system does, so only a verified file may be passed, from a folder that only root can
	// change. That goes for whatever a product installs along with it ([CLI.Extend]) too.
	Apply(ctx context.Context, path string) error
	// Reapply reinstalls the previous version's artifact at path, for which the same goes.
	Reapply(ctx context.Context, path string) error
	// Stop stops the service; Start starts it, unless it runs already.
	Stop(ctx context.Context) error
	Start(ctx context.Context) error
	// Down reports whether the service was stopped on purpose, or was never
	// started. One that has failed is not down. The error is [ErrServiceDisabled]
	// if it could not be started again.
	Down(ctx context.Context) (bool, error)
	// Restarts is the number of times the service manager has restarted the
	// service on its own. A change during the health check means the new
	// version crashed.
	Restarts(ctx context.Context) (int, error)
}

// ErrServiceDisabled reports a service that the operator has kept from starting. An
// update starts the service, to see that the new release runs.
var ErrServiceDisabled = errors.New("the service is disabled, so an update could not start it")

// ErrServiceStopped reports a scheduled automatic run that changed nothing, because
// somebody has stopped or disabled the service.
var ErrServiceStopped = errors.New("the service is stopped or disabled, and only an update on request starts it")

// disabledError is [ErrServiceDisabled] with the way to enable the service.
func disabledError(service, enable string) error {
	return says(fmt.Errorf("%w; enable %s with `%s`, and try again", ErrServiceDisabled, service, enable),
		textDisabled, apierr.Values{"service": service, "enable": enable})
}

// Detect returns the install method that owns exe on goos. running is the release of
// exe: a Windows package's update notes it, to bring exe back if it is cut off.
func Detect(ctx context.Context, run Runner, p Product, goos, exe, running string) (Method, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	switch goos {
	case "linux":
		if _, err := run(ctx, "dpkg", "-S", exe); err == nil {
			return debMethod{systemd{run: run, unit: p.Name}}, nil
		}
		if _, err := run(ctx, "rpm", "-qf", exe); err == nil {
			return rpmMethod{systemd: systemd{run: run, unit: p.Name}, exe: exe}, nil
		}
		return nil, fmt.Errorf("%w: neither dpkg nor rpm owns %s", ErrUnsupportedInstall, exe)
	case "darwin":
		if exe != p.DarwinBinary {
			return nil, fmt.Errorf("%w: the macOS install runs %s, not %s", ErrUnsupportedInstall, p.DarwinBinary, exe)
		}
		return darwinMethod{
			run: run, name: p.Name, exe: exe, target: "system/" + p.LaunchdLabel,
			plist: daemonFile(p.LaunchdLabel), log: p.ServiceLog,
		}, nil
	case "windows":
		zipped := windowsMethod{name: p.Name, exe: exe, service: newServiceController(p.WindowsService)}
		packaged, err := installerFor(p.WindowsPackage, exe)
		if err != nil || packaged == nil {
			return zipped, err
		}
		return msiMethod{windowsMethod: zipped, run: run, installer: packaged, running: running}, nil
	default:
		return nil, fmt.Errorf("%w: no install method for %s", ErrUnsupportedInstall, goos)
	}
}

// systemd is the service half of the .deb and .rpm installs.
type systemd struct {
	run  Runner
	unit string
	// readlink is os.Readlink, for tests.
	readlink func(name string) (string, error)
}

func (s systemd) Stop(ctx context.Context) error {
	_, err := s.run(ctx, "systemctl", "stop", s.unit)
	return err
}

// Start leaves a service that runs alone. The updater stops it before a package
// goes on, so one that runs afterwards was started by the package's own script,
// and a restart would cut off whoever has just come back to it. It is restarted
// only if it cannot be what is installed: its unit has changed since systemd read
// it, or its program is no longer on the disk.
//
// It clears the unit's start-rate counter first: a unit may allow only a few
// starts a minute, so that a refused start cannot respin forever, and an update
// that rolls back starts it several times on purpose. A crash loop is still
// caught by the restart count.
func (s systemd) Start(ctx context.Context) error {
	if _, err := s.run(ctx, "systemctl", "reset-failed", s.unit); err != nil {
		return err
	}
	if _, err := s.run(ctx, "systemctl", "start", s.unit); err != nil {
		return err
	}
	out, err := s.run(ctx, "systemctl", "show", "--property=NeedDaemonReload,MainPID", s.unit)
	if err != nil {
		return err
	}
	shown := "\n" + string(out) + "\n"
	reload := strings.Contains(shown, "\nNeedDaemonReload=yes\n")
	if reload {
		if _, err = s.run(ctx, "systemctl", "daemon-reload"); err != nil {
			return err
		}
	}
	if _, pid, _ := strings.Cut(shown, "\nMainPID="); !reload && !s.replaced(strings.Fields(pid + " 0")[0]) {
		return nil
	}
	_, err = s.run(ctx, "systemctl", "restart", s.unit)
	return err
}

func (s systemd) Down(ctx context.Context) (bool, error) {
	shown, err := systemdState(ctx, s.run, "systemctl", s.unit)
	if err != nil {
		return false, err
	}
	switch state := shown["LoadState"]; state {
	case "loaded":
		return shown["ActiveState"] == "inactive", nil
	case "masked":
		return false, disabledError(s.unit, "sudo systemctl unmask "+s.unit)
	default:
		return false, fmt.Errorf("systemd does not have the unit %s loaded; its state is %q", s.unit, state)
	}
}

// systemdState asks for a unit's LoadState and ActiveState.
func systemdState(ctx context.Context, run Runner, systemctl, unit string) (map[string]string, error) {
	out, err := run(ctx, systemctl, "show", "--property=LoadState,ActiveState", unit)
	if err != nil {
		return nil, err
	}
	shown := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		shown[name] = value
	}
	return shown, nil
}

// replaced reports whether the program that process pid runs was replaced on the
// disk. A process that is gone is for the health check to notice.
func (s systemd) replaced(pid string) bool {
	readlink := s.readlink
	if readlink == nil {
		readlink = os.Readlink
	}
	program, err := readlink("/proc/" + pid + "/exe")
	return err == nil && strings.HasSuffix(program, " (deleted)")
}

func (s systemd) Restarts(ctx context.Context) (int, error) {
	out, err := s.run(ctx, "systemctl", "show", "--property=NRestarts", "--value", s.unit)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

type debMethod struct{ systemd }

func (debMethod) Name() string { return "deb" }

func (m debMethod) Asset(version, goarch string) (string, error) {
	return m.unit + "_" + version + "_" + goarch + ".deb", nil
}

// Apply runs dpkg with debconf's noninteractive frontend: an unattended
// update must never stop at a package question.
func (m debMethod) Apply(ctx context.Context, path string) error {
	_, err := m.run(ctx, "env", "DEBIAN_FRONTEND=noninteractive", "dpkg", "-i", path)
	return err
}

// Reapply is the same dpkg -i: dpkg installs an older version over a newer
// one, with a warning.
func (m debMethod) Reapply(ctx context.Context, path string) error {
	return m.Apply(ctx, path)
}

type rpmMethod struct {
	systemd

	exe string // the installed program
}

func (rpmMethod) Name() string { return "rpm" }

func (m rpmMethod) Asset(version, goarch string) (string, error) {
	arch, ok := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[goarch]
	if !ok {
		return "", fmt.Errorf("%w: no rpm is published for %s", ErrUnsupportedInstall, goarch)
	}
	return m.unit + "-" + version + "-1." + arch + ".rpm", nil
}

// upgrade has rpm install the package at path. The updater has verified it with the
// release's own signature, and it has been in a folder since then that only root can change.
// The package has no signature of rpm's own kind. A system can be set to ask for one, so
// this one run is told that the checksums in the package are enough. The system's own
// setting stays as it is. Nothing that is not verified may be installed with this.
func (m rpmMethod) upgrade(ctx context.Context, path string, more ...string) error {
	args := append([]string{"-U", "--replacepkgs"}, more...)
	_, err := m.run(ctx, "rpm", append(args, "--define", "_pkgverify_level digest", path)...)
	return err
}

// Apply replaces the same version too: settling an update that was cut short
// installs a package again that rpm may already have on record.
func (m rpmMethod) Apply(ctx context.Context, path string) error {
	return m.upgrade(ctx, path)
}

func (m rpmMethod) Reapply(ctx context.Context, path string) error {
	return m.upgrade(ctx, path, "--oldpackage")
}

// darwinMethod installs the release's signed macOS package, the same install
// an operator runs by hand. The package carries more than the binary (the
// launchd plist, helpers, the trust step), and its own scripts stop the daemon
// before the payload and bootstrap it after, so a binary swap would leave the
// rest stale.
type darwinMethod struct {
	run    Runner
	name   string
	exe    string
	target string
	plist  string
	log    string
	// root is where the files of the package are, for tests.
	root string
}

func (darwinMethod) Name() string { return "macos" }

func (m darwinMethod) Asset(version, goarch string) (string, error) {
	return m.name + "-" + version + "-darwin-" + goarch + ".pkg", nil
}

func (m darwinMethod) Apply(ctx context.Context, path string) error {
	_, err := m.run(ctx, "installer", "-pkg", path, "-target", "/")
	return err
}

// Reapply installs the previous package over the newer one; component
// packages carry no downgrade guard.
func (m darwinMethod) Reapply(ctx context.Context, path string) error {
	return m.Apply(ctx, path)
}

// Stop takes the daemon out of launchd and waits until it is gone. A signal
// would not do: launchd starts a daemon that fails again and again, so one that
// is down now can be back while its files and state are being replaced.
func (m darwinMethod) Stop(ctx context.Context) error {
	_, bootoutErr := m.run(ctx, "launchctl", "bootout", m.target)
	if err := m.waitWhile(ctx, func(loaded, _ bool) bool { return loaded }); err != nil {
		return errors.Join(err, bootoutErr)
	}
	return nil
}

// waitWhile returns once launchd's answer is no longer one to wait for.
func (m darwinMethod) waitWhile(ctx context.Context, wait func(loaded, ending bool) bool) error {
	deadline := time.Now().Add(darwinStopTimeout)
	for {
		loaded, ending, err := m.state(ctx)
		if err != nil || !wait(loaded, ending) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("launchd still runs %s after %s; if the service is down later, load it with"+
				" `launchctl bootstrap system %s`", m.target, darwinStopTimeout, m.plist)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(darwinStopPoll):
		}
	}
}

// state reports whether launchd knows the daemon, and whether it has told it to end.
// Then it takes no order to start it, though kickstart says that it does, and one that
// is being unloaded is gone once it has ended.
func (m darwinMethod) state(ctx context.Context) (loaded, ending bool, err error) {
	out, err := m.run(ctx, "launchctl", "print", m.target)
	if err != nil && strings.Contains(string(out), "Could not find service") {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	for line := range strings.Lines(string(out)) {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "state = "); ok {
			// The first is the daemon's own: SIGTERMed or SIGKILLed.
			return true, strings.HasPrefix(value, "SIG"), nil
		}
	}
	return true, false, nil
}

func (m darwinMethod) Down(ctx context.Context) (bool, error) {
	out, err := m.run(ctx, "launchctl", "print-disabled", "system")
	if err != nil {
		return false, err
	}
	label := strconv.Quote(strings.TrimPrefix(m.target, "system/"))
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if line == label+" => disabled" || line == label+" => true" { // as older systems say it
			return false, disabledError(m.name, "sudo launchctl enable "+m.target)
		}
	}
	loaded, _, err := m.state(ctx)
	return err == nil && !loaded, err
}

// Start gives launchd the daemon back after Stop, unless the package that was
// installed in between has done so.
func (m darwinMethod) Start(ctx context.Context) error {
	if err := m.load(ctx); err != nil {
		return err
	}
	_, err := m.run(ctx, "launchctl", "kickstart", m.target)
	return err
}

// load gives launchd the daemon, which starts it, unless launchd has it and does not
// let go of it.
func (m darwinMethod) load(ctx context.Context) error {
	if err := m.waitWhile(ctx, func(_, ending bool) bool { return ending }); err != nil {
		return err
	}
	loaded, _, err := m.state(ctx)
	if err != nil || loaded {
		return err
	}
	_, err = m.run(ctx, "launchctl", "bootstrap", "system", m.plist)
	return err
}

// Restarts reads launchd's "runs" counter. A bootstrap or kickstart counts as
// a run, so the health check compares it after the start, never across one.
func (m darwinMethod) Restarts(ctx context.Context) (int, error) {
	out, err := m.run(ctx, "launchctl", "print", m.target)
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "runs = "); ok {
			return strconv.Atoi(value)
		}
	}
	return 0, errors.New("launchctl print reported no run count for " + m.target)
}

// serviceController stops and starts the Windows service around the swap.
// The service is optional, and a bare zip install has none.
type serviceController interface {
	Installed() bool
	Stop(ctx context.Context) error
	Start(ctx context.Context) error
	Down() (bool, error)
	HeldOff() (bool, error)
	Release(ctx context.Context) error
	StopForGood(ctx context.Context) error
	Tidy() error
	// Say gives the service a place for a line about what its stop waits for.
	Say(func(string)) (before func(string))
	// Environment is what the service had at the first Stop.
	Environment() []string
	// Resume says that an earlier process stopped the service, so there has to
	// be one, and gives the environment it had saved, if any.
	Resume(environment []string)
}

// windowsMethod is the release zip. A running executable can be renamed but
// not overwritten, so the old one is moved aside first. Every other file the
// zip ships is written beside it, so the install is the new release's
// throughout. When the product's service is installed it is stopped
// before the swap and started after it; without one there is nothing to
// restart.
type windowsMethod struct {
	name    string
	exe     string
	service serviceController
}

func (windowsMethod) Name() string { return "windows" }

// program is the installed one, also for a run that is not it.
func (m windowsMethod) program() string { return m.exe }

func (m windowsMethod) Asset(version, goarch string) (string, error) {
	return m.name + "-" + version + "-windows-" + goarch + ".zip", nil
}

func (m windowsMethod) Apply(_ context.Context, path string) error {
	binary := m.name + ".exe"
	if err := replaceBinary(m.exe, func(w io.Writer) error { return extractZip(path, binary, w) }); err != nil {
		return err
	}
	return extractSideFiles(path, filepath.Dir(m.exe), binary)
}

func (m windowsMethod) Reapply(ctx context.Context, path string) error {
	return m.Apply(ctx, path)
}

// HasService reports whether the install has a service to restart, which is
// what decides that the update is verified through the daemon's API.
func (m windowsMethod) HasService() bool { return m.service != nil && m.service.Installed() }

func (m windowsMethod) Stop(ctx context.Context) error {
	if m.service == nil {
		return nil
	}
	return m.service.Stop(ctx)
}

func (m windowsMethod) Start(ctx context.Context) error {
	if m.service == nil {
		return nil
	}
	return m.service.Start(ctx)
}

func (m windowsMethod) Down(context.Context) (bool, error) {
	if m.service == nil {
		return false, nil
	}
	return m.service.Down()
}

// holder is a [Method] whose Stop can disable the service, so that the service manager
// does not start it during the update. Start undoes that.
type holder interface {
	heldOff() (bool, error)
	release(ctx context.Context) error
	// stopForGood is Stop for a service that then stays stopped as it is.
	stopForGood(ctx context.Context) error
	// tidy forgets the disabling if somebody has set the start type since.
	tidy() error
	// say sets who hears what a stop waits for, and returns who did.
	say(func(string)) (before func(string))
}

func (m windowsMethod) heldOff() (bool, error) {
	if m.service == nil {
		return false, nil
	}
	return m.service.HeldOff()
}

func (m windowsMethod) release(ctx context.Context) error {
	if m.service == nil {
		return nil
	}
	return m.service.Release(ctx)
}

func (m windowsMethod) stopForGood(ctx context.Context) error {
	if m.service == nil {
		return nil
	}
	return m.service.StopForGood(ctx)
}

func (m windowsMethod) tidy() error {
	if m.service == nil {
		return nil
	}
	return m.service.Tidy()
}

func (m windowsMethod) say(say func(string)) (before func(string)) {
	if m.service == nil {
		return nil
	}
	return m.service.Say(say)
}

// serviceKeeper is a [Method] that puts back what a package drops from the
// service. A run that was cut short takes that with it, so the next one hands it
// over.
type serviceKeeper interface {
	ServiceEnvironment() []string
	ResumeService(environment []string)
}

func (m windowsMethod) ServiceEnvironment() []string {
	if m.service == nil {
		return nil
	}
	return m.service.Environment()
}

func (m windowsMethod) ResumeService(environment []string) {
	if m.service != nil {
		m.service.Resume(environment)
	}
}

// Restarts is zero: the Windows service manager keeps no restart counter, so a
// crashing new version is caught by the health check instead.
func (windowsMethod) Restarts(context.Context) (int, error) { return 0, nil }

// systemMethod is who answers what only some methods can tell or do. A product's own Method
// around the system's ([CLI.Extend]) has the steps of a Method and none of these, and the
// lack of an answer looks like an answer: that no other program is installing, that there is
// no log, that there is nothing to put back. All of them are about the program's package and
// its service, never about what a product adds.
func (u *Updater) systemMethod() Method {
	if u.system != nil {
		return u.system
	}
	return u.Method
}

// HasService reports whether method has an installed service that the update
// restarts.
func HasService(method Method) bool {
	m, ok := method.(interface{ HasService() bool })
	return ok && m.HasService()
}

// replaceBinary writes the new executable beside exe and renames it into
// place, so exe is never half-written. Only the Windows install uses it, where
// a file's access comes from its directory and not from the mode.
func replaceBinary(exe string, write func(io.Writer) error) error {
	next := exe + ".new"
	f, err := os.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err = write(f); err == nil {
		err = flush.File(f)
	}
	if err != nil {
		return errors.Join(err, f.Close(), os.Remove(next))
	}
	if err = f.Close(); err != nil {
		return errors.Join(err, os.Remove(next))
	}
	old, err := moveAside(exe)
	if err != nil {
		return errors.Join(err, os.Remove(next))
	}
	if err = rename(next, exe); err != nil {
		return errors.Join(err, rename(old, exe))
	}
	return nil
}

// moveAside renames exe to a free exe.old name and returns that name. Windows
// will not overwrite or delete a running executable but does let it be renamed.
// The verb is usually exe itself, so when an attempt replaces exe twice, to
// undo a failed update, the first .old is still running and keeps its name.
// Leftovers nothing runs any more are removed.
func moveAside(exe string) (string, error) {
	old, err := freeOldBinary(exe)
	if err != nil {
		return "", err
	}
	return old, rename(exe, old)
}

func freeOldBinary(exe string) (string, error) {
	removeOldBinaries(exe)
	for _, old := range oldBinaries(exe) {
		if !exists(old) {
			return old, nil
		}
	}
	return "", fmt.Errorf("move %s aside: %d replaced executables are still in use", exe, maxOldBinaries)
}

// removeOldBinaries removes what moveAside left of exe, but for what still
// runs and what an unfinished update may need back ([programRecord]). The verb does
// it on every run, since the last one of an update runs the executable that it
// moved aside.
func removeOldBinaries(exe string) {
	for _, old := range oldBinaries(exe) {
		if old != keptProgram(exe) || !exists(programRecordPath(exe)) {
			_ = os.Remove(old)
		}
	}
}

func oldBinaries(exe string) []string {
	names := []string{exe + ".old"}
	for n := 1; n < maxOldBinaries; n++ {
		names = append(names, exe+".old"+strconv.Itoa(n))
	}
	return names
}

func extractZip(archive, member string, w io.Writer) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != member {
			continue
		}
		return copyMember(w, f, maxMemberBytes)
	}
	return fmt.Errorf("%s holds no %s", filepath.Base(archive), member)
}

// copyMember unpacks member to w and fails once it passes limit bytes.
func copyMember(w io.Writer, member *zip.File, limit int64) error {
	body, err := member.Open()
	if err != nil {
		return err
	}
	n, err := io.Copy(w, io.LimitReader(body, limit+1))
	if err == nil && n > limit {
		err = fmt.Errorf("%s unpacks to more than %d bytes", member.Name, limit)
	}
	return errors.Join(err, body.Close())
}

// extractSideFiles writes every file in archive but binary under dir, each
// complete before it takes its name. Files the archive does not hold are left.
func extractSideFiles(archive, dir, binary string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, member := range zr.File {
		if member.Name == binary || member.FileInfo().IsDir() {
			continue
		}
		if err = extractMember(root, member); err != nil {
			return fmt.Errorf("install %s: %w", member.Name, err)
		}
	}
	return nil
}

func extractMember(root *os.Root, member *zip.File) error {
	name := filepath.FromSlash(member.Name)
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	next := name + ".new"
	file, err := root.OpenFile(next, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if err = copyMember(file, member, maxMemberBytes); err == nil {
		err = flush.File(file)
	}
	if err = errors.Join(err, file.Close()); err == nil {
		err = patiently(func() error { return root.Rename(next, name) })
	}
	if err != nil {
		return errors.Join(err, root.Remove(next))
	}
	return nil
}

// daemonFile is where launchd finds the daemon with that label.
func daemonFile(label string) string { return "/Library/LaunchDaemons/" + label + ".plist" }
