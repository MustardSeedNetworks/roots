// SPDX-License-Identifier: BUSL-1.1

package release

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// ErrStalled reports a download that was given up because the source stopped
// sending. Nothing is wrong with the release, and a later attempt may succeed.
var ErrStalled = errors.New("the download stalled")

// stallTimeout is how long a source may send nothing. How long a whole download
// takes is not limited: a slow link gets there.
const stallTimeout = 2 * time.Minute

// stallWatch cancels a request whose source sends nothing for stallTimeout.
type stallWatch struct {
	caller context.Context
	ctx    context.Context
	cancel context.CancelCauseFunc
	timer  *time.Timer
}

// watchStall starts the wait for the answer to a request made with watch.ctx.
func watchStall(ctx context.Context) *stallWatch {
	w := &stallWatch{caller: ctx}
	w.ctx, w.cancel = context.WithCancelCause(ctx)
	w.timer = time.AfterFunc(stallTimeout, func() {
		w.cancel(fmt.Errorf("%w: the server sent nothing for %s", ErrStalled, stallTimeout))
	})
	return w
}

func (w *stallWatch) end() {
	w.timer.Stop()
	w.cancel(nil)
}

// cause is ErrStalled when err comes from this watch, and otherwise err.
func (w *stallWatch) cause(err error) error {
	if stalled := context.Cause(w.ctx); errors.Is(stalled, ErrStalled) {
		return stalled
	}
	return err
}

// requestCause is cause for a request that got no answer. The client can have
// limits of its own for connecting and for the answer's headers. A deadline of
// the caller's is not a stall.
func (w *stallWatch) requestCause(err error) error {
	said := w.cause(err)
	if errors.Is(said, ErrStalled) {
		return said
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() && w.caller.Err() == nil {
		return fmt.Errorf("%w: %w", ErrStalled, &requestError{err})
	}
	return &requestError{err}
}

// watchedBody is an answer's body. Only the wait for the source counts, and not
// what the reader does between two reads.
type watchedBody struct {
	io.ReadCloser

	watch *stallWatch
}

func (b *watchedBody) Read(p []byte) (int, error) {
	b.watch.timer.Reset(stallTimeout)
	n, err := b.ReadCloser.Read(p)
	b.watch.timer.Stop()
	if err != nil && !errors.Is(err, io.EOF) {
		err = b.watch.cause(err)
	}
	return n, err
}

func (b *watchedBody) Close() error {
	defer b.watch.end()
	return b.ReadCloser.Close()
}
