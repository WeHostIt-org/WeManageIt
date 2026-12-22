package chatops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Mattermost sends a slash command with the command's token, and a trigger
// ID that names the person and the time. Button presses carry no token, so
// Core signs each button: the signature covers the connection, the channel,
// the button and when it stops working, and Mattermost does not show it to
// people. Answers are ephemeral posts.

var mattermostID = regexp.MustCompile(`^[a-z0-9]{26}$`)

// buttonLife is how long a button under a message works.
const buttonLife = 7 * 24 * time.Hour

var _ = provider(&Provider{
	Name: "mattermost", Label: "Mattermost",
	Settings: []string{"server"}, Secrets: []string{"botToken", "commandToken"},
	Check:  checkServer,
	Verify: verifyMattermost,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) error {
		post := m.mattermostPost(ctx, c, e.ChannelID, msg)
		err := m.call(ctx, c, "POST", m.address(c, "")+"/api/v4/posts/ephemeral", bearer(c.secrets["botToken"]), map[string]any{"user_id": e.UserID, "post": post}, nil)
		return err
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		post := m.mattermostPost(ctx, c, channel, msg)
		if thread != "" {
			post["root_id"] = thread
		}
		var out struct {
			ID string `json:"id"`
		}
		err := m.call(ctx, c, "POST", m.address(c, "")+"/api/v4/posts", bearer(c.secrets["botToken"]), post, &out)
		return out.ID, err
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		post := m.mattermostPost(ctx, c, channel, msg)
		return m.call(ctx, c, "PUT", m.address(c, "")+"/api/v4/posts/"+url.PathEscape(message)+"/patch", bearer(c.secrets["botToken"]), map[string]any{"message": post["message"], "props": post["props"]}, nil)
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

func (m *Module) mattermostPost(ctx context.Context, c Connection, channel string, msg Message) map[string]any {
	endpoint := m.base(ctx) + "/hooks/chatops/" + c.ID
	actions := []map[string]any{}
	until := strconv.FormatInt(m.now().Add(buttonLife).Unix(), 10)
	for i, b := range msg.Buttons {
		style := "default"
		if b.Danger {
			style = "danger"
		}
		actions = append(actions, map[string]any{"id": "wmi" + strconv.Itoa(i), "type": "button", "name": b.Label, "style": style,
			"integration": map[string]any{"url": endpoint, "context": map[string]string{"value": b.Value, "until": until, "sig": m.buttonSignature(c.ID, channel, b.Value, until)}}})
	}
	text := markdown(msg, "**", 12000)
	for _, l := range msg.Links {
		text += "\n[" + plain(strings.NewReplacer("[", "(", "]", ")").Replace(l.Label)) + "](" + l.URL + ")"
	}
	return map[string]any{"channel_id": channel, "message": text, "props": map[string]any{"attachments": []map[string]any{{"actions": actions}}, "disable_group_highlight": true}}
}

func (m *Module) buttonSignature(connection, channel, value, until string) string {
	mac := hmac.New(sha256.New, m.Vault.Derive("chatops.button"))
	for _, p := range []string{connection, channel, value, until} {
		fmt.Fprintf(mac, "%d:%s|", len(p), p)
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// triggerAt reads who made a trigger ID and when: base64 of
// "id:user:milliseconds:signature". The signature is the server's own and
// cannot be checked here; the token or the button's signature is what
// proves the request.
func triggerAt(id string) (user string, at time.Time, ok bool) {
	b, err := base64.StdEncoding.DecodeString(id)
	if err != nil {
		return "", at, false
	}
	p := strings.SplitN(string(b), ":", 4)
	if len(p) != 4 {
		return "", at, false
	}
	ms, err := strconv.ParseInt(p[2], 10, 64)
	return p[1], time.UnixMilli(ms), err == nil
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
		want := m.buttonSignature(c.ID, in.ChannelID, in.Context["value"], in.Context["until"])
		if !ok || !hmac.Equal([]byte(in.Context["sig"]), []byte(want)) || m.now().After(until) {
			return Inbound{}, errUnverified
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
	user, at, ok := triggerAt(trigger)
	if !ok || user != e.UserID || !mattermostID.MatchString(e.UserID) || !m.fresh(at) {
		return Inbound{}, errUnverified
	}
	e.ID = digest("mattermost", trigger)
	return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
}
