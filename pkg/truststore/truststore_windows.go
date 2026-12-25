// SPDX-License-Identifier: BUSL-1.1

//go:build windows

package truststore

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const windowsStore = "Windows Certificate Store (LocalMachine\\Root)"

// The two views of LocalMachine\Root. This computer trusts what is in the merged
// one, where Windows adds what group policy and the enterprise bring to its own
// store. install-ca changes only its own: the rest is an administrator's decision.
const (
	ownRoot    uintptr = windows.CERT_STORE_PROV_SYSTEM_REGISTRY
	mergedRoot uintptr = windows.CERT_STORE_PROV_SYSTEM
)

// openRoot opens a view of LocalMachine\Root through Windows' own functions. No
// program is started, so nothing an administrator blocks (PowerShell, certutil) is
// needed. Windows asks for confirmation only when a user's own root store changes,
// never for the machine's, so a service or a silent install is not held up.
func openRoot(view uintptr, access uint32) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString("Root")
	if err != nil {
		return 0, err
	}
	store, err := windows.CertOpenStore(view, 0, 0,
		windows.CERT_SYSTEM_STORE_LOCAL_MACHINE|windows.CERT_STORE_OPEN_EXISTING_FLAG|access, uintptr(unsafe.Pointer(name)))
	runtime.KeepAlive(name)
	if err != nil {
		return 0, fmt.Errorf("open LocalMachine\\Root: %w", err)
	}
	return store, nil
}

// eachCert calls fn with every certificate in store. The context and its bytes
// are valid only during the call.
func eachCert(store windows.Handle, fn func(cert *windows.CertContext, der []byte) error) error {
	var cert *windows.CertContext
	for {
		// This frees the previous context, also when it fails.
		next, err := windows.CertEnumCertificatesInStore(store, cert)
		if errors.Is(err, windows.Errno(windows.CRYPT_E_NOT_FOUND)) || errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("list LocalMachine\\Root: %w", err)
		}
		cert = next
		if err := fn(cert, unsafe.Slice(cert.EncodedCert, cert.Length)); err != nil {
			_ = windows.CertFreeCertificateContext(cert)
			return err
		}
	}
}

// certContext is cert as Windows' functions take it. The caller frees it.
func certContext(cert *x509.Certificate) (*windows.CertContext, error) {
	size := len(cert.Raw)
	if size == 0 || size > math.MaxInt32 {
		return nil, errors.New("the certificate has no usable encoding")
	}
	created, err := windows.CertCreateCertificateContext(windows.X509_ASN_ENCODING, &cert.Raw[0], uint32(size))
	if err != nil {
		return nil, fmt.Errorf("read the certificate: %w", err)
	}
	return created, nil
}

// installPlatform adds the certificate to this computer's own LocalMachine\Root,
// or leaves it there if that has it. Needs an administrator.
func installPlatform(_ context.Context, _ string, cd certData) (Result, error) {
	store, err := openRoot(ownRoot, 0)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	cert, err := certContext(cd.cert)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = windows.CertFreeCertificateContext(cert) }()
	if err := windows.CertAddCertificateContextToStore(store, cert, windows.CERT_STORE_ADD_USE_EXISTING, nil); err != nil {
		return Result{}, fmt.Errorf("add to LocalMachine\\Root: %w", err)
	}
	return Result{Stores: []string{windowsStore}}, nil
}

// uninstallPlatform removes the certificate from this computer's own
// LocalMachine\Root, matched byte for byte, and says so if it is still trusted
// through group policy or the enterprise.
func uninstallPlatform(ctx context.Context, name string, cd certData) (Result, error) {
	removed, err := removeOwn(cd.cert)
	if err != nil {
		return Result{}, err
	}
	still, _, err := trustedPlatform(ctx, name, cd.cert.Subject.CommonName)
	if err != nil {
		return Result{}, err
	}
	var res Result
	if removed {
		res.Stores = []string{windowsStore}
	} else {
		res.Skipped = []string{windowsStore + ": certificate not present"}
	}
	if holds(still, cd) {
		res.Elsewhere = "it comes from group policy or the enterprise's root store, and only an administrator of those can remove it"
	}
	return res, nil
}

func removeOwn(cert *x509.Certificate) (removed bool, err error) {
	store, err := openRoot(ownRoot, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	err = eachCert(store, func(have *windows.CertContext, der []byte) error {
		if !bytes.Equal(der, cert.Raw) {
			return nil
		}
		// Deleting frees the context it is given, and the listing needs its own.
		if err := windows.CertDeleteCertificateFromStore(windows.CertDuplicateCertificateContext(have)); err != nil {
			return fmt.Errorf("remove from LocalMachine\\Root: %w", err)
		}
		removed = true
		return nil
	})
	return removed, err
}

// trustedPlatform lists the certificates this computer trusts whose subject common
// name is commonName, each once. One that Go cannot parse is not a product's.
func trustedPlatform(_ context.Context, _, commonName string) (found []certData, skipped []string, err error) {
	store, err := openRoot(mergedRoot, windows.CERT_STORE_READONLY_FLAG)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = windows.CertCloseStore(store, 0) }()
	err = eachCert(store, func(_ *windows.CertContext, der []byte) error {
		for _, cd := range parseCerts(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), commonName) {
			if !holds(found, cd) {
				found = append(found, cd)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return found, nil, nil
}
