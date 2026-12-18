package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/terminal"
)

// TestRemoteRecording covers Remote Access RA2 against the full server,
// attacks first: a recording is sealed and masks secrets; whether it
// exists is told only to people with Watch access or a share; every
// replay and export is audited; a changed, removed or added chunk is
// detected; legal hold blocks removal; a session that must be recorded is
// refused, or ends, when it cannot be; people outside administrators
// cannot change the rules; replay output is served inert; another
// tenant's recordings never show.
func TestRemoteRecording(t *testing.T) {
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
	const agentEnv = "7d4f3a3e-6a7b-4c51-9d0e-1f2a3b4c5d6f"
	if _, err := db.Exec(ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES($1::uuid,'edge-02','agent://'||$1::text,'{}')`, agentEnv); err != nil {
		t.Fatal(err)
	}
	launch := map[string]any{"connectionId": "server:" + agentEnv, "environmentId": agentEnv, "target": "server"}
	settings := map[string]any{"mode": "on", "allTerminals": false, "recordInput": false, "retentionDays": 30, "maxSizeMb": 16, "maxHours": 4, "storageGb": 5}

	// Only administrators, by their own role, set the rules.
	f.call(f.viewer, "PUT", "/api/remote/recording-settings", settings, 403)
	f.call(f.viewer, "GET", "/api/remote/recording-settings", nil, 403)
	f.call(f.admin, "PUT", "/api/remote/recording-settings", map[string]any{"mode": "always", "retentionDays": 30, "maxSizeMb": 16, "maxHours": 4, "storageGb": 5}, 400)
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)

	term := map[string]any{}
	f.decode(f.call(f.admin, "POST", "/api/terminals", launch, 201), &term)
	if term["recorded"] != true {
		t.Fatalf("not marked recorded: %+v", term)
	}
	host := <-hosts
	token := "ghp_" + strings.Repeat("Z9y8X7w6V5", 3) + "u4T3s2"
	for _, s := range []string{"$ whoami\r\nroot\r\n", "export GH=" + token[:12], token[12:] + "\r\n", "<script>alert(1)</script>\r\n"} {
		if _, err := host.Write([]byte(s)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	var sessions []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/sessions?state=live", nil, 200), &sessions)
	if len(sessions) != 1 || sessions[0]["recorded"] != true || sessions[0]["live"] != true || sessions[0]["canTerminate"] != true {
		t.Fatalf("live sessions %+v", sessions)
	}
	sid := sessions[0]["id"].(string)
	recID, _ := sessions[0]["recordingId"].(string)
	// The viewer is in no session and may watch none: nothing shows.
	f.decode(f.call(f.viewer, "GET", "/api/remote/sessions", nil, 200), &sessions)
	if len(sessions) != 0 {
		t.Fatalf("viewer sees sessions %+v", sessions)
	}
	f.call(f.viewer, "POST", "/api/remote/sessions/"+sid+"/terminate", map[string]any{"reason": "x"}, 403)
	f.call(f.admin, "POST", "/api/remote/sessions/"+sid+"/terminate", map[string]any{"reason": "End of test"}, 200)
	waitFor(t, func() bool {
		var state string
		_ = db.QueryRow(ctx, `SELECT state FROM remote_recordings WHERE id::text=$1`, recID).Scan(&state)
		return state == "complete"
	})
	var reason string
	if err := db.QueryRow(ctx, `SELECT end_reason FROM remote_sessions WHERE id::text=$1`, sid).Scan(&reason); err != nil || !strings.Contains(reason, "End of test") {
		t.Fatalf("end reason %q %v", reason, err)
	}

	// Sealed at rest: no stored byte is the output or the token.
	rows, err := db.Query(ctx, `SELECT data FROM remote_recording_chunks WHERE recording_id::text=$1`, recID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var data []byte
		_ = rows.Scan(&data)
		if bytes.Contains(data, []byte("whoami")) || bytes.Contains(data, []byte(token[:12])) {
			t.Fatal("a chunk is stored in the clear")
		}
		n++
	}
	rows.Close()
	if n == 0 {
		t.Fatal("no chunks stored")
	}

	// Existence is told only to people who may watch: the viewer gets the
	// same answer as for a recording that does not exist.
	missing := f.call(f.viewer, "GET", "/api/remote/recordings/00000000-0000-4000-8000-000000000999", nil, 404)
	for _, p := range []string{"", "/cast", "/export", "/verify"} {
		if got := f.call(f.viewer, "GET", "/api/remote/recordings/"+recID+p, nil, 404); p == "" && errorOf(got) != errorOf(missing) {
			t.Fatalf("a hidden recording answers differently: %s vs %s", got, missing)
		}
	}
	var list []map[string]any
	f.decode(f.call(f.viewer, "GET", "/api/remote/recordings", nil, 200), &list)
	if len(list) != 0 {
		t.Fatalf("viewer lists %+v", list)
	}
	// Connect access does not give Watch access.
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": "servers", "principal": "user:" + f.ids["inc-viewer"]}, 201)
	f.call(f.viewer, "GET", "/api/remote/recordings/"+recID, nil, 404)
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": "servers", "principal": "user:" + f.ids["inc-viewer"], "right": "watch"}, 201)
	f.call(f.admin, "POST", "/api/remote/access", map[string]any{"scope": "folder", "scopeId": "servers", "principal": "user:" + f.ids["inc-viewer"], "right": "own"}, 400)
	f.decode(f.call(f.viewer, "GET", "/api/remote/recordings", nil, 200), &list)
	if len(list) != 1 || list[0]["manage"] != false {
		t.Fatalf("watcher lists %+v", list)
	}

	// Replay: masked, inert, audited.
	req, _ := http.NewRequestWithContext(ctx, "GET", f.srv.URL+"/api/remote/recordings/"+recID+"/cast", nil)
	res, err := f.viewer.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	cast := new(bytes.Buffer)
	_, _ = cast.ReadFrom(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "application/x-asciicast" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("cast %d %v", res.StatusCode, res.Header)
	}
	body := cast.String()
	if !strings.Contains(body, "whoami") || strings.Contains(body, token) || strings.Contains(body, token[4:16]) || strings.Contains(body, "<script>") {
		t.Fatalf("cast body %s", body)
	}
	f.call(f.viewer, "GET", "/api/remote/recordings/"+recID+"/export", nil, 200)
	var views, exports int
	_ = db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action='remote.recording.view'),count(*) FILTER (WHERE action='remote.recording.export') FROM audit WHERE resource=$1`, "remote-recording:"+recID).Scan(&views, &exports)
	if views != 1 || exports != 1 {
		t.Fatalf("audit: %d views, %d exports", views, exports)
	}
	for _, a := range []string{"remote.session.start", "remote.session.end", "remote.session.terminate"} {
		var c int
		_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action=$1 AND resource=$2`, a, "remote-session:"+sid).Scan(&c)
		if c != 1 {
			t.Fatalf("%s audited %d times", a, c)
		}
	}

	// Integrity: intact and matching the audit trail; then each kind of
	// tampering is caught and the recording is no longer served.
	var in map[string]any
	f.decode(f.call(f.viewer, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["ok"] != true || in["audited"] != true {
		t.Fatalf("intact recording %+v", in)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE remote_recording_chunks SET data=set_byte(data,20,get_byte(data,20)#1) WHERE recording_id::text=$1 AND seq=0`, recID)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["ok"] != false || in["brokenAt"] != float64(0) {
		t.Fatalf("changed chunk %+v", in)
	}
	f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/cast", nil, 409)
	exec(`UPDATE remote_recording_chunks SET data=set_byte(data,20,get_byte(data,20)#1) WHERE recording_id::text=$1 AND seq=0`, recID)
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["ok"] != true {
		t.Fatalf("restored chunk %+v", in)
	}
	// Removing the last chunk and rewriting the head to match still
	// disagrees with the audit trail.
	var chunks int
	_ = db.QueryRow(ctx, `SELECT chunks FROM remote_recordings WHERE id::text=$1`, recID).Scan(&chunks)
	if chunks > 1 {
		exec(`DELETE FROM remote_recording_chunks WHERE recording_id::text=$1 AND seq=$2`, recID, chunks-1)
		exec(`UPDATE remote_recordings SET chunks=$2,chain_head=(SELECT mac FROM remote_recording_chunks WHERE recording_id::text=$1 AND seq=$2-1) WHERE id::text=$1`, recID, chunks-1)
	} else {
		exec(`UPDATE audit SET details=jsonb_set(details,'{chainHead}','"00"') WHERE action='remote.session.end' AND resource=$1`, "remote-session:"+sid)
	}
	f.decode(f.call(f.admin, "GET", "/api/remote/recordings/"+recID+"/verify", nil, 200), &in)
	if in["ok"] != false || !strings.Contains(in["problem"].(string), "audit") {
		t.Fatalf("truncated recording %+v", in)
	}

	// Legal hold blocks removal; only administrators hold, share or remove.
	f.call(f.viewer, "PUT", "/api/remote/recordings/"+recID+"/hold", map[string]any{"hold": true, "reason": "Case 7"}, 403)
	f.call(f.admin, "PUT", "/api/remote/recordings/"+recID+"/hold", map[string]any{"hold": true}, 400)
	f.call(f.admin, "PUT", "/api/remote/recordings/"+recID+"/hold", map[string]any{"hold": true, "reason": "Case 7"}, 200)
	f.call(f.admin, "DELETE", "/api/remote/recordings/"+recID, nil, 409)
	f.call(f.viewer, "DELETE", "/api/remote/recordings/"+recID, nil, 403)

	// A share lets someone without Watch access watch, until it ends.
	var access []map[string]any
	f.decode(f.call(f.admin, "GET", "/api/remote/access", nil, 200), &access)
	for _, a := range access {
		if a["right"] == "watch" {
			f.call(f.admin, "DELETE", "/api/remote/access/"+a["id"].(string), nil, 200)
		}
	}
	f.call(f.viewer, "GET", "/api/remote/recordings/"+recID, nil, 404)
	f.call(f.admin, "POST", "/api/remote/recordings/"+recID+"/shares", map[string]any{"userId": f.ids["inc-viewer"], "hours": 500}, 400)
	f.call(f.admin, "POST", "/api/remote/recordings/"+recID+"/shares", map[string]any{"userId": f.ids["inc-viewer"], "hours": 2}, 201)
	f.call(f.viewer, "GET", "/api/remote/recordings/"+recID, nil, 200)
	exec(`UPDATE remote_recording_shares SET expires_at=now()-interval '1 minute'`)
	f.call(f.viewer, "GET", "/api/remote/recordings/"+recID, nil, 404)

	f.call(f.admin, "PUT", "/api/remote/recordings/"+recID+"/hold", map[string]any{"hold": false}, 200)
	f.call(f.admin, "DELETE", "/api/remote/recordings/"+recID, nil, 200)
	var deleted int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='remote.recording.delete' AND resource=$1`, "remote-recording:"+recID).Scan(&deleted)
	if deleted != 1 {
		t.Fatalf("removal audited %d times", deleted)
	}

	// Required: a session that cannot be recorded is refused...
	settings["mode"] = "required"
	settings["storageGb"] = 1
	f.call(f.admin, "PUT", "/api/remote/recording-settings", settings, 200)
	exec(`INSERT INTO remote_sessions(id,terminal_id,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f1','x',1)`)
	exec(`INSERT INTO remote_recordings(session_id,state,bytes,ended_at,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f1','complete',2147483648,now(),1)`)
	if body := f.call(f.admin, "POST", "/api/terminals", launch, 503); !bytes.Contains(body, []byte("must be recorded")) {
		t.Fatalf("refusal %s", body)
	}
	exec(`DELETE FROM remote_sessions WHERE id='00000000-0000-4000-8000-0000000000f1'`)
	// ...and one whose recording stops ends.
	f.decode(f.call(f.admin, "POST", "/api/terminals", launch, 201), &term)
	host = <-hosts
	exec(`UPDATE remote_recordings SET state='complete' WHERE state='recording'`)
	go func() { _, _ = host.Write([]byte("more output\r\n")) }()
	waitFor(t, func() bool { return !f.app.Terminals.Running(term["id"].(string)) })
	// The terminal leaves the list at once; its session row is ended after
	// the recording's last output is stored, by the session's own reader.
	// Wait for that row (End allows the recording 45 s to finish), then
	// read the reason it was given.
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(100 * time.Millisecond) {
		var ended bool
		_ = db.QueryRow(ctx, `SELECT ended_at IS NOT NULL FROM remote_sessions WHERE terminal_id=$1`, term["id"]).Scan(&ended)
		if ended {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the session that lost its required recording was never recorded as ended")
		}
	}
	_ = db.QueryRow(ctx, `SELECT end_reason FROM remote_sessions WHERE terminal_id=$1`, term["id"]).Scan(&reason)
	if !strings.Contains(reason, "recording stopped") {
		t.Fatalf("required recording failed, session reason %q", reason)
	}

	// Another tenant's recordings never show.
	if _, err := db.Exec(ctx, `INSERT INTO tenants(id,slug,name) VALUES(2,'other-rec','Other') ON CONFLICT DO NOTHING`); err != nil {
		t.Logf("tenant row: %v", err)
	}
	exec(`INSERT INTO remote_sessions(id,terminal_id,name,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f2','y','Other Tenant Session',2)`)
	exec(`INSERT INTO remote_recordings(id,session_id,state,tenant_id) VALUES('00000000-0000-4000-8000-0000000000f3','00000000-0000-4000-8000-0000000000f2','complete',2)`)
	if b := f.call(f.admin, "GET", "/api/remote/recordings", nil, 200); bytes.Contains(b, []byte("Other Tenant")) {
		t.Fatalf("another tenant's recording shows: %s", b)
	}
	if b := f.call(f.admin, "GET", "/api/remote/sessions", nil, 200); bytes.Contains(b, []byte("Other Tenant")) {
		t.Fatalf("another tenant's session shows: %s", b)
	}
	f.call(f.admin, "GET", "/api/remote/recordings/00000000-0000-4000-8000-0000000000f3", nil, 404)

	// Retention removes ended recordings past it, never held ones.
	exec(`UPDATE remote_recordings SET ended_at=now()-interval '400 days' WHERE tenant_id=1`)
	f.app.Remote.Sweep(ctx)
	var left int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM remote_recordings WHERE tenant_id=1`).Scan(&left)
	if left != 0 {
		t.Fatalf("%d recordings past retention remain", left)
	}
}

// errorOf is a refusal's message, without its request ID.
func errorOf(b []byte) string {
	var e struct{ Error string }
	_ = json.Unmarshal(b, &e)
	return e.Error
}
