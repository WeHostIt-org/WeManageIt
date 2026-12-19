package server

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// TestRemoteRecordingReview covers the RA2 security review against the
// full server: verification needs the audit trail to agree, broken
// recordings never stream as whole, terminals opened without a connection
// count under their Server, required recording reaches open sessions and
// ways in that cannot be recorded, removed recordings cannot be held, and
// sessions on another Core are listed but not reached.
func TestRemoteRecordingReview(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Changes.DB
	ctx := f.ctx
	hosts := make(chan net.Conn, 8)
	f.app.Terminals.Agent = func(ctx context.Context, id string, spec terminal.Spec) (terminal.Session, error) {
		a, b := net.Pipe()
		hosts <- b
		return pipeSession{a}, nil
	}
	defer f.app.Terminals.Shutdown()
	const agentEnv = "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6e"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-03','agent://'||$1::text,'{}')`, agentEnv)
	settings := map[string]any{"mode": "on", "allTerminals": true, "recordInput": false, "retentionDays": 30, "maxSizeMb": 64, "maxHours": 4, "storageGb": 5}
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)

	// Item 8: a terminal opened without a connection is listed under its
	// Server, so Watch access on Servers covers it.
	term := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/terminals", map[string]any{"environmentId": agentEnv, "target": "server"}, 201), &term)
	host := <-hosts
	var conn, sid, recID string
	waitFor(t, func() bool {
		return db.QueryRow(ctx, `SELECT connection_id,id::text,COALESCE(recording_id::text,'') FROM remote_sessions WHERE terminal_id=$1`, term["id"]).Scan(&conn, &sid, &recID) == nil
	})
	if conn != "server:"+agentEnv || recID == "" {
		t.Fatalf("session stored under %q, recording %q", conn, recID)
	}
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": "servers", "principal": "user:" + f.ids["inc-viewer"], "right": "watch"}, 201)
	var sessions []map[string]any
	f.decode(f.call(f.viewer, "GET", "/api/remote/sessions?state=live", nil, 200), &sessions)
	if len(sessions) != 1 || sessions[0]["canWatch"] != true {
		t.Fatalf("Watch access on Servers does not cover the terminal: %+v", sessions)
	}

	// Item 4: an open recording is not yet verified; a stale one says so.
	var in map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "unverified" || in["ok"] != true {
		t.Fatalf("open recording %+v", in)
	}

	// Item 2: chunks stay readable and a stream that breaks part way is
	// aborted, never a short 200 that looks whole.
	block := bytes.Repeat([]byte("served /api/items in 12ms status=200 bytes=5120\r\n"), 7000)
	for i := 0; i < 2; i++ {
		if _, err := host.Write(block); err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
	}
	f.call(f.admin, "POST", "/api/remote/sessions/"+sid+"/terminate", map[string]any{"reason": "End of test"}, 200)
	waitFor(t, func() bool {
		var state string
		_ = db.QueryRow(ctx, `SELECT state FROM remote_recordings WHERE id::text=$1`, recID).Scan(&state)
		return state == "complete"
	})
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "verified" || in["audited"] != true {
		t.Fatalf("ended recording %+v", in)
	}
	var chunks int
	_ = db.QueryRow(ctx, `SELECT chunks FROM remote_recordings WHERE id::text=$1`, recID).Scan(&chunks)
	if chunks < 2 {
		t.Fatalf("%d chunks", chunks)
	}
	read := func() (*http.Response, []byte, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/remote/recordings/"+recID+"/export", nil)
		res, err := f.admin.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		return res, body, err
	}
	res, body, err := read()
	if err != nil || res.StatusCode != 200 || res.Trailer.Get("X-WMI-Recording-Status") != "verified" || res.Trailer.Get("X-WMI-Recording-Chunks") == "" {
		t.Fatalf("export %v %v trailers %v", err, res, res.Trailer)
	}
	if !bytes.Contains(body, []byte("status=200")) {
		t.Fatal("export lost the output")
	}
	exec(`UPDATE remote_recording_chunks SET data=set_byte(data,20,get_byte(data,20)#1) WHERE recording_id::text=$1 AND seq=$2`, recID, chunks-1)
	if res, _, err = read(); err == nil && res.StatusCode == 200 && res.Trailer.Get("X-WMI-Recording-Status") != "" {
		t.Fatal("a recording broken part way streamed as whole")
	}
	exec(`UPDATE remote_recording_chunks SET data=set_byte(data,20,get_byte(data,20)#1) WHERE recording_id::text=$1 AND seq=$2`, recID, chunks-1)
	f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/cast?part=0", nil, 200)
	f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/cast?part=3", nil, 400)

	// Item 4: the session's record must agree with the sealed data and
	// the audit trail.
	exec(`UPDATE remote_sessions SET target='other.example.com' WHERE id::text=$1`, sid)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "mismatch" {
		t.Fatalf("changed target %+v", in)
	}
	f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/cast", nil, 409)
	exec(`UPDATE remote_sessions SET target='edge-03' WHERE id::text=$1`, sid)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "verified" {
		t.Fatalf("restored target %+v", in)
	}
	var startUser string
	_ = db.QueryRow(ctx, `SELECT details->>'user' FROM audit WHERE action='remote.session.start' AND resource=$1`, "remote-session:"+sid).Scan(&startUser)
	exec(`UPDATE audit SET details=jsonb_set(details,'{user}','"someone-else"') WHERE action='remote.session.start' AND resource=$1`, "remote-session:"+sid)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "mismatch" {
		t.Fatalf("start entry for another person %+v", in)
	}
	// A recording left open by a stopped Core is not verified.
	exec(`UPDATE audit SET details=jsonb_set(details,'{user}',to_jsonb($2::text)) WHERE action='remote.session.start' AND resource=$1`, "remote-session:"+sid, startUser)
	exec(`UPDATE remote_recordings SET state='recording',updated_at=now()-interval '2 hours' WHERE id::text=$1`, recID)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["status"] != "unverified" || !strings.Contains(in["problem"].(string), "No Core") {
		t.Fatalf("stale open recording %+v", in)
	}
	exec(`UPDATE remote_recordings SET state='complete' WHERE id::text=$1`, recID)

	// Item 10: a removed recording cannot be held.
	f.call(f.admin, "DELETE", "/api/remote/recordings/"+recID, nil, 200)
	f.call(f.admin, "PUT", "/api/remote/recordings/"+recID+"/hold", map[string]any{"hold": true, "reason": "Case 9"}, 404)

	// Item 11: switching to Required reaches open sessions. An unrecorded
	// one starts recording and says so...
	settings["mode"], settings["allTerminals"] = "off", true
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	f.decode(f.call(f.admin, "POST", "/api/terminals", map[string]any{"environmentId": agentEnv, "target": "server"}, 201), &term)
	host = <-hosts
	go func(c io.Reader) { _, _ = io.Copy(io.Discard, c) }(host)
	settings["mode"] = "required"
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	var recorded string
	waitFor(t, func() bool {
		_ = db.QueryRow(ctx, `SELECT COALESCE(recording_id::text,'') FROM remote_sessions WHERE terminal_id=$1`, term["id"]).Scan(&recorded)
		return recorded != ""
	})
	var info map[string]any
	f.decode(f.call(f.admin, "GET", "/api/terminals/"+term["id"].(string), nil, 200), &info)
	if info["recorded"] != true {
		t.Fatalf("terminal not marked recorded: %+v", info)
	}
	// ...and one that cannot be recorded ends.
	settings["mode"] = "off"
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	f.decode(f.call(f.admin, "POST", "/api/terminals", map[string]any{"environmentId": agentEnv, "target": "server"}, 201), &term)
	host = <-hosts
	go func(c io.Reader) { _, _ = io.Copy(io.Discard, c) }(host)
	exec(`INSERT INTO remote_sessions(id,terminal_id,tenant_id,ended_at) VALUES('00000000-0000-4000-8000-0000000000e1','z',1,now())`)
	exec(`INSERT INTO remote_recordings(session_id,state,bytes,ended_at,tenant_id) VALUES('00000000-0000-4000-8000-0000000000e1','complete',$1,now(),1)`, int64(6)<<30)
	settings["mode"] = "required"
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	waitFor(t, func() bool { return !f.app.Terminals.Running(term["id"].(string)) })
	exec(`DELETE FROM remote_sessions WHERE id='00000000-0000-4000-8000-0000000000e1'`)

	// Item 5: ways in that cannot be recorded are refused while every
	// session on the Server must be recorded.
	for _, c := range []struct {
		path string
		body map[string]any
	}{
		{"/api/environments/" + agentEnv + "/containers/0123456789ab/exec", map[string]any{"command": "ls"}},
		{"/api/plugins/example/consoles/shell/tickets", map[string]any{}},
	} {
		if b := f.call(f.admin, "POST", c.path, c.body, 403); !bytes.Contains(b, []byte("must be recorded")) {
			t.Fatalf("%s: %s", c.path, b)
		}
	}
	settings["mode"] = "off"
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	req, _ := http.NewRequestWithContext(ctx, "POST", f.srv.URL+"/api/plugins/example/consoles/shell/tickets", strings.NewReader(`{}`))
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	if res, err := f.admin.Do(req); err == nil {
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if bytes.Contains(b, []byte("must be recorded")) {
			t.Fatal("refused while recording is off")
		}
	}

	// Replicas: a session another Core runs is listed as open but cannot
	// be watched or ended here, and it closes once that Core is gone.
	exec(`INSERT INTO core_replicas(id,url,role,version,started_at,seen_at) VALUES('core-b','https://core-b.example.com','standby','test',now(),now())`)
	exec(`INSERT INTO remote_sessions(id,terminal_id,name,connection_id,started_at,replica,tenant_id) VALUES('00000000-0000-4000-8000-0000000000e2','t-b','Elsewhere Session','server:'||$1::text,now()-interval '5 minutes','core-b',1)`, agentEnv)
	f.decode(f.call(f.admin, "GET", "/api/remote/sessions?state=live", nil, 200), &sessions)
	var other map[string]any
	for _, s := range sessions {
		if s["name"] == "Elsewhere Session" {
			other = s
		}
	}
	if other == nil || other["live"] != true || other["elsewhere"] != true || other["canWatch"] != false || other["canTerminate"] != false || other["replica"] != "core-b" {
		t.Fatalf("session on another Core %+v", other)
	}
	if b := f.call(f.admin, "POST", "/api/remote/sessions/00000000-0000-4000-8000-0000000000e2/terminate", map[string]any{"reason": "x"}, 409); !bytes.Contains(b, []byte("core-b")) {
		t.Fatalf("terminate elsewhere: %s", b)
	}
	f.app.Remote.Sweep(ctx)
	var ended *time.Time
	_ = db.QueryRow(ctx, `SELECT ended_at FROM remote_sessions WHERE id='00000000-0000-4000-8000-0000000000e2'`).Scan(&ended)
	if ended != nil {
		t.Fatal("a session of a running Core was closed")
	}
	exec(`DELETE FROM core_replicas WHERE id='core-b'`)
	f.app.Remote.Sweep(ctx)
	_ = db.QueryRow(ctx, `SELECT ended_at FROM remote_sessions WHERE id='00000000-0000-4000-8000-0000000000e2'`).Scan(&ended)
	if ended == nil {
		t.Fatal("a session of a stopped Core stays open")
	}
}
