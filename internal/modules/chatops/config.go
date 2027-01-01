package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// The control panel's settings: own commands, rules for the built-in ones,
// message designs and defaults. They are one document that is changed as a
// draft; chat follows the published one only. Every published document is
// kept, so an earlier one can be brought back.

// Config is that document.
type Config struct {
	Commands []OwnCommand `json:"commands"`
	// BuiltIn are the rules of built-in commands, by the command's name.
	BuiltIn map[string]Rules `json:"builtIn"`
	// Messages are the designs, by the kind of message (MessageKinds). A
	// kind without one is sent as standard.
	Messages map[string]Design `json:"messages"`
	Defaults Defaults          `json:"defaults"`
	// Public is the status command anyone in the chat may use.
	Public PublicCommand `json:"public"`
}

// Defaults hold where a command does not say otherwise.
type Defaults struct {
	// Answer is who sees answers: person or channel.
	Answer string `json:"answer"`
	// TimeZone is the zone times in chat are written in, such as
	// America/Toronto; empty is UTC.
	TimeZone string `json:"timeZone"`
}

// Rules narrow who may use a command, where, and how it answers. They never
// give anyone a permission: the command still runs as its person.
type Rules struct {
	Off bool `json:"off"`
	// Channels are the IDs of the channels that take the command. For a
	// built-in command, none means every channel whose commands allow it.
	Channels []string `json:"channels"`
	// Group is the WeManageIt group its people must be in, by ID; empty is
	// everyone who linked their account.
	Group string `json:"group"`
	// Roles are Discord roles, by ID: on Discord a person needs one of them.
	// Other platforms have none, and are held to the rest.
	Roles []string `json:"roles"`
	// Confirm is where a command that changes something is confirmed: app,
	// chat, or second (another person presses the button). Empty follows the
	// connection.
	Confirm string `json:"confirm"`
	// Wait is the time between two uses, in seconds.
	Wait int `json:"wait"`
	// Answer is who sees the answer: person or channel; empty follows the
	// default.
	Answer string `json:"answer"`
}

// OwnCommand is a command the administrators made.
type OwnCommand struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Help string `json:"help"`
	// Kind is what it does: action, procedure, flow, reply or shortcut.
	// Target is the ID of what it runs, and Reply the text it answers with. A
	// shortcut's Reply is the built-in command it runs, such as
	// restart {container}, with its inputs in braces.
	Kind   string  `json:"kind"`
	Target string  `json:"target"`
	Reply  string  `json:"reply"`
	Inputs []Input `json:"inputs"`
	Rules
}

// Input is something a command asks for.
type Input struct {
	Name string `json:"name"`
	Help string `json:"help"`
	// Type is text, number, boolean, choice, server, website, container or
	// stack. The last four are looked up as the person who asks.
	Type     string   `json:"type"`
	Choices  []string `json:"choices"`
	Default  string   `json:"default"`
	Required bool     `json:"required"`
	// Field is the argument of the Action or Flow it fills; empty is Name.
	Field string `json:"field"`
	// SendID passes the ID of a server, website, container or stack instead
	// of its name.
	SendID bool `json:"sendId"`
}

// Design is how a kind of message looks. Title and Text are templates with
// the fields and functions of Notifications templates.
type Design struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	// Color is red, amber, green, cyan or gray; empty shows none.
	Color string `json:"color"`
	// Show are the facts under the text: server, level, opened, and chart, a
	// picture of the server's use for alerts about CPU, memory or disk.
	Show    []string `json:"show"`
	Compact bool     `json:"compact"`
	// Buttons of an open alert's message, in their order.
	Buttons []DesignButton `json:"buttons"`
}

// DesignButton is a button under an alert: ack, silence, resolve, command
// (Target is an own command's ID), runbook (Target is a Runbook's ID) or
// linked (the Runbook linked to what the alert is about, if there is one).
type DesignButton struct {
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Target string `json:"target"`
}

// MessageKinds are the messages that can have a design.
var MessageKinds = []string{"alert", "resolved", "answer", "confirm", "error"}

var inputTypes = []string{"text", "number", "boolean", "choice", "server", "website", "container", "stack"}

var colors = map[string]int{"red": 0xda373c, "amber": 0xf0b232, "green": 0x23a55a, "cyan": 0x00cbea, "gray": 0x80848e}

// Limits of the document.
const (
	maxOwn       = 80 // Discord takes 100 commands of an application
	maxInputs    = 10
	maxChoices   = 25
	maxVersions  = 50
	maxWait      = 3600
	maxButtons   = 5
	configCached = 5 * time.Second
)

var (
	ownName     = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	fieldName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,99}$`)
	reserved    = []string{"wmi", "help", "link", "unlink", "whoami", "confirm", "cancel", "own", "runbook", "board", "public", "unknown"}
	waitingOnes = []string{"restart", "start", "stop", "deploy", "backup", "run", "killswitch"}
)

func emptyConfig() Config {
	return Config{Commands: []OwnCommand{}, BuiltIn: map[string]Rules{}, Messages: map[string]Design{}, Defaults: Defaults{Answer: "person"}, Public: PublicCommand{Channels: []string{}}}
}

// filled gives every list and map a value, so the page and the comparison
// see one form of the document.
func (c Config) filled() Config {
	if c.Commands == nil {
		c.Commands = []OwnCommand{}
	}
	c.Commands = slices.Clone(c.Commands)
	for i := range c.Commands {
		x := &c.Commands[i]
		if x.Channels == nil {
			x.Channels = []string{}
		}
		if x.Roles == nil {
			x.Roles = []string{}
		}
		if x.Inputs == nil {
			x.Inputs = []Input{}
		}
		x.Inputs = slices.Clone(x.Inputs)
		for j := range x.Inputs {
			if x.Inputs[j].Choices == nil {
				x.Inputs[j].Choices = []string{}
			}
		}
	}
	built := map[string]Rules{}
	for k, r := range c.BuiltIn {
		if r.Channels == nil {
			r.Channels = []string{}
		}
		if r.Roles == nil {
			r.Roles = []string{}
		}
		built[k] = r
	}
	messages := map[string]Design{}
	for k, d := range c.Messages {
		if d.Show == nil {
			d.Show = []string{}
		}
		if d.Buttons == nil {
			d.Buttons = []DesignButton{}
		}
		messages[k] = d
	}
	c.BuiltIn, c.Messages = built, messages
	if c.Public.Channels == nil {
		c.Public.Channels = []string{}
	}
	if c.Defaults.Answer == "" {
		c.Defaults.Answer = "person"
	}
	return c
}

// own is the command people type as name. Telegram has no dashes in
// commands, so an underscore finds one too.
func (c Config) own(name string) (OwnCommand, bool) {
	same := func(a, b string) bool { return strings.ReplaceAll(a, "-", "_") == strings.ReplaceAll(b, "-", "_") }
	i := slices.IndexFunc(c.Commands, func(x OwnCommand) bool { return same(x.Name, strings.ToLower(name)) })
	if i < 0 {
		return OwnCommand{}, false
	}
	return c.Commands[i], true
}

func (c Config) ownID(id string) (OwnCommand, bool) {
	i := slices.IndexFunc(c.Commands, func(x OwnCommand) bool { return x.ID == id })
	if i < 0 {
		return OwnCommand{}, false
	}
	return c.Commands[i], true
}

// visible says whether a command's answer is for the whole channel.
func (c Config) visible(r Rules) bool {
	if r.Answer != "" {
		return r.Answer == "channel"
	}
	return c.Defaults.Answer == "channel"
}

// zone is the zone of times in chat.
func (c Config) zone() *time.Location {
	if c.Defaults.TimeZone != "" {
		if z, err := time.LoadLocation(c.Defaults.TimeZone); err == nil {
			return z
		}
	}
	return time.UTC
}

func (r Rules) check(what string, builtIn bool) error {
	for _, id := range r.Channels {
		if !uuidPattern.MatchString(id) {
			return refuse(400, what+": channels are the IDs of listed channels")
		}
	}
	if len(r.Channels) > maxConnections*maxChannels {
		return refuse(400, what+": too many channels")
	}
	if r.Group != "" && !uuidPattern.MatchString(r.Group) {
		return refuse(400, what+": group is a group's ID")
	}
	if len(r.Roles) > 25 || slices.ContainsFunc(r.Roles, func(id string) bool { return !snowflake.MatchString(id) }) {
		return refuse(400, what+": roles are the IDs of at most 25 Discord roles")
	}
	if !slices.Contains([]string{"", "app", "chat", "second"}, r.Confirm) {
		return refuse(400, what+": confirm is app, chat or second")
	}
	if builtIn && r.Confirm != "" && !slices.Contains(waitingOnes, what) {
		return refuse(400, what+" has no confirmation to change")
	}
	if r.Wait < 0 || r.Wait > maxWait {
		return refuse(400, what+": the time between uses is up to an hour")
	}
	if !slices.Contains([]string{"", "person", "channel"}, r.Answer) {
		return refuse(400, what+": answer is person or channel")
	}
	return nil
}

func (x OwnCommand) check() error {
	if !uuidPattern.MatchString(x.ID) {
		return refuse(400, "Every command needs an ID")
	}
	if !ownName.MatchString(x.Name) {
		return refuse(400, "A command's name is 1 to 32 small letters, numbers and dashes, and starts with a letter")
	}
	at := "/" + x.Name
	if y, taken := specOf(x.Name); (taken && !y.later) || slices.Contains(reserved, x.Name) {
		return refuse(400, at+" is a built-in command. Choose another name.")
	}
	if x.Help = strings.TrimSpace(x.Help); x.Help == "" || len([]rune(x.Help)) > 100 {
		return refuse(400, at+" needs a description of up to 100 characters")
	}
	switch x.Kind {
	case "action", "procedure", "flow":
		// A pack's command has no target yet; it cannot be turned on so.
		if x.Target == "" && x.Off {
			break
		}
		if !uuidPattern.MatchString(x.Target) {
			return refuse(400, at+": choose what it runs")
		}
	case "reply":
		if strings.TrimSpace(x.Reply) == "" || len([]rune(x.Reply)) > 1500 {
			return refuse(400, at+" needs a reply of up to 1500 characters")
		}
	case "shortcut":
		if err := x.checkShortcut(); err != nil {
			return err
		}
	default:
		return refuse(400, at+": kind is action, procedure, flow, reply or shortcut")
	}
	if len(x.Inputs) > maxInputs {
		return refuse(400, at+" has more than 10 inputs")
	}
	if len(x.Inputs) > 0 && (x.Kind == "reply" || x.Kind == "procedure") {
		return refuse(400, at+": saved replies and Procedures take no inputs")
	}
	names, fields := []string{}, []string{}
	for _, in := range x.Inputs {
		if !ownName.MatchString(in.Name) || slices.Contains(names, in.Name) {
			return refuse(400, at+": an input's name is small letters, numbers and dashes, and used once")
		}
		if in.Field != "" && !fieldName.MatchString(in.Field) || slices.Contains(fields, in.field()) {
			return refuse(400, at+": each input fills one field of its own")
		}
		names, fields = append(names, in.Name), append(fields, in.field())
		if len([]rune(in.Help)) > 100 || len([]rune(in.Default)) > 500 {
			return refuse(400, at+": the input "+in.Name+" has too long a description or default")
		}
		if !slices.Contains(inputTypes, in.Type) {
			return refuse(400, at+": an input's type is "+strings.Join(inputTypes, ", "))
		}
		if in.Type == "choice" {
			if len(in.Choices) == 0 || len(in.Choices) > maxChoices {
				return refuse(400, at+": the input "+in.Name+" needs 1 to 25 choices")
			}
			for i, c := range in.Choices {
				if strings.TrimSpace(c) == "" || len([]rune(c)) > 100 || slices.Contains(in.Choices[:i], c) {
					return refuse(400, at+": the choices of "+in.Name+" are different and up to 100 characters")
				}
			}
		}
		if in.Default != "" && !in.live() {
			if _, err := in.read(in.Default); err != nil {
				return refuse(400, at+": the default of "+in.Name+" is not one of its values")
			}
		}
	}
	return x.Rules.check(at, false)
}

// checkShortcut checks the built-in command a shortcut runs.
func (x OwnCommand) checkShortcut() error {
	at := "/" + x.Name
	words := split(x.Reply)
	if len(words) == 0 || len([]rune(x.Reply)) > 500 {
		return refuse(400, at+" needs the built-in command it runs, such as restart {container}")
	}
	if _, known := specOf(words[0]); !known {
		return refuse(400, at+": "+clip(words[0], 40)+" is not a built-in command")
	}
	if x.Confirm != "" {
		return refuse(400, at+" is confirmed as the built-in command is")
	}
	for _, p := range placeholder.FindAllString(x.Reply, -1) {
		if !slices.ContainsFunc(x.Inputs, func(in Input) bool { return "{"+in.Name+"}" == p }) {
			return refuse(400, at+" names "+p+", which is not one of its inputs")
		}
	}
	for _, in := range x.Inputs {
		if !strings.Contains(x.Reply, "{"+in.Name+"}") {
			return refuse(400, at+" does not use its input "+in.Name)
		}
	}
	return nil
}

func (d Design) check(kind string) error {
	what := "The design of " + kind
	if len(d.Title) > 500 || len(d.Text) > 4000 {
		return refuse(400, what+" is too long")
	}
	for _, src := range []string{d.Title, d.Text} {
		if _, err := alerts.CompileTemplate("chatops", src); err != nil {
			return refuse(400, what+" has a mistake: "+clip(err.Error(), 200))
		}
	}
	if d.Color != "" && colors[d.Color] == 0 {
		return refuse(400, what+": color is red, amber, green, cyan or gray")
	}
	for _, s := range d.Show {
		if !slices.Contains([]string{"server", "level", "opened", "chart"}, s) {
			return refuse(400, what+": show is server, level, opened and chart")
		}
	}
	if slices.Contains(d.Show, "chart") && kind != "alert" && kind != "resolved" {
		return refuse(400, "Only alerts have a chart")
	}
	if len(d.Buttons) > 0 && kind != "alert" {
		return refuse(400, "Only an open alert has buttons of its own")
	}
	if len(d.Buttons) > maxButtons {
		return refuse(400, "An alert has at most 5 buttons")
	}
	for _, b := range d.Buttons {
		if len([]rune(b.Label)) > 40 {
			return refuse(400, "A button's label is up to 40 characters")
		}
		switch b.Kind {
		case "ack", "silence", "resolve", "linked":
		case "command", "runbook":
			if !uuidPattern.MatchString(b.Target) || strings.TrimSpace(b.Label) == "" {
				return refuse(400, "A button that runs something needs a label and what it runs")
			}
		default:
			return refuse(400, "A button is ack, silence, resolve, command, runbook or linked")
		}
	}
	return nil
}

func (c Config) check() error {
	if len(c.Commands) > maxOwn {
		return refuse(400, fmt.Sprintf("There are at most %d own commands", maxOwn))
	}
	names, ids := []string{}, []string{}
	for _, x := range c.Commands {
		if err := x.check(); err != nil {
			return err
		}
		name := strings.ReplaceAll(x.Name, "-", "_")
		if slices.Contains(names, name) || slices.Contains(ids, x.ID) {
			return refuse(400, "/"+x.Name+" is there twice")
		}
		names, ids = append(names, name), append(ids, x.ID)
	}
	for name, r := range c.BuiltIn {
		if _, known := specOf(name); !known {
			return refuse(400, clip(name, 40)+" is not a built-in command")
		}
		if err := r.check(name, true); err != nil {
			return err
		}
	}
	for kind, d := range c.Messages {
		if !slices.Contains(MessageKinds, kind) {
			return refuse(400, "Messages are "+strings.Join(MessageKinds, ", "))
		}
		if err := d.check(kind); err != nil {
			return err
		}
		for _, b := range d.Buttons {
			if b.Kind == "command" && !slices.Contains(ids, b.Target) {
				return refuse(400, "The button "+b.Label+" runs a command that is not there any more")
			}
		}
	}
	if err := c.Public.check(); err != nil {
		return err
	}
	if !slices.Contains([]string{"person", "channel"}, c.Defaults.Answer) {
		return refuse(400, "The default answer is person or channel")
	}
	if c.Defaults.TimeZone != "" {
		if _, err := time.LoadLocation(c.Defaults.TimeZone); err != nil || c.Defaults.TimeZone == "Local" {
			return refuse(400, "The time zone is a name such as America/Toronto")
		}
	}
	return nil
}

// checkIn is check, and inside a tenant that the document stays within what
// a tenant has: its own servers and containers, without alerts, Actions or a
// status page.
func (c Config) checkIn(ctx context.Context) error {
	if err := c.check(); err != nil || !inTenant(ctx) {
		return err
	}
	for _, x := range c.Commands {
		if err := x.tenantCheck(); err != nil {
			return err
		}
	}
	for name, r := range c.BuiltIn {
		if x, _ := specOf(name); !x.tenant {
			return refuse(400, name+" is not a command here")
		}
		if r.Group != "" {
			return refuse(400, name+": groups are not available here")
		}
	}
	for kind := range c.Messages {
		if kind == "alert" || kind == "resolved" {
			return refuse(400, "There are no alerts in chat here")
		}
	}
	if c.Public.On {
		return refuse(400, "There is no public status command here")
	}
	return nil
}

func (x OwnCommand) tenantCheck() error {
	at := "/" + x.Name
	switch x.Kind {
	case "reply":
	case "shortcut":
		if y, _ := specOf(split(x.Reply)[0]); !y.tenant {
			return refuse(400, at+" runs a command that is not available here")
		}
	default:
		return refuse(400, at+": commands here answer with a saved reply or run a built-in command")
	}
	if x.Group != "" {
		return refuse(400, at+": groups are not available here")
	}
	if slices.ContainsFunc(x.Inputs, func(in Input) bool { return in.Type == "website" || in.Type == "stack" }) {
		return refuse(400, at+": inputs here are not websites or Stacks")
	}
	return nil
}

// ConfigChange is one difference between the draft and what is published.
type ConfigChange struct {
	// Kind is command, builtIn, message, public or defaults; ID names which.
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// What happened to it: added, changed or removed.
	What string `json:"what"`
}

// changes compares two documents.
func changes(from, to Config) []ConfigChange {
	from, to = from.filled(), to.filled()
	out := []ConfigChange{}
	same := func(a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return string(x) == string(y)
	}
	for _, x := range to.Commands {
		if old, ok := from.ownID(x.ID); !ok {
			out = append(out, ConfigChange{"command", x.ID, "/" + x.Name, "added"})
		} else if !same(old, x) {
			out = append(out, ConfigChange{"command", x.ID, "/" + x.Name, "changed"})
		}
	}
	for _, x := range from.Commands {
		if _, ok := to.ownID(x.ID); !ok {
			out = append(out, ConfigChange{"command", x.ID, "/" + x.Name, "removed"})
		}
	}
	plain := Rules{Channels: []string{}}
	for _, x := range specs {
		a, b := plain, plain
		if r, ok := from.BuiltIn[x.name]; ok {
			a = r
		}
		if r, ok := to.BuiltIn[x.name]; ok {
			b = r
		}
		if !same(a, b) {
			out = append(out, ConfigChange{"builtIn", x.name, "/wmi " + x.name, "changed"})
		}
	}
	names := map[string]string{"alert": "Alert Opened", "resolved": "Alert Resolved", "answer": "Command Answer", "confirm": "Confirmation", "error": "Error"}
	for _, k := range MessageKinds {
		a, had := from.Messages[k]
		b, has := to.Messages[k]
		switch {
		case had && !has:
			out = append(out, ConfigChange{"message", k, names[k], "removed"})
		case !had && has:
			out = append(out, ConfigChange{"message", k, names[k], "added"})
		case had && !same(a, b):
			out = append(out, ConfigChange{"message", k, names[k], "changed"})
		}
	}
	if !same(from.Public, to.Public) {
		out = append(out, ConfigChange{"public", "public", "Public Status Command", "changed"})
	}
	if from.Defaults != to.Defaults {
		out = append(out, ConfigChange{"defaults", "defaults", "Message Defaults", "changed"})
	}
	return out
}

// stored is the document as the database has it.
type stored struct {
	draft, published         Config
	version, number          int
	publishedBy, draftBy     string
	publishedAt, draftUpdate *time.Time
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *Module) stored(ctx context.Context, q querier, lock bool) (stored, error) {
	s := stored{draft: emptyConfig(), published: emptyConfig()}
	var draft, published []byte
	sql := `SELECT draft,published,version,number,draft_by,draft_at,published_by,published_at FROM chatops_config WHERE tenant_id=$1`
	if lock {
		sql += ` FOR UPDATE`
	}
	err := q.QueryRow(ctx, sql, tenantOf(ctx)).Scan(&draft, &published, &s.version, &s.number, &s.draftBy, &s.draftUpdate, &s.publishedBy, &s.publishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		err = errors.Join(json.Unmarshal(draft, &s.draft), json.Unmarshal(published, &s.published))
	}
	s.draft, s.published = s.draft.filled(), s.published.filled()
	return s, err
}

type cachedConfig struct {
	config Config
	until  time.Time
}

// config is the published document of ctx's tenant, kept in memory for a
// moment. When it cannot be read, commands that need its rules are not
// answered, so the error goes to the caller.
func (m *Module) config(ctx context.Context) (Config, error) {
	t, now := tenant.Of(ctx), m.now()
	m.configMu.Lock()
	x, ok := m.configs[t]
	m.configMu.Unlock()
	if ok && now.Before(x.until) {
		return x.config, nil
	}
	s, err := m.stored(ctx, m.DB, false)
	if err != nil {
		return emptyConfig(), err
	}
	m.configMu.Lock()
	defer m.configMu.Unlock()
	if m.configs == nil {
		m.configs = map[tenant.ID]cachedConfig{}
	}
	maps.DeleteFunc(m.configs, func(_ tenant.ID, c cachedConfig) bool { return !now.Before(c.until) })
	m.configs[t] = cachedConfig{s.published, now.Add(configCached)}
	return s.published, nil
}

func (m *Module) forgetConfig(ctx context.Context) {
	m.configMu.Lock()
	defer m.configMu.Unlock()
	delete(m.configs, tenant.Of(ctx))
}

// change edits the stored document in a transaction. edit gets it as it is
// and changes it; version is the one the caller read.
func (m *Module) change(ctx context.Context, version int, edit func(tx pgx.Tx, s *stored) error) (stored, error) {
	var s stored
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO chatops_config(tenant_id,id) VALUES($1,$2) ON CONFLICT DO NOTHING`, tenantOf(ctx), platform.ID()); err != nil {
			return err
		}
		var err error
		if s, err = m.stored(ctx, tx, true); err != nil {
			return err
		}
		if s.version != version {
			return refuse(409, "Someone else changed the ChatOps draft. Reload it and try again.")
		}
		if err := edit(tx, &s); err != nil {
			return err
		}
		s.version++
		draft, _ := json.Marshal(s.draft)
		published, _ := json.Marshal(s.published)
		_, err = tx.Exec(ctx, `UPDATE chatops_config SET draft=$2,published=$3,version=$4,number=$5,draft_by=$6,draft_at=$7,published_by=$8,published_at=$9 WHERE tenant_id=$1`,
			tenantOf(ctx), draft, published, s.version, s.number, s.draftBy, s.draftUpdate, s.publishedBy, s.publishedAt)
		return err
	})
	return s, err
}
