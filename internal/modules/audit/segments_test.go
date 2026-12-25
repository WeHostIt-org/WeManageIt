package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// TestMasterKeyClosesASegment: after a replacement the chain is checked over
// both segments, and the old key forges nothing in either.
func TestMasterKeyClosesASegment(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	keys := [][]byte{bytes.Repeat([]byte{5}, 32), bytes.Repeat([]byte{6}, 32), bytes.Repeat([]byte{7}, 32)}
	write := func(n int) {
		t.Helper()
		for i := range n {
			if err := platform.WriteAudit(ctx, f.db, platform.AuditEntry{Actor: "ada", Action: "thing.change", Resource: strconv.Itoa(i), Outcome: "success"}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := f.m.Seal(ctx); err != nil {
			t.Fatal(err)
		}
	}
	set := func(k platform.Keys) {
		t.Helper()
		if err := f.m.Vault.SetKeys(k); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(from, to int) {
		t.Helper()
		set(platform.Keys{Master: keys[to], Data: keys[0], Partner: keys[from], Retired: keys[:from]})
		write(1) // While it runs the chain stays with the old key.
		if v, err := f.m.Verify(ctx); err != nil || !v.OK {
			t.Fatalf("while replacing: %+v %v", v, err)
		}
		if err := pgx.BeginFunc(ctx, f.db, func(tx pgx.Tx) error {
			return f.m.Relink(ctx, tx, platform.KeyID(keys[from]), platform.KeyID(keys[to]))
		}); err != nil {
			t.Fatal(err)
		}
		set(platform.Keys{Master: keys[to], Data: keys[0], Retired: keys[:to]})
	}
	problems := func() []Problem {
		t.Helper()
		v, err := f.m.Verify(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v.Problems
	}
	write(4)
	replace(0, 1)
	write(3)
	v, err := f.m.Verify(ctx)
	if err != nil || !v.OK || len(v.Links) != 1 || v.Links[0].Seq != 5 || !v.Links[0].Intact || v.Verified != 9 || v.SigningKey != v.Links[0].NewPublic {
		t.Fatalf("%+v %v", v, err)
	}
	h, err := f.m.Checkpoint(ctx)
	if err != nil || !VerifyHead(h) || h.PublicKey != v.Links[0].NewPublic {
		t.Fatal("the head is not signed with the new key", err)
	}
	raw, _ := json.Marshal(v)
	for _, k := range keys {
		if bytes.Contains(raw, k) {
			t.Fatal("a key in the answer")
		}
	}

	// forge writes entries from seq on again with the first key, as whoever
	// has it and the database can.
	old, _ := platform.NewVault(keys[0])
	forge := func(tx pgx.Tx, from int64) {
		t.Helper()
		if _, err := tx.Exec(ctx, `UPDATE audit SET actor='mallory' WHERE seq=$1`, from); err != nil {
			t.Fatal(err)
		}
		rows, err := tx.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq IS NOT NULL ORDER BY seq`)
		if err != nil {
			t.Fatal(err)
		}
		list := []Event{}
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				t.Fatal(err)
			}
			list = append(list, e)
		}
		rows.Close()
		prev := ""
		for _, e := range list {
			if *e.Seq >= from {
				e.Digest = digestOf(old.Derive(chainPurpose), prev, *e.Seq, e)
				if _, err = tx.Exec(ctx, `UPDATE audit SET digest=$2 WHERE id=$1`, e.ID, e.Digest); err != nil {
					t.Fatal(err)
				}
			}
			prev = e.Digest
		}
	}
	for name, attack := range map[string]func(tx pgx.Tx){
		"an old entry":                     func(tx pgx.Tx) { forge(tx, 2) },
		"a new entry":                      func(tx pgx.Tx) { forge(tx, 7) },
		"everything, and the link is gone": func(tx pgx.Tx) { forge(tx, 2); _, _ = tx.Exec(ctx, `DELETE FROM audit_links`) },
		"the end":                          func(tx pgx.Tx) { _, _ = tx.Exec(ctx, `DELETE FROM audit WHERE seq>3`) },
		"an old entry and the link's digest": func(tx pgx.Tx) {
			forge(tx, 2)
			_, _ = tx.Exec(ctx, `UPDATE audit_links SET digest=(SELECT digest FROM audit WHERE seq=5)`)
		},
	} {
		tx, err := f.db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		attack(tx)
		if v, err := f.m.verify(ctx, tx); err != nil || v.OK {
			t.Errorf("%s was forged with the old key: %v", name, err)
		}
		_ = tx.Rollback(ctx)
	}
	if p := problems(); len(p) > 0 {
		t.Fatalf("%+v", p)
	}

	// New redaction rules reach old segments: sealed again, links too.
	replace(1, 2)
	write(2)
	if err = pgx.BeginFunc(ctx, f.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE audit SET details='{"a":1}' WHERE seq=2`); err != nil {
			return err
		}
		_, _, err := f.m.reseal(ctx, tx, 2)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if v, err = f.m.Verify(ctx); err != nil || !v.OK || len(v.Links) != 2 {
		t.Fatalf("%+v %v", v, err)
	}
	// Retention removes a whole segment.
	if _, err = f.db.Exec(ctx, `UPDATE audit_settings SET retention_days=1`); err != nil {
		t.Fatal(err)
	}
	last := v.Links[0].Seq + 1
	digest := ""
	if err = f.db.QueryRow(ctx, `SELECT digest FROM audit WHERE seq=$1`, last).Scan(&digest); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(ctx, `DELETE FROM audit WHERE seq<=$1`, last); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(ctx, `UPDATE audit_settings SET anchor_seq=$1,anchor_digest=$2,anchor_mac=$3`, last, digest, anchorMAC(old.Derive(chainPurpose), last, digest)); err != nil {
		t.Fatal(err)
	}
	if len(problems()) == 0 {
		t.Fatal("the old key moved the anchor")
	}
	if _, err = f.db.Exec(ctx, `UPDATE audit_settings SET anchor_mac=$1`, anchorMAC(f.m.Vault.Derive(chainPurpose), last, digest)); err != nil {
		t.Fatal(err)
	}
	if p := problems(); len(p) > 0 {
		t.Fatalf("%+v", p)
	}
}
