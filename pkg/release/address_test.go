// SPDX-License-Identifier: BUSL-1.1

package release_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/release"
)

func TestErrorsNameTheMirrorWithoutItsCredentials(t *testing.T) {
	t.Parallel()
	refuses := httptest.NewTLSServer(http.NotFoundHandler())
	defer refuses.Close()
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	goneAddress := gone.Listener.Addr().String()
	gone.Close()
	for name, tt := range map[string]struct{ spec, says string }{
		"refused":     {"https://t0ken@" + refuses.Listener.Addr().String() + "/w", refuses.Listener.Addr().String()},
		"unreachable": {"https://u:t0ken@" + goneAddress + "/w", goneAddress},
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
