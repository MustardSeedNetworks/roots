// SPDX-License-Identifier: BUSL-1.1

package buildinfo

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"testing"
	"time"
)

func TestHandlerPinsTheContractKeys(t *testing.T) {
	want := Info{Product: "seed", Version: "v1.2.3", Commit: "abc1234", BuildTime: "2026-12-01T00:00:00Z", UIBuildHash: "deadbeef"}
	h := Handler(func() Info { return want }, nil)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, Path, nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	wantDoc := map[string]string{
		"product":     "seed",
		"version":     "v1.2.3",
		"commit":      "abc1234",
		"buildTime":   "2026-12-01T00:00:00Z",
		"uiBuildHash": "deadbeef",
	}
	if len(got) != len(wantDoc) {
		t.Errorf("document has %d keys, want exactly %d: %v", len(got), len(wantDoc), got)
	}
	for k, v := range wantDoc {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestHandlerExtrasCannotShadowContractKeys(t *testing.T) {
	h := Handler(
		func() Info {
			return Info{Product: "niac", Version: "v1", Commit: "c", BuildTime: "t", UIBuildHash: "h"}
		},
		func() map[string]string {
			return map[string]string{"tlsFingerprint": "AA:BB", "version": "spoofed", "product": "spoofed"}
		},
	)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, Path, nil))

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["tlsFingerprint"] != "AA:BB" {
		t.Errorf("tlsFingerprint = %q, want AA:BB", got["tlsFingerprint"])
	}
	if got["version"] != "v1" {
		t.Errorf("version = %q, want v1 (an extra must not replace it)", got["version"])
	}
	if got["product"] != "niac" {
		t.Errorf("product = %q, want niac (an extra must not replace it)", got["product"])
	}
}

func TestHandlerMethods(t *testing.T) {
	h := Handler(func() Info { return Info{} }, nil)
	for _, tc := range []struct {
		method string
		want   int
	}{
		{http.MethodGet, http.StatusOK},
		{http.MethodHead, http.StatusOK},
		{http.MethodPost, http.StatusMethodNotAllowed},
		{http.MethodDelete, http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tc.method, Path, nil))
		if rec.Code != tc.want {
			t.Errorf("%s: status = %d, want %d", tc.method, rec.Code, tc.want)
		}
		if tc.want == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: Allow = %q, want \"GET, HEAD\"", tc.method, rec.Header().Get("Allow"))
		}
	}
}

func TestResolve(t *testing.T) {
	vcs := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.9.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "0123456789abcdef"},
			{Key: "vcs.time", Value: "2026-11-01T10:00:00Z"},
		},
	}
	for _, tc := range []struct {
		name string
		in   Info
		bi   *debug.BuildInfo
		want Info
	}{
		{
			name: "stamped version is authoritative",
			in:   Info{Product: "stem", Version: "v1.0.0", UIBuildHash: "h"},
			bi:   vcs,
			want: Info{Product: "stem", Version: "v1.0.0", Commit: Unknown, BuildTime: Unknown, UIBuildHash: "h"},
		},
		{
			name: "unstamped falls back to VCS data",
			bi:   vcs,
			want: Info{Product: Unknown, Version: "v0.9.0", Commit: "0123456", BuildTime: "2026-11-01T10:00:00Z", UIBuildHash: Unknown},
		},
		{
			name: "devel module version is dev",
			bi:   &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}},
			want: Info{Product: Unknown, Version: DefaultVersion, Commit: Unknown, BuildTime: Unknown, UIBuildHash: Unknown},
		},
		{
			name: "no build info",
			want: Info{Product: Unknown, Version: DefaultVersion, Commit: Unknown, BuildTime: Unknown, UIBuildHash: Unknown},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.resolve(tc.bi); got != tc.want {
				t.Errorf("resolve = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestReleaseTrain(t *testing.T) {
	for in, want := range map[string]string{
		"2026-12-01T00:00:00Z": "2026.12",
		Unknown:                Unknown,
		"":                     Unknown,
		"2026":                 Unknown,
	} {
		if got := ReleaseTrain(in); got != want {
			t.Errorf("ReleaseTrain(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStartedAtIsOneComparableForm(t *testing.T) {
	east := time.FixedZone("east", 5*3600)
	at := time.Date(2026, 12, 14, 15, 4, 5, 123456789, east)
	if got, want := StartedAt(at), "2026-12-14T10:04:05.123456789Z"; got != want {
		t.Fatalf("StartedAt = %q, want %q", got, want)
	}
	if StartedAt(at) != StartedAt(at.UTC()) {
		t.Fatal("the same instant must format the same in every zone")
	}

	h := Handler(func() Info { return Info{} }, func() map[string]string {
		return map[string]string{StartedAtKey: StartedAt(at)}
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, Path, nil))
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["startedAt"] != StartedAt(at) {
		t.Fatalf("/__version startedAt = %q", got["startedAt"])
	}
}
