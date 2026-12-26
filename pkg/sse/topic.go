// SPDX-License-Identifier: BUSL-1.1

package sse

import (
	"sync"
	"sync/atomic"
)

// Topic hands published values to the streams that read it. T is whatever the
// product's pick functions need to choose between readers, with the events
// already encoded; it must not change once published.
type Topic[T any] struct {
	lossy bool

	mu          sync.RWMutex
	subscribers map[*subscriber]func(T) (Event, bool)
}

// NewTopic returns a topic whose readers miss nothing: a stream that falls
// behind is ended.
func NewTopic[T any]() *Topic[T] {
	return &Topic[T]{subscribers: make(map[*subscriber]func(T) (Event, bool))}
}

// NewLossyTopic returns a topic for a flood to look at, such as packets or log
// lines, where ending a slow stream would only make it connect again and again.
// A stream that falls behind misses events and is told how many, which the
// page must show.
func NewLossyTopic[T any]() *Topic[T] {
	t := NewTopic[T]()
	t.lossy = true
	return t
}

// subscriber is a stream's queue. The topic sends to it, and only ever without
// waiting.
type subscriber struct {
	queue   chan Event
	behind  chan struct{}
	once    sync.Once
	dropped atomic.Int64
}

func (t *Topic[T]) subscribe(pick func(T) (Event, bool)) *subscriber {
	sub := &subscriber{queue: make(chan Event, queueLength), behind: make(chan struct{})}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.subscribers[sub] = pick
	return sub
}

func (t *Topic[T]) unsubscribe(sub *subscriber) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.subscribers, sub)
}

// Streams is how many streams read the topic. With none, a product can spare
// itself making the event.
func (t *Topic[T]) Streams() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.subscribers)
}

// Publish gives value to every stream and never waits for one. One goroutine's
// values arrive in the order it published them.
func (t *Topic[T]) Publish(value T) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for sub, pick := range t.subscribers {
		event, ok := pick(value)
		if !ok {
			continue
		}
		select {
		case sub.queue <- event:
		default:
			if t.lossy {
				sub.dropped.Add(1)
			} else {
				sub.once.Do(func() { close(sub.behind) })
			}
		}
	}
}
