package chatops

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Matrix reaches Core as an application service: the homeserver puts each
// transaction of events with the service's own token. There are no buttons,
// so messages say what to type instead. Rooms with end-to-end encryption
// are not read. Answers are seen by the whole room.

var matrixUser = regexp.MustCompile(`^@[^:\s]{1,200}:[^\s]{1,200}$`)

var _ = provider(&Provider{
	Name: "matrix", Label: "Matrix",
	Settings: []string{"server", "userId"}, Secrets: []string{"asToken", "hsToken"},
	Check: func(c Connection) error {
		if !matrixUser.MatchString(c.Settings["userId"]) {
			return refuse(400, "The bot's user ID looks like @wemanageit:example.com")
		}
		return checkServer(c)
	},
	Verify: verifyMatrix,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error) {
		return m.matrixSend(ctx, c, e.ChannelID, e.MessageID, "", msg)
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		return m.matrixSend(ctx, c, channel, thread, "", msg)
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		_, err := m.matrixSend(ctx, c, channel, "", message, msg)
		return err
	},
	Pin: func(ctx context.Context, m *Module, c Connection, room, message string) error {
		address := m.address(c, "") + "/_matrix/client/v3/rooms/" + url.PathEscape(room) + "/state/m.room.pinned_events/"
		var now struct {
			Pinned []string `json:"pinned"`
		}
		// A room without pins has none to read.
		if err := m.call(ctx, c, "GET", address, bearer(c.secrets["asToken"]), nil, &now); err != nil && !strings.Contains(err.Error(), "answered 404") {
			return err
		}
		return m.call(ctx, c, "PUT", address, bearer(c.secrets["asToken"]), map[string]any{"pinned": append(now.Pinned, message)}, nil)
	},
	Direct: func(ctx context.Context, m *Module, c Connection, user string) (string, error) {
		var out struct {
			ID string `json:"room_id"`
		}
		err := m.call(ctx, c, "POST", m.address(c, "")+"/_matrix/client/v3/createRoom", bearer(c.secrets["asToken"]), map[string]any{"is_direct": true, "invite": []string{user}, "preset": "trusted_private_chat", "name": "WeManageIt"}, &out)
		return out.ID, err
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		var me struct {
			UserID string `json:"user_id"`
		}
		if err := m.call(ctx, c, "GET", m.address(c, "")+"/_matrix/client/v3/account/whoami", bearer(c.secrets["asToken"]), nil, &me); err != nil {
			return "", err
		}
		if me.UserID != c.Settings["userId"] {
			return "", errors.New("the application service token belongs to another user")
		}
		return "The application service token works. The url in its registration file must be " + endpoint + ".", nil
	},
})

func (m *Module) matrixSend(ctx context.Context, c Connection, room, thread, replace string, msg Message) (string, error) {
	if replace == "" && !m.matrixPicture(ctx, c, room, thread, msg.Picture) {
		msg = msg.unpictured()
	}
	msg.Code = false
	text := markdown(msg, "", 12000)
	for _, b := range msg.Buttons {
		if b.Command != "" {
			text += "\n" + b.Label + ": !wmi " + b.Command
		}
	}
	for _, l := range msg.Links {
		text += "\n" + l.Label + ": " + l.URL
	}
	return m.matrixEvent(ctx, c, room, thread, replace, map[string]any{"msgtype": "m.notice", "body": text, "m.mentions": map[string]any{}})
}

func (m *Module) matrixEvent(ctx context.Context, c Connection, room, thread, replace string, content map[string]any) (string, error) {
	text := content["body"].(string)
	switch {
	case replace != "":
		inner := map[string]any{"msgtype": "m.notice", "body": text}
		content["body"], content["m.new_content"] = "* "+text, inner
		content["m.relates_to"] = map[string]any{"rel_type": "m.replace", "event_id": replace}
	case thread != "":
		content["m.relates_to"] = map[string]any{"rel_type": "m.thread", "event_id": thread, "is_falling_back": true, "m.in_reply_to": map[string]string{"event_id": thread}}
	}
	var out struct {
		ID string `json:"event_id"`
	}
	err := m.call(ctx, c, "PUT", m.address(c, "")+"/_matrix/client/v3/rooms/"+url.PathEscape(room)+"/send/m.room.message/"+platform.ID(), bearer(c.secrets["asToken"]), content, &out)
	return out.ID, err
}

func verifyMatrix(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if secret := c.secrets["hsToken"]; secret == "" || !ok || !hmac.Equal([]byte(token), []byte(secret)) {
		return Inbound{}, errUnverified
	}
	if r.PathValue("txn") == "" {
		// The homeserver's ping.
		return Inbound{Answer: map[string]any{}}, nil
	}
	var in struct {
		Events []struct {
			ID      string `json:"event_id"`
			Type    string `json:"type"`
			Room    string `json:"room_id"`
			Sender  string `json:"sender"`
			At      int64  `json:"origin_server_ts"`
			State   string `json:"state_key"`
			Content struct {
				MsgType    string `json:"msgtype"`
				Body       string `json:"body"`
				Membership string `json:"membership"`
			} `json:"content"`
		} `json:"events"`
	}
	if json.Unmarshal(body, &in) != nil {
		return Inbound{}, errUnverified
	}
	out := Inbound{Ack: map[string]any{}}
	for _, x := range in.Events {
		if x.Sender == c.Settings["userId"] || x.ID == "" || !matrixUser.MatchString(x.Sender) || !m.fresh(time.UnixMilli(x.At)) {
			continue
		}
		if x.Type == "m.room.member" && x.Content.Membership == "invite" && x.State == c.Settings["userId"] {
			// The bot joins only rooms an administrator listed.
			if _, listed := c.channel(x.Room); listed {
				out.Events = append(out.Events, Event{ID: digest("matrix", x.ID), UserID: x.Sender, ChannelID: x.Room, Value: "join"})
			}
			continue
		}
		if x.Type != "m.room.message" || x.Content.MsgType != "m.text" {
			continue
		}
		text, ok := command(x.Content.Body, "!wmi")
		if !ok {
			continue
		}
		if text == "" {
			text = "help"
		}
		out.Events = append(out.Events, Event{ID: digest("matrix", x.ID), UserID: x.Sender, UserName: x.Sender, ChannelID: x.Room, MessageID: x.ID, Text: text})
	}
	if len(out.Events) == 0 {
		return Inbound{Answer: map[string]any{}}, nil
	}
	return out, nil
}
