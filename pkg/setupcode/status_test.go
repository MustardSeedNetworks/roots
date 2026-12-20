package setupcode

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

func TestPendingStatus(t *testing.T) {
	t.Parallel()
	expires := time.Date(2026, 12, 17, 10, 15, 0, 0, time.FixedZone("CET", 3600))
	got := PendingStatus(Issued{Path: "/var/lib/product/setup/setup-code", ExpiresAt: expires})
	if !got.NeedsSetup || got.DefaultUsername != DefaultUsername || got.DefaultUpdates != UpdatesOn {
		t.Fatalf("status = %+v, want needsSetup, the default name and updates on", got)
	}
	if got.SetupCodeStep == nil || got.SetupCodeStep.File != "/var/lib/product/setup/setup-code" ||
		got.SetupCodeStep.Command == "" {
		t.Fatalf("setup code step = %+v", got.SetupCodeStep)
	}
	if !got.ExpiresAt.Equal(expires) || got.ExpiresAt.Location() != time.UTC {
		t.Fatalf("expiresAt = %v, want %v in UTC", got.ExpiresAt, expires)
	}
}

// A claimed install answers only needsSetup: the administrator's name is not
// for unauthenticated callers.
func TestClaimedStatusJSON(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(Status{NeedsSetup: false})
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"needsSetup":false}` {
		t.Fatalf("claimed status = %s", raw)
	}
}

// A product that cannot write the code answers 503 and names the headless
// claim with its own command; the cause stays in the log.
func TestUnavailable(t *testing.T) {
	t.Parallel()
	cause := errors.New("open /var/lib/product/setup/setup-code: read-only file system")
	got := Unavailable("product", cause)
	if got.Code != apierr.Unavailable || got.Code.HTTPStatus() != http.StatusServiceUnavailable {
		t.Fatalf("code = %q (HTTP %d), want unavailable (503)", got.Code, got.Code.HTTPStatus())
	}
	if !strings.Contains(got.Hint, "`product setup --generate-password`") {
		t.Fatalf("hint = %q, want the headless setup command", got.Hint)
	}
	if !errors.Is(got, cause) {
		t.Fatal("the cause is not kept for the log")
	}
	if strings.Contains(got.Message+got.Hint, "read-only") {
		t.Fatal("the cause leaked into the response text")
	}
}

func TestUpdatesValidate(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in    Updates
		valid bool
	}{
		{UpdatesOn, true},
		{UpdatesOff, true},
		{"", false},
		{"On", false},
		{"automatic", false},
	} {
		if err := tc.in.Validate(); (err == nil) != tc.valid || (err != nil && !errors.Is(err, ErrUpdates)) {
			t.Errorf("Updates(%q).Validate() = %v; want valid=%v", tc.in, err, tc.valid)
		}
	}
}

// The wire names are the contract with auth-ui's SetupCompleteRequest.
func TestCompleteRequestJSON(t *testing.T) {
	t.Parallel()
	var req CompleteRequest
	if err := json.Unmarshal([]byte(`{"code":"c","username":"admin","password":"p","updates":"off"}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.Updates != UpdatesOff || req.Updates.Validate() != nil {
		t.Fatalf("request = %+v; want updates off", req)
	}
}
