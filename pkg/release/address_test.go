// SPDX-License-Identifier: BUSL-1.1

package release_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/release"
)

func TestErrorsNameTheMirrorWithoutItsCredentials(t *testing.T) {
	t.Parallel()
	refuses := httptest.NewTLSServer(http.NotFoundHandler())
	defer refuses.Close()
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	goneAddress := gone.Listener.Addr().String()
	gone.Close()
	redirects := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://h:t0ken/x")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirects.Close()
	redirectAddress := redirects.Listener.Addr().String()
	for name, tt := range map[string]struct{ spec, says string }{
		"refused":     {"https://t0ken@" + refuses.Listener.Addr().String() + "/w", refuses.Listener.Addr().String()},
		"unreachable": {"https://u:t0ken@" + goneAddress + "/w", goneAddress},
		"redirect":    {"https://" + redirectAddress + "/w", redirectAddress},
		"signed":      {"https://" + refuses.Listener.Addr().String() + "/w?sig=t0ken", "?sig="},
		"not valid":   {"https://u:t0ken#x@mirror/w", "not valid"},
	} {
		source, err := release.ParseSource(tt.spec, "owner/widget", refuses.Client())
		if err != nil {
			t.Fatal(err)
		}
		_, err = source.Latest(t.Context())
		if err == nil || strings.Contains(err.Error(), "t0ken") || !strings.Contains(err.Error(), tt.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What the client said is not shown, but still tells callers what happened.
func TestErrorsKeepTheirCause(t *testing.T) {
	t.Parallel()
	gate, err := callout.New(func() (bool, error) { return true, nil }, func() (bool, error) { return false, nil })
	if err != nil {
		t.Fatal(err)
	}
	source, err := release.ParseSource("https://mirror.example/w", "owner/widget", &http.Client{Transport: gate.Transport(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = source.Latest(t.Context()); !errors.Is(err, callout.ErrOff) || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("Latest = %v, want the closed gate named", err)
	}
	if _, err = release.ParseSource("http://u:t0ken@mirror.example/w", "owner/widget", nil); strings.Contains(err.Error(), "t0ken") {
		t.Errorf("ParseSource = %v", err)
	}
}
