package flows

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	mqttserver "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
)

// mqttBroker runs an in-process broker that lets user flows sign in
// with mqtt-secret-pw, and returns it and its resource.
func mqttBroker(t *testing.T, config *tls.Config) (*mqttserver.Server, *fakeResources) {
	t.Helper()
	srv := mqttserver.New(&mqttserver.Options{InlineClient: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := srv.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
		Auth: auth.AuthRules{{Username: "flows", Password: "mqtt-secret-pw", Allow: true}, {Remote: "inline", Allow: true}},
		ACL:  auth.ACLRules{{Username: "flows", Filters: auth.Filters{"denied/#": auth.Deny}}},
	}}); err != nil {
		t.Fatal(err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "t", Address: "127.0.0.1:0", TLSConfig: config})
	if err := srv.AddListener(tcp); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	host, port, _ := net.SplitHostPort(tcp.Address())
	return srv, protoResources("mqtt", map[string]any{"host": host, "port": mustAtoi(port), "user": "flows", "password": "mqtt-secret-pw", "tls": config != nil})
}

// mqttReceived collects what the broker gets on a filter.
type mqttReceived struct {
	mu   sync.Mutex
	msgs []packets.Packet
}

func (r *mqttReceived) all() []packets.Packet {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]packets.Packet(nil), r.msgs...)
}

func subscribeInline(t *testing.T, srv *mqttserver.Server, filter string) *mqttReceived {
	t.Helper()
	r := &mqttReceived{}
	if err := srv.Subscribe(filter, 1, func(_ *mqttserver.Client, _ packets.Subscription, pk packets.Packet) {
		r.mu.Lock()
		r.msgs = append(r.msgs, pk)
		r.mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMQTTNode(t *testing.T) {
	srv, f := mqttBroker(t, nil)
	got := subscribeInline(t, srv, "sites/#")
	out, _, err := runIntegration(t, f, "core.mqtt", map[string]any{"topic": "sites/{{ $json.site }}/status", "qos": "1"}, "",
		Item{JSON: map[string]any{"site": "lon", "up": true}}, Item{JSON: map[string]any{"site": "par", "up": false}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0]) != 2 || out[0][1].JSON["topic"] != "sites/par/status" || out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("published: %v", out)
	}
	waitFor(t, func() bool { return len(got.all()) == 2 })
	if m := got.all()[0]; m.TopicName != "sites/lon/status" || string(m.Payload) != `{"site":"lon","up":true}` {
		t.Fatalf("a message: %s %s", m.TopicName, m.Payload)
	}
	// Retained text, at QoS 0.
	if _, _, err = runIntegration(t, f, "core.mqtt", map[string]any{"topic": "sites/lon/note", "message": "maintenance", "qos": "0", "retain": true}, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(got.all()) == 3 })
	// A wrong password is refused and not shown.
	bad := protoResources("mqtt", map[string]any{"host": f.res["res"].Values["host"], "port": f.res["res"].Values["port"], "user": "flows", "password": "wrong-mqtt-pw"})
	_, _, err = runIntegration(t, bad, "core.mqtt", map[string]any{"topic": "a", "message": "x", "timeout": 5.0}, "")
	if err == nil || !strings.Contains(err.Error(), "could not connect") || strings.Contains(err.Error(), "wrong-mqtt-pw") {
		t.Fatalf("a wrong password: %v", err)
	}
	for params, want := range map[string]string{
		`{}`:                        "name the topic",
		`{"topic":"a/+/b"}`:         "has a wildcard",
		`{"topic":"a","qos":"3"}`:   "qos",
		`{"topic":"a","timeout":0}`: "a timeout is 1",
	} {
		if p := checkProblemsJSON(t, "core.mqtt", params); !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

func TestMQTTTLS(t *testing.T) {
	config, pool := testCertificate(t)
	testRoots = pool
	defer func() { testRoots = nil }()
	srv, f := mqttBroker(t, config)
	got := subscribeInline(t, srv, "secure")
	if _, _, err := runIntegration(t, f, "core.mqtt", map[string]any{"topic": "secure", "message": "x"}, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(got.all()) == 1 })
	// Without the test roots, the certificate is not trusted.
	testRoots = nil
	if _, _, err := runIntegration(t, f, "core.mqtt", map[string]any{"topic": "secure", "message": "x", "timeout": 5.0}, ""); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("an untrusted certificate: %v", err)
	}
}

func TestMQTTTrigger(t *testing.T) {
	srv, f := mqttBroker(t, nil)
	// A broker that takes the session over before it has read the last
	// connection's acknowledgement sends that message again, marked as a
	// duplicate: QoS 1 is at least once, so such a copy is skipped.
	seen := map[string]bool{}
	fresh := func(tl *testListener) map[string]any {
		t.Helper()
		for {
			it := tl.next()
			k := fmt.Sprint(it["topic"], " ", it["payload"])
			if it["duplicate"] == true && seen[k] {
				continue
			}
			seen[k] = true
			return it
		}
	}
	params := map[string]any{"topics": []any{"sensors/+/temp", "alerts/#"}, "qos": "1"}
	tl := startListener(t, f, "trigger.mqtt", params)
	tl.ready()
	if err := srv.Publish("sensors/k1/temp", []byte(`{"c":21.5}`), false, 1); err != nil {
		t.Fatal(err)
	}
	it := fresh(tl)
	if it["topic"] != "sensors/k1/temp" || it["payload"].(map[string]any)["c"] != 21.5 || it["retained"] != false {
		t.Fatalf("a message: %v", it)
	}
	srv.Publish("alerts/disk/full", []byte("90%"), false, 1)
	if it := fresh(tl); it["topic"] != "alerts/disk/full" || it["payload"] != "90%" {
		t.Fatalf("a second filter: %v", it)
	}
	srv.Publish("other", []byte("x"), false, 1)
	tl.none(200 * time.Millisecond)
	if err := tl.stop(); err != nil {
		t.Fatalf("stopping: %v", err)
	}
	// The session outlives the connection: a QoS 1 message published
	// while the trigger is away arrives when it is back.
	srv.Publish("alerts/away", []byte("queued"), false, 1)
	tl = startListener(t, f, "trigger.mqtt", params)
	if it := fresh(tl); it["topic"] != "alerts/away" {
		t.Fatalf("after reconnecting: %v", it)
	}
	tl.stop()
	// A message whose run cannot start is not acknowledged: the broker
	// sends it again.
	tl = startListenerWith(t, f, "trigger.mqtt", params, func(tl *testListener) { tl.fail = errors.New("the owner may not run the Flow") })
	tl.ready()
	srv.Publish("alerts/retry", []byte("again"), false, 1)
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "may not run") {
		t.Fatalf("ended with %v", err)
	}
	tl = startListener(t, f, "trigger.mqtt", params)
	if it := fresh(tl); it["topic"] != "alerts/retry" || it["payload"] != "again" {
		t.Fatalf("again: %v", it)
	}
	tl.stop()
	// After an edit, the session's old subscriptions run nothing.
	tl = startListener(t, f, "trigger.mqtt", map[string]any{"topics": []any{"alerts/#"}})
	tl.ready()
	srv.Publish("sensors/k2/temp", []byte("old"), false, 1)
	srv.Publish("alerts/new", []byte("new"), false, 1)
	if it := fresh(tl); it["topic"] != "alerts/new" {
		t.Fatalf("after an edit: %v", it)
	}
	tl.none(200 * time.Millisecond)
	tl.stop()
	// A filter the broker refuses ends the connection.
	tl = startListener(t, f, "trigger.mqtt", map[string]any{"topics": "denied/x"})
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "refused the subscription") {
		t.Fatalf("a refused filter: %v", err)
	}
	for params, want := range map[string]string{
		`{}`:                         "name a topic",
		`{"topics":["a/#/b"]}`:       "# is a whole level",
		`{"topics":["a/b+"]}`:        "+ is a whole level",
		`{"topics":["a"],"qos":"5"}`: "qos",
	} {
		if p := checkProblemsJSON(t, "trigger.mqtt", params); !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

func TestMQTTMatch(t *testing.T) {
	for _, c := range []struct {
		filter, topic string
		want          bool
	}{
		{"a/b", "a/b", true}, {"a/b", "a/c", false}, {"a/+", "a/b", true}, {"a/+", "a/b/c", false},
		{"a/#", "a", true}, {"a/#", "a/b/c", true}, {"#", "a/b", true}, {"+/b", "a/b", true},
		{"#", "$SYS/x", false}, {"$SYS/#", "$SYS/x", true}, {"a/+/c", "a//c", true}, {"a", "a/b", false},
	} {
		if got := mqttMatch(c.filter, c.topic); got != c.want {
			t.Errorf("%s %s: %v", c.filter, c.topic, got)
		}
	}
}
