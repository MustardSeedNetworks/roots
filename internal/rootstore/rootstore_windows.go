// SPDX-License-Identifier: BUSL-1.1

// Package rootstore reads which certificates Windows trusts on this computer.
package rootstore

import (
	"encoding/binary"
	"errors"

	"golang.org/x/sys/windows/registry"
)

// Trusted is the thumbprint of the first of this computer's trusted roots that is
// the one, by its DER bytes, and "" if none is.
func Trusted(isTheOne func(der []byte) bool) (string, error) {
	const roots = `SOFTWARE\Microsoft\SystemCertificates\ROOT\Certificates`
	const access = registry.QUERY_VALUE | registry.ENUMERATE_SUB_KEYS | registry.WOW64_64KEY
	store, err := registry.OpenKey(registry.LOCAL_MACHINE, roots, access)
	if err != nil {
		return "", err
	}
	defer store.Close()
	thumbprints, err := store.ReadSubKeyNames(-1)
	if err != nil {
		return "", err
	}
	var failed error
	for _, thumbprint := range thumbprints {
		blob, err := blobOf(store, thumbprint)
		if err == nil && isTheOne(certificateIn(blob)) {
			return thumbprint, nil
		}
		failed = errors.Join(failed, err)
	}
	return "", failed
}

func blobOf(store registry.Key, thumbprint string) ([]byte, error) {
	key, err := registry.OpenKey(store, thumbprint, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	blob, _, err := key.GetBinaryValue("Blob")
	return blob, err
}

// certificateIn returns the certificate of a store's registry value. The value is a
// list of properties: a number, a reserved field, a length and the content.
func certificateIn(blob []byte) []byte {
	const header, certificate = 12, 32
	for len(blob) >= header {
		length := int64(binary.LittleEndian.Uint32(blob[8:]))
		if int64(len(blob)-header) < length {
			break
		}
		if binary.LittleEndian.Uint32(blob) == certificate {
			return blob[header : header+length]
		}
		blob = blob[header+length:]
	}
	return nil
}
