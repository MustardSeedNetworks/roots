// SPDX-License-Identifier: BUSL-1.1

package rootstore

import (
	"bytes"
	"testing"

	"golang.org/x/sys/windows/registry"
)

func TestCertificateIn(t *testing.T) {
	property := func(id, length byte, content string) string {
		return string([]byte{id, 0, 0, 0, 1, 0, 0, 0, length, 0, 0, 0}) + content
	}
	for name, tt := range map[string]struct{ blob, want string }{
		"after another property": {property(3, 2, "ab") + property(32, 4, "cert") + property(4, 1, "z"), "cert"},
		"none":                   {property(3, 2, "ab"), ""},
		"one that is cut":        {property(32, 9, "cert"), ""},
		"nothing":                {"", ""},
	} {
		if got := string(certificateIn([]byte(tt.blob))); got != tt.want {
			t.Errorf("%s: certificateIn = %q, want %q", name, got, tt.want)
		}
	}
}

func TestTrustedFindsACertificateByItsBytes(t *testing.T) {
	const roots = `SOFTWARE\Microsoft\SystemCertificates\ROOT\Certificates`
	store, err := registry.OpenKey(registry.LOCAL_MACHINE, roots, registry.READ|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	names, err := store.ReadSubKeyNames(-1)
	if err != nil || len(names) == 0 {
		t.Skipf("no root is trusted here: %v", err)
	}
	blob, err := blobOf(store, names[0])
	if err != nil {
		t.Fatal(err)
	}
	want := certificateIn(blob)
	if got, err := Trusted(func(der []byte) bool { return bytes.Equal(der, want) }); got != names[0] || err != nil {
		t.Errorf("Trusted = %q, %v; want %q", got, err, names[0])
	}
	if got, err := Trusted(func([]byte) bool { return false }); got != "" || err != nil {
		t.Errorf("Trusted = %q, %v; want none", got, err)
	}
}
