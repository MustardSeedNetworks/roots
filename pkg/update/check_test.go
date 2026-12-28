// SPDX-License-Identifier: BUSL-1.1

package update_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/callout"
	"github.com/MustardSeedNetworks/roots/pkg/release"
	"github.com/MustardSeedNetworks/roots/pkg/update"
)

// releaseServer is a mirror that publishes latest as its newest tag, and
// counts every request it gets.
type releaseServer struct {
	*httptest.Server
	requests atomic.Int64
}

func newReleaseServer(t *testing.T, latest string) *releaseServer {
	t.Helper()
	rs := &releaseServer{}
	rs.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.requests.Add(1)
		if r.URL.Path != "/latest" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(latest + "\n"))
	}))
	t.Cleanup(rs.Close)
	return rs
}

// newChecker returns a checker of rs, claimed or not as setup says, and the
// count of connections its dialer attempted.
func newChecker(t *testing.T, rs *releaseServer, settings update.Settings, setup func() (bool, error)) (*update.Checker, string, *atomic.Int64) {
	t.Helper()
	dir := t.TempDir()
	if err := update.SaveSettings(dir, settings); err != nil {
		t.Fatal(err)
	}
	return newCheckerIn(t, dir, rs, setup)
}

// newCheckerIn is newChecker over an existing data directory. Whatever source
// the settings name, the checker reaches rs, so the default "github" source
// never leaves the test.
func newCheckerIn(t *testing.T, dir string, rs *releaseServer, setup func() (bool, error)) (*update.Checker, string, *atomic.Int64) {
	t.Helper()
	base, ok := rs.Client().Transport.(*http.Transport)
	if !ok {
		t.Fatal("the test server's transport is not an *http.Transport")
	}
	base = base.Clone()
	dials := new(atomic.Int64)
	var d net.Dialer
	base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		return d.DialContext(ctx, network, addr)
	}
	c, err := update.NewChecker(widget, dir, "v0.28.0", setup)
	if err != nil {
		t.Fatal(err)
	}
	c.Transport = base
	c.NewSource = func(_, repository string, client *http.Client) (release.Source, error) {
		return release.ParseSource(rs.URL, repository, client)
	}
	c.Log = slog.New(slog.DiscardHandler)
	c.Now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
	return c, dir, dials
}

// The setup predicate is required: a checker without one cannot be built, so
// it can never silently stop checking.
func TestNewCheckerRequiresTheSetupPredicate(t *testing.T) {
	if _, err := update.NewChecker(widget, t.TempDir(), "v0.28.0", nil); !errors.Is(err, callout.ErrNoPredicate) {
		t.Fatalf("NewChecker without a setup predicate = %v; want ErrNoPredicate", err)
	}
}

func TestCheckerReportsTheNewestRelease(t *testing.T) {
	for _, tc := range []struct {
		name          string
		latest        string
		wantAvailable bool
	}{
		{"newer", "v0.29.0", true},
		{"same", "v0.28.0", false},
		{"older", "v0.27.9", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := newReleaseServer(t, tc.latest)
			c, _, _ := newChecker(t, rs, update.Settings{Mode: update.ModeCheck, Source: rs.URL}, claimed)

			got, err := c.Check(t.Context())
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if got.Available != tc.wantAvailable || got.Running != "0.28.0" {
				t.Fatalf("Check = %+v; want available=%v", got, tc.wantAvailable)
			}
			// A mirror has no release notes page; only GitHub does.
			if got.NotesURL != "" {
				t.Fatalf("NotesURL = %q for a mirror; want none", got.NotesURL)
			}
			if last, ok := c.Last(); !ok || !reflect.DeepEqual(last, got) {
				t.Fatalf("Last = %+v, %v; want the check's result", last, ok)
			}
		})
	}
}

func TestCheckerReportsANetworkFailure(t *testing.T) {
	rs := newReleaseServer(t, "v0.29.0")
	rs.Close()
	c, _, _ := newChecker(t, rs, update.Settings{Mode: update.ModeCheck, Source: rs.URL}, claimed)

	got, err := c.Check(t.Context())
	if err == nil || got.Error == "" || got.Available {
		t.Fatalf("Check with the source down = %+v, %v; want an error and nothing available", got, err)
	}
	if last, ok := c.Last(); !ok || last.Error == "" {
		t.Fatalf("Last = %+v, %v; want the failure recorded for the UI", last, ok)
	}
}

// The callout gate holds at the dialer: before setup is complete, or while
// checking is off, no connection is attempted, whatever the saved source.
// Open, the same checker dials, so the closed cases are not vacuous.
func TestCheckerDialsOnlyThroughAnOpenGate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings func(src string) update.Settings // nil: no file, the default
		setup    func() (bool, error)
		open     bool
	}{
		{name: "default, unclaimed", setup: unclaimed},
		{name: "default, claimed", setup: claimed, open: true},
		{name: "off, claimed", settings: func(src string) update.Settings { return update.Settings{Mode: update.ModeOff, Source: src} }, setup: claimed},
		{name: "on, unclaimed", settings: func(src string) update.Settings { return update.Settings{Mode: update.ModeCheck, Source: src} }, setup: unclaimed},
		{
			name:     "on, setup state unreadable",
			settings: func(src string) update.Settings { return update.Settings{Mode: update.ModeCheck, Source: src} },
			setup:    func() (bool, error) { return true, errors.New("credential store unreadable") },
		},
		{
			name: "on, claimed", settings: func(src string) update.Settings { return update.Settings{Mode: update.ModeCheck, Source: src} },
			setup: claimed, open: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := newReleaseServer(t, "v0.29.0")
			var c *update.Checker
			var dials *atomic.Int64
			if tc.settings == nil {
				c, _, dials = newCheckerIn(t, t.TempDir(), rs, tc.setup)
			} else {
				c, _, dials = newChecker(t, rs, tc.settings(rs.URL), tc.setup)
			}

			for range 3 {
				_, err := c.Check(t.Context())
				if tc.open != (err == nil) || !tc.open && !errors.Is(err, update.ErrCheckOff) {
					t.Fatalf("Check = %v; want open=%v (else ErrCheckOff)", err, tc.open)
				}
			}
			if !tc.open {
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan struct{})
				c.Interval = time.Millisecond
				go func() { c.Run(ctx); close(done) }()
				time.Sleep(20 * time.Millisecond)
				cancel()
				<-done
			}
			if n := dials.Load(); tc.open != (n > 0) {
				t.Fatalf("dialer attempted %d connections; want any=%v", n, tc.open)
			}
			if n := rs.requests.Load(); tc.open != (n > 0) {
				t.Fatalf("the release server got %d requests; want any=%v", n, tc.open)
			}
			if _, ok := c.Last(); ok != tc.open {
				t.Fatalf("Last reports a check: %v; want %v", ok, tc.open)
			}
		})
	}
}

// Turning checking off forgets the last result, so the UI stops offering an
// update it is no longer allowed to look for.
func TestCheckerForgetsWhenTurnedOff(t *testing.T) {
	rs := newReleaseServer(t, "v0.29.0")
	c, dir, _ := newChecker(t, rs, update.Settings{Mode: update.ModeCheck, Source: rs.URL}, claimed)
	if _, err := c.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := update.SaveSettings(dir, update.Settings{Mode: update.ModeOff, Source: rs.URL}); err != nil {
		t.Fatal(err)
	}
	before := rs.requests.Load()
	if _, err := c.Check(t.Context()); !errors.Is(err, update.ErrCheckOff) {
		t.Fatalf("Check after turning off = %v; want ErrCheckOff", err)
	}
	if _, ok := c.Last(); ok || rs.requests.Load() != before {
		t.Fatal("a check after turning off still reported or requested")
	}
}

// Neither a caller that goes nor a switch turned off in the middle is a failed look for a
// release, so neither replaces the last result with one.
func TestCheckThatIsEndedIsNotAFailedOne(t *testing.T) {
	for name, tc := range map[string]struct {
		during func(cancel context.CancelFunc, dir string) error
		limit  time.Duration
		want   error
		kept   bool
		failed bool
	}{
		"the caller goes": {
			func(cancel context.CancelFunc, _ string) error { cancel(); return nil },
			time.Hour, context.Canceled, true, false,
		},
		"the source is too slow for the caller": {
			func(context.CancelFunc, string) error { return context.DeadlineExceeded },
			-1, context.DeadlineExceeded, true, true,
		},
		"updates are switched off": {
			func(_ context.CancelFunc, dir string) error {
				return update.SaveSettings(dir, update.Settings{Mode: update.ModeOff})
			}, time.Hour, update.ErrCheckOff, false, false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			rs := newReleaseServer(t, "v0.29.0")
			c, dir, _ := newChecker(t, rs, update.Settings{Mode: update.ModeCheck, Source: rs.URL}, claimed)
			first, err := c.Check(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), tc.limit)
			defer cancel()
			c.NewSource = func(string, string, *http.Client) (release.Source, error) {
				return nil, errors.Join(errors.New("cut off"), tc.during(cancel, dir))
			}
			if _, err = c.Check(ctx); !errors.Is(err, tc.want) {
				t.Errorf("Check = %v, want %v", err, tc.want)
			}
			last, ok := c.Last()
			if ok != tc.kept || ok && !tc.failed && !reflect.DeepEqual(last, first) || tc.failed != (last.Error != "") {
				t.Errorf("the last result = %+v, %v", last, ok)
			}
		})
	}
}

func TestReleaseNotesOnlyForGitHub(t *testing.T) {
	if got := widget.ReleaseNotesURL(update.DefaultSource, "0.29.0"); got !=
		"https://github.com/MustardSeedNetworks/widget/releases/tag/v0.29.0" {
		t.Fatalf("ReleaseNotesURL = %q", got)
	}
	if got := widget.ReleaseNotesURL("/srv/widget", "0.29.0"); got != "" {
		t.Fatalf("ReleaseNotesURL for a directory = %q; want none", got)
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		candidate, running string
		want               bool
	}{
		{"v0.29.0", "0.28.0", true},
		{"0.28.1", "v0.28.0", true},
		{"1.0.0", "0.99.99", true},
		{"0.28.0", "0.28.0", false},
		{"0.27.99", "0.28.0", false},
		{"0.29.0-rc1", "0.28.0", false},
		{"0.29.0", "dev", false},
	} {
		if got := update.Newer(tc.candidate, tc.running); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v; want %v", tc.candidate, tc.running, got, tc.want)
		}
	}
}

// notesSource publishes notes the way GitHub does, fetching through the
// checker's client so the dialer sees every request.
type notesSource struct {
	release.Source
	client *http.Client
	url    string
}

func (s notesSource) NotesBetween(ctx context.Context, from, to string) ([]release.Notes, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url+"/latest", nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close()
	return []release.Notes{{Tag: to, Body: "since " + from}}, nil
}

// The changelog passes the same gate as the check, at the dialer.
func TestChangelogDialsOnlyThroughAnOpenGate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings *update.Settings // nil: no file, the default
		setup    func() (bool, error)
		open     bool
	}{
		{name: "default, unclaimed", setup: unclaimed},
		{name: "off, claimed", settings: &update.Settings{Mode: update.ModeOff}, setup: claimed},
		{name: "check, unclaimed", settings: &update.Settings{Mode: update.ModeCheck}, setup: unclaimed},
		{name: "default, claimed", setup: claimed, open: true},
		{name: "automatic, claimed", settings: &update.Settings{Mode: update.ModeAutomatic}, setup: claimed, open: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rs := newReleaseServer(t, "v0.29.0")
			dir := t.TempDir()
			if tc.settings != nil {
				if err := update.SaveSettings(dir, *tc.settings); err != nil {
					t.Fatal(err)
				}
			}
			c, _, dials := newCheckerIn(t, dir, rs, tc.setup)
			c.NewSource = func(_, repository string, client *http.Client) (release.Source, error) {
				src, err := release.ParseSource(rs.URL, repository, client)
				return notesSource{Source: src, client: client, url: rs.URL}, err
			}
			got, err := c.Changelog(t.Context(), "0.30.0")
			if tc.open {
				if err != nil || len(got) != 1 || got[0].Tag != "v0.30.0" || got[0].Body != "since v0.28.0" {
					t.Fatalf("Changelog = %+v, %v", got, err)
				}
			} else if !errors.Is(err, update.ErrCheckOff) {
				t.Fatalf("Changelog = %v; want ErrCheckOff", err)
			}
			if n := dials.Load(); tc.open != (n > 0) {
				t.Fatalf("dialer attempted %d connections; want any=%v", n, tc.open)
			}
		})
	}
}

func TestChangelogRefusesWhatItCannotList(t *testing.T) {
	rs := newReleaseServer(t, "v0.29.0")
	c, _, dials := newChecker(t, rs, update.Settings{Mode: update.ModeCheck, Source: rs.URL}, claimed)
	for _, target := range []string{"0.28.0", "v0.27.9", "latest"} {
		if _, err := c.Changelog(t.Context(), target); !errors.Is(err, update.ErrNotNewer) {
			t.Errorf("Changelog(%q) = %v; want ErrNotNewer", target, err)
		}
	}
	if dials.Load() != 0 {
		t.Fatal("a target that is not newer still dialed")
	}
	if _, err := c.Changelog(t.Context(), "0.29.0"); !errors.Is(err, release.ErrNoNotes) {
		t.Fatalf("Changelog from a mirror = %v; want release.ErrNoNotes", err)
	}
}
