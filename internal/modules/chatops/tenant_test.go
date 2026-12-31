package chatops

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// A customer shapes the bot of their own tenant: commands that stay within
// what a tenant has, designs, rules and posts about its servers.
func TestTenantBot(t *testing.T) {
	r := newRig(t)
	owner, member, staff := r.user("olive", "viewer"), r.user("milo", "viewer"), r.user("root", "admin")
	server := platform.ID()
	r.core.reply["GET /api/tenant/servers"] = []map[string]any{{"id": server, "name": "shared-1", "online": true}, {"id": platform.ID(), "name": "shared-2", "online": false}}
	r.core.reply["GET /api/tenant/servers/"+server+"/containers"] = []map[string]any{{"id": "c1", "name": "shop", "state": "running"}}
	in := r.input("discord")
	var c Connection
	if err := json.Unmarshal(r.web(owner, "owner", "POST", "/api/chatops/connections", in, 201), &c); err != nil {
		t.Fatal(err)
	}
	read := func() (v ConfigView) {
		_ = json.Unmarshal(r.web(owner, "admin", "GET", "/api/chatops/config", nil, 200), &v)
		return v
	}
	v := read()
	names := []string{}
	for _, x := range v.BuiltIn {
		names = append(names, x.Name)
	}
	if !slices.Equal(names, []string{"status", "restart", "start", "stop"}) {
		t.Fatal("built in:", names)
	}
	ch := []string{c.Channels[0].ID}
	d := emptyConfig()
	d.Commands = []OwnCommand{
		{ID: platform.ID(), Name: "hours", Help: "When we are open", Kind: "reply", Reply: "9 to 5", Rules: Rules{Channels: ch}},
		{ID: platform.ID(), Name: "bounce", Help: "Restart something", Kind: "shortcut", Reply: "restart {what}", Inputs: []Input{{Name: "what", Type: "container", Required: true}}, Rules: Rules{Channels: ch}},
	}
	d.BuiltIn = map[string]Rules{"stop": {Off: true}}
	d.Messages = map[string]Design{"answer": {Title: "Acme: {{.title}}", Text: "{{.body}}"}}
	refused := func(want string, edit func(*Config)) {
		t.Helper()
		b, _ := json.Marshal(d)
		var x Config
		_ = json.Unmarshal(b, &x)
		edit(&x)
		has(t, string(r.web(owner, "owner", "PUT", "/api/chatops/config", ConfigInput{read().Version, x}, 400)), want)
	}
	refused("saved reply or run", func(x *Config) { x.Commands[0].Kind, x.Commands[0].Target = "action", platform.ID() })
	refused("not available here", func(x *Config) { x.Commands[1].Reply = "deploy {what}" })
	refused("not websites", func(x *Config) { x.Commands[1].Inputs[0].Type = "website" })
	refused("groups", func(x *Config) { x.Commands[0].Group = platform.ID() })
	refused("groups", func(x *Config) { x.BuiltIn = map[string]Rules{"stop": {Group: platform.ID()}} })
	refused("not a command here", func(x *Config) { x.BuiltIn = map[string]Rules{"alerts": {Off: true}} })
	refused("no alerts", func(x *Config) { x.Messages = map[string]Design{"alert": {}} })
	refused("public status", func(x *Config) { x.Public = PublicCommand{On: true, Page: platform.ID()} })
	r.web(member, "operator", "PUT", "/api/chatops/config", ConfigInput{read().Version, d}, 403)
	r.web(owner, "owner", "PUT", "/api/chatops/config", ConfigInput{read().Version, d}, 200)
	r.web(owner, "owner", "POST", "/api/chatops/config/publish", ConfigVersionInput{read().Version}, 200)
	if len(r.panel(staff).Published.Commands) != 0 {
		t.Fatal("a tenant's commands are the platform's too")
	}

	var code Code
	_ = json.Unmarshal(r.web(member, "operator", "POST", "/api/chatops/links/code", CodeInput{ConnectionID: c.ID}, 201), &code)
	has(t, r.say(c, "link "+code.Code), "now acts as milo")
	has(t, r.say(c, "hours"), "9 to 5")
	has(t, r.say(c, "status"), "Acme: Status")
	has(t, r.say(c, "stop shared-1/shop"), "turned off")
	has(t, r.say(c, "bounce shared-1/shop"), "Restart the container shop on shared-1.", "Confirm")

	// The tenant's posts show its servers, read as whoever saved them.
	post := PostingInput{PostingSpec: PostingSpec{Kind: "board", Name: "Our Servers", Channel: ch[0], Enabled: true, Every: 1, Parts: []string{"servers"}}}
	bad := post
	bad.Parts = []string{"servers", "alerts"}
	r.web(owner, "owner", "POST", "/api/chatops/posts", bad, 400)
	bad.Kind, bad.Severity, bad.Parts = "room", 4, []string{"status"}
	r.web(owner, "owner", "POST", "/api/chatops/posts", bad, 400)
	r.web(staff, "", "POST", "/api/chatops/posts", post, 404)
	has(t, string(r.web(owner, "owner", "POST", "/api/chatops/posts/preview", post.PostingSpec, 200)), "1 of 2 online")
	r.web(owner, "owner", "POST", "/api/chatops/posts", post, 201)
	r.chat.take()
	r.due()
	has(t, r.heard(), "Our Servers", "shared-2")
	for _, x := range r.core.made("GET /api/tenant/servers") {
		if x.tenant != 2 {
			t.Fatal("read in tenant", x.tenant)
		}
	}
	if strings.Contains(string(r.web(staff, "", "GET", "/api/chatops/posts", nil, 200)), "Our Servers") {
		t.Fatal("a tenant's post is the platform's too")
	}
	// Nothing is posted for a tenant that is not active.
	if _, err := r.m.DB.Exec(tenant.AsPlatform(r.ctx), `UPDATE tenants SET status='suspended' WHERE id=2`); err != nil {
		t.Fatal(err)
	}
	r.now = r.now.Add(10 * time.Minute)
	r.due()
	if got := r.heard(); got != "" {
		t.Fatal("posted for a suspended tenant:", got)
	}
}
