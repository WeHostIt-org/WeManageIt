//go:build !probe_lean

package probe

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/twmb/franz-go/pkg/kfake"
)

func fakeKafka(t *testing.T, opts ...kfake.Opt) []string {
	t.Helper()
	c, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(1), kfake.SeedTopics(1, "uptime")}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c.ListenAddrs()
}

func TestKafkaProducer(t *testing.T) {
	plain := fakeKafka(t)
	auto := fakeKafka(t, kfake.AllowAutoTopicCreation())
	sasl := fakeKafka(t, kfake.EnableSASL(), kfake.Superuser("PLAIN", "bob", "kafka-pw"), kfake.Superuser("SCRAM-SHA-512", "eve", "scram-pw"))
	h := httptest.NewUnstartedServer(nil)
	h.StartTLS()
	tlsCfg := h.TLS.Clone()
	tlsCfg.NextProtos = nil
	h.Close()
	secure := fakeKafka(t, kfake.TLS(tlsCfg))

	cases := []struct {
		name string
		k    Kafka
		up   bool
		msg  string
	}{
		{"produce", Kafka{Brokers: plain, Topic: "uptime"}, true, "message produced to uptime (partition 0, offset 0)"},
		{"custom message", Kafka{Brokers: plain, Topic: "uptime", Message: "hi"}, true, "message produced to uptime (partition 0, offset 1)"},
		{"comma-separated brokers", Kafka{Brokers: []string{strings.Join(plain, ",")}, Topic: "uptime"}, true, "message produced to uptime"},
		{"unknown topic", Kafka{Brokers: plain, Topic: "missing"}, false, "producing to missing: "},
		{"auto-created topic", Kafka{Brokers: auto, Topic: "fresh", AllowAutoCreate: true}, true, "message produced to fresh"},
		{"sasl plain", Kafka{Brokers: sasl, Topic: "uptime", SASLMechanism: "plain", SASLUsername: "bob", SASLPassword: "kafka-pw"}, true, "message produced"},
		{"sasl scram", Kafka{Brokers: sasl, Topic: "uptime", SASLMechanism: "scram-sha-512", SASLUsername: "eve", SASLPassword: "scram-pw"}, true, "message produced"},
		{"sasl wrong password", Kafka{Brokers: sasl, Topic: "uptime", SASLMechanism: "plain", SASLUsername: "bob", SASLPassword: "bad-pw"}, false, "connecting: "},
		{"ssl", Kafka{Brokers: secure, Topic: "uptime", SSL: true}, true, "message produced"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			k := c.k
			s := &Spec{Type: "kafka-producer", Kafka: &k, TimeoutMs: 5000, IgnoreTLS: true}
			if err := Validate(s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), s, nil)
			if r.Up != c.up || !strings.HasPrefix(r.Message, c.msg) {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, c.up, c.msg)
			}
			if strings.Contains(r.Message, "bad-pw") {
				t.Fatalf("message %q leaks the password", r.Message)
			}
			if k.SSL && r.Cert == nil {
				t.Fatalf("no certificate recorded")
			}
		})
	}
}

func TestKafkaValidate(t *testing.T) {
	for _, c := range []struct {
		k    *Kafka
		want string
	}{
		{nil, "at least one broker"},
		{&Kafka{Brokers: []string{" "}, Topic: "t"}, "at least one broker"},
		{&Kafka{Brokers: []string{"b:9092"}}, "topic is required"},
		{&Kafka{Brokers: []string{"b:9092"}, Topic: "t", SASLMechanism: "gssapi"}, "SASL mechanism must be one of"},
		{&Kafka{Brokers: []string{"b:9092"}, Topic: "t", SASLMechanism: "plain"}, "SASL username is required"},
		{&Kafka{Brokers: []string{"b:9092"}, Topic: "t"}, ""},
	} {
		err := Validate(&Spec{Type: "kafka-producer", Kafka: c.k})
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Validate(%+v) = %v, want %q", c.k, err, c.want)
		}
	}
}
