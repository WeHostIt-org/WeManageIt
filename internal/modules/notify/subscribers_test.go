package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// fakeContacts stands in for package incidents: contact methods by owner
// (a user ID or an external subscriber's ID), and what was sent to them.
type fakeContacts struct {
	mu      sync.Mutex
	methods map[string][]alerts.ContactRef
	calls   []string
	sent    []alerts.Notification
	to      []string
}

func (f *fakeContacts) SubscriberContacts(w http.ResponseWriter, r *http.Request, op, subscriberID, contactID string) {
	f.mu.Lock()
	f.calls = append(f.calls, op+":"+subscriberID+":"+contactID)
	f.mu.Unlock()
	platform.JSON(w, 200, map[string]string{"op": op})
}

func (f *fakeContacts) Reachable(_ context.Context, userID, subscriberID string) ([]alerts.ContactRef, error) {
	key := userID
	if key == "" {
		key = subscriberID
	}
	return f.methods[key], nil
}

func (f *fakeContacts) Describe(_ context.Context, subscriberID, contactID string) (string, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.methods[subscriberID] {
		if c.ID == contactID {
			return c.Kind, c.Label, nil
		}
	}
	return "", "", errors.New("gone")
}

func (f *fakeContacts) send(_ context.Context, id string, n alerts.Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent, f.to = append(f.sent, n), append(f.to, id)
	return nil
}

// take returns and forgets what was sent, as "contact: title".
func (f *fakeContacts) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for i, n := range f.sent {
		title := n.Title
		if title == "" {
			title = n.Alert.Title
		}
		out = append(out, f.to[i]+": "+title)
	}
	slices.Sort(out)
	f.sent, f.to = nil, nil
	return out
}

func TestSubscribersAndAudiences(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	db := h.nm.DB
	h.nm.Channels = h.am
	h.am.Register(h.mux)
	if _, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS iam_group_members(group_id uuid NOT NULL,user_id uuid NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	user := func(name string) string {
		id := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x','operator')`, id, name); err != nil {
			t.Fatal(err)
		}
		return id
	}
	kyle, sam := user("kyle"), user("sam")
	group := platform.ID()
	if _, err := db.Exec(ctx, `INSERT INTO iam_group_members VALUES($1,$2)`, group, sam); err != nil {
		t.Fatal(err)
	}
	fc := &fakeContacts{methods: map[string][]alerts.ContactRef{}}
	h.nm.Contacts = fc
	h.am.SendContact = fc.send
	h.nm.OnCall = func(_ context.Context, id string) ([]string, error) { return []string{kyle}, nil }
	h.nm.Concerned = func(_ context.Context, kind, id string) ([]string, error) {
		if kind == "stack" && id == "s1" {
			return []string{sam}, nil
		}
		return []string{}, nil
	}

	// People are subscribers automatically; external ones are added.
	var acme Subscriber
	h.api("POST", "/api/notify/subscribers", SubscriberInput{Name: " Acme Ltd ", Reference: "C-1042", Timezone: "Europe/London"}, 201, &acme)
	if acme.Kind != "external" || acme.Name != "Acme Ltd" || acme.Version != 1 {
		t.Fatalf("acme %+v", acme)
	}
	h.api("POST", "/api/notify/subscribers", SubscriberInput{Name: "x", Timezone: "Mars/Base"}, 400, nil)
	var list []Subscriber
	h.api("GET", "/api/notify/subscribers", nil, 200, &list)
	byName := map[string]Subscriber{}
	for _, s := range list {
		byName[s.Name] = s
	}
	if byName["kyle"].Kind != "user" || byName["kyle"].UserID != kyle || byName["sam"].Kind != "user" || byName["Acme Ltd"].ID != acme.ID {
		t.Fatalf("list %+v", list)
	}
	kyleSub := byName["kyle"]
	h.api("GET", "/api/notify/subscribers?kind=external&q=c-10", nil, 200, &list)
	if len(list) != 1 || list[0].ID != acme.ID {
		t.Fatalf("search %+v", list)
	}
	h.api("PUT", "/api/notify/subscribers/"+kyleSub.ID, SubscriberInput{Name: "K", Version: 1}, 409, nil)
	h.api("PUT", "/api/notify/subscribers/"+acme.ID, SubscriberInput{Name: "Acme", Reference: "C-1042", Version: 9}, 409, nil)
	h.api("PUT", "/api/notify/subscribers/"+acme.ID, SubscriberInput{Name: "Acme", Reference: "C-1042", Version: 1}, 200, &acme)
	h.api("DELETE", "/api/notify/subscribers/"+kyleSub.ID, nil, 404, nil)
	h.api("DELETE", "/api/notify/subscribers/"+acme.ID, nil, 200, &acme)
	h.api("PUT", "/api/notify/subscribers/"+acme.ID+"/preferences", Preferences{}, 409, nil)
	h.api("POST", "/api/notify/subscribers/"+acme.ID+"/restore", nil, 200, &acme)
	if acme.DeletedAt != nil || acme.Name != "Acme" {
		t.Fatalf("restored %+v", acme)
	}

	// External subscribers' contact methods pass to incidents; people's
	// stay under My on-call.
	h.api("POST", "/api/notify/subscribers/"+acme.ID+"/contact-methods", map[string]string{}, 200, nil)
	h.api("POST", "/api/notify/subscribers/"+acme.ID+"/contact-methods/c9/verify", map[string]string{}, 200, nil)
	h.api("GET", "/api/notify/subscribers/"+kyleSub.ID+"/contact-methods", nil, 409, nil)
	if strings.Join(fc.calls, ",") != "save:"+acme.ID+":,verify:"+acme.ID+":c9" {
		t.Fatalf("calls %v", fc.calls)
	}

	// Preferences: defaults, then a checked replacement.
	var p Preferences
	h.api("GET", "/api/notify/subscribers/"+acme.ID+"/preferences", nil, 200, &p)
	if p.Default.MinLevel != "info" || strings.Join(p.Default.Formats, ",") != "email,chat,push,sms" || p.QuietHours != nil {
		t.Fatalf("defaults %+v", p)
	}
	for _, bad := range []Preferences{
		{Default: PreferenceRow{MinLevel: "loud"}},
		{Default: PreferenceRow{Formats: []string{"pigeon"}}},
		{Types: []PreferenceRow{{EventType: "shop.*"}, {EventType: "shop.*"}}},
		{QuietHours: &QuietHours{Start: "22:00", End: "22:00", Days: []int{1}}},
		{QuietHours: &QuietHours{Start: "22:00", End: "07:00"}},
	} {
		h.api("PUT", "/api/notify/subscribers/"+acme.ID+"/preferences", bad, 400, nil)
	}

	// Audiences of each kind, and who they reach.
	audience := func(in AudienceInput) Audience {
		t.Helper()
		var a Audience
		h.api("POST", "/api/notify/audiences", in, 201, &a)
		return a
	}
	h.api("POST", "/api/notify/audiences", AudienceInput{Name: "Bad", Kind: "list", Members: []string{platform.ID()}}, 400, nil)
	h.api("POST", "/api/notify/audiences", AudienceInput{Name: "Bad", Kind: "oncall"}, 400, nil)
	customers := audience(AudienceInput{Name: "Customers and Kyle", Kind: "list", Members: []string{kyleSub.ID, acme.ID, acme.ID}})
	team := audience(AudienceInput{Name: "Team", Kind: "group", Ref: AudienceRef{GroupID: group, ScheduleID: "ignored"}})
	onCall := audience(AudienceInput{Name: "On Call", Kind: "oncall", Ref: AudienceRef{ScheduleID: platform.ID()}})
	owners := audience(AudienceInput{Name: "Stack Owners", Kind: "resource", Ref: AudienceRef{ResourceKind: "stack", ResourceID: "s1"}})
	if len(customers.Members) != 2 || team.Ref.ScheduleID != "" {
		t.Fatalf("audiences %+v %+v", customers, team)
	}
	reach := func(a Audience) string {
		t.Helper()
		var rs []Recipient
		h.api("GET", "/api/notify/audiences/"+a.ID+"/resolve", nil, 200, &rs)
		names := []string{}
		for _, r := range rs {
			names = append(names, r.Name)
		}
		return strings.Join(names, ",")
	}
	if got := reach(customers) + "|" + reach(team) + "|" + reach(onCall) + "|" + reach(owners); got != "Acme,kyle|sam|kyle|sam" {
		t.Fatalf("reach %s", got)
	}
	h.api("PUT", "/api/notify/audiences/"+customers.ID, AudienceInput{Name: "Customers", Kind: "list", Members: []string{acme.ID, kyleSub.ID}, Version: customers.Version}, 200, &customers)
	h.api("DELETE", "/api/notify/audiences/"+owners.ID, nil, 200, nil)

	// A route sends to audiences through their contact methods.
	fc.methods[kyle] = []alerts.ContactRef{{ID: "00000000-0000-4000-8000-0000000000a1", Kind: "telegram", Label: "Telegram"}, {ID: "00000000-0000-4000-8000-0000000000a2", Kind: "email", Label: "Email"}}
	fc.methods[sam] = []alerts.ContactRef{{ID: "00000000-0000-4000-8000-0000000000b1", Kind: "email", Label: "Email"}}
	fc.methods[acme.ID] = []alerts.ContactRef{{ID: "00000000-0000-4000-8000-0000000000c1", Kind: "email", Label: "Email"}, {ID: "00000000-0000-4000-8000-0000000000c2", Kind: "sms", Label: "SMS"}}
	var how []Recipient
	h.api("GET", "/api/notify/audiences/"+customers.ID+"/resolve", nil, 200, &how)
	for _, r := range how {
		methods := []string{}
		for _, c := range r.Contacts {
			methods = append(methods, c.Label+":"+c.Off)
		}
		got := r.Name + " " + r.MinLevel + " " + strings.Join(methods, ",")
		want := map[string]string{"Acme": "Acme info Email:,SMS:", "kyle": "kyle warning Telegram:,Email:"}[r.Name]
		if got != want || r.Inbox != (r.Kind == "user") || r.QuietUntil != nil || r.MutedUntil != nil {
			t.Fatalf("how %+v, want %s", r, want)
		}
	}
	const kTG, kEM, sEM, aEM, aSMS = "00000000-0000-4000-8000-0000000000a1", "00000000-0000-4000-8000-0000000000a2", "00000000-0000-4000-8000-0000000000b1", "00000000-0000-4000-8000-0000000000c1", "00000000-0000-4000-8000-0000000000c2"
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Nobody", Steps: []Step{{Kind: "send"}}}, 400, nil)
	var rt Route
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Shop", Match: Match{Types: []string{"shop.*"}},
		Steps: []Step{{Kind: "send", Audiences: []string{customers.ID, team.ID, owners.ID}}}}, 201, &rt)
	if a := rt.Audiences[customers.ID]; a.Name != "Customers" || a.Kind != "list" || a.Trashed || len(rt.Audiences) != 3 {
		t.Fatalf("route audiences: %+v", rt.Audiences)
	}
	var listed []Audience
	h.api("GET", "/api/notify/audiences", nil, 200, &listed)
	for _, a := range listed {
		if a.ID == customers.ID && (a.Reaches == nil || *a.Reaches != 2) {
			t.Fatalf("customers reach: %v", a.Reaches)
		}
	}
	v := Verification{Method: "token"}
	mp := Mapping{Type: `shop.{{.body.kind}}`, Title: `{{.body.title}}`, Severity: `{{.body.level}}`}
	var src SourceSecret
	h.api("POST", "/api/notify/sources", SourceInput{Name: "Shop", Verification: &v, Mapping: &mp}, 201, &src)
	send := func(kind, title, level string) int64 {
		t.Helper()
		w := h.post("/hooks/notify/shop", []byte(`{"kind":"`+kind+`","title":"`+title+`","level":"`+level+`"}`), map[string]string{"X-Webhook-Token": src.Secret})
		var res HookResult
		if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res.Status != "accepted" {
			t.Fatalf("send: %d %s", w.Code, w.Body)
		}
		return res.EventID
	}
	work := func() {
		t.Helper()
		if err := h.nm.work(ctx); err != nil {
			t.Fatal(err)
		}
		if err := h.am.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(what string, want ...string) {
		t.Helper()
		slices.Sort(want)
		if got := fc.take(); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("%s: sent %v, want %v", what, got, want)
		}
	}
	trace := func(id int64) string {
		t.Helper()
		var d EventDetail
		h.api("GET", "/api/notify/events/"+itoa(id), nil, 200, &d)
		out := []string{}
		for _, r := range d.Runs {
			for _, e := range r.Trace {
				out = append(out, e.Decision+" "+e.Detail)
			}
		}
		return strings.Join(out, "\n")
	}

	// Info: people get warnings and above by default; Acme gets everything.
	id := send("order.created", "Order 7", "info")
	work()
	expect("info", aEM+": Order 7", aSMS+": Order 7")
	if tr := trace(id); !strings.Contains(tr, "suppressed kyle gets warning and above") || !strings.Contains(tr, "skipped The audience Stack Owners is in Trash") ||
		!strings.Contains(tr, "sent Queued for Acme · SMS") {
		t.Fatalf("trace:\n%s", tr)
	}
	// Each external message carries its own unsubscribe link.
	var d EventDetail
	h.api("GET", "/api/notify/events/"+itoa(id), nil, 200, &d)
	if len(d.Deliveries) != 2 || d.Deliveries[0].SubscriberID != acme.ID || d.Deliveries[0].Channel != "Acme · Email" || d.Deliveries[0].State != "sent" {
		t.Fatalf("deliveries %+v", d.Deliveries)
	}

	// Warning: everyone, through every format they take (not SMS for people).
	send("payment.failed", "Payment failed", "warning")
	work()
	expect("warning", kTG+": Payment failed", kEM+": Payment failed", sEM+": Payment failed", aEM+": Payment failed", aSMS+": Payment failed")

	// Kyle mutes; a Required step still reaches him.
	if _, err := db.Exec(ctx, `INSERT INTO notify_quiet_hours(subscriber_id,muted_until) VALUES($1,$2)`, kyleSub.ID, h.now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	send("payment.failed", "Muted", "warning")
	work()
	expect("muted", sEM+": Muted", aEM+": Muted", aSMS+": Muted")
	rt.Steps[0].Required = true
	h.api("PUT", "/api/notify/routes/"+rt.ID, RouteInput{Name: rt.Name, Match: rt.Match, Steps: rt.Steps, Version: rt.Version}, 200, &rt)
	send("order.created", "Required", "info")
	work()
	expect("required", kTG+": Required", kEM+": Required", sEM+": Required", aEM+": Required", aSMS+": Required")
	rt.Steps[0].Required = false
	h.api("PUT", "/api/notify/routes/"+rt.ID, RouteInput{Name: rt.Name, Match: rt.Match, Steps: rt.Steps, Version: rt.Version}, 200, &rt)
	if _, err := db.Exec(ctx, `UPDATE notify_quiet_hours SET muted_until=NULL WHERE subscriber_id=$1`, kyleSub.ID); err != nil {
		t.Fatal(err)
	}

	// Acme unsubscribes its phone with the link's token.
	token := h.nm.unsubscribeToken(acme.ID, aSMS)
	if w := h.post("/u/"+token[:len(token)-2]+"AA", nil, nil); w.Code != 404 {
		t.Fatalf("forged token: %d", w.Code)
	}
	// The page asks first: opening it changes nothing.
	page := func(method, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/u/"+token, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		w := httptest.NewRecorder()
		h.pub.ServeHTTP(w, r)
		return w
	}
	if w := page("GET", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Unsubscribe</h1>") || !strings.Contains(w.Body.String(), "SMS") ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("page: %d %s", w.Code, w.Body)
	}
	forged := httptest.NewRecorder()
	h.pub.ServeHTTP(forged, httptest.NewRequest("GET", "/u/"+token[:len(token)-2]+"AA", nil))
	if forged.Code != 404 || !strings.Contains(forged.Body.String(), "Link Not Valid") {
		t.Fatalf("a forged link's page: %d %s", forged.Code, forged.Body)
	}
	if w := page("POST", "t=1&n=forged"); w.Code != 400 {
		t.Fatalf("forged form: %d", w.Code)
	}
	var unsubs int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM notify_unsubscribes`).Scan(&unsubs)
	if unsubs != 0 {
		t.Fatal("opening the page or a forged form unsubscribed")
	}
	at := time.Now().Unix()
	form := url.Values{"t": {strconv.FormatInt(at, 10)}, "n": {h.nm.unsubscribeNonce(token, at)}}.Encode()
	if w := page("POST", form); w.Code != 200 || !strings.Contains(w.Body.String(), "<h1>Unsubscribed</h1>") {
		t.Fatalf("form: %d %s", w.Code, w.Body)
	}
	if w := page("GET", ""); !strings.Contains(w.Body.String(), "<h1>Unsubscribed</h1>") {
		t.Fatalf("a used link should show Done: %s", w.Body)
	}
	if w := h.post("/u/"+token, nil, nil); w.Code != 200 {
		t.Fatalf("unsubscribe: %d %s", w.Code, w.Body)
	}
	if w := h.post("/u/"+token, nil, nil); w.Code != 200 {
		t.Fatalf("again: %d", w.Code)
	}
	send("order.created", "Order 8", "info")
	work()
	expect("unsubscribed", aEM+": Order 8")

	// Quiet hours hold Acme's messages until they end; critical ones pass.
	now := h.now.UTC()
	qh := &QuietHours{Timezone: "UTC", Days: []int{0, 1, 2, 3, 4, 5, 6}, Start: now.Add(-time.Hour).Format("15:04"), End: now.Add(time.Hour).Format("15:04")}
	h.api("PUT", "/api/notify/subscribers/"+acme.ID+"/preferences", Preferences{QuietHours: qh,
		Types: []PreferenceRow{{EventType: "shop.order.*", Digest: "1h"}}}, 200, &p)
	if p.QuietHours == nil || p.QuietHours.Start != qh.Start || len(p.Types) != 1 || p.Types[0].Digest != "1h" {
		t.Fatalf("saved %+v", p)
	}
	id = send("payment.failed", "Late payment", "warning")
	send("payment.failed", "Payments down", "critical")
	work()
	expect("quiet", aEM+": Payments down", kTG+": Payments down", kEM+": Payments down", sEM+": Payments down",
		kTG+": Late payment", kEM+": Late payment", sEM+": Late payment")
	if tr := trace(id); !strings.Contains(tr, "held Held for Acme · Email until") {
		t.Fatalf("held trace:\n%s", tr)
	}
	h.now = h.now.Add(2 * time.Hour)
	work()
	expect("released", aEM+": Late payment")

	// Orders now collect in Acme's hourly digest: one message for both.
	h.api("PUT", "/api/notify/subscribers/"+acme.ID+"/preferences", Preferences{Types: []PreferenceRow{{EventType: "shop.order.*", Digest: "1h"}}}, 200, nil)
	send("order.created", "Order 9", "info")
	send("order.created", "Order 10", "info")
	work()
	expect("collecting")
	h.now = h.now.Add(61 * time.Minute)
	work()
	expect("digest", aEM+": 2 notifications")
	var body string
	if err := db.QueryRow(ctx, `SELECT rendered->>'body' FROM alert_deliveries WHERE subscriber_id=$1 ORDER BY id DESC LIMIT 1`, acme.ID).Scan(&body); err != nil || body != "• Order 9\n• Order 10" {
		t.Fatalf("digest body %q %v", body, err)
	}
	var unsub string
	if err := db.QueryRow(ctx, `SELECT rendered->'links'->0->>'url' FROM alert_deliveries WHERE subscriber_id=$1 ORDER BY id DESC LIMIT 1`, acme.ID).Scan(&unsub); err != nil ||
		unsub != "https://core.example/u/"+h.nm.unsubscribeToken(acme.ID, aEM) {
		t.Fatalf("digest unsubscribe link %q %v", unsub, err)
	}
}

func TestPreferenceRows(t *testing.T) {
	p := Preferences{Default: defaults("user"), Types: []PreferenceRow{
		{EventType: "gitlab.*", MinLevel: "info"},
		{EventType: "gitlab.pipeline.*", Digest: "15m"},
		{EventType: "gitlab.pipeline.failed", Formats: []string{"sms"}},
	}}
	cases := map[string]string{
		"gitlab.pipeline.failed":    "gitlab.pipeline.failed warning sms off",
		"gitlab.pipeline.succeeded": "gitlab.pipeline.* warning chat,email,inbox,push 15m",
		"gitlab.push":               "gitlab.* info inbox,email,chat,push off",
		"shop.order.created":        "* warning inbox,email,chat,push off",
	}
	for typ, want := range cases {
		r := p.rowFor(typ)
		formats := r.Formats
		if typ == "gitlab.pipeline.succeeded" {
			formats = slices.Sorted(slices.Values(formats))
		}
		if got := r.EventType + " " + r.MinLevel + " " + strings.Join(formats, ",") + " " + r.Digest; got != want {
			t.Errorf("%s: %s, want %s", typ, got, want)
		}
	}
	if formatOfContact("telegram") != "chat" || formatOfContact("sms") != "sms" || formatOfContact("email") != "email" {
		t.Error("formats of contact kinds")
	}
}

// How a recipient is reached follows their preferences: a format they do
// not take, a method they left, quiet hours and a mute, at a fixed time.
func TestRecipientPreview(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	at := time.Date(2026, 3, 4, 23, 0, 0, 0, time.UTC) // a Wednesday
	h.nm.Now = func() time.Time { return at }
	const mail, sms = "00000000-0000-4000-8000-0000000000d1", "00000000-0000-4000-8000-0000000000d2"
	fc := &fakeContacts{methods: map[string][]alerts.ContactRef{}}
	h.nm.Contacts = fc
	var s Subscriber
	h.api("POST", "/api/notify/subscribers", SubscriberInput{Name: "Example Ltd", Timezone: "UTC"}, 201, &s)
	fc.methods[s.ID] = []alerts.ContactRef{{ID: mail, Kind: "email", Label: "Email"}, {ID: sms, Kind: "sms", Label: "SMS"}}
	if _, err := h.nm.DB.Exec(ctx, `INSERT INTO notify_unsubscribes(subscriber_id,contact_method_id,event_type) VALUES($1,$2,'*')`, s.ID, mail); err != nil {
		t.Fatal(err)
	}
	muted := at.Add(time.Hour)
	h.api("PUT", "/api/notify/subscribers/"+s.ID+"/preferences", Preferences{
		Default:    PreferenceRow{MinLevel: "critical", Formats: []string{"email"}, Digest: "off"},
		Types:      []PreferenceRow{{EventType: "shop.*", MinLevel: "info", Formats: []string{"sms"}, Digest: "off"}},
		QuietHours: &QuietHours{Timezone: "UTC", Days: []int{3}, Start: "22:00", End: "07:00"},
		MutedUntil: &muted,
	}, 200, nil)
	r, err := h.nm.recipient(ctx, h.nm.DB, s)
	if err != nil {
		t.Fatal(err)
	}
	if r.MinLevel != "critical" || r.Inbox || r.Exceptions != 1 || len(r.Contacts) != 2 || r.Contacts[0].Off != "unsubscribed" || r.Contacts[1].Off != "preference" {
		t.Fatalf("recipient %+v", r)
	}
	if r.QuietUntil == nil || !r.QuietUntil.Equal(time.Date(2026, 3, 5, 7, 0, 0, 0, time.UTC)) || r.MutedUntil == nil {
		t.Fatalf("quiet %v muted %v", r.QuietUntil, r.MutedUntil)
	}
}
