package notify

import (
	"context"
	"testing"
	"time"

	"wemanageit/internal/platform"
)

// TestNotifySettings covers the Settings API and what each setting changes
// (docs/NOTIFICATIONS.md#settings), and the Subscribers page's summaries,
// unsubscribes and deliveries (#subscribers).
func TestNotifySettings(t *testing.T) {
	h := newSourceHarness(t)
	ctx := context.Background()
	db := h.nm.DB

	// Defaults until someone saves.
	var s Settings
	h.api("GET", "/api/notify/settings", nil, 200, &s)
	if s.EventDays != 30 || s.MessageDays != 7 || s.DeliveryDays != 90 || s.DigestSeconds != 3600 || s.DailyDigestAt != "08:00" || s.SourceRatePerMin != 60 || s.Version != 0 {
		t.Fatalf("defaults %+v", s)
	}
	for _, bad := range []Settings{
		{EventDays: 6, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 60},
		{EventDays: 30, MessageDays: 31, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 60},
		{EventDays: 30, MessageDays: 7, DeliveryDays: 366, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 60},
		{EventDays: 30, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 61, DailyDigestAt: "08:00", SourceRatePerMin: 60},
		{EventDays: 30, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "8am", SourceRatePerMin: 60},
		{EventDays: 30, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 0},
		{EventDays: 30, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 60, SenderName: "Evil <x@y>"},
	} {
		h.api("PUT", "/api/notify/settings", bad, 400, nil)
	}
	in := Settings{EventDays: 10, MessageDays: 2, DeliveryDays: 30, DigestSeconds: 900, DailyDigestAt: "06:30", SourceRatePerMin: 20, SenderName: " Example Shop "}
	h.api("PUT", "/api/notify/settings", in, 200, &s)
	if s.EventDays != 10 || s.SenderName != "Example Shop" || s.Version != 1 || s.UpdatedBy != "admin" {
		t.Fatalf("saved %+v", s)
	}
	h.api("PUT", "/api/notify/settings", in, 409, nil) // version 0 again
	in.Version = 1
	in.SourceRatePerMin = 25
	h.api("PUT", "/api/notify/settings", in, 200, &s)
	if s.Version != 2 || s.SourceRatePerMin != 25 {
		t.Fatalf("second save %+v", s)
	}
	if got := h.nm.senderName(ctx); got != "Example Shop" {
		t.Fatalf("sender %q", got)
	}

	// New sources start at the setting's limit.
	var src SourceSecret
	h.api("POST", "/api/notify/sources", map[string]any{"name": "Shop", "slug": "shop", "preset": "generic"}, 201, &src)
	if src.Source.RatePerMin != 25 {
		t.Fatalf("source rate %d", src.Source.RatePerMin)
	}

	// Daily digests go out at the set time in the subscriber's zone.
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	at, err := h.nm.digestRelease(ctx, db, Subscriber{ID: platform.ID(), Timezone: "Europe/Amsterdam"}, Preferences{}, platform.ID(), "daily", 0, now)
	if err != nil || !at.Equal(time.Date(2026, 11, 17, 5, 30, 0, 0, time.UTC)) {
		t.Fatalf("daily at %v %v", at, err)
	}

	// Pruning keeps events for EventDays.
	if _, err = db.Exec(ctx, `INSERT INTO notify_events(source_id,type,severity,action,title,received_at) VALUES($1,'t.old','info','event','old',$2),($1,'t.new','info','event','new',$3)`,
		InternalSource, h.now.Add(-11*24*time.Hour), h.now.Add(-9*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = h.nm.prune(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM notify_events WHERE type LIKE 't.%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("after prune %d %v", n, err)
	}

	// Summaries, unsubscribes and resubscribing. Package incidents owns
	// contact_methods; a minimal table stands in.
	if _, err = db.Exec(ctx, `CREATE TABLE IF NOT EXISTS contact_methods(id uuid PRIMARY KEY,user_id uuid,subscriber_id uuid,kind text NOT NULL,verified_at timestamptz,created_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	var acme, north Subscriber
	h.api("POST", "/api/notify/subscribers", SubscriberInput{Name: "Acme"}, 201, &acme)
	h.api("POST", "/api/notify/subscribers", SubscriberInput{Name: "Northwind"}, 201, &north)
	mail, phone := platform.ID(), platform.ID()
	if _, err = db.Exec(ctx, `INSERT INTO contact_methods(id,subscriber_id,kind,verified_at) VALUES($1,$3,'email',now()),($2,$3,'sms',now())`, mail, phone, acme.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `INSERT INTO notify_unsubscribes(subscriber_id,contact_method_id) VALUES($1,$2)`, acme.ID, phone); err != nil {
		t.Fatal(err)
	}
	var aud Audience
	h.api("POST", "/api/notify/audiences", AudienceInput{Name: "Customers", Kind: "list", Members: []string{acme.ID}}, 201, &aud)
	var sums map[string]SubscriberSummary
	h.api("GET", "/api/notify/subscriber-summaries", nil, 200, &sums)
	a := sums[acme.ID]
	if len(a.Contacts) != 1 || a.Contacts[0] != "email" || a.Unsubscribed != 1 || !a.Reachable || len(a.Audiences) != 1 || a.Audiences[0] != "List · Customers" {
		t.Fatalf("acme summary %+v", a)
	}
	if b := sums[north.ID]; b.Reachable || len(b.Contacts) != 0 {
		t.Fatalf("northwind summary %+v", b)
	}
	var uns []Unsubscribe
	h.api("GET", "/api/notify/subscribers/"+acme.ID+"/unsubscribes", nil, 200, &uns)
	if len(uns) != 1 || uns[0].ContactMethodID != phone {
		t.Fatalf("unsubscribes %+v", uns)
	}
	h.api("POST", "/api/notify/subscribers/"+acme.ID+"/unsubscribes/"+mail+"/undo", nil, 404, nil)
	h.api("POST", "/api/notify/subscribers/"+acme.ID+"/unsubscribes/"+phone+"/undo", nil, 200, nil)
	h.api("GET", "/api/notify/subscribers/"+acme.ID+"/unsubscribes", nil, 200, &uns)
	if len(uns) != 0 {
		t.Fatalf("after undo %+v", uns)
	}
	var audited int
	if err = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='notify.resubscribe'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("audit %d %v", audited, err)
	}
	var deliveries []SubscriberDelivery
	h.api("GET", "/api/notify/subscribers/"+acme.ID+"/deliveries", nil, 200, &deliveries)
	if len(deliveries) != 0 {
		t.Fatalf("deliveries %+v", deliveries)
	}
}
