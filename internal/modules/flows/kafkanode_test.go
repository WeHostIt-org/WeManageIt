package flows

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

func kafkaCluster(t *testing.T, opts ...kfake.Opt) *kfake.Cluster {
	t.Helper()
	c, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(1), kfake.SeedTopics(2, "orders", "audit")}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func kafkaResource(c *kfake.Cluster, extra map[string]any) *fakeResources {
	v := map[string]any{"brokers": strings.Join(c.ListenAddrs(), ",")}
	for k, x := range extra {
		v[k] = x
	}
	return protoResources("kafka", v)
}

func TestKafkaNode(t *testing.T) {
	c := kafkaCluster(t, kfake.EnableSASL(), kfake.Superuser("SCRAM-SHA-256", "flows", "kafka-secret-pw"))
	f := kafkaResource(c, map[string]any{"sasl": "scram-sha-256", "user": "flows", "password": "kafka-secret-pw"})
	out, _, err := runIntegration(t, f, "core.kafka", map[string]any{"topic": "orders", "key": "{{ $json.id }}",
		"headers": []any{map[string]any{"name": "source", "value": "wmi"}}},
		"", Item{JSON: map[string]any{"id": "a1", "total": 3.0}}, Item{JSON: map[string]any{"id": "a2", "total": 4.0}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0]) != 2 || out[0][0].JSON["topic"] != "orders" || out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("produced: %v", out)
	}
	// Read them back.
	cl, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...), kgo.ConsumeTopics("orders"), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.SASL(scramFor("flows", "kafka-secret-pw")))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []*kgo.Record
	for len(got) < 2 && ctx.Err() == nil {
		got = append(got, cl.PollFetches(ctx).Records()...)
	}
	if len(got) != 2 {
		t.Fatalf("%d records", len(got))
	}
	keys := map[string]string{string(got[0].Key): string(got[0].Value), string(got[1].Key): string(got[1].Value)}
	if keys["a1"] != `{"id":"a1","total":3}` || len(got[0].Headers) != 1 || string(got[0].Headers[0].Value) != "wmi" {
		t.Fatalf("records: %v %v", keys, got[0].Headers)
	}
	// A wrong password is refused, and never shown.
	f = kafkaResource(c, map[string]any{"sasl": "scram-sha-256", "user": "flows", "password": "wrong-kafka-pw"})
	_, _, err = runIntegration(t, f, "core.kafka", map[string]any{"topic": "orders", "message": "x", "timeout": 5.0}, "")
	if err == nil || strings.Contains(err.Error(), "wrong-kafka-pw") {
		t.Fatalf("a wrong password: %v", err)
	}
	for params, want := range map[string]string{
		`{}`:                        "name the topic",
		`{"topic":"bad topic"}`:     "a topic is letters",
		`{"topic":"t","timeout":0}`: "a timeout is 1",
	} {
		if p := checkProblemsJSON(t, "core.kafka", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

func TestKafkaTrigger(t *testing.T) {
	c := kafkaCluster(t)
	f := kafkaResource(c, nil)
	ctx := context.Background()
	producer, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	produce := func(topic, key, value string) {
		t.Helper()
		if err := producer.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(key), Value: []byte(value), Partition: 0,
			Headers: []kgo.RecordHeader{{Key: "trace", Value: []byte("t-1")}}}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	produce("orders", "k1", `{"order":1}`)
	params := map[string]any{"topics": []any{"orders", "audit"}, "group": "wmi-flows", "startFrom": "earliest"}
	tl := startListener(t, f, "trigger.kafka", params)
	tl.ready()
	it := tl.next()
	if it["topic"] != "orders" || it["key"] != "k1" || it["payload"].(map[string]any)["order"] != 1.0 || it["headers"].(map[string]any)["trace"] != "t-1" || it["timestamp"] == "" {
		t.Fatalf("a record: %v", it)
	}
	produce("audit", "", "plain")
	if it := tl.next(); it["topic"] != "audit" || it["payload"] != "plain" {
		t.Fatalf("a second topic: %v", it)
	}
	if err := tl.stop(); err != nil {
		t.Fatalf("stopping: %v", err)
	}
	// The group committed both records: a new listener starts after them,
	// even from the earliest.
	waitCommitted(t, c, "wmi-flows", 2)
	produce("orders", "k2", `{"order":2}`)
	tl = startListener(t, f, "trigger.kafka", params)
	tl.ready()
	if it := tl.next(); it["key"] != "k2" {
		t.Fatalf("after a restart: %v", it)
	}
	tl.none(300 * time.Millisecond)
	tl.stop()
	// A record whose run cannot start is not committed: the next
	// connection gets it again.
	produce("orders", "k3", `{"order":3}`)
	tl = startListenerWith(t, f, "trigger.kafka", params, func(tl *testListener) { tl.fail = fmt.Errorf("the owner may not run the Flow") })
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "may not run") {
		t.Fatalf("ended with %v", err)
	}
	tl = startListener(t, f, "trigger.kafka", params)
	if it := tl.next(); it["key"] != "k3" {
		t.Fatalf("a record again: %v", it)
	}
	tl.stop()
	for params, want := range map[string]string{
		`{"topics":["a"]}`:                               "name the consumer group",
		`{"group":"g"}`:                                  "name a topic",
		`{"topics":["a b"],"group":"g"}`:                 `topic "a b"`,
		`{"topics":["a"],"group":"g","startFrom":"now"}`: "startFrom is one of",
	} {
		if p := checkProblemsJSON(t, "trigger.kafka", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

// waitCommitted waits for a group to commit n records across its topics.
func waitCommitted(t *testing.T, c *kfake.Cluster, group string, n int64) {
	t.Helper()
	cl, err := kgo.NewClient(kgo.SeedBrokers(c.ListenAddrs()...))
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		req := kmsg.NewPtrOffsetFetchRequest()
		req.Group = group
		var sum int64
		resp, err := req.RequestWith(context.Background(), cl)
		if err == nil {
			for _, t := range resp.Topics {
				for _, p := range t.Partitions {
					if p.Offset > 0 {
						sum += p.Offset
					}
				}
			}
		}
		if sum >= n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("group %s committed %d of %d records (%v)", group, sum, n, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func scramFor(user, pass string) sasl.Mechanism {
	return scram.Auth{User: user, Pass: pass}.AsSha256Mechanism()
}
