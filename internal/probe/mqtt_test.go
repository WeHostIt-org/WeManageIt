//go:build !probe_lean

package probe

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	mqttserver "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
)

// fakeBroker runs an in-process broker holding retained messages and
// returns its TCP address.
func fakeBroker(t *testing.T, retained map[string]string) string {
	t.Helper()
	srv := mqttserver.New(&mqttserver.Options{InlineClient: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err := srv.AddHook(new(auth.Hook), &auth.Options{Ledger: &auth.Ledger{
		Auth: auth.AuthRules{{Username: "probe", Password: "mq-pw", Allow: true}, {Remote: "inline", Allow: true}},
	}}); err != nil {
		t.Fatal(err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "t", Address: "127.0.0.1:0"})
	if err := srv.AddListener(tcp); err != nil {
		t.Fatal(err)
	}
	if err := srv.Serve(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	for topic, payload := range retained {
		if err := srv.Publish(topic, []byte(payload), true, 0); err != nil {
			t.Fatal(err)
		}
	}
	return tcp.Address()
}

func TestMQTT(t *testing.T) {
	addr := fakeBroker(t, map[string]string{
		"home/status": `{"state":"online","battery":{"level":87}}`,
	})
	cases := []struct {
		name string
		s    Spec
		up   bool
		msg  string
	}{
		{"keyword", Spec{URL: "mqtt://" + addr, MQTT: &MQTT{Topic: "home/status", SuccessMessage: "online"}},
			true, `topic home/status: {"state":"online","battery":{"level":87}}`},
		{"keyword mismatch", Spec{URL: "tcp://" + addr, MQTT: &MQTT{Topic: "home/status", SuccessMessage: "offline"}},
			false, `message mismatch on home/status: {"state":"online"`},
		{"json query", Spec{Hostname: addr, JSONQuery: "battery.level", JSONOperator: ">", ExpectedValue: "50",
			MQTT: &MQTT{Topic: "home/status", CheckType: "json-query"}}, true, `query returned "87", expected > "50"`},
		{"json query mismatch", Spec{Hostname: addr, JSONQuery: "state", ExpectedValue: "offline",
			MQTT: &MQTT{Topic: "home/status", CheckType: "json-query"}}, false, `query returned "online", expected == "offline"`},
		{"wildcard topic", Spec{URL: "mqtt://" + addr, MQTT: &MQTT{Topic: "home/#", SuccessMessage: "online"}},
			true, "topic home/status:"},
		{"no message", Spec{URL: "mqtt://" + addr, TimeoutMs: 500, MQTT: &MQTT{Topic: "quiet/topic"}},
			false, "timed out after 500ms: no message on quiet/topic"},
		{"wrong password", Spec{URL: "mqtt://" + addr, MQTT: &MQTT{Topic: "home/status", Password: "bad-pw"}},
			false, "connecting: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := c.s
			s.Type = "mqtt"
			if s.TimeoutMs == 0 {
				s.TimeoutMs = 3000
			}
			if s.MQTT.Password == "" {
				s.MQTT.Username, s.MQTT.Password = "probe", "mq-pw"
			} else {
				s.MQTT.Username = "probe"
			}
			if err := Validate(&s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), &s, nil)
			if r.Up != c.up || !strings.HasPrefix(r.Message, c.msg) {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, c.up, c.msg)
			}
			if strings.Contains(r.Message, "bad-pw") {
				t.Fatalf("message %q leaks the password", r.Message)
			}
		})
	}
}

func TestMQTTBroker(t *testing.T) {
	cases := []struct {
		s    Spec
		want string
	}{
		{Spec{Hostname: "broker"}, "tcp://broker:1883"},
		{Spec{Hostname: "mqtt://broker", Port: 1884}, "tcp://broker:1884"},
		{Spec{URL: "mqtts://broker"}, "ssl://broker:8883"},
		{Spec{URL: "wss://broker", MQTT: &MQTT{WebsocketPath: "mqtt"}}, "wss://broker:443/mqtt"},
		{Spec{URL: "ws://user:pw@broker:9001/ws"}, "ws://broker:9001/ws"},
	}
	for _, c := range cases {
		u, err := mqttBroker(&c.s)
		if err != nil || u.String() != c.want {
			t.Errorf("mqttBroker(%+v) = %v, %v; want %s", c.s, u, err, c.want)
		}
	}
	for _, c := range []struct {
		s    Spec
		want string
	}{
		{Spec{}, "topic is required"},
		{Spec{MQTT: &MQTT{Topic: "t"}}, "broker URL or hostname is required"},
		{Spec{URL: "http://b", MQTT: &MQTT{Topic: "t"}}, "is not mqtt, mqtts, ws or wss"},
		{Spec{URL: "mqtt://b", MQTT: &MQTT{Topic: "t", CheckType: "json-query"}}, "JSON query is required"},
	} {
		c.s.Type = "mqtt"
		if err := Validate(&c.s); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Validate(%+v) = %v, want %q", c.s, err, c.want)
		}
	}
}
