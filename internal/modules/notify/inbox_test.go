package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

func TestInbox(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	db := h.nm.DB
	h.nm.Channels = h.am
	h.am.Prefs = h.nm
	h.am.Now = func() time.Time { return h.now }
	h.am.Register(h.mux)
	user := func(name, role string) string {
		id := platform.ID()
		if _, err := db.Exec(ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, id, name, role); err != nil {
			t.Fatal(err)
		}
		return id
	}
	kyle, sam := user("kyle", "operator"), user("sam", "viewer")

	// Upgrading keeps the old inbox settings as preferences.
	ann, bob := user("ann", "viewer"), user("bob", "viewer")
	if _, err := db.Exec(ctx, `INSERT INTO user_notification_settings(user_id,min_level,types) VALUES($1,'info','{}'),($2,'critical','{backup_run,server_usage}')`, ann, bob); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, strings.Replace(schemaInbox, "INSERT INTO module_migrations VALUES('notify',4);", "", 1)); err != nil {
		t.Fatal(err)
	}
	upgraded := func(uid string) string {
		t.Helper()
		p, err := h.nm.myPreferences(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{p.Default.MinLevel + ":" + strings.Join(p.Default.Formats, ",")}
		for _, x := range p.Types {
			out = append(out, x.EventType+":"+strings.Join(x.Formats, ","))
		}
		return strings.Join(out, " ")
	}
	if got := upgraded(ann); got != "info:chat,email,inbox,push" {
		t.Fatalf("ann upgraded: %s", got)
	}
	if got := upgraded(bob); got != "critical:chat,email,push alert.backup_run:chat,email,inbox,push alert.server_usage:chat,email,inbox,push" {
		t.Fatalf("bob upgraded: %s", got)
	}
	as := func(uid, method, path string, body any, want int, out any) {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: uid, Username: "someone", Role: "operator"}))
		w := httptest.NewRecorder()
		h.mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, path, w.Code, w.Body, want)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	inbox := func(uid, tab string) alerts.Inbox {
		t.Helper()
		var in alerts.Inbox
		as(uid, "GET", "/api/notifications?tab="+tab, nil, 200, &in)
		return in
	}
	titles := func(in alerts.Inbox) string {
		out := []string{}
		for _, i := range in.Items {
			out = append(out, i.Title)
		}
		return strings.Join(out, "|")
	}

	// The old inbox settings live on in preferences: Sam wants critical
	// backup alerts only.
	as(sam, "PUT", "/api/notifications/settings", alerts.InboxSettings{MinLevel: "critical", Types: []string{alerts.BackupRun}}, 200, nil)
	var old alerts.InboxSettings
	as(sam, "GET", "/api/notifications/settings", nil, 200, &old)
	if old.MinLevel != "critical" || strings.Join(old.Types, ",") != alerts.BackupRun {
		t.Fatalf("old settings %+v", old)
	}
	var mine MyPreferences
	as(sam, "GET", "/api/me/notify/preferences", nil, 200, &mine)
	if mine.Default.MinLevel != "critical" || slices.Contains(mine.Default.Formats, "inbox") || len(mine.Types) != 1 ||
		mine.Types[0].EventType != "alert.backup_run" || !slices.Contains(mine.Types[0].Formats, "inbox") || strings.Join(mine.Reachable, ",") != "inbox" {
		t.Fatalf("sam's preferences %+v", mine)
	}
	as(sam, "PUT", "/api/notifications/settings", alerts.InboxSettings{MinLevel: "critical", Types: []string{}}, 200, nil)
	as(sam, "GET", "/api/me/notify/preferences", nil, 200, &mine)
	if !slices.Contains(mine.Default.Formats, "inbox") || len(mine.Types) != 0 {
		t.Fatalf("every type again: %+v", mine)
	}
	as(sam, "PUT", "/api/notifications/settings", alerts.InboxSettings{MinLevel: "critical", Types: []string{alerts.BackupRun}}, 200, nil)

	// Alerts reach inboxes by preferences.
	raise := func(key, typ, level, title string) {
		t.Helper()
		if err := h.am.Raise(ctx, alerts.Event{Key: key, Type: typ, Level: level, Title: title, Message: "m"}); err != nil {
			t.Fatal(err)
		}
	}
	raise("disk", alerts.ServerUsageDisk, "warning", "Disk full")
	raise("nightly", alerts.BackupRun, "critical", "Backup failed")
	raise("cpu", alerts.ServerUsageCPU, "critical", "CPU hot")
	if got := titles(inbox(kyle, "all")); got != "CPU hot|Backup failed|Disk full" {
		t.Fatalf("kyle: %s", got)
	}
	if got := titles(inbox(sam, "all")); got != "Backup failed" {
		t.Fatalf("sam: %s", got)
	}

	// A route sends to Kyle's inbox through an audience, without a contact
	// method; the item says where it came from and links to the event.
	var team Audience
	kyleSubs, _ := userSubscribers(ctx, db, []string{kyle})
	h.api("POST", "/api/notify/audiences", AudienceInput{Name: "Team", Kind: "list", Members: kyleSubs}, 201, &team)
	var rt Route
	h.api("POST", "/api/notify/routes", RouteInput{Name: "Shop", Match: Match{Types: []string{"shop.*"}},
		Steps: []Step{{Kind: "send", Audiences: []string{team.ID}}}}, 201, &rt)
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
		if err := h.nm.work(ctx); err != nil {
			t.Fatal(err)
		}
		return res.EventID
	}
	id := send("order.failed", "Payment failed", "warning")
	in := inbox(kyle, "all")
	if in.Unread != 4 || in.Items[0].Title != "Payment failed" || in.Items[0].Event != "event" || in.Items[0].EventID == nil || *in.Items[0].EventID != id ||
		in.Items[0].Link != inboxLink(id) || in.Items[0].Context != "Shop · Shop" || in.Items[0].Level != "warning" {
		t.Fatalf("route item %+v (unread %d)", in.Items[0], in.Unread)
	}
	send("order.created", "New order", "info") // below Kyle's warning
	if got := titles(inbox(kyle, "all")); got != "Payment failed|CPU hot|Backup failed|Disk full" {
		t.Fatalf("an info event reached kyle: %s", got)
	}

	// Snooze, archive, unarchive and unread; nothing is deleted.
	pay, cpu := in.Items[0].ID, in.Items[1].ID
	path := func(id int64, action string) string { return "/api/notifications/" + itoa(id) + "/" + action }
	as(kyle, "POST", path(pay, "snooze"), nil, 200, nil)
	as(sam, "POST", path(cpu, "archive"), nil, 404, nil)
	as(kyle, "POST", path(cpu, "archive"), nil, 200, nil)
	in = inbox(kyle, "all")
	if titles(in) != "Backup failed|Disk full" || in.Unread != 2 {
		t.Fatalf("after snooze and archive: %s (%d)", titles(in), in.Unread)
	}
	if got := titles(inbox(kyle, "archived")); got != "CPU hot" {
		t.Fatalf("archived: %s", got)
	}
	h.now = h.now.Add(61 * time.Minute)
	in = inbox(kyle, "unread")
	if titles(in) != "Payment failed|Backup failed|Disk full" || in.Unread != 3 {
		t.Fatalf("the snooze should end: %s (%d)", titles(in), in.Unread)
	}
	as(kyle, "POST", path(cpu, "unarchive"), nil, 200, nil)
	as(kyle, "POST", path(pay, "read"), nil, 200, nil)
	as(kyle, "POST", path(pay, "unread"), nil, 200, nil)
	as(kyle, "POST", path(pay, "snooze"), map[string]int{"minutes": 0}, 400, nil)
	if got := inbox(kyle, "unread"); len(got.Items) != 3 || got.Unread != 3 {
		t.Fatalf("unread after unarchive: %s (%d)", titles(got), got.Unread)
	}
	var n int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM user_notifications WHERE user_id=$1`, kyle).Scan(&n)
	if n != 4 {
		t.Fatalf("kyle's items: %d", n)
	}

	// Mute stops what is not Required, applies at once, and survives saving
	// preferences; a Required route is listed and still reaches the inbox.
	as(kyle, "PUT", "/api/me/notify/mute", MuteInput{Until: &h.now}, 400, nil)
	until := h.now.Add(time.Hour)
	as(kyle, "PUT", "/api/me/notify/mute", MuteInput{Until: &until}, 200, &mine)
	if mine.MutedUntil == nil || mine.MutedUntil.Sub(until).Abs() > time.Second {
		t.Fatalf("mute %+v", mine.MutedUntil)
	}
	mine.Types = []PreferenceRow{{EventType: "shop.*", MinLevel: "info"}}
	mine.MutedUntil = nil
	as(kyle, "PUT", "/api/me/notify/preferences", mine.Preferences, 200, &mine)
	if mine.MutedUntil == nil || len(mine.Types) != 1 || len(mine.RequiredRoutes) != 0 {
		t.Fatalf("saved %+v", mine)
	}
	send("order.created", "Muted order", "info")
	rt.Steps[0].Required = true
	h.api("PUT", "/api/notify/routes/"+rt.ID, RouteInput{Name: rt.Name, Match: rt.Match, Steps: rt.Steps, Version: rt.Version}, 200, &rt)
	send("order.created", "Required order", "info")
	if got := titles(inbox(kyle, "all")); !strings.HasPrefix(got, "Required order|") || strings.Contains(got, "Muted order") {
		t.Fatalf("mute and required: %s", got)
	}
	as(kyle, "GET", "/api/me/notify/preferences", nil, 200, &mine)
	if strings.Join(mine.RequiredRoutes, ",") != "Shop" {
		t.Fatalf("required routes %v", mine.RequiredRoutes)
	}
	as(kyle, "PUT", "/api/me/notify/mute", MuteInput{}, 200, &mine)
	if mine.MutedUntil != nil {
		t.Fatal("unmute")
	}
}
