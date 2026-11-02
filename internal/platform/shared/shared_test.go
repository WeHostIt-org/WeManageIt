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
