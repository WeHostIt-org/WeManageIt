package server

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/push"
	"wemanageit/internal/platform"
)

// pushService stands in for a browser vendor's push service: it opens
// what Core sends as the browser would, and can refuse as one does.
type pushService struct {
	t    *testing.T
	srv  *httptest.Server
	mu   sync.Mutex
	keys map[string]*ecdh.PrivateKey
	auth map[string][]byte
	got  map[string][]map[string]any
	gone map[string]bool
	hdr  http.Header
}

func newPushService(t *testing.T) *pushService {
	p := &pushService{t: t, keys: map[string]*ecdh.PrivateKey{}, auth: map[string][]byte{}, got: map[string][]map[string]any{}, gone: map[string]bool{}}
	p.srv = httptest.NewTLSServer(http.HandlerFunc(p.receive))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pushService) receive(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	p.mu.Lock()
	defer p.mu.Unlock()
	name := strings.TrimPrefix(r.URL.Path, "/")
	if p.gone[name] {
		w.WriteHeader(410)
		return
	}
	plain, err := openPush(p.keys[name], p.auth[name], body)
	var v map[string]any
	if err == nil {
		err = json.Unmarshal(plain, &v)
	}
	if err != nil {
		p.t.Errorf("a push message for %s does not open: %v", name, err)
		w.WriteHeader(400)
		return
	}
	p.got[name], p.hdr = append(p.got[name], v), r.Header.Clone()
	w.WriteHeader(201)
}

// openPush is the browser's side of RFC 8291.
func openPush(key *ecdh.PrivateKey, auth, body []byte) ([]byte, error) {
	salt, n := body[:16], int(body[20])
	sender, err := ecdh.P256().NewPublicKey(body[21 : 21+n])
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(sender)
	if err != nil {
		return nil, err
	}
	info := append(append([]byte("WebPush: info\x00"), key.PublicKey().Bytes()...), sender.Bytes()...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	if err != nil {
		return nil, err
	}
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	_ = binary.BigEndian.Uint32(body[16:20])
	plain, err := gcm.Open(nil, nonce, body[21+n:], nil)
	return bytes.TrimSuffix(plain, []byte{2}), err
}

// browser is a new browser's subscription.
func (p *pushService) browser(name string) map[string]any {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		p.t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	p.mu.Lock()
	p.keys[name], p.auth[name] = key, auth
	p.mu.Unlock()
	b64 := base64.RawURLEncoding.EncodeToString
	return map[string]any{"endpoint": p.srv.URL + "/" + name, "expirationTime": nil, "name": name, "keys": map[string]string{"p256dh": b64(key.PublicKey().Bytes()), "auth": b64(auth)}}
}

func (p *pushService) messages(name string) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got[name])
}

func newPushFixture(t *testing.T) (*incidentFixture, *pushService) {
	p := newPushService(t)
	f := newIncidentFixtureWith(t, func(app *App) {
		app.Push.Client = func(context.Context) *http.Client { return p.srv.Client() }
		app.Push.Guard = nil
	})
	return f, p
}

// until waits for the background work to get somewhere.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

// TestPushDevices covers a device's life: turning push on, tests, what
// the lock screen shows, who may, and every way a device ends.
func TestPushDevices(t *testing.T) {
	f, p := newPushFixture(t)
	var state push.State
	f.decode(f.call(f.viewer, "GET", "/api/me/push", nil, 200), &state)
	if !state.Enabled || state.PublicKey == "" || len(state.Devices) != 0 {
		t.Fatalf("push state %+v", state)
	}
	// Only a browser registers itself.
	var key struct{ Key string }
	f.decode(f.call(f.viewer, "POST", "/api/me/api-keys", map[string]any{"name": "script", "role": "viewer", "days": 1}, 201), &key)
	raw, _ := json.Marshal(p.browser("script"))
	req, _ := http.NewRequest("POST", f.srv.URL+"/api/me/push/devices", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+key.Key)
	req.Header.Set("Content-Type", "application/json")
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 403 {
		t.Fatalf("an API key registered a device: %v %d", err, res.StatusCode)
	}
	bad := p.browser("bad")
	bad["endpoint"] = "http://push.example.com/x"
	f.call(f.viewer, "POST", "/api/me/push/devices", bad, 400)

	phone := p.browser("phone")
	var d, again push.Device
	f.decode(f.call(f.viewer, "POST", "/api/me/push/devices", phone, 201), &d)
	f.decode(f.call(f.viewer, "POST", "/api/me/push/devices", phone, 200), &again)
	if d.ID != again.ID || d.ContactMethodID == "" || d.Detail {
		t.Fatalf("device %+v, again %+v", d, again)
	}
	var methods []incidents.ContactMethod
	f.decode(f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200), &methods)
	if len(methods) != 1 || methods[0].Kind != "webpush" || !methods[0].Verified || methods[0].Label != "phone" {
		t.Fatalf("contact methods %+v", methods)
	}
	f.call(f.viewer, "POST", "/api/me/contact-methods", map[string]any{"kind": "webpush", "label": "x", "fields": map[string]string{"device": d.ID}}, 400)
	// Nobody else reaches it.
	for _, x := range []struct{ method, path string }{{"POST", "/test"}, {"DELETE", ""}, {"PATCH", ""}} {
		f.call(f.operator, x.method, "/api/me/push/devices/"+d.ID+x.path, map[string]any{}, 404)
	}
	var tested push.TestResult
	f.decode(f.call(f.viewer, "POST", "/api/me/push/devices/"+d.ID+"/test", nil, 200), &tested)
	if got := p.messages("phone"); !tested.OK || len(got) != 1 || got[0]["kind"] != "test" {
		t.Fatalf("test %+v %v", tested, got)
	}
	f.call(f.viewer, "POST", "/api/me/push/devices/"+d.ID+"/test", nil, 429)

	// Without details the lock screen names nothing.
	send := func() map[string]any {
		t.Helper()
		before := len(p.messages("phone"))
		if err := f.app.Incidents.Tell(f.ctx, f.ids["inc-viewer"], incidents.Note{Type: "oncall.swap", Title: "Shift Swap Requested: Payments", Body: "secret-host-7 is down", Link: "#My%20on-call"}); err != nil {
			t.Fatal(err)
		}
		if err := f.app.Alerts.Deliver(f.ctx); err != nil {
			t.Fatal(err)
		}
		if len(p.messages("phone")) != before+1 {
			t.Fatalf("%d push messages", len(p.messages("phone"))-before)
		}
		return p.messages("phone")[before]
	}
	f.call(f.viewer, "PUT", "/api/me/notify/preferences", map[string]any{"default": map[string]any{"eventType": "*", "minLevel": "info", "formats": []string{"inbox"}, "digest": "off"},
		"types": []map[string]any{{"eventType": "oncall.*", "minLevel": "info", "formats": []string{"inbox", "push"}, "digest": "off"}}}, 200)
	if got := send(); got["title"] != "On-Call Update" || strings.Contains(mustString(got), "secret-host-7") || got["url"] != "/#My%20on-call" {
		t.Fatalf("plain message %v", got)
	}
	f.call(f.viewer, "PATCH", "/api/me/push/devices/"+d.ID, map[string]any{"detail": true, "name": "My Phone"}, 200)
	if got := send(); !strings.Contains(mustString(got), "secret-host-7") {
		t.Fatalf("detailed message %v", got)
	}

	// The private key and the browsers' addresses stay inside.
	var private string
	if err := f.app.Incidents.DB.QueryRow(f.ctx, `SELECT private_key FROM push_settings WHERE id=1`).Scan(&private); err != nil {
		t.Fatal(err)
	}
	plain, _, err := f.app.Push.Vault.OpenFor("push.vapid", "1", private)
	if err != nil || plain == "" || strings.Contains(private, plain) {
		t.Fatalf("the push key is not sealed: %v", err)
	}
	f.call(f.viewer, "GET", "/api/web-push/settings", nil, 403)
	f.call(f.operator, "PUT", "/api/web-push/settings", map[string]any{"enabled": false}, 403)
	var settings push.Settings
	f.decode(f.call(f.admin, "GET", "/api/web-push/settings", nil, 200), &settings)
	settings.Contact = "not an address"
	f.call(f.admin, "PUT", "/api/web-push/settings", settings, 400)
	settings.Contact = "ops@example.com"
	seen := string(f.call(f.admin, "PUT", "/api/web-push/settings", settings, 200))
	f.call(f.admin, "PUT", "/api/web-push/settings", settings, 409)
	for _, path := range []string{"/api/web-push/settings", "/api/me/push", "/api/audit?limit=200"} {
		seen += string(f.call(f.admin, "GET", path, nil, 200))
	}
	seen += string(f.call(f.viewer, "GET", "/api/me/push", nil, 200)) + string(f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200))
	for _, secret := range []string{plain, private, p.srv.URL, phone["keys"].(map[string]string)["auth"], phone["keys"].(map[string]string)["p256dh"]} {
		if strings.Contains(seen, secret) {
			t.Fatal("a push secret left Core")
		}
	}
	if !strings.Contains(p.hdr.Get("Authorization"), "vapid t=") || strings.Contains(p.hdr.Get("Authorization"), plain) {
		t.Fatal("the push service was not given a signed token alone")
	}

	count := func(c *http.Client) int {
		t.Helper()
		var s push.State
		f.decode(f.call(c, "GET", "/api/me/push", nil, 200), &s)
		return len(s.Devices)
	}
	// A shared browser belongs to whoever turned push on last.
	f.decode(f.call(f.operator, "POST", "/api/me/push/devices", phone, 201), &d)
	if count(f.viewer) != 0 || count(f.operator) != 1 {
		t.Fatal("two people share one browser's messages")
	}
	// A browser that is gone is forgotten, and its person told.
	p.mu.Lock()
	p.gone["phone"] = true
	p.mu.Unlock()
	f.decode(f.call(f.operator, "POST", "/api/me/push/devices/"+d.ID+"/test", nil, 200), &tested)
	if tested.OK || !tested.Removed || count(f.operator) != 0 {
		t.Fatalf("gone device %+v", tested)
	}
	if inbox := string(f.call(f.operator, "GET", "/api/notifications", nil, 200)); !strings.Contains(inbox, "Push Notifications Stopped") {
		t.Fatalf("nobody was told: %s", inbox)
	}
	// Signing out ends that browser's device and no other.
	second := newClient()
	f.call(second, "POST", "/api/auth/login", map[string]string{"username": "inc-operator", "password": "inc-operator-password"}, 200)
	f.call(second, "POST", "/api/me/push/devices", p.browser("laptop"), 201)
	f.call(f.operator, "POST", "/api/me/push/devices", p.browser("desk"), 201)
	f.call(second, "POST", "/api/auth/logout", nil, 200)
	if count(f.operator) != 1 {
		t.Fatal("signing out left the browser's device")
	}
	// Signed out everywhere: a phone whose session had already run out gets
	// nothing more.
	if _, err := f.app.Incidents.DB.Exec(f.ctx, `DELETE FROM sessions WHERE user_id::text=$1`, f.ids["inc-operator"]); err != nil {
		t.Fatal(err)
	}
	if err := f.app.Push.Prune(f.ctx); err != nil {
		t.Fatal(err)
	}
	devices := func() (n int) {
		_ = f.app.Incidents.DB.QueryRow(f.ctx, `SELECT count(*) FROM push_devices WHERE user_id::text=$1`, f.ids["inc-operator"]).Scan(&n)
		return
	}
	if devices() != 1 {
		t.Fatal("a session that ran out took its device along")
	}
	f.call(f.admin, "DELETE", "/api/authentication/users/"+f.ids["inc-operator"]+"/sessions", nil, 200)
	if err := f.app.Push.Prune(f.ctx); err != nil {
		t.Fatal(err)
	}
	if devices() != 0 {
		t.Fatal("a device outlived signing out everywhere")
	}
	// A subscription past its own expiry is pruned.
	old := p.browser("old")
	old["expirationTime"] = time.Now().Add(-time.Minute).UnixMilli()
	f.call(f.viewer, "POST", "/api/me/push/devices", old, 201)
	if err := f.app.Push.Prune(f.ctx); err != nil {
		t.Fatal(err)
	}
	if count(f.viewer) != 0 {
		t.Fatal("an expired subscription is kept")
	}

	// A waiting approval reaches those who may answer it, and nobody else.
	var workspace, admin string
	if err := f.app.Incidents.DB.QueryRow(f.ctx, `SELECT (SELECT id::text FROM workspaces ORDER BY created_at LIMIT 1),(SELECT id::text FROM users WHERE username='inc-admin')`).Scan(&workspace, &admin); err != nil {
		t.Fatal(err)
	}
	if _, err := f.app.Flows.Approvals.Open(f.ctx, approvals.Request{WorkspaceID: workspace, Kind: "flow", RunID: platform.ID(), Key: "gate", Title: "Release 7",
		RequireAuth: true, Roles: []string{"admin"}, StartedBy: platform.User{ID: f.ids["inc-operator"], Username: "inc-operator", Role: "operator"}}); err != nil {
		t.Fatal(err)
	}
	until(t, "the approval's notice", func() bool {
		return strings.Contains(string(f.call(f.admin, "GET", "/api/notifications", nil, 200)), "Approval Waiting: Release 7")
	})
	if strings.Contains(string(f.call(f.viewer, "GET", "/api/notifications", nil, 200)), "Release 7") {
		t.Fatal("an approval was announced to someone who may not answer it")
	}

	// A push service on a private address is refused when the browser
	// registers, and again when Core connects, unless an administrator
	// allowed its host.
	f.app.Push.Guard = f.app.Incidents.GuardHost
	for _, host := range []string{"127.0.0.1", "localhost", "10.0.0.7", "169.254.169.254", "[::1]", "[fe80::1]", "[::ffff:192.168.1.4]", "100.64.0.1"} {
		inside := p.browser("inside")
		inside["endpoint"] = "https://" + host + "/x"
		f.call(f.viewer, "POST", "/api/me/push/devices", inside, 400)
	}
	var conf incidents.Settings
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &conf)
	conf.PrivateHosts = []string{"127.0.0.1"}
	f.decode(f.call(f.admin, "PUT", "/api/incidents/settings", conf, 200), &conf)
	f.decode(f.call(f.viewer, "POST", "/api/me/push/devices", p.browser("lan"), 201), &d)
	conf.PrivateHosts = []string{}
	f.call(f.admin, "PUT", "/api/incidents/settings", conf, 200)
	stand := f.app.Push.Client
	f.app.Push.Client = f.app.Incidents.Client
	f.decode(f.call(f.viewer, "POST", "/api/me/push/devices/"+d.ID+"/test", nil, 200), &tested)
	if tested.OK || !strings.Contains(tested.Message, "private address blocked") || len(p.messages("lan")) != 0 {
		t.Fatalf("sent to a private address: %+v", tested)
	}
	f.app.Push.Client, f.app.Push.Guard = stand, nil

	// At most ten devices each; new keys end every device.
	for i := range push.MaxDevices {
		f.call(f.admin, "POST", "/api/me/push/devices", p.browser("many"+strconv.Itoa(i)), 201)
	}
	f.call(f.admin, "POST", "/api/me/push/devices", p.browser("one-too-many"), 409)
	f.call(f.viewer, "POST", "/api/web-push/settings/keys", map[string]any{}, 403)
	f.decode(f.call(f.admin, "GET", "/api/me/push", nil, 200), &state)
	old1 := state.PublicKey
	f.call(f.admin, "POST", "/api/web-push/settings/keys", map[string]any{}, 200)
	f.decode(f.call(f.admin, "GET", "/api/me/push", nil, 200), &state)
	if state.PublicKey == old1 || len(state.Devices) != 0 {
		t.Fatalf("after replacing the keys: %+v", state)
	}
}

func mustString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestOnCallPush covers pages through push: confirmation by the device,
// falling back and escalating when none comes, acknowledging from the
// message, and the report.
func TestOnCallPush(t *testing.T) {
	f, p := newPushFixture(t)
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]
	var hookMu sync.Mutex
	hooks := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hookMu.Lock()
		defer hookMu.Unlock()
		hooks[r.URL.Path]++
	}))
	defer receiver.Close()
	var settings incidents.Settings
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &settings)
	settings.PrivateHosts = []string{"127.0.0.1"}
	bad := settings
	bad.PushConfirmSeconds = 5
	f.call(f.admin, "PUT", "/api/incidents/settings", bad, 400)
	bad = settings
	bad.OfficeStart = "25:00"
	f.call(f.admin, "PUT", "/api/incidents/settings", bad, 400)
	f.call(f.admin, "PUT", "/api/incidents/settings", settings, 200)

	f.call(f.viewer, "POST", "/api/me/push/devices", p.browser("vphone"), 201)
	f.call(f.operator, "POST", "/api/me/push/devices", p.browser("ophone"), 201)
	hook := func(c *http.Client, path string) {
		var cm incidents.ContactMethod
		f.decode(f.call(c, "POST", "/api/me/contact-methods", map[string]any{"kind": "webhook", "label": "Bridge", "fields": map[string]string{"url": receiver.URL + path}}, 201), &cm)
		f.call(c, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, 200)
	}
	hook(f.viewer, "/viewer")
	hits := func(path string) int {
		hookMu.Lock()
		defer hookMu.Unlock()
		return hooks[path]
	}
	var s incidents.Schedule
	f.decode(f.call(f.admin, "POST", "/api/oncall/schedules", map[string]any{"name": "Shop", "timezone": "Europe/London", "layers": []map[string]any{{"rotation": "daily", "handoff": time.Now().Add(-time.Hour), "participants": []string{viewer, operator}}}}, 201), &s)
	step := func(kind, id string) map[string]any {
		return map[string]any{"delayMinutes": 30, "methods": []string{"push"}, "targets": []map[string]string{{"kind": kind, "id": id}}}
	}
	badStep := step("schedule", s.ID)
	badStep["methods"] = []string{"pigeon"}
	f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Bad", "steps": []any{badStep}}, 400)
	var pol incidents.Policy
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Shop", "steps": []any{step("schedule", s.ID), step("next", s.ID)}}, 201), &pol)
	var detail incidents.Policy
	f.decode(f.call(f.admin, "GET", "/api/escalation-policies/"+pol.ID, nil, 200), &detail)
	if len(detail.Now) != 2 || len(detail.Now[1].People) != 1 || detail.Now[1].People[0].ID != operator || !slices.Equal(detail.Steps[0].Methods, []string{"push"}) {
		t.Fatalf("policy %+v", detail)
	}

	// The test page says it is one, and opens nothing.
	f.call(f.viewer, "POST", "/api/escalation-policies/"+pol.ID+"/test", map[string]any{}, 403)
	var test incidents.PolicyTest
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies/"+pol.ID+"/test", map[string]any{"step": 1}, 200), &test)
	if len(test.Results) != 1 || !test.Results[0].OK || test.Results[0].Kind != "webpush" || p.messages("vphone")[0]["kind"] != "test" || len(f.incidents(f.admin, "")) != 0 {
		t.Fatalf("test page %+v", test)
	}

	// Paging by hand: the viewer's phone first.
	page := map[string]any{"title": "Checkout is slow", "severity": 1, "escalationPolicyId": pol.ID, "key": "checkout"}
	f.call(f.viewer, "POST", "/api/oncall/page", page, 403)
	f.call(f.operator, "POST", "/api/oncall/page", map[string]any{"title": "x", "userId": viewer, "scheduleId": s.ID}, 400)
	var made, joined incidents.PageResult
	f.decode(f.call(f.operator, "POST", "/api/oncall/page", page, 201), &made)
	f.decode(f.call(f.operator, "POST", "/api/oncall/page", page, 200), &joined)
	if made.Joined || !joined.Joined || made.Incident == nil || joined.Incident.ID != made.Incident.ID {
		t.Fatalf("page %+v then %+v", made, joined)
	}
	id := made.Incident.ID
	until(t, "the viewer's page", func() bool { f.app.Incidents.EscalateNow(f.ctx); return len(p.messages("vphone")) == 2 })
	msg := p.messages("vphone")[1]
	if msg["kind"] != "page" || msg["title"] != "On-Call Page" || strings.Contains(mustString(msg), "Checkout") || !strings.HasPrefix(msg["ack"].(string), "/hooks/incidents/ack/") {
		t.Fatalf("page message %v", msg)
	}
	pages := func() []incidents.PageDelivery {
		var out []incidents.PageDelivery
		f.decode(f.call(f.admin, "GET", "/api/incidents/"+id+"/pages", nil, 200), &out)
		return out
	}
	if list := pages(); len(list) != 1 || list[0].Delivery != "sent" || !list[0].Confirms {
		t.Fatalf("pages %+v", list)
	}
	// No confirmation: the person's other method, though the step asked for
	// push only, and nobody else yet.
	f.app.Incidents.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	until(t, "the fallback", func() bool { f.app.Incidents.EscalateNow(f.ctx); return hits("/viewer") == 2 })
	if n := len(p.messages("ophone")); n != 0 {
		t.Fatalf("the next person was paged early: %d", n)
	}
	// After the wait it goes to who is next on the schedule.
	f.app.Incidents.Now = func() time.Time { return time.Now().Add(31 * time.Minute) }
	until(t, "the escalation", func() bool { f.app.Incidents.EscalateNow(f.ctx); return len(p.messages("ophone")) == 1 })
	msg = p.messages("ophone")[0]
	post := func(path string, want int) {
		t.Helper()
		req, _ := http.NewRequest("POST", f.srv.URL+path, nil)
		req.Header.Set("X-WMI-Ack", "1")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("POST %s: %d, want %d", path, res.StatusCode, want)
		}
	}
	receipt := msg["receipt"].(string)
	post(receipt[:len(receipt)-1]+map[bool]string{true: "1", false: "0"}[receipt[len(receipt)-1] == '0'], 404)
	post(receipt, 204)
	delivery := func(user string) []string {
		out := []string{}
		for _, x := range pages() {
			if x.Username == user {
				out = append(out, x.Delivery)
			}
		}
		return out
	}
	if got := delivery("inc-operator"); !slices.Equal(got, []string{"delivered"}) {
		t.Fatalf("the operator's page is %v", got)
	}
	post(msg["ack"].(string), 200)
	var i incidents.Incident
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+id, nil, 200), &i)
	if i.State != "acknowledged" || i.AcknowledgedBy != "inc-operator" || !slices.Equal(delivery("inc-operator"), []string{"acknowledged"}) || slices.Contains(delivery("inc-viewer"), "acknowledged") {
		t.Fatalf("acknowledged %+v %v", i, pages())
	}
	// The link worked once: triggered again, the incident needs a new page.
	if _, err := f.app.Incidents.DB.Exec(f.ctx, `UPDATE incidents SET state='triggered' WHERE id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	post(msg["ack"].(string), 410)
	if res, err := http.Get(f.srv.URL + msg["ack"].(string)); err != nil {
		t.Fatal(err)
	} else {
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if !strings.Contains(string(body), "used before") || strings.Contains(string(body), "<form") {
			t.Fatalf("a used link offers to acknowledge: %s", body)
		}
	}
	f.decode(f.call(f.admin, "GET", "/api/incidents/"+id, nil, 200), &i)
	if i.State != "triggered" {
		t.Fatalf("a used link acknowledged again: %+v", i)
	}
	if _, err := f.app.Incidents.DB.Exec(f.ctx, `UPDATE incidents SET state='acknowledged' WHERE id::text=$1`, id); err != nil {
		t.Fatal(err)
	}
	post(msg["ack"].(string), 200)
	var report incidents.IncidentReport
	f.decode(f.call(f.admin, "GET", "/api/incidents/reports", nil, 200), &report)
	load := map[string]incidents.PersonLoad{}
	for _, x := range report.People {
		load[x.Username] = x
	}
	if load["inc-viewer"].Pages != 2 || load["inc-viewer"].Incidents != 1 || load["inc-operator"].Acknowledged != 1 || !strings.Contains(report.OfficeHours, "08:00–20:00") {
		t.Fatalf("report %+v", report)
	}

	// Low urgency waits for quiet hours to end, when the settings say so.
	f.app.Incidents.Now = nil
	settings.HoldLowUrgency = true
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &bad)
	settings.Version = bad.Version
	f.call(f.admin, "PUT", "/api/incidents/settings", settings, 200)
	quietEnd := time.Now().UTC().Add(2 * time.Hour)
	f.call(f.viewer, "PUT", "/api/me/notify/preferences", map[string]any{"default": map[string]any{"eventType": "*", "minLevel": "info", "formats": []string{"inbox"}, "digest": "off"}, "types": []any{},
		"quietHours": map[string]any{"timezone": "UTC", "days": []int{0, 1, 2, 3, 4, 5, 6}, "start": time.Now().UTC().Add(-time.Hour).Format("15:04"), "end": quietEnd.Format("15:04")}}, 200)
	f.decode(f.call(f.admin, "POST", "/api/oncall/page", map[string]any{"title": "Certificate renews soon", "severity": 4, "userId": viewer}, 201), &made)
	id = made.Incident.ID
	if list := pages(); len(list) != 2 || list[0].Delivery != "held" || list[0].Due.Before(quietEnd.Add(-2*time.Minute)) {
		t.Fatalf("low urgency in quiet hours: %+v", list)
	}

	// Someone who said they are unavailable is passed over at once.
	f.call(f.operator, "POST", "/api/me/oncall/unavailable", map[string]any{"ends": time.Now().Add(time.Hour)}, 201)
	f.call(f.operator, "POST", "/api/oncall/page", map[string]any{"title": "Nobody", "userId": operator}, 201)
	var solo incidents.Policy
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Solo", "steps": []any{step("user", operator), step("user", viewer)}}, 201), &solo)
	before := len(p.messages("vphone"))
	f.decode(f.call(f.admin, "POST", "/api/oncall/page", map[string]any{"title": "Second", "escalationPolicyId": solo.ID}, 201), &made)
	until(t, "the step after an unavailable person", func() bool { f.app.Incidents.EscalateNow(f.ctx); return len(p.messages("vphone")) == before+1 })

	// Links end with their time, and with the person's access.
	late := p.messages("vphone")[before]["ack"].(string)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.app.Incidents.DB.Exec(f.ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE users SET expires_at=now()-interval '1 minute' WHERE id::text=$1`, viewer)
	post(late, 404)
	exec(`UPDATE users SET expires_at=NULL WHERE id::text=$1`, viewer)
	exec(`UPDATE incident_links SET expires_at=now()-interval '1 minute' WHERE incident_id::text=$1`, made.Incident.ID)
	post(late, 410)

	// A group, its managers and the person in it are one page, beside the
	// step's Alerter.
	var grp, voice struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/iam/groups", map[string]any{"name": "Shop Team", "managers": []string{viewer}}, 200), &grp)
	f.call(f.admin, "PUT", "/api/iam/groups/"+grp.ID+"/members/"+viewer, nil, 200)
	f.decode(f.call(f.admin, "POST", "/api/alerters", map[string]any{"name": "Voice Calls", "kind": "webhook", "enabled": true, "minLevel": "critical",
		"destination": map[string]any{"url": receiver.URL + "/voice"}}, 200), &voice)
	team := step("managers", grp.ID)
	team["targets"] = []map[string]string{{"kind": "managers", "id": grp.ID}, {"kind": "group", "id": grp.ID}, {"kind": "user", "id": viewer}}
	team["alerterIds"] = []string{voice.ID}
	var crew incidents.Policy
	f.decode(f.call(f.admin, "POST", "/api/escalation-policies", map[string]any{"name": "Team", "steps": []any{team}}, 201), &crew)
	before = len(p.messages("vphone"))
	f.decode(f.call(f.admin, "POST", "/api/oncall/page", map[string]any{"title": "Third", "escalationPolicyId": crew.ID}, 201), &made)
	until(t, "the team's page and the Alerter", func() bool {
		f.app.Incidents.EscalateNow(f.ctx)
		return len(p.messages("vphone")) > before && hits("/voice") == 1
	})
	if n := len(p.messages("vphone")) - before; n != 1 {
		t.Fatalf("one person got %d pages from one step", n)
	}

	// New pages are limited per person; joining an open one is not a page.
	exec(`INSERT INTO audit(actor,actor_id,action,resource,outcome) SELECT 'inc-admin',(SELECT id::text FROM users WHERE username='inc-admin'),'oncall.page','x','success' FROM generate_series(1,20)`)
	f.call(f.admin, "POST", "/api/oncall/page", map[string]any{"title": "One more", "userId": viewer}, 429)
	f.call(f.admin, "POST", "/api/oncall/page", page, 200)
	f.call(f.operator, "POST", "/api/oncall/page", map[string]any{"title": "Someone else pages", "userId": viewer}, 201)
}

// TestOnCallPeople covers what people on call do for themselves: being
// unavailable, swapping shifts and handoff notes.
func TestOnCallPeople(t *testing.T) {
	f, _ := newPushFixture(t)
	viewer, operator := f.ids["inc-viewer"], f.ids["inc-operator"]
	var lee struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/users", map[string]string{"username": "inc-lee", "password": "inc-lee-password", "role": "viewer"}, 201), &lee)
	outsider := newClient()
	f.call(outsider, "POST", "/api/auth/login", map[string]string{"username": "inc-lee", "password": "inc-lee-password"}, 200)
	now := time.Now().Truncate(time.Second)
	handoff := now.Add(-time.Hour)
	var s incidents.Schedule
	f.decode(f.call(f.admin, "POST", "/api/oncall/schedules", map[string]any{"name": "Shop", "timezone": "Europe/London", "layers": []map[string]any{{"rotation": "daily", "handoff": handoff, "participants": []string{viewer, operator}}}}, 201), &s)
	onCall := func() string {
		t.Helper()
		var got incidents.Schedule
		f.decode(f.call(f.admin, "GET", "/api/oncall/schedules/"+s.ID, nil, 200), &got)
		if got.OnCall == nil {
			return ""
		}
		return got.OnCall.ID
	}
	// Unavailable: the next person covers at once, the reason stays private.
	f.call(f.viewer, "POST", "/api/me/oncall/unavailable", map[string]any{"starts": now, "ends": now.Add(-time.Hour)}, 400)
	var away incidents.UnavailableResult
	f.decode(f.call(f.viewer, "POST", "/api/me/oncall/unavailable", map[string]any{"ends": now.Add(2 * time.Hour), "reason": "dentist-secret"}, 201), &away)
	if onCall() != operator || len(away.Warnings) != 0 {
		t.Fatalf("on call %s, warnings %v", onCall(), away.Warnings)
	}
	if body := f.call(f.operator, "GET", "/api/oncall/schedules/"+s.ID, nil, 200); strings.Contains(string(body), "dentist-secret") || !strings.Contains(string(body), "unavailable") {
		t.Fatalf("schedule %s", body)
	}
	var both incidents.UnavailableResult
	f.decode(f.call(f.operator, "POST", "/api/me/oncall/unavailable", map[string]any{"ends": now.Add(time.Hour)}, 201), &both)
	if len(both.Warnings) != 1 {
		t.Fatalf("nobody is on call and nobody said so: %+v", both)
	}
	f.call(f.viewer, "DELETE", "/api/me/oncall/unavailable/"+both.ID, nil, 404)
	f.call(f.operator, "DELETE", "/api/me/oncall/unavailable/"+both.ID, nil, 200)
	f.call(f.viewer, "DELETE", "/api/me/oncall/unavailable/"+away.ID, nil, 200)
	if onCall() != viewer {
		t.Fatal("the rotation did not go back")
	}

	// A swap: the viewer's shift in two days for the operator's tomorrow.
	mine, theirs := handoff.Add(48*time.Hour), handoff.Add(24*time.Hour)
	swap := map[string]any{"toUserId": operator, "starts": mine, "ends": mine.Add(24 * time.Hour), "returnStarts": theirs, "returnEnds": theirs.Add(24 * time.Hour), "note": "Birthday"}
	f.call(outsider, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", swap, 409)
	wrong := map[string]any{"toUserId": lee.ID, "starts": mine, "ends": mine.Add(24 * time.Hour)}
	f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", wrong, 400)
	var x, y incidents.Swap
	f.decode(f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", swap, 201), &x)
	f.decode(f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", swap, 201), &y)
	if inbox := string(f.call(f.operator, "GET", "/api/notifications", nil, 200)); !strings.Contains(inbox, "Shift Swap Requested: Shop") {
		t.Fatalf("the operator was not asked: %s", inbox)
	}
	// Asking and cancelling over and over does not flood a colleague.
	for range 18 {
		var z incidents.Swap
		f.decode(f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", swap, 201), &z)
		f.call(f.viewer, "POST", "/api/oncall/swaps/"+z.ID+"/cancel", nil, 200)
	}
	f.call(f.viewer, "POST", "/api/oncall/schedules/"+s.ID+"/swaps", swap, 429)
	f.call(outsider, "POST", "/api/oncall/swaps/"+x.ID+"/accept", nil, 404)
	f.call(f.viewer, "POST", "/api/oncall/swaps/"+x.ID+"/accept", nil, 403)
	f.call(f.operator, "POST", "/api/oncall/swaps/"+x.ID+"/cancel", nil, 403)
	f.call(f.operator, "POST", "/api/oncall/swaps/"+x.ID+"/accept", nil, 200)
	f.call(f.operator, "POST", "/api/oncall/swaps/"+x.ID+"/decline", nil, 409)
	// The second request is about shifts that have changed hands.
	f.call(f.operator, "POST", "/api/oncall/swaps/"+y.ID+"/accept", nil, 409)
	f.call(f.viewer, "POST", "/api/oncall/swaps/"+y.ID+"/cancel", nil, 200)
	var shifts incidents.ShiftList
	f.decode(f.call(f.viewer, "GET", "/api/oncall/schedules/"+s.ID+"/shifts?from="+theirs.UTC().Format(time.RFC3339)+"&to="+mine.Add(24*time.Hour).UTC().Format(time.RFC3339), nil, 200), &shifts)
	if len(shifts.Final) != 2 || shifts.Final[0].UserID != viewer || shifts.Final[1].UserID != operator {
		t.Fatalf("after the swap %+v", shifts.Final)
	}

	// Handoff notes: participants and managers only; the next shift gets
	// the last one.
	notes := "/api/oncall/schedules/" + s.ID + "/notes"
	f.call(outsider, "GET", notes, nil, 403)
	until(t, "the first look at the schedule", func() bool {
		f.app.Incidents.EscalateNow(f.ctx)
		var known bool
		_ = f.app.Incidents.DB.QueryRow(f.ctx, `SELECT on_call_since IS NOT NULL FROM oncall_schedules WHERE id::text=$1`, s.ID).Scan(&known)
		return known
	})
	var n incidents.HandoffNote
	f.decode(f.call(f.viewer, "POST", notes, map[string]string{"body": "Watch the queue depth"}, 201), &n)
	f.call(f.viewer, "POST", notes, map[string]string{"body": " "}, 400)
	f.call(f.operator, "DELETE", notes+"/"+n.ID, nil, 404)
	// The operator takes over now, by an override.
	f.call(f.operator, "POST", "/api/oncall/schedules/"+s.ID+"/overrides", map[string]any{"userId": operator, "starts": time.Now().Add(-time.Second), "ends": now.Add(3 * time.Hour)}, 201)
	f.app.Incidents.Now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	until(t, "the shift notice", func() bool {
		f.app.Incidents.EscalateNow(f.ctx)
		inbox := string(f.call(f.operator, "GET", "/api/notifications", nil, 200))
		return strings.Contains(inbox, "Your On-Call Shift Started: Shop") && strings.Contains(inbox, "Watch the queue depth")
	})
}
