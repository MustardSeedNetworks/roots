// SPDX-License-Identifier: BUSL-1.1

package release

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// everyFetch is each kind of file a source is asked for.
var everyFetch = map[string]func(context.Context, Source, string) error{
	"release list": func(ctx context.Context, src Source, _ string) error {
		_, err := src.Latest(ctx)
		return err
	},
	"release notes": func(ctx context.Context, src Source, _ string) error {
		_, err := NotesBetween(ctx, src, "v0.1.0", "v0.2.0")
		return err
	},
	"checksums":  fetchFile(ChecksumsAsset),
	"provenance": fetchFile(stemPolicy().ProvenanceAsset),
	"package":    fetchFile(fixtureDeb),
}

// goSilent says nothing more until the client is gone. The answer it began then
// has no proper end.
func goSilent(r *http.Request) {
	<-r.Context().Done()
	panic(http.ErrAbortHandler)
}

func fetchFile(name string) func(context.Context, Source, string) error {
	return func(ctx context.Context, src Source, dir string) error {
		return download(ctx, src, "v0.2.0", name, filepath.Join(dir, name))
	}
}

// eachFetch runs test for every fetch over HTTP/1.1 and HTTP/2, on a clock that
// jumps ahead when everything waits.
func eachFetch(t *testing.T, answer http.HandlerFunc, test func(t *testing.T, fetch func(context.Context) error)) {
	t.Helper()
	for name, fetch := range everyFetch {
		for _, http2 := range []bool{false, true} {
			protocol := "HTTP/1.1"
			if http2 {
				protocol = "HTTP/2"
			}
			t.Run(name+" "+protocol, func(t *testing.T) {
				dir := t.TempDir()
				synctest.Test(t, func(t *testing.T) {
					srv := httptest.NewTestServer(t, answer)
					srv.EnableHTTP2 = http2
					src := &httpSource{
						client: srv.Client(), base: "https://mirror.example.com", githubAPI: true,
						latestURL: "https://mirror.example.com/releases/latest",
					}
					test(t, func(ctx context.Context) error { return fetch(ctx, src, dir) })
				})
			})
		}
	}
}

func assertStalled(t *testing.T, err error, after, want time.Duration) {
	t.Helper()
	if !errors.Is(err, ErrStalled) || !strings.Contains(err.Error(), "the download stalled: the server sent nothing for 2m0s") {
		t.Errorf("fetch = %v, want a stall", err)
	}
	if after != want {
		t.Errorf("given up after %s, want %s", after, want)
	}
}

func TestASourceThatNeverAnswersIsGivenUp(t *testing.T) {
	silent := func(_ http.ResponseWriter, r *http.Request) { goSilent(r) }
	eachFetch(t, silent, func(t *testing.T, fetch func(context.Context) error) {
		start := time.Now()
		err := fetch(t.Context())
		assertStalled(t, err, time.Since(start), 2*time.Minute)
	})
}

func TestADownloadThatStopsHalfwayIsGivenUp(t *testing.T) {
	stops := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		for range 5 {
			_, _ = io.WriteString(w, strings.Repeat(" ", 100))
			_ = http.NewResponseController(w).Flush()
			time.Sleep(time.Minute)
		}
		goSilent(r)
	}
	eachFetch(t, stops, func(t *testing.T, fetch func(context.Context) error) {
		start := time.Now()
		err := fetch(t.Context())
		assertStalled(t, err, time.Since(start), 6*time.Minute)
	})
}

// A slow source that keeps sending is never given up, however long it takes.
func TestASlowDownloadSucceeds(t *testing.T) {
	const pieces, pause = 60, 110 * time.Second
	list, notes := `{"tag_name":"v0.2.0"}`, `[{"tag_name":"v0.2.0"},{"tag_name":"v0.1.0"}]`
	slow := func(w http.ResponseWriter, r *http.Request) {
		body := strings.Repeat("0123456789", 6)
		switch {
		case strings.HasSuffix(r.URL.Path, "/latest"):
			body = list
		case strings.HasSuffix(r.URL.Path, "/releases"):
			body = notes
		}
		body = strings.Repeat(" ", pieces-len(body)) + body
		for i := range pieces {
			_, _ = io.WriteString(w, body[i:i+1])
			_ = http.NewResponseController(w).Flush()
			time.Sleep(pause)
		}
	}
	eachFetch(t, slow, func(t *testing.T, fetch func(context.Context) error) {
		start := time.Now()
		if err := fetch(t.Context()); err != nil {
			t.Errorf("fetch = %v", err)
		}
		if took := time.Since(start); took != pieces*pause {
			t.Errorf("took %s, want %s", took, pieces*pause)
		}
	})
}

// The time the reader spends between two reads is not the source's.
func TestASlowReaderIsNotAStall(t *testing.T) {
	want := bytes.Repeat([]byte("package"), 1<<16)
	synctest.Test(t, func(t *testing.T) {
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(want) }))
		src := &httpSource{client: srv.Client(), base: "https://mirror.example.com"}
		body, err := src.Open(t.Context(), "v0.2.0", fixtureDeb)
		if err != nil {
			t.Fatal(err)
		}
		defer body.Close()
		first := make([]byte, 10)
		if _, err = io.ReadFull(body, first); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Hour)
		rest, err := io.ReadAll(body)
		if err != nil || !bytes.Equal(append(first, rest...), want) {
			t.Errorf("read %d bytes, %v; want %d", len(first)+len(rest), err, len(want))
		}
	})
}

// A caller that gives up first, by an interrupt or a deadline, gets its own error.
func TestTheCallersEndIsNotAStall(t *testing.T) {
	starts := func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()
		goSilent(r)
	}
	silent := func(_ http.ResponseWriter, r *http.Request) { goSilent(r) }
	for _, answer := range []http.HandlerFunc{silent, starts} {
		eachFetch(t, answer, func(t *testing.T, fetch func(context.Context) error) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			if err := fetch(ctx); !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrStalled) {
				t.Errorf("past the deadline: %v", err)
			}
		})
	}
}

// What a stalled download left is no asset: the next attempt has a folder of its own.
func TestFetchReportsTheStall(t *testing.T) {
	dir := t.TempDir()
	verifier := mustVerifier(t, stemPolicy())
	synctest.Test(t, func(t *testing.T) {
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, fixtureDeb) {
				_, _ = io.WriteString(w, "the package")
				return
			}
			goSilent(r)
		}))
		src := &httpSource{client: srv.Client(), base: "https://u:t0ken@" + "mirror.example.com"}
		path, err := verifier.Fetch(t.Context(), src, fixtureTag, fixtureDeb, dir)
		if path != "" || !errors.Is(err, ErrStalled) || strings.Contains(err.Error(), "t0ken") {
			t.Errorf("Fetch = %q, %v; want a stall without the credentials", path, err)
		}
	})
	if _, err := os.Stat(filepath.Join(dir, ChecksumsAsset)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Fetch went on after the stall: %v", err)
	}
}
