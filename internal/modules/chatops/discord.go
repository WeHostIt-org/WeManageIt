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
	"strings"
)

// Discord posts interactions (slash commands and button presses) signed
// with the application's Ed25519 key over the timestamp and the body.
// Answers are seen only by the person who asked.

var snowflake = regexp.MustCompile(`^[0-9]{5,25}$`)

const discordAPI = "https://discord.com/api/v10"

var _ = provider(&Provider{
	Name: "discord", Label: "Discord",
	Settings: []string{"applicationId", "publicKey"}, Secrets: []string{"botToken"},
	Check: func(c Connection) error {
		if !snowflake.MatchString(c.Settings["applicationId"]) {
			return refuse(400, "The application ID is a number from the application's General Information page")
		}
		if k, err := hex.DecodeString(c.Settings["publicKey"]); err != nil || len(k) != ed25519.PublicKeySize {
			return refuse(400, "The public key is 64 hexadecimal characters from the application's General Information page")
		}
		return nil
	},
	Verify: verifyDiscord,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) error {
		if e.Token == "" {
			return errors.New("there is no interaction to answer")
		}
		// The interaction's own token answers it; no bot token is needed.
		return m.call(ctx, c, "PATCH", m.address(c, discordAPI)+"/webhooks/"+c.Settings["applicationId"]+"/"+url.PathEscape(e.Token)+"/messages/@original", nil, discordMessage(msg), nil)
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		body := discordMessage(msg)
		if thread != "" {
			body["message_reference"] = map[string]any{"message_id": thread, "fail_if_not_exists": false}
		}
		var out struct {
			ID string `json:"id"`
		}
		err := m.call(ctx, c, "POST", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel)+"/messages", discordAuth(c), body, &out)
		return out.ID, err
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		return m.call(ctx, c, "PATCH", m.address(c, discordAPI)+"/channels/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(message), discordAuth(c), discordMessage(msg), nil)
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		cmd := []map[string]any{{"name": "wmi", "type": 1, "description": "Ask WeManageIt", "options": discordCommands(&session{m: m, c: c})}}
		if err := m.call(ctx, c, "PUT", m.address(c, discordAPI)+"/applications/"+c.Settings["applicationId"]+"/commands", discordAuth(c), cmd, nil); err != nil {
			return "", err
		}
		return "The /wmi command is registered. Now set the application's Interactions Endpoint URL to " + endpoint + ".", nil
	},
})

// discordInput is one input of a subcommand, in the order the command reads
// them; the ones that may be left out come last.
type discordInput struct {
	name, help string
	optional   bool
	choices    []string
}

var discordInputs = map[string][]discordInput{
	"link":    {{name: "code", help: "The code from Link Chat Account in WeManageIt"}},
	"status":  {{name: "name", help: "A server or monitor; leave out for all", optional: true}},
	"chart":   {{name: "server", help: "The server's name"}, {name: "metric", help: "What to show", choices: []string{"cpu", "memory", "disk", "load"}}, {name: "time", help: "How far back, such as 6h or 7d", optional: true}},
	"ack":     {{name: "alert", help: "The alert's number"}},
	"silence": {{name: "alert", help: "The alert's number"}, {name: "time", help: "For how long, such as 1h", optional: true}},
	"resolve": {{name: "alert", help: "The alert's number"}},
	"page":    {{name: "who", help: "An escalation policy or on-call schedule"}, {name: "message", help: "What is wrong"}},
	"restart": {{name: "container", help: "The server and container, as server/container"}},
	"run":     {{name: "name", help: "The Action or Procedure"}, {name: "values", help: "Its inputs, as name=value name=value", optional: true}},
	"approve": {{name: "approval", help: "The approval's ID, from /wmi approvals"}},
	"deny":    {{name: "approval", help: "The approval's ID, from /wmi approvals"}, {name: "reason", help: "Why", optional: true}},
	"issue":   {{name: "project", help: "The project's key, such as OPS"}, {name: "summary", help: "What the issue is about"}},
}

// discordCommands are /wmi's subcommands: the ones the connection has, so
// Discord lists each with its inputs.
func discordCommands(s *session) []map[string]any {
	out := []map[string]any{}
	add := func(name, help string) {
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
			inputs = append(inputs, in)
		}
		out = append(out, map[string]any{"name": name, "type": 1, "description": clip(help, 100), "options": inputs})
	}
	add("help", "The commands this channel allows")
	for _, x := range specs {
		if s.offered(x) {
			add(x.name, x.help)
		}
	}
	add("link", "Link this chat account to your WeManageIt account")
	add("unlink", "Stop this chat account from acting as you")
	add("whoami", "Who you act as, and this channel's ID")
	return out
}

type discordOption struct {
	Name    string          `json:"name"`
	Type    int             `json:"type"`
	Value   any             `json:"value"`
	Options []discordOption `json:"options"`
}

// discordWords is a subcommand as the words of a typed command.
func discordWords(o discordOption) []string {
	words := []string{o.Name}
	for _, x := range discordInputs[o.Name] {
		for _, in := range o.Options {
			v, ok := in.Value.(string)
			if v = strings.TrimSpace(clip(v, 2000)); !ok || in.Name != x.name || v == "" {
				continue
			}
			if o.Name == "run" && x.name == "values" {
				words = append(words, split(v)...)
				continue
			}
			words = append(words, v)
		}
	}
	return words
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
	return map[string]any{"content": markdown(msg, "**", 1900), "components": components, "allowed_mentions": map[string]any{"parse": []string{}}}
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
	var in struct {
		ID            string `json:"id"`
		ApplicationID string `json:"application_id"`
		Type          int    `json:"type"`
		Token         string `json:"token"`
		ChannelID     string `json:"channel_id"`
		Member        struct {
			User discordUser `json:"user"`
		} `json:"member"`
		User    discordUser `json:"user"`
		Message struct {
			ID string `json:"id"`
		} `json:"message"`
		Data struct {
			CustomID string          `json:"custom_id"`
			Options  []discordOption `json:"options"`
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
	e := Event{ID: digest("discord", in.ID), UserID: u.ID, UserName: u.Username, ChannelID: in.ChannelID, MessageID: in.Message.ID, Token: in.Token}
	switch in.Type {
	case 2:
		for _, o := range in.Data.Options {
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
