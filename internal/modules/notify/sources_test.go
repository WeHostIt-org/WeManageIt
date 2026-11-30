package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// sourceHarness serves the notify API (as an administrator) and the public
// hooks from one mux.
type sourceHarness struct {
	t   *testing.T
	nm  *Module
	am  *alerts.Module
	mux *http.ServeMux
	pub *http.ServeMux
	now time.Time
}

func newSourceHarness(t *testing.T) *sourceHarness {
	ctx := context.Background()
	db, am, nm := setup(t, ctx)
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS audit(id bigserial PRIMARY KEY,at timestamptz NOT NULL DEFAULT now(),actor text,actor_id text,action text,resource text,
 outcome text,category text,address text,details jsonb)`); err != nil {
		t.Fatal(err)
	}
	h := &sourceHarness{t: t, nm: nm, am: am, mux: http.NewServeMux(), pub: http.NewServeMux(), now: time.Now()}
	nm.Vault, _ = platform.NewVault(bytes.Repeat([]byte{5}, 32))
	nm.Alerts = am
	nm.Base = func(context.Context) string { return "https://core.example/" }
	nm.Now = func() time.Time { return h.now }
	nm.Register(h.mux)
	nm.RegisterPublic(h.pub)
	return h
}

func (h *sourceHarness) api(method, path string, body any, want int, out any) {
	h.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "00000000-0000-4000-8000-000000000001", Username: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	h.mux.ServeHTTP(w, r)
	if w.Code != want {
		h.t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			h.t.Fatal(err)
		}
	}
}

func (h *sourceHarness) post(path string, body []byte, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, bytes.NewReader(body))
	r.RemoteAddr = "203.0.113.7:4000"
	r.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.pub.ServeHTTP(w, r)
	return w
}

// timestampedHMAC is a Generic Webhook source's verification with a signed
// timestamp and a delivery ID, and shopMapping a mapping that reads fields
// and a deduplication key from the body.
var (
	timestampedHMAC = Verification{Method: "hmac", Header: "X-Signature", Prefix: "sha256=", Encoding: "hex",
		TimestampHeader: "X-Timestamp", ToleranceSeconds: 300, DeliveryHeader: "X-Delivery-Id"}
	shopMapping = Mapping{Type: `{{.body.type}}`, Title: `{{.body.title}}`, Body: `{{.body.message}}`, Severity: `{{.body.severity}}`,
		Link: `{{.body.url}}`, DedupKey: `{{.body.key}}`, FieldsFrom: "body.fields"}
)

// shopSource is a Generic Webhook source signed with a timestamped HMAC.
func shopSource(name string) SourceInput {
	v, mp := timestampedHMAC, shopMapping
	return SourceInput{Name: name, Preset: "generic", Verification: &v, Mapping: &mp}
}

func TestSignedWebhookSource(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	var presets []Preset
	h.api("GET", "/api/notify/source-presets", nil, 200, &presets)
	if len(presets) != 3 || presets[0].Key != "generic" || presets[1].Key != "gitlab" || presets[2].Key != "authentik" {
		t.Fatalf("presets %+v", presets)
	}
	var created SourceSecret
	h.api("POST", "/api/notify/sources", shopSource("Example Shop"), 201, &created)
	s := created.Source
	if s.Slug != "example-shop" || s.Kind != "generic" || s.Endpoint != "https://core.example/hooks/notify/example-shop" || !s.HasSecret || created.Secret == "" ||
		s.Verification.TimestampHeader != "X-Timestamp" || s.Verification.DeliveryHeader != "X-Delivery-Id" || s.Mapping.FieldsFrom != "body.fields" {
		t.Fatalf("created %+v", created)
	}
	// A second source with the same name gets the next slug.
	var second SourceSecret
	h.api("POST", "/api/notify/sources", shopSource("Example Shop"), 201, &second)
	if second.Source.Slug != "example-shop-2" {
		t.Fatalf("second slug %q", second.Source.Slug)
	}
	// The listing never carries the secret.
	var list []Source
	h.api("GET", "/api/notify/sources", nil, 200, &list)
	raw, _ := json.Marshal(list)
	if len(list) != 3 || list[0].ID != InternalSource || strings.Contains(string(raw), created.Secret) {
		t.Fatalf("list %s", raw)
	}

	send := func(body string, ts time.Time, delivery, secret string) *httptest.ResponseRecorder {
		stamp := strconv.FormatInt(ts.Unix(), 10)
		return h.post("/hooks/notify/example-shop", []byte(body), map[string]string{
			"X-Timestamp": stamp, "X-Delivery-Id": delivery,
			"X-Signature": s.Verification.Sign(secret, stamp, []byte(body))})
	}
	order := `{"type":"shop.order.created","title":"New order #1042","message":"Two items","severity":"info","url":"https://example.com/orders/1042",
 "fields":{"order":"1042","total":49,"token":"tok-secret"},"password":"hunter2"}`
	w := send(order, h.now, "d-1", created.Secret)
	var res HookResult
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Status != "accepted" || res.EventID == 0 {
		t.Fatalf("send: %d %s", w.Code, w.Body)
	}
	var e Event
	h.api("GET", "/api/notify/events/"+strconv.FormatInt(res.EventID, 10), nil, 200, &e)
	if e.Type != "shop.order.created" || e.Title != "New order #1042" || e.Link != "https://example.com/orders/1042" || e.Action != "event" ||
		e.Fields["order"] != "1042" || e.Fields["total"] != "49" || e.SourceID != s.ID {
		t.Fatalf("event %+v", e)
	}
	// The type was learned, unconfirmed.
	var confirmed bool
	if err := h.nm.DB.QueryRow(ctx, `SELECT confirmed FROM notify_event_types WHERE key='shop.order.created' AND origin='learned' AND source_id=$1`, s.ID).Scan(&confirmed); err != nil || confirmed {
		t.Fatalf("learned type: %v %v", confirmed, err)
	}
	// The same delivery again is answered without a second event.
	w = send(order, h.now, "d-1", created.Secret)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	if w.Code != 200 || res.Status != "duplicate" {
		t.Fatalf("replay: %d %s", w.Code, w.Body)
	}
	// A stale timestamp, a wrong secret and an unsigned body are rejected.
	if w = send(order, h.now.Add(-10*time.Minute), "d-2", created.Secret); w.Code != 401 {
		t.Fatalf("stale: %d", w.Code)
	}
	if w = send(order, h.now, "d-3", second.Secret); w.Code != 401 {
		t.Fatalf("wrong secret: %d", w.Code)
	}
	if w = h.post("/hooks/notify/example-shop", []byte(order), nil); w.Code != 401 {
		t.Fatalf("unsigned: %d", w.Code)
	}
	if w = h.post("/hooks/notify/nobody-here", []byte(order), nil); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	var rejects []Reject
	h.api("GET", "/api/notify/sources/"+s.ID+"/rejects", nil, 200, &rejects)
	if len(rejects) != 3 || rejects[0].Address != "203.0.113.7" || !strings.Contains(rejects[2].Reason, "timestamp") {
		t.Fatalf("rejects %+v", rejects)
	}
	// Samples are kept with secret-looking values masked.
	var samples []Sample
	h.api("GET", "/api/notify/sources/"+s.ID+"/samples", nil, 200, &samples)
	raw, _ = json.Marshal(samples)
	if len(samples) != 1 || strings.Contains(string(raw), "hunter2") || strings.Contains(string(raw), "tok-secret") || strings.Contains(string(raw), created.Secret) {
		t.Fatalf("samples %s", raw)
	}

	// Rotation: the old secret works for 24 hours, then only the new one.
	var rotated SourceSecret
	h.api("POST", "/api/notify/sources/"+s.ID+"/rotate-secret", nil, 200, &rotated)
	if rotated.Secret == created.Secret || rotated.Source.PreviousSecretUntil == nil {
		t.Fatalf("rotated %+v", rotated)
	}
	if w = send(order, h.now, "d-4", created.Secret); w.Code != 200 {
		t.Fatalf("old secret in overlap: %d %s", w.Code, w.Body)
	}
	h.now = h.now.Add(SecretOverlap + time.Minute)
	if w = send(order, h.now, "d-5", created.Secret); w.Code != 401 {
		t.Fatalf("old secret after overlap: %d", w.Code)
	}
	if w = send(order, h.now, "d-6", rotated.Secret); w.Code != 200 {
		t.Fatalf("new secret: %d %s", w.Code, w.Body)
	}

	// Deduplication keys open, update and resolve.
	var cur Source
	h.api("GET", "/api/notify/sources/"+s.ID, nil, 200, &cur)
	mp := cur.Mapping
	mp.ResolveWhen = `{{eq (.body.status | default "") "paid"}}`
	mp.DropWhen = `{{eq (.body.status | default "") "ignored"}}`
	h.api("PUT", "/api/notify/sources/"+s.ID, SourceInput{Name: cur.Name, Mapping: &mp, Version: cur.Version}, 200, &cur)
	h.api("PUT", "/api/notify/sources/"+s.ID, SourceInput{Name: cur.Name, Version: cur.Version - 1}, 409, nil)
	actions := []string{}
	for i, status := range []string{"failed", "failed", "ignored", "paid"} {
		body := `{"type":"shop.payment.failed","title":"Payment","key":"pay-7","status":"` + status + `"}`
		w = send(body, h.now, "p-"+strconv.Itoa(i), rotated.Secret)
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if res.Status == "dropped" {
			actions = append(actions, "dropped")
			continue
		}
		h.api("GET", "/api/notify/events/"+strconv.FormatInt(res.EventID, 10), nil, 200, &e)
		actions = append(actions, e.Action)
	}
	if strings.Join(actions, ",") != "open,update,dropped,resolve" {
		t.Fatalf("actions %v", actions)
	}

	// A mapping that fails is answered 200 (the sender cannot fix it) and
	// recorded as the source's last error.
	bad := cur.Mapping
	bad.Type = `{{.body.title}}`
	h.api("PUT", "/api/notify/sources/"+s.ID, SourceInput{Name: cur.Name, Mapping: &bad, Version: cur.Version}, 200, &cur)
	w = send(`{"title":"Not A Type!"}`, h.now, "x-1", rotated.Secret)
	_ = json.Unmarshal(w.Body.Bytes(), &res)
	h.api("GET", "/api/notify/sources/"+s.ID, nil, 200, &cur)
	if w.Code != 200 || res.Status != "failed" || !strings.Contains(cur.LastError, "not an event type") {
		t.Fatalf("failed mapping: %d %s / %q", w.Code, w.Body, cur.LastError)
	}

	// Preview tries a mapping on the latest sample without recording it.
	h.api("GET", "/api/notify/sources/"+s.ID+"/samples", nil, 200, &samples)
	var preview MapPreview
	try := Mapping{Type: `shop.{{.body.title | snake}}`, Severity: "error"}
	h.api("POST", "/api/notify/sources/"+s.ID+"/map-preview", MapPreviewInput{SampleID: samples[0].ID, Mapping: &try}, 200, &preview)
	if preview.Error != "" || preview.Event == nil || preview.Event.Type != "shop.not_a_type" || preview.Event.Severity != "critical" {
		t.Fatalf("preview %+v", preview)
	}
	try.Title = `{{range .body}}x{{end}}`
	h.api("POST", "/api/notify/sources/"+s.ID+"/map-preview", MapPreviewInput{SampleID: samples[0].ID, Mapping: &try}, 200, &preview)
	if !strings.Contains(preview.Error, "range only over") {
		t.Fatalf("guarded preview %+v", preview)
	}

	// Trash stops the endpoint; restoring brings it back.
	h.api("DELETE", "/api/notify/sources/"+s.ID, nil, 200, &cur)
	if w = send(order, h.now, "t-1", rotated.Secret); w.Code != 404 {
		t.Fatalf("trashed: %d", w.Code)
	}
	h.api("GET", "/api/notify/sources?trash=true", nil, 200, &list)
	if len(list) != 1 || list[0].ID != s.ID {
		t.Fatalf("trash %+v", list)
	}
	h.api("POST", "/api/notify/sources/"+s.ID+"/restore", nil, 200, &cur)
	if cur.DeletedAt != nil {
		t.Fatal("not restored")
	}
	// WeManageIt's own source cannot be changed or removed.
	h.api("DELETE", "/api/notify/sources/"+InternalSource, nil, 400, nil)
	// A source cannot be made from a preset that no longer exists.
	h.api("POST", "/api/notify/sources", SourceInput{Name: "Old", Preset: "wehostit-website"}, 400, nil)
}

// TestRemovedPresetSource: a source made from a built-in preset that a
// later release removed (here the former wehostit-website preset) keeps its stored verification and mapping and
// behaves as a Generic Webhook source.
func TestRemovedPresetSource(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	var created SourceSecret
	h.api("POST", "/api/notify/sources", shopSource("Upgraded"), 201, &created)
	s := created.Source
	if _, err := h.nm.DB.Exec(ctx, `UPDATE notify_sources SET kind='wehostit-website' WHERE id::text=$1`, s.ID); err != nil {
		t.Fatal(err)
	}
	var list []Source
	h.api("GET", "/api/notify/sources", nil, 200, &list)
	if len(list) != 2 || list[1].ID != s.ID || list[1].Kind != "wehostit-website" || list[1].PluginMissing {
		t.Fatalf("list %+v", list)
	}
	body := `{"type":"shop.order.created","title":"New order #7","fields":{"order":"7"}}`
	send := func(delivery string) HookResult {
		stamp := strconv.FormatInt(h.now.Unix(), 10)
		w := h.post("/hooks/notify/upgraded", []byte(body), map[string]string{
			"X-Timestamp": stamp, "X-Delivery-Id": delivery, "X-Signature": s.Verification.Sign(created.Secret, stamp, []byte(body))})
		var res HookResult
		_ = json.Unmarshal(w.Body.Bytes(), &res)
		if w.Code != 200 {
			t.Fatalf("send %s: %d %s", delivery, w.Code, w.Body)
		}
		return res
	}
	res := send("u-1")
	var e Event
	h.api("GET", "/api/notify/events/"+strconv.FormatInt(res.EventID, 10), nil, 200, &e)
	if res.Status != "accepted" || e.Type != "shop.order.created" || e.Fields["order"] != "7" || e.SourceID != s.ID {
		t.Fatalf("event %+v / %+v", res, e)
	}
	if res = send("u-1"); res.Status != "duplicate" {
		t.Fatalf("replay %+v", res)
	}
	// Its verification and mapping can still be changed, as a Generic
	// Webhook source's can.
	var cur Source
	h.api("GET", "/api/notify/sources/"+s.ID, nil, 200, &cur)
	v := cur.Verification
	v.ToleranceSeconds = 60
	h.api("PUT", "/api/notify/sources/"+s.ID, SourceInput{Name: cur.Name, Verification: &v, Version: cur.Version}, 200, &cur)
	if cur.Verification.ToleranceSeconds != 60 || cur.Kind != "wehostit-website" {
		t.Fatalf("updated %+v", cur)
	}
}

func TestSourceVerificationMethods(t *testing.T) {
	h := newSourceHarness(t)
	body := []byte(`{"type":"gitlab.push","title":"Pushed"}`)
	cases := []struct {
		name    string
		v       Verification
		headers func(secret string) map[string]string
		path    func(secret string) string
	}{
		{"token", Verification{Method: "token", Header: "X-Gitlab-Token", DeliveryHeader: "X-Gitlab-Event-UUID"}, func(s string) map[string]string { return map[string]string{"X-Gitlab-Token": s} }, nil},
		{"bearer", Verification{Method: "bearer"}, func(s string) map[string]string { return map[string]string{"Authorization": "Bearer " + s} }, nil},
		{"basic", Verification{Method: "basic", Username: "authentik"}, func(s string) map[string]string {
			r, _ := http.NewRequest("GET", "/", nil)
			r.SetBasicAuth("authentik", s)
			return map[string]string{"Authorization": r.Header.Get("Authorization")}
		}, nil},
		{"base64", Verification{Method: "hmac", Header: "X-Hub-Signature", Encoding: "base64"}, func(s string) map[string]string {
			return map[string]string{"X-Hub-Signature": Verification{Method: "hmac", Encoding: "base64"}.Sign(s, "", body)}
		}, nil},
		{"path", Verification{Method: "path"}, func(string) map[string]string { return nil }, func(s string) string { return "/" + s }},
	}
	for _, c := range cases {
		v := c.v
		var created SourceSecret
		h.api("POST", "/api/notify/sources", SourceInput{Name: "Via " + c.name, Verification: &v, Secret: "a-fixed-secret-of-" + c.name + "-1234"}, 201, &created)
		path := "/hooks/notify/" + created.Source.Slug
		suffix := ""
		if c.path != nil {
			suffix = c.path(created.Secret)
			if created.Endpoint != "https://core.example"+path+suffix || !strings.HasSuffix(created.Source.Endpoint, "/{token}") {
				t.Fatalf("%s endpoint %q / %q", c.name, created.Endpoint, created.Source.Endpoint)
			}
		}
		if w := h.post(path+suffix, body, c.headers(created.Secret)); w.Code != 200 {
			t.Fatalf("%s: %d %s", c.name, w.Code, w.Body)
		}
		wrong := "a-wrong-secret-that-is-long"
		bad := path
		if c.path != nil {
			bad += c.path(wrong)
		}
		if w := h.post(bad, body, c.headers(wrong)); w.Code != 401 {
			t.Fatalf("%s wrong secret: %d", c.name, w.Code)
		}
	}
	// A token in the path is refused for sources that use another method.
	if w := h.post("/hooks/notify/via-token/a-fixed-secret-of-token-1234", body, nil); w.Code != 404 {
		t.Fatalf("path token on a header source: %d", w.Code)
	}
}

func TestSourceLimits(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	v := Verification{Method: "token"}
	var created SourceSecret
	h.api("POST", "/api/notify/sources", SourceInput{Name: "Limited", Verification: &v, RatePerMin: 12, AllowCIDRs: []string{"203.0.113.0/24", "2001:db8::1"}}, 201, &created)
	if strings.Join(created.Source.AllowCIDRs, ",") != "203.0.113.0/24,2001:db8::1/128" {
		t.Fatalf("cidrs %v", created.Source.AllowCIDRs)
	}
	path := "/hooks/notify/limited"
	ok := map[string]string{"X-Webhook-Token": created.Secret}
	// An address outside the list is refused.
	r := httptest.NewRequest("POST", path, strings.NewReader(`{"type":"x.y"}`))
	r.RemoteAddr = "198.51.100.9:1"
	r.Header.Set("X-Webhook-Token", created.Secret)
	w := httptest.NewRecorder()
	h.pub.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("outside address: %d", w.Code)
	}
	// Bodies over 1 MiB are refused.
	if w = h.post(path, bytes.Repeat([]byte("a"), MaxBody+1), ok); w.Code != 413 {
		t.Fatalf("large body: %d", w.Code)
	}
	// 12 a minute (the refused address and large body took two); the rest
	// wait. Wrong tokens count towards the failure alert, raised at 10
	// rejects within 15 minutes.
	codes := map[int]int{}
	for i := 0; i < 14; i++ {
		w = h.post(path, []byte(`{"type":"x.y"}`), map[string]string{"X-Webhook-Token": "nope"})
		codes[w.Code]++
	}
	if codes[429] != 4 || codes[401] != 10 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("codes %v", codes)
	}
	var open int
	if err := h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE key=$1 AND resolved_at IS NULL AND type='notify_source'`, failureKey(created.Source.ID)).Scan(&open); err != nil || open != 1 {
		t.Fatalf("failure alert: %d %v", open, err)
	}
	// An accepted request resolves it.
	h.now = h.now.Add(time.Minute)
	if w = h.post(path, []byte(`{"type":"x.y"}`), ok); w.Code != 200 {
		t.Fatalf("accepted: %d %s", w.Code, w.Body)
	}
	if err := h.nm.DB.QueryRow(ctx, `SELECT count(*) FROM alerts WHERE key=$1 AND resolved_at IS NULL`, failureKey(created.Source.ID)).Scan(&open); err != nil || open != 0 {
		t.Fatalf("failure alert after success: %d %v", open, err)
	}
	// Bad settings are refused with what to fix.
	for _, in := range []SourceInput{
		{Name: "x", Slug: "Bad Slug"},
		{Name: "x", RatePerMin: 7000},
		{Name: "x", AllowCIDRs: []string{"not-an-address"}},
		{Name: "x", Verification: &Verification{Method: "none"}},
		{Name: "x", Verification: &Verification{Method: "basic"}},
		{Name: "x", Mapping: &Mapping{Type: `{{define "x"}}{{end}}`}},
		{Name: "x", Mapping: &Mapping{}},
		{Name: "x", Secret: "short"},
	} {
		h.api("POST", "/api/notify/sources", in, 400, nil)
	}
}
