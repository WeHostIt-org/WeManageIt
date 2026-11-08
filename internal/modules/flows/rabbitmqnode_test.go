package flows

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"wemanageit/internal/modules/credentials"
)

// fakeAMQP is a broker session for the RabbitMQ tests.
type fakeAMQP struct {
	mu         sync.Mutex
	published  []amqpMessage
	returned   int
	deliveries chan amqp.Delivery
	queue      string
	prefetch   int
	acks       []string
	closed     error
}

func (f *fakeAMQP) Publish(_ context.Context, msgs []amqpMessage) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.published = append(f.published, msgs...)
	return f.returned, nil
}

func (f *fakeAMQP) Consume(_ context.Context, queue string, prefetch int) (<-chan amqp.Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queue, f.prefetch = queue, prefetch
	if queue == "missing" {
		return nil, errors.New(`Exception (404) Reason: "NOT_FOUND - no queue 'missing'"`)
	}
	return f.deliveries, nil
}

func (f *fakeAMQP) Closed() error { return f.closed }
func (f *fakeAMQP) Close() error  { return nil }

func (f *fakeAMQP) Ack(tag uint64, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acks = append(f.acks, "ack "+strconv.FormatUint(tag, 10))
	return nil
}

func (f *fakeAMQP) Nack(tag uint64, _ bool, requeue bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.acks = append(f.acks, "nack "+strconv.FormatUint(tag, 10)+" requeue="+strconv.FormatBool(requeue))
	return nil
}

func (f *fakeAMQP) Reject(tag uint64, requeue bool) error { return f.Nack(tag, false, requeue) }

func (f *fakeAMQP) acked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.acks...)
}

func (f *fakeAMQP) deliver(tag uint64, body string, headers amqp.Table) {
	f.deliveries <- amqp.Delivery{Acknowledger: f, DeliveryTag: tag, Body: []byte(body), Headers: headers, Exchange: "orders", RoutingKey: "eu",
		ContentType: "application/json", MessageId: "m" + strconv.FormatUint(tag, 10), Timestamp: time.Date(2026, 11, 7, 10, 0, 0, 0, time.UTC)}
}

// useFakeAMQP makes the nodes open fake. The resource it gets is kept.
func useFakeAMQP(t *testing.T, fake *fakeAMQP) *[]*protoRes {
	t.Helper()
	var opened []*protoRes
	prev := amqpOpen
	amqpOpen = func(_ context.Context, p *protoRes, _ time.Duration) (amqpSession, error) {
		opened = append(opened, p)
		return fake, nil
	}
	t.Cleanup(func() { amqpOpen = prev })
	return &opened
}

func TestRabbitMQNode(t *testing.T) {
	fake := &fakeAMQP{}
	useFakeAMQP(t, fake)
	f := protoResources("amqp", map[string]any{"host": "mq.example.com", "user": "flows", "password": "amqp-secret-pw"})
	out, _, err := runIntegration(t, f, "core.rabbitmq", map[string]any{"exchange": "orders", "routingKey": "{{ $json.region }}",
		"headers": []any{map[string]any{"name": "source", "value": "wmi"}}},
		"", Item{JSON: map[string]any{"id": "a1", "region": "eu"}}, Item{JSON: map[string]any{"id": "a2", "region": "us"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out[0]) != 2 || out[0][1].JSON["routingKey"] != "us" || out[0][1].PairedItem[0].Item != 1 {
		t.Fatalf("published: %v", out)
	}
	m := fake.published[0]
	if m.Exchange != "orders" || m.RoutingKey != "eu" || string(m.Body) != `{"id":"a1","region":"eu"}` || m.ContentType != "application/json" ||
		m.DeliveryMode != amqp.Persistent || m.Headers["source"] != "wmi" {
		t.Fatalf("a message: %+v", m)
	}
	// Text, not persistent, to the default exchange.
	fake.published = nil
	if _, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"routingKey": "jobs", "message": "hello", "persistent": false}, ""); err != nil {
		t.Fatal(err)
	}
	if m := fake.published[0]; m.Exchange != "" || string(m.Body) != "hello" || m.ContentType != "text/plain" || m.DeliveryMode == amqp.Persistent {
		t.Fatalf("a text message: %+v", m)
	}
	// Unrouted messages fail the node, unless allowed.
	fake.returned = 1
	_, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"exchange": "orders", "routingKey": "nowhere", "message": "x"}, "")
	if err == nil || !strings.Contains(err.Error(), "no queue took 1 of the 1 messages") {
		t.Fatalf("unrouted: %v", err)
	}
	if _, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"exchange": "orders", "routingKey": "nowhere", "message": "x", "mandatory": false}, ""); err != nil {
		t.Fatalf("unrouted, allowed: %v", err)
	}
	for params, want := range map[string]string{
		`{}`:                               "name the exchange or",
		`{"routingKey":"q","timeout":500}`: "a timeout is 1 to 300",
		`{"exchange":"` + strings.Repeat("x", 256) + `"}`: "at most 255 bytes",
	} {
		if p := checkProblemsJSON(t, "core.rabbitmq", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

func TestRabbitMQTrigger(t *testing.T) {
	fake := &fakeAMQP{deliveries: make(chan amqp.Delivery, 10)}
	useFakeAMQP(t, fake)
	f := protoResources("amqp", map[string]any{"host": "mq.example.com"})
	tl := startListener(t, f, "trigger.rabbitmq", map[string]any{"queue": "orders.eu", "prefetch": 5.0})
	tl.ready()
	fake.deliver(1, `{"id":7}`, amqp.Table{"trace": "t-1", "attempt": int32(2), "raw": []byte{0xff}, "nested": amqp.Table{"a": true}})
	it := tl.next()
	if it["queue"] != "orders.eu" || it["routingKey"] != "eu" || it["payload"].(map[string]any)["id"] != 7.0 || it["messageId"] != "m1" ||
		it["timestamp"] != "2026-11-07T10:00:00Z" || it["redelivered"] != false {
		t.Fatalf("a message: %v", it)
	}
	h := it["headers"].(map[string]any)
	if h["trace"] != "t-1" || h["attempt"] != int32(2) || h["raw"].(map[string]any)["base64"] != "/w==" || h["nested"].(map[string]any)["a"] != true {
		t.Fatalf("headers: %v", h)
	}
	if fake.prefetch != 5 {
		t.Fatalf("prefetch %d", fake.prefetch)
	}
	waitFor(t, func() bool { return len(fake.acked()) == 1 })
	if got := fake.acked(); got[0] != "ack 1" {
		t.Fatalf("acks: %v", got)
	}
	tl.stop()
	// A message whose run cannot start goes back to the queue.
	tl = startListenerWith(t, f, "trigger.rabbitmq", map[string]any{"queue": "orders.eu"}, func(tl *testListener) { tl.fail = errors.New("the owner may not run the Flow") })
	tl.ready()
	fake.deliver(2, "plain", nil)
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "may not run") {
		t.Fatalf("ended with %v", err)
	}
	if got := fake.acked(); len(got) != 2 || got[1] != "nack 2 requeue=true" {
		t.Fatalf("acks: %v", got)
	}
	// A broker that closes the channel ends the connection, with its reason.
	fake.closed = errors.New(`Exception (320) Reason: "CONNECTION_FORCED"`)
	tl = startListener(t, f, "trigger.rabbitmq", map[string]any{"queue": "orders.eu"})
	tl.ready()
	close(fake.deliveries)
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "CONNECTION_FORCED") {
		t.Fatalf("closed: %v", err)
	}
	tl = startListener(t, f, "trigger.rabbitmq", map[string]any{"queue": "missing"})
	if err := tl.ended(); err == nil || !strings.Contains(err.Error(), "could not consume missing") {
		t.Fatalf("a missing queue: %v", err)
	}
	for params, want := range map[string]string{
		`{}`:                           "name the queue",
		`{"queue":"q","prefetch":0}`:   "prefetch is a whole number",
		`{"queue":"q","prefetch":2.5}`: "prefetch is a whole number",
	} {
		if p := checkProblemsJSON(t, "trigger.rabbitmq", params); !strings.Contains(p, want) {
			t.Errorf("%s: want %q, got %q", params, want, p)
		}
	}
}

// TestRabbitMQGuard checks the real dialler refuses a private address
// for a resource no administrator saved, and hides the password.
func TestRabbitMQGuard(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	values := map[string]any{"host": host, "port": mustAtoi(port), "user": "flows", "password": "amqp-guard-pw"}
	f := protoResources("amqp", values)
	r := f.res["res"]
	r.AdminSaved = false
	f.res["res"] = r
	_, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"routingKey": "q", "message": "x"}, "")
	if err == nil || !strings.Contains(err.Error(), "could not connect") || strings.Contains(err.Error(), "amqp-guard-pw") {
		t.Fatalf("a private address: %v", err)
	}
	// Allowed, the broker hangs up during the handshake.
	f = protoResources("amqp", values)
	_, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"routingKey": "q", "message": "x", "timeout": 5.0}, "")
	if err == nil || strings.Contains(err.Error(), "amqp-guard-pw") {
		t.Fatalf("a closed connection: %v", err)
	}
}

func mustAtoi(s string) float64 {
	n, _ := strconv.Atoi(s)
	return float64(n)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestRabbitMQLive runs against a broker at WMI_TEST_AMQP_URL, such as
// amqp://guest:guest@127.0.0.1:5672/.
func TestRabbitMQLive(t *testing.T) {
	raw := os.Getenv("WMI_TEST_AMQP_URL")
	if raw == "" {
		t.Skip("WMI_TEST_AMQP_URL is not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := u.User.Password()
	values := map[string]any{"host": u.Hostname(), "port": mustAtoi(cmpOr(u.Port(), "5672")), "user": u.User.Username(), "password": pass,
		"vhost": cmpOr(strings.TrimPrefix(u.Path, "/"), "/"), "tls": u.Scheme == "amqps"}
	f := &fakeResources{res: map[string]credentials.Resource{"res": {ID: "res", Name: "amqp-live", Type: "amqp", Values: values, AdminSaved: true}}}
	queue := "wmi-flows-test-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	conn, err := amqp.Dial(raw)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ch.QueueDeclare(queue, false, true, false, false, nil); err != nil {
		t.Fatal(err)
	}
	defer ch.QueueDelete(queue, false, false, false)
	if _, _, err := runIntegration(t, f, "core.rabbitmq", map[string]any{"routingKey": queue}, "", Item{JSON: map[string]any{"n": 1.0}}); err != nil {
		t.Fatal(err)
	}
	tl := startListener(t, f, "trigger.rabbitmq", map[string]any{"queue": queue})
	tl.ready()
	if it := tl.next(); it["payload"].(map[string]any)["n"] != 1.0 {
		t.Fatalf("a message: %v", it)
	}
	tl.stop()
	_, _, err = runIntegration(t, f, "core.rabbitmq", map[string]any{"exchange": "amq.direct", "routingKey": "no-such-binding", "message": "x"}, "")
	if err == nil || !strings.Contains(err.Error(), "no queue took") {
		t.Fatalf("unrouted: %v", err)
	}
}
