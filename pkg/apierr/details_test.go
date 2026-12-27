// SPDX-License-Identifier: BUSL-1.1

package apierr_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

// A configuration refused in several places says so once per place, on the
// wire, in the Connect metadata and in the CLI text.
func TestDetailsTravelWithTheError(t *testing.T) {
	e := apierr.New(apierr.ConfigInvalid, "The configuration is invalid.", "Fix the fields listed and start again.").
		WithDetails(
			apierr.Detail{Field: "devices[0].snmp.community", Reason: "SNMPv2c needs a community"},
			apierr.Detail{Reason: "two devices share 10.0.0.1"},
		)

	rec := httptest.NewRecorder()
	apierr.Write(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil), slog.New(slog.DiscardHandler), e)
	var body apierr.Body
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Details) != 2 || body.Details[0].Field != "devices[0].snmp.community" ||
		body.Details[1].Reason != "two devices share 10.0.0.1" {
		t.Fatalf("details = %+v", body.Details)
	}

	meta, err := url.PathUnescape(e.ConnectMeta("REQ"))
	if err != nil || !strings.Contains(meta, `"details":[{"field":"devices[0].snmp.community"`) {
		t.Fatalf("Connect metadata = %s (%v)", meta, err)
	}

	want := "The configuration is invalid.\n  - devices[0].snmp.community: SNMPv2c needs a community\n" +
		"  - two devices share 10.0.0.1\nNext step: Fix the fields listed and start again."
	if e.Error() != want {
		t.Fatalf("Error() =\n%s\nwant\n%s", e.Error(), want)
	}
}

// The list and each entry are bounded, and a cut list says how much was cut.
func TestDetailsAreBounded(t *testing.T) {
	many := make([]apierr.Detail, apierr.MaxDetails+7)
	for i := range many {
		many[i] = apierr.Detail{Field: fmt.Sprintf("f%d", i), Reason: strings.Repeat("é", 400)}
	}
	rec := httptest.NewRecorder()
	apierr.Write(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil), slog.New(slog.DiscardHandler),
		apierr.New(apierr.InvalidInput, "Too many problems.", "").WithDetails(many...))
	var body apierr.Body
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	last := body.Details[len(body.Details)-1]
	if len(body.Details) != apierr.MaxDetails+1 || last.Reason != "and 7 more" ||
		last.Text == nil || last.Text.Code != apierr.TextMoreFindings || last.Text.Values["count"] != float64(7) {
		t.Fatalf("got %d details, last %+v, its text %+v", len(body.Details), last, last.Text)
	}
	if r := body.Details[0].Reason; len(r) > 510 || !strings.HasSuffix(r, "…") {
		t.Fatalf("a reason was not cut: %d bytes", len(r))
	}
}

// A Resolver's scrubber sees every cause before the log does, for a
// classified failure and an internal one alike.
func TestResolverScrubsTheLoggedCause(t *testing.T) {
	const secret = "hunter2-community"
	scrub := func(s string) string { return strings.ReplaceAll(s, secret, "[REDACTED]") }
	for _, err := range []error{
		apierr.Wrap(fmt.Errorf("walk refused community %s", secret), apierr.ConfigInvalid, "The walk was refused.", "Check the community."),
		fmt.Errorf("open capture: community %s rejected", secret),
	} {
		var logs bytes.Buffer
		r := apierr.Resolver{Logger: slog.New(slog.NewTextHandler(&logs, nil)), Scrub: scrub}
		rec := httptest.NewRecorder()
		r.Write(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/x", nil), err)

		if strings.Contains(logs.String(), secret) || strings.Contains(rec.Body.String(), secret) {
			t.Fatalf("secret leaked; log=%s body=%s", logs.String(), rec.Body.String())
		}
		if !strings.Contains(logs.String(), "[REDACTED]") {
			t.Fatalf("the scrubbed cause was not logged: %s", logs.String())
		}
	}
}
