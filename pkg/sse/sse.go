// SPDX-License-Identifier: BUSL-1.1

// Package sse sends server-sent events to the products' own pages. The other
// end is connectEventStream in ui/shared.
//
// A product publishes to a [Topic] and answers its route with [Serve], after
// its own sign-in, role and licence checks. The package holds what those
// streams have in common:
//
//   - Publishing never waits for a reader. Each stream has a queue; one that
//     falls behind is ended, and the page connects again and loads its state.
//     On a topic from [NewLossyTopic] it is sent a count of what it missed.
//   - A stream ends with the session behind it: at once through
//     [Stream.Ended], and through [Stream.Allowed] at the next [Heartbeat]
//     when nothing announces the end, as for a removed API token, a changed
//     role or licence, or a session that ran out.
//   - A write that makes no progress for [WriteTimeout] ends the stream; the
//     server's own write timeout does not.
//   - Nothing is replayed. A stream is subscribed before the page hears that
//     it stands, so the state the page then loads misses no event.
//
// A stream runs in its request's goroutine and holds its place until the server
// learns that the connection is gone. A closed tab says so. A computer that went
// to sleep does not, and its place can stay taken for minutes.
package sse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MustardSeedNetworks/roots/pkg/apierr"
)

const (
	// Heartbeat is how often a stream sends a comment and asks
	// [Stream.Allowed] again. The page gives up after three of silence.
	Heartbeat = 30 * time.Second
	// WriteTimeout is how long one write may take.
	WriteTimeout = 10 * time.Second
	// MaxPerHolder is how many streams one session or API token may have open.
	MaxPerHolder = 24
	// MaxStreams is how many a [Server] has open in all.
	MaxStreams = 256
	// DroppedEvent names the event of a lossy topic that says how many events
	// this stream missed since the last one that said so: {"count": n}. Its
	// place among the events does not say where they were missed.
	DroppedEvent = "dropped"

	// CheckTimeout is how long [Stream.Allowed] may take before its answer
	// counts as unknown.
	CheckTimeout = 5 * time.Second

	// maxUnknown is how many checks in a row may stay without an answer.
	maxUnknown  = 2
	queueLength = 256
	retryAfter  = 5 * time.Second
)

// Event is one encoded event. Make it with [NewEvent].
type Event struct{ frame []byte }

// NewEvent encodes payload as the JSON of an event with the given name.
func NewEvent(name string, payload any) (Event, error) {
	if name == "" || strings.ContainsAny(name, "\r\n") {
		return Event{}, fmt.Errorf("sse: event name %q", name)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return Event{}, fmt.Errorf("sse: encode %s: %w", name, err)
	}
	return Event{frame: fmt.Appendf(nil, "event: %s\ndata: %s\n\n", name, data)}, nil
}

// Server counts the open streams of a product and ends them when it shuts
// down. The zero value is not usable; see [NewServer].
type Server struct {
	logger  *slog.Logger
	closing chan struct{}

	mu      sync.Mutex
	total   int
	holders map[string]int
}

// NewServer returns a Server with no streams.
func NewServer(logger *slog.Logger) *Server {
	return &Server{logger: logger, closing: make(chan struct{}), holders: make(map[string]int)}
}

// Close ends every stream and refuses new ones. It does not wait for them:
// http.Server.Shutdown does, and waits in vain unless Close comes first or is
// registered with http.Server.RegisterOnShutdown.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !closed(s.closing) {
		close(s.closing)
	}
}

// Streams is how many streams are open.
func (s *Server) Streams() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

func (s *Server) admit(holder string) *apierr.Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case closed(s.closing):
		return shuttingDown()
	case s.holders[holder] >= MaxPerHolder:
		return apierr.New(apierr.RateLimited, "Too many live updates are open for this sign-in.",
			"Close tabs of this product that you do not need.").WithRetryAfter(retryAfter)
	case s.total >= MaxStreams:
		return apierr.New(apierr.RateLimited, "Too many live updates are open on this service.",
			"Close tabs of this product that you do not need, here or on other computers.").WithRetryAfter(retryAfter)
	}
	s.holders[holder]++
	s.total++
	return nil
}

func (s *Server) release(holder string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.total--
	if s.holders[holder]--; s.holders[holder] == 0 {
		delete(s.holders, holder)
	}
}

// Stream is one request's side of a stream.
type Stream struct {
	// Holder is the id of the session or API token, for [MaxPerHolder].
	// Required.
	Holder string
	// Ended closes when the session ends: session.Manager's Ended. Nil for a
	// caller nothing announces the end of, such as an API token.
	Ended <-chan struct{}
	// Allowed reports whether the caller may still read the stream:
	// session.Manager's Live, and the product's role and licence. It is asked
	// once after subscribing and then at every [Heartbeat], and must answer for
	// the session, not for the request's access token, which runs out while the
	// stream lives on. An error means that nobody can tell just now, such as
	// from a locked database: the bool then means nothing, so a product that
	// wraps Live looks at the error first. A running stream outlasts one such
	// answer and ends with the second in a row; at the start the first is
	// already a 503. An Allowed that never returns costs a goroutine every
	// Heartbeat. Required.
	Allowed func(ctx context.Context) (bool, error)
	// First returns events to send before any other. It is called after
	// subscribing, so what is published meanwhile can be in both: the page must
	// take an event it already knows. Optional.
	First func() []Event
}

// Serve sends the topic's events to w until the page leaves or the stream has
// to end. pick chooses what this stream is sent of a published value; it runs
// in the publisher, so it must be quick and must not publish. An error is
// returned only when nothing has been written, for the product to answer with:
// 401 when the caller may not read the stream, 429 at a limit, and 503, which
// the page tries again, at shutdown or when nobody can tell.
func Serve[T any](s *Server, w http.ResponseWriter, r *http.Request, topic *Topic[T],
	pick func(T) (Event, bool), stream Stream,
) error {
	if stream.Holder == "" || stream.Allowed == nil {
		return errors.New("sse: a stream needs a Holder and Allowed")
	}
	if refusal := s.admit(stream.Holder); refusal != nil {
		return refusal
	}
	defer s.release(stream.Holder)

	sub := topic.subscribe(pick)
	defer topic.unsubscribe(sub)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c := connection{
		w: w, rc: http.NewResponseController(w), ctx: ctx, server: s, stream: stream, sub: sub,
	}
	var a answer
	select {
	case <-ctx.Done():
	case <-s.closing:
	case <-stream.Ended:
	case a = <-c.ask():
	}
	switch {
	case ctx.Err() != nil:
		return nil // nobody is there to answer
	case closed(s.closing):
		return shuttingDown()
	case closed(stream.Ended):
		return sessionEnded()
	case a.err != nil:
		return apierr.Wrap(a.err, apierr.Unavailable, "Live updates are not available: your sign-in could not be checked.",
			"Wait a moment. The page tries again by itself.").WithRetryAfter(retryAfter)
	case !a.allowed:
		return sessionEnded()
	}
	// A writer that cannot do this would leave the stream to the server's timeout.
	if err := c.extend(); err != nil {
		return fmt.Errorf("sse: this connection cannot carry a stream: %w", err)
	}
	c.run()
	return nil
}

func shuttingDown() *apierr.Error {
	return apierr.New(apierr.Unavailable, "Live updates are not available: the service is shutting down.",
		"Wait until it is running again. The page then connects by itself.").WithRetryAfter(retryAfter)
}

func sessionEnded() *apierr.Error {
	return apierr.New(apierr.Unauthenticated, "Your session has ended.", "Sign in again.")
}

type connection struct {
	w      http.ResponseWriter
	rc     *http.ResponseController
	ctx    context.Context
	server *Server
	stream Stream
	sub    *subscriber
}

type answer struct {
	allowed bool
	err     error
}

// ask calls Allowed without holding up the stream, even when Allowed pays no
// heed to its context.
func (c *connection) ask() <-chan answer {
	ctx, cancel := context.WithTimeout(c.ctx, CheckTimeout)
	got := make(chan answer, 1)
	first := func(a answer) {
		select {
		case got <- a:
		default:
		}
	}
	context.AfterFunc(ctx, func() { first(answer{err: ctx.Err()}) })
	go func() {
		defer cancel()
		allowed, err := c.stream.Allowed(ctx)
		first(answer{allowed, err})
	}()
	return got
}

// over reports whether the stream has to end, whatever is still queued.
func (c *connection) over() bool {
	return c.ctx.Err() != nil || closed(c.server.closing) || closed(c.stream.Ended) || closed(c.sub.behind)
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (c *connection) extend() error {
	return c.rc.SetWriteDeadline(time.Now().Add(WriteTimeout))
}

func (c *connection) run() {
	// The server still has to write the end of the response.
	defer func() { _ = c.extend() }()
	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx would hold the events back
	comment := []byte(":\n\n")
	if c.write(comment) != nil || c.finish() != nil {
		return
	}
	if c.stream.First != nil {
		for _, event := range c.stream.First() {
			if c.over() || c.write(event.frame) != nil {
				return
			}
		}
		if c.finish() != nil {
			return
		}
	}

	beat := time.NewTicker(Heartbeat)
	defer beat.Stop()
	var asked <-chan answer
	unknown := 0
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.server.closing:
			return
		case <-c.stream.Ended:
			return
		case <-c.sub.behind:
			return
		case <-beat.C:
			asked = c.ask()
			if c.write(comment) != nil || c.finish() != nil {
				return
			}
		case a := <-asked:
			asked = nil
			switch {
			case a.err != nil:
				if unknown++; unknown == maxUnknown {
					c.server.logger.WarnContext(c.ctx, "live updates ended: the sign-in behind them could not be checked",
						"checks", unknown, "error", a.err)
					return
				}
			case !a.allowed:
				return
			default:
				unknown = 0
			}
		case event := <-c.sub.queue:
			if !c.drain(event) {
				return
			}
		}
	}
}

// drain writes event and what is queued behind it, then flushes once.
func (c *connection) drain(event Event) bool {
	for waiting := len(c.sub.queue); ; waiting-- {
		if c.over() || c.write(event.frame) != nil {
			return false
		}
		if waiting == 0 {
			return c.finish() == nil
		}
		event = <-c.sub.queue
	}
}

// finish says how many events were missed, if any, flushes, and lifts the
// write limit: HTTP/2 resets a stream when the limit passes, even one that has
// nothing to write.
func (c *connection) finish() error {
	if n := c.sub.dropped.Swap(0); n > 0 {
		if err := c.write(fmt.Appendf(nil, "event: %s\ndata: {\"count\":%d}\n\n", DroppedEvent, n)); err != nil {
			return err
		}
	}
	if err := c.rc.Flush(); err != nil {
		return err
	}
	return c.rc.SetWriteDeadline(time.Time{})
}

func (c *connection) write(frame []byte) error {
	if err := c.extend(); err != nil {
		return err
	}
	_, err := c.w.Write(frame)
	return err
}
