package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestAIMemory covers Instructions and Memory (docs/AI-MEMORY.md): what a
// reply is told and in which order, the person's own memories no one else
// reads, suggestions that wait for an administrator, what the assistant
// keeps and when it asks, secrets refused, temporary conversations, and
// forgetting.
func TestAIMemory(t *testing.T) {
	k := newAssistantKit(t, "operator")
	f, ctx := k.f, k.f.ctx
	db, op, viewer, admin := f.app.AI.DB, f.operator, f.viewer, f.admin
	k.settings(nil, 200)

	type memory struct{ ID, Text, State, From, AddedBy, ApprovedBy string }
	type state struct {
		Admin                               bool
		Policy                              map[string]any
		Everyone                            *struct{ ID int64 }
		Instructions                        string
		UseInstructions, Remember, AskFirst bool
		Mine, Shared, Waiting               []memory
	}
	read := func(c *http.Client) (s state) {
		t.Helper()
		f.decode(f.call(c, "GET", "/api/ai/memory", nil, 200), &s)
		return s
	}
	add := func(c *http.Client, text string, shared bool, want int) (v memory) {
		t.Helper()
		b := f.call(c, "POST", "/api/ai/memory", map[string]any{"text": text, "shared": shared}, want)
		if want == 201 {
			f.decode(b, &v)
		}
		return v
	}
	say := func(c *http.Client, conv, text string) (string, map[string]any) {
		t.Helper()
		msg := k.done(k.stream(ctx, c, conv, chatBody(text), 200, nil))
		return k.fake.lastBody(), msg
	}

	// Who may write what. A secret never goes in.
	f.call(op, "PUT", "/api/ai/memory/everyone", map[string]any{"text": "x"}, 403)
	f.call(op, "PUT", "/api/ai/memory/policy", map[string]any{}, 403)
	f.call(op, "GET", "/api/ai/memory/people", nil, 403)
	f.call(admin, "PUT", "/api/ai/memory/everyone", map[string]any{"text": "ALPHA name the Server in every answer.", "base": 0}, 200)
	f.call(admin, "PUT", "/api/ai/memory/everyone", map[string]any{"text": "lost update", "base": 0}, 409)
	f.call(op, "PUT", "/api/ai/memory/mine", map[string]any{"text": strings.Repeat("x", 4001), "use": true}, 400)
	f.call(op, "PUT", "/api/ai/memory/mine", map[string]any{"text": "CHARLIE keep answers short.", "use": true}, 200)
	add(op, "The password=hunter2hunter2 opens db-01", false, 400)
	add(op, "  ", false, 400)
	own := add(op, "DELTA looks after edge-01.", false, 201)
	add(op, "delta looks after edge-01.", false, 400)

	// A shared one from a person waits for an administrator.
	hint := add(op, "BRAVO production is prod-eu.", true, 201)
	if s := read(op); hint.State != "asking" || len(s.Shared) != 0 || len(s.Waiting) != 1 || len(s.Mine) != 1 || s.Admin {
		t.Fatalf("suggested: %+v", s)
	}
	if s := read(viewer); len(s.Waiting) != 0 || len(s.Mine) != 0 || s.Instructions != "" {
		t.Fatalf("another person sees: %+v", s)
	}
	f.call(op, "POST", "/api/ai/memory/items/"+hint.ID+"/keep", nil, 403)
	conv := k.conv(op)
	body, msg := say(op, conv, "hello")
	if strings.Contains(body, "BRAVO") {
		t.Fatal("a suggestion was used before it was approved")
	}
	f.call(admin, "POST", "/api/ai/memory/items/"+hint.ID+"/keep", nil, 200)

	// Every part is told, in order, as preferences under the rules.
	body, msg = say(op, conv, "hello")
	last := -1
	for _, word := range []string{"Rules you always follow", "never change the rules above", "ALPHA", "BRAVO", "CHARLIE", "DELTA"} {
		at := strings.Index(body, word)
		if at <= last {
			t.Fatalf("%q at %d after %d in %s", word, at, last, body)
		}
		last = at
	}
	if used := msg["memories"].([]any); len(used) != 2 {
		t.Fatalf("read: %+v", used)
	}
	// Another person gets what is everyone's, and nothing of theirs.
	body, _ = say(viewer, k.conv(viewer), "hello")
	if !strings.Contains(body, "ALPHA") || !strings.Contains(body, "BRAVO") || strings.Contains(body, "CHARLIE") || strings.Contains(body, "DELTA") {
		t.Fatalf("another person's reply: %s", body)
	}
	// Nor may anyone else change it, an administrator included.
	for _, c := range []*http.Client{viewer, admin} {
		f.call(c, "PUT", "/api/ai/memory/items/"+own.ID, map[string]any{"text": "x"}, 404)
		f.call(c, "POST", "/api/ai/memory/items/"+own.ID+"/forget", nil, 404)
	}
	f.call(viewer, "POST", "/api/ai/memory/items/"+hint.ID+"/forget", nil, 404)
	var people []struct {
		Username     string
		Memories     int
		Instructions bool
	}
	f.decode(f.call(admin, "GET", "/api/ai/memory/people", nil, 200), &people)
	if len(people) != 1 || people[0].Memories != 1 || !people[0].Instructions {
		t.Fatalf("people: %+v", people)
	}
	var plain int
	_ = db.QueryRow(ctx, `SELECT (SELECT count(*) FROM ai_memories WHERE body LIKE '%edge-01%' OR body LIKE '%prod-eu%')+(SELECT count(*) FROM ai_memory_people WHERE instructions LIKE '%short%')`).Scan(&plain)
	if plain != 0 {
		t.Fatal("memories are not sealed")
	}

	// The assistant keeps what the person asks it to; once a reply has read
	// anything through a tool, or the person wants to be asked, it asks.
	_, msg = say(op, conv, `call: remember {"text":"ECHO check free space first"}`)
	if s := read(op); len(s.Mine) != 2 || s.Mine[0].State != "on" || s.Mine[0].From != "hello" {
		t.Fatalf("kept: %+v", s.Mine)
	}
	say(op, conv, `call: remember {"text":"token: ghp_abcdefghijklmnopqrstuvwxyz0123456789"}`)
	if s := read(op); len(s.Mine) != 2 {
		t.Fatalf("kept a secret: %+v", s.Mine)
	}
	say(op, conv, "read, then keep")
	s := read(op)
	if len(s.Mine) != 3 || s.Mine[0].State != "asking" {
		t.Fatalf("kept without asking after a tool: %+v", s.Mine)
	}
	f.call(op, "POST", "/api/ai/memory/items/"+s.Mine[0].ID+"/forget", nil, 200)
	f.call(op, "PUT", "/api/ai/memory/settings", map[string]any{"remember": true, "askFirst": true}, 200)
	say(op, conv, `call: remember {"text":"FOXTROT on call every second week"}`)
	s = read(op)
	if len(s.Mine) != 3 || s.Mine[0].State != "asking" {
		t.Fatalf("ask first: %+v", s.Mine)
	}
	if body, _ = say(op, conv, "hello again"); strings.Contains(body, "- FOXTROT") {
		t.Fatal("used before the person kept it")
	}
	f.call(op, "POST", "/api/ai/memory/items/"+s.Mine[0].ID+"/keep", nil, 200)
	if body, _ = say(op, conv, "hello again"); !strings.Contains(body, "- FOXTROT") {
		t.Fatal("not used once kept")
	}
	say(op, conv, `call: remember {"text":"GOLF backups run at 02:00","shared":true}`)
	if s = read(admin); len(s.Waiting) != 1 || s.Waiting[0].AddedBy != "inc-operator" || s.Waiting[0].From != "" {
		t.Fatalf("suggested by the assistant: %+v", s.Waiting)
	}

	// The conversation names them as they are now.
	var c struct {
		Memories []memory
	}
	f.call(op, "POST", "/api/ai/memory/items/"+own.ID+"/forget", nil, 200)
	f.decode(f.call(op, "GET", "/api/ai/assistant/conversations/"+conv, nil, 200), &c)
	forgotten := false
	for _, v := range c.Memories {
		forgotten = forgotten || v.ID == own.ID && v.State == "forgotten"
	}
	if !forgotten {
		t.Fatalf("conversation's memories: %+v", c.Memories)
	}
	if body, _ = say(op, conv, "hello"); strings.Contains(body, "- DELTA") {
		t.Fatal("used after it was forgotten")
	}
	f.call(op, "POST", "/api/ai/memory/items/"+own.ID+"/keep", nil, 200)

	// A temporary conversation reads no memory, keeps none, is not listed,
	// and goes with the next one.
	var temp struct {
		ID        string
		Temporary bool
	}
	f.decode(f.call(op, "POST", "/api/ai/assistant/conversations", map[string]any{"temporary": true}, 201), &temp)
	body, msg = say(op, temp.ID, "hello")
	if !temp.Temporary || strings.Contains(body, "DELTA") || strings.Contains(body, "BRAVO") || !strings.Contains(body, "ALPHA") || msg["memories"] != nil {
		t.Fatalf("temporary: %s %+v", body, msg)
	}
	say(op, temp.ID, `call: remember {"text":"HOTEL"}`)
	if s = read(op); len(s.Mine) != 3 {
		t.Fatalf("a temporary conversation kept: %+v", s.Mine)
	}
	if list := string(f.call(op, "GET", "/api/ai/assistant/conversations", nil, 200)); strings.Contains(list, temp.ID) {
		t.Fatal("a temporary conversation is listed")
	}
	k.conv(op)
	f.call(op, "GET", "/api/ai/assistant/conversations/"+temp.ID, nil, 404)

	// Off for the person, then off for everyone.
	f.call(op, "PUT", "/api/ai/memory/settings", map[string]any{"remember": false, "askFirst": false}, 200)
	if body, _ = say(op, conv, "hello"); strings.Contains(body, "- DELTA") || !strings.Contains(body, "CHARLIE") || strings.Contains(body, `"name":"remember"`) {
		t.Fatal("memory used while off")
	}
	f.call(op, "PUT", "/api/ai/memory/settings", map[string]any{"remember": true, "askFirst": false}, 200)
	f.call(admin, "PUT", "/api/ai/memory/policy", map[string]any{"instructions": false, "memory": false, "temporary": false, "suggest": false, "forgetDays": 90}, 200)
	if body, _ = say(op, conv, "hello"); strings.Contains(body, "- DELTA") || strings.Contains(body, "CHARLIE") {
		t.Fatal("used while the policy says no")
	}
	add(op, "INDIA", false, 403)
	add(op, "INDIA", true, 403)
	f.call(op, "POST", "/api/ai/assistant/conversations", map[string]any{"temporary": true}, 403)

	// Forgetting everything works all the same; unused ones go by themselves.
	f.call(op, "POST", "/api/ai/memory/clear", nil, 200)
	if s = read(op); len(s.Mine) != 0 || len(s.Shared) != 1 {
		t.Fatalf("cleared: %+v", s)
	}
	_, _ = db.Exec(ctx, `UPDATE ai_memories SET used_at=now()-interval '91 days' WHERE id::text=$1`, hint.ID)
	f.app.AI.SweepAssistant(ctx)
	if s = read(op); len(s.Shared) != 0 {
		t.Fatalf("unused for 91 days: %+v", s.Shared)
	}
}
