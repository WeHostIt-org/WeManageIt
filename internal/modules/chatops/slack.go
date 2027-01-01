package chatops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Slack signs every request with the app's signing secret (v0: HMAC-SHA256
// over the version, the timestamp and the body). Slash commands arrive as a
// form, button presses as JSON inside one. Answers are ephemeral messages.

const slackAPI = "https://slack.com/api"

var slackTeam = regexp.MustCompile(`^T[A-Z0-9]{4,20}$`)

var _ = provider(&Provider{
	Name: "slack", Label: "Slack",
	Settings: []string{"teamId"}, Secrets: []string{"botToken", "signingSecret"},
	DialSettings: []string{"teamId"}, DialSecrets: []string{"botToken", "appToken"}, Dial: slackDial,
	Check: func(c Connection) error {
		if !slackTeam.MatchString(c.Settings["teamId"]) {
			return refuse(400, "The workspace ID starts with T, such as T0EXAMPLE")
		}
		return nil
	},
	Private: true,
	Verify:  verifySlack,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error) {
		// What only one person sees cannot be changed later.
		_, err := m.slackSend(ctx, c, "chat.postEphemeral", msg, map[string]any{"channel": e.ChannelID, "user": e.UserID})
		return "", err
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		more := map[string]any{"channel": channel}
		if thread != "" {
			more["thread_ts"] = thread
		}
		return m.slackSend(ctx, c, "chat.postMessage", msg, more)
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		_, err := m.slackSend(ctx, c, "chat.update", msg, map[string]any{"channel": channel, "ts": message})
		return err
	},
	Pin: func(ctx context.Context, m *Module, c Connection, channel, message string) error {
		_, err := m.slack(ctx, c, "pins.add", map[string]any{"channel": channel, "timestamp": message})
		return err
	},
	Room: slackRoom,
	Close: func(ctx context.Context, m *Module, c Connection, p place, own bool) error {
		if !own {
			return nil
		}
		_, err := m.slack(ctx, c, "conversations.archive", map[string]any{"channel": p.Channel})
		return err
	},
	Direct: func(ctx context.Context, m *Module, c Connection, user string) (string, error) {
		// Slack takes a person's ID as the channel: the app's own messages.
		return user, nil
	},
	Open:      slackOpen,
	MaxFields: 20,
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if _, err := m.slack(ctx, c, "auth.test", map[string]any{}); err != nil {
			return "", err
		}
		if c.DialOut {
			return "The bot token works. In the app's settings, turn on Socket Mode and add the slash command /wmi.", nil
		}
		return "The bot token works. In the app's settings, use " + endpoint + " as the Request URL of the /wmi slash command and of Interactivity.", nil
	},
})

// slack calls a Slack method, which reports errors inside a 200.
func (m *Module) slack(ctx context.Context, c Connection, method string, body map[string]any) (string, error) {
	var out struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		TS    string `json:"ts"`
		Team  string `json:"team_id"`
	}
	if err := m.call(ctx, c, "POST", m.address(c, slackAPI)+"/"+method, bearer(c.secrets["botToken"]), body, &out); err != nil {
		return "", err
	}
	if !out.OK {
		return "", errors.New("Slack answered: " + clip(c.scrub(oneLine(out.Error)), 200))
	}
	if method == "auth.test" && out.Team != "" && out.Team != c.Settings["teamId"] {
		return "", errors.New("the bot token belongs to another Slack workspace")
	}
	return out.TS, nil
}

// slackRoom is a channel as open as the one beside it. The people of a
// private one are invited, because nobody else could find it.
func slackRoom(ctx context.Context, m *Module, c Connection, channel, name string) (place, error) {
	ask := func(method string, in map[string]any, out any) error {
		q := url.Values{}
		for k, v := range in {
			q.Set(k, fmt.Sprint(v))
		}
		var ok struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		var raw json.RawMessage
		if err := m.send(ctx, c, "POST", m.address(c, slackAPI)+"/"+method, bearer(c.secrets["botToken"]), "application/x-www-form-urlencoded", []byte(q.Encode()), &raw); err != nil {
			return err
		}
		if json.Unmarshal(raw, &ok) != nil || !ok.OK {
			return errors.New("Slack answered: " + clip(oneLine(ok.Error), 100))
		}
		return json.Unmarshal(raw, out)
	}
	var info, made struct {
		Channel struct {
			ID      string `json:"id"`
			Private bool   `json:"is_private"`
		} `json:"channel"`
	}
	if err := ask("conversations.info", map[string]any{"channel": channel}, &info); err != nil {
		return place{}, err
	}
	if err := ask("conversations.create", map[string]any{"name": clip(name, 80), "is_private": info.Channel.Private}, &made); err != nil {
		return place{}, err
	}
	if made.Channel.ID == "" {
		return place{}, errors.New("Slack made no channel")
	}
	if info.Channel.Private {
		var people struct {
			Members []string `json:"members"`
		}
		err := ask("conversations.members", map[string]any{"channel": channel, "limit": 100}, &people)
		if err == nil && len(people.Members) > 0 {
			// The bot itself is among them, which Slack may complain about.
			err = ask("conversations.invite", map[string]any{"channel": made.Channel.ID, "users": strings.Join(people.Members, ","), "force": true}, &struct{}{})
		}
		if err != nil {
			slog.WarnContext(ctx, "ChatOps: people could not be invited to an incident's channel", "connection", c.ID, "error", err)
		}
	}
	return place{Channel: made.Channel.ID, Link: "https://slack.com/app_redirect?team=" + c.Settings["teamId"] + "&channel=" + made.Channel.ID}, nil
}

// slackOpen shows a form.
func slackOpen(ctx context.Context, m *Module, c Connection, e Event, f Form) error {
	text := func(s string, most int) map[string]any {
		return map[string]any{"type": "plain_text", "text": clip(s, most), "emoji": false}
	}
	blocks := []map[string]any{}
	for _, x := range f.Fields {
		in := map[string]any{"type": "plain_text_input", "action_id": "value", "multiline": x.Long, "max_length": 2000}
		if x.Value != "" {
			in["initial_value"] = clip(x.Value, 2000)
		}
		if len(x.Choices) > 0 {
			options := []map[string]any{}
			in = map[string]any{"type": "static_select", "action_id": "value"}
			for _, v := range x.Choices {
				o := map[string]any{"text": text(v.Name, 75), "value": v.Value}
				if strings.EqualFold(v.Value, x.Value) {
					in["initial_option"] = o
				}
				options = append(options, o)
			}
			in["options"] = options
		}
		block := map[string]any{"type": "input", "block_id": x.Name, "optional": !x.Required, "label": text(x.Label, 200), "element": in}
		if x.Help != "" {
			block["hint"] = text(x.Help, 200)
		}
		blocks = append(blocks, block)
	}
	_, err := m.slack(ctx, c, "views.open", map[string]any{"trigger_id": e.Trigger, "view": map[string]any{"type": "modal", "callback_id": f.ID, "private_metadata": e.ChannelID,
		"title": text(oneLine(f.Title), 24), "submit": text("Continue", 24), "close": text("Cancel", 24), "blocks": blocks}})
	return err
}

var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// slackMessage writes a message; picture is the block of one that was
// uploaded, or nil.
func slackMessage(msg Message, picture map[string]any) map[string]any {
	// Slack reads &, < and > as markup; everything Core writes is escaped,
	// so text cannot mention a channel or hide a link.
	esc := msg
	esc.Title = slackEscape.Replace(msg.Title)
	esc.Lines = make([]string, len(msg.Lines))
	for i, l := range msg.Lines {
		esc.Lines[i] = slackEscape.Replace(l)
	}
	facts := []map[string]any{}
	if !msg.Compact {
		for _, f := range msg.Fields {
			facts = append(facts, map[string]any{"type": "mrkdwn", "text": "*" + f.Name + "*\n" + clip(slackEscape.Replace(plain(f.Value)), 1000), "verbatim": true})
		}
		esc.Fields = nil
	} else {
		esc.Fields = slices.Clone(msg.Fields)
		for i := range esc.Fields {
			esc.Fields[i].Value = slackEscape.Replace(esc.Fields[i].Value)
		}
	}
	text := markdown(esc, "*", 2900)
	// verbatim and parse stop Slack from making links and mentions itself.
	blocks := []map[string]any{{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text, "verbatim": true}}}
	if len(facts) > 0 {
		blocks = append(blocks, map[string]any{"type": "section", "fields": facts})
	}
	if picture != nil {
		blocks = append(blocks, picture)
	}
	elements := []map[string]any{}
	for i, b := range msg.Buttons {
		x := map[string]any{"type": "button", "action_id": "wmi_" + strconv.Itoa(i), "value": b.Value, "text": map[string]string{"type": "plain_text", "text": clip(b.Label, 75)}}
		if b.Danger {
			x["style"] = "danger"
		}
		elements = append(elements, x)
	}
	for i, l := range msg.Links {
		elements = append(elements, map[string]any{"type": "button", "action_id": "wmi_link_" + strconv.Itoa(i), "url": l.URL, "text": map[string]string{"type": "plain_text", "text": clip(l.Label, 75)}})
	}
	if len(elements) > 0 {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": elements})
	}
	if msg.Color != 0 {
		// Only an attachment has a bar in a color. The title is its fallback,
		// because a text beside it would be shown too.
		return map[string]any{"attachments": []map[string]any{{"color": fmt.Sprintf("#%06x", msg.Color), "fallback": clip(text, 300), "blocks": blocks}}, "blocks": []any{}, "text": "", "parse": "none", "link_names": false, "unfurl_links": false, "unfurl_media": false}
	}
	return map[string]any{"attachments": []any{}, "text": text, "blocks": blocks, "parse": "none", "link_names": false, "unfurl_links": false, "unfurl_media": false}
}

func slackSignature(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("v0:" + ts + ":"))
	mac.Write(body)
	return "v0=" + hex.EncodeToString(mac.Sum(nil))
}

func verifySlack(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	ts, sig := r.Header.Get("X-Slack-Request-Timestamp"), r.Header.Get("X-Slack-Signature")
	at, ok := unix(ts)
	secret := c.secrets["signingSecret"]
	if secret == "" || !ok || !hmac.Equal([]byte(sig), []byte(slackSignature(secret, ts, body))) || !m.fresh(at) {
		return Inbound{}, errUnverified
	}
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind == "application/json" {
		var x struct {
			Type      string `json:"type"`
			Challenge string `json:"challenge"`
		}
		_ = json.Unmarshal(body, &x)
		if x.Type == "url_verification" {
			return Inbound{Answer: map[string]string{"challenge": x.Challenge}}, nil
		}
		return Inbound{Answer: map[string]any{}}, nil
	}
	f, err := url.ParseQuery(string(body))
	if err != nil {
		return Inbound{}, errUnverified
	}
	// The signature covers the time and the whole body, so it names the
	// delivery.
	return readSlack(c, digest("slack", sig), f)
}

// readSlack reads a command or an interaction that is known to be Slack's.
func readSlack(c Connection, id string, f url.Values) (Inbound, error) {
	e := Event{ID: id}
	team := f.Get("team_id")
	if p := f.Get("payload"); p != "" {
		var x struct {
			Type string `json:"type"`
			Team struct {
				ID string `json:"id"`
			} `json:"team"`
			User struct {
				ID       string `json:"id"`
				Username string `json:"username"`
			} `json:"user"`
			Channel struct {
				ID string `json:"id"`
			} `json:"channel"`
			Message struct {
				TS   string `json:"ts"`
				Text string `json:"text"`
			} `json:"message"`
			Callback string `json:"callback_id"`
			Actions  []struct {
				Value string `json:"value"`
			} `json:"actions"`
			Trigger string `json:"trigger_id"`
			// View is a form that was sent.
			View struct {
				ID       string `json:"id"`
				Callback string `json:"callback_id"`
				Private  string `json:"private_metadata"`
				State    struct {
					Values map[string]map[string]struct {
						Value    string `json:"value"`
						Selected *struct {
							Value string `json:"value"`
						} `json:"selected_option"`
					} `json:"values"`
				} `json:"state"`
			} `json:"view"`
		}
		if json.Unmarshal([]byte(p), &x) != nil {
			return Inbound{}, errUnverified
		}
		team = x.Team.ID
		e.UserID, e.UserName, e.ChannelID, e.MessageID = x.User.ID, x.User.Username, x.Channel.ID, x.Message.TS
		if x.Type == "block_actions" && len(x.Actions) == 1 {
			e.Value, e.Trigger = x.Actions[0].Value, x.Trigger
		}
		if x.Type == "message_action" && x.Callback == "wmi_issue" {
			e.Words, e.Trigger, e.Quote = []string{"issue"}, x.Trigger, &Quote{Text: x.Message.Text}
		}
		if x.Type == "view_submission" && x.View.Callback != "" {
			// The channel is where the form was opened; Slack keeps it for the
			// app and people cannot change it.
			e.Form, e.ChannelID, e.Named = x.View.Callback, x.View.Private, map[string]string{}
			for name, part := range x.View.State.Values {
				for _, v := range part {
					e.Named[name] = v.Value
					if v.Selected != nil {
						e.Named[name] = v.Selected.Value
					}
				}
			}
		}
	} else {
		e.UserID, e.UserName, e.ChannelID, e.Text = f.Get("user_id"), f.Get("user_name"), f.Get("channel_id"), strings.TrimSpace(f.Get("text"))
		e.Trigger = f.Get("trigger_id")
		if e.Slash = strings.TrimPrefix(f.Get("command"), "/"); e.Slash == "wmi" {
			e.Slash = ""
		}
		if e.Text == "" && e.Slash == "" {
			e.Text = "help"
		}
	}
	if team != c.Settings["teamId"] || e.UserID == "" {
		return Inbound{}, errUnverified
	}
	if e.Text == "" && e.Value == "" && e.Slash == "" && e.Form == "" && e.Quote == nil {
		// A link button's press, or an interaction Core does not use.
		return Inbound{Answer: map[string]any{}}, nil
	}
	return Inbound{Events: []Event{e}}, nil
}
