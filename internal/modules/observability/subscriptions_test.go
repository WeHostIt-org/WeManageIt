package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mqttserver "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"wemanageit/internal/modules/credentials"
)

// brokerConnections stands in for the Connections module.
type brokerConnections struct {
	credentials.Resources
	values map[string]any
	admin  atomic.Bool
	err    error
}

func (c *brokerConnections) Resource(_ context.Context, use credentials.Use, kinds ...string) (credentials.Resource, error) {
	if c.err != nil {
		return credentials.Resource{}, c.err
	}
	return credentials.Resource{ID: use.Credential, Name: "Shop Kafka", Type: kinds[0], Values: c.values, AdminSaved: c.admin.Load()}, nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("never: " + what)
}

// A subscription to an MQTT broker: refused without a step-up, previewed
// without storing, kept as labelled metrics, its secret bound to the
// broker it was entered for, and stopped when it is deleted.
func TestSubscriptionMQTT(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	recent := false
	m.Recent = func(w http.ResponseWriter, _ *http.Request) bool {
		if !recent {
			w.WriteHeader(403)
		}
		return recent
	}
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
	closeBroker := sync.OnceFunc(func() { _ = srv.Close() })
	defer closeBroker()

	in := map[string]any{
		"name": "Line Temperatures", "kind": "mqtt", "topics": []string{"factory/{line}/state"}, "enabled": true, "environmentId": envA,
		"broker": map[string]any{"addresses": l.Address(), "user": "observe", "allowPrivate": true}, "password": "secret-pw",
		"config": map[string]any{"mapping": map[string]any{"signal": "metrics", "metrics": []map[string]any{{"name": "line_temperature_celsius", "value": "temp"}}}},
	}
	with := func(kv ...any) map[string]any {
		out := map[string]any{}
		for k, v := range in {
			out[k] = v
		}
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == nil {
				delete(out, kv[i].(string))
			} else {
				out[kv[i].(string)] = kv[i+1]
			}
		}
		return out
	}
	post := func(path string, body any) *httptest.ResponseRecorder {
		return call(t, private, "POST", "/api/observe/subscriptions"+path, body, adminUser, nil)
	}
	if w := call(t, private, "GET", "/api/observe/subscriptions", nil, viewerUser, nil); w.Code != 403 {
		t.Fatalf("a viewer listed them: %d", w.Code)
	}
	if w := post("", in); w.Code != 403 {
		t.Fatalf("a secret and a private address without a step-up: %d", w.Code)
	}
	recent = true
	for name, bad := range map[string]map[string]any{
		"kind": with("kind", "amqp"), "topic": with("topics", []string{"a/#/b"}), "no topics": with("topics", []string{}), "address": with("broker", map[string]any{}),
		"two addresses": with("broker", map[string]any{"addresses": "a, b"}), "mapping": with("config", map[string]any{}), "name": with("name", ""),
		"connection": with("broker", map[string]any{"connectionId": envA}),
	} {
		if w := post("", bad); w.Code != 400 {
			t.Errorf("%s accepted: %d %s", name, w.Code, w.Body)
		}
	}

	// The preview hears messages and stores nothing.
	stop := make(chan struct{})
	go func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				_ = srv.Publish("factory/l9/state", []byte(`{"temp": 5, "state": "running"}`), false, 1)
			}
		}
	}()
	w := post("/preview", in)
	close(stop)
	var p SubscriptionPreview
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != 200 || len(p.Messages) != previewMessages {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	if r := p.Messages[0].Rows; len(r) != 1 || r[0].Metric != "line_temperature_celsius" || *r[0].Value != 5 || r[0].Labels["line"] != "l9" {
		t.Fatalf("preview rows: %+v", p.Messages[0])
	}
	w = post("/preview", with("password", nil, "messages", []map[string]any{{"topic": "factory/l1/state", "body": "hot"}, {"topic": "factory/l1/state", "body": `{"temp":1}`}}))
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || len(p.Messages) != 2 || p.Messages[0].Error == "" || len(p.Messages[1].Rows) != 1 {
		t.Fatalf("mapped again: %d %s", w.Code, w.Body)
	}
	if w := post("/preview", with("password", "wrong-secret")); w.Code != 502 || strings.Contains(w.Body.String(), "wrong-secret") {
		t.Fatalf("a wrong password: %d %s", w.Code, w.Body)
	}

	w = post("", in)
	var s Subscription
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != 201 || !s.Auth["password"] || strings.Contains(w.Body.String(), "secret-pw") {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	path := "/api/observe/subscriptions/" + s.ID
	put := func(body any) *httptest.ResponseRecorder { return call(t, private, "PUT", path, body, adminUser, nil) }
	get := func() Subscription {
		list, err := m.loadSubscriptions(context.Background(), `WHERE id::text=$1`, s.ID)
		if err != nil || len(list) != 1 {
			t.Fatal(err, len(list))
		}
		return list[0]
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { m.subscribeLoop(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()
	eventually(t, "connected", func() bool { return get().Status.State == "connected" })
	for i := range 10 {
		_ = srv.Publish("factory/l1/state", []byte(fmt.Sprintf(`{"temp": %d}`, 20+i)), false, 1)
		time.Sleep(2 * time.Millisecond)
	}
	_ = srv.Publish("factory/l2/state", []byte(`broken`), false, 1)
	stored := func(line string) (n int) {
		if err := m.Store.Flush(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := m.Store.DB.QueryRow(context.Background(), `SELECT count(*) FROM obs_series WHERE metric='line_temperature_celsius' AND labels->>'line'=$1
			AND labels->>'wmi_source'='mqtt:Line Temperatures' AND environment_id=$2`, line, envA).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	eventually(t, "counted", func() bool { st := get().Status; return st.Accepted == 10 && st.Rejected == 1 })
	if st := get().Status; st.PerMinute != 11 || st.LastMessage == nil || len(st.Recent) != 1 || !strings.HasPrefix(st.Recent[0].Reason, "factory/l2/state: ") {
		t.Fatalf("status: %+v", st)
	}
	if stored("l1") != 1 || stored("l9") != 0 {
		t.Fatalf("stored l1 %d, l9 %d", stored("l1"), stored("l9"))
	}

	// The stored password goes to no other broker.
	moved := with("password", nil, "version", s.Version, "broker", map[string]any{"addresses": "192.0.2.1", "user": "observe", "allowPrivate": true})
	if w := put(moved); w.Code != 400 || !strings.Contains(w.Body.String(), "enter it again") {
		t.Fatalf("a stored password moved: %d %s", w.Code, w.Body)
	}
	if w := post("/preview", with("password", nil, "id", s.ID, "broker", moved["broker"])); w.Code != 400 {
		t.Fatalf("a preview moved a stored password: %d %s", w.Code, w.Body)
	}
	if w := put(with("password", nil, "version", 99)); w.Code != 409 {
		t.Fatalf("an old version: %d", w.Code)
	}
	// Changed, it listens to the new topic with the password it has.
	if w := put(with("password", nil, "version", s.Version, "topics", []string{"plant/{line}"})); w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	eventually(t, "connected again", func() bool {
		_ = srv.Publish("plant/l3", []byte(`{"temp": 1}`), false, 1)
		return stored("l3") == 1
	})
	closeBroker()
	eventually(t, "retrying", func() bool { st := get().Status; return st.State == "retrying" && st.Error != "" && st.NextTry != nil })
	if w := put(with("password", nil, "version", s.Version+1, "topics", []string{"plant/{line}"}, "enabled", false)); w.Code != 200 || get().Status.State != "off" {
		t.Fatalf("turned off: %d %+v", w.Code, get().Status)
	}
	if w := call(t, private, "DELETE", path, nil, adminUser, nil); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
}

// A subscription to a Kafka Connection keeps whole messages as log lines,
// and reaches a private address only when an administrator saved the
// Connection.
func TestSubscriptionKafkaConnection(t *testing.T) {
	m, db := testModule(t)
	seed(t, m, db)
	private, _ := mux(m)
	k, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "orders"))
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	conn := &brokerConnections{values: map[string]any{"brokers": strings.Join(k.ListenAddrs(), ","), "sasl": "none", "tls": false}}
	m.Connections = conn
	uses := make(chan error, 100)
	m.ConnectionUsed = func(_ context.Context, _ credentials.Use, err error) { uses <- err }
	in := map[string]any{"name": "Order Events", "kind": "kafka", "topics": []string{"orders"}, "enabled": true,
		"broker": map[string]any{"workspaceId": envB, "connectionId": envA},
		"config": map[string]any{"fromStart": true, "mapping": map[string]any{"signal": "logs", "body": "$"}}}
	conn.err = errors.New("You may not use Shop Kafka")
	if w := call(t, private, "POST", "/api/observe/subscriptions", in, adminUser, nil); w.Code != 400 || <-uses == nil {
		t.Fatalf("a Connection the caller may not use: %d %s", w.Code, w.Body)
	}
	conn.err = nil
	w := call(t, private, "POST", "/api/observe/subscriptions", in, adminUser, nil)
	var s Subscription
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || w.Code != 201 || s.Broker.ConnectionName != "Shop Kafka" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	c, err := kgo.NewClient(kgo.SeedBrokers(k.ListenAddrs()...), kgo.DefaultProduceTopic("orders"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	line := `{"id": 7,  "level": "error"}`
	if err := c.ProduceSync(context.Background(), kgo.StringRecord(line), kgo.StringRecord("plain text")).FirstErr(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { m.subscribeLoop(ctx); close(ended) }()
	defer func() { cancel(); <-ended }()
	status := func() SubscriptionStatus {
		list, err := m.loadSubscriptions(context.Background(), "")
		if err != nil || len(list) != 1 {
			t.Fatal(err, len(list))
		}
		return list[0].Status
	}
	eventually(t, "refused the private address", func() bool { st := status(); return st.State == "retrying" && st.Accepted == 0 })
	conn.admin.Store(true)
	in["version"] = 1
	if w := call(t, private, "PUT", "/api/observe/subscriptions/"+s.ID, in, adminUser, nil); w.Code != 200 {
		t.Fatalf("change: %d %s", w.Code, w.Body)
	}
	eventually(t, "stored", func() bool { return status().Accepted == 2 })
	var n int
	if err := m.Store.DB.QueryRow(context.Background(), `SELECT count(*) FROM obs_logs WHERE body=ANY($1)`, []string{line, "plain text"}).Scan(&n); err != nil || n != 2 {
		t.Fatalf("lines kept as sent: %d %v", n, err)
	}
}
