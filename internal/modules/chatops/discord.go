package chatops

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform/tenant"
)

// Discord posts interactions (slash commands and button presses) signed
// with the application's Ed25519 key over the timestamp and the body.
// Answers are seen only by the person who asked.

var snowflake = regexp.MustCompile(`^[0-9]{5,25}$`)

// quoteIssue is the name of the action that makes an issue from a message.
const quoteIssue = "Create Work Issue"

const discordAPI = "https://discord.com/api/v10"

var _ = provider(&Provider{
	Name: "discord", Label: "Discord",
	Settings: []string{"applicationId", "publicKey"}, Secrets: []string{"botToken"},
	DialSettings: []string{"applicationId"}, DialSecrets: []string{"botToken"}, Dial: discordDial,
	Check: func(c Connection) error {
		if !snowflake.MatchString(c.Settings["applicationId"]) {
			return refuse(400, "The application ID is a number from the application's General Information page")
		}
		if c.DialOut {
			return nil
		}
		if k, err := hex.DecodeString(c.Settings["publicKey"]); err != nil || len(k) != ed25519.PublicKeySize {
			return refuse(400, "The public key is 64 hexadecimal characters from the application's General Information page")
		}
		return nil
	},
	Private: true,
	Verify:  verifyDiscord,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error) {
		if e.Token == "" {
			return "", errors.New("there is no interaction to answer")
		}
		// The interaction's own token answers it; no bot token is needed.
		// Answering again changes the answer.
		return "", m.discordSend(ctx, c, "PATCH", m.address(c, discordAPI)+"/webhooks/"+c.Settings["applicationId"]+"/"+url.PathEscape(e.Token)+"/messages/@original", nil, msg, nil, nil)
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		more := map[string]any{}
		if thread != "" {
			more["message_reference"] = map[string]any{"message_id": thread, "fail_if_not_exists": false}
		}
		var out struct {
			ID     string             `json:"id"`
			Embeds *[]json.RawMessage `json:"embeds"`
		}
		address := m.address(c, discordAPI) + "/channels/" + url.PathEscape(channel) + "/messages"
		err := m.discordSend(ctx, c, "POST", address, discordAuth(c), msg, more, &out)
		if err == nil && (msg.Color != 0 || len(msg.Fields) > 0) && out.Embeds != nil && len(*out.Embeds) == 0 && out.ID != "" {
			// Without the Embed Links permission Discord drops the panel and
			// keeps an empty message.
			err = m.call(ctx, c, "PATCH", address+"/"+url.PathEscape(out.ID), discordAuth(c), discordMessage(msg.unpictured().flat()), nil)
		}
		return out.ID, err
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		return m.discordSend(ctx, c, "PATCH", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(message), discordAuth(c), msg, nil, nil)
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if err := discordAnnounce(ctx, m, c); err != nil {
			return "", err
		}
		if c.DialOut {
			return "The /wmi command is registered. Leave the application's Interactions Endpoint URL empty: WeManageIt connects to Discord.", nil
		}
		return "The /wmi command is registered. Now set the application's Interactions Endpoint URL to " + endpoint + ".", nil
	},
	Pin: func(ctx context.Context, m *Module, c Connection, channel, message string) error {
		return m.call(ctx, c, "PUT", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel)+"/messages/pins/"+url.PathEscape(message), discordAuth(c), nil, nil)
	},
	Thread: discordThread,
	Room:   discordRoom,
	Close: func(ctx context.Context, m *Module, c Connection, p place, own bool) error {
		in := map[string]any{"archived": true}
		if own {
			// A channel cannot be closed, so its name says it.
			var now struct {
				Name string `json:"name"`
			}
			if err := m.call(ctx, c, "GET", m.address(c, discordAPI)+"/channels/"+url.PathEscape(p.Channel), discordAuth(c), nil, &now); err != nil {
				return err
			}
			in = map[string]any{"name": clip("closed-"+strings.TrimPrefix(now.Name, "closed-"), 100)}
		}
		return m.call(ctx, c, "PATCH", m.address(c, discordAPI)+"/channels/"+url.PathEscape(p.Channel), discordAuth(c), in, nil)
	},
	Direct: func(ctx context.Context, m *Module, c Connection, user string) (string, error) {
		var out struct {
			ID string `json:"id"`
		}
		err := m.call(ctx, c, "POST", m.address(c, discordAPI)+"/users/@me/channels", discordAuth(c), map[string]string{"recipient_id": user}, &out)
		return out.ID, err
	},
	Announce:  discordAnnounce,
	Suggested: discordSuggested,
	Modal:     discordModal,
	MaxFields: 5,
})

type discordChannel struct {
	ID         string            `json:"id"`
	Guild      string            `json:"guild_id"`
	Parent     *string           `json:"parent_id"`
	Overwrites []json.RawMessage `json:"permission_overwrites"`
}

func (x discordChannel) place(guild string) place {
	return place{Channel: x.ID, Link: "https://discord.com/channels/" + guild + "/" + x.ID}
}

// discordThread is a thread under a message, which Discord keeps for a week
// after the last word.
func discordThread(ctx context.Context, m *Module, c Connection, channel, message, name string) (place, error) {
	var out discordChannel
	err := m.call(ctx, c, "POST", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(message)+"/threads", discordAuth(c), map[string]any{"name": clip(name, 100), "auto_archive_duration": 10080}, &out)
	if err == nil && out.ID == "" {
		err = errors.New("Discord made no thread")
	}
	return out.place(out.Guild), err
}

// discordRoom is a channel in the same category that the same people see.
func discordRoom(ctx context.Context, m *Module, c Connection, channel, name string) (place, error) {
	var beside, out discordChannel
	if err := m.call(ctx, c, "GET", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel), discordAuth(c), nil, &beside); err != nil {
		return place{}, err
	}
	if !snowflake.MatchString(beside.Guild) {
		return place{}, errors.New("the channel is not in a Discord server")
	}
	in := map[string]any{"name": name, "type": 0, "parent_id": beside.Parent, "permission_overwrites": append([]json.RawMessage{}, beside.Overwrites...)}
	err := m.call(ctx, c, "POST", m.address(c, discordAPI)+"/guilds/"+beside.Guild+"/channels", discordAuth(c), in, &out)
	if err == nil && out.ID == "" {
		err = errors.New("Discord made no channel")
	}
	return out.place(beside.Guild), err
}

// discordAnnounce registers /wmi and the administrators' commands that the
// connection's channels take. The list replaces the earlier one.
func discordAnnounce(ctx context.Context, m *Module, c Connection) error {
	ctx = tenant.With(ctx, c.tenant)
	cfg, err := m.config(ctx)
	if err != nil {
		return err
	}
	list := []map[string]any{{"name": "wmi", "type": 1, "description": "Ask WeManageIt", "options": discordCommands(&session{m: m, c: c})}}
	for _, x := range cfg.takenBy(c) {
		options := []map[string]any{}
		// Discord wants the required inputs first.
		for _, required := range []bool{true, false} {
			for _, in := range x.Inputs {
				if (in.Required && in.Default == "") != required {
					continue
				}
				help := in.Help
				if help == "" {
					help = map[string]string{"server": "A server", "website": "A website", "container": "A container, as server/container", "stack": "A stack"}[in.Type]
				}
				if help == "" {
					help = in.Name
				}
				o := map[string]any{"name": in.Name, "type": map[string]int{"number": 10, "boolean": 5}[in.Type], "required": required, "description": clip(help, 100)}
				if o["type"] == 0 {
					o["type"] = 3
				}
				if in.live() {
					o["autocomplete"] = true
				}
				if in.Type == "choice" {
					choices := []map[string]string{}
					for _, v := range in.Choices {
						choices = append(choices, map[string]string{"name": v, "value": v})
					}
					o["choices"] = choices
				}
				options = append(options, o)
			}
		}
		list = append(list, map[string]any{"name": x.Name, "type": 1, "description": clip(x.Help, 100), "options": options})
	}
	if cfg.publicIn(c) {
		list = append(list, map[string]any{"name": "status", "type": 1, "description": "How our services are doing", "options": []map[string]any{}})
	}
	if x, _ := specOf("issue"); (&session{m: m, c: c}).offered(x) && slices.ContainsFunc(c.Channels, func(ch Channel) bool { return slices.Contains(ch.Commands, x.group) }) {
		// An entry in the menu of every message, under Apps.
		list = append(list, map[string]any{"name": quoteIssue, "type": 3})
	}
	return m.call(ctx, c, "PUT", m.address(c, discordAPI)+"/applications/"+c.Settings["applicationId"]+"/commands", discordAuth(c), list, nil)
}

// discordInput is one input of a subcommand, in the order the command reads
// them; the ones that may be left out come last.
type discordInput struct {
	name, help string
	optional   bool
	choices    []string
	// list is what is suggested while it is typed (session.choices).
	list string
}

// The first inputs of page and issue may be left out: a form then asks.
var discordInputs = map[string][]discordInput{
	"link":       {{name: "code", help: "The code from Link Chat Account in WeManageIt"}},
	"status":     {{name: "name", help: "A server or monitor; leave out for all", optional: true, list: "status"}},
	"chart":      {{name: "server", help: "The server's name", list: "server"}, {name: "metric", help: "What to show", choices: []string{"cpu", "memory", "disk", "load"}}, {name: "time", help: "How far back, such as 6h or 7d", optional: true, list: "time"}},
	"ack":        {{name: "alert", help: "The alert's number", list: "alert"}},
	"silence":    {{name: "alert", help: "The alert's number", list: "alert"}, {name: "time", help: "For how long, such as 1h", optional: true, list: "time"}},
	"resolve":    {{name: "alert", help: "The alert's number", list: "alert"}},
	"incident":   {{name: "number", help: "The incident's number; leave out for all", optional: true, list: "incident"}, {name: "change", help: "Move it on", optional: true, choices: []string{"acknowledge", "investigate", "mitigate", "resolve", "note"}}, {name: "note", help: "A note for its timeline", optional: true}},
	"page":       {{name: "who", help: "An escalation policy or on-call schedule; leave out for a form", optional: true, list: "page"}, {name: "message", help: "What is wrong", optional: true}},
	"restart":    {{name: "container", help: "The server and container, as server/container", list: "container"}},
	"start":      {{name: "container", help: "The server and container, as server/container", list: "container"}},
	"stop":       {{name: "container", help: "The server and container, as server/container", list: "container"}},
	"logs":       {{name: "container", help: "The server and container, as server/container", list: "container"}, {name: "lines", help: "How many lines, up to 50", optional: true}},
	"deploy":     {{name: "stack", help: "The Stack's name", list: "stack"}},
	"backup":     {{name: "policy", help: "The backup policy; leave out for the list", optional: true, list: "backup"}},
	"run":        {{name: "name", help: "The Action or Procedure", list: "run"}, {name: "values", help: "Its inputs, as name=value name=value; leave out for a form", optional: true}},
	"approve":    {{name: "approval", help: "The approval's ID, from /wmi approvals", list: "approval"}},
	"deny":       {{name: "approval", help: "The approval's ID, from /wmi approvals", list: "approval"}, {name: "reason", help: "Why", optional: true}},
	"issue":      {{name: "project", help: "The project's key, such as OPS; leave out for a form", optional: true, list: "project"}, {name: "summary", help: "What the issue is about", optional: true}},
	"ask":        {{name: "question", help: "What to find out; it can only read"}},
	"killswitch": {{name: "switch", help: "A switch, or all; leave out to see them", optional: true, list: "switch"}},
}

// discordGroups are the entries that hold several commands: /wmi has at most
// 25 of its own.
var discordGroups = map[string]string{"container": "Start, stop and read containers", "list": "Read more lists"}

// discordCommands are /wmi's subcommands: the ones the connection has, so
// Discord lists each with its inputs.
func discordCommands(s *session) []map[string]any {
	out := []map[string]any{}
	groups := map[string]int{}
	add := func(name, help, under string) {
		inputs := []map[string]any{}
		for _, x := range discordInputs[name] {
			in := map[string]any{"name": x.name, "type": 3, "required": !x.optional, "description": x.help}
			if x.choices != nil {
				choices := []map[string]string{}
				for _, c := range x.choices {
					choices = append(choices, map[string]string{"name": c, "value": c})
				}
				in["choices"] = choices
			}
			if x.list != "" {
				in["autocomplete"] = true
			}
			inputs = append(inputs, in)
		}
		it := map[string]any{"name": name, "type": 1, "description": clip(help, 100), "options": inputs}
		if under == "" {
			out = append(out, it)
			return
		}
		i, there := groups[under]
		if !there {
			i = len(out)
			groups[under] = i
			out = append(out, map[string]any{"name": under, "type": 2, "description": discordGroups[under], "options": []map[string]any{}})
		}
		out[i]["options"] = append(out[i]["options"].([]map[string]any), it)
	}
	add("help", "The commands this channel allows", "")
	for _, x := range specs {
		if s.offered(x) {
			add(x.name, x.help, x.under)
		}
	}
	add("link", "Link this chat account to your WeManageIt account", "")
	add("unlink", "Stop this chat account from acting as you", "")
	add("whoami", "Who you act as, and this channel's ID", "")
	return out
}

type discordOption struct {
	Name    string          `json:"name"`
	Type    int             `json:"type"`
	Value   any             `json:"value"`
	Focused bool            `json:"focused"`
	Options []discordOption `json:"options"`
}

// discordWords is a subcommand as the words of a typed command. An input
// left out before one that was given is an empty word.
func discordWords(o discordOption) []string {
	words, skipped := []string{o.Name}, 0
	for _, x := range discordInputs[o.Name] {
		v := ""
		for _, in := range o.Options {
			if s, ok := in.Value.(string); ok && in.Name == x.name {
				v = strings.TrimSpace(clip(s, 2000))
			}
		}
		if v == "" {
			skipped++
			continue
		}
		for ; skipped > 0; skipped-- {
			words = append(words, "")
		}
		if o.Name == "run" && x.name == "values" {
			words = append(words, split(v)...)
			continue
		}
		words = append(words, v)
	}
	return words
}

// discordFocused is the input being typed, with its text.
func discordFocused(list []discordOption) (string, string, bool) {
	for _, o := range list {
		if o.Focused {
			text, _ := o.Value.(string)
			return o.Name, clip(text, 200), true
		}
	}
	return "", "", false
}

func discordSuggested(list []Choice) any {
	choices := []map[string]string{}
	for _, x := range list {
		choices = append(choices, map[string]string{"name": clip(x.Name, 100), "value": x.Value})
	}
	return map[string]any{"type": 8, "data": map[string]any{"choices": choices}}
}

// discordModal writes a form. Every field is in a Label, which may hold a
// text box or a list.
func discordModal(f Form) any {
	parts := []map[string]any{}
	for _, x := range f.Fields {
		in := map[string]any{"type": 4, "custom_id": x.Name, "style": 1, "max_length": 1000, "required": x.Required}
		if x.Long {
			in["style"] = 2
		}
		if x.Value != "" {
			in["value"] = clip(x.Value, 1000)
		}
		if len(x.Choices) > 0 {
			options := []map[string]any{}
			for _, c := range x.Choices {
				o := map[string]any{"label": clip(c.Name, 100), "value": c.Value}
				if strings.EqualFold(c.Value, x.Value) {
					o["default"] = true
				}
				options = append(options, o)
			}
			in = map[string]any{"type": 3, "custom_id": x.Name, "options": options, "required": x.Required}
			if !x.Required {
				in["min_values"] = 0
			}
		}
		part := map[string]any{"type": 18, "label": clip(x.Label, 45), "component": in}
		if x.Help != "" {
			part["description"] = clip(x.Help, 100)
		}
		parts = append(parts, part)
	}
	return map[string]any{"type": 9, "data": map[string]any{"custom_id": f.ID, "title": clip(oneLine(f.Title), 45), "components": parts}}
}

func discordAuth(c Connection) map[string]string {
	return map[string]string{"Authorization": "Bot " + c.secrets["botToken"]}
}

func discordMessage(msg Message) map[string]any {
	row := []map[string]any{}
	for _, b := range msg.Buttons {
		style := 2
		if b.Danger {
			style = 4
		}
		row = append(row, map[string]any{"type": 2, "style": style, "label": clip(b.Label, 80), "custom_id": b.Value})
	}
	for _, l := range msg.Links {
		row = append(row, map[string]any{"type": 2, "style": 5, "label": clip(l.Label, 80), "url": l.URL})
	}
	components := []map[string]any{}
	for len(row) > 0 {
		n := min(5, len(row))
		components = append(components, map[string]any{"type": 1, "components": row[:n]})
		row = row[n:]
	}
	// Every part is always sent, so an edit also takes away what the message
	// had before.
	out := map[string]any{"content": "", "embeds": []any{}, "components": components, "allowed_mentions": map[string]any{"parse": []string{}}, "attachments": []any{}}
	if msg.Picture != nil {
		out["attachments"] = []any{map[string]any{"id": 0, "filename": "chart.png", "description": msg.Picture.Alt}}
	}
	if msg.Color == 0 && len(msg.Fields) == 0 {
		out["content"] = markdown(msg, "**", 1900)
		return out
	}
	text := msg
	text.Title, text.Fields = "", nil
	embed := map[string]any{"title": clip(plain(msg.Title), 250)}
	fields := []map[string]any{}
	if msg.Compact {
		text.Fields, text.Compact = msg.Fields, true
	} else {
		for _, f := range msg.Fields {
			fields = append(fields, map[string]any{"name": f.Name, "value": clip(plain(f.Value), 1000), "inline": true})
		}
	}
	embed["description"], embed["fields"] = markdown(text, "**", 3800), fields
	if msg.Color != 0 {
		embed["color"] = msg.Color
	}
	if msg.Picture != nil {
		embed["image"] = map[string]string{"url": "attachment://chart.png"}
	}
	out["embeds"] = []any{embed}
	return out
}

func verifyDiscord(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	key, err := hex.DecodeString(c.Settings["publicKey"])
	sig, sigErr := hex.DecodeString(r.Header.Get("X-Signature-Ed25519"))
	ts := r.Header.Get("X-Signature-Timestamp")
	at, ok := unix(ts)
	if err != nil || sigErr != nil || !ok || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize ||
		!ed25519.Verify(key, append([]byte(ts), body...), sig) || !m.fresh(at) {
		return Inbound{}, errUnverified
	}
	return readDiscord(c, body)
}

// readDiscord reads an interaction that is known to be Discord's.
func readDiscord(c Connection, body []byte) (Inbound, error) {
	var in struct {
		ID            string `json:"id"`
		ApplicationID string `json:"application_id"`
		Type          int    `json:"type"`
		Token         string `json:"token"`
		ChannelID     string `json:"channel_id"`
		GuildID       string `json:"guild_id"`
		Member        struct {
			User  discordUser `json:"user"`
			Roles []string    `json:"roles"`
		} `json:"member"`
		User    discordUser `json:"user"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		Data struct {
			CustomID string          `json:"custom_id"`
			Options  []discordOption `json:"options"`
			Name     string          `json:"name"`
			Type     int             `json:"type"`
			Target   string          `json:"target_id"`
			Resolved struct {
				Messages map[string]struct {
					Content string      `json:"content"`
					Author  discordUser `json:"author"`
				} `json:"messages"`
			} `json:"resolved"`
			// Components are a form's fields.
			Components []struct {
				Component struct {
					CustomID string   `json:"custom_id"`
					Value    string   `json:"value"`
					Values   []string `json:"values"`
				} `json:"component"`
			} `json:"components"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return Inbound{}, errUnverified
	}
	if in.Type == 1 {
		return Inbound{Answer: map[string]int{"type": 1}}, nil
	}
	if in.ApplicationID != c.Settings["applicationId"] {
		return Inbound{}, errUnverified
	}
	u := in.Member.User
	if u.ID == "" {
		u = in.User
	}
	e := Event{ID: digest("discord", in.ID), UserID: u.ID, UserName: u.Username, ChannelID: in.ChannelID, MessageID: in.Message.ID, Token: in.Token, Roles: in.Member.Roles}
	switch in.Type {
	case 4:
		if u.ID == "" || u.Bot {
			return Inbound{}, errUnverified
		}
		a := Ask{Event: e}
		options := in.Data.Options
		if in.Data.Name != "wmi" {
			a.Event.Slash = in.Data.Name
		} else {
			for len(options) > 0 && options[0].Type == 2 {
				options = options[0].Options
			}
			if len(options) != 1 || options[0].Type != 1 {
				return Inbound{Answer: discordSuggested(nil)}, nil
			}
			a.Event.Words, options = []string{options[0].Name}, options[0].Options
		}
		var ok bool
		if a.Input, a.Text, ok = discordFocused(options); !ok {
			return Inbound{Answer: discordSuggested(nil)}, nil
		}
		return Inbound{Ask: &a}, nil
	case 5:
		if e.Form = in.Data.CustomID; e.Form == "" {
			return Inbound{}, errUnverified
		}
		e.Named = map[string]string{}
		for _, x := range in.Data.Components {
			v := x.Component.Value
			if len(x.Component.Values) > 0 {
				v = x.Component.Values[0]
			}
			e.Named[x.Component.CustomID] = v
		}
	case 2:
		if in.Data.Type == 3 {
			said, there := in.Data.Resolved.Messages[in.Data.Target]
			if !there || in.Data.Name != quoteIssue {
				return Inbound{Answer: map[string]int{"type": 6}}, nil
			}
			link := ""
			if snowflake.MatchString(in.GuildID) && snowflake.MatchString(in.ChannelID) && snowflake.MatchString(in.Data.Target) {
				link = "https://discord.com/channels/" + in.GuildID + "/" + in.ChannelID + "/" + in.Data.Target
			}
			e.Words, e.Quote = []string{"issue"}, &Quote{Text: said.Content, Author: said.Author.Username, Link: link}
			break
		}
		if in.Data.Name != "" && in.Data.Name != "wmi" {
			e.Slash, e.Named = in.Data.Name, map[string]string{}
			for _, o := range in.Data.Options {
				switch v := o.Value.(type) {
				case string:
					e.Named[o.Name] = clip(v, 2000)
				case float64:
					e.Named[o.Name] = strconv.FormatFloat(v, 'f', -1, 64)
				case bool:
					e.Named[o.Name] = strconv.FormatBool(v)
				}
			}
			break
		}
		for _, o := range in.Data.Options {
			if o.Type == 2 && len(o.Options) == 1 {
				o = o.Options[0]
			}
			if o.Type == 1 {
				e.Words = discordWords(o)
			} else if s, ok := o.Value.(string); ok && o.Name == "command" {
				// How /wmi was registered up to 1.50.
				e.Text, e.Outdated = strings.TrimSpace(s), true
			}
		}
		if e.Text == "" && len(e.Words) == 0 {
			e.Text = "help"
		}
	case 3:
		e.Value = in.Data.CustomID
	default:
		return Inbound{Answer: map[string]int{"type": 6}}, nil
	}
	if in.ID == "" || u.ID == "" || u.Bot {
		return Inbound{}, errUnverified
	}
	// 5 defers the answer; 64 shows it to the person only.
	return Inbound{Events: []Event{e}, Ack: map[string]any{"type": 5, "data": map[string]int{"flags": 64}}}, nil
}

type discordUser struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Bot      bool   `json:"bot"`
}
