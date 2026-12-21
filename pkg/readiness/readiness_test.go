// SPDX-License-Identifier: BUSL-1.1

package readiness_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MustardSeedNetworks/roots/pkg/readiness"
)

var (
	capture  = readiness.Ready("capture", "Packet capture", "")
	npcap    = readiness.Missing("npcap", "Npcap", "Capture needs Npcap.", "Install Npcap from npcap.com, then restart the service.")
	adapter  = readiness.Approve("adapter", "Test interface", "eth1 is not approved.", "/api/v1/interfaces/approve")
	location = readiness.Consent("location", "Location", "Wi-Fi scans need Location.", "darwin",
		[]string{"Open System Settings > Privacy & Security > Location Services.", "Turn on Seed Wi-Fi Helper."},
		"x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices")
)

// The wire shape is the contract the wizard parses; pin it.
func TestReportSchema(t *testing.T) {
	r, err := readiness.New(capture, npcap, adapter, location)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"ready":false,"items":[` +
		`{"id":"capture","state":"ready","title":"Packet capture"},` +
		`{"id":"npcap","state":"missing","title":"Npcap","detail":"Capture needs Npcap.","action":{"installer":"Install Npcap from npcap.com, then restart the service."}},` +
		`{"id":"adapter","state":"approve","title":"Test interface","detail":"eth1 is not approved.","action":{"route":"/api/v1/interfaces/approve"}},` +
		`{"id":"location","state":"consent","title":"Location","detail":"Wi-Fi scans need Location.","action":{"os":"darwin","steps":["Open System Settings \u003e Privacy \u0026 Security \u003e Location Services.","Turn on Seed Wi-Fi Helper."],"deepLink":"x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices"}}]}`
	if string(got) != want {
		t.Fatalf("report JSON\n got %s\nwant %s", got, want)
	}
}

func TestProcedureSchema(t *testing.T) {
	got, err := json.Marshal(readiness.ApproveProcedure("adapter", "Capture adapter", "",
		"/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter"))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"id":"adapter","state":"approve","title":"Capture adapter",` +
		`"action":{"procedure":"/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter"}}`
	if string(got) != want {
		t.Fatalf("item JSON\n got %s\nwant %s", got, want)
	}
}

func TestReadyOnlyWhenEveryItemIs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []readiness.Item
		want  bool
	}{
		{"none", nil, true},
		{"all ready", []readiness.Item{capture}, true},
		{"one consent", []readiness.Item{capture, location}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := readiness.New(tc.items...)
			if err != nil || r.Ready != tc.want || r.Items == nil {
				t.Fatalf("New = %+v, %v; want ready=%v and a non-nil item list", r, err, tc.want)
			}
		})
	}
}

func TestValidateRefusesMismatchedActions(t *testing.T) {
	withAction := func(it readiness.Item, a readiness.Action) readiness.Item { it.Action = &a; return it }
	for _, tc := range []struct {
		name string
		item readiness.Item
	}{
		{"no id", readiness.Ready("", "Title", "")},
		{"no title", readiness.Ready("id", "", "")},
		{"ready with an action", withAction(capture, readiness.Action{Route: "/api/v1/x"})},
		{"missing without installer", readiness.Missing("id", "T", "", "")},
		{"missing with a route", withAction(npcap, readiness.Action{Installer: "x", Route: "/api/v1/x"})},
		{"approve outside the API", readiness.Approve("id", "T", "", "https://example.com/approve")},
		{"approve with steps", withAction(adapter, readiness.Action{Route: "/api/v1/x", Steps: []string{"x"}})},
		{"approve with neither route nor procedure", withAction(adapter, readiness.Action{})},
		{"approve with both route and procedure", withAction(adapter, readiness.Action{Route: "/api/v1/x", Procedure: "/a.v1.S/M"})},
		{"procedure without a package", readiness.ApproveProcedure("id", "T", "", "/DaemonService/Approve")},
		{"procedure that is a REST route", readiness.ApproveProcedure("id", "T", "", "/api/v1/interfaces/approve")},
		{"procedure without a method", readiness.ApproveProcedure("id", "T", "", "/trellis.daemon.v1.DaemonService/")},
		{"procedure with a query", readiness.ApproveProcedure("id", "T", "", "/a.v1.S/M?x=1")},
		{"procedure with an extra segment", readiness.ApproveProcedure("id", "T", "", "/a.v1.S/M/N")},
		{"procedure as a full URL", readiness.ApproveProcedure("id", "T", "", "https://example.com/a.v1.S/M")},
		{"missing with a procedure", withAction(npcap, readiness.Action{Installer: "x", Procedure: "/a.v1.S/M"})},
		{"consent with a procedure", withAction(location, readiness.Action{OS: "darwin", Steps: []string{"x"}, Procedure: "/a.v1.S/M"})},
		{"consent without steps", readiness.Consent("id", "T", "", "darwin", nil, "")},
		{"consent without OS", readiness.Consent("id", "T", "", "", []string{"x"}, "")},
		{"consent with a web deep link", readiness.Consent("id", "T", "", "darwin", []string{"x"}, "https://example.com")},
		{"consent with a script deep link", readiness.Consent("id", "T", "", "windows", []string{"x"}, "javascript:alert(1)")},
		{"unknown state", readiness.Item{ID: "id", Title: "T", State: "pending"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.item.Validate(); !errors.Is(err, readiness.ErrItem) {
				t.Fatalf("Validate = %v; want ErrItem", err)
			}
			if _, err := readiness.New(tc.item); !errors.Is(err, readiness.ErrItem) {
				t.Fatalf("New = %v; want ErrItem", err)
			}
		})
	}
	for _, ok := range []readiness.Item{
		adapter,
		readiness.ApproveProcedure("adapter", "Capture adapter", "", "/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter"),
		readiness.ApproveProcedure("adapter", "Capture adapter", "", "/a.S/M"),
	} {
		if err := ok.Validate(); err != nil {
			t.Fatalf("Validate(%+v) = %v", ok.Action, err)
		}
	}
	ok := readiness.Consent("wlan", "Location", "", "windows", []string{"Open Settings."}, "ms-settings:privacy-location")
	if err := ok.Validate(); err != nil {
		t.Fatalf("Validate(Windows consent) = %v", err)
	}
}

func TestNewRefusesDuplicateIDs(t *testing.T) {
	if _, err := readiness.New(capture, capture); !errors.Is(err, readiness.ErrItem) {
		t.Fatalf("New with a duplicate id = %v; want ErrItem", err)
	}
}

// A deep link opens settings on the machine running the browser, so only a
// browser on the daemon's host gets it.
func TestDeepLinkOnlyForTheSameHost(t *testing.T) {
	r, err := readiness.New(capture, location)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		remote string
		want   bool
	}{
		{"127.0.0.1:50000", true},
		{"[::1]:50000", true},
		{"192.0.2.7:50000", false},
		{"not an address", false},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1/readiness", nil)
		req.RemoteAddr = tc.remote
		got := r.For(req)
		if has := got.Items[1].Action.DeepLink != ""; has != tc.want {
			t.Errorf("For(%s) deep link kept = %v; want %v", tc.remote, has, tc.want)
		}
		if len(got.Items[1].Action.Steps) == 0 {
			t.Errorf("For(%s) dropped the consent steps", tc.remote)
		}
	}
	if r.Items[1].Action.DeepLink == "" {
		t.Fatal("For changed the report it was called on")
	}
}
