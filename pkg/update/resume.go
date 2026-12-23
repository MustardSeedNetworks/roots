// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/atomicfile"
	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// An update can lose power after it stopped the service. What is then on the
// host may not start: a release that fails, or the state of two versions. The
// staging directory holds both verified releases and the state copy, so the
// attempt is marked there before the new release goes on, and the next run of
// the verb, for whatever reason it was started, settles it first and without
// the network. A new release that came up is kept. Anything else is undone.

const (
	attemptName = "attempt.json"
	// restoredName says that the undoing got as far as putting the previous
	// release back on its whole state.
	restoredName = "restored.json"
	// serviceName holds the service's environment, which can hold secrets: the
	// directory it is in is private to administrators.
	serviceName = "service.json"
)

// attempt is the update a staging directory belongs to.
type attempt struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// serviceSettings is what a package that registers the service again drops.
type serviceSettings struct {
	Environment []string `json:"environment"`
}

// saveService keeps the stopped service's environment in dir until the attempt
// has ended.
func (u *Updater) saveService(dir string) error {
	keeper, ok := u.Method.(serviceKeeper)
	if !ok {
		return nil
	}
	environment := keeper.ServiceEnvironment()
	if len(environment) == 0 {
		return nil
	}
	encoded, err := json.Marshal(serviceSettings{Environment: environment})
	if err != nil {
		return err
	}
	if err = atomicfile.WriteFile(filepath.Join(dir, serviceName), encoded, 0o600); err != nil {
		return fmt.Errorf("save the service's environment: %w", err)
	}
	u.step()
	return nil
}

// resumeService tells the method that a run that was cut short had stopped the
// service, and what that run saved in dir.
func (u *Updater) resumeService(dir string) error {
	keeper, ok := u.Method.(serviceKeeper)
	if !ok {
		return nil
	}
	var saved serviceSettings
	if err := readPrivate(dir, serviceName, u.DataDirTrust, &saved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the service's saved environment: %w", err)
	}
	keeper.ResumeService(saved.Environment)
	return u.saveService(dir)
}

// closeAttempt ends the attempt in work: without its mark a later run can no
// longer undo it. The service has its environment again by now, and the copy
// goes first, so that no cut leaves it behind.
func closeAttempt(work string) error {
	return errors.Join(os.RemoveAll(filepath.Join(work, serviceName)), os.Remove(filepath.Join(work, attemptName)))
}

// errUpdateCutShort is the failure of an update whose own went with the run
// that was cut short.
var errUpdateCutShort = errors.New("it was cut short before the new release was healthy")

func syncDirs(paths ...string) error {
	for _, path := range paths {
		root, err := os.OpenRoot(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err == nil {
			err = errors.Join(syncDir(root, "."), root.Close())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (u *Updater) stagingPrefix() string { return "." + u.Product.Name + "-update-" }

// markAttempt records a in work. From here until the mark is removed, a later
// run settles the update.
func (u *Updater) markAttempt(work string, a attempt) error {
	// The files under work are on the disk; make sure their names are.
	if err := syncDirs(work, filepath.Join(work, a.From), filepath.Join(work, a.To), filepath.Dir(work)); err != nil {
		return err
	}
	encoded, err := json.Marshal(a)
	if err != nil {
		return err
	}
	if err = atomicfile.WriteFile(filepath.Join(work, attemptName), encoded, 0o600); err != nil {
		return err
	}
	u.step()
	return u.saveUnsettled(a.From, a.To)
}

// saveUnsettled tells the daemon, which cannot see the staging directory, that
// an attempt is under way. The attempt's outcome replaces it.
func (u *Updater) saveUnsettled(from, to string) error {
	if err := SaveStatus(u.DataDir, Status{
		At: time.Now().UTC(), Outcome: OutcomeUnsettled, From: from, To: to,
	}); err != nil {
		return err
	}
	u.step()
	return nil
}

// cutShortUpdate finds a marked attempt beside the data directory. Only a
// directory that is the verb's own counts: anyone may be able to create one
// there.
func (u *Updater) cutShortUpdate() (work string, a attempt, found bool) {
	parent := filepath.Dir(u.DataDir)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", attempt{}, false
	}
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), u.stagingPrefix()) {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if readPrivate(dir, attemptName, u.DataDirTrust, &a) == nil {
			return dir, a, true
		}
	}
	return "", attempt{}, false
}

// Unfinished reports an update or a rollback that was cut short. A product that
// decides itself whether its scheduled run has anything to do ([Due]) asks this
// first: such a run has, whatever the mode is and with no request waiting.
func Unfinished(product Product, dataDir string, trust securedir.Options) bool {
	return (&Updater{Product: product, DataDir: dataDir, DataDirTrust: trust}).unfinished()
}

// unfinished reports an update or a rollback that was cut short.
func (u *Updater) unfinished() bool {
	_, _, found := u.cutShortUpdate()
	return found || u.revertCutShort()
}

// comesUp reports whether version is running healthy, starting the service if
// it is not up yet.
func (u *Updater) comesUp(ctx context.Context, log *slog.Logger, version string) bool {
	err := u.Health(ctx, version)
	if err != nil {
		err = u.startHealthy(ctx, version)
	}
	if err != nil {
		log.WarnContext(ctx, "the installed release does not come up", "event", "update.not_healthy",
			"version", version, "error", err)
	}
	return err == nil
}

// reinstall puts the package of a release that is up on again, on the state it
// has. The package manager may have been cut off too: a release can run while
// dpkg has it on record as half installed, and refuses everything else.
func (u *Updater) reinstall(
	ctx context.Context, work, version string, apply func(context.Context, string) error,
) error {
	artifact, err := u.verifyKept(filepath.Join(work, version), version)
	if err != nil {
		return err
	}
	if err = u.Method.Stop(ctx); err != nil {
		return fmt.Errorf("stop the service: %w", err)
	}
	if err = u.install(ctx, apply, artifact, version); err != nil {
		return fmt.Errorf("repair the installation of %s: %w", version, err)
	}
	return nil
}

// resume settles the attempt in work. It runs under the run lock.
func (u *Updater) resume(ctx context.Context, log *slog.Logger, work string, a attempt) (string, error) {
	log = log.With("from", a.From, "to", a.To, "method", u.Method.Name())
	log.WarnContext(ctx, "an update was cut short; settling it", "event", "update.resumed")
	ctx = context.WithoutCancel(ctx)

	if err := u.resumeService(work); err != nil {
		return "", err
	}

	// Until the undoing begins the state is whole, and so it is again once the
	// previous release goes back on. In between it may be of two versions.
	untouched := !exists(filepath.Join(work, stateName+begunSuffix))
	restored := exists(filepath.Join(work, restoredName))
	switch running := strings.TrimPrefix(u.Running, "v"); {
	case running == a.To && untouched && u.comesUp(ctx, log, a.To):
		if err := u.reinstall(ctx, work, a.To, u.Method.Apply); err != nil {
			return "", err
		}
		return a.To, u.installed(ctx, log, work, a)
	case running == a.From && (untouched || restored) && u.comesUp(ctx, log, a.From):
		// The service has been saving since: the state copy is the older one.
		if err := u.reinstall(ctx, work, a.From, u.Method.Reapply); err != nil {
			return "", err
		}
		if err := flushInstalled(u.DataDir); err != nil {
			return "", err
		}
		return "", errors.Join(
			fmt.Errorf("%w: the update to %s was cut short, and %s is still running", ErrRolledBack, a.To, a.From),
			closeAttempt(work), os.RemoveAll(work))
	}
	previous, err := u.verifyKept(filepath.Join(work, a.From), a.From)
	if err != nil {
		return "", fmt.Errorf("the update to %s was cut short and cannot be undone: %w", a.To, err)
	}
	return "", u.undoFailed(ctx, log, work, previous, a, errUpdateCutShort)
}
