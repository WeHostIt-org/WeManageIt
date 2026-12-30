package subscribe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"strings"
	"testing"
	"time"

	mqttserver "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

func TestTopics(t *testing.T) {
	for _, c := range []struct {
		kind, text, filter, topic string
		want                      map[string]string // nil: no match
	}{
		{"mqtt", "factory/{line}/{machine}/state", "factory/+/+/state", "factory/l1/press-4/state", map[string]string{"line": "l1", "machine": "press-4"}},
		{"mqtt", "factory/{line}/#", "factory/+/#", "factory/l1/a/b", map[string]string{"line": "l1"}},
		{"mqtt", "factory/{line}/#", "factory/+/#", "factory/l1", map[string]string{"line": "l1"}},
		{"mqtt", "a/+/c", "a/+/c", "a/b/d", nil},
		{"mqtt", "a/b", "a/b", "a/b/c", nil},
		{"mqtt", "/a/{x}", "/a/+", "/a/", map[string]string{"x": ""}},
		{"nats", "sensors.{site}.>", "sensors.*.>", "sensors.oslo.t.1", map[string]string{"site": "oslo"}},
		{"nats", "sensors.{site}.>", "sensors.*.>", "sensors.oslo", nil},
		{"nats", "a.*", "a.*", "a.b", map[string]string{}},
		{"kafka", "orders.created", "orders.created", "orders.created", map[string]string{}},
	} {
		p, err := ParseTopic(c.kind, c.text)
		if err != nil || p.Filter != c.filter {
			t.Errorf("%s: %q %v", c.text, p.Filter, err)
			continue
		}
		got, ok := p.labels(c.topic)
		if ok != (c.want != nil) || ok && !maps.Equal(got, c.want) {
			t.Errorf("%s on %s: %v %v", c.text, c.topic, got, ok)
		}
	}
	for _, c := range [][2]string{{"mqtt", ""}, {"mqtt", "a/{x}/{x}"}, {"mqtt", "a/x{y}"}, {"mqtt", "a/#/b"}, {"mqtt", "a/b#"}, {"mqtt", "a/{wmi_source}"}, {"nats", "a..b"}, {"nats", "a b"}, {"kafka", "a/b"}} {
		if p, err := ParseTopic(c[0], c[1]); err == nil {
			t.Errorf("%s %q accepted as %q", c[0], c[1], p.Filter)
		}
	}
}

func TestAddresses(t *testing.T) {
	for in, want := range map[string]string{"b.example.com": "b.example.com:1883", "10.0.0.1:99": "10.0.0.1:99", "[::1]": "[::1]:1883"} {
		if got, err := ParseAddresses("mqtt", in, false); err != nil || got[0] != want {
			t.Errorf("%s: %v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "tcp://b", "a, b", "a:0", "a:x", "u@h"} {
		if got, err := ParseAddresses("mqtt", in, false); err == nil {
			t.Errorf("%q accepted: %v", in, got)
		}
	}
	if got, err := ParseAddresses("kafka", "a, b:1", false); err != nil || len(got) != 2 {
		t.Error(got, err)
	}
}

func topics(t *testing.T, kind string, list ...string) []Topic {
	t.Helper()
	out := []Topic{}
	for _, x := range list {
		p, err := ParseTopic(kind, x)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// run listens in the background; publish is called once it is ready. It
// returns the first n messages.
func run(t *testing.T, b Broker, o Options, n int, publish func()) []Message {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	b.Dial = (&net.Dialer{}).DialContext
	got, ready, done := make(chan Message, 1000), make(chan struct{}), make(chan error, 1)
	o.Ready = func() { close(ready) }
	go func() {
		done <- Listen(ctx, b, o, func(_ context.Context, l []Message) error {
			for _, m := range l {
				got <- m
			}
			return nil
		})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal("ended: ", err)
	}
	if publish != nil {
		publish()
	}
	out := []Message{}
	for len(out) < n {
		select {
		case m := <-got:
			out = append(out, m)
		case err := <-done:
			t.Fatalf("ended with %d of %d: %v", len(out), n, err)
		}
	}
	// Leave time for the last batch to be acknowledged.
	time.Sleep(100 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatal("stopped with ", err)
	}
	return out
}

// refused listens with a handler that cannot store anything.
func refused(t *testing.T, b Broker, o Options, publish func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	b.Dial = (&net.Dialer{}).DialContext
	o.Ready = publish
	if err := Listen(ctx, b, o, func(context.Context, []Message) error { return errors.New("disk full") }); err == nil || err.Error() != "disk full" {
		t.Fatal(err)
	}
}

func wrongPassword(t *testing.T, b Broker, o Options) {
	t.Helper()
	b.Dial, b.Password = (&net.Dialer{}).DialContext, "wrong-secret"
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	err := Listen(ctx, b, o, func(context.Context, []Message) error { return nil })
	if err == nil || ctx.Err() != nil || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("a wrong password: %v", err)
	}
}

func TestMQTT(t *testing.T) {
	srv := mqttserver.New(&mqttserver.Options{InlineClient: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := srv.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{Auth: auth.AuthRules{{Username: "observe", Password: "secret-pw", Allow: true}, {Remote: "inline", Allow: true}}}}); err != nil {
		t.Fatal(err)
	}
	l := listeners.NewTCP(listeners.Config{ID: "t", Address: "127.0.0.1:0"})
	if err := srv.AddListener(l); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	b := Broker{Kind: "mqtt", Addresses: []string{l.Address()}, User: "observe", Password: "secret-pw"}
	o := Options{Name: "wmi-observe-1", Topics: topics(t, "mqtt", "factory/{line}/{machine}/state")}
	send := func(from, to int) func() {
		return func() {
			for i := from; i < to; i++ {
				if err := srv.Publish("factory/l1/m"+fmt.Sprint(i)+"/state", []byte(fmt.Sprint(i)), false, 1); err != nil {
					t.Error(err)
				}
			}
		}
	}
	got := run(t, b, o, 200, send(0, 200))
	for i, m := range got {
		if string(m.Body) != fmt.Sprint(i) || m.Labels["line"] != "l1" || m.Labels["machine"] != "m"+fmt.Sprint(i) {
			t.Fatalf("%d: %+v", i, m)
		}
	}
	// The broker keeps what comes while nobody listens, and what could not
	// be stored.
	send(200, 203)()
	refused(t, b, o, func() {})
	seen := map[string]bool{}
	for _, m := range run(t, b, o, 3, nil) {
		seen[string(m.Body)] = true
	}
	if len(seen) != 3 || !seen["200"] {
		t.Fatalf("after coming back: %v", seen)
	}
	wrongPassword(t, b, o)

	// Forgotten, the broker holds nothing more for it.
	b.Dial = (&net.Dialer{}).DialContext
	if err := Forget(context.Background(), b, o.Name); err != nil {
		t.Fatal(err)
	}
	send(300, 301)()
	if got := run(t, b, o, 1, send(301, 302)); string(got[0].Body) != "301" {
		t.Fatalf("held after it was forgotten: %s", got[0].Body)
	}
}

func TestKafka(t *testing.T) {
	c, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(2, "orders", "audit"), kfake.EnableSASL(), kfake.Superuser("SCRAM-SHA-256", "observe", "secret-pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := Broker{Kind: "kafka", Addresses: c.ListenAddrs(), User: "observe", Password: "secret-pw", SASL: "scram-sha-256"}
	b.Dial = (&net.Dialer{}).DialContext
	o := Options{Name: "wemanageit-1", Topics: topics(t, "kafka", "orders"), FromStart: true}
	send := func(from, to int) {
		t.Helper()
		opts := []kgo.Opt{kgo.SeedBrokers(b.Addresses...), kgo.SASL(scram.Auth{User: b.User, Pass: b.Password}.AsSha256Mechanism())}
		p, err := kgo.NewClient(opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		for i := from; i < to; i++ {
			if err := p.ProduceSync(context.Background(), &kgo.Record{Topic: "orders", Key: []byte("k"), Value: []byte(fmt.Sprint(i))}).FirstErr(); err != nil {
				t.Fatal(err)
			}
		}
	}
	send(0, 10)
	got := run(t, b, o, 10, nil)
	if string(got[0].Body) != "0" || got[0].Key != "k" || got[0].Labels["topic"] != "orders" || time.Since(got[0].At) > time.Minute {
		t.Fatalf("%+v", got[0])
	}
	// Only what was not stored comes again.
	send(10, 12)
	refused(t, b, o, func() {})
	if got = run(t, b, o, 2, nil); string(got[0].Body) != "10" {
		t.Fatalf("after coming back: %s", got[0].Body)
	}
	// A look shows the latest messages and leaves the group alone.
	look := o
	look.Name, look.FromStart = "", false
	if got = run(t, b, look, 5, nil); string(got[4].Body) != "11" {
		t.Fatalf("look: %s", got[4].Body)
	}
	wrongPassword(t, b, o)
}

func TestNATS(t *testing.T) {
	srv, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true, Username: "observe", Password: "secret-pw"})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	defer srv.Shutdown()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("not ready")
	}
	b := Broker{Kind: "nats", Addresses: []string{srv.Addr().String()}, User: "observe", Password: "secret-pw"}
	o := Options{Name: "x", Topics: topics(t, "nats", "sensors.{site}.>")}
	pub, err := nats.Connect(srv.ClientURL(), nats.UserInfo("observe", "secret-pw"))
	if err != nil {
		t.Fatal(err)
	}
	defer pub.Close()
	got := run(t, b, o, 50, func() {
		for i := range 50 {
			_ = pub.Publish("sensors.oslo.temp", []byte(fmt.Sprint(i)))
		}
		_ = pub.Flush()
	})
	if string(got[49].Body) != "49" || got[0].Labels["site"] != "oslo" {
		t.Fatalf("%+v", got[0])
	}
	// The server going away ends it with an error.
	b.Dial = (&net.Dialer{}).DialContext
	o.Ready = func() { go srv.Shutdown() }
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := Listen(ctx, b, o, func(context.Context, []Message) error { return nil }); err == nil || !strings.Contains(err.Error(), "connection lost") {
		t.Fatal(err)
	}
}
