// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// What was cut short is finished by putting the package of the release that stays on
// again, since the package manager may have been cut off too. If that package cannot be
// used any more, the package manager is asked whether it had finished. If it had, there is
// nothing to repair, and only the package step is left out: the service is stopped and
// started, the data are handled and every mark is written as if the package had gone on.

// alreadyOn is the path of a package that need not go on.
const alreadyOn = ""

// wholeTeller is a [Method] whose package manager can tell whether an installation was
// finished. Whole is nil only if it says that exactly version is installed and all of it
// is there. Everything else is an error, also an answer that is not understood.
type wholeTeller interface {
	Whole(ctx context.Context, version string) error
}

// noPackageError is an unfinished update or rollback that needs the package of version,
// which cannot be used, and why version does not count as installed completely.
type noPackageError struct {
	version      string
	kept, reason error
	// untold is an installation whose completeness nobody can tell.
	untold bool
}

func (e *noPackageError) Error() string {
	return fmt.Sprintf("%v, and %s is not known to be installed completely: %v", e.kept, e.version, e.reason)
}

// Unwrap gives only the reason on purpose: kept reaches the page through the texts.
func (e *noPackageError) Unwrap() error { return e.reason }

// errUntold is a kind of installation that has no record.
var errUntold = errors.New("this kind of installation keeps no record of what belongs to it")

// toPutOn is the kept package of version in dir, or alreadyOn if that one cannot be used
// and is not needed. The error is a [noPackageError], or [errPackagesBusy] if nobody can
// tell now.
func (u *Updater) toPutOn(ctx context.Context, dir, version string) (string, error) {
	artifact, unusable := u.verifyKept(dir, version)
	if unusable == nil {
		return artifact, nil
	}
	kept := notUsable(version, unusable)
	if err := u.whole(ctx, version); errors.Is(err, errPackagesBusy) {
		return "", err
	} else if err != nil {
		return "", &noPackageError{version: version, kept: kept, reason: err, untold: errors.Is(err, errUntold)}
	}
	u.notRepaired[version] = kept
	u.log().WarnContext(ctx, "the kept package cannot be used, and the installation is complete without it",
		"event", "update.checked_not_repaired", "version", version, "error", unusable)
	return alreadyOn, nil
}

// notUsable is why the kept package of version cannot be used. One that is there and does
// not verify may have been tampered with.
func notUsable(version string, err error) error {
	values := apierr.Values{"version": version}
	if errors.Is(err, fs.ErrNotExist) {
		return says(errors.New("the kept package of "+version+" is gone"), textKeptGone, values)
	}
	return says(fmt.Errorf("the kept package of %s is damaged or was changed (%w)", version, onlyText(err)), textKeptDamaged, values)
}

// onlyText is err without what it is: its code would be about a package that an update puts on.
func onlyText(err error) error { return errors.New(err.Error()) }

// whole is nil if version is installed completely, by the record of the package manager
// and by what the program says.
func (u *Updater) whole(ctx context.Context, version string) error {
	if busy := u.packagesHeld(ctx); busy != nil {
		return busy
	}
	teller, ok := u.systemMethod().(wholeTeller)
	if !ok {
		return errUntold
	}
	if err := teller.Whole(ctx, version); err != nil {
		if busy := u.packagesHeld(ctx); busy != nil {
			return busy // which can be why
		}
		return err
	}
	installed, err := u.installedVersion(ctx)
	if err != nil {
		return fmt.Errorf("the installed program does not say its version: %w", err)
	}
	if installed != version {
		return fmt.Errorf("the installed program is %s", installed)
	}
	return nil
}

// putOn is apply for what toPutOn has returned for version. Copying the data can have taken
// minutes since, so a release that is already on is asked for again. A package manager can
// also refuse a package before it changes anything. Then version may never have gone, and
// it runs on.
func (u *Updater) putOn(version string, apply func(context.Context, string) error) func(context.Context, string) error {
	return func(ctx context.Context, artifact string) error {
		u.notFollowed = nil // which was about the release before
		if artifact == alreadyOn {
			err := u.whole(ctx, version)
			if err == nil {
				u.doOwnPart(ctx, artifact, version)
			}
			return err
		}
		refused := apply(ctx, artifact)
		if refused == nil {
			return nil
		}
		if err := u.whole(ctx, version); err != nil {
			return refused // which is why version is not there
		}
		u.notRepaired[version] = says(fmt.Errorf("the package manager did not finish installing the kept package of %s (%w)", version, onlyText(refused)),
			textKeptRefused, apierr.Values{"version": version})
		u.log().WarnContext(ctx, "the kept package was not installed, and the installation is complete without it",
			"event", "update.checked_not_repaired", "version", version, "error", refused)
		u.doOwnPart(ctx, artifact, version)
		return nil
	}
}

// OwnPart is a [Method] around the system's ([CLI.Extend]) that puts more on than the package
// of the program. If only the package manager was asked about that package, neither Apply nor
// Reapply has got to the rest.
type OwnPart interface {
	// WithoutPackage does that rest for version, which is installed completely. path is the
	// kept package that was refused, which the Verifier has passed in this run, or empty if
	// it cannot be used. It can be called again after a cut. The error says what does not
	// belong to version afterwards. It is added to the outcome as what [CLI.Extend] returns
	// is, and changes nothing else. The service is stopped then, and this must not start it.
	WithoutPackage(ctx context.Context, path, version string) error
}

// doOwnPart has a product's own method do its part of a step that was left out.
func (u *Updater) doOwnPart(ctx context.Context, path, version string) {
	if u.system == nil {
		return
	}
	own, ok := u.Method.(OwnPart)
	if _, unwrapped := u.Method.(wholeTeller); !ok && unwrapped {
		return // there is nothing around it
	}
	if !ok {
		u.notFollowed = says(fmt.Errorf("nobody has looked whether what else belongs to %s is installed", version),
			textPartUnchecked, apierr.Values{"version": version})
		return
	}
	u.notFollowed = own.WithoutPackage(ctx, path, version)
}

// backText says what became of version, which an update or a rollback goes back to.
func (u *Updater) backText(version string) string {
	if u.notRepaired[version] == nil {
		return "was restored"
	}
	return "is still running"
}

// checkedText is what an outcome adds if the installation of version was not repaired.
func (u *Updater) checkedText(version string) string {
	if u.notRepaired[version] == nil {
		return ""
	}
	return " (its installation was checked and not repaired, because " + u.notRepaired[version].Error() + ")"
}

// saysChecked is outcome, whose message has checkedText already, with the codes for it.
func (u *Updater) saysChecked(version string, outcome error) error {
	why := u.notRepaired[version]
	if why == nil {
		return outcome
	}
	return &sayingError{error: outcome, also: why, texts: []apierr.Text{textOf(textNotRepaired, apierr.Values{"version": version})}}
}

// byHand is the way out for an administrator: which release to install. to is the newer one
// of the two that the update or the rollback was between.
func (e *noPackageError) byHand(to string) string {
	switch {
	case e.untold:
		return "Install a release later than " + to + " by hand; updates go on after that"
	case e.version == to:
		return "Install " + to + " again, or a later release, by hand; updates go on after that"
	default:
		return fmt.Sprintf("Install %s, or a release later than %s, by hand; updates go on after that", e.version, to)
	}
}

// saysWayOut is err, whose message has byHand already, with the code for it. The page says
// both releases, and only the later one if e.version would not do.
func (e *noPackageError) saysWayOut(err error, to string) error {
	values := apierr.Values{"later": to}
	if !e.untold {
		values["version"] = e.version
	}
	return says(err, textInstallByHand, values)
}

// notRolledBackYet is why the rollback to point stays open: err, which toPutOn returned.
func notRolledBackYet(point RollbackPoint, err error) error {
	missing, ok := errors.AsType[*noPackageError](err)
	if !ok {
		return unfinishedRollback(point, err)
	}
	return missing.saysWayOut(fmt.Errorf("the rollback to %s was cut short and cannot be finished: %w. %s",
		point.Version, missing, missing.byHand(point.ReplacedBy)), point.ReplacedBy)
}

// cannotUndo is an update to to that needs the package of the release from before it.
// mixed is data of two versions, on which neither release starts.
func (e *noPackageError) cannotUndo(to string, mixed bool) error {
	data := ". If " + e.version + " does not work with the data as they are, the data from before the update are put back then"
	if mixed {
		data = ". The data from before the update are put back then"
	}
	if e.untold {
		data = ""
	} else {
		data += ", and what was saved since is no longer in use; it is kept if a copy could be made"
	}
	err := e.saysWayOut(fmt.Errorf("the update to %s was cut short and cannot be undone: %w. %s%s", to, e, e.byHand(to), data), to)
	switch {
	case e.untold:
		return err
	case mixed:
		return says(err, textDataBack, nil)
	default:
		return says(err, textDataBackIf, apierr.Values{"version": e.version})
	}
}
