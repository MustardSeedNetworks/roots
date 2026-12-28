// SPDX-License-Identifier: BUSL-1.1

package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// stubFinder answers as if running lists the products up, and records each
// probe's host.
type stubFinder struct {
	mu      sync.Mutex
	running map[string]uint16
	hosts   []string
	calls   int
}

func (s *stubFinder) find(_ context.Context, p Product, host string) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.hosts = append(s.hosts, host)
	port, ok := s.running[p.Name]
	if !ok {
		return Instance{}, ErrNotRunning
	}
	return Instance{Product: p.Name, DisplayName: p.DisplayName, Port: port, Version: "v1"}, nil
}

func newTestDirectory(t *testing.T, self string, f func(context.Context, Product, string) (Instance, error)) (*Directory, *time.Time) {
	t.Helper()
	d, err := NewDirectory(self)
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return clock }
	d.find = f
	return d, &clock
}

func TestSiblingsListsOthersInTableOrder(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{Seed: 8443, Trellis: 8450, Stem: 8444}}
	d, _ := newTestDirectory(t, Seed, stub.find)

	got, err := d.Siblings(t.Context(), "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(got))
	for _, s := range got {
		names = append(names, s.Product)
	}
	if !slices.Equal(names, []string{Stem, Trellis}) {
		t.Fatalf("siblings = %v, want [stem trellis] (self excluded, niac not running)", names)
	}
	if got[1].Port != 8450 {
		t.Errorf("trellis port = %d, want the fallback 8450", got[1].Port)
	}
	if stub.calls != len(table)-1 {
		t.Errorf("probed %d products, want %d (never self)", stub.calls, len(table)-1)
	}
}

func TestSiblingsCache(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{Stem: 8444}}
	d, clock := newTestDirectory(t, Seed, stub.find)
	perRound := len(table) - 1

	for range 3 {
		if _, err := d.Siblings(t.Context(), "192.0.2.20"); err != nil {
			t.Fatal(err)
		}
	}
	if stub.calls != perRound {
		t.Fatalf("three lookups inside the TTL probed %d times, want one round (%d)", stub.calls, perRound)
	}

	if _, err := d.Siblings(t.Context(), "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	if stub.calls != 2*perRound {
		t.Fatalf("a different host reused another host's answer")
	}

	delete(stub.running, Stem)
	*clock = clock.Add(SiblingsTTL)
	got, err := d.Siblings(t.Context(), "192.0.2.20")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 || stub.calls != 3*perRound {
		t.Fatalf("after the TTL: siblings %v, %d probes; want a fresh, empty answer", got, stub.calls)
	}
	if _, stale := d.cache["192.0.2.10"]; stale {
		t.Error("an expired host entry was kept")
	}
}

func TestSiblingsDoesNotCacheAFailure(t *testing.T) {
	boom := errors.New("cancelled mid-probe")
	failing := true
	stub := &stubFinder{running: map[string]uint16{Stem: 8444}}
	d, _ := newTestDirectory(t, Seed, func(ctx context.Context, p Product, host string) (Instance, error) {
		if failing {
			return Instance{}, boom
		}
		return stub.find(ctx, p, host)
	})
	if _, err := d.Siblings(t.Context(), "127.0.0.1"); !errors.Is(err, boom) {
		t.Fatalf("Siblings = %v, want the probe error", err)
	}
	failing = false
	if got, err := d.Siblings(t.Context(), "127.0.0.1"); err != nil || len(got) != 1 {
		t.Fatalf("Siblings after a failure = %v, %v; want a fresh answer", got, err)
	}
}

func TestSiblingsLeavesOutAnUnverifiedProduct(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{NIAC: 8445}}
	d, _ := newTestDirectory(t, Seed, func(ctx context.Context, p Product, host string) (Instance, error) {
		if p.Name == Stem {
			return Instance{}, ErrUnverified
		}
		return stub.find(ctx, p, host)
	})
	for _, host := range []string{"192.0.2.10", "127.0.0.1"} {
		got, err := d.Siblings(t.Context(), host)
		if err != nil || len(got) != 1 || got[0].Product != NIAC {
			t.Fatalf("on %s: %+v, %v; want only niac (stem unverified, not an error)", host, got, err)
		}
	}
}

func TestNewDirectoryRejectsUnknownProduct(t *testing.T) {
	if _, err := NewDirectory("nope"); err == nil {
		t.Fatal("NewDirectory accepted a product outside the table")
	}
}

func serveSiblings(t *testing.T, d *Directory, local net.Addr, method string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	var logs strings.Builder
	req := httptest.NewRequestWithContext(t.Context(), method, SiblingsPath, nil)
	if local != nil {
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, local))
	}
	rec := httptest.NewRecorder()
	d.Handler(slog.New(slog.NewTextHandler(&logs, nil))).ServeHTTP(rec, req)
	return rec, logs.String()
}

func TestHandlerProbesTheRequestsAddress(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{NIAC: 8447}}
	d, _ := newTestDirectory(t, Stem, stub.find)

	rec, _ := serveSiblings(t, d, &net.TCPAddr{IP: net.ParseIP("192.0.2.10"), Port: 8444}, http.MethodGet)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("siblings response is cacheable")
	}
	var body struct {
		Siblings []Instance `json:"siblings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := []Instance{{Product: NIAC, DisplayName: "NIAC", Port: 8447, Version: "v1"}}
	if !slices.Equal(body.Siblings, want) {
		t.Errorf("siblings = %+v, want %+v", body.Siblings, want)
	}
	for _, h := range stub.hosts {
		if h != "192.0.2.10" {
			t.Fatalf("probed host %q, want the request's local address 192.0.2.10", h)
		}
	}
}

func TestHandlerEdges(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{Seed: 8443}}
	d, _ := newTestDirectory(t, Stem, stub.find)

	rec, logs := serveSiblings(t, d, nil, http.MethodGet)
	if rec.Code != http.StatusInternalServerError || !strings.Contains(logs, "no local address") {
		t.Errorf("no local address: status %d, log %q, want 500 and the cause", rec.Code, logs)
	}
	rec, _ = serveSiblings(t, d, &net.TCPAddr{IP: net.ParseIP("fe80::1"), Zone: "en0", Port: 8444}, http.MethodGet)
	if rec.Code != http.StatusOK || rec.Body.String() != "{\"siblings\":[]}\n" || stub.calls != 0 {
		t.Errorf("zoned link-local: %d %q after %d probes, want an empty list and no probe", rec.Code, rec.Body.String(), stub.calls)
	}
	if rec, _ = serveSiblings(t, d, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, http.MethodPost); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d, want 405", rec.Code)
	}

	failing, _ := newTestDirectory(t, Stem, func(context.Context, Product, string) (Instance, error) {
		return Instance{}, errors.New("no trust store")
	})
	rec, logs = serveSiblings(t, failing, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)}, http.MethodGet)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(logs, "no trust store") ||
		strings.Contains(rec.Body.String(), "no trust store") {
		t.Errorf("probe failure: status %d, body %q, log %q, want 503 and the cause in the log only", rec.Code, rec.Body, logs)
	}
}

// A sibling bound only to IPv4 loopback (trellis's default) is listed for a
// local browser whichever loopback family its request arrived on, and not for
// a request on another address of the machine.
func TestLoopbackOnlySibling(t *testing.T) {
	port := product(t, Trellis, "v2") // httptest binds 127.0.0.1 only
	client := trusting(t)
	d, _ := newTestDirectory(t, Seed, func(ctx context.Context, p Product, host string) (Instance, error) {
		if p.Name != Trellis {
			return Instance{}, ErrNotRunning
		}
		return find(ctx, client, host, p, []uint16{port})
	})

	for _, host := range []string{"127.0.0.1", "::1", "localhost"} {
		got, err := d.Siblings(t.Context(), host)
		if err != nil || len(got) != 1 || got[0].Port != port {
			t.Fatalf("on %s: %+v, %v; want trellis on %d", host, got, err, port)
		}
	}
	other, err := d.Siblings(t.Context(), "192.0.2.10")
	if err != nil || len(other) != 0 {
		t.Fatalf("on another address: %+v, %v; want no siblings", other, err)
	}
}

func TestLoopbackProbesBothFamiliesAndSharesTheCache(t *testing.T) {
	stub := &stubFinder{running: map[string]uint16{Stem: 8444}}
	d, _ := newTestDirectory(t, Seed, stub.find)
	if _, err := d.Siblings(t.Context(), "::1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Siblings(t.Context(), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if stub.calls != 2*(len(table)-1) {
		t.Fatalf("%d probes, want one round over both families (%d)", stub.calls, 2*(len(table)-1))
	}
	hosts := map[string]bool{}
	for _, h := range stub.hosts {
		hosts[h] = true
	}
	if !hosts["127.0.0.1"] || !hosts["::1"] || len(hosts) != 2 {
		t.Fatalf("probed hosts %v, want 127.0.0.1 and ::1", hosts)
	}
}
