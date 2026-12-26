// SPDX-License-Identifier: BUSL-1.1

package sse_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
	"github.com/MustardSeedNetworks/roots/pkg/sse"
)

// page is a browser's end inside a synctest bubble. While stalled it takes
// nothing, as a computer that went to sleep does, and a write then waits for
// its deadline.
type page struct {
	mu       sync.Mutex
	header   http.Header
	got      strings.Builder
	deadline time.Time
	stalled  chan struct{}
}

func newPage() *page { return &page{header: make(http.Header)} }

func (p *page) Header() http.Header                 { return p.header }
func (*page) WriteHeader(int)                       {}
func (*page) FlushError() error                     { return nil }
func (p *page) SetWriteDeadline(at time.Time) error { p.deadline = at; return nil }

func (p *page) Write(b []byte) (int, error) {
	p.mu.Lock()
	stalled := p.stalled
	p.mu.Unlock()
	if !time.Now().Before(p.deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	if stalled != nil {
		select {
		case <-stalled:
		case <-time.After(time.Until(p.deadline)):
			return 0, os.ErrDeadlineExceeded
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.got.Write(b)
}

func (p *page) stall() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stalled = make(chan struct{})
}

func (p *page) read() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.got.String()
}

func newServer() *sse.Server { return sse.NewServer(slog.New(slog.DiscardHandler)) }

func allowed(context.Context) (bool, error) { return true, nil }

func all(e sse.Event) (sse.Event, bool) { return e, true }

func event(t *testing.T, name string, payload any) sse.Event {
	t.Helper()
	e, err := sse.NewEvent(name, payload)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// open serves a stream to p in the background; the channel gives Serve's
// answer once the stream has ended.
func open(ctx context.Context, s *sse.Server, p http.ResponseWriter, topic *sse.Topic[sse.Event], stream sse.Stream) <-chan error {
	if stream.Allowed == nil {
		stream.Allowed = allowed
	}
	if stream.Holder == "" {
		stream.Holder = "someone"
	}
	done := make(chan error, 1)
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
	go func() { done <- sse.Serve(s, p, r, topic, all, stream) }()
	return done
}

func hasEnded(done <-chan error) bool { return len(done) > 0 }

func wait(t *testing.T, done <-chan error) {
	t.Helper()
	if err := <-done; err != nil {
		t.Errorf("Serve = %v", err)
	}
}

func TestNewEvent(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "a\nb", "a\rb"} {
		if _, err := sse.NewEvent(name, 1); err == nil {
			t.Errorf("name %q was accepted", name)
		}
	}
	if _, err := sse.NewEvent("job", make(chan int)); err == nil {
		t.Error("a payload that is no JSON was accepted")
	}
}

func TestStream_SendsACommentTheFirstEventsAndThenWhatIsPublished(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewTopic[sse.Event](), newPage()
		first := event(t, "state", "now")
		during := event(t, "job", "published while the state was read")
		open(t.Context(), s, p, topic, sse.Stream{First: func() []sse.Event {
			topic.Publish(during)
			return []sse.Event{first}
		}})
		synctest.Wait()
		topic.Publish(event(t, "job", map[string]string{"text": "two\nlines"}))
		synctest.Wait()
		want := ":\n\n" +
			"event: state\ndata: \"now\"\n\n" +
			"event: job\ndata: \"published while the state was read\"\n\n" +
			"event: job\ndata: {\"text\":\"two\\nlines\"}\n\n"
		if got := p.read(); got != want {
			t.Errorf("got %q\nwant %q", got, want)
		}
		if got := p.header.Get("Content-Type"); got != "text/event-stream" {
			t.Errorf("Content-Type = %q", got)
		}
		time.Sleep(3 * sse.Heartbeat)
		synctest.Wait()
		if got := p.read(); got != want+":\n\n:\n\n:\n\n" {
			t.Errorf("after three heartbeats: %q", got)
		}
		s.Close()
	})
}

func TestPick_ChoosesPerStream(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		type packet struct {
			session     string
			full, short sse.Event
		}
		s, topic := newServer(), sse.NewTopic[packet]()
		serve := func(pick func(packet) (sse.Event, bool)) *page {
			p := newPage()
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			go func() { _ = sse.Serve(s, p, r, topic, pick, sse.Stream{Holder: "someone", Allowed: allowed}) }()
			return p
		}
		full := serve(func(p packet) (sse.Event, bool) { return p.full, p.session == "a" })
		short := serve(func(p packet) (sse.Event, bool) { return p.short, p.session == "a" })
		other := serve(func(p packet) (sse.Event, bool) { return p.full, p.session == "b" })
		synctest.Wait()
		topic.Publish(packet{session: "a", full: event(t, "packet", "secret"), short: event(t, "packet", "***")})
		synctest.Wait()
		for name, c := range map[string]struct {
			page *page
			want string
		}{
			"full":  {full, ":\n\nevent: packet\ndata: \"secret\"\n\n"},
			"short": {short, ":\n\nevent: packet\ndata: \"***\"\n\n"},
			"other": {other, ":\n\n"},
		} {
			if got := c.page.read(); got != c.want {
				t.Errorf("%s: got %q, want %q", name, got, c.want)
			}
		}
		s.Close()
	})
}

func TestStream_EndsAtOnceWithTheSession(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewTopic[sse.Event](), newPage()
		ended := make(chan struct{})
		done := open(t.Context(), s, p, topic, sse.Stream{Holder: "one", Ended: ended})
		synctest.Wait()
		before := time.Now()
		close(ended)
		// What comes with the end is not sent any more.
		topic.Publish(event(t, "job", 1))
		wait(t, done)
		if took := time.Since(before); took != 0 {
			t.Errorf("the stream outlived its session by %v", took)
		}
		if s.Streams() != 0 || topic.Streams() != 0 {
			t.Errorf("%d streams and %d subscribers left", s.Streams(), topic.Streams())
		}
	})
}

// Events queued behind a slow write are not sent once the session has ended.
func TestStream_SendsNothingMoreAfterTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewTopic[sse.Event](), newPage()
		ended := make(chan struct{})
		done := open(t.Context(), s, p, topic, sse.Stream{Ended: ended})
		synctest.Wait()
		p.stall()
		for i := range 10 {
			topic.Publish(event(t, "job", i))
		}
		synctest.Wait()
		close(ended)
		close(p.stalled)
		wait(t, done)
		if got, want := p.read(), ":\n\nevent: job\ndata: 0\n\n"; got != want {
			t.Errorf("got %q, want only the event being written", got)
		}
	})
}

func TestStream_EndsAtTheHeartbeatWhenNoLongerAllowed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewTopic[sse.Event](), newPage()
		var refused atomic.Bool
		done := open(t.Context(), s, p, topic, sse.Stream{Allowed: func(context.Context) (bool, error) { return !refused.Load(), nil }})
		time.Sleep(sse.Heartbeat + time.Second)
		refused.Store(true)
		time.Sleep(sse.Heartbeat - 2*time.Second)
		synctest.Wait()
		if hasEnded(done) {
			t.Fatal("ended before the heartbeat")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if !hasEnded(done) {
			t.Error("still open after the heartbeat")
		}
	})
}

var errLocked = errors.New("database is locked")

func untilCancelled(ctx context.Context) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

// TestStream_OutlastsOneCheckWithoutAnAnswer: a database that is locked for a
// moment ends nothing; one that stays locked does, and the log says why.
func TestStream_OutlastsOneCheckWithoutAnAnswer(t *testing.T) {
	t.Parallel()
	locked := func(context.Context) (bool, error) { return false, errLocked }
	for name, unknown := range map[string]func(context.Context) (bool, error){
		"locked": locked, "no answer in time": untilCancelled,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var log strings.Builder
				s := sse.NewServer(slog.New(slog.NewTextHandler(&log, nil)))
				asked := 0
				// Asked at the start and then every heartbeat.
				answers := []func(context.Context) (bool, error){allowed, unknown, allowed, unknown, unknown}
				done := open(t.Context(), s, newPage(), sse.NewTopic[sse.Event](), sse.Stream{
					Allowed: func(ctx context.Context) (bool, error) {
						asked++
						return answers[asked-1](ctx)
					},
				})
				time.Sleep(3*sse.Heartbeat + sse.CheckTimeout + time.Second)
				synctest.Wait()
				if hasEnded(done) {
					t.Fatal("ended before two unknown answers in a row")
				}
				time.Sleep(sse.Heartbeat)
				synctest.Wait()
				if !hasEnded(done) {
					t.Fatal("not ended after two unknown answers in a row")
				}
				wait(t, done)
				if got := log.String(); strings.Count(got, "level=WARN") != 1 || !strings.Contains(got, "error=") {
					t.Errorf("log = %q, want one warning with the reason", got)
				}
			})
		})
	}
}

// A check that hangs, whatever its context says, holds up neither the events
// nor the end of the session.
func TestStream_GoesOnWhileACheckHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewTopic[sse.Event](), newPage()
		ended, hang := make(chan struct{}), make(chan struct{})
		first := true
		done := open(t.Context(), s, p, topic, sse.Stream{Ended: ended, Allowed: func(context.Context) (bool, error) {
			if !first {
				<-hang
			}
			first = false
			return true, nil
		}})
		time.Sleep(sse.Heartbeat)
		synctest.Wait()
		topic.Publish(event(t, "job", 1))
		synctest.Wait()
		if got := p.read(); !strings.HasSuffix(got, "event: job\ndata: 1\n\n") {
			t.Errorf("the event is held up: %q", got)
		}
		before := time.Now()
		close(ended)
		wait(t, done)
		if took := time.Since(before); took != 0 {
			t.Errorf("the end is held up by %v", took)
		}
		close(hang)
	})
}

func TestServe_RefusesBeforeWriting(t *testing.T) {
	t.Parallel()
	gone := make(chan struct{})
	close(gone)
	down := newServer()
	down.Close()
	down.Close()
	for name, c := range map[string]struct {
		server *sse.Server
		stream sse.Stream
		want   apierr.Code
	}{
		"session ended meanwhile": {newServer(), sse.Stream{Ended: gone, Allowed: allowed}, apierr.Unauthenticated},
		"no longer allowed": {
			newServer(), sse.Stream{Allowed: func(context.Context) (bool, error) { return false, nil }}, apierr.Unauthenticated,
		},
		"nobody can tell": {
			newServer(), sse.Stream{Allowed: func(context.Context) (bool, error) { return false, errLocked }}, apierr.Unavailable,
		},
		"shutting down": {down, sse.Stream{Allowed: allowed}, apierr.Unavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPage()
			err := <-open(t.Context(), c.server, p, sse.NewTopic[sse.Event](), c.stream)
			if e, ok := apierr.As(err); !ok || e.Code != c.want {
				t.Errorf("Serve = %v, want %s", err, c.want)
			}
			if p.read() != "" || len(p.header) != 0 {
				t.Errorf("wrote %q and %v first", p.read(), p.header)
			}
			if c.server.Streams() != 0 {
				t.Error("the refused stream still counts")
			}
		})
	}
}

func TestServe_RefusesAStreamWiredWrongly(t *testing.T) {
	t.Parallel()
	for name, stream := range map[string]sse.Stream{
		"no holder": {Allowed: allowed}, "nobody to ask": {Holder: "one"},
	} {
		p := newPage()
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		err := sse.Serve(newServer(), p, r, sse.NewTopic[sse.Event](), all, stream)
		if _, ok := apierr.As(err); err == nil || ok || p.read() != "" {
			t.Errorf("%s: %v after writing %q, want an error that is a 500", name, err, p.read())
		}
	}
}

func TestServe_DoesNotWaitForACheckThatHangs(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		hang := make(chan struct{})
		start := time.Now()
		err := <-open(t.Context(), newServer(), newPage(), sse.NewTopic[sse.Event](), sse.Stream{
			Allowed: func(context.Context) (bool, error) { <-hang; return true, nil },
		})
		if e, ok := apierr.As(err); !ok || e.Code != apierr.Unavailable || time.Since(start) != sse.CheckTimeout {
			t.Errorf("Serve = %v after %v, want %s after %v", err, time.Since(start), apierr.Unavailable, sse.CheckTimeout)
		}
		close(hang)
	})
}

// A shutdown while the sign-in is being checked is no end of the session.
func TestServe_ShutdownDuringTheFirstCheck(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := newServer()
		done := open(t.Context(), s, newPage(), sse.NewTopic[sse.Event](), sse.Stream{Allowed: untilCancelled})
		synctest.Wait()
		s.Close()
		if e, ok := apierr.As(<-done); !ok || e.Code != apierr.Unavailable {
			t.Errorf("Serve = %v, want %s", e, apierr.Unavailable)
		}
	})
}

// A middleware that hides the connection's deadlines is found by the first
// request, not by a stream that breaks minutes later.
func TestServe_RefusesAWriterWithoutDeadlines(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	err := <-open(t.Context(), newServer(), w, sse.NewTopic[sse.Event](), sse.Stream{})
	if !errors.Is(err, http.ErrNotSupported) || w.Body.Len() != 0 {
		t.Errorf("Serve = %v after writing %q", err, w.Body)
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic := newServer(), sse.NewTopic[sse.Event]()
		refused := func(holder string) string {
			t.Helper()
			select {
			case err := <-open(t.Context(), s, newPage(), topic, sse.Stream{Holder: holder}):
				e, ok := apierr.As(err)
				if !ok || e.Code != apierr.RateLimited {
					t.Fatalf("Serve = %v, want %s", err, apierr.RateLimited)
				}
				return e.Message
			case <-time.After(time.Second):
				return ""
			}
		}
		ctx, leave := context.WithCancel(t.Context())
		first := open(ctx, s, newPage(), topic, sse.Stream{Holder: "0"})
		for i := 1; i < sse.MaxStreams; i++ {
			open(t.Context(), s, newPage(), topic, sse.Stream{Holder: fmt.Sprint(i / sse.MaxPerHolder)})
		}
		synctest.Wait()
		mine, total := refused("0"), refused("new")
		if mine == "" || total == "" || mine == total {
			t.Errorf("refusals = %q and %q", mine, total)
		}
		leave()
		wait(t, first)
		if got := refused("0"); got != "" {
			t.Errorf("refused after a stream left: %s", got)
		}
		s.Close()
	})
}

func TestTopic_EndsAStreamThatFallsBehind(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic := newServer(), sse.NewTopic[sse.Event]()
		slow, quick := newPage(), newPage()
		slowDone := open(t.Context(), s, slow, topic, sse.Stream{})
		quickDone := open(t.Context(), s, quick, topic, sse.Stream{})
		synctest.Wait()
		slow.stall()
		start := time.Now()
		const events = 1000
		for i := range events {
			topic.Publish(event(t, "job", i))
			synctest.Wait()
		}
		if took := time.Since(start); took != 0 {
			t.Errorf("publishing waited %v for the slow reader", took)
		}
		wait(t, slowDone)
		if took := time.Since(start); took > sse.WriteTimeout {
			t.Errorf("the slow stream ended after %v", took)
		}
		if hasEnded(quickDone) {
			t.Error("the quick reader's stream ended too")
		}
		if got := strings.Count(quick.read(), "event: job"); got != events {
			t.Errorf("the quick reader got %d events, want %d", got, events)
		}
		s.Close()
	})
}

func TestLossyTopic_CountsWhatAStreamMissed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s, topic, p := newServer(), sse.NewLossyTopic[sse.Event](), newPage()
		done := open(t.Context(), s, p, topic, sse.Stream{})
		synctest.Wait()
		p.stall()
		const events = 1000
		for i := range events {
			topic.Publish(event(t, "packet", i))
			synctest.Wait()
		}
		close(p.stalled)
		synctest.Wait()
		got := p.read()
		sent := strings.Count(got, "event: packet")
		missed := 0
		for _, rest := range strings.Split(got, "event: dropped\ndata: ")[1:] {
			var note struct{ Count int }
			if err := json.NewDecoder(strings.NewReader(rest)).Decode(&note); err != nil {
				t.Fatal(err)
			}
			missed += note.Count
		}
		if missed == 0 || sent+missed != events {
			t.Errorf("sent %d and %d told as missed, want %d together", sent, missed, events)
		}
		if hasEnded(done) {
			t.Error("the stream ended")
		}
		topic.Publish(event(t, "packet", "next"))
		synctest.Wait()
		if after := strings.TrimPrefix(p.read(), got); after != "event: packet\ndata: \"next\"\n\n" {
			t.Errorf("afterwards: %q", after)
		}
		s.Close()
	})
}

// With every stream there may be stalled, a publisher is never held up, and
// after Close nothing is left: synctest fails on a goroutine that remains.
func TestClose_EndsAllStreamsUnderLoad(t *testing.T) {
	t.Parallel()
	for name, topic := range map[string]*sse.Topic[sse.Event]{
		"ending": sse.NewTopic[sse.Event](), "lossy": sse.NewLossyTopic[sse.Event](),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				s := newServer()
				var done []<-chan error
				for i := range sse.MaxStreams {
					p := newPage()
					done = append(done, open(t.Context(), s, p, topic, sse.Stream{Holder: fmt.Sprint(i % 16)}))
					synctest.Wait()
					p.stall()
				}
				start := time.Now()
				e := event(t, "job", strings.Repeat("x", 1000))
				for range 2000 {
					topic.Publish(e)
				}
				if took := time.Since(start); took != 0 {
					t.Errorf("publishing waited %v for the readers", took)
				}
				s.Close()
				for _, d := range done {
					wait(t, d)
				}
				if took := time.Since(start); took > sse.WriteTimeout {
					t.Errorf("the streams ended after %v", took)
				}
				if s.Streams() != 0 || topic.Streams() != 0 {
					t.Errorf("%d streams and %d subscribers left", s.Streams(), topic.Streams())
				}
			})
		})
	}
}

// Over real connections, on both protocols: the server's own timeouts do not
// end a stream, and its shutdown does.
func TestServe_OverHTTP(t *testing.T) {
	t.Parallel()
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%v", h2), func(t *testing.T) {
			t.Parallel()
			s, topic := newServer(), sse.NewTopic[sse.Event]()
			var asked atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				if err := sse.Serve(s, w, r, topic, all, sse.Stream{Holder: "one", Allowed: allowed}); err != nil {
					t.Errorf("Serve = %v", err)
				}
			}))
			const timeout = 2 * time.Second
			srv.Config.ReadTimeout, srv.Config.WriteTimeout, srv.Config.IdleTimeout = timeout, timeout, timeout
			srv.Config.RegisterOnShutdown(s.Close)
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			t.Cleanup(srv.Close)

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if (res.ProtoMajor == 2) != h2 {
				t.Fatalf("answered with %s", res.Proto)
			}
			lines := bufio.NewScanner(res.Body)
			next := func() string {
				t.Helper()
				for lines.Scan() {
					if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
						return data
					}
				}
				return fmt.Sprintf("nothing more: %v", lines.Err())
			}
			// The second silence outlasts the limit on the write before it.
			for i, silence := range []time.Duration{timeout, sse.WriteTimeout} {
				time.Sleep(silence + timeout/10)
				topic.Publish(event(t, "job", i))
				if got := next(); got != fmt.Sprint(i) {
					t.Fatalf("event %d: %s", i, got)
				}
			}
			if err := srv.Config.Shutdown(ctx); err != nil {
				t.Errorf("Shutdown = %v", err)
			}
			if got := next(); got != "nothing more: <nil>" {
				t.Errorf("after the shutdown: %s", got)
			}
			if asked.Load() != 1 {
				t.Errorf("%d requests, want the one stream", asked.Load())
			}
		})
	}
}

// A tab that closes gives its place back without anything being sent to it.
func TestServe_NoticesThatTheClientLeft(t *testing.T) {
	t.Parallel()
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%v", h2), func(t *testing.T) {
			t.Parallel()
			s, topic := newServer(), sse.NewTopic[sse.Event]()
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := sse.Serve(s, w, r, topic, all, sse.Stream{Holder: "one", Allowed: allowed}); err != nil {
					t.Errorf("Serve = %v", err)
				}
			}))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			t.Cleanup(srv.Close)

			ctx, leave := context.WithCancel(t.Context())
			defer leave()
			for _, tab := range []context.Context{ctx, t.Context()} {
				req, err := http.NewRequestWithContext(tab, http.MethodGet, srv.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := srv.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				if (res.ProtoMajor == 2) != h2 {
					t.Fatalf("answered with %s", res.Proto)
				}
			}
			if got := s.Streams(); got != 2 {
				t.Fatalf("%d streams, want 2", got)
			}
			leave()
			for deadline := time.Now().Add(sse.Heartbeat / 2); s.Streams() != 1; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%d streams after one tab closed", s.Streams())
				}
			}
		})
	}
}

// A client that is still there but reads nothing loses its stream after
// [sse.WriteTimeout], once what the connection can hold is full.
func TestServe_EndsAStalledReader(t *testing.T) {
	t.Parallel()
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("http2=%v", h2), func(t *testing.T) {
			t.Parallel()
			s, topic := newServer(), sse.NewLossyTopic[sse.Event]()
			ended := make(chan struct{})
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(ended)
				if err := sse.Serve(s, w, r, topic, all, sse.Stream{Holder: "one", Allowed: allowed}); err != nil {
					t.Errorf("Serve = %v", err)
				}
			}))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			t.Cleanup(srv.Close)

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := srv.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if (res.ProtoMajor == 2) != h2 {
				t.Fatalf("answered with %s", res.Proto)
			}
			start := time.Now()
			e := event(t, "job", strings.Repeat("x", 1<<20))
			for range 64 {
				topic.Publish(e)
			}
			select {
			case <-ended:
				if took := time.Since(start); took < sse.WriteTimeout {
					t.Errorf("ended after %v, before the limit: the connection was never full", took)
				}
			case <-time.After(2 * sse.WriteTimeout):
				t.Error("still streaming to a client that reads nothing")
			}
		})
	}
}
