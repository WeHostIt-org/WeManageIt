package remote

import (
	"bytes"
	"context"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// TestRecordingsMoveToANewMasterKey: a recording verifies before, during and
// after a replacement, also one that is still being recorded; the old key
// opens none afterwards, and what was changed before still does not verify.
func TestRecordingsMoveToANewMasterKey(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	schema := "remote_rekey_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	first, second := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	vault, _ := platform.NewVault(first)
	if err = m.UseVault(vault); err != nil {
		t.Fatal(err)
	}
	set := func(k platform.Keys) {
		t.Helper()
		if err := vault.SetKeys(k); err != nil {
			t.Fatal(err)
		}
	}
	load := func(id string) Recording {
		t.Helper()
		c, err := scanRecording(db.QueryRow(ctx, `SELECT `+recordingColumns+` FROM remote_recordings r JOIN remote_sessions s ON s.id=r.session_id WHERE r.id::text=$2 AND r.tenant_id=$1`, 1, id))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	add := func(id, text string) {
		t.Helper()
		r := &recording{m: m, id: id, bind: load(id).bind(), tenant: tenant.Platform}
		if err := r.store([]event{{ms: 1, kind: kindOutput, data: []byte(text)}}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	begin := func() string {
		t.Helper()
		var session, id string
		start := time.Now().UTC().Truncate(time.Microsecond)
		if err := db.QueryRow(ctx, `INSERT INTO remote_sessions(terminal_id,connection_id,name,target,protocol,user_id,username,started_at) VALUES('t','c1','web','host.example.com','ssh','u1','alex',$1) RETURNING id::text`, start).Scan(&session); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(ctx, `INSERT INTO remote_recordings(session_id,key_id) VALUES($1::uuid,$2) RETURNING id::text`, session, vault.ID()).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := platform.WriteAudit(ctx, db, platform.AuditEntry{Actor: "alex", Action: "remote.session.start", Resource: "remote-session:" + session, Outcome: "success",
			Details: map[string]any{"recording": id, "connection": "c1", "target": "host.example.com", "user": "u1", "startedAt": start.UnixMicro()}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	end := func(id string) {
		t.Helper()
		c := load(id)
		if _, err := db.Exec(ctx, `UPDATE remote_recordings SET state='complete',ended_at=now() WHERE id::text=$1`, id); err != nil {
			t.Fatal(err)
		}
		if err := platform.WriteAudit(ctx, db, platform.AuditEntry{Actor: "alex", Action: "remote.session.end", Resource: "remote-session:" + c.SessionID, Outcome: "success",
			Details: map[string]any{"recording": id, "chainHead": hex.EncodeToString(c.head), "chunks": c.Chunks}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(when, id, want string) Integrity {
		t.Helper()
		in, err := m.walk(ctx, load(id), 0, -1, nil)
		if err != nil || in.Status != want {
			t.Fatalf("%s: %+v %v", when, in, err)
		}
		return in
	}
	rekey := func(dry bool, want int) {
		t.Helper()
		if n, err := m.Rekey(ctx, dry); err != nil || n != want {
			t.Fatalf("left %d, not %d: %v", n, want, err)
		}
	}
	done, live, bad, cut := begin(), begin(), begin(), begin()
	for _, id := range []string{done, live, bad, cut} {
		add(id, "one")
		add(id, "two")
		add(id, "three")
	}
	end(done)
	end(bad)
	end(cut)
	if _, err = db.Exec(ctx, `UPDATE remote_recording_chunks SET mac=data WHERE recording_id::text=$1 AND seq=1`, bad); err != nil {
		t.Fatal(err)
	}
	// The last chunk is gone, and the head put to the one before it.
	if _, err = db.Exec(ctx, `UPDATE remote_recordings SET chunks=2,chain_head=(SELECT mac FROM remote_recording_chunks WHERE recording_id::text=$1 AND seq=1) WHERE id::text=$1`, cut); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `DELETE FROM remote_recording_chunks WHERE recording_id::text=$1 AND seq=2`, cut); err != nil {
		t.Fatal(err)
	}
	all := func(when string) {
		t.Helper()
		check(when, done, Verified)
		check(when, live, NotYetVerified)
		if in := check(when, bad, DoesNotMatch); in.BrokenAt == nil || *in.BrokenAt != 1 {
			t.Fatalf("%s: broken at %v", when, in.BrokenAt)
		}
		check(when, cut, DoesNotMatch)
	}
	all("before")
	set(platform.Keys{Master: second, Data: first, Partner: first})
	add(live, "four") // The session goes on under the new key.
	all("started")
	rekey(true, 4)
	was := load(done)
	rekey(false, 0)
	rekey(true, 0)
	all("moved")
	// Someone who was replaying it is told to begin again, not that it was
	// changed.
	if _, err = m.walk(ctx, was, 0, -1, nil); err != nil {
		if err != errRekeyed {
			t.Fatal(err)
		}
	} else {
		t.Fatal("a recording read before the move looks whole or changed")
	}
	// Back, forward again and committed.
	set(platform.Keys{Master: first, Data: first, Partner: second})
	all("going back")
	rekey(false, 0)
	set(platform.Keys{Master: first, Data: first})
	all("back")
	set(platform.Keys{Master: second, Data: first, Partner: first})
	rekey(false, 0)
	set(platform.Keys{Master: second, Data: first, Retired: [][]byte{first}})
	add(live, "five")
	end(live)
	check("committed", done, Verified)
	check("committed", live, Verified)
	check("committed", bad, DoesNotMatch)
	check("committed", cut, DoesNotMatch)

	// Whoever has the old key opens no chunk.
	old, _ := platform.NewVault(first)
	s, err := newSealer(old.Derive(sealPurpose), old.Derive(chainPurpose))
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(ctx, `SELECT recording_id::text,seq,data FROM remote_recording_chunks`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	binds := map[string]string{}
	for _, id := range []string{done, live, bad, cut} {
		binds[id] = load(id).bind()
	}
	for rows.Next() {
		var id string
		var seq int
		var data []byte
		if err = rows.Scan(&id, &seq, &data); err != nil {
			t.Fatal(err)
		}
		n++
		if _, err = s.open(id, seq, binds[id], data); err == nil {
			t.Fatal("a chunk opens with the old key")
		}
	}
	if n != 13 {
		t.Fatalf("%d chunks", n)
	}
}
