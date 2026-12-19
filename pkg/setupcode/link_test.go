// SPDX-License-Identifier: BUSL-1.1

package setupcode_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/setupcode"
)

func TestLink(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		port       uint16
		code, want string
	}{
		{"name", "seed.lab", 8443, "ABCDE-FGHJK-LMNPQ-RSTUV", "https://seed.lab:8443/setup#code=ABCDEFGHJKLMNPQRSTUV"},
		{"ipv4", "192.0.2.10", 8444, "abcde fghjk", "https://192.0.2.10:8444/setup#code=ABCDEFGHJK"},
		{"ipv6", "2001:db8::1", 8445, "ABCDE", "https://[2001:db8::1]:8445/setup#code=ABCDE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := setupcode.Link(tc.host, tc.port, tc.code)
			if got != tc.want {
				t.Fatalf("Link = %q; want %q", got, tc.want)
			}
			// The code is only in the fragment: nothing a browser sends, the
			// request line or a Referer, carries it.
			u, err := url.Parse(got)
			if err != nil {
				t.Fatal(err)
			}
			code := strings.TrimPrefix(u.Fragment, "code=")
			if code == "" || strings.Contains(u.RequestURI(), code) || u.RawQuery != "" {
				t.Fatalf("Link %q leaks the code outside the fragment (request URI %q)", got, u.RequestURI())
			}
		})
	}
}

// ReadLink quotes the code Issue wrote, so the link redeems.
func TestReadLinkRedeems(t *testing.T) {
	m, err := setupcode.New(t.TempDir(), setupcode.DefaultTTL, setupcode.Options{})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := m.Issue()
	if err != nil {
		t.Fatal(err)
	}
	link, err := setupcode.ReadLink(issued.Path, "localhost", 8443)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	claimed := false
	if err := m.Redeem(t.Context(), strings.TrimPrefix(u.Fragment, "code="), func(context.Context) error {
		claimed = true
		return nil
	}); err != nil || !claimed {
		t.Fatalf("Redeem with the link's code = %v, claimed %v", err, claimed)
	}
}

func TestReadLinkRefuses(t *testing.T) {
	dir := t.TempDir()
	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := setupcode.ReadLink(empty, "localhost", 8443); !errors.Is(err, setupcode.ErrNoLinkCode) {
		t.Fatalf("ReadLink of an empty file = %v; want ErrNoLinkCode", err)
	}
	if _, err := setupcode.ReadLink(filepath.Join(dir, "missing"), "localhost", 8443); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ReadLink of a missing file = %v; want not-exist", err)
	}
}
