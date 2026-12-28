// SPDX-License-Identifier: BUSL-1.1

// Package servicefiles knows which of a Windows service's files a command run by hand
// can leave in a state that the service refuses to start on, puts them right, and says
// what to do about the rest. `setup reset`, the installer and the updater share it, so
// that they agree on the files and on the words.
package servicefiles

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// CertName and KeyName are the generated certificate and its key in the certificate
// folder.
const (
	CertName = "server.crt"
	KeyName  = "server.key"
)

// LinkAdvice follows the path of a link in a service's data.
const LinkAdvice = "If you did not make the link, remove it. " +
	"If you made it, put what it leads to in its place, or remove it, then try again."

const (
	liveTries = 5
	livePause = 200 * time.Millisecond
)

// Layout is where a service keeps the files that [Layout.Restore] looks at. The paths are
// absolute, and a link in one that only administrators can change is followed.
type Layout struct {
	// Dirs are the folders that the service checks when it starts.
	Dirs []string
	// Backups is the folder with the backups and support bundles that commands write.
	Backups string
	// Certs is the folder with the generated certificate and its key.
	Certs string
}

// Restore gives the service's folders themselves, the backup archives, the certificate
// folder, the certificate and its key the access that the service needs, where a program
// that an administrator ran by hand, or a file they moved there, left them open to that
// account. It follows the rule of [securedir.RestoreAccess] and changes no content, so the
// certificate stays the one that people trust.
//
// It returns the names it changed. Each is judged on its own, so one that is refused does
// not keep the others from being restored, and the error joins every refusal. Windows only;
// elsewhere it does nothing.
func (l Layout) Restore() ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, nil
	}
	var restored []string
	var refused error
	for _, dir := range l.Dirs {
		_, changed, err := restoreDir(dir)
		if changed {
			restored = append(restored, filepath.Base(dir))
		}
		refused = errors.Join(refused, err)
	}
	backups, err := securedir.Canonical(l.Backups, securedir.Options{})
	if err != nil {
		err = withoutRepair(err)
	} else {
		var archives []string
		archives, err = securedir.RestoreArchives(backups, securedir.Options{})
		restored = append(restored, archives...)
	}
	certs, certsErr := l.restoreCerts()
	return append(restored, certs...), errors.Join(refused, err, certsErr)
}

// restoreDir restores the folder itself and returns its path without links.
func restoreDir(dir string) (string, bool, error) {
	path, err := securedir.Canonical(dir, securedir.Options{})
	if err != nil {
		return "", false, err
	}
	changed, err := securedir.RestoreDirAccess(path, securedir.Options{})
	return path, changed, err
}

func (l Layout) restoreCerts() ([]string, error) {
	base := filepath.Base(l.Certs)
	var restored []string
	dir, changed, err := restoreDir(l.Certs)
	if changed {
		restored = append(restored, base)
	}
	if err != nil {
		return restored, withoutRepair(err)
	}
	names, certErr := securedir.RestoreAccess(dir, []string{CertName}, securedir.Options{})
	keyNames, keyErr := securedir.RestoreAccess(dir, []string{KeyName}, securedir.Options{ExcludeAdministrators: true})
	for _, name := range append(names, keyNames...) {
		restored = append(restored, filepath.Join(base, name))
	}
	return restored, errors.Join(certErr, keyErr)
}

// linkInside is the refusal of a link to a folder that is in a service's own. The service
// refuses it there whoever owns it, so [securedir.RepairAdvice] must have nothing for it.
type linkInside struct{ refusal string }

func (e *linkInside) Error() string { return e.refusal }
func (e *linkInside) Unwrap() error { return securedir.ErrReparsePoint }

func withoutRepair(err error) error {
	if errors.Is(err, securedir.ErrReparsePoint) {
		return &linkInside{err.Error()}
	}
	return err
}

// CheckLive is check for a folder that a service is using: a file that goes away during
// the check, such as a database journal, fails it for no reason.
func CheckLive(ctx context.Context, check func(dir string) error, dir string) error {
	for try := 1; ; try++ {
		err := check(dir)
		if err == nil || try == liveTries || Refused(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(livePause):
		}
	}
}

// Refused reports a verdict on what is in the folder, and not a failure to look at it.
func Refused(err error) bool {
	return errors.Is(err, securedir.ErrUntrustedOwner) || errors.Is(err, securedir.ErrUnsafeAccess) ||
		errors.Is(err, securedir.ErrReparsePoint)
}

// Advice is what an administrator does about a refusal, and "" if there is nothing to say.
func Advice(err error) string {
	advice := securedir.RepairAdvice(err)
	if advice == "" && errors.Is(err, securedir.ErrReparsePoint) {
		advice = LinkAdvice
	}
	return advice
}
