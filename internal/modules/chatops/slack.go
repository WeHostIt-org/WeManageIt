package chatops

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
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
	Check: func(c Connection) error {
		if !slackTeam.MatchString(c.Settings["teamId"]) {
			return refuse(400, "The workspace ID starts with T, such as T0EXAMPLE")
		}
		return nil
	},
	Verify: verifySlack,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) error {
		body := slackMessage(msg)
		body["channel"], body["user"] = e.ChannelID, e.UserID
		_, err := m.slack(ctx, c, "chat.postEphemeral", body)
		return err
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		body := slackMessage(msg)
		body["channel"] = channel
		if thread != "" {
			body["thread_ts"] = thread
		}
		return m.slack(ctx, c, "chat.postMessage", body)
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		body := slackMessage(msg)
		body["channel"], body["ts"] = channel, message
		_, err := m.slack(ctx, c, "chat.update", body)
		return err
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if _, err := m.slack(ctx, c, "auth.test", map[string]any{}); err != nil {
			return "", err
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

var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func slackMessage(msg Message) map[string]any {
	// Slack reads &, < and > as markup; everything Core writes is escaped,
	// so text cannot mention a channel or hide a link.
	esc := msg
	esc.Title = slackEscape.Replace(msg.Title)
	esc.Lines = make([]string, len(msg.Lines))
	for i, l := range msg.Lines {
		esc.Lines[i] = slackEscape.Replace(l)
	}
	text := markdown(esc, "*", 2900)
	// verbatim and parse stop Slack from making links and mentions itself.
	blocks := []map[string]any{{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text, "verbatim": true}}}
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
	return map[string]any{"text": text, "blocks": blocks, "parse": "none", "link_names": false, "unfurl_links": false, "unfurl_media": false}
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
	e := Event{ID: digest("slack", sig)}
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
				TS string `json:"ts"`
			} `json:"message"`
			Actions []struct {
				Value string `json:"value"`
			} `json:"actions"`
		}
		if json.Unmarshal([]byte(p), &x) != nil {
			return Inbound{}, errUnverified
		}
		team = x.Team.ID
		e.UserID, e.UserName, e.ChannelID, e.MessageID = x.User.ID, x.User.Username, x.Channel.ID, x.Message.TS
		if x.Type == "block_actions" && len(x.Actions) == 1 {
			e.Value = x.Actions[0].Value
		}
	} else {
		e.UserID, e.UserName, e.ChannelID, e.Text = f.Get("user_id"), f.Get("user_name"), f.Get("channel_id"), strings.TrimSpace(f.Get("text"))
		if e.Text == "" {
			e.Text = "help"
		}
	}
	if team != c.Settings["teamId"] || e.UserID == "" {
		return Inbound{}, errUnverified
	}
	if e.Text == "" && e.Value == "" {
		// A link button's press, or an interaction Core does not use.
		return Inbound{Answer: map[string]any{}}, nil
	}
	return Inbound{Events: []Event{e}}, nil
}
