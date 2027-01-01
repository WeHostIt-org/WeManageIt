package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// ConfigView is the control panel's document: the draft people edit and the
// one chat follows.
type ConfigView struct {
	Version     int            `json:"version"`
	Draft       Config         `json:"draft"`
	Published   Config         `json:"published"`
	Changes     []ConfigChange `json:"changes"`
	DraftBy     string         `json:"draftBy"`
	DraftAt     *time.Time     `json:"draftAt"`
	Number      int            `json:"number"`
	PublishedBy string         `json:"publishedBy"`
	PublishedAt *time.Time     `json:"publishedAt"`
	// BuiltIn are the built-in commands there are here.
	BuiltIn []BuiltInCommand `json:"builtIn"`
	// Told is how each bot took the published commands, right after
	// publishing.
	Told []Told `json:"told,omitempty"`
}

// BuiltInCommand describes a command that comes with ChatOps.
type BuiltInCommand struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	Usage string `json:"usage"`
	Help  string `json:"help"`
	// Waits says that it asks for a confirmation.
	Waits bool `json:"waits"`
	// Shared says that an own command may have its name.
	Shared bool `json:"shared"`
}

// Told is a chat platform's answer to a new list of commands.
type Told struct {
	Connection string `json:"connection"`
	Provider   string `json:"provider"`
	OK         bool   `json:"ok"`
	// Message is why not, or what is left to do by hand.
	Message string `json:"message"`
}

// ConfigInput changes the draft. Version is the one read.
type ConfigInput struct {
	Version int    `json:"version"`
	Draft   Config `json:"draft"`
}

// ConfigVersionInput names the version read.
type ConfigVersionInput struct {
	Version int `json:"version"`
}

// ConfigVersion is an earlier published document.
type ConfigVersion struct {
	Number      int            `json:"number"`
	PublishedBy string         `json:"publishedBy"`
	PublishedAt time.Time      `json:"publishedAt"`
	Changes     []ConfigChange `json:"changes"`
}

func (s stored) view(ctx context.Context, m *Module, told []Told) ConfigView {
	v := ConfigView{Version: s.version, Draft: s.draft, Published: s.published, Changes: changes(s.published, s.draft), DraftBy: s.draftBy, DraftAt: s.draftUpdate,
		Number: s.number, PublishedBy: s.publishedBy, PublishedAt: s.publishedAt, BuiltIn: []BuiltInCommand{}, Told: told}
	at := &session{m: m, c: Connection{tenant: tenant.Of(ctx)}}
	for _, x := range specs {
		if at.offered(x) {
			v.BuiltIn = append(v.BuiltIn, BuiltInCommand{Name: x.name, Group: x.group, Usage: x.usage, Help: x.help, Waits: slices.Contains(waitingOnes, x.name), Shared: x.later})
		}
	}
	return v
}

func (m *Module) readConfig(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	s, err := m.stored(r.Context(), m.DB, false)
	if err != nil {
		fail(w, r, err)
		return
	}
	platform.JSON(w, 200, s.view(r.Context(), m, nil))
}

func (m *Module) drafted(s *stored, r *http.Request) {
	now := m.now()
	s.draftBy, s.draftUpdate = platform.CurrentUser(r).Username, &now
}

func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in ConfigInput
	if !platform.Decode(w, r, &in) {
		return
	}
	draft := in.Draft.filled()
	if err := draft.checkIn(r.Context()); err != nil {
		fail(w, r, err)
		return
	}
	var made []ConfigChange
	s, err := m.change(r.Context(), in.Version, func(_ pgx.Tx, s *stored) error {
		made = changes(s.draft, draft)
		s.draft = draft
		m.drafted(s, r)
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.config.draft", "ChatOps", nil, map[string]any{"changes": made})
	platform.JSON(w, 200, s.view(r.Context(), m, nil))
}

func (m *Module) discardDraft(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in ConfigVersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, err := m.change(r.Context(), in.Version, func(_ pgx.Tx, s *stored) error {
		s.draft = s.published
		m.drafted(s, r)
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.config.discard", "ChatOps", nil, nil)
	platform.JSON(w, 200, s.view(r.Context(), m, nil))
}

// publishConfig makes the draft what chat follows. It may open commands to
// people, so it needs a recent sign-in, as changing a connection does.
func (m *Module) publishConfig(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) || !m.recent(w, r) {
		return
	}
	var in ConfigVersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var made []ConfigChange
	s, err := m.change(ctx, in.Version, func(tx pgx.Tx, s *stored) error {
		if err := s.draft.checkIn(ctx); err != nil {
			return err
		}
		if made = changes(s.published, s.draft); len(made) == 0 {
			return refuse(409, "There is nothing to publish")
		}
		now := m.now()
		s.published, s.publishedBy, s.publishedAt = s.draft, platform.CurrentUser(r).Username, &now
		s.number++
		config, _ := json.Marshal(s.published)
		list, _ := json.Marshal(made)
		if _, err := tx.Exec(ctx, `INSERT INTO chatops_config_versions(tenant_id,id,number,config,changes,published_by,published_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			tenantOf(ctx), platform.ID(), s.number, config, list, s.publishedBy, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM chatops_config_versions WHERE tenant_id=$1 AND number<=$2`, tenantOf(ctx), s.number-maxVersions)
		return err
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.forgetConfig(ctx)
	m.audit(r, "chatops.config.publish", "ChatOps", nil, map[string]any{"number": s.number, "changes": made})
	told, err := m.announce(ctx, s.published)
	if err != nil {
		// Published all the same: the page says so.
		slog.WarnContext(ctx, "ChatOps: the bots could not be told of the new commands", "error", err)
	}
	platform.JSON(w, 200, s.view(r.Context(), m, told))
}

// takenBy are the commands that a connection's channels take.
func (c Config) takenBy(x Connection) []OwnCommand {
	var out []OwnCommand
	for _, own := range c.Commands {
		if !own.Off && slices.ContainsFunc(x.Channels, func(ch Channel) bool { return slices.Contains(own.Channels, ch.ID) }) {
			out = append(out, own)
		}
	}
	return out
}

// takes says whether a word typed after a slash is a command of a
// connection.
func (m *Module) takes(ctx context.Context, c Connection, name string) bool {
	cfg, err := m.config(tenant.With(tenant.AsPlatform(ctx), c.tenant))
	if err != nil {
		return false
	}
	if strings.EqualFold(name, "status") && cfg.publicIn(c) {
		return true
	}
	x, ok := cfg.own(name)
	return ok && slices.ContainsFunc(cfg.takenBy(c), func(o OwnCommand) bool { return o.ID == x.ID })
}

// announce tells every bot that is on about the commands.
func (m *Module) announce(ctx context.Context, cfg Config) ([]Told, error) {
	list, err := m.connections(ctx, `tenant_id=$1 AND enabled`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := make([]Told, len(list))
	done := make(chan struct{}, len(list))
	for i, c := range list {
		out[i] = Told{Connection: c.Name, Provider: c.Provider, OK: true}
		names := []string{}
		for _, x := range cfg.takenBy(c) {
			names = append(names, "/"+x.Name)
		}
		if a := providers[c.Provider].Announce; a != nil {
			go func() {
				if err := a(ctx, m, c); err != nil {
					out[i].OK, out[i].Message = false, clip(c.scrub(err.Error()), 300)
				}
				done <- struct{}{}
			}()
			continue
		}
		if len(names) > 0 {
			prefix := map[string]string{"matrix": "!wmi"}[c.Provider]
			if prefix == "" {
				prefix = "/wmi"
			}
			out[i].Message = "People use " + prefix + " " + strings.TrimPrefix(names[0], "/") + " here."
			if c.Provider == "slack" {
				out[i].Message += " To let them type " + names[0] + ", add it under Slash Commands in the Slack app, with the same address as /wmi."
			}
		}
		done <- struct{}{}
	}
	for range list {
		<-done
	}
	return out, nil
}

// tellPlatform tells one connection's bot about the commands after its
// channels changed. It does nothing while there are none of the
// administrators' own.
func (m *Module) tellPlatform(ctx context.Context, c Connection) {
	a := providers[c.Provider].Announce
	if a == nil || !c.Enabled {
		return
	}
	if cfg, err := m.config(ctx); err != nil || (len(cfg.Commands) == 0 && !cfg.Public.On && c.Provider != "discord") {
		return
	}
	m.begin(func(ctx context.Context) {
		if err := a(ctx, m, c); err != nil {
			slog.WarnContext(ctx, "ChatOps: a bot could not be told of its commands", "connection", c.ID, "error", err)
		}
	}, tenant.With(tenant.AsPlatform(context.WithoutCancel(ctx)), c.tenant))
}

func (m *Module) configVersions(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT number,published_by,published_at,changes FROM chatops_config_versions WHERE tenant_id=$1 ORDER BY number DESC LIMIT 50`, tenantOf(r.Context()))
	if err != nil {
		fail(w, r, err)
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ConfigVersion, error) {
		v := ConfigVersion{Changes: []ConfigChange{}}
		var made []byte
		if err := row.Scan(&v.Number, &v.PublishedBy, &v.PublishedAt, &made); err != nil {
			return v, err
		}
		return v, json.Unmarshal(made, &v.Changes)
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	if list == nil {
		list = []ConfigVersion{}
	}
	platform.JSON(w, 200, list)
}

// restoreConfig brings an earlier version back as the draft, to look at and
// publish.
func (m *Module) restoreConfig(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in ConfigVersionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil {
		platform.Error(w, 404, "Version not found")
		return
	}
	ctx := r.Context()
	s, err := m.change(ctx, in.Version, func(tx pgx.Tx, s *stored) error {
		var b []byte
		if err := tx.QueryRow(ctx, `SELECT config FROM chatops_config_versions WHERE tenant_id=$1 AND number=$2`, tenantOf(ctx), number).Scan(&b); err != nil {
			return err
		}
		old := emptyConfig()
		if err := json.Unmarshal(b, &old); err != nil {
			return err
		}
		s.draft = old.filled()
		m.drafted(s, r)
		return nil
	})
	if err != nil {
		fail(w, r, err)
		return
	}
	m.audit(r, "chatops.config.restore", "ChatOps", nil, map[string]any{"number": number})
	platform.JSON(w, 200, s.view(r.Context(), m, nil))
}

// TryInput asks whether a person could use a command of the draft somewhere.
type TryInput struct {
	// Command is an own command's ID, or a built-in one's name.
	Command string `json:"command"`
	// Link is the ID of the person's linked account, and Channel that of a
	// channel of the same connection.
	Link    string            `json:"link"`
	Channel string            `json:"channel"`
	Values  map[string]string `json:"values"`
}

// TryResult says what each check found. Nothing is run.
type TryResult struct {
	OK    bool      `json:"ok"`
	Steps []TryStep `json:"steps"`
}

// TryStep is one check.
type TryStep struct {
	What    string `json:"what"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
}

func (m *Module) tryCommand(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in TryInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	doc, err := m.stored(ctx, m.DB, false)
	if err != nil {
		fail(w, r, err)
		return
	}
	var connection, chatUser, user string
	if err := m.DB.QueryRow(ctx, `SELECT connection_id::text,chat_user,user_id::text FROM chatops_links WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), in.Link).Scan(&connection, &chatUser, &user); err != nil {
		platform.Error(w, 404, "Linked account not found")
		return
	}
	c, err := m.connection(ctx, connection)
	if err != nil {
		fail(w, r, err)
		return
	}
	i := slices.IndexFunc(c.Channels, func(x Channel) bool { return x.ID == in.Channel })
	if i < 0 {
		platform.Error(w, 400, "Choose a channel of the connection the person is linked to")
		return
	}
	out := TryResult{OK: true, Steps: []TryStep{}}
	step := func(what string, err error) bool {
		x := TryStep{What: what, OK: err == nil}
		var no refusal
		if errors.As(err, &no) {
			x.Message = no.message
		} else if err != nil {
			x.Message = "This could not be checked."
		}
		out.Steps, out.OK = append(out.Steps, x), out.OK && x.OK
		return x.OK
	}
	s := &session{m: m, c: c, ch: c.Channels[i], e: Event{UserID: chatUser, ChannelID: c.Channels[i].Channel}, cfg: doc.draft}
	var active bool
	s.u, active = m.ActiveUser(tenant.AsPlatform(ctx), user)
	s.uid = s.u.ID
	accountErr, bot := error(nil), error(nil)
	if !active {
		accountErr = refuse(403, "The linked account is not active.")
	}
	if !c.Enabled {
		bot = refuse(409, "The connection is turned off.")
	}
	// Which roles someone has comes with what they send, so it is not known
	// here.
	rolesApart := func(r Rules) {
		if len(r.Roles) > 0 && c.Provider == "discord" {
			out.Steps = append(out.Steps, TryStep{What: "Discord roles", OK: true, Message: "Discord says who has them only when a command is sent."})
		}
	}
	if step("Account", accountErr) && step("Bot", bot) {
		if x, own := doc.draft.ownID(in.Command); own {
			rolesApart(x.Rules)
			if step("Channel and group", s.narrowed(ctx, "/"+x.Name, x.Rules, true)) && x.Kind == "shortcut" {
				y, _ := specOf(split(x.Reply)[0])
				step("Built-in command", s.ready(ctx, y))
			} else if out.OK && x.Kind != "reply" {
				_, err := s.target(ctx, x)
				if step("Permission", err) && len(in.Values) > 0 {
					_, _, err = s.inputs(ctx, x, in.Values)
					step("Inputs", err)
				}
			}
		} else if x, known := specOf(in.Command); known {
			var err error
			if !slices.Contains(s.ch.Commands, x.group) {
				err = refuse(403, "This channel does not allow "+x.name+".")
			}
			if step("Channel", err) {
				rolesApart(doc.draft.BuiltIn[x.name])
				step("Rules", s.narrowed(ctx, x.name, doc.draft.BuiltIn[x.name], false))
			}
		} else {
			platform.Error(w, 404, "Command not found")
			return
		}
	}
	platform.JSON(w, 200, out)
}

// DesignTest sends a sample of a design to a listed channel.
type DesignTest struct {
	ConnectionID string `json:"connectionId"`
	Channel      string `json:"channel"`
	Kind         string `json:"kind"`
	Design       Design `json:"design"`
}

// sample is a message of each kind to try a design with.
func (c Config) sample(kind string, d Design, user string, now time.Time) Message {
	x := c
	x.Messages = map[string]Design{kind: d}
	if kind == "alert" || kind == "resolved" {
		n := alerts.Notification{Event: map[string]string{"alert": "open", "resolved": "resolve"}[kind], Alert: alerts.Alert{Level: "critical", Environment: "example-server", Title: "Disk space is low", Message: "/var is 91% full.", StartedAt: now}}
		return x.dressAlert(kind, alertMessage(n), n)
	}
	msg := map[string]Message{
		"answer":  {Title: "Status", Lines: []string{"Servers: 4 available, 0 offline"}},
		"confirm": {Title: waitingTitle, Lines: []string{"Restart the container web on example-server."}},
		"error":   {Title: "Not Done", Lines: []string{"You do not have permission for this operation"}},
	}[kind]
	return x.dress(kind, msg, map[string]any{"title": msg.Title, "body": strings.Join(msg.Lines, "\n"), "user": user, "command": "status"})
}

func (m *Module) testDesign(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	var in DesignTest
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if !slices.Contains(MessageKinds, in.Kind) {
		platform.Error(w, 400, "Messages are "+strings.Join(MessageKinds, ", "))
		return
	}
	if err := in.Design.check(in.Kind); err != nil {
		fail(w, r, err)
		return
	}
	c, err := m.connection(ctx, in.ConnectionID)
	if err != nil {
		fail(w, r, err)
		return
	}
	i := slices.IndexFunc(c.Channels, func(x Channel) bool { return x.ID == in.Channel })
	if i < 0 {
		platform.Error(w, 400, "Choose one of the connection's channels")
		return
	}
	doc, err := m.stored(ctx, m.DB, false)
	if err != nil {
		fail(w, r, err)
		return
	}
	msg := doc.draft.sample(in.Kind, in.Design, platform.CurrentUser(r).Username, m.now())
	if slices.Contains(in.Design.Show, "chart") {
		msg.Picture = sampleChart(m.now(), doc.draft.zone())
	}
	msg.Lines = append(slices.Clone(msg.Lines), "This is a test from the Message Designer.")
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := m.post(ctx, c, c.Channels[i].Channel, "", msg); err != nil {
		platform.Error(w, 502, clip(err.Error(), 300))
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Role is a role of a Discord server the bot is in.
type Role struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Server is the Discord server's name, and Connection the bot's.
	Server     string `json:"server"`
	Connection string `json:"connection"`
}

// RoleList are the roles there are, and why some could not be read.
type RoleList struct {
	Roles   []Role `json:"roles"`
	Problem string `json:"problem"`
}

// roles reads the roles of the servers the listed Discord channels are on.
func (m *Module) roles(w http.ResponseWriter, r *http.Request) {
	if !m.manager(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	list, err := m.connections(ctx, `tenant_id=$1 AND provider='discord' AND enabled`, tenantOf(ctx))
	if err != nil {
		fail(w, r, err)
		return
	}
	out, seen := RoleList{Roles: []Role{}}, map[string]bool{}
	for _, c := range list {
		servers := []string{}
		get := func(path string, to any) bool {
			err := m.call(ctx, c, "GET", m.address(c, discordAPI)+path, discordAuth(c), nil, to)
			if err != nil && out.Problem == "" {
				out.Problem = c.Name + ": " + clip(oneLine(err.Error()), 200)
			}
			return err == nil
		}
		// A few channels are enough to find the servers; more would run into
		// Discord's limits.
		for _, ch := range c.Channels[:min(len(c.Channels), 10)] {
			var at struct {
				Guild string `json:"guild_id"`
			}
			if get("/channels/"+url.PathEscape(ch.Channel), &at) && snowflake.MatchString(at.Guild) && !slices.Contains(servers, at.Guild) {
				servers = append(servers, at.Guild)
			}
		}
		for _, id := range servers {
			var guild struct {
				Name  string `json:"name"`
				Roles []struct {
					ID      string `json:"id"`
					Name    string `json:"name"`
					Managed bool   `json:"managed"`
				} `json:"roles"`
			}
			if seen[id] || !get("/guilds/"+id, &guild) {
				continue
			}
			seen[id] = true
			for _, x := range guild.Roles {
				// The role with the server's own ID is everyone; managed ones
				// belong to bots.
				if x.ID != id && !x.Managed && snowflake.MatchString(x.ID) {
					out.Roles = append(out.Roles, Role{x.ID, x.Name, guild.Name, c.Name})
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}
