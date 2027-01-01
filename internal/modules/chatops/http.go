package chatops

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Bot tokens and signing secrets are write-only.
var _ = platform.AuditSecrets("POST /api/chatops/connections", "secrets.*")
var _ = platform.AuditSecrets("PUT /api/chatops/connections/{id}", "secrets.*")

// Register adds the module's routes. Everyone signed in links their own
// chat account and confirms their own commands; administrators (inside a
// tenant, its Owners and Admins) manage the connections.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/chatops", m.overview)
	mux.HandleFunc("GET /api/chatops/activity", m.activity)
	mux.HandleFunc("POST /api/chatops/connections", m.save)
	mux.HandleFunc("PUT /api/chatops/connections/{id}", m.save)
	mux.HandleFunc("DELETE /api/chatops/connections/{id}", m.remove)
	mux.HandleFunc("POST /api/chatops/connections/{id}/register", m.register)
	mux.HandleFunc("POST /api/chatops/connections/{id}/test", m.test)
	mux.HandleFunc("GET /api/chatops/connections/{id}/teams-app", m.teamsApp)
	mux.HandleFunc("GET /api/chatops/config", m.readConfig)
	mux.HandleFunc("PUT /api/chatops/config", m.saveDraft)
	mux.HandleFunc("POST /api/chatops/config/discard", m.discardDraft)
	mux.HandleFunc("POST /api/chatops/config/publish", m.publishConfig)
	mux.HandleFunc("GET /api/chatops/config/versions", m.configVersions)
	mux.HandleFunc("POST /api/chatops/config/versions/{number}/restore", m.restoreConfig)
	mux.HandleFunc("POST /api/chatops/config/try", m.tryCommand)
	mux.HandleFunc("GET /api/chatops/roles", m.roles)
	mux.HandleFunc("POST /api/chatops/config/test", m.testDesign)
	mux.HandleFunc("GET /api/chatops/posts", m.listPostings)
	mux.HandleFunc("POST /api/chatops/posts", m.savePosting)
	mux.HandleFunc("POST /api/chatops/posts/preview", m.previewPosting)
	mux.HandleFunc("PUT /api/chatops/posts/{id}", m.savePosting)
	mux.HandleFunc("DELETE /api/chatops/posts/{id}", m.removePosting)
	mux.HandleFunc("POST /api/chatops/posts/{id}/send", m.sendNow)
	mux.HandleFunc("PUT /api/chatops/links/{id}/notify", m.setNotify)
	mux.HandleFunc("POST /api/chatops/links/code", m.newCode)
	mux.HandleFunc("DELETE /api/chatops/links/{id}", m.unlink)
	mux.HandleFunc("POST /api/chatops/requests/{id}/confirm", m.confirmRequest)
	mux.HandleFunc("POST /api/chatops/requests/{id}/cancel", m.cancelRequest)
}

func manages(ctx context.Context, u platform.User) bool {
	if inTenant(ctx) {
		role := tenant.Role(ctx)
		return role == "owner" || role == "admin"
	}
	return u.Role == "admin"
}

func (m *Module) manager(w http.ResponseWriter, r *http.Request) bool {
	if !manages(r.Context(), platform.CurrentUser(r)) {
		platform.Error(w, 403, "Only administrators manage chat connections")
		return false
	}
	return true
}

// LinkedAccount is a chat account that acts as a person.
type LinkedAccount struct {
	ID         string     `json:"id"`
	Connection string     `json:"connection"`
	Provider   string     `json:"provider"`
	ChatUser   string     `json:"chatUser"`
	ChatName   string     `json:"chatName"`
	Username   string     `json:"username"`
	Mine       bool       `json:"mine"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	// Notify are the notices the bot sends the person privately, and Problem
	// why the last one did not arrive. Others do not see them.
	Notify  []string `json:"notify"`
	Problem string   `json:"problem"`
}

// ProviderInfo describes a platform's fields for the form.
type ProviderInfo struct {
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Settings []string `json:"settings"`
	Secrets  []string `json:"secrets"`
	// AppOnly says that the platform does not prove who sent a command, so
	// changes are always confirmed in the app.
	AppOnly bool `json:"appOnly"`
	// Dials says that Core can connect to the platform itself, with
	// DialSettings and DialSecrets in place of the others.
	Dials        bool     `json:"dials"`
	DialSettings []string `json:"dialSettings"`
	DialSecrets  []string `json:"dialSecrets"`
}

// Overview is the ChatOps page.
type Overview struct {
	// Manage says whether the caller manages connections; without it,
	// connections carry only their ID, name and provider.
	Manage      bool            `json:"manage"`
	Connections []Connection    `json:"connections"`
	Links       []LinkedAccount `json:"links"`
	Requests    []Request       `json:"requests"`
	Providers   []ProviderInfo  `json:"providers"`
	// Groups are the command groups available here.
	Groups []string `json:"groups"`
	// Base is Core's public address, empty when it is not set.
	Base string `json:"base"`
	// Stats count today's commands, for those who manage connections.
	Stats *Stats `json:"stats,omitempty"`
	// Unknown are words people sent that are no command, for those who manage
	// connections.
	Unknown []UnknownWord `json:"unknown"`
}

// UnknownWord is a word of the last two weeks that is no command.
type UnknownWord struct {
	Word   string `json:"word"`
	People int    `json:"people"`
	Times  int    `json:"times"`
}

// Stats are the commands from chat since midnight, in the time zone of
// messages.
type Stats struct {
	Commands int `json:"commands"`
	Refused  int `json:"refused"`
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	out := Overview{Manage: manages(ctx, u), Connections: []Connection{}, Providers: []ProviderInfo{}, Groups: []string{}, Base: m.base(ctx), Unknown: []UnknownWord{}}
	list, err := m.connections(ctx, `tenant_id=$1`, tenantOf(ctx))
	if err == nil {
		for _, c := range list {
			if !out.Manage {
				if !c.Enabled {
					continue
				}
				c = Connection{ID: c.ID, Name: c.Name, Provider: c.Provider, Enabled: true, Settings: map[string]string{}, Configured: []string{}, Addresses: []string{}, Channels: []Channel{}, CreatedAt: c.CreatedAt}
			}
			out.Connections = append(out.Connections, c)
		}
		out.Links, err = m.links(ctx, u.ID, out.Manage)
	}
	if err == nil {
		out.Requests, err = m.waiting(ctx, u.ID)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	for _, name := range []string{"discord", "slack", "teams", "googlechat", "telegram", "matrix", "mattermost"} {
		p := providers[name]
		out.Providers = append(out.Providers, ProviderInfo{Name: p.Name, Label: p.Label, Settings: slices.Clone(append([]string{}, p.Settings...)), Secrets: slices.Clone(p.Secrets), AppOnly: p.AppOnly,
			Dials: p.Dial != nil, DialSettings: append([]string{}, p.DialSettings...), DialSecrets: append([]string{}, p.DialSecrets...)})
	}
	if out.Manage {
		cfg, _ := m.config(ctx)
		now := m.now().In(cfg.zone())
		out.Stats = &Stats{}
		if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE outcome='refused') FROM chatops_activity WHERE tenant_id=$1 AND at>=$2`, tenantOf(ctx),
			time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())).Scan(&out.Stats.Commands, &out.Stats.Refused); err != nil {
			fail(w, r, err)
			return
		}
		if out.Unknown, err = m.unknownWords(ctx, cfg); err != nil {
			fail(w, r, err)
			return
		}
	}
	s := &session{m: m, c: Connection{tenant: tenant.Of(ctx)}}
	for _, g := range Groups {
		if slices.ContainsFunc(specs, func(x spec) bool { return x.group == g && s.offered(x) }) {
			out.Groups = append(out.Groups, g)
		}
	}
	platform.JSON(w, 200, out)
}

// unknownWords are what linked people tried that no command is called, unless
// one was made since.
func (m *Module) unknownWords(ctx context.Context, cfg Config) ([]UnknownWord, error) {
	rows, err := m.DB.Query(ctx, `SELECT command,count(DISTINCT chat_user)::int,count(*)::int FROM chatops_activity WHERE tenant_id=$1 AND at>=$2 AND outcome='refused' AND detail=$3 AND command<>'unknown command' GROUP BY command ORDER BY 2 DESC,3 DESC,1 LIMIT 20`,
		tenantOf(ctx), m.now().Add(-14*24*time.Hour), notACommand)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[UnknownWord])
	out := []UnknownWord{}
	for _, x := range list {
		_, builtIn := specOf(x.Word)
		if _, own := cfg.own(x.Word); !own && !builtIn && len(out) < 5 {
			out = append(out, x)
		}
	}
	return out, err
}

func (m *Module) links(ctx context.Context, user string, all bool) ([]LinkedAccount, error) {
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,c.name,c.provider,l.chat_user,l.chat_name,u.username,l.user_id::text=$2,l.created_at,l.last_used_at,l.notify,l.told_problem FROM chatops_links l
 JOIN chatops_connections c ON c.id=l.connection_id JOIN users u ON u.id=l.user_id WHERE l.tenant_id=$1 AND ($3 OR l.user_id::text=$2) ORDER BY lower(u.username),lower(c.name) LIMIT 1000`, tenantOf(ctx), user, all)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (LinkedAccount, error) {
		var l LinkedAccount
		err := row.Scan(&l.ID, &l.Connection, &l.Provider, &l.ChatUser, &l.ChatName, &l.Username, &l.Mine, &l.CreatedAt, &l.LastUsedAt, &l.Notify, &l.Problem)
		if !l.Mine {
			l.Notify, l.Problem = []string{}, ""
		}
		return l, err
	})
	if list == nil {
		list = []LinkedAccount{}
	}
	return list, err
}

// Activity is one command from chat.
type Activity struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Connection string    `json:"connection"`
	Provider   string    `json:"provider"`
	Channel    string    `json:"channel"`
	ChatUser   string    `json:"chatUser"`
	ChatName   string    `json:"chatName"`
	Username   string    `json:"username"`
	Command    string    `json:"command"`
	// Outcome is done, waiting, refused or failed.
	Outcome string `json:"outcome"`
	Detail  string `json:"detail"`
}

func (m *Module) activity(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.at,c.name,c.provider,COALESCE((SELECT h.name FROM chatops_channels h WHERE h.connection_id=c.id AND h.channel=a.channel),a.channel),a.chat_user,a.chat_name,a.username,a.command,a.outcome,a.detail
 FROM chatops_activity a JOIN chatops_connections c ON c.id=a.connection_id WHERE a.tenant_id=$1 ORDER BY a.at DESC LIMIT 200`, tenantOf(ctx))
	if err != nil {
		fail(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Activity, error) {
		var a Activity
		return a, row.Scan(&a.ID, &a.At, &a.Connection, &a.Provider, &a.Channel, &a.ChatUser, &a.ChatName, &a.Username, &a.Command, &a.Outcome, &a.Detail)
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if list == nil {
		list = []Activity{}
	}
	platform.JSON(w, 200, list)
}

// ConnectionInput makes or changes a connection. An empty or missing
// secret keeps the stored one.
type ConnectionInput struct {
	Provider     string            `json:"provider"`
	Name         string            `json:"name"`
	Enabled      bool              `json:"enabled"`
	Settings     map[string]string `json:"settings"`
	Secrets      map[string]string `json:"secrets"`
	ConfirmIn    string            `json:"confirmIn"`
	AllowPrivate bool              `json:"allowPrivate"`
	Addresses    []string          `json:"addresses"`
	Channels     []Channel         `json:"channels"`
	// DialOut has Core connect to the platform (Discord and Slack).
	DialOut bool `json:"dialOut"`
	Version int  `json:"version"`
}

var runnablePattern = regexp.MustCompile(`^(action|procedure):[0-9a-f-]{36}$`)

// check validates in against the platform's fields. c is the stored
// connection, or an empty one.
func (m *Module) check(ctx context.Context, c Connection, in ConnectionInput) (Connection, error) {
	p := providers[in.Provider]
	if p == nil {
		return c, refuse(400, "provider is discord, slack, teams, googlechat, telegram, matrix or mattermost")
	}
	if c.ID != "" && c.Provider != in.Provider {
		return c, refuse(400, "A connection keeps its platform. Add another connection instead.")
	}
	c.Provider, c.Name = in.Provider, oneLine(in.Name)
	if c.Name == "" || len([]rune(c.Name)) > 80 {
		return c, refuse(400, "Give the connection a name of up to 80 characters")
	}
	if in.ConfirmIn == "" {
		in.ConfirmIn = "app"
	}
	if in.ConfirmIn != "app" && in.ConfirmIn != "chat" {
		return c, refuse(400, "confirmIn is app or chat")
	}
	if in.AllowPrivate && inTenant(ctx) {
		return c, refuse(400, "Connections inside a tenant reach public addresses only")
	}
	if in.DialOut && p.Dial == nil {
		return c, refuse(400, "WeManageIt cannot connect to "+p.Label+" itself: "+p.Label+" posts to WeManageIt")
	}
	c.DialOut = in.DialOut
	needed, secret := p.fields(c.DialOut)
	c.Enabled, c.ConfirmIn, c.AllowPrivate = in.Enabled, in.ConfirmIn, in.AllowPrivate
	if c.appOnly() {
		c.ConfirmIn = "app"
	}
	var err error
	if c.Addresses, err = ranges(in.Addresses); err != nil {
		return c, err
	}
	server := c.Settings["server"]
	c.Settings = map[string]string{}
	for _, k := range needed {
		v := strings.TrimSpace(in.Settings[k])
		if v == "" || len(v) > 500 || strings.ContainsAny(v, "\r\n") {
			return c, refuse(400, "Fill in every setting of the connection ("+k+")")
		}
		c.Settings[k] = v
	}
	for k := range in.Settings {
		if !slices.Contains(needed, k) {
			return c, refuse(400, p.Label+" has no setting "+clip(k, 40))
		}
	}
	secrets := map[string]string{}
	for k, v := range c.secrets {
		if p.Dial == nil || slices.Contains(secret, k) {
			secrets[k] = v
		}
	}
	for k, v := range in.Secrets {
		if !slices.Contains(secret, k) {
			return c, refuse(400, p.Label+" has no secret "+clip(k, 40))
		}
		if v = strings.TrimSpace(v); v != "" {
			if k == "serviceAccount" {
				// A key file is pasted whole.
				var b bytes.Buffer
				if len(v) > 10000 || json.Compact(&b, []byte(v)) != nil {
					return c, refuse(400, "The service account's key is the JSON file that Google Cloud gave")
				}
				secrets[k] = b.String()
				continue
			}
			if len(v) > 1000 || strings.ContainsAny(v, "\r\n") {
				return c, refuse(400, "A secret is one line of up to 1000 characters")
			}
			secrets[k] = v
		}
	}
	// Moving a connection to another server must not take the stored
	// secrets there: they are typed again.
	moved := c.ID != "" && c.Settings["server"] != server
	for _, k := range secret {
		if secrets[k] == "" || (moved && strings.TrimSpace(in.Secrets[k]) == "") {
			if moved {
				return c, refuse(400, "The server address changed, so enter the secrets again ("+k+")")
			}
			return c, refuse(400, "Fill in every secret of the connection ("+k+")")
		}
	}
	c.secrets = secrets
	if p.Name == "telegram" && c.secrets["webhookSecret"] == "" {
		c.secrets["webhookSecret"] = randomHex(32)
	}
	if p.Check != nil {
		if err := p.Check(c); err != nil {
			return c, err
		}
	}
	if len(in.Channels) > maxChannels {
		return c, refuse(400, "A connection has at most 100 channels")
	}
	old := c.Channels
	c.Channels = []Channel{}
	for _, x := range in.Channels {
		x.Channel, x.Name = strings.TrimSpace(x.Channel), oneLine(x.Name)
		if x.Channel == "" || len(x.Channel) > 200 || strings.ContainsAny(x.Channel, " \t\r\n/?#") {
			return c, refuse(400, "Every channel needs the platform's own channel ID. The whoami command says it.")
		}
		if x.Name == "" {
			x.Name = clip(x.Channel, 80)
		}
		if len([]rune(x.Name)) > 80 {
			return c, refuse(400, "A channel's name is up to 80 characters")
		}
		commands := []string{}
		for _, g := range Groups {
			if slices.Contains(x.Commands, g) {
				commands = append(commands, g)
			}
		}
		if len(commands) != len(slices.Compact(slices.Sorted(slices.Values(x.Commands)))) {
			return c, refuse(400, "Commands are "+strings.Join(Groups, ", "))
		}
		x.Commands = commands
		if x.Runnable == nil {
			x.Runnable = []string{}
		}
		for _, id := range x.Runnable {
			if !runnablePattern.MatchString(id) {
				return c, refuse(400, "runnable lists action:<id> and procedure:<id>")
			}
		}
		if len(x.Runnable) > 100 {
			return c, refuse(400, "A channel runs at most 100 Actions and Procedures")
		}
		// A channel keeps its row, which Channels for alerts name, while its
		// ID stays the same.
		x.ID = platform.ID()
		if i := slices.IndexFunc(old, func(o Channel) bool { return o.Channel == x.Channel }); i >= 0 {
			x.ID = old[i].ID
		}
		if slices.ContainsFunc(c.Channels, func(o Channel) bool { return o.Channel == x.Channel }) {
			return c, refuse(400, "A channel is listed twice")
		}
		c.Channels = append(c.Channels, x)
	}
	return c, nil
}

// ranges reads addresses and CIDR ranges.
func ranges(list []string) ([]string, error) {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		p, err := netip.ParsePrefix(s)
		if ip, aerr := netip.ParseAddr(s); aerr == nil && ip.Zone() == "" {
			p, err = netip.PrefixFrom(ip.Unmap(), ip.Unmap().BitLen()), nil
		}
		if err != nil || p.Addr().Is4In6() {
			return nil, refuse(400, "Source addresses are IP addresses or ranges, such as 203.0.113.7 or 203.0.113.0/24")
		}
		if s = p.Masked().String(); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	if len(out) > maxAddresses {
		return nil, refuse(400, "A connection has at most 50 source addresses")
	}
	return out, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	if m.Vault == nil {
		platform.Error(w, 503, "Chat connections need the secret store")
		return
	}
	var in ConnectionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	c, id, status := Connection{tenant: tenant.Of(ctx)}, r.PathValue("id"), 200
	if id != "" {
		var err error
		if c, err = m.connection(ctx, id); err != nil {
			fail(w, r, err)
			return
		}
		if c.Version != in.Version {
			platform.Error(w, 409, "The connection changed. Reload it and try again.")
			return
		}
	}
	before := c.state()
	c, err := m.check(ctx, c, in)
	if err != nil {
		fail(w, r, err)
		return
	}
	action := "chatops.connection.update"
	if c.ID == "" {
		c.ID, status, action, before = platform.ID(), 201, "chatops.connection.create", nil
	}
	settings, _ := json.Marshal(c.Settings)
	secrets, _ := json.Marshal(c.secrets)
	sealed, err := m.keys().Seal(ctx, tenantOf(ctx), sealPurpose, c.ID, string(secrets))
	if err != nil {
		fail(w, r, err)
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if status == 201 {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM chatops_connections WHERE tenant_id=$1`, tenantOf(ctx)).Scan(&n); err != nil {
				return err
			}
			if n >= maxConnections {
				return refuse(409, "There are at most 20 chat connections")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO chatops_connections(tenant_id,id,provider,name,enabled,settings,secrets,confirm_in,allow_private,created_by,addresses,dial_out,dial_state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
				tenantOf(ctx), c.ID, c.Provider, c.Name, c.Enabled, settings, sealed, c.ConfirmIn, c.AllowPrivate, platform.CurrentUser(r).Username, c.Addresses, c.DialOut, map[bool]string{true: "connecting"}[c.DialOut]); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE chatops_connections SET name=$3,enabled=$4,settings=$5,secrets=$6,confirm_in=$7,allow_private=$8,addresses=$10,dial_out=$11,dial_state=$12,dial_problem='',dial_at=NULL,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$9`,
				tenantOf(ctx), c.ID, c.Name, c.Enabled, settings, sealed, c.ConfirmIn, c.AllowPrivate, c.Version, c.Addresses, c.DialOut, map[bool]string{true: "connecting"}[c.DialOut])
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return refuse(409, "The connection changed. Reload it and try again.")
			}
		}
		keep := []string{}
		for _, x := range c.Channels {
			keep = append(keep, x.ID)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM chatops_channels WHERE tenant_id=$1 AND connection_id::text=$2 AND NOT id::text=ANY($3)`, tenantOf(ctx), c.ID, keep); err != nil {
			return err
		}
		for i, x := range c.Channels {
			if _, err := tx.Exec(ctx, `INSERT INTO chatops_channels(tenant_id,id,connection_id,channel,name,commands,runnable,position) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,commands=EXCLUDED.commands,runnable=EXCLUDED.runnable,position=EXCLUDED.position`, tenantOf(ctx), x.ID, c.ID, x.Channel, x.Name, x.Commands, x.Runnable, i); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, action, c.Name, before, c.state())
	m.tellPlatform(ctx, c)
	out, err := m.connection(ctx, c.ID)
	if err != nil {
		fail(w, r, err)
		return
	}
	platform.JSON(w, status, out)
}

// state is what the audit trail keeps of a connection: no secrets.
func (c Connection) state() map[string]any {
	if c.ID == "" && c.Name == "" {
		return nil
	}
	channels := map[string]any{}
	for _, x := range c.Channels {
		channels[x.Channel] = map[string]any{"commands": x.Commands, "runnable": x.Runnable}
	}
	return map[string]any{"provider": c.Provider, "enabled": c.Enabled, "confirmIn": c.ConfirmIn, "allowPrivate": c.AllowPrivate, "addresses": c.Addresses, "dialOut": c.DialOut, "channels": channels}
}

// audit records a change in the trail the caller's tenant reads. Confined
// work cannot write the trail, so it is written as the platform's work in
// that tenant.
func (m *Module) audit(r *http.Request, action, resource string, before, after any) {
	ctx, cancel := context.WithTimeout(tenant.With(tenant.AsPlatform(context.WithoutCancel(r.Context())), tenant.Of(r.Context())), 5*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, resource, "success", map[string]any{"before": before, "after": after}))
}

func (m *Module) recent(w http.ResponseWriter, r *http.Request) bool {
	return m.Recent == nil || m.Recent(w, r)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	c, err := m.connection(ctx, r.PathValue("id"))
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM chatops_connections WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), c.ID)
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.connection.delete", c.Name, c.state(), nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// register tells the platform where to post, or checks the token.
func (m *Module) register(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx := r.Context()
	c, err := m.connection(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	base := m.base(ctx)
	if !c.DialOut && !strings.HasPrefix(base, "https://") {
		platform.Error(w, 409, "Set WeManageIt's public https address in Settings first: the chat platform posts to it")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	text, err := providers[c.Provider].Register(ctx, m, c, base+c.Endpoint)
	if err != nil {
		platform.Error(w, 502, clip(err.Error(), 300))
		return
	}
	m.audit(r, "chatops.connection.register", c.Name, nil, nil)
	platform.JSON(w, 200, map[string]string{"message": text})
}

// TestInput names the listed channel a test message goes to.
type TestInput struct {
	Channel string `json:"channel"`
}

func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx := r.Context()
	var in TestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	c, err := m.connection(ctx, r.PathValue("id"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if _, listed := c.channel(in.Channel); !listed {
		platform.Error(w, 400, "Choose one of the connection's channels")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := m.post(ctx, c, in.Channel, "", Message{Title: "Test Message", Lines: []string{"WeManageIt can post here."}}); err != nil {
		platform.Error(w, 502, clip(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// CodeInput names the connection a link code is for.
type CodeInput struct {
	ConnectionID string `json:"connectionId"`
}

// Code is a one-time link code, shown once.
type Code struct {
	Code      string    `json:"code"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// tidyCode is a code without what people and chat apps add to it: spaces,
// other dashes, brackets, quotes or a word such as "code:" before it. Digits
// that codes do not have are read as the letters they look like.
func tidyCode(typed string) string {
	code := strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z', r >= '2' && r <= '7':
			return r
		case r == '0':
			return 'O'
		case r == '1':
			return 'I'
		case r == '8':
			return 'B'
		}
		return -1
	}, strings.ToUpper(clip(typed, 200)))
	return code[max(0, len(code)-codeLength):]
}

func codeDigest(connection, code string) string {
	code = tidyCode(code)
	mac := hmac.New(sha256.New, []byte("wemanageit.chatops.link"))
	mac.Write([]byte(connection + ":" + code))
	return hex.EncodeToString(mac.Sum(nil))
}

// newCode makes the caller a code that links the chat account sending it.
// A new code replaces the old one.
func (m *Module) newCode(w http.ResponseWriter, r *http.Request) {
	// A link acts with the person's whole account, so making one needs
	// them, lately signed in: never an API key.
	if !m.recent(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in CodeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	c, err := m.connection(ctx, in.ConnectionID)
	if err != nil || !c.Enabled {
		platform.Error(w, 404, "Connection not found")
		return
	}
	if !m.allow(ctx, "code:"+u.ID, 10) {
		platform.Error(w, 429, "Too many codes. Wait a minute and try again.")
		return
	}
	raw := make([]byte, 10)
	if _, err := rand.Read(raw); err != nil {
		fail(w, r, err)
		return
	}
	code := base32.StdEncoding.EncodeToString(raw)
	out := Code{Code: code[:4] + "-" + code[4:8] + "-" + code[8:12] + "-" + code[12:], ExpiresAt: m.now().Add(codeLife)}
	out.Command = map[string]string{"matrix": "!wmi link ", "discord": "/wmi link code:", "teams": "link "}[c.Provider]
	if out.Command == "" {
		out.Command = "/wmi link "
	}
	out.Command += out.Code
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM chatops_codes WHERE tenant_id=$1 AND connection_id::text=$2 AND user_id::text=$3`, tenantOf(ctx), c.ID, u.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO chatops_codes(tenant_id,id,connection_id,user_id,digest,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, tenantOf(ctx), platform.ID(), c.ID, u.ID, codeDigest(c.ID, out.Code), out.ExpiresAt)
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.link.code", c.Name, nil, nil)
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, out)
}

// unlink ends a link: the caller's own, or anyone's for an administrator.
func (m *Module) unlink(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var chat, owner string
	if err := m.DB.QueryRow(ctx, `DELETE FROM chatops_links WHERE tenant_id=$1 AND id::text=$2 AND ($3 OR user_id::text=$4) RETURNING chat_user,user_id::text`,
		tenantOf(ctx), r.PathValue("id"), manages(ctx, u), u.ID).Scan(&chat, &owner); err != nil {
		platform.Error(w, 404, "Linked account not found")
		return
	}
	m.audit(r, "chatops.link.delete", chat, map[string]string{"userId": owner}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
