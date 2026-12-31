package chatops

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The assistant answers as the linked person, in the channels that allow it,
// and a question soon after goes on in the same conversation.
func TestAsk(t *testing.T) {
	for _, name := range []string{"discord", "slack", "telegram"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			admin := r.user("ann", "admin")
			in := r.input(name)
			in.Channels[0].Commands = []string{"status"}
			c := r.connect(admin, in)
			r.link(c, admin)
			type asked struct{ who, conversation, question string }
			var got []asked
			r.m.Ask = func(ctx context.Context, u platform.User, conversation, question string) (Asked, error) {
				if tenant.Of(ctx) != tenant.Platform {
					t.Error("not in the platform")
				}
				got = append(got, asked{u.Username, conversation, question})
				if question == "no" {
					return Asked{}, Refusal(403, "This needs the Use AI right.")
				}
				return Asked{Text: "## Cause\n**web-01** is full. See [Alerts](#Alerts) or [this](https://evil.example/x).\n\n@everyone look", By: "Ollama tiny (local)", Conversation: "conv-1"}, nil
			}
			has(t, r.say(c, "ask why did web-01 alert"), "does not allow ask")
			if len(got) != 0 {
				t.Fatal("asked where the channel does not allow it")
			}
			in.Channels[0].Commands, in.Version = []string{"ask"}, c.Version
			r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 200)
			heard := r.say(c, "ask why did web-01 alert")
			has(t, heard, "Cause", "web-01 is full. See Alerts or this.", "Written by Ollama tiny (local). It can be wrong.", "Open Conversation")
			lacks(t, heard, "evil.example", "@everyone")
			r.now = r.now.Add(10 * time.Minute)
			r.say(c, "ask and web-02")
			r.now = r.now.Add(31 * time.Minute)
			r.say(c, "ask something else")
			if len(got) != 3 || got[0] != (asked{"ann", "", "why did web-01 alert"}) || got[1].conversation != "conv-1" || got[2].conversation != "" {
				t.Fatal("asked:", got)
			}
			has(t, r.say(c, "ask no"), "This needs the Use AI right.")
			has(t, r.say(c, "ask"), "Use ask")
			// The question itself is not kept in the list of commands.
			if n := r.count(`SELECT count(*) FROM chatops_activity WHERE command LIKE '%web-01%'`); n != 0 {
				t.Fatal("the question was recorded")
			}
		})
	}
}

// A Discord role narrows a command on Discord; it gives nobody anything.
func TestDiscordRoles(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	in := r.input("discord")
	in.Channels[0].Commands = []string{"status", "alerts"}
	c := r.connect(admin, in)
	r.link(c, admin)
	const ops, other = "888888888888888881", "888888888888888882"
	d := emptyConfig()
	x := deploy(c.Channels[0].ID)
	x.Roles, x.Confirm = []string{ops}, "app"
	d.Commands = []OwnCommand{x}
	d.BuiltIn = map[string]Rules{"status": {Roles: []string{ops}}}
	r.publish(admin, d)
	slash := func(name string, options ...map[string]any) string {
		r.chat.take()
		r.interact(c, 2, map[string]any{"name": name, "type": 1, "options": options})
		return r.heard()
	}
	status := func() string { return slash("wmi", map[string]any{"name": "status", "type": 1}) }
	site := map[string]any{"name": "site", "type": 3, "value": "example.com"}
	for _, roles := range [][]string{nil, {other}} {
		r.roles = roles
		has(t, status(), "certain Discord role")
		has(t, slash("deploy", site), "certain Discord role")
		has(t, slash("wmi", map[string]any{"name": "alerts", "type": 1}), "Alerts")
	}
	r.roles = []string{other, ops}
	has(t, status(), "Status")
	has(t, slash("deploy", site), "Confirm First")
	// It was checked when it was sent; the app does not know Discord's roles.
	has(t, r.confirm(admin), "Started")

	d.BuiltIn["status"] = Rules{Roles: []string{"ops"}}
	has(t, string(r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{r.panel(admin).Version, d}, 400)), "Discord roles")

	// The roles there are to choose from.
	guild := "777777777777777777"
	r.chat.answers = map[string]any{"/channels/" + room: map[string]any{"id": room, "guild_id": guild}, "/guilds/" + guild: map[string]any{"name": "Example", "roles": []map[string]any{
		{"id": guild, "name": "@everyone"}, {"id": ops, "name": "Operators"}, {"id": other, "name": "Some Bot", "managed": true}}}}
	var list RoleList
	if err := json.Unmarshal(r.web(admin, "", "GET", "/api/chatops/roles", nil, 200), &list); err != nil || len(list.Roles) != 1 || list.Roles[0] != (Role{ops, "Operators", "Example", c.Name}) {
		t.Fatal("roles:", list, err)
	}
	r.web(r.user("vic", "viewer"), "", "GET", "/api/chatops/roles", nil, 403)
}

// An incident gets a room, the room is told what happens, and commands in it
// are about that incident.
func TestIncidentRooms(t *testing.T) {
	r := newRig(t)
	r.world()
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("discord"))
	r.link(c, admin)
	in := PostingInput{PostingSpec: PostingSpec{Kind: "room", Name: "Incident Rooms", Channel: c.Channels[0].ID, Enabled: true, Severity: 2, Parts: []string{"status", "notes", "alerts"}, Summary: true, Close: true}}
	bad := in
	bad.Severity = 5
	r.savedPost(admin, "POST", "/api/chatops/posts", bad, 400)
	p := r.savedPost(admin, "POST", "/api/chatops/posts", in, 201)
	const id = "7d1c3c1e-2f0a-4b57-9d6e-0a1b2c3d4e5f"
	one := map[string]any{"id": id, "number": 42, "title": "Shop is down", "summary": "It does not answer.", "severity": 1, "state": "triggered", "triggeredAt": r.now.Add(time.Second)}
	old := map[string]any{"id": platform.ID(), "number": 7, "title": "Old", "severity": 1, "state": "triggered", "triggeredAt": r.now.Add(-time.Hour)}
	small := map[string]any{"id": platform.ID(), "number": 43, "title": "Small", "severity": 3, "state": "triggered", "triggeredAt": r.now.Add(time.Second)}
	events := []any{}
	happen := func(kind, actor, body string, data map[string]any) {
		n := len(events) + 1
		events = append([]any{map[string]any{"event": map[string]any{"id": n, "at": r.now, "kind": kind, "actorKind": map[bool]string{true: "system", false: "user"}[actor == ""], "actorName": actor, "body": body, "data": data}}}, events...)
		r.core.mu.Lock()
		r.core.reply["GET /api/incidents/"+id+"/timeline"] = map[string]any{"items": events}
		r.core.mu.Unlock()
	}
	r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{one, old, small}}
	r.core.reply["GET /api/incidents/"+id] = one
	happen("state", "", "", map[string]any{"to": "triggered"})
	r.chat.take()
	r.now = r.now.Add(time.Minute)
	r.due()
	sent := r.chat.take()
	if len(sent) != 2 || !strings.HasSuffix(sent[0].path, "/channels/"+room+"/messages") || !strings.HasSuffix(sent[1].path, "/threads") || sent[1].body["name"] != "INC-42 Shop is down" {
		t.Fatal("a new room:", sent)
	}
	has(t, string(sent[0].raw), "INC-42: Shop is down", "Critical", "do:incident:INC-42 acknowledge", "do:incident:INC-42 resolve")
	var thread string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT place FROM chatops_rooms WHERE posting_id::text=$1`, p.ID).Scan(&thread); err != nil || thread == "" || thread == room {
		t.Fatal("the thread:", thread, err)
	}
	r.now = r.now.Add(time.Minute)
	r.due()
	if x := r.chat.take(); len(x) != 0 {
		t.Fatal("told without news:", x)
	}

	// What happens is told once, and the message follows.
	one["state"], one["acknowledgedAt"], one["acknowledgedBy"] = "acknowledged", r.now, "ann"
	happen("state", "ann", "", map[string]any{"to": "acknowledged"})
	happen("signal", "", "", map[string]any{"how": "attached", "title": "Disk space is low"})
	happen("assign", "ann", "", map[string]any{"username": "ben", "role": "responder"})
	happen("note", "ben", "old logs removed @everyone", nil)
	r.m.IncidentChanged(r.ctx, id, "incident.acknowledged", 42, "ann")
	r.due()
	sent = r.chat.take()
	if len(sent) != 2 || !strings.HasSuffix(sent[0].path, "/channels/"+thread+"/messages") || sent[1].method != "PATCH" {
		t.Fatal("news:", sent)
	}
	has(t, string(sent[0].raw), "Acknowledged by ann.", "Alert added: Disk space is low", "ben: old logs removed")
	lacks(t, string(sent[0].raw), "ben joined", "@everyone")
	lacks(t, string(sent[1].raw), "INC-42 acknowledge")

	// A command in the thread is about its incident, under the rules of the
	// channel it belongs to.
	say := func(channel string, options ...map[string]any) string {
		r.chat.take()
		r.at = channel
		r.interact(c, 2, map[string]any{"name": "wmi", "options": []any{map[string]any{"name": "incident", "type": 1, "options": options}}})
		r.at = ""
		return r.heard()
	}
	word := func(name, v string) map[string]any { return map[string]any{"name": name, "type": 3, "value": v} }
	has(t, say(thread), "INC-42 Shop is down")
	has(t, say(thread, word("change", "note"), word("note", "Restarting it")), "Note Added")
	if made := r.core.made("POST /api/incidents/" + id + "/notes"); len(made) != 1 || !strings.Contains(made[0].body, "Restarting it") || made[0].who != "ann" {
		t.Fatal("the note:", made)
	}
	has(t, say(thread, word("change", "mitigate")), "Mitigated")
	has(t, say(room), "Open Incidents: 3")
	has(t, say("888888888888"), "Not Allowed Here")
	has(t, r.press(c, "do:incident:INC-42 resolve"), "Resolved")

	// It ends with a summary, and the thread is closed.
	r.now = r.now.Add(44 * time.Minute)
	one["state"], one["resolvedAt"], one["resolvedBy"] = "resolved", r.now, "ann"
	happen("state", "ann", "It was the disk", map[string]any{"to": "resolved"})
	r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{old}}
	r.chat.take()
	r.due()
	sent = r.chat.take()
	if len(sent) != 4 || sent[3].method != "PATCH" || sent[3].body["archived"] != true {
		t.Fatal("the end:", sent)
	}
	has(t, string(sent[2].raw), "Summary of INC-42", "Acknowledged After", "Resolved by ann: It was the disk", "ben: old logs removed")
	r.now = r.now.Add(time.Minute)
	r.due()
	if x := r.chat.take(); len(x) != 0 {
		t.Fatal("after the end:", x)
	}
	has(t, say(thread), "Not Allowed Here")
	// Opened again, it gets a new room.
	one["state"] = "triggered"
	delete(one, "resolvedAt")
	r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{one}}
	r.now = r.now.Add(time.Minute)
	r.due()
	if n := r.count(`SELECT count(*) FROM chatops_rooms WHERE closed_at IS NULL`); n != 1 {
		t.Fatal("rooms after it was opened again:", n)
	}
}

func TestIncidentChannels(t *testing.T) {
	for _, name := range []string{"discord", "slack", "telegram"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.world()
			admin := r.user("ann", "admin")
			c := r.connect(admin, r.input(name))
			in := PostingInput{PostingSpec: PostingSpec{Kind: "room", Name: "Incident Rooms", Channel: c.Channels[0].ID, Enabled: true, Severity: 4, Own: true, Parts: RoomParts, Close: true}}
			if name == "telegram" {
				has(t, string(r.web(admin, "", "POST", "/api/chatops/posts", in, 400)), "cannot make channels on Telegram")
				return
			}
			r.savedPost(admin, "POST", "/api/chatops/posts", in, 201)
			r.chat.answers = map[string]any{
				"/channels/" + room:                   map[string]any{"id": room, "guild_id": "777777777777777777", "parent_id": "66666666", "permission_overwrites": []any{map[string]any{"id": "1", "deny": "1024"}}},
				"/guilds/777777777777777777/channels": map[string]any{"id": "999999999999"},
				"/channels/999999999999":              map[string]any{"id": "999999999999", "name": "inc-1-dana-s-pages"},
				"/conversations.info":                 map[string]any{"ok": true, "channel": map[string]any{"id": room, "is_private": true}},
				"/conversations.create":               map[string]any{"ok": true, "channel": map[string]any{"id": "C0NEW"}},
				"/conversations.members":              map[string]any{"ok": true, "members": []string{"U0ANN", "U0BEN"}},
			}
			id := platform.ID()
			one := map[string]any{"id": id, "number": 1, "title": "Dana's pages!", "severity": 4, "state": "triggered", "triggeredAt": r.now.Add(time.Second)}
			r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{one}}
			r.core.reply["GET /api/incidents/"+id] = one
			r.core.reply["GET /api/incidents/"+id+"/timeline"] = map[string]any{"items": []any{}}
			r.chat.take()
			r.due()
			var all string
			for _, x := range r.chat.take() {
				all += x.path + " " + string(x.raw) + "\n"
			}
			if name == "discord" {
				has(t, all, `"deny":"1024"`, `"name":"inc-1-danas-pages"`, `"parent_id":"66666666"`, "https://discord.com/channels/777777777777777777/999999999999", "/channels/999999999999/messages")
			} else {
				has(t, all, "is_private=true", "name=inc-1-danas-pages", "users=U0ANN%2CU0BEN", "https://slack.com/app_redirect?team=T0EXAMPLE")
			}
			one["state"] = "resolved"
			r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{}}
			r.now = r.now.Add(time.Minute)
			r.due()
			all = ""
			for _, x := range r.chat.take() {
				all += x.path + " " + string(x.raw) + "\n"
			}
			has(t, all, map[string]string{"discord": `"name":"closed-inc-1-dana-s-pages"`, "slack": "/conversations.archive"}[name])
			lacks(t, all, "Summary of")
		})
	}
}
