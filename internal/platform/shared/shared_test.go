package shared

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fake struct {
	over bool
	err  error
	sent []string
}

func (f *fake) Limit(context.Context, string, int, time.Duration) (bool, error) { return f.over, f.err }
func (f *fake) Publish(_ context.Context, topic, message string) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, topic+" "+message)
	return nil
}

func TestFallback(t *testing.T) {
	t.Cleanup(func() { Set(nil) })
	// Without a store, callers decide alone.
	Set(nil)
	if _, ok := Limit("k", 1, time.Minute); ok {
		t.Fatal("a limit was answered without a store")
	}
	if Publish(context.Background(), TopicLive, "x") {
		t.Fatal("published without a store")
	}
	f := &fake{over: true}
	Set(f)
	if over, ok := Limit("k", 1, time.Minute); !over || !ok {
		t.Fatalf("limit %v %v", over, ok)
	}
	if !Publish(context.Background(), TopicJobs, "") || len(f.sent) != 1 {
		t.Fatalf("sent %v", f.sent)
	}
	// A failing store is the same as none.
	f.err = errors.New("unreachable")
	if _, ok := Limit("k", 1, time.Minute); ok {
		t.Fatal("a failed limit was answered")
	}
	if Publish(context.Background(), TopicLive, "x") {
		t.Fatal("a failed publish reported success")
	}
}

func TestHandlers(t *testing.T) {
	var got []string
	stop := Handle(TopicLive, func(m string) { got = append(got, m) })
	resyncs := 0
	stopResync := OnResync(func() { resyncs++ })
	Deliver(TopicLive, "a")
	Deliver(TopicJobs, "b")
	Resync()
	stop()
	stopResync()
	Deliver(TopicLive, "c")
	Resync()
	if len(got) != 1 || got[0] != "a" || resyncs != 1 {
		t.Fatalf("got %v, %d resyncs", got, resyncs)
	}
}

// TestStreamWakes: a writer wakes the tails following its stream on every
// Core through the store, carrying only the stream's name, and on this
// Core directly when there is no store or publishing failed.
func TestStreamWakes(t *testing.T) {
	t.Cleanup(func() { Set(nil) })
	got := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		case <-time.After(50 * time.Millisecond):
			return false
		}
	}
	wake, stop := Waiter("service_logs")
	defer stop()
	Set(nil)
	Wake("other")
	if got(wake) {
		t.Fatal("woken by another stream")
	}
	Wake("service_logs")
	if !got(wake) {
		t.Fatal("not woken without a store")
	}
	f := &fake{}
	Set(f)
	Wake("service_logs")
	if len(f.sent) != 1 || f.sent[0] != TopicStreams+" service_logs" {
		t.Fatalf("published %v", f.sent)
	}
	// It arrives through the subscription, as on every other Core.
	Deliver(TopicStreams, "service_logs")
	if !got(wake) {
		t.Fatal("not woken by a wake from another Core")
	}
	f.err = errors.New("down")
	Wake("service_logs")
	if !got(wake) {
		t.Fatal("not woken on this Core when publishing failed")
	}
	// Missed messages wake every tail.
	Resync()
	if !got(wake) {
		t.Fatal("not woken after messages may have been missed")
	}
	stop()
	Wake("service_logs")
	if got(wake) {
		t.Fatal("woken after it stopped")
	}
	if !Shared() {
		t.Fatal("a store in use was not reported")
	}
}
