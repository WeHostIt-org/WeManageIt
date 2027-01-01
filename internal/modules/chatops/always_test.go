package chatops

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// world gives the simulated Core something to show.
func (r *rig) world() (web, shop string) {
	web, _ = r.servers()
	shop = platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": web, "name": "web-1", "kind": "docker", "online": true}, {"id": platform.ID(), "name": "db-1", "kind": "docker", "online": true}}
	r.core.reply["GET /api/uptime/monitors"] = []map[string]any{{"id": shop, "name": "Shop", "state": map[string]any{"status": "up", "cert": map[string]any{"notAfter": r.now.Add(9*24*time.Hour + 2*time.Hour)}}}}
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"name": "Primary", "onCall": map[string]any{"name": "Dana"}}}
	r.core.reply["GET /api/incidents"] = map[string]any{"items": []any{}}
	r.core.reply["GET /api/jobs"] = map[string]any{"items": []map[string]any{{"label": "Nightly Import"}, {"label": "Step", "parentId": "x"}}}
	r.core.reply["GET /api/backup-dashboard"] = map[string]any{"enabledPolicies": 3, "attention": []map[string]any{{"policyName": "Nightly", "server": "db-1", "reason": "failed"}}}
	return web, shop
}

func (r *rig) due() {
	r.t.Helper()
	if err := r.m.postDue(r.ctx); err != nil {
		r.t.Fatal(err)
	}
	r.m.Wait()
}

func (r *rig) savedPost(u platform.User, method, path string, in PostingInput, want int) Posting {
	r.t.Helper()
	var p Posting
	b := r.web(u, "", method, path, in, want)
	if want < 300 {
		if err := json.Unmarshal(b, &p); err != nil {
			r.t.Fatal(err)
		}
	}
	return p
}

func TestBoards(t *testing.T) {
	r := newRig(t)
	admin, ben := r.user("ann", "admin"), r.user("ben", "operator")
	c := r.connect(admin, r.input("discord"))
	_, shop := r.world()
	board := PostingInput{PostingSpec: PostingSpec{Kind: "board", Name: "Main Board", Channel: c.Channels[0].ID, Enabled: true, Every: 1, Pin: true, Parts: BoardParts}}
	r.savedPost(ben, "POST", "/api/chatops/posts", board, 403)
	r.web(admin, "owner", "POST", "/api/chatops/posts", board, 400)
	for _, edit := range []func(*PostingInput){func(x *PostingInput) { x.Every = 2 }, func(x *PostingInput) { x.Parts = nil }, func(x *PostingInput) { x.Parts = []string{"runs"} }, func(x *PostingInput) { x.Name = " " }, func(x *PostingInput) { x.Kind = "poem" }, func(x *PostingInput) { x.Chosen, x.Servers = true, []string{"x"} }} {
		bad := board
		edit(&bad)
		r.savedPost(admin, "POST", "/api/chatops/posts", bad, 400)
	}
	missing := board
	missing.Channel = platform.ID()
	r.savedPost(admin, "POST", "/api/chatops/posts", missing, 404)

	r.chat.take()
	has(t, string(r.web(admin, "", "POST", "/api/chatops/posts/preview", board.PostingSpec, 200)), `"color":"green"`, "2 of 2 online", "1 up, 0 down", "Dana", "Everything is working.")
	if len(r.chat.take()) != 0 {
		t.Fatal("a preview was sent")
	}
	p := r.savedPost(admin, "POST", "/api/chatops/posts", board, 201)
	r.due()
	sent := r.chat.take()
	if len(sent) != 2 || sent[0].method != "POST" || sent[1].method != "PUT" || !strings.Contains(sent[1].path, "/messages/pins/") {
		t.Fatal("the first board:", sent)
	}
	b, _ := json.Marshal(sent[0].body)
	has(t, string(b), "Main Board", "Show Alerts", "board:"+p.ID, "Updated ")
	for _, x := range r.core.made("GET /api/environments") {
		if x.who != "ann" {
			t.Fatal("read as", x.who)
		}
	}
	// Nothing new: left alone, until it has been a while.
	r.now = r.now.Add(time.Minute)
	r.due()
	if x := r.chat.take(); len(x) != 0 {
		t.Fatal("an unchanged board was sent:", x)
	}
	r.now = r.now.Add(5 * time.Minute)
	r.due()
	if x := r.chat.take(); len(x) != 1 || x[0].method != "PATCH" {
		t.Fatal("a board after a while:", x)
	}
	// Something breaks: the same message says so.
	r.core.reply["GET /api/uptime/monitors"] = []map[string]any{{"id": shop, "name": "Shop", "state": map[string]any{"status": "down"}}}
	r.core.reply["GET /api/alerts"] = []alerts.Alert{{ID: 4, Level: "warning", Title: "Memory is high", StartedAt: r.now}}
	r.now = r.now.Add(time.Minute)
	r.due()
	x := r.chat.take()
	if len(x) != 1 || x[0].method != "PATCH" {
		t.Fatal("a changed board:", x)
	}
	b, _ = json.Marshal(x[0].body)
	has(t, string(b), "1 monitor is down, 1 warning is open.", "❌ Shop", "Memory is high")

	// Its buttons: the list is the presser's own, and Refresh is for boards
	// of this channel.
	r.link(c, ben)
	has(t, r.press(c, "do:alerts:"), "Memory is high")
	has(t, r.press(c, "board:"+p.ID), "Board Updated")
	has(t, r.press(c, "board:"+p.ID), "a moment ago")
	has(t, r.press(c, "board:"+platform.ID()), "taken away")

	// A part that cannot be read is shown so; the rest stays.
	r.core.fails["GET /api/uptime/monitors"] = 403
	has(t, string(r.web(admin, "", "POST", "/api/chatops/posts/preview", board.PostingSpec, 200)), "Not available", "2 of 2 online")
	delete(r.core.fails, "GET /api/uptime/monitors")

	// Limited to one server and no monitor.
	some := board
	some.Chosen, some.Servers = true, []string{platform.ID()}
	has(t, string(r.web(admin, "", "POST", "/api/chatops/posts/preview", some.PostingSpec, 200)), `"Servers","value":"None"`, `"Monitors","value":"None"`)

	// The person it runs as is gone.
	list := func() Posting {
		var l []Posting
		_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops/posts", nil, 200), &l)
		if len(l) != 1 {
			t.Fatal(l)
		}
		return l[0]
	}
	gone := r.users[admin.ID]
	delete(r.users, admin.ID)
	r.now = r.now.Add(6 * time.Minute)
	r.chat.take()
	r.due()
	if len(r.chat.take()) != 0 || !strings.Contains(list().Problem, "no longer act") {
		t.Fatal("a board of someone who left:", list())
	}
	r.users[admin.ID] = gone
	board.Version = 9
	r.savedPost(admin, "PUT", "/api/chatops/posts/"+p.ID, board, 409)
	board.Version, board.Name = list().Version, "Servers"
	r.savedPost(admin, "PUT", "/api/chatops/posts/"+p.ID, board, 200)
	r.due()
	if x := r.chat.take(); len(x) != 1 || x[0].method != "PATCH" || list().Problem != "" {
		t.Fatal("after it was saved again:", x, list().Problem)
	}
	r.web(admin, "", "DELETE", "/api/chatops/posts/"+p.ID, nil, 200)
	has(t, r.heard(), "no longer updated")
	r.now = r.now.Add(time.Hour)
	r.due()
	if len(r.chat.take()) != 0 {
		t.Fatal("a removed board was sent")
	}
}

// TestBoardsEverywhere: each platform posts, pins and changes a board.
func TestBoardsEverywhere(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	r.world()
	for name, pin := range map[string]string{"slack": "/pins.add", "telegram": "/pinChatMessage", "matrix": "m.room.pinned_events", "mattermost": "/pin"} {
		c := r.connect(admin, r.input(name))
		p := r.savedPost(admin, "POST", "/api/chatops/posts", PostingInput{PostingSpec: PostingSpec{Kind: "board", Name: "Board", Channel: c.Channels[0].ID, Enabled: true, Every: 5, Pin: true, Parts: []string{"servers"}}}, 201)
		r.chat.take()
		r.due()
		paths := ""
		for _, x := range r.chat.take() {
			paths += x.path + "\n"
		}
		has(t, paths, pin)
		r.web(admin, "", "POST", "/api/chatops/posts/"+p.ID+"/send", nil, 200)
		has(t, r.heard(), "2 of 2 online")
		r.web(admin, "", "DELETE", "/api/chatops/posts/"+p.ID, nil, 200)
	}
}

func TestBoardMessageGone(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	r.world()
	c := r.connect(admin, r.input("discord"))
	r.savedPost(admin, "POST", "/api/chatops/posts", PostingInput{PostingSpec: PostingSpec{Kind: "board", Name: "Board", Channel: c.Channels[0].ID, Enabled: true, Every: 5, Parts: []string{"servers"}}}, 201)
	r.due()
	r.chat.take()
	r.chat.gone = true
	r.now = r.now.Add(6 * time.Minute)
	r.due()
	x := r.chat.take()
	if len(x) != 2 || x[0].method != "PATCH" || x[1].method != "POST" {
		t.Fatal("a board somebody deleted:", x)
	}
}

func TestReportTimes(t *testing.T) {
	zone, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, zone)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, x := range []struct {
		when      string
		day       int
		now, want string
	}{
		{"daily", 0, "2026-12-31 07:59", "2026-12-31 08:00"},
		{"daily", 0, "2026-12-31 08:00", "2027-01-01 08:00"},
		{"weekdays", 0, "2027-01-01 09:00", "2027-01-04 08:00"},
		{"weekly", 5, "2027-01-01 09:00", "2027-01-08 08:00"},
		{"weekly", 0, "2027-01-01 09:00", "2027-01-03 08:00"},
		// The clocks go forward: still eight in the morning.
		{"daily", 0, "2027-03-13 09:00", "2027-03-14 08:00"},
	} {
		got := PostingSpec{Kind: "report", When: x.when, Day: x.day, Time: "08:00"}.next(at(x.now), zone)
		if !got.Equal(at(x.want)) {
			t.Fatal(x, got)
		}
	}
}

func TestReports(t *testing.T) {
	r := newRig(t)
	r.now = time.Date(2026, 12, 31, 7, 0, 0, 0, time.UTC)
	admin := r.user("ann", "admin")
	r.world()
	c := r.connect(admin, r.input("slack"))
	done := r.now.Add(-time.Hour)
	r.core.reply["GET /api/alerts"] = []alerts.Alert{{ID: 4, Level: "critical", Title: "Disk is full", StartedAt: r.now.Add(-2 * time.Hour)}, {ID: 3, Level: "warning", Title: "Old", StartedAt: r.now.Add(-48 * time.Hour), ResolvedAt: &done}}
	in := PostingInput{PostingSpec: PostingSpec{Kind: "report", Name: "Morning Summary", Channel: c.Channels[0].ID, Enabled: true, When: "daily", Time: "08:00", Parts: ReportParts}}
	bad := in
	bad.Time = "8"
	r.savedPost(admin, "POST", "/api/chatops/posts", bad, 400)
	p := r.savedPost(admin, "POST", "/api/chatops/posts", in, 201)
	if p.NextAt == nil || p.NextAt.UTC().Hour() != 8 {
		t.Fatal("next:", p.NextAt)
	}
	r.chat.take()
	r.due()
	if len(r.chat.take()) != 0 {
		t.Fatal("sent too early")
	}
	r.now = r.now.Add(time.Hour + 5*time.Second)
	r.due()
	has(t, r.heard(), "Morning Summary", "Thursday, December 31", "1 opened, 1 resolved, 1 open now", "Alert #4, critical: Disk is full", "Failed: Nightly Import", "Backup Nightly on db-1: failed", "certificate of Shop expires in 9 days", "2 of 2 online", "Dana")
	r.now = r.now.Add(time.Minute)
	r.due()
	if len(r.chat.take()) != 0 {
		t.Fatal("sent twice")
	}
	// The platform is away: tried again, then left until tomorrow.
	r.now = r.now.Add(24 * time.Hour)
	r.chat.down = true
	tries := 0
	for range 30 {
		r.due()
		tries += len(r.chat.take())
		r.now = r.now.Add(time.Minute)
	}
	if tries != reportTries {
		t.Fatal("tries:", tries)
	}
	r.chat.down = false
	// Core was down over the time it is sent, all day.
	r.now = r.now.Add(35 * time.Hour)
	r.due()
	if x := r.chat.take(); len(x) != 0 {
		t.Fatal("a report half a day late:", x)
	}
}

func TestHandover(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	r.world()
	c := r.connect(admin, r.input("telegram"))
	r.savedPost(admin, "POST", "/api/chatops/posts", PostingInput{PostingSpec: PostingSpec{Kind: "report", Name: "Handover", Channel: c.Channels[0].ID, Enabled: true, When: "shift", Parts: []string{"oncall", "incidents"}}}, 201)
	r.chat.take()
	look := func() string {
		r.now = r.now.Add(time.Minute + time.Second)
		r.due()
		return r.heard()
	}
	if got := look() + look(); got != "" {
		t.Fatal("before any change:", got)
	}
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"name": "Primary", "onCall": map[string]any{"name": "Sam"}}}
	has(t, look(), "Primary: Sam takes over from Dana", "Open Incidents")
	if got := look(); got != "" {
		t.Fatal("told twice:", got)
	}
	r.core.reply["GET /api/oncall/schedules"] = []map[string]any{{"name": "Primary"}}
	has(t, look(), "nobody is on call now, after Sam")
}

func TestPublicStatus(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	page := platform.ID()
	r.m.PublicStatus = func(_ context.Context, id string) (PublicPage, bool, error) {
		return PublicPage{Title: "Example Status", Words: "Partial outage", State: "partial", Up: []string{"Website"}, Down: []string{"Shop @everyone"}, URL: "https://wmi.example.com/status/example"}, id == page, nil
	}
	d := emptyConfig()
	for _, name := range names {
		c := r.connect(admin, r.input(name))
		// Off: an account nobody linked is told nothing.
		d.Public = PublicCommand{}
		if name != names[0] {
			r.publish(admin, d)
			r.now = r.now.Add(time.Minute)
		}
		has(t, r.say(c, "status"), "Link Your Account First")
		d.Public = PublicCommand{On: true, Page: page}
		r.publish(admin, d)
		r.now = r.now.Add(time.Minute)
		got := r.say(c, "status")
		has(t, got, "Example Status", "Partial outage.", "Website")
		lacks(t, got, "@everyone")
		// Only that: anything else still needs a linked account.
		has(t, r.say(c, "alerts"), "Link Your Account First")
		if len(r.core.calls) != 0 {
			t.Fatal("Core was read for a stranger:", r.core.calls)
		}
	}
	bad := d
	bad.Public.Page = ""
	r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{r.panel(admin).Version, bad}, 400)

	// Discord and Telegram have a command of its own for it, for everyone,
	// also in a channel that is not listed.
	var c Connection
	list, err := r.m.connections(r.ctx, `provider='discord'`)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	c = list[0]
	r.chat.take()
	r.deliver(r.request(c, message{text: "\x00/status", channel: "998877665544"}), 200)
	has(t, r.heard(), "Example Status")
	r.link(c, admin)
	r.chat.take()
	r.deliver(r.request(c, message{text: "\x00/status"}), 200)
	has(t, r.heard(), "Example Status")
	// In some channels only.
	d.Public.Channels = []string{c.Channels[0].ID}
	r.publish(admin, d)
	r.now = r.now.Add(time.Minute)
	r.chat.take()
	r.deliver(r.request(c, message{text: "\x00/status", channel: "998877665544"}), 200)
	lacks(t, r.heard(), "Example Status")
	// The page is not published any more.
	d.Public.Page = platform.ID()
	r.publish(admin, d)
	r.now = r.now.Add(time.Minute)
	r.chat.take()
	r.deliver(r.request(c, message{text: "\x00/status"}), 200)
	has(t, r.heard(), "no public status page")
}

func TestPrivateMessages(t *testing.T) {
	r := newRig(t)
	admin, ben := r.user("ann", "admin"), r.user("ben", "operator")
	c := r.connect(admin, r.input("discord"))
	r.link(c, ben)
	var id string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_links`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := "/api/chatops/links/" + id + "/notify"
	r.web(admin, "", "PUT", path, NotifyInput{Notices}, 404)
	r.web(ben, "", "PUT", path, NotifyInput{[]string{"gossip"}}, 400)
	r.chat.take()
	r.web(ben, "", "PUT", path, NotifyInput{Notices}, 200)
	first := r.chat.take()
	if len(first) != 2 || !strings.HasSuffix(first[0].path, "/users/@me/channels") || first[0].body["recipient_id"] != r.person("discord") {
		t.Fatal("the first private message:", first)
	}
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": "old", "title": "Old", "startedBy": "ann"}}
	r.core.reply["GET /api/me/oncall"] = map[string]any{"shifts": []any{}}
	r.core.reply["GET /api/notifications"] = map[string]any{"items": []map[string]any{{"id": 7, "context": "Work", "title": "Old notice"}}}
	failed := []OwnRun{}
	r.m.FailedRuns = func(_ context.Context, who string, after time.Time) ([]OwnRun, error) {
		out := []OwnRun{}
		for _, x := range failed {
			if who == "ben" && x.Ended.After(after) {
				out = append(out, x)
			}
		}
		return out, nil
	}
	look := func() string {
		t.Helper()
		r.now = r.now.Add(time.Minute)
		if err := r.m.tellPeople(r.ctx); err != nil {
			t.Fatal(err)
		}
		r.m.Wait()
		return r.heard()
	}
	if got := look() + look(); got != "" {
		t.Fatal("what was there before was told:", got)
	}
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": "new", "title": "Deploy the shop", "startedBy": "ann"}, {"id": "own", "title": "My own", "startedBy": "ben"}, {"id": "old", "title": "Old", "startedBy": "ann"}}
	r.core.reply["GET /api/me/oncall"] = map[string]any{"shifts": []map[string]any{{"layer": "s1", "name": "Primary", "starts": r.now.Add(-time.Hour), "ends": r.now.Add(3 * time.Hour)}, {"layer": "s2", "name": "Later", "starts": r.now.Add(5 * time.Hour), "ends": r.now.Add(6 * time.Hour)}}}
	r.core.reply["GET /api/notifications"] = map[string]any{"items": []map[string]any{{"id": 9, "context": "Docs", "title": "A page"}, {"id": 8, "context": "Work", "title": "OPS-1 was assigned to you", "message": "Fix it", "link": "#work/OPS-1"}, {"id": 7, "context": "Work", "title": "Old notice"}}}
	failed = []OwnRun{{"run-1", "Nightly Import", r.now.Add(30 * time.Second)}}
	got := look()
	has(t, got, "Approval Waiting", "Deploy the shop, asked by ann", "You Are on Call Now", "Primary, until", "Your Execution Failed", "Nightly Import", "OPS-1 was assigned to you", "#work/OPS-1")
	lacks(t, got, "My own", "Later", "A page", "Old notice", "users/@me", "custom_id")
	if got := look(); got != "" {
		t.Fatal("told twice:", got)
	}
	for _, x := range r.core.made("GET /api/approvals") {
		if x.who != "ben" {
			t.Fatal("read as", x.who)
		}
	}
	r.core.reply["GET /api/me/oncall"] = map[string]any{"shifts": []any{}}
	has(t, look(), "Your On-Call Shift Ended")
	// Someone who left is told nothing.
	delete(r.users, ben.ID)
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": "newest", "title": "Secret", "startedBy": "ann"}}
	if got := look(); got != "" {
		t.Fatal("told someone who left:", got)
	}
	r.users[ben.ID] = ben
	// Others see neither the choice nor what went wrong.
	r.chat.down = true
	look()
	r.chat.down = false
	var o Overview
	_ = json.Unmarshal(r.web(ben, "", "GET", "/api/chatops", nil, 200), &o)
	if len(o.Links) != 1 || len(o.Links[0].Notify) != 4 || o.Links[0].Problem == "" {
		t.Fatal("own link:", o.Links)
	}
	_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops", nil, 200), &o)
	if len(o.Links) != 1 || len(o.Links[0].Notify) != 0 || o.Links[0].Problem != "" {
		t.Fatal("someone else's link:", o.Links)
	}
	r.web(ben, "", "PUT", path, NotifyInput{}, 200)
	r.core.reply["GET /api/approvals"] = []map[string]any{{"id": "z", "title": "Z"}}
	if got := look(); got != "" {
		t.Fatal("told after it was turned off:", got)
	}
}

func TestMessageToIssue(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	in := r.input("discord")
	c := r.connect(admin, in)
	use := func() string {
		return r.interact(c, 2, map[string]any{"name": quoteIssue, "type": 3, "target_id": "123456", "resolved": map[string]any{"messages": map[string]any{"123456": map[string]any{"content": "The shop is slow\nsince noon", "author": map[string]any{"username": "customer"}}}}})
	}
	lacks(t, use(), `"type":9`)
	r.link(c, admin)
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": "p1", "key": "OPS", "name": "Operations"}}
	got := use()
	has(t, got, `"type":9`, "wmi:issue", `"value":"The shop is slow"`, "since noon", "Written by customer in chat.")
	if len(r.core.made("POST /api/work/issues")) != 0 {
		t.Fatal("an issue was made before the form was sent")
	}
	// Slack's shortcut opens the same form.
	s := r.connect(admin, r.input("slack"))
	r.link(s, admin)
	r.chat.take()
	r.deliver(r.slackPayload(s, map[string]any{"type": "message_action", "callback_id": "wmi_issue", "team": map[string]string{"id": "T0EXAMPLE"}, "user": map[string]string{"id": r.person("slack")}, "channel": map[string]string{"id": r.room("slack")}, "trigger_id": "77.1", "message": map[string]string{"text": "Printer is on fire"}}), 200)
	has(t, r.heard(), "wmi:issue", "Printer is on fire")
	// A channel that does not take issues says so.
	in.Channels[0].Commands = []string{"status"}
	in.Channels[0].ID = c.Channels[0].ID
	in.Version = c.Version
	r.web(admin, "", "PUT", "/api/chatops/connections/"+c.ID, in, 200)
	r.chat.take()
	lacks(t, use(), `"type":9`)
	has(t, r.heard(), "does not allow issue")
}

func TestUnknownWords(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("slack"))
	r.link(c, admin)
	r.say(c, "reboot web-1")
	r.say(c, "reboot db-1")
	r.say(c, "S3CRET-CODE-1234")
	r.say(c, "status")
	var o Overview
	_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops", nil, 200), &o)
	if len(o.Unknown) != 1 || o.Unknown[0] != (UnknownWord{"reboot", 1, 2}) {
		t.Fatal(o.Unknown)
	}
	d := emptyConfig()
	d.Commands = []OwnCommand{{ID: platform.ID(), Name: "reboot", Help: "Reboot", Kind: "reply", Reply: "No.", Rules: Rules{Channels: []string{c.Channels[0].ID}}}}
	r.publish(admin, d)
	_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops", nil, 200), &o)
	if len(o.Unknown) != 0 {
		t.Fatal(o.Unknown)
	}
}

func (r *rig) slackPayload(c Connection, payload map[string]any) *http.Request {
	p, _ := json.Marshal(payload)
	body := []byte(url.Values{"payload": {string(p)}}.Encode())
	ts := strconv.FormatInt(r.now.Unix(), 10)
	q := httptest.NewRequest("POST", "/hooks/chatops/"+c.ID, bytes.NewReader(body))
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	q.Header.Set("X-Slack-Request-Timestamp", ts)
	q.Header.Set("X-Slack-Signature", slackSignature("slack-signing-secret", ts, body))
	return q
}
