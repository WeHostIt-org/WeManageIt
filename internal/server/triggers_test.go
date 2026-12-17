package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	mqttserver "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/twmb/franz-go/pkg/kfake"
	"github.com/twmb/franz-go/pkg/kgo"

	"wemanageit/internal/modules/triggers"
	"wemanageit/internal/platform"
)

// TestEventTriggers starts runs from every kind of source, each against
// an embedded broker or a stand-in for its API: email over SMTP and IMAP,
// WebSocket, PostgreSQL logical replication, MQTT, Kafka, NATS, SQS,
// Pub/Sub, Google Drive and Calendar, Nextcloud and Event Grid.
func TestEventTriggers(t *testing.T) {
	raw, deno := os.Getenv("TEST_DATABASE_URL"), os.Getenv("DENO_BIN")
	if raw == "" || deno == "" {
		t.Skip("TEST_DATABASE_URL and DENO_BIN required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	rootDB, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer rootDB.Close()
	schema := "triggers_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = rootDB.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer rootDB.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vault, _ := platform.NewVault(bytes.Repeat([]byte{23}, 32))
	app, err := NewWithOptions(db, vault, "setup", t.TempDir(), false, Options{StartLeaderLater: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	srv := httptest.NewServer(app)
	defer srv.Close()
	app.Actions.APIBase, app.Actions.Deno, app.Actions.DenoDir = srv.URL, deno, t.TempDir()
	smtpAddr := freeAddr(t)
	app.Triggers.SMTPAddr, app.Triggers.Interval, app.Triggers.Reconcile = smtpAddr, 300*time.Millisecond, 200*time.Millisecond
	startLeader(t, app)
	runCtx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); app.Triggers.Run(runCtx) }()
	defer func() {
		stop()
		<-done
	}()
	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	call := func(method, p string, body any, want int) []byte {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequestWithContext(ctx, method, srv.URL+p, bytes.NewReader(b))
		req.Header.Set("X-WMI-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s", method, p, res.StatusCode, data)
		}
		return data
	}
	call("POST", "/api/auth/setup", map[string]string{"username": "trig", "password": "trigger-password", "setupToken": "setup"}, 200)
	secret := func(name, value string) {
		call("PUT", "/api/stack-values/"+name, map[string]any{"value": value, "secret": true}, 200)
	}
	type trig struct {
		ID, Status, LastError, Address, Endpoint string
		Version                                  int
		Events                                   int64
	}
	// Each trigger runs its own Action, named after it, which takes the
	// event as its argument.
	create := func(name, kind string, config map[string]any, sec string) trig {
		t.Helper()
		var a struct{ ID string }
		json.Unmarshal(call("POST", "/api/actions", map[string]any{"name": name, "script": "export function main(event: any) { return event; }\n"}, 200), &a)
		var tr trig
		json.Unmarshal(call("POST", "/api/triggers", map[string]any{"name": name, "kind": kind, "config": config, "secret": sec,
			"actionId": a.ID, "argument": "event", "enabled": true}, 200), &tr)
		return tr
	}
	// eventsNow are the event arguments of the runs a trigger started.
	eventsNow := func(name string) []map[string]any {
		t.Helper()
		var out []map[string]any
		{
			rows, _ := db.Query(ctx, `SELECT id::text FROM jobs WHERE kind='action.run' AND label=$1 ORDER BY sequence`, "Action: "+name)
			var ids []string
			for rows.Next() {
				var id string
				rows.Scan(&id)
				ids = append(ids, id)
			}
			rows.Close()
			for _, id := range ids {
				var d struct {
					Inputs struct {
						Arguments map[string]any
					}
				}
				json.Unmarshal(call("GET", "/api/jobs/"+id+"/details", nil, 200), &d)
				ev, _ := d.Inputs.Arguments["event"].(map[string]any)
				out = append(out, ev)
			}
		}
		return out
	}
	// events waits for n of them.
	events := func(name string, n int) []map[string]any {
		t.Helper()
		var out []map[string]any
		for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			if out = eventsNow(name); len(out) >= n {
				return out
			}
		}
		var tr trig
		db.QueryRow(ctx, `SELECT status,last_error FROM event_triggers WHERE name=$1`, name).Scan(&tr.Status, &tr.LastError)
		t.Fatalf("%s: %d of %d events (%s: %s)", name, len(out), n, tr.Status, tr.LastError)
		return nil
	}
	listening := func(name string) {
		t.Helper()
		var status, last string
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			db.QueryRow(ctx, `SELECT status,last_error FROM event_triggers WHERE name=$1`, name).Scan(&status, &last)
			if status == "listening" {
				return
			}
		}
		t.Fatalf("%s is %s: %s", name, status, last)
	}

	// Validation.
	var probe struct{ ID string }
	json.Unmarshal(call("POST", "/api/actions", map[string]any{"name": "probe", "script": "export function main(event: any) { return event; }\n"}, 200), &probe)
	for _, bad := range []map[string]any{
		{"name": "x", "kind": "fax", "actionId": probe.ID},
		{"name": "x", "kind": "sqs", "actionId": probe.ID, "config": map[string]any{"queueUrl": "q", "region": "r"}},
		{"name": "x", "kind": "websocket", "actionId": probe.ID, "config": map[string]any{"url": "http://x"}},
		{"name": "x", "kind": "email", "actionId": probe.ID, "config": map[string]any{"mode": "smtp", "address": "Bad Address"}},
		{"name": "x", "kind": "eventgrid"},
		{"name": "x", "kind": "eventgrid", "actionId": probe.ID, "argument": "1x"},
		{"name": "x", "kind": "postgres", "actionId": probe.ID, "secret": "PG", "config": map[string]any{"publication": "Drop Table"}},
	} {
		call("POST", "/api/triggers", bad, 400)
	}

	// Event Grid: the validation handshake, then events; a wrong token is
	// refused.
	grid := create("grid", "eventgrid", nil, "")
	if !strings.Contains(grid.Endpoint, "/hooks/triggers/"+grid.ID+"?token=") {
		t.Fatalf("endpoint %q", grid.Endpoint)
	}
	endpoint := srv.URL + grid.Endpoint[strings.Index(grid.Endpoint, "/hooks/"):]
	post := func(address string, body string, header map[string]string) (int, string) {
		req, _ := http.NewRequest("POST", address, strings.NewReader(body))
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, body := post(endpoint, `[{"id":"1","eventType":"Microsoft.EventGrid.SubscriptionValidationEvent","data":{"validationCode":"abc-123"}}]`,
		map[string]string{"aeg-event-type": "SubscriptionValidation"}); code != 200 || !strings.Contains(body, `"validationResponse":"abc-123"`) {
		t.Fatalf("handshake %d %s", code, body)
	}
	if code, _ := post(srv.URL+"/hooks/triggers/"+grid.ID+"?token=wrong", `[]`, nil); code != 404 {
		t.Fatalf("wrong token %d", code)
	}
	if code, body := post(endpoint, `[{"id":"e1","eventType":"Microsoft.Storage.BlobCreated","subject":"/blobs/a.txt","data":{"size":3}},{"id":"e2","eventType":"Microsoft.Storage.BlobDeleted"}]`,
		map[string]string{"aeg-event-type": "Notification"}); code != 200 {
		t.Fatalf("events %d %s", code, body)
	}
	if ev := events("grid", 2); ev[0]["subject"] != "/blobs/a.txt" || ev[1]["id"] != "e2" {
		t.Fatalf("grid %+v", ev)
	}

	// Email over SMTP: the address carries the trigger's token.
	mail := create("mail", "email", map[string]any{"mode": "smtp", "address": "orders"}, "")
	if !strings.HasPrefix(mail.Address, "orders+") || !strings.HasSuffix(mail.Address, "@localhost") {
		t.Fatalf("address %q", mail.Address)
	}
	listening("mail")
	message := "From: buyer@example.com\r\nTo: " + mail.Address + "\r\nSubject: Order 7\r\n\r\nTwo boxes, please.\r\n"
	if err := smtp.SendMail(smtpAddr, nil, "buyer@example.com", []string{"orders+wrong@localhost"}, []byte(message)); err == nil || !strings.Contains(err.Error(), "550") {
		t.Fatalf("wrong token accepted: %v", err)
	}
	if err := smtp.SendMail(smtpAddr, nil, "buyer@example.com", []string{mail.Address}, []byte(message)); err != nil {
		t.Fatal(err)
	}
	if ev := events("mail", 1)[0]; ev["subject"] != "Order 7" || !strings.Contains(ev["text"].(string), "Two boxes") || ev["envelopeFrom"] != "buyer@example.com" {
		t.Fatalf("smtp %+v", ev)
	}

	// Email over IMAP: messages already there are skipped.
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("inbox-user", "inbox-pass")
	user.Create("INBOX", nil)
	mem.AddUser(user)
	imapSrv := imapserver.New(&imapserver.Options{NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}, InsecureAuth: true, Caps: map[imap.Cap]struct{}{imap.CapIMAP4rev1: {}}})
	imapL, _ := net.Listen("tcp", "127.0.0.1:0")
	go imapSrv.Serve(imapL)
	defer imapSrv.Close()
	deliver := func(subject string) {
		c, err := imapclient.DialInsecure(imapL.Addr().String(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if err = c.Login("inbox-user", "inbox-pass").Wait(); err != nil {
			t.Fatal(err)
		}
		body := "From: a@example.com\r\nSubject: " + subject + "\r\n\r\nbody of " + subject + "\r\n"
		cmd := c.Append("INBOX", int64(len(body)), nil)
		cmd.Write([]byte(body))
		cmd.Close()
		if _, err = cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	deliver("old")
	secret("IMAP_LOGIN", "inbox-user:inbox-pass")
	create("imap", "email", map[string]any{"mode": "imap", "host": imapL.Addr().String(), "security": "none"}, "IMAP_LOGIN")
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var has bool
		db.QueryRow(ctx, `SELECT state ? 'lastUid' FROM event_triggers WHERE name='imap'`).Scan(&has)
		if has {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the IMAP trigger did not poll")
		}
	}
	deliver("new one")
	deliver("newer one")
	if ev := events("imap", 2); ev[0]["subject"] != "new one" || ev[1]["subject"] != "newer one" {
		t.Fatalf("imap %+v", ev)
	}

	// WebSocket: the initial message is sent, each message runs.
	var wsGot sync.Map
	wsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_, hello, err := c.Read(r.Context())
		if err != nil {
			return
		}
		wsGot.Store("hello", string(hello))
		wsGot.Store("auth", r.Header.Get("Authorization"))
		c.Write(r.Context(), websocket.MessageText, []byte(`{"price":10}`))
		c.Write(r.Context(), websocket.MessageText, []byte(`plain text`))
		<-r.Context().Done()
	}))
	defer wsSrv.Close()
	secret("WS_AUTH", "Bearer ws-token")
	create("ws", "websocket", map[string]any{"url": "ws" + strings.TrimPrefix(wsSrv.URL, "http"), "initialMessages": []string{`{"subscribe":"prices"}`}}, "WS_AUTH")
	if ev := events("ws", 2); fmt.Sprint(ev[0]["message"]) != "map[price:10]" || ev[1]["message"] != "plain text" {
		t.Fatalf("ws %+v", ev)
	}
	if h, _ := wsGot.Load("hello"); h != `{"subscribe":"prices"}` {
		t.Fatalf("hello %v", h)
	}
	if a, _ := wsGot.Load("auth"); a != "Bearer ws-token" {
		t.Fatalf("auth %v", a)
	}

	// A source that cannot be reached shows why.
	create("broken", "websocket", map[string]any{"url": "ws://" + freeAddr(t) + "/"}, "")
	var status, last string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline) && status != "error"; time.Sleep(100 * time.Millisecond) {
		db.QueryRow(ctx, `SELECT status,last_error FROM event_triggers WHERE name='broken'`).Scan(&status, &last)
	}
	if status != "error" || !strings.Contains(last, "could not connect") {
		t.Fatalf("broken %s %s", status, last)
	}

	// MQTT.
	broker := mqttserver.New(&mqttserver.Options{InlineClient: true})
	broker.AddHook(new(auth.AllowHook), nil)
	mqttAddr := freeAddr(t)
	broker.AddListener(listeners.NewTCP(listeners.Config{ID: "t", Address: mqttAddr}))
	go broker.Serve()
	defer broker.Close()
	create("mqtt", "mqtt", map[string]any{"broker": "tcp://" + mqttAddr, "topics": "sensors/+/temp"}, "")
	listening("mqtt")
	var got []map[string]any
	for deadline := time.Now().Add(20 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
		broker.Publish("sensors/k1/temp", []byte(`{"c":21.5}`), false, 1)
		time.Sleep(500 * time.Millisecond)
		got = eventsNow("mqtt")
	}
	if len(got) == 0 || got[0]["topic"] != "sensors/k1/temp" || fmt.Sprint(got[0]["payload"]) != "map[c:21.5]" {
		t.Fatalf("mqtt %+v", got)
	}

	// Kafka, from the beginning of the topic, committed per record.
	cluster, err := kfake.NewCluster(kfake.NumBrokers(1), kfake.SeedTopics(1, "orders"))
	if err != nil {
		t.Fatal(err)
	}
	defer cluster.Close()
	producer, _ := kgo.NewClient(kgo.SeedBrokers(cluster.ListenAddrs()...))
	defer producer.Close()
	for i := 1; i <= 2; i++ {
		if err := producer.ProduceSync(ctx, &kgo.Record{Topic: "orders", Key: []byte(fmt.Sprint(i)), Value: []byte(fmt.Sprintf(`{"order":%d}`, i))}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	create("kafka", "kafka", map[string]any{"brokers": cluster.ListenAddrs(), "topics": "orders", "group": "wmi", "fromBeginning": true}, "")
	if ev := events("kafka", 2); ev[0]["key"] != "1" || fmt.Sprint(ev[1]["value"]) != "map[order:2]" {
		t.Fatalf("kafka %+v", ev)
	}

	// NATS in a queue group.
	ns, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1})
	if err != nil {
		t.Fatal(err)
	}
	go ns.Start()
	defer ns.Shutdown()
	if !ns.ReadyForConnections(10 * time.Second) {
		t.Fatal("nats not ready")
	}
	create("nats", "nats", map[string]any{"url": ns.ClientURL(), "subject": "jobs.>", "queue": "wmi"}, "")
	listening("nats")
	nc, _ := nats.Connect(ns.ClientURL())
	defer nc.Close()
	got = nil
	for deadline := time.Now().Add(20 * time.Second); len(got) == 0 && time.Now().Before(deadline); {
		nc.Publish("jobs.build", []byte(`{"ref":"main"}`))
		time.Sleep(500 * time.Millisecond)
		got = eventsNow("nats")
	}
	if len(got) == 0 || got[0]["subject"] != "jobs.build" {
		t.Fatalf("nats %+v", got)
	}

	// PostgreSQL logical replication: inserts, updates and deletes once the
	// slot exists; deleting the trigger drops its slot.
	if _, err = db.Exec(ctx, `CREATE TABLE orders(id int PRIMARY KEY,item text,placed timestamptz)`); err != nil {
		t.Fatal(err)
	}
	publication := "pub_" + schema
	defer rootDB.Exec(context.Background(), "DROP PUBLICATION IF EXISTS "+publication)
	secret("PG_REPL", raw)
	pg := create("pg", "postgres", map[string]any{"publication": publication, "tables": []string{schema + ".orders"}}, "PG_REPL")
	slot := "wmi_" + strings.ReplaceAll(pg.ID, "-", "")
	defer rootDB.Exec(context.Background(), "SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name=$1 AND NOT active", slot)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		var active bool
		if rootDB.QueryRow(ctx, `SELECT active FROM pg_replication_slots WHERE slot_name=$1`, slot).Scan(&active) == nil && active {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no replication slot")
		}
	}
	db.Exec(ctx, `INSERT INTO orders VALUES(1,'box','2026-10-01T10:00:00Z'),(2,'tape',NULL)`)
	db.Exec(ctx, `UPDATE orders SET item='big box' WHERE id=1`)
	db.Exec(ctx, `DELETE FROM orders WHERE id=2`)
	ev := events("pg", 4)
	if ev[0]["operation"] != "insert" || ev[0]["table"] != "orders" || fmt.Sprint(ev[0]["row"].(map[string]any)["id"]) != "1" ||
		ev[2]["operation"] != "update" || ev[2]["row"].(map[string]any)["item"] != "big box" ||
		ev[3]["operation"] != "delete" || fmt.Sprint(ev[3]["old"].(map[string]any)["id"]) != "2" {
		t.Fatalf("pg %+v", ev)
	}
	var cur trig
	json.Unmarshal(call("GET", "/api/triggers/"+pg.ID, nil, 200), &cur)
	if cur.Events != 4 {
		t.Fatalf("pg events %d", cur.Events)
	}
	call("DELETE", "/api/triggers/"+pg.ID, map[string]any{"version": 99}, 409)
	call("DELETE", "/api/triggers/"+pg.ID, map[string]any{"version": cur.Version}, 200)
	for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		var n int
		rootDB.QueryRow(ctx, `SELECT count(*) FROM pg_replication_slots WHERE slot_name=$1`, slot).Scan(&n)
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the slot outlived its trigger")
		}
	}

	// SQS: signed requests, and messages deleted once their runs queue.
	var sqsMu sync.Mutex
	sent, deleted := false, []string{}
	sqs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		check, _ := http.NewRequest("POST", "http://"+r.Host+"/", bytes.NewReader(body))
		check.Header.Set("Content-Type", r.Header.Get("Content-Type"))
		check.Header.Set("X-Amz-Target", r.Header.Get("X-Amz-Target"))
		at, _ := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
		triggers.SignV4(check, body, "sqs", "eu-west-1", "AKIDTEST", "sqs-secret", at)
		if check.Header.Get("Authorization") != r.Header.Get("Authorization") {
			http.Error(w, `{"message":"bad signature"}`, 403)
			return
		}
		sqsMu.Lock()
		defer sqsMu.Unlock()
		switch r.Header.Get("X-Amz-Target") {
		case "AmazonSQS.ReceiveMessage":
			if sent {
				time.Sleep(200 * time.Millisecond)
				w.Write([]byte(`{}`))
				return
			}
			sent = true
			w.Write([]byte(`{"Messages":[{"MessageId":"m1","ReceiptHandle":"rh1","Body":"{\"invoice\":5}","MessageAttributes":{"source":{"StringValue":"billing","DataType":"String"}}}]}`))
		case "AmazonSQS.DeleteMessage":
			var in struct{ ReceiptHandle string }
			json.Unmarshal(body, &in)
			deleted = append(deleted, in.ReceiptHandle)
			w.Write([]byte(`{}`))
		}
	}))
	defer sqs.Close()
	secret("SQS_KEYS", "AKIDTEST:sqs-secret")
	create("sqs", "sqs", map[string]any{"queueUrl": "https://sqs.eu-west-1.amazonaws.com/1/q", "region": "eu-west-1", "endpoint": sqs.URL + "/"}, "SQS_KEYS")
	if ev := events("sqs", 1)[0]; fmt.Sprint(ev["body"]) != "map[invoice:5]" || fmt.Sprint(ev["messageAttributes"]) != "map[source:billing]" {
		t.Fatalf("sqs %+v", ev)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		sqsMu.Lock()
		n := len(deleted)
		sqsMu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the SQS message was not deleted")
		}
	}

	// Pub/Sub with a service account key: the token comes from its token
	// URI, messages are acknowledged.
	google := newGoogle(t)
	defer google.Close()
	secret("GCP_KEY", google.serviceAccount)
	create("pubsub", "pubsub", map[string]any{"project": "p1", "subscription": "s1", "endpoint": google.URL}, "GCP_KEY")
	if ev := events("pubsub", 1)[0]; fmt.Sprint(ev["data"]) != "map[deploy:api]" || fmt.Sprint(ev["attributes"]) != "map[env:prod]" {
		t.Fatalf("pubsub %+v", ev)
	}
	google.wait(t, "ack:ack-1")

	// Google Drive and Calendar with an access token: the first poll marks
	// the position, later ones run what changed.
	secret("GOOGLE_TOKEN", "drive-token")
	create("drive", "gdrive", map[string]any{"endpoint": google.URL}, "GOOGLE_TOKEN")
	if ev := events("drive", 1)[0]; ev["fileId"] != "f1" {
		t.Fatalf("drive %+v", ev)
	}
	create("calendar", "gcalendar", map[string]any{"calendar": "team@example.com", "endpoint": google.URL}, "GOOGLE_TOKEN")
	if ev := events("calendar", 1); ev[0]["id"] != "new-event" {
		t.Fatalf("calendar %+v", ev)
	}

	// Nextcloud activity, filtered by type.
	nextcloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("OCS-APIRequest") != "true" || r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("nc-user:app-pass")) {
			http.Error(w, "unauthorized", 401)
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("sort") == "desc":
			w.Write([]byte(`{"ocs":{"data":[{"activity_id":5,"type":"file_created"}]}}`))
		case q.Get("since") == "5":
			w.Write([]byte(`{"ocs":{"data":[{"activity_id":6,"type":"file_created","object_name":"/report.pdf"},{"activity_id":7,"type":"comments"}]}}`))
		default:
			w.WriteHeader(http.StatusNotModified)
		}
	}))
	defer nextcloud.Close()
	secret("NC_LOGIN", "nc-user:app-pass")
	create("nextcloud", "nextcloud", map[string]any{"url": nextcloud.URL, "types": "file_created"}, "NC_LOGIN")
	if ev := events("nextcloud", 1); len(ev) != 1 || ev[0]["object_name"] != "/report.pdf" {
		t.Fatalf("nextcloud %+v", ev)
	}
	time.Sleep(time.Second)
	if ev := eventsNow("nextcloud"); len(ev) != 1 {
		t.Fatalf("nextcloud ran other activity: %+v", ev)
	}

	// Disabling stops a trigger: Event Grid refuses deliveries.
	json.Unmarshal(call("GET", "/api/triggers/"+grid.ID, nil, 200), &cur)
	var a struct{ ID string }
	db.QueryRow(ctx, `SELECT action_id::text FROM event_triggers WHERE id::text=$1`, grid.ID).Scan(&a.ID)
	call("PUT", "/api/triggers/"+grid.ID, map[string]any{"name": "grid", "kind": "eventgrid", "actionId": a.ID, "argument": "event", "enabled": false, "version": cur.Version}, 200)
	call("PUT", "/api/triggers/"+grid.ID, map[string]any{"name": "grid", "kind": "eventgrid", "actionId": a.ID, "enabled": false, "version": cur.Version}, 409)
	if code, _ := post(endpoint, `[{"id":"e3"}]`, nil); code != 503 {
		t.Fatalf("disabled delivery %d", code)
	}
	var list []trig
	json.Unmarshal(call("GET", "/api/triggers", nil, 200), &list)
	if len(list) != 13 {
		t.Fatalf("%d triggers", len(list))
	}
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// fakeGoogle stands in for Google's token, Pub/Sub, Drive and Calendar
// APIs.
type fakeGoogle struct {
	*httptest.Server
	serviceAccount string
	mu             sync.Mutex
	seen           []string
	pulled         bool
}

func (g *fakeGoogle) wait(t *testing.T, what string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		g.mu.Lock()
		seen := strings.Join(g.seen, ",")
		g.mu.Unlock()
		if strings.Contains(seen, what) {
			return
		}
	}
	t.Fatalf("Google did not see %s", what)
}

func newGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		p, q := r.URL.Path, r.URL.Query()
		switch {
		case p == "/token":
			r.ParseForm()
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || r.Form.Get("assertion") == "" {
				http.Error(w, "bad grant", 400)
				return
			}
			w.Write([]byte(`{"access_token":"sa-token","token_type":"Bearer","expires_in":3600}`))
		case strings.HasPrefix(p, "/v1/projects/p1/subscriptions/s1:") && token != "sa-token":
			http.Error(w, "unauthorized", 401)
		case p == "/v1/projects/p1/subscriptions/s1:pull":
			if g.pulled {
				w.Write([]byte("{}"))
				return
			}
			g.pulled = true
			data := base64.StdEncoding.EncodeToString([]byte(`{"deploy":"api"}`))
			w.Write([]byte(`{"receivedMessages":[{"ackId":"ack-1","message":{"data":"` + data + `","attributes":{"env":"prod"},"messageId":"9"}}]}`))
		case p == "/v1/projects/p1/subscriptions/s1:acknowledge":
			var in struct{ AckIDs []string }
			json.NewDecoder(r.Body).Decode(&in)
			g.seen = append(g.seen, "ack:"+strings.Join(in.AckIDs, ","))
			w.Write([]byte("{}"))
		case token != "drive-token":
			http.Error(w, "unauthorized", 401)
		case p == "/drive/v3/changes/startPageToken":
			w.Write([]byte(`{"startPageToken":"1"}`))
		case p == "/drive/v3/changes" && q.Get("pageToken") == "1":
			w.Write([]byte(`{"changes":[{"kind":"drive#change","fileId":"f1"}],"newStartPageToken":"2"}`))
		case p == "/drive/v3/changes":
			w.Write([]byte(`{"newStartPageToken":"2"}`))
		case p == "/calendar/v3/calendars/team@example.com/events":
			switch q.Get("syncToken") {
			case "":
				w.Write([]byte(`{"items":[{"id":"old-event"}],"nextSyncToken":"s1"}`))
			case "s1":
				w.Write([]byte(`{"items":[{"id":"new-event","status":"confirmed"}],"nextSyncToken":"s2"}`))
			default:
				w.Write([]byte(`{"nextSyncToken":"s2"}`))
			}
		default:
			http.Error(w, "not found", 404)
		}
	}))
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	account, _ := json.Marshal(map[string]string{"type": "service_account", "project_id": "p1", "private_key_id": "k1",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "client_email": "wmi@p1.iam.gserviceaccount.com",
		"client_id": "1", "token_uri": g.URL + "/token"})
	g.serviceAccount = string(account)
	return g
}
