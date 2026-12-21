// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/openurl"
)

var testHints = Hints{Start: "Start the seed service.", InstallCA: "Run seed install-ca."}

func TestLaunch(t *testing.T) {
	t.Parallel()
	errBoom := errors.New("boom")
	for _, tc := range []struct {
		name        string
		interactive bool
		findErr     error
		openErr     error
		wantOpened  string // "" means open must not be called
		wantOut     string
		wantErr     error
		wantMessage string
	}{
		{
			name: "found", interactive: true,
			wantOpened: "https://localhost:8447/", wantOut: "Opened Seed at https://localhost:8447/\n",
		},
		{
			name: "found, no browser", interactive: true, openErr: openurl.ErrNoConsoleUser,
			wantOpened: "https://localhost:8447/", wantOut: "Seed is running at https://localhost:8447/\n",
		},
		{
			name: "found, open fails", interactive: true, openErr: errBoom,
			wantOpened: "https://localhost:8447/", wantErr: errBoom,
		},
		{
			name: "not running", interactive: true, findErr: ErrNotRunning,
			wantErr: ErrNotRunning, wantMessage: "Seed is not running. Start the seed service.",
		},
		{
			name: "unverified", interactive: true, findErr: ErrUnverified, wantErr: ErrUnverified,
			wantMessage: "a service on Seed's ports presented a certificate this computer does not trust. Run seed install-ca.",
		},
		{name: "probe failed", interactive: true, findErr: errBoom, wantErr: errBoom},
		{
			name:       "menu, found",
			wantOpened: "https://localhost:8447/", wantOut: "Opened Seed at https://localhost:8447/\n",
		},
		{
			name: "menu, not running", findErr: ErrNotRunning,
			wantOpened: "https://localhost:8443/", wantOut: "Opened Seed at https://localhost:8443/\n",
		},
		{
			name: "menu, unverified", findErr: ErrUnverified,
			wantOpened: "https://localhost:8443/", wantOut: "Opened Seed at https://localhost:8443/\n",
		},
		{
			name: "menu, probe failed", findErr: errBoom,
			wantOpened: "https://localhost:8443/", wantOut: "Opened Seed at https://localhost:8443/\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			find := func(context.Context, string, string) (Instance, error) {
				if tc.findErr != nil {
					return Instance{}, tc.findErr
				}
				return Instance{Product: Seed, DisplayName: "Seed", Port: 8447}, nil
			}
			var opened string
			open := func(_ context.Context, rawURL string) error {
				opened = rawURL
				return tc.openErr
			}
			var out bytes.Buffer
			err := launch(t.Context(), find, open, Seed, "localhost", &out, tc.interactive, testHints)
			if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantMessage != "" && err.Error() != tc.wantMessage {
				t.Errorf("message = %q, want %q", err.Error(), tc.wantMessage)
			}
			if opened != tc.wantOpened {
				t.Errorf("opened %q, want %q", opened, tc.wantOpened)
			}
			if out.String() != tc.wantOut {
				t.Errorf("output = %q, want %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestLaunchRefusesAnUnknownProduct(t *testing.T) {
	t.Parallel()
	err := Launch(t.Context(), "nonesuch", "localhost", &bytes.Buffer{}, true, testHints)
	if err == nil {
		t.Fatal("Launch accepted an unknown product")
	}
}
