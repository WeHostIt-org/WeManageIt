// Package shared is state every Core replica shares when an outside store
// provides it: the Valkey add-on, once installed and turned on. Callers ask
// Current for the store and keep their own in-process behaviour when there
// is none, or when a call fails, so Core works exactly as before without it.
//
// Topics are delivered at most once to the Cores subscribed at the time:
// a Core that was disconnected hears nothing it missed, so subscribers are
// told to Resync whenever their subscription starts, ends or is down.
package shared

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Store is a shared store.
type Store interface {
	// Limit records a hit on key and reports whether it is over max within
	// window, counted for every Core; refused hits are not recorded.
	Limit(ctx context.Context, key string, max int, window time.Duration) (bool, error)
	// Publish sends message to every Core subscribed to topic.
	Publish(ctx context.Context, topic, message string) error
}

// Topics Core publishes on.
const (
	// TopicLive carries live-update events (the live module's payloads).
	TopicLive = "live"
	// TopicJobs wakes the execution dispatcher: an execution was queued.
	TopicJobs = "jobs.wake"
	// TopicStreams wakes live streams that follow a table (log tails):
	// the message is the stream's name only, never what was written.
	TopicStreams = "streams.wake"
)

// Topics are the topics a store's subscriber listens on.
var Topics = []string{TopicLive, TopicJobs, TopicStreams}

type box struct{ s Store }

var (
	current atomic.Pointer[box]

	mu       sync.RWMutex
	handlers = map[string]map[*handler]struct{}{}
	resyncs  = map[*func()]struct{}{}
)

// Set makes s the shared store, or removes it when nil.
func Set(s Store) {
	if s == nil {
		current.Store(nil)
		return
	}
	current.Store(&box{s})
}

// Drop stops using s, if it is still the shared store: for a store that
// found its server unreachable.
func Drop(s Store) {
	if b := current.Load(); b != nil && b.s == s {
		current.CompareAndSwap(b, nil)
	}
}

// Current is the shared store, or nil when Core keeps state in process.
func Current() Store {
	if b := current.Load(); b != nil {
		return b.s
	}
	return nil
}

type handler struct{ fn func(string) }

// Handle calls h with each message published on topic, on a Core that is
// subscribed, until the returned function is called. Handlers must not
// block.
func Handle(topic string, h func(message string)) (stop func()) {
	k := &handler{h}
	mu.Lock()
	if handlers[topic] == nil {
		handlers[topic] = map[*handler]struct{}{}
	}
	handlers[topic][k] = struct{}{}
	mu.Unlock()
	return func() {
		mu.Lock()
		delete(handlers[topic], k)
		if len(handlers[topic]) == 0 {
			delete(handlers, topic)
		}
		mu.Unlock()
	}
}

// OnResync calls h when messages may have been missed, until the returned
// function is called.
func OnResync(h func()) (stop func()) {
	k := &h
	mu.Lock()
	resyncs[k] = struct{}{}
	mu.Unlock()
	return func() {
		mu.Lock()
		delete(resyncs, k)
		mu.Unlock()
	}
}

// Deliver hands a received message to topic's handlers.
func Deliver(topic, message string) {
	mu.RLock()
	hs := make([]func(string), 0, len(handlers[topic]))
	for h := range handlers[topic] {
		hs = append(hs, h.fn)
	}
	mu.RUnlock()
	for _, h := range hs {
		h(message)
	}
}

// Resync tells subscribers they may have missed messages.
func Resync() {
	mu.RLock()
	hs := make([]func(), 0, len(resyncs))
	for h := range resyncs {
		hs = append(hs, *h)
	}
	mu.RUnlock()
	for _, h := range hs {
		h()
	}
}

// Limit is Current().Limit with a short deadline; ok is false when there is
// no shared store or it failed, and the caller decides alone.
func Limit(key string, max int, window time.Duration) (over, ok bool) {
	s := Current()
	if s == nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	over, err := s.Limit(ctx, key, max, window)
	return over, err == nil
}

// Publish is Current().Publish; it reports false when there is no shared
// store or publishing failed, so the caller can use its own path.
func Publish(ctx context.Context, topic, message string) bool {
	s := Current()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return s.Publish(ctx, topic, message) == nil
}

// Wake tells the streams following name, on every Core, that something new
// was written: through the shared store when there is one, and on this
// Core directly when there is none or publishing failed. A stream still
// polls now and then, so a wake that is lost only delays it.
func Wake(name string) {
	if Current() != nil && Publish(context.Background(), TopicStreams, name) {
		return
	}
	Deliver(TopicStreams, name)
}

// Waiter is a channel that hears Wake(name), and when messages may have
// been missed, until stop is called. Wakes that arrive while one is
// waiting are merged.
func Waiter(name string) (wake <-chan struct{}, stop func()) {
	ch := make(chan struct{}, 1)
	poke := func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	stopHandle := Handle(TopicStreams, func(message string) {
		if message == name {
			poke()
		}
	})
	stopResync := OnResync(poke)
	return ch, func() { stopHandle(); stopResync() }
}

// Shared reports whether a shared store is in use, so a stream may poll
// less often and rely on wakes from other Cores.
func Shared() bool { return Current() != nil }
