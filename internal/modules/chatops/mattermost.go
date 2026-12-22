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
	"strconv"
	"strings"
	"time"
)

// Mattermost sends a slash command with the command's token. Button presses
// carry no token, so Core signs each button: the signature covers the
// connection, the channel, the button, when it stops working, and the post
// it is under or, in an ephemeral answer, the one person who sees it.
// Mattermost does not show it to people. Answers are ephemeral posts.
//
// Neither proves who sent the request: the body only says so, and whoever
// holds the command token can write any name into it. So nothing is changed
// from chat alone (AppOnly): the named person confirms in the app. The
// trigger ID holds a name and a time too, but its signature is the
// server's own and cannot be checked, so it only tells deliveries apart.

var mattermostID = regexp.MustCompile(`^[a-z0-9]{26}$`)

// buttonLife is how long a button under a channel's message works; one in
// an answer works as long as the request it is for.
const buttonLife = 8 * time.Hour

var _ = provider(&Provider{
	Name: "mattermost", Label: "Mattermost",
	Settings: []string{"server"}, Secrets: []string{"botToken", "commandToken"}, AppOnly: true,
	Check:  checkServer,
	Verify: verifyMattermost,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) error {
		post := m.mattermostPost(ctx, c, e.ChannelID, "user", e.UserID, msg)
		err := m.call(ctx, c, "POST", m.address(c, "")+"/api/v4/posts/ephemeral", bearer(c.secrets["botToken"]), map[string]any{"user_id": e.UserID, "post": post}, nil)
		return err
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		// The post's ID, which its buttons are bound to, is known only once
		// it is there: the buttons are added after.
		buttons := msg.Buttons
		msg.Buttons = nil
		post := m.mattermostPost(ctx, c, channel, "post", "", msg)
		if thread != "" {
			post["root_id"] = thread
		}
		var out struct {
			ID string `json:"id"`
		}
		err := m.call(ctx, c, "POST", m.address(c, "")+"/api/v4/posts", bearer(c.secrets["botToken"]), post, &out)
		if err == nil && out.ID != "" && len(buttons) > 0 {
			msg.Buttons = buttons
			if err := m.mattermostEdit(ctx, c, channel, out.ID, msg); err != nil {
				slog.WarnContext(ctx, "ChatOps: a message's buttons could not be added", "connection", c.ID, "error", err)
			}
		}
		return out.ID, err
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		return m.mattermostEdit(ctx, c, channel, message, msg)
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		var me struct {
			ID string `json:"id"`
		}
		if err := m.call(ctx, c, "GET", m.address(c, "")+"/api/v4/users/me", bearer(c.secrets["botToken"]), nil, &me); err != nil {
			return "", err
		}
		if me.ID == "" {
			return "", errors.New("the server did not say whose token it is")
		}
		return "The bot token works. In Mattermost, use " + endpoint + " as the Request URL of the /wmi slash command, with POST.", nil
	},
})

func (m *Module) mattermostEdit(ctx context.Context, c Connection, channel, message string, msg Message) error {
	post := m.mattermostPost(ctx, c, channel, "post", message, msg)
	return m.call(ctx, c, "PUT", m.address(c, "")+"/api/v4/posts/"+url.PathEscape(message)+"/patch", bearer(c.secrets["botToken"]), map[string]any{"message": post["message"], "props": post["props"]}, nil)
}

// mattermostPost writes a message. bound and to are what its buttons work
// for: the post with an ID, or the user with one.
func (m *Module) mattermostPost(ctx context.Context, c Connection, channel, bound, to string, msg Message) map[string]any {
	endpoint := m.base(ctx) + "/hooks/chatops/" + c.ID
	actions := []map[string]any{}
	life := buttonLife
	if bound == "user" {
		life = requestLife
	}
	until := strconv.FormatInt(m.now().Add(life).Unix(), 10)
	for i, b := range msg.Buttons {
		style := "default"
		if b.Danger {
			style = "danger"
		}
		actions = append(actions, map[string]any{"id": "wmi" + strconv.Itoa(i), "type": "button", "name": b.Label, "style": style,
			"integration": map[string]any{"url": endpoint, "context": map[string]string{"value": b.Value, "until": until, "bound": bound, "sig": m.buttonSignature(c.ID, channel, b.Value, until, bound, to)}}})
	}
	text := markdown(msg, "**", 12000)
	for _, l := range msg.Links {
		text += "\n[" + plain(strings.NewReplacer("[", "(", "]", ")").Replace(l.Label)) + "](" + l.URL + ")"
	}
	return map[string]any{"channel_id": channel, "message": text, "props": map[string]any{"attachments": []map[string]any{{"actions": actions}}, "disable_group_highlight": true}}
}

func (m *Module) buttonSignature(connection, channel, value, until, bound, to string) string {
	mac := hmac.New(sha256.New, m.Vault.Derive("chatops.button"))
	for _, p := range []string{connection, channel, value, until, bound, to} {
		fmt.Fprintf(mac, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyMattermost(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	var e Event
	var trigger string
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind == "application/json" {
		var in struct {
			UserID    string            `json:"user_id"`
			UserName  string            `json:"user_name"`
			ChannelID string            `json:"channel_id"`
			PostID    string            `json:"post_id"`
			TriggerID string            `json:"trigger_id"`
			Context   map[string]string `json:"context"`
		}
		if json.Unmarshal(body, &in) != nil {
			return Inbound{}, errUnverified
		}
		until, ok := unix(in.Context["until"])
		to := in.PostID
		if in.Context["bound"] == "user" {
			to = in.UserID
		}
		want := m.buttonSignature(c.ID, in.ChannelID, in.Context["value"], in.Context["until"], in.Context["bound"], to)
		if !ok || to == "" || !hmac.Equal([]byte(in.Context["sig"]), []byte(want)) {
			return Inbound{}, errUnverified
		}
		if m.now().After(until) {
			return Inbound{Answer: map[string]string{"ephemeral_text": "This button no longer works. Send the command, or use the app."}}, nil
		}
		trigger = in.TriggerID
		e = Event{UserID: in.UserID, UserName: in.UserName, ChannelID: in.ChannelID, MessageID: in.PostID, Value: in.Context["value"]}
	} else {
		f, err := url.ParseQuery(string(body))
		token := f.Get("token")
		if err != nil || c.secrets["commandToken"] == "" || !hmac.Equal([]byte(token), []byte(c.secrets["commandToken"])) {
			return Inbound{}, errUnverified
		}
		trigger = f.Get("trigger_id")
		e = Event{UserID: f.Get("user_id"), UserName: f.Get("user_name"), ChannelID: f.Get("channel_id"), Text: strings.TrimSpace(f.Get("text"))}
		if e.Text == "" {
			e.Text = "help"
		}
	}
	if trigger == "" || !mattermostID.MatchString(e.UserID) {
		return Inbound{}, errUnverified
	}
	e.ID = digest("mattermost", trigger)
	return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
}
