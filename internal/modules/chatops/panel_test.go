package chatops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

const (
	actionID  = "11111111-1111-4111-8111-111111111111"
	flowID    = "22222222-2222-4222-8222-222222222222"
	groupID   = "33333333-3333-4333-8333-333333333333"
	runbookID = "44444444-4444-4444-8444-444444444444"
)

func (r *rig) panel(u platform.User) ConfigView {
	r.t.Helper()
	var v ConfigView
	if err := json.Unmarshal(r.web(u, "", "GET", "/api/chatops/config", nil, 200), &v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

// publish saves a draft and publishes it.
func (r *rig) publish(u platform.User, draft Config) ConfigView {
	r.t.Helper()
	var v ConfigView
	b := r.web(u, "", "PUT", "/api/chatops/config", ConfigInput{r.panel(u).Version, draft}, 200)
	if err := json.Unmarshal(b, &v); err != nil {
		r.t.Fatal(err)
	}
	if err := json.Unmarshal(r.web(u, "", "POST", "/api/chatops/config/publish", ConfigVersionInput{v.Version}, 200), &v); err != nil {
		r.t.Fatal(err)
	}
	return v
}

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(q *http.Request) (*http.Response, error) { return f(q) }

func deploy(channels ...string) OwnCommand {
	return OwnCommand{ID: platform.ID(), Name: "deploy", Help: "Deploy a site", Kind: "action", Target: actionID, Inputs: []Input{
		{Name: "site", Type: "website", Required: true, Field: "siteId", SendID: true},
		{Name: "branch", Type: "text", Default: "main"},
		{Name: "count", Type: "number"},
		{Name: "drain", Type: "boolean"},
	}, Rules: Rules{Channels: channels}}
}

func (r *rig) things() {
	r.core.reply["GET /api/actions"] = []map[string]any{{"id": actionID, "name": "Deploy Website", "version": 7}}
	r.core.reply["GET /api/flows"] = []map[string]any{{"id": flowID, "name": "Disk Cleanup", "version": 2, "access": "run"}}
	r.core.reply["GET /api/websites/sites"] = []map[string]any{{"id": "site-1", "name": "example.com"}, {"id": "site-2", "name": "shop.example.org"}}
	r.core.reply["POST /api/actions/"+actionID+"/run"] = map[string]any{"id": "job-1"}
	r.core.reply["POST /api/flows/"+flowID+"/run"] = map[string]any{"id": "job-2"}
}

func TestPanelDocument(t *testing.T) {
	r := newRig(t)
	admin, viewer := r.user("ann", "admin"), r.user("vic", "viewer")
	c := r.connect(admin, r.input("discord"))
	ch := c.Channels[0].ID
	r.web(viewer, "", "GET", "/api/chatops/config", nil, 403)
	r.web(viewer, "operator", "GET", "/api/chatops/config", nil, 403)
	v := r.panel(admin)
	if len(v.Changes) != 0 || len(v.BuiltIn) != len(specs) {
		t.Fatal("a new panel:", v)
	}
	bad := func(edit func(*Config), want string) {
		t.Helper()
		d := emptyConfig()
		d.Commands = []OwnCommand{deploy(ch)}
		edit(&d)
		has(t, string(r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{0, d}, 400)), want)
	}
	bad(func(d *Config) { d.Commands[0].Name = "Deploy!" }, "small letters")
	bad(func(d *Config) { d.Commands[0].Name = "status" }, "built-in")
	bad(func(d *Config) { d.Commands[0].Name = "wmi" }, "built-in")
	bad(func(d *Config) { d.Commands[0].Target = "" }, "choose what it runs")
	bad(func(d *Config) { d.Commands[0].Kind = "shell" }, "kind is")
	bad(func(d *Config) { d.Commands[0].Inputs[2].Default = "many" }, "default of count")
	bad(func(d *Config) { d.Commands[0].Inputs[1].Name = "site" }, "used once")
	bad(func(d *Config) { d.Commands[0].Wait = 7200 }, "up to an hour")
	bad(func(d *Config) { d.Commands = append(d.Commands, deploy(ch)) }, "twice")
	bad(func(d *Config) { d.BuiltIn["status"] = Rules{Confirm: "chat"} }, "no confirmation")
	bad(func(d *Config) { d.Messages["alert"] = Design{Title: "{{.title"} }, "mistake")
	bad(func(d *Config) { d.Messages["alert"] = Design{Color: "pink"} }, "color is")
	bad(func(d *Config) {
		d.Messages["alert"] = Design{Buttons: []DesignButton{{Kind: "command", Label: "X", Target: platform.ID()}}}
	}, "not there any more")
	bad(func(d *Config) { d.Defaults.TimeZone = "Toronto" }, "time zone")

	d := emptyConfig()
	d.Commands = []OwnCommand{deploy(ch)}
	r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{0, d}, 200)
	r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{0, d}, 409)
	v = r.panel(admin)
	if len(v.Changes) != 1 || v.Changes[0].Name != "/deploy" || v.Changes[0].What != "added" || len(v.Published.Commands) != 0 {
		t.Fatal("a draft:", v.Changes)
	}
	r.recent = false
	r.web(admin, "", "POST", "/api/chatops/config/publish", ConfigVersionInput{v.Version}, 403)
	r.recent = true
	r.chat.take()
	r.web(admin, "", "POST", "/api/chatops/config/publish", ConfigVersionInput{v.Version}, 200)
	// Discord hears of the command, with its inputs and their types, beside its own
	// and the message menu's.
	sent := r.chat.take()
	if len(sent) != 1 || sent[0].method != "PUT" || len(sent[0].list) != 3 {
		t.Fatal("registered:", sent)
	}
	b, _ := json.Marshal(sent[0].list[1])
	has(t, string(b), `"name":"deploy"`, `"type":10`, `"type":5`, `"required":true`)
	// Another version, then back to the first.
	v = r.panel(admin)
	next := emptyConfig()
	r.publish(admin, next)
	var versions []ConfigVersion
	_ = json.Unmarshal(r.web(admin, "", "GET", "/api/chatops/config/versions", nil, 200), &versions)
	if len(versions) != 2 || versions[0].Changes[0].What != "removed" {
		t.Fatal("versions:", versions)
	}
	r.web(admin, "", "POST", "/api/chatops/config/versions/1/restore", ConfigVersionInput{r.panel(admin).Version}, 200)
	if v = r.panel(admin); len(v.Draft.Commands) != 1 || len(v.Published.Commands) != 0 {
		t.Fatal("restored:", v)
	}
	r.web(admin, "", "POST", "/api/chatops/config/versions/9/restore", ConfigVersionInput{v.Version}, 404)
	r.web(admin, "", "POST", "/api/chatops/config/discard", ConfigVersionInput{v.Version}, 200)
	if v = r.panel(admin); len(v.Changes) != 0 {
		t.Fatal("discarded:", v.Changes)
	}
	r.web(admin, "", "POST", "/api/chatops/config/publish", ConfigVersionInput{v.Version}, 409)
}

// TestUpgrade: a database from before the control panel gets its tables.
func TestUpgrade(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("slack"))
	if _, err := r.m.DB.Exec(r.ctx, `DROP TABLE chatops_config,chatops_config_versions,chatops_runs,chatops_rooms,chatops_postings; ALTER TABLE chatops_links DROP COLUMN notify,DROP COLUMN direct,DROP COLUMN told,DROP COLUMN told_problem,DROP COLUMN asked,DROP COLUMN asked_channel,DROP COLUMN asked_at; ALTER TABLE chatops_connections DROP COLUMN dial_out,DROP COLUMN dial_state,DROP COLUMN dial_problem,DROP COLUMN dial_at; DELETE FROM module_migrations WHERE module='chatops' AND version>1;
 ALTER TABLE chatops_requests DROP CONSTRAINT chatops_requests_confirm_in_check; ALTER TABLE chatops_requests ADD CONSTRAINT chatops_requests_confirm_in_check CHECK(confirm_in IN ('app','chat'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := New(r.ctx, r.m.DB, r.m.Vault); err != nil {
		t.Fatal(err)
	}
	r.link(c, admin)
	if v := r.panel(admin); v.Version != 0 || len(v.Draft.Commands) != 0 {
		t.Fatal("after the upgrade:", v)
	}
}

func TestOwnCommands(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	in := r.input("slack")
	in.ConfirmIn = "chat"
	c := r.connect(admin, in)
	ch := c.Channels[0].ID
	r.link(c, admin)
	rules := OwnCommand{ID: platform.ID(), Name: "rules", Help: "On-Call Rules", Kind: "reply", Reply: "Page for anything customers see.\nAll else waits.", Rules: Rules{Channels: []string{ch}, Answer: "channel", Wait: 60}}
	flow := OwnCommand{ID: platform.ID(), Name: "clean-up", Help: "Free disk space", Kind: "flow", Target: flowID, Rules: Rules{Channels: []string{ch}}, Inputs: []Input{{Name: "level", Type: "choice", Choices: []string{"Light", "Deep"}, Required: true}}}
	hidden := OwnCommand{ID: platform.ID(), Name: "elsewhere", Help: "Not here", Kind: "reply", Reply: "x", Rules: Rules{Channels: []string{platform.ID()}}}
	off := OwnCommand{ID: platform.ID(), Name: "later", Help: "Off", Kind: "action", Rules: Rules{Off: true}}
	d := emptyConfig()
	d.Commands = []OwnCommand{deploy(ch), rules, flow, hidden, off}
	r.publish(admin, d)
	r.chat.take()

	has(t, r.say(c, "help"), "deploy: Deploy a site", "rules: On-Call Rules")
	// A saved reply everyone sees: posted to the channel, and the person is
	// told.
	r.chat.take()
	heard := r.say(c, "rules")
	has(t, heard, "Page for anything customers see.", "Asked by ann with /rules", "The answer is in the channel.")
	has(t, r.say(c, "rules"), "used a moment ago")
	r.now = r.now.Add(61 * time.Second)
	has(t, r.say(c, "rules"), "All else waits.")
	has(t, r.say(c, "elsewhere"), "does not allow /elsewhere")
	has(t, r.say(c, "later"), "turned off")

	has(t, r.say(c, "deploy"), `"callback_id":"own:`+d.Commands[0].ID, `"value":"shop.example.org"`)
	has(t, r.say(c, "deploy nowhere.example"), "No website you may see")
	has(t, r.say(c, "deploy example.com main lots"), "count is a number")
	r.now = r.now.Add(2 * time.Minute)
	heard = r.say(c, "deploy example.com branch=secret-branch 3 yes")
	has(t, heard, "Run the Action Deploy Website with site example.com, branch, count, drain yes")
	if strings.Contains(heard, "secret-branch") {
		t.Fatal("a text value is repeated:", heard)
	}
	id := strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0]
	has(t, r.press(c, "yes:"+id), "Started Deploy Website")
	calls := r.core.made("POST /api/actions/" + actionID + "/run")
	if len(calls) != 1 || calls[0].who != "ann" {
		t.Fatal("runs:", calls)
	}
	var body struct {
		Version   int
		Arguments map[string]any
	}
	_ = json.Unmarshal([]byte(calls[0].body), &body)
	if fmt.Sprint(body) != "{7 map[branch:secret-branch count:3 drain:true siteId:site-1]}" {
		t.Fatal("the run's values:", body)
	}
	if r.count(`SELECT count(*) FROM chatops_activity WHERE command LIKE '%secret-branch%' OR detail LIKE '%secret-branch%'`) != 0 {
		t.Fatal("a value is in the activity")
	}
	has(t, r.say(c, "clean-up medium"), "level is one of Light, Deep")
	heard = r.say(c, "clean_up deep")
	id = strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0]
	// A command changed while it waits is not run.
	flow.Off = true
	d.Commands[2] = flow
	r.publish(admin, d)
	r.chat.take()
	has(t, r.press(c, "yes:"+id), "turned off")
	if len(r.core.made("POST /api/flows/"+flowID+"/run")) != 0 {
		t.Fatal("a Flow turned off was run")
	}

	// Slack's own slash commands, and a group.
	d.Commands[1].Group, d.Commands[1].Wait = groupID, 0
	r.publish(admin, d)
	r.chat.take()
	has(t, r.say(c, "rules"), "members of a certain group")
	r.m.InGroup = func(_ context.Context, user, group string) bool { return user == admin.ID && group == groupID }
	has(t, r.say(c, "rules"), "The answer is in the channel.")
	r.m.InGroup = nil
	d.Commands[1].Group = ""
	r.publish(admin, d)
	has(t, r.say(c, "\x00/rules"), "The answer is in the channel.")
}

func TestSecondPerson(t *testing.T) {
	r := newRig(t)
	r.things()
	admin, op, viewer := r.user("ann", "admin"), r.user("bob", "operator"), r.user("vic", "viewer")
	c := r.connect(admin, r.input("slack"))
	ch := c.Channels[0].ID
	r.link(c, admin)
	for name, u := range map[string]platform.User{"U0BOB": op, "U0VIC": viewer} {
		if _, err := r.m.DB.Exec(r.ctx, `INSERT INTO chatops_links(tenant_id,id,connection_id,chat_user,user_id) VALUES(1,$1,$2,$3,$4)`, platform.ID(), c.ID, name, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	x := deploy(ch)
	x.Confirm, x.Answer = "second", "channel"
	d := emptyConfig()
	d.Commands = []OwnCommand{x}
	r.publish(admin, d)
	r.chat.take()
	press := func(user, value string) string {
		r.deliver(r.request(c, message{user: user, value: value}), 200)
		r.m.Wait()
		return r.heard()
	}
	ask := func() string {
		heard := r.say(c, "deploy example.com")
		has(t, heard, "Asked by ann. Another person has to confirm it")
		return strings.SplitN(strings.SplitN(heard, "yes:", 2)[1], `"`, 2)[0]
	}
	id := ask()
	has(t, press("", "yes:"+id), "Another person has to confirm this.")
	has(t, press("U0VIC", "yes:"+id), "do not have permission")
	has(t, string(r.web(admin, "", "POST", "/api/chatops/requests/"+id+"/confirm", nil, 403)), "Another person")
	run := "POST /api/actions/" + actionID + "/run"
	if len(r.core.made(run)) != 0 {
		t.Fatal("run without a second person")
	}
	has(t, press("U0BOB", "yes:"+id), "Started Deploy Website", "confirmed by bob")
	if got := r.core.made(run); len(got) != 1 || got[0].who != "ann" {
		t.Fatal("runs as who asked:", got)
	}
	has(t, press("U0BOB", "yes:"+id), "Nothing is waiting")
	has(t, press("U0BOB", "no:"+ask()), "Cancelled by bob")
	if len(r.core.made(run)) != 1 {
		t.Fatal("run after a cancel")
	}
}

func TestSlashCommands(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	discord, telegram := r.connect(admin, r.input("discord")), r.connect(admin, r.input("telegram"))
	r.link(discord, admin)
	r.link(telegram, admin)
	d := emptyConfig()
	x := deploy(discord.Channels[0].ID, telegram.Channels[0].ID)
	x.Name = "deploy-site"
	d.Commands = []OwnCommand{x}
	d.Defaults.TimeZone = "America/Toronto"
	r.publish(admin, d)
	registered := ""
	for _, x := range r.chat.take() {
		registered += fmt.Sprint(x.body, x.list)
	}
	has(t, registered, "command:deploy_site", "name:deploy-site")
	r.deliver(r.request(telegram, message{text: "\x00/deploy_site example.com"}), 200)
	r.m.Wait()
	has(t, r.heard(), "Run the Action Deploy Website with site example.com, branch")
	has(t, r.say(discord, "\x00/deploy-site site=example.com branch=dev"), "Run the Action Deploy Website with site example.com, branch")
	has(t, r.say(discord, "\x00/gone"), "not a command")
	// Another bot's command is not answered.
	r.deliver(r.request(telegram, message{text: "\x00/weather"}), 200)
	r.m.Wait()
	if got := r.chat.take(); len(got) != 0 {
		t.Fatal("another bot's command was answered:", got)
	}
}

func TestBuiltInRules(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("slack"))
	r.link(c, admin)
	d := emptyConfig()
	d.BuiltIn = map[string]Rules{"status": {Off: true}, "alerts": {Answer: "channel"}, "oncall": {Channels: []string{platform.ID()}}, "issue": {Group: groupID}}
	r.publish(admin, d)
	r.chat.take()
	has(t, r.say(c, "status"), "turned off")
	has(t, r.say(c, "alerts"), "The answer is in the channel.", "Asked by ann with alerts")
	has(t, r.say(c, "oncall"), "does not allow oncall")
	has(t, r.say(c, "issue OPS Broken"), "members of a certain group")
	if got := r.say(c, "help"); strings.Contains(got, "oncall:") || strings.Contains(got, "status [") {
		t.Fatal("help lists what is off:", got)
	}
}

func TestDesigns(t *testing.T) {
	r := newRig(t)
	r.things()
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("discord"))
	ch := c.Channels[0].ID
	r.link(c, admin)
	r.core.reply["GET /api/runbooks"] = []any{}
	r.core.reply["POST /api/runbooks/"+runbookID+"/runs"] = map[string]any{"id": "run-1"}
	open := alerts.Alert{ID: 41, Level: "critical", Title: "Disk space is low", Message: "/var is 91% full", Environment: "web-01", EnvironmentID: "env-1", StartedAt: r.now}
	r.core.reply["GET /api/alerts"] = []alerts.Alert{open}
	x := OwnCommand{ID: platform.ID(), Name: "cleanup", Help: "Free disk space", Kind: "flow", Target: flowID, Rules: Rules{Channels: []string{ch}}, Inputs: []Input{{Name: "server", Type: "server", Required: true}}}
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "env-1", "name": "web-01"}}
	d := emptyConfig()
	d.Commands = []OwnCommand{x}
	d.Messages["alert"] = Design{Title: "{{.title}} on {{.subject.name}}", Text: "{{.body}}", Color: "red", Show: []string{"server", "level"}, Buttons: []DesignButton{{Kind: "ack"}, {Kind: "command", Label: "Run Cleanup", Target: x.ID}, {Kind: "runbook", Label: "Start Runbook", Target: runbookID}}}
	d.Messages["confirm"] = Design{Title: "Sure?", Text: "Think first.", Color: "amber"}
	r.publish(admin, d)
	r.chat.take()
	if err := r.m.PostAlert(r.ctx, ch, alerts.Notification{Event: "open", Alert: open}); err != nil {
		t.Fatal(err)
	}
	heard := r.heard()
	has(t, heard, "Disk space is low on web-01", `"color":14300`, "Critical", "Run Cleanup", "Start Runbook", "Acknowledge")
	if strings.Contains(heard, "Resolve") {
		t.Fatal("a button the design leaves out:", heard)
	}
	// The button's command takes the alert's server; what is confirmed is
	// always said, whatever the design says.
	has(t, r.press(c, "own:"+x.ID+":41"), "Sure?", "Think first.", "Run the Flow Disk Cleanup with server web-01")
	has(t, r.press(c, "book:"+runbookID+":41"), "Runbook Started")
	if got := r.core.made("POST /api/runbooks/" + runbookID + "/runs"); len(got) != 1 || !strings.Contains(got[0].body, `"subjectId":"env-1"`) {
		t.Fatal("runbook:", got)
	}
	has(t, r.press(c, "book:"+platform.ID()+":41"), "taken away")
	has(t, r.press(c, "own:"+platform.ID()+":41"), "taken away")

	// A design the platform refuses does not cost the alert.
	open.ID = 42
	n := 0
	r.m.Client = &http.Client{Transport: tripper(func(q *http.Request) (*http.Response, error) {
		if n++; n == 1 {
			return &http.Response{StatusCode: 400, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("no")), Request: q}, nil
		}
		return http.DefaultTransport.RoundTrip(q)
	})}
	if err := r.m.PostAlert(r.ctx, ch, alerts.Notification{Event: "open", Alert: open}); err != nil {
		t.Fatal(err)
	}
	has(t, r.heard(), "Critical: Disk space is low")
	r.web(admin, "", "POST", "/api/chatops/config/test", DesignTest{c.ID, ch, "alert", d.Messages["alert"]}, 200)
	has(t, r.heard(), "example-server", "test from the Message Designer")
	r.web(admin, "", "POST", "/api/chatops/config/test", DesignTest{c.ID, platform.ID(), "alert", d.Messages["alert"]}, 400)

	// A template that fails leaves the standard text.
	bad := Config{Messages: map[string]Design{"answer": {Title: `{{index .nothing 4}}`, Color: "red"}}}
	if got := bad.dress("answer", Message{Title: "Status"}, map[string]any{}); got.Title != "Status" {
		t.Fatal("a failing design:", got)
	}
}

func TestTryItAs(t *testing.T) {
	r := newRig(t)
	r.things()
	admin, op := r.user("ann", "admin"), r.user("bob", "operator")
	c := r.connect(admin, r.input("slack"))
	ch := c.Channels[0].ID
	r.link(c, op)
	var link string
	if err := r.m.DB.QueryRow(r.ctx, `SELECT id::text FROM chatops_links`).Scan(&link); err != nil {
		t.Fatal(err)
	}
	x := deploy(ch)
	d := emptyConfig()
	d.Commands = []OwnCommand{x}
	r.web(admin, "", "PUT", "/api/chatops/config", ConfigInput{0, d}, 200)
	try := func(command string, values map[string]string) TryResult {
		t.Helper()
		var out TryResult
		_ = json.Unmarshal(r.web(admin, "", "POST", "/api/chatops/config/try", TryInput{command, link, ch, values}, 200), &out)
		return out
	}
	if got := try(x.ID, map[string]string{"site": "example.com"}); !got.OK || len(got.Steps) != 5 {
		t.Fatal("may run:", got)
	}
	if got := try(x.ID, map[string]string{"site": "none"}); got.OK {
		t.Fatal("a wrong input:", got)
	}
	if got := try("status", nil); !got.OK {
		t.Fatal("a built-in one:", got)
	}
	r.core.reply["GET /api/actions"] = []any{}
	if got := try(x.ID, nil); got.OK || !strings.Contains(got.Steps[3].Message, "may not run it") {
		t.Fatal("without permission:", got)
	}
	if len(r.core.made("POST /api/actions/"+actionID+"/run")) != 0 {
		t.Fatal("trying ran something")
	}
	r.web(op, "", "POST", "/api/chatops/config/try", TryInput{x.ID, link, ch, nil}, 403)
}
