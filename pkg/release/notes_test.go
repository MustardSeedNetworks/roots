// SPDX-License-Identifier: BUSL-1.1

package release

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// githubReleases serves pages of the GitHub release list, newest first, and
// counts the requests.
func githubReleases(t *testing.T, releases []githubRelease) (*httpSource, *atomic.Int64) {
	t.Helper()
	requests := new(atomic.Int64)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/repos/o/r/releases" || r.URL.Query().Get("per_page") != strconv.Itoa(notesPerPage) {
			http.NotFound(w, r)
			return
		}
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || page < 1 {
			http.Error(w, "bad page", http.StatusBadRequest)
			return
		}
		start := min((page-1)*notesPerPage, len(releases))
		end := min(start+notesPerPage, len(releases))
		_ = json.NewEncoder(w).Encode(releases[start:end])
	}))
	t.Cleanup(srv.Close)
	return &httpSource{client: srv.Client(), latestURL: srv.URL + "/repos/o/r/releases/latest", githubAPI: true}, requests
}

func rel(tag string) githubRelease {
	return githubRelease{TagName: tag, Body: "notes for " + tag, PublishedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
}

func tags(notes []Notes) string {
	out := make([]string, len(notes))
	for i, n := range notes {
		out[i] = n.Tag
	}
	return strings.Join(out, ",")
}

func TestNotesBetween(t *testing.T) {
	draft, pre := rel("v0.31.0"), rel("v0.30.1")
	draft.Draft, pre.Prerelease = true, true
	base := []githubRelease{
		rel("v0.32.0"), draft, rel("v0.30.2"), pre, rel("v1.0.0-rc1"), rel("v0.30.0"),
		rel("v0.29.1"), rel("v0.29.0"), rel("v0.28.0"),
	}
	for _, tc := range []struct {
		name     string
		releases []githubRelease
		from, to string
		want     string
		maxReqs  int64
	}{
		{name: "between", releases: base, from: "v0.29.0", to: "v0.30.2", want: "v0.30.2,v0.30.0,v0.29.1", maxReqs: 1},
		{name: "up to the newest", releases: base, from: "v0.30.0", to: "v0.32.0", want: "v0.32.0,v0.30.2", maxReqs: 1},
		{name: "nothing newer", releases: base, from: "v0.32.0", to: "v0.32.0", want: "", maxReqs: 1},
		{
			name: "stops once past the installed version", releases: pages(250), from: "v0.200.0", to: "v0.249.0",
			want: tagRange(249, 201), maxReqs: 1,
		},
		{name: "follows pages", releases: pages(250), from: "v0.10.0", to: "v0.12.0", want: "v0.12.0,v0.11.0", maxReqs: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src, requests := githubReleases(t, tc.releases)
			got, err := NotesBetween(t.Context(), src, tc.from, tc.to)
			if err != nil {
				t.Fatal(err)
			}
			if tags(got) != tc.want {
				t.Fatalf("NotesBetween(%s, %s) = %s; want %s", tc.from, tc.to, tags(got), tc.want)
			}
			if n := requests.Load(); n > tc.maxReqs {
				t.Fatalf("made %d requests; want at most %d", n, tc.maxReqs)
			}
			for _, n := range got {
				if n.Body != "notes for "+n.Tag || n.PublishedAt.IsZero() || n.Truncated {
					t.Fatalf("notes = %+v", n)
				}
			}
		})
	}
}

// pages is n releases, v0.<n-1>.0 down to v0.0.0, newest first.
func pages(n int) []githubRelease {
	out := make([]githubRelease, n)
	for i := range out {
		out[i] = rel(fmt.Sprintf("v0.%d.0", n-1-i))
	}
	return out
}

func tagRange(hi, lo int) string {
	var out []string
	for v := hi; v >= lo; v-- {
		out = append(out, fmt.Sprintf("v0.%d.0", v))
	}
	return strings.Join(out, ",")
}

// The notes are the source's text, so a long body is cut on a rune boundary
// and invalid UTF-8 is replaced.
func TestNotesAreCapped(t *testing.T) {
	long := rel("v0.30.0")
	long.Body = strings.Repeat("a", MaxNotesBytes-1) + "é" + "tail"
	broken := rel("v0.29.1")
	broken.Body = "ok\xffok"
	src, _ := githubReleases(t, []githubRelease{long, broken, rel("v0.29.0")})
	got, err := NotesBetween(t.Context(), src, "v0.29.0", "v0.30.0")
	if err != nil || len(got) != 2 {
		t.Fatalf("NotesBetween = %+v, %v", got, err)
	}
	if !got[0].Truncated || len(got[0].Body) != MaxNotesBytes-1 {
		t.Fatalf("long body: truncated=%v len=%d; want cut before the split rune", got[0].Truncated, len(got[0].Body))
	}
	if got[1].Body != "ok\uFFFDok" {
		t.Fatalf("broken body = %q", got[1].Body)
	}
}

func TestNotesBetweenWithoutNotes(t *testing.T) {
	mirror := &httpSource{latestURL: "https://mirror.invalid/latest"}
	for name, src := range map[string]Source{"mirror": mirror, "directory": dirSource(t.TempDir())} {
		if _, err := NotesBetween(t.Context(), src, "v0.1.0", "v0.2.0"); !errors.Is(err, ErrNoNotes) {
			t.Errorf("%s: NotesBetween = %v; want ErrNoNotes", name, err)
		}
	}
	src, requests := githubReleases(t, nil)
	for _, bad := range [][2]string{{"0.1.0", "v0.2.0"}, {"v0.1.0", "latest"}} {
		if _, err := NotesBetween(t.Context(), src, bad[0], bad[1]); err == nil {
			t.Errorf("NotesBetween(%q, %q) = nil error; want the tag refused", bad[0], bad[1])
		}
	}
	if requests.Load() != 0 {
		t.Fatal("a refused tag still made a request")
	}
}

func TestNotesBetweenRefusesAnOversizedPage(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + strings.Repeat(" ", maxNotesPageBytes) + "]"))
	}))
	t.Cleanup(srv.Close)
	src := &httpSource{client: srv.Client(), latestURL: srv.URL + "/latest", githubAPI: true}
	if _, err := NotesBetween(t.Context(), src, "v0.1.0", "v0.2.0"); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("NotesBetween = %v; want the page refused", err)
	}
}
