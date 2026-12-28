// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/MustardSeedNetworks/roots/pkg/fileformat"
	"github.com/MustardSeedNetworks/roots/pkg/instance"
	"github.com/MustardSeedNetworks/roots/pkg/release"
)

// ReleaseWorkflow is the workflow every fleet release is built and signed by.
const ReleaseWorkflow = ".github/workflows/release.yml"

// Product is one product's update policy: who signs its releases, and the
// names its packages, services and install paths use. Every fleet product
// publishes the same asset layout under its own Name, so the install table
// derives its asset names from it.
type Product struct {
	// Name is the asset prefix, the systemd unit and the binary name: "seed".
	Name string
	// Repository is the GitHub owner/name whose release workflow signs the
	// releases: "MustardSeedNetworks/seed".
	Repository string
	// LaunchdLabel is the macOS daemon's label: "com.seed".
	LaunchdLabel string
	// DarwinBinary is the binary the macOS package installs:
	// "/usr/local/seed/seed".
	DarwinBinary string
	// WindowsService is the Windows service name, when the product registers
	// one: "Seed". Empty means the Windows install has no service.
	WindowsService string
	// WindowsTask is the scheduled task the MSI registers for the update verb:
	// "Seed Update".
	WindowsTask string
	// WindowsPackage identifies the MSI the product ships. A binary the MSI
	// installed is updated with the release's MSI. The zero value means the
	// product ships only a zip.
	WindowsPackage WindowsPackage
	// KeepOnRollback names files and directories directly in the data
	// directory that a rollback leaves as they are now, such as a log or a
	// list that must not go back in time. The copy taken before an update
	// leaves them out, so no old version of them stays on disk. The release a
	// rollback restores must cope with a newer version of them. One that is a link,
	// such as to another disk, stays that link; nothing follows it. A copy that
	// [fileformat.SetAside] or [fileformat.KeepBeside] made of a named file stays as well.
	KeepOnRollback []string
	// ServiceLog is the file the service writes its log to on macOS, an absolute
	// path, so that a failed update can say what the new release wrote last. Where
	// the service leaves that to launchd it can be empty.
	ServiceLog string
}

// WindowsPackage is what the fleet windows-msi action was given for the
// product; both values are fixed for the life of the product.
type WindowsPackage struct {
	// UpgradeCode is upgrade-code, a GUID without braces.
	UpgradeCode string
	// InstallDir is install-dir-name, the folder under Program Files.
	InstallDir string
}

var productName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// keptName is one lowercase path element that names the same file on every
// platform: no separator, no trailing dot, no drive or stream colon. A leading dot
// is for a file such as the license.
var keptName = regexp.MustCompile(`^\.?[a-z0-9][a-z0-9_-]*(\.[a-z0-9_-]+)*$`)

// Validate reports a Product that would name the wrong files or service.
func (p Product) Validate() error {
	switch {
	case !productName.MatchString(p.Name):
		return fmt.Errorf("update: product name %q is not a lowercase identifier", p.Name)
	case p.Repository == "":
		return errors.New("update: product repository is empty")
	case (p.WindowsPackage.UpgradeCode == "") != (p.WindowsPackage.InstallDir == ""):
		return errors.New("update: a Windows package needs both its upgrade code and its install directory")
	case p.LaunchdLabel == "" || p.DarwinBinary == "":
		return errors.New("update: product macOS launchd label and binary are required")
	}
	return checkKept(p.KeepOnRollback)
}

// checkKept refuses a name that is not plainly one entry of the data
// directory, and the files the update itself manages there.
func checkKept(names []string) error {
	for _, name := range names {
		if !keptName.MatchString(name) {
			return fmt.Errorf("update: %q cannot be kept on rollback: it is not a plain lowercase name", name)
		}
		if name == RunLockName || name == instance.LockFileName || name == SettingsName || isOwnFile(name) {
			return fmt.Errorf("update: %q cannot be kept on rollback: the update manages it", name)
		}
	}
	return nil
}

// ownFiles are what the updater writes in the data directory itself, beside the settings.
var ownFiles = []string{
	RequestName, StatusName, RollbackName, UndoneName, UndoneLogName, MixedName, LiveName,
	unansweredName, undoingName, answeredName, dataHeldName, undoRoomName, noRoomName, noDataRoomName,
	roomAskedName,
}

// isOwnFile reports whether name is one of ownFiles, or one that could not be read and was
// set aside.
func isOwnFile(name string) bool {
	return named(ownFiles, name)
}

// named reports whether list names name, or the file that name was set aside from.
func named(list []string, name string) bool {
	return slices.Contains(list, fileformat.Original(name))
}

// Policy is the product's release identity: every bundle must be signed by
// its repository's release workflow at the target tag. That workflow uploads the
// provenance under the name given here: the two change together.
func (p Product) Policy() release.Policy {
	return release.Policy{
		Repository:      p.Repository,
		Workflow:        ReleaseWorkflow,
		ProvenanceAsset: p.Name + "-provenance.intoto.jsonl",
	}
}

// ReleaseNotesURL is the page that describes version (without the leading
// v), when releases come from GitHub. A mirror or a directory has none.
func (p Product) ReleaseNotesURL(source, version string) string {
	if source != DefaultSource {
		return ""
	}
	return "https://github.com/" + p.Repository + "/releases/tag/v" + version
}
