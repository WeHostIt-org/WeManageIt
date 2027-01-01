package chatops

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// interact sends Discord's own request and returns what it is answered at
// once.
func (r *rig) interact(c Connection, kind int, data map[string]any) string {
	r.t.Helper()
	r.seq++
	ts := strconv.FormatInt(r.now.Unix(), 10)
	body, _ := json.Marshal(map[string]any{"id": strconv.Itoa(700000 + r.seq), "application_id": "123456789012", "type": kind, "token": "interaction-token", "channel_id": cmp.Or(r.at, room),
		"member": map[string]any{"user": map[string]any{"id": r.person("discord"), "username": "ann"}, "roles": r.roles}, "data": data})
	q := httptest.NewRequest("POST", "/hooks/chatops/"+c.ID, bytes.NewReader(body))
	q.Header.Set("X-Signature-Timestamp", ts)
	q.Header.Set("X-Signature-Ed25519", hex.EncodeToString(ed25519.Sign(r.key, append([]byte(ts), body...))))
	return string(r.deliver(q, 200))
}

// typing asks Discord's suggestions for an input of a subcommand.
func (r *rig) typing(c Connection, command, input, text string) string {
	r.t.Helper()
	return r.interact(c, 4, map[string]any{"name": "wmi", "options": []map[string]any{{"name": command, "type": 1, "options": []map[string]any{{"name": input, "type": 3, "value": text, "focused": true}}}}})
}

func lacks(t *testing.T, got string, not ...string) {
	t.Helper()
	for _, w := range not {
		if strings.Contains(got, w) {
			t.Fatalf("%q is in: %s", w, got)
		}
	}
}

func (r *rig) servers() (web, db string) {
	web, db = platform.ID(), platform.ID()
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": web, "name": "web-1", "kind": "docker"}, {"id": db, "name": "db-1", "kind": "docker"}}
	r.core.reply["GET /api/environments/"+web+"/containers"] = []map[string]any{{"Id": "abc123", "Names": []string{"/shop"}, "State": "running"}, {"Id": "def456", "Names": []string{"/mail"}, "State": "exited"}}
	return web, db
}

func TestSuggestions(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	in := r.input("discord")
	in.Channels[0].Commands = []string{"status", "alerts", "alert-actions", "containers", "issues", "killswitch"}
	c := r.connect(admin, in)
	r.servers()
	// Nobody who is not linked is told a name, and nothing is read for them.
	if got := r.typing(c, "status", "name", "w"); !strings.Contains(got, `"choices":[]`) || len(r.core.calls) != 0 {
		t.Fatal("an unlinked account was told names:", got)
	}
	r.link(c, admin)
	r.core.reply["GET /api/uptime/monitors"] = []map[string]any{{"name": "Web Shop"}}
	r.chat.take()
	got := r.typing(c, "status", "name", "w")
	has(t, got, `"type":8`, "web-1", "Web Shop")
	lacks(t, got, "db-1")
	if len(r.chat.take()) != 0 || r.count(`SELECT count(*) FROM chatops_activity WHERE command LIKE 'status%'`) != 0 {
		t.Fatal("typing was answered in chat or recorded")
	}
	n := len(r.core.calls)
	has(t, r.typing(c, "status", "name", "db"), "db-1")
	if len(r.core.calls) != n {
		t.Fatal("the next keystroke read the list again")
	}
	has(t, r.typing(c, "restart", "container", ""), `"web-1/"`, `"db-1/"`)
	got = r.typing(c, "restart", "container", "web-1/sh")
	has(t, got, "web-1/shop")
	lacks(t, got, "mail")
	// The channel does not allow start, and paging has a list of its own.
	lacks(t, r.interact(c, 4, map[string]any{"name": "wmi", "options": []map[string]any{{"name": "container", "type": 2, "options": []map[string]any{{"name": "start", "type": 1, "options": []map[string]any{{"name": "container", "type": 3, "value": "", "focused": true}}}}}}}), "web-1")
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"key": "OPS", "name": "Operations"}}
	has(t, r.typing(c, "issue", "project", "oper"), `"value":"OPS"`, "OPS: Operations")
	r.core.reply["GET /api/alerts"] = []alerts.Alert{{ID: 41, Level: "critical", Title: "Disk is full, token=abcdefgh", StartedAt: r.now}}
	got = r.typing(c, "ack", "alert", "disk")
	has(t, got, `"value":"41"`, "Disk is full")
	lacks(t, got, "abcdefgh")
	r.core.reply["GET /api/kill-switches"] = map[string]any{"switches": []map[string]any{{"id": "flows", "title": "Flows"}, {"id": "ai", "title": "AI", "stopped": true}}}
	got = r.typing(c, "killswitch", "switch", "")
	has(t, got, "Everything", "flows")
	lacks(t, got, `"ai"`)
	// A list the person may not read is no list, not an error.
	r.now = r.now.Add(time.Minute)
	r.core.fails["GET /api/environments"] = 403
	has(t, r.typing(c, "status", "name", "w"), `"choices":[]`)
	delete(r.core.fails, "GET /api/environments")

	// An own command, in its channels only.
	x := deploy(c.Channels[0].ID)
	d := emptyConfig()
	d.Commands = []OwnCommand{x}
	r.publish(admin, d)
	own := func() string {
		return r.interact(c, 4, map[string]any{"name": "deploy", "options": []map[string]any{{"name": "site", "type": 3, "value": "exa", "focused": true}}})
	}
	has(t, own(), "example.com", "shop.example.org")
	d.Commands[0].Channels = []string{platform.ID()}
	r.publish(admin, d)
	lacks(t, own(), "example.com")
	// Too much typing is not read any more.
	r.now = r.now.Add(time.Minute)
	for range asksMinute {
		r.typing(c, "status", "name", "w")
	}
	has(t, r.typing(c, "status", "name", "w"), `"choices":[]`)
	has(t, r.say(c, "status"), "Servers")
}

func TestForms(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	policy, project := platform.ID(), platform.ID()
	r.core.reply["GET /api/escalation-policies"] = []map[string]any{{"id": policy, "name": "Shop"}}
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": project, "key": "OPS", "name": "Operations"}}
	r.core.reply["GET /api/work/issue-types"] = []map[string]any{{"id": platform.ID(), "level": 0}}
	r.core.reply["POST /api/work/issues"] = map[string]any{"key": "OPS-12"}

	discord := r.connect(admin, r.input("discord"))
	r.link(discord, admin)
	sub := func(name string) string {
		return r.interact(discord, 2, map[string]any{"name": "wmi", "options": []map[string]any{{"name": name, "type": 1}}})
	}
	field := func(name string, v any) map[string]any {
		x := map[string]any{"custom_id": name}
		if list, ok := v.([]string); ok {
			x["values"] = list
		} else {
			x["value"] = v
		}
		return map[string]any{"type": 18, "component": x}
	}
	r.chat.take()
	has(t, sub("page"), `"type":9`, `"custom_id":"wmi:page"`, `"type":18`, `"label":"Shop"`, `"style":2`)
	if got := r.chat.take(); len(got) != 0 {
		t.Fatal("a form was answered in chat too:", got)
	}
	r.interact(discord, 5, map[string]any{"custom_id": "wmi:page", "components": []map[string]any{field("who", []string{"Shop"}), field("message", "The shop is down")}})
	has(t, r.heard(), "Paged Shop", "The shop is down")
	has(t, sub("issue"), `"custom_id":"wmi:issue"`, "Description")
	r.interact(discord, 5, map[string]any{"custom_id": "wmi:issue", "components": []map[string]any{field("project", []string{"OPS"}), field("summary", "Fan"), field("description", "It is loud.")}})
	has(t, r.heard(), "Fan")
	has(t, r.core.made("POST /api/work/issues")[0].body, "It is loud.")
	// A form's ID that names nothing.
	r.interact(discord, 5, map[string]any{"custom_id": "own:" + platform.ID() + ":", "components": []map[string]any{}})
	has(t, r.heard(), "out of date")

	// An Action's required values.
	r.core.reply["GET /api/actions"] = []map[string]any{{"id": actionID, "name": "Deploy Website", "version": 7, "inputSchema": map[string]any{"required": []string{"branch"}, "properties": map[string]any{"branch": map[string]any{"type": "string", "description": "Which one"}, "drain": map[string]any{"type": "boolean"}}}}}
	in := r.input("slack")
	in.ConfirmIn = "chat"
	in.Channels[0].Runnable = []string{"action:" + actionID}
	slack := r.connect(admin, in)
	r.link(slack, admin)
	heard := r.say(slack, "run Deploy Website")
	has(t, heard, `"callback_id":"run:action:`+actionID, `"block_id":"branch"`, "Which one", `"trigger_id"`)
	send := func(callback, channel, user string, values map[string]any) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"type": "view_submission", "team": map[string]string{"id": "T0EXAMPLE"}, "user": map[string]string{"id": user, "username": "ann"},
			"view": map[string]any{"id": "V1", "callback_id": callback, "private_metadata": channel, "state": map[string]any{"values": values}}})
		body := []byte(url.Values{"payload": {string(b)}}.Encode())
		r.now = r.now.Add(time.Second)
		ts := strconv.FormatInt(r.now.Unix(), 10)
		q := httptest.NewRequest("POST", "/hooks/chatops/"+slack.ID, bytes.NewReader(body))
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		q.Header.Set("X-Slack-Request-Timestamp", ts)
		q.Header.Set("X-Slack-Signature", slackSignature("slack-signing-secret", ts, body))
		r.chat.take()
		if got := r.deliver(q, 200); len(got) != 0 {
			t.Fatalf("Slack keeps the form open unless it is answered nothing: %s", got)
		}
		return r.heard()
	}
	value := func(v string) any { return map[string]any{"value": map[string]string{"value": v}} }
	pick := func(v string) any {
		return map[string]any{"value": map[string]any{"selected_option": map[string]string{"value": v}}}
	}
	heard = send("run:action:"+actionID, room, "U0ANN", map[string]any{"branch": value("main"), "drain": pick("true")})
	has(t, heard, "Deploy Website", "yes:")
	r.press(slack, "yes:"+strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0])
	has(t, r.core.made("POST /api/actions/" + actionID + "/run")[0].body, `"branch":"main"`, `"drain":true`)
	// An Action the channel does not allow, someone else, another channel.
	has(t, send("run:action:"+platform.ID(), room, "U0ANN", map[string]any{"branch": value("main")}), "does not allow that Action")
	has(t, send("run:action:"+actionID, room, "U0EVE", map[string]any{"branch": value("main")}), "Link Your Account First")
	has(t, send("run:action:"+actionID, "C0ELSEWHERE", "U0ANN", map[string]any{"branch": value("main")}), "Not Allowed Here")

	// Mattermost sends a form back without a proof, so it carries Core's.
	mm := r.connect(admin, r.input("mattermost"))
	r.link(mm, admin)
	r.chat.take()
	r.deliver(r.request(mm, message{text: "page"}), 200)
	var state string
	for _, x := range r.chat.take() {
		if x.path == "/api/v4/actions/dialogs/open" {
			state = x.body["dialog"].(map[string]any)["state"].(string)
		}
	}
	if state == "" {
		t.Fatal("no dialog was opened")
	}
	submit := func(user, channel, callback, state string, want int) string {
		t.Helper()
		b, _ := json.Marshal(map[string]any{"type": "dialog_submission", "callback_id": callback, "state": state, "user_id": user, "channel_id": channel, "submission": map[string]any{"who": "Shop", "message": "Down again"}})
		q := httptest.NewRequest("POST", "/hooks/chatops/"+mm.ID, bytes.NewReader(b))
		q.Header.Set("Content-Type", "application/json")
		r.chat.take()
		return string(r.deliver(q, want)) + r.heard()
	}
	ann, ch := r.person("mattermost"), r.room("mattermost")
	submit(strings.Repeat("e", 26), ch, "wmi:page", state, 401)
	submit(ann, strings.Repeat("d", 26), "wmi:page", state, 401)
	submit(ann, ch, "wmi:issue", state, 401)
	until, sig, _ := strings.Cut(state, ".")
	n, _ := strconv.ParseInt(until, 10, 64)
	submit(ann, ch, "wmi:page", strconv.FormatInt(n+3600, 10)+"."+sig, 401)
	has(t, submit(ann, ch, "wmi:page", state, 200), "Page Shop: Down again")
	if got := submit(ann, ch, "wmi:page", state, 200); strings.Contains(got, "Page Shop") {
		t.Fatal("a form was taken twice:", got)
	}
	r.now = r.now.Add(requestLife + time.Minute)
	has(t, submit(ann, ch, "wmi:page", state, 200), "no longer works")
}

// TestAlertForm: an alert's button asks only for what the alert does not
// say, and the alert's own facts are read again when the form is sent.
func TestAlertForm(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("discord"))
	ch := c.Channels[0].ID
	r.link(c, admin)
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "env-1", "name": "web-01"}, {"id": "env-2", "name": "web-02"}}
	open := alerts.Alert{ID: 41, Level: "critical", Title: "Disk space is low", Environment: "web-01", EnvironmentID: "env-1", StartedAt: r.now}
	r.core.reply["GET /api/alerts"] = []alerts.Alert{open}
	x := OwnCommand{ID: platform.ID(), Name: "cleanup", Help: "Free disk space", Kind: "flow", Target: flowID, Rules: Rules{Channels: []string{ch}},
		Inputs: []Input{{Name: "server", Type: "server", Required: true}, {Name: "level", Type: "choice", Choices: []string{"Light", "Deep"}, Required: true}}}
	d := emptyConfig()
	d.Commands = []OwnCommand{x}
	d.Messages["alert"] = Design{Title: "{{.title}}", Text: "{{.body}}", Buttons: []DesignButton{{Kind: "command", Label: "Run Cleanup", Target: x.ID}}}
	r.publish(admin, d)
	got := r.interact(c, 3, map[string]any{"custom_id": "own:" + x.ID + ":41"})
	has(t, got, `"type":9`, `"custom_id":"own:`+x.ID+`:41"`, "Light", "Deep")
	lacks(t, got, "web-01")
	r.chat.take()
	r.interact(c, 5, map[string]any{"custom_id": "own:" + x.ID + ":41", "components": []map[string]any{{"component": map[string]any{"custom_id": "level", "values": []string{"Deep"}}}, {"component": map[string]any{"custom_id": "server", "value": "web-02"}}}})
	has(t, r.heard(), "server web-01", "level Deep")
}

func TestFollowUp(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	states := map[string]RunState{"job-1": {State: "running"}}
	r.m.RunStates = func(_ context.Context, ids []string) (map[string]RunState, error) { return states, nil }
	r.core.reply["GET /api/actions"] = []map[string]any{{"id": actionID, "name": "Deploy Website", "version": 7}}
	start := func(name string) Connection {
		t.Helper()
		in := r.input(name)
		in.ConfirmIn = "chat"
		in.Channels[0].Runnable = []string{"action:" + actionID}
		c := r.connect(admin, in)
		r.link(c, admin)
		heard := r.say(c, "run Deploy Website")
		has(t, r.press(c, "yes:"+strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0]), "Started Deploy Website")
		if r.count(`SELECT count(*) FROM chatops_runs`) != 1 {
			t.Fatal(name, "does not follow the run")
		}
		return c
	}
	look := func() string {
		t.Helper()
		r.chat.take()
		if err := r.m.followUp(r.ctx); err != nil {
			t.Fatal(err)
		}
		r.m.Wait()
		return r.heard()
	}
	for _, name := range []string{"slack", "telegram", "discord"} {
		states["job-1"] = RunState{State: "running"}
		c := start(name)
		if got := look(); got != "" {
			t.Fatal("said before it ended:", got)
		}
		states["job-1"] = RunState{State: "failed", Label: "Deploy Website", Took: 75 * time.Second}
		has(t, look(), "Failed", "Deploy Website, after 1 min 15 s", "Started by ann")
		if got := look(); got != "" {
			t.Fatal("said twice:", got)
		}
		r.web(admin, "", "DELETE", "/api/chatops/connections/"+c.ID, nil, 200)
	}
	// Discord takes nothing after its fifteen minutes, and the channel is not
	// told what was one person's.
	states["job-1"] = RunState{State: "running"}
	c := start("discord")
	if r.count(`SELECT count(*) FROM chatops_runs WHERE sealed LIKE '%interaction-token%'`) != 0 {
		t.Fatal("the token is kept in the clear")
	}
	r.now = r.now.Add(tokenLife + time.Minute)
	states["job-1"] = RunState{State: "succeeded", Label: "Deploy Website"}
	if got := look(); got != "" {
		t.Fatal("answered too late:", got)
	}
	// A run whose record is gone is let go.
	delete(states, "job-1")
	heard := r.say(c, "run Deploy Website")
	r.press(c, "yes:"+strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0])
	look()
	r.now = r.now.Add(2 * time.Minute)
	look()
	if r.count(`SELECT count(*) FROM chatops_runs`) != 0 {
		t.Fatal("a run without a record is still followed")
	}
}

func TestPictures(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	r.servers()
	r.core.reply["POST /api/observe/query"] = map[string]any{"results": map[string]any{"A": map[string]any{"frames": []map[string]any{{"fields": []map[string]any{{"type": "time", "values": []int{1, 2, 3}}, {"type": "number", "values": []float64{0, 50, 100}}}}}}}}
	refuse := false
	real := r.m.Client.Transport
	r.m.Client.Transport = tripper(func(q *http.Request) (*http.Response, error) {
		kind := q.Header.Get("Content-Type")
		if refuse && (strings.HasPrefix(kind, "multipart/") || kind == "image/png" || strings.HasSuffix(q.URL.Path, "getUploadURLExternal")) {
			return nil, errors.New("no")
		}
		return real.RoundTrip(q)
	})
	for _, name := range []string{"discord", "slack", "telegram", "matrix", "mattermost"} {
		c := r.connect(admin, r.input(name))
		r.link(c, admin)
		if name == "mattermost" {
			// What only one person sees carries no files there.
			has(t, r.say(c, "chart web-1 cpu 6h"), "▁▅█")
			d := emptyConfig()
			d.BuiltIn = map[string]Rules{"chart": {Answer: "channel"}}
			r.publish(admin, d)
		}
		r.chat.take()
		r.deliver(r.request(c, message{text: "chart web-1 cpu 6h"}), 200)
		pictures, words := 0, ""
		for _, x := range r.chat.take() {
			if i := bytes.Index(x.raw, []byte("\x89PNG")); i >= 0 {
				pictures++
				if img, err := png.Decode(bytes.NewReader(x.raw[i:])); err != nil || img.Bounds().Dx() != chartWidth {
					t.Fatal(name, "the picture:", err)
				}
			}
			words += string(x.raw)
		}
		if pictures != 1 {
			t.Fatal(name, "sent", pictures, "pictures")
		}
		lacks(t, words, "▁▅█")
		refuse = true
		has(t, r.say(c, "chart web-1 cpu 6h"), "▁▅█", "web-1 CPU, Last 6h")
		refuse = false
	}
}

func TestAlertPicture(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("discord"))
	d := emptyConfig()
	d.Messages["alert"] = Design{Title: "{{.title}}", Text: "{{.body}}", Show: []string{"server", "chart"}}
	r.publish(admin, d)
	asked := ""
	r.m.Usage = func(_ context.Context, env, metric string, _ time.Duration) ([]float64, error) {
		asked += env + " " + metric + ";"
		return []float64{70, 80, 91}, nil
	}
	post := func(kind string) bool {
		t.Helper()
		r.chat.take()
		if err := r.m.PostAlert(r.ctx, c.Channels[0].ID, alerts.Notification{Event: "open", Alert: alerts.Alert{ID: 41, Type: kind, Level: "critical", Title: "High", Environment: "web-01", EnvironmentID: "env-1", StartedAt: r.now}}); err != nil {
			t.Fatal(err)
		}
		for _, x := range r.chat.take() {
			if bytes.Contains(x.raw, []byte("\x89PNG")) {
				return true
			}
		}
		return false
	}
	if !post("server_usage_disk") || asked != "env-1 disk;" {
		t.Fatal("no chart with a disk alert:", asked)
	}
	if post("container_down") {
		t.Fatal("a chart with an alert that is about no metric")
	}
}

func TestMoreCommands(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	in := r.input("slack")
	in.ConfirmIn = "chat"
	c := r.connect(admin, in)
	r.link(c, admin)
	web, _ := r.servers()
	yes := func(text string, want ...string) string {
		t.Helper()
		heard := r.say(c, text)
		has(t, heard, want...)
		has(t, heard, "yes:")
		return r.press(c, "yes:"+strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0])
	}
	for _, x := range [][2]string{{"start", "Started"}, {"stop", "Stopped"}} {
		path := "POST /api/environments/" + web + "/containers/abc123/" + x[0]
		has(t, yes(x[0]+" web-1/shop", "the container shop on web-1"), x[1]+" shop on web-1.")
		if len(r.core.made(path)) != 1 {
			t.Fatal(x[0], "was not asked of Core")
		}
	}
	r.core.reply["GET /api/environments/"+web+"/containers/abc123/logs"] = map[string]any{"logs": "\x1b[31mred\x1b[0m line\npassword=hunter22\n<!channel> hello\n"}
	heard := r.say(c, "logs web-1/shop 5")
	has(t, heard, "Log of shop on web-1", "red line", "&lt;!channel&gt;")
	lacks(t, heard, "hunter22", "\\u001b", "in_channel")
	has(t, r.say(c, "logs web-1/shop 500"), "1 to 50 lines")
	stack, policy := platform.ID(), platform.ID()
	r.core.reply["GET /api/stacks"] = []map[string]any{{"id": stack, "name": "blog", "version": 4}}
	r.core.reply["POST /api/stacks/"+stack+"/deploy"] = map[string]any{"id": "job-9"}
	has(t, yes("deploy blog", "Deploy the Stack blog"), "Started deploying blog")
	has(t, r.core.made("POST /api/stacks/" + stack + "/deploy")[0].body, `"version":4`)
	r.core.reply["GET /api/backup-policies"] = []map[string]any{{"id": policy, "name": "Nightly"}}
	has(t, r.say(c, "backup"), "Backup Policies", "Nightly")
	has(t, yes("backup nightly", "Run the backup policy Nightly now"), "Started the backup Nightly")
	r.core.reply["GET /api/image-updates"] = map[string]any{"images": []map[string]any{{"environment": "web-1", "image": "nginx:1", "state": "available", "outdated": []string{"shop"}}, {"environment": "web-1", "image": "redis:7", "state": "current"}}}
	heard = r.say(c, "updates")
	has(t, heard, "Image Updates: 1", "web-1: nginx:1 (shop)")
	lacks(t, heard, "redis")
	r.core.reply["GET /api/observe/silences"] = []map[string]any{{"state": "active", "comment": "Maintenance", "createdBy": "ann", "endsAt": r.now.Add(time.Hour)}, {"state": "expired", "comment": "Old"}}
	heard = r.say(c, "silences")
	has(t, heard, "Active Silences: 1", "Maintenance, until ", "by ann")
	lacks(t, heard, "Old")
	inc := platform.ID()
	r.core.reply["GET /api/incidents"] = map[string]any{"items": []map[string]any{{"id": inc, "number": 12, "title": "Shop down", "severity": 1, "state": "triggered", "triggeredAt": r.now}}}
	has(t, r.say(c, "incident"), "Open Incidents: 1", "INC-12 triggered, severity 1: Shop down")
	has(t, r.say(c, "incident 12"), "State: triggered")
	has(t, r.say(c, "incident INC-12 acknowledge looking at it"), "Acknowledged", "Shop down")
	has(t, r.core.made("POST /api/incidents/" + inc + "/acknowledge")[0].body, "looking at it")
	has(t, r.say(c, "incident 12 delete"), "takes acknowledge")
	has(t, r.say(c, "incident 13"), "no open incident")
	r.now = r.now.Add(2 * time.Minute)
	r.core.reply["GET /api/kill-switches"] = map[string]any{"switches": []map[string]any{{"id": "flows", "title": "Flows", "running": 2}, {"id": "ai", "title": "AI", "stopped": true, "stoppedBy": "bob"}}}
	has(t, r.say(c, "killswitch"), "Flows: 2 running", "AI: STOPPED by bob")
	has(t, yes("killswitch all", "Kill All: stop all automation"), "Stopped. Turn it back on in WeManageIt")
	has(t, yes("killswitch flows", "Stop Flows"), "Stopped.")
	calls := r.core.made("POST /api/kill-switches/stop")
	has(t, calls[0].body, `"all":true`)
	has(t, calls[1].body, `"switches":["flows"]`)

	// A channel from before these commands allows none that changes something.
	in = r.input("telegram")
	in.Channels[0].Commands = []string{"status", "alerts", "oncall", "page", "containers", "run", "issues", "approvals"}
	old := r.connect(admin, in)
	r.link(old, admin)
	for _, text := range []string{"start web-1/shop", "stop web-1/shop", "logs web-1/shop", "deploy blog", "backup nightly", "killswitch all"} {
		has(t, r.say(old, text), "This channel does not allow")
	}
	has(t, r.say(old, "incident 12 resolve"), "does not allow changing incidents")
}

func TestShortcuts(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	in := r.input("slack")
	in.ConfirmIn = "chat"
	in.Channels[0].Commands = []string{"containers", "page", "status"}
	c := r.connect(admin, in)
	ch := c.Channels[0].ID
	r.link(c, admin)
	web, _ := r.servers()
	bounce := OwnCommand{ID: platform.ID(), Name: "bounce", Help: "Restart a container", Kind: "shortcut", Reply: "restart {container}", Rules: Rules{Channels: []string{ch}}, Inputs: []Input{{Name: "container", Type: "container", Required: true}}}
	cry := OwnCommand{ID: platform.ID(), Name: "cry", Help: "Page the shop", Kind: "shortcut", Reply: "page Shop {message}", Rules: Rules{Channels: []string{ch}}, Inputs: []Input{{Name: "message", Type: "text", Required: true}}}
	logs := OwnCommand{ID: platform.ID(), Name: "tail", Help: "A log", Kind: "shortcut", Reply: "logs {container}", Rules: Rules{Channels: []string{ch}}, Inputs: []Input{{Name: "container", Type: "container", Required: true}}}
	bad := func(edit func(*OwnCommand), want string) {
		t.Helper()
		x := bounce
		edit(&x)
		d := emptyConfig()
		d.Commands = []OwnCommand{x}
		has(t, string(r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{0, d}, 400)), want)
	}
	bad(func(x *OwnCommand) { x.Reply = "explode {container}" }, "explode")
	bad(func(x *OwnCommand) { x.Reply = "restart {other}" }, "other")
	bad(func(x *OwnCommand) { x.Reply = "" }, "built-in")
	d := emptyConfig()
	d.Commands = []OwnCommand{bounce, cry, logs}
	r.publish(admin, d)
	heard := r.say(c, "bounce web-1/shop")
	has(t, heard, "Restart the container shop on web-1", "yes:")
	r.press(c, "yes:"+strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0])
	if len(r.core.made("POST /api/environments/"+web+"/containers/abc123/restart")) != 1 {
		t.Fatal("the shortcut did not restart")
	}
	// A value stays a value, whatever is written in it.
	r.core.reply["GET /api/escalation-policies"] = []map[string]any{{"id": platform.ID(), "name": "Shop"}}
	has(t, r.say(c, "cry it is down {container} now"), "Paged Shop", "it is down {container} now")
	// It is no way around what the channel or a rule allows.
	has(t, r.say(c, "tail web-1/shop"), "This channel does not allow")
	d.BuiltIn = map[string]Rules{"restart": {Off: true}}
	r.publish(admin, d)
	has(t, r.say(c, "bounce web-1/shop"), "turned off")

	var out TryResult
	var link string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_links`).Scan(&link); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(r.web(admin, "", "POST", "/api/chatops/config/try", TryInput{Command: logs.ID, Link: link, Channel: ch}, 200), &out)
	if out.OK || !strings.Contains(fmt.Sprint(out), "Built-in command") {
		t.Fatal("trying a shortcut the channel refuses:", out)
	}
}

func TestLinkedRunbook(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("discord"))
	r.link(c, admin)
	open := alerts.Alert{ID: 41, Level: "critical", Title: "Disk space is low", Environment: "web-01", EnvironmentID: "env-1", StartedAt: r.now}
	r.core.reply["GET /api/alerts"] = []alerts.Alert{open}
	r.core.reply["POST /api/runbooks/"+runbookID+"/runs"] = map[string]any{"id": "run-1"}
	linked := runbookID
	r.m.RunbookFor = func(context.Context, alerts.Alert) string { return linked }
	post := func() string {
		t.Helper()
		r.chat.take()
		if err := r.m.PostAlert(r.ctx, c.Channels[0].ID, alerts.Notification{Event: "open", Alert: open}); err != nil {
			t.Fatal(err)
		}
		return r.heard()
	}
	has(t, post(), "Start Runbook", "book:"+runbookID+":41")
	has(t, r.press(c, "book:"+runbookID+":41"), "Runbook Started")
	// A button whose link is gone, or that names another Runbook.
	has(t, r.press(c, "book:"+platform.ID()+":41"), "Not")
	linked = ""
	lacks(t, post(), "Start Runbook")
	r.press(c, "book:"+runbookID+":41")
	if n := len(r.core.made("POST /api/runbooks/" + runbookID + "/runs")); n != 1 {
		t.Fatal("Runbooks started:", n)
	}
}

// TestChartImage writes the chart where CHART_OUT says, to look at.
func TestChartImage(t *testing.T) {
	p := sampleChart(time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC), time.UTC)
	if _, err := png.Decode(bytes.NewReader(p.PNG)); err != nil || len(p.PNG) > 100_000 || !strings.Contains(p.Alt, "now ") {
		t.Fatal(len(p.PNG), p.Alt, err)
	}
	if path := os.Getenv("CHART_OUT"); path != "" {
		if err := os.WriteFile(path, p.PNG, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
