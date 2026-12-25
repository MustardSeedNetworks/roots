// SPDX-License-Identifier: BUSL-1.1

package httpserver

import (
	"errors"
	"path/filepath"
	"runtime"

	"github.com/MustardSeedNetworks/roots/pkg/securedir"
)

// RestoreCertAccess gives a service's certificate directory, and the generated
// certificate and key in it, the access the service needs, where a daemon that an
// administrator ran by hand on that directory left them open to that account. The
// service refuses them otherwise. It is for `setup reset` and follows the rule of
// [securedir.RestoreAccess]; no content changes, so the certificate stays the one
// people trust. dir must be absolute, and opts is the service's
// [CertOptions.Dir].
//
// It returns the names it changed. The certificate and the key are judged
// separately: one that is refused does not keep the other from being restored.
// Windows only; elsewhere it does nothing.
func RestoreCertAccess(dir string, opts securedir.Options) ([]string, error) {
	if runtime.GOOS != "windows" {
		return nil, nil
	}
	dir, err := securedir.Canonical(dir, opts)
	if err != nil {
		return nil, err
	}
	base := filepath.Base(dir)
	var restored []string
	changed, err := securedir.RestoreDirAccess(dir, opts)
	if changed {
		restored = append(restored, base)
	}
	if err != nil {
		return restored, err
	}
	key := opts
	key.ExcludeAdministrators = true
	names, certErr := securedir.RestoreAccess(dir, []string{DefaultCertFileName}, opts)
	keyNames, keyErr := securedir.RestoreAccess(dir, []string{DefaultKeyFileName}, key)
	for _, name := range append(names, keyNames...) {
		restored = append(restored, filepath.Join(base, name))
	}
	return restored, errors.Join(certErr, keyErr)
}
