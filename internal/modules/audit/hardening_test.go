package audit

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/platform"
)

// The fixture's PUT /api/things/{id} declares note and hooks.*.address as
// write-only.
var _ = platform.AuditSecrets("PUT /api/things/{id}", "note", "hooks.*.address")

func TestDeclaredSecretsNeverReachTheTrail(t *testing.T) {
	f := newFixture(t)
	f.call(t, "ada", "PUT", "/api/things/7", `{"name":"web","note":"SECRET-note","hooks":[{"kind":"slack","address":"SECRET-hook"}],
	 "destination":{"url":"https://hooks.slack.com/services/SECRET-slack"},"headers":{"X-API-Key":"SECRET-header"},"connectionString":"SECRET-dsn"}`, 200)
	list := f.events(t, "category=request")
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if s := string(list[0].Details); strings.Contains(s, "SECRET") || !strings.Contains(s, `"name":"web"`) || !strings.Contains(s, `"kind":"slack"`) {
		t.Fatal(s)
	}
}

func TestStoredEntriesAreRedactedAndSealedAgain(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	write := func(details string) {
		t.Helper()
		if _, err := f.db.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome,category,details) VALUES('ada','api.request','PUT /api/things/7','success','request',$1::jsonb)`, details); err != nil {
			t.Fatal(err)
		}
	}
	// Entries recorded under the old rules, then later ones.
	write(`{"n":1}`)
	write(`{"route":"PUT /api/things/{id}","body":{"name":"web","note":"SECRET-a","big":12345678901234567890}}`)
	write(`{"n":3,"after":{"destination":{"url":"https://discord.com/api/webhooks/SECRET-b"}}}`)
	write(`{"n":4}`)
	if _, err := f.m.Seal(ctx); err != nil {
		t.Fatal(err)
	}
	before, _ := f.m.Verify(ctx)
	// Pretend the rules have not run yet.
	_, _ = f.db.Exec(ctx, `UPDATE audit_settings SET redaction_version=0`)
	n, err := f.m.Reredact(ctx)
	if err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	var text string
	_ = f.db.QueryRow(ctx, `SELECT string_agg(details::text,' ') FROM audit WHERE action='api.request'`).Scan(&text)
	if strings.Contains(text, "SECRET") || !strings.Contains(text, "12345678901234567890") {
		t.Fatal(text)
	}
	_, _ = f.m.Seal(ctx)
	v, err := f.m.Verify(ctx)
	if err != nil || !v.OK || v.Verified != 6 {
		t.Fatalf("%+v %v", v, err)
	}
	// The entry before the first change keeps its digest; the redaction
	// entry names the head it replaced; a head is exported after it.
	var first string
	_ = f.db.QueryRow(ctx, `SELECT digest FROM audit WHERE seq=1`).Scan(&first)
	redact := f.events(t, "action=audit.redact")
	if first == "" || len(redact) != 1 || !strings.Contains(string(redact[0].Details), before.Head) || !strings.Contains(string(redact[0].Details), `"resealedFrom":2`) {
		t.Fatalf("%s %+v", first, redact)
	}
	if heads := f.events(t, "action=audit.head"); len(heads) != 1 {
		t.Fatalf("%+v", heads)
	}
	// Once per rules version.
	if n, err := f.m.Reredact(ctx); n != 0 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	// A broken chain is not sealed again: the redacted entry keeps its
	// digest, so Verify still shows it, and the redaction lists it.
	_, _ = f.db.Exec(ctx, `UPDATE audit SET actor='mallory' WHERE seq=1`)
	write(`{"n":9}`)
	_, _ = f.m.Seal(ctx)
	_, _ = f.db.Exec(ctx, `UPDATE audit SET details='{"password":"SECRET-c"}' WHERE seq=4`)
	_, _ = f.db.Exec(ctx, `UPDATE audit_settings SET redaction_version=0`)
	if n, err := f.m.Reredact(ctx); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	redact = f.events(t, "action=audit.redact")
	if len(redact) != 2 || !strings.Contains(string(redact[0].Details), `"unsealed":[4]`) {
		t.Fatalf("%+v", redact)
	}
	if v, _ := f.m.Verify(ctx); v.OK || len(v.Problems) != 2 {
		t.Fatalf("%+v", v)
	}
}

func TestAnchorAndHeads(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for range 3 {
		_ = platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "thing.change", Resource: "r", Outcome: "success"})
	}
	h, err := f.m.Checkpoint(ctx)
	if err != nil || h.Seq != 3 || !VerifyHead(h) {
		t.Fatalf("%+v %v", h, err)
	}
	// A forged head does not verify; nothing new means no new checkpoint.
	forged := h
	forged.Seq = 2
	if VerifyHead(forged) {
		t.Fatal("forged head verified")
	}
	if again, _ := f.m.Checkpoint(ctx); again.Seq != 0 {
		t.Fatalf("%+v", again)
	}
	// The checkpoint is an entry, its details carry the signed head, and
	// the public key matches the one Verify reports.
	heads := f.events(t, "action=audit.head")
	var stored Head
	if len(heads) != 1 || json.Unmarshal(heads[0].Details, &stored) != nil || !VerifyHead(stored) {
		t.Fatalf("%+v", heads)
	}
	v, _ := f.m.Verify(ctx)
	if !v.OK || v.SigningKey != h.PublicKey {
		t.Fatalf("%+v", v)
	}
	// Moving the anchor to hide the first entries needs the key.
	var digest string
	_ = f.db.QueryRow(ctx, `SELECT digest FROM audit WHERE seq=2`).Scan(&digest)
	_, _ = f.db.Exec(ctx, `DELETE FROM audit WHERE seq<=2`)
	_, _ = f.db.Exec(ctx, `UPDATE audit_settings SET anchor_seq=2,anchor_digest=$1`, digest)
	if v, _ := f.m.Verify(ctx); v.OK || len(v.Problems) != 1 || !strings.Contains(v.Problems[0].Reason, "anchor") {
		t.Fatalf("%+v", v)
	}
}

func TestStaleStartedEntriesAreInterrupted(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, _ = f.db.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome,created_at) VALUES('ada','api.request','old','started',now()-interval '2 days'),('ada','api.request','new','started',now())`)
	if n, err := f.m.Interrupt(ctx); n != 1 || err != nil {
		t.Fatalf("%d %v", n, err)
	}
	if n, _ := f.m.Seal(ctx); n != 1 {
		t.Fatal("the interrupted entry was not sealed")
	}
	var outcome string
	_ = f.db.QueryRow(ctx, `SELECT outcome FROM audit WHERE resource='new'`).Scan(&outcome)
	if outcome != "started" {
		t.Fatal(outcome)
	}
}
