package chatops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Microsoft Teams sends what is said to the bot to its messaging endpoint,
// with a token that Microsoft signed for the bot's application. The bot is
// registered for one organization, whose ID every message has to carry.
//
// Teams has no slash commands for a bot: people mention it, or write to it.
// Answers in a channel are messages that only the person sees, and go to
// their chat with the bot where Teams takes none of those.

const (
	teamsAPI   = "https://smba.trafficmanager.net/teams"
	teamsLogin = "https://login.microsoftonline.com"
	teamsKeys  = "https://login.botframework.com/v1/.well-known/openidconfiguration"
	teamsScope = "https://api.botframework.com/.default"
	// teamsPicture is how large a picture inside a message may be.
	teamsPicture = 60 << 10
)

var microsoftID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var _ = provider(&Provider{
	Name: "teams", Label: "Microsoft Teams",
	Settings: []string{"clientId", "tenantId"}, Secrets: []string{"clientSecret"}, Private: true,
	Check: func(c Connection) error {
		for _, k := range []string{"clientId", "tenantId"} {
			c.Settings[k] = strings.ToLower(c.Settings[k])
			if !microsoftID.MatchString(c.Settings[k]) {
				return refuse(400, "The application and directory IDs look like 00000000-0000-0000-0000-000000000000. Both are on the app registration's Overview in Microsoft Entra.")
			}
		}
		return nil
	},
	Verify: verifyTeams,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error) {
		return m.teamsAnswer(ctx, c, e, func(picture bool) map[string]any { return teamsMessage(msg, picture) })
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		conversation := channel
		if thread != "" && teamsChannel(channel) {
			// Chats have no threads.
			conversation += ";messageid=" + thread
		}
		var out struct {
			ID string `json:"id"`
		}
		err := m.teamsSend(ctx, c, "POST", teamsPath("", conversation), func(picture bool) map[string]any { return teamsMessage(msg, picture) }, &out)
		return out.ID, err
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		return m.teamsSend(ctx, c, "PUT", teamsPath("", channel)+"/"+url.PathEscape(message), func(picture bool) map[string]any { return teamsMessage(msg, picture) }, nil)
	},
	Direct: teamsDirect,
	Open: func(ctx context.Context, m *Module, c Connection, e Event, f Form) error {
		_, err := m.teamsAnswer(ctx, c, e, func(bool) map[string]any { return teamsForm(f) })
		return err
	},
	MaxFields: 20,
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if _, err := m.teamsToken(ctx, c); err != nil {
			return "", err
		}
		return "The client secret works. In the Azure Bot, use " + endpoint + " as the messaging endpoint, and add the Microsoft Teams channel.", nil
	},
})

// teamsChannel tells a team's channel from a chat.
func teamsChannel(id string) bool {
	return strings.HasSuffix(id, "@thread.tacv2") || strings.HasSuffix(id, "@thread.skype")
}

func teamsPath(service, conversation string) string {
	return service + "/v3/conversations/" + url.PathEscape(conversation) + "/activities"
}

func (m *Module) teamsToken(ctx context.Context, c Connection) (string, error) {
	return m.accessToken(ctx, c, func() (string, url.Values, error) {
		return m.address(c, teamsLogin) + "/" + c.Settings["tenantId"] + "/oauth2/v2.0/token",
			url.Values{"grant_type": {"client_credentials"}, "client_id": {c.Settings["clientId"]}, "client_secret": {c.secrets["clientSecret"]}, "scope": {teamsScope}}, nil
	})
}

func (m *Module) teams(ctx context.Context, c Connection, method, path string, in, out any) error {
	token, err := m.teamsToken(ctx, c)
	if err != nil {
		return err
	}
	if strings.HasPrefix(path, "/") {
		path = m.address(c, teamsAPI) + path
	}
	return m.call(ctx, c, method, path, bearer(token), in, out)
}

// teamsSend sends a message, without its picture when Teams refuses it.
func (m *Module) teamsSend(ctx context.Context, c Connection, method, path string, write func(picture bool) map[string]any, out any) error {
	body := write(true)
	err := m.teams(ctx, c, method, path, body, out)
	if list, _ := body["attachments"].([]map[string]any); err != nil && len(list) > 1 {
		slog.WarnContext(ctx, "ChatOps: a picture was refused, sending its words", "connection", c.ID, "error", err)
		err = m.teams(ctx, c, method, path, write(false), out)
	}
	return err
}

// teamsAnswer answers a person: in their chat with the bot, or as a message
// in the channel that only they see. Those cannot be changed later.
func (m *Module) teamsAnswer(ctx context.Context, c Connection, e Event, write func(picture bool) map[string]any) (string, error) {
	service, conversation, _ := strings.Cut(e.Place, " ")
	if conversation == "" {
		conversation = e.ChannelID
	}
	if m.Hosts[c.Provider] != "" {
		service = ""
	}
	var out struct {
		ID string `json:"id"`
	}
	if strings.HasPrefix(e.ChannelID, "a:") {
		err := m.teamsSend(ctx, c, "POST", teamsPath(service, conversation), write, &out)
		return out.ID, err
	}
	only := func(picture bool) map[string]any {
		body := write(picture)
		body["recipient"] = map[string]string{"id": e.UserID, "name": e.UserName}
		return body
	}
	err := m.teamsSend(ctx, c, "POST", teamsPath(service, conversation)+"?isTargetedActivity=true", only, &out)
	if err == nil {
		return "", nil
	}
	direct, derr := teamsDirect(ctx, m, c, e.UserID)
	if derr != nil {
		return "", err
	}
	return "", m.teamsSend(ctx, c, "POST", teamsPath("", direct), write, &out)
}

func teamsDirect(ctx context.Context, m *Module, c Connection, user string) (string, error) {
	var out struct {
		ID string `json:"id"`
	}
	err := m.teams(ctx, c, "POST", "/v3/conversations", map[string]any{"isGroup": false, "bot": map[string]string{"id": "28:" + c.Settings["clientId"]}, "members": []map[string]string{{"id": user}},
		"tenantId": c.Settings["tenantId"], "channelData": map[string]any{"tenant": map[string]string{"id": c.Settings["tenantId"]}}}, &out)
	if err == nil && out.ID == "" {
		err = errors.New("Teams opened no chat with this person")
	}
	return out.ID, err
}

func teamsText(text string, more map[string]any) map[string]any {
	out := map[string]any{"type": "TextBlock", "text": text, "wrap": true}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func teamsCard(title string, card map[string]any) map[string]any {
	card["type"], card["$schema"], card["version"] = "AdaptiveCard", "http://adaptivecards.io/schemas/adaptive-card.json", "1.5"
	card["msteams"] = map[string]string{"width": "Full"}
	return map[string]any{"type": "message", "summary": clip(plain(title), 200), "attachments": []map[string]any{{"contentType": "application/vnd.microsoft.card.adaptive", "content": card}}}
}

// teamsMessage writes a message as an Adaptive Card.
func teamsMessage(msg Message, picture bool) map[string]any {
	body := []map[string]any{}
	if msg.Title != "" {
		title := teamsText(clip(plain(msg.Title), 300), map[string]any{"weight": "Bolder", "size": "Medium"})
		if msg.Color != 0 {
			title = map[string]any{"type": "Container", "style": teamsStyle(msg.Color), "bleed": true, "items": []map[string]any{title}}
		}
		body = append(body, title)
	}
	text := strings.Join(msg.Lines, "\n")
	if msg.Compact {
		flat := msg
		flat.Title = ""
		text = strings.Join(flat.flat().Lines, "\n")
	}
	font := "Default"
	if msg.Code {
		// Columns stay in line: a space of a card may be left out.
		font, text = "Monospace", strings.ReplaceAll(text, " ", "\u00a0")
	}
	for i, l := range strings.Split(clip(text, 9000), "\n") {
		if text == "" {
			break
		}
		if strings.TrimSpace(l) == "" {
			l = "\u00a0"
		}
		more := map[string]any{"fontType": font, "spacing": "None"}
		if i == 0 {
			delete(more, "spacing")
		}
		body = append(body, teamsText(plain(l), more))
	}
	if len(msg.Fields) > 0 && !msg.Compact {
		facts := []map[string]string{}
		for _, f := range msg.Fields {
			facts = append(facts, map[string]string{"title": plain(f.Name), "value": clip(plain(f.Value), 1000)})
		}
		body = append(body, map[string]any{"type": "FactSet", "facts": facts})
	}
	actions := []map[string]any{}
	for _, b := range msg.Buttons {
		x := map[string]any{"type": "Action.Submit", "title": clip(b.Label, 75), "data": map[string]string{"wmi": b.Value}}
		if b.Danger {
			x["style"] = "destructive"
		}
		actions = append(actions, x)
	}
	for _, l := range msg.Links {
		actions = append(actions, map[string]any{"type": "Action.OpenUrl", "title": clip(l.Label, 75), "url": l.URL})
	}
	title := msg.Title
	if title == "" && len(msg.Lines) > 0 {
		title = msg.Lines[0]
	}
	out := teamsCard(title, map[string]any{"body": body, "actions": actions})
	if p := msg.Picture; picture && p != nil && len(p.PNG) > 0 && len(p.PNG) <= teamsPicture {
		out["attachments"] = append(out["attachments"].([]map[string]any), map[string]any{"contentType": "image/png", "name": "chart.png", "contentUrl": "data:image/png;base64," + base64.StdEncoding.EncodeToString(p.PNG)})
	}
	return out
}

// teamsStyle is the one of a card's few looks that is nearest to a color.
func teamsStyle(color int) string {
	r, g, b := color>>16&255, color>>8&255, color&255
	high, low := max(r, g, b), min(r, g, b)
	switch {
	case high-low < 40:
		return "emphasis"
	case high == b:
		return "accent"
	case high == g:
		return "good"
	case g*2 > r:
		return "warning"
	}
	return "attention"
}

// teamsForm writes a form as a card with inputs.
func teamsForm(f Form) map[string]any {
	body := []map[string]any{teamsText(clip(plain(f.Title), 200), map[string]any{"weight": "Bolder", "size": "Medium"})}
	for _, x := range f.Fields {
		in := map[string]any{"type": "Input.Text", "id": "field." + x.Name, "label": plain(x.Label), "isRequired": x.Required, "errorMessage": "Fill this in", "value": clip(x.Value, 2000), "maxLength": 2000, "isMultiline": x.Long, "placeholder": clip(x.Help, 150)}
		if len(x.Choices) > 0 {
			choices := []map[string]string{}
			for _, v := range x.Choices {
				choices = append(choices, map[string]string{"title": v.Name, "value": v.Value})
			}
			in = map[string]any{"type": "Input.ChoiceSet", "id": in["id"], "label": in["label"], "isRequired": x.Required, "errorMessage": "Pick one", "style": "compact", "choices": choices, "placeholder": in["placeholder"]}
			if i := slices.IndexFunc(x.Choices, func(v Choice) bool { return strings.EqualFold(v.Value, x.Value) }); i >= 0 {
				in["value"] = x.Choices[i].Value
			}
		}
		body = append(body, in)
	}
	return teamsCard(f.Title, map[string]any{"body": body, "actions": []map[string]any{{"type": "Action.Submit", "title": "Continue", "data": map[string]string{"wmiForm": f.ID}}}})
}

// teamsKeySet reads Microsoft's keys from where its configuration says.
func (m *Module) teamsKeySet(c Connection) func(ctx context.Context) (map[string]platformKey, error) {
	return func(ctx context.Context) (map[string]platformKey, error) {
		address := teamsKeys
		if h := m.Hosts[c.Provider]; h != "" {
			address = h + "/v1/.well-known/openidconfiguration"
		}
		var where struct {
			Keys string `json:"jwks_uri"`
		}
		if err := m.call(ctx, c, "GET", address, nil, nil, &where); err != nil {
			return nil, err
		}
		if u, err := url.Parse(where.Keys); err != nil || (m.Hosts[c.Provider] == "" && (u.Scheme != "https" || u.Host != "login.botframework.com")) {
			return nil, errors.New("Microsoft's keys are not where they should be")
		}
		var raw json.RawMessage
		if err := m.call(ctx, c, "GET", where.Keys, nil, nil, &raw); err != nil {
			return nil, err
		}
		return jwks(raw)
	}
}

// teamsService is where Teams takes answers, "" for an address that is not
// Microsoft's.
func teamsService(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Port() != "" ||
		(u.Host != "smba.trafficmanager.net" && !strings.HasSuffix(u.Host, ".teams.microsoft.com") && !strings.HasSuffix(u.Host, ".teams.microsoft.us")) {
		return ""
	}
	return "https://" + u.Host + strings.TrimRight(u.Path, "/")
}

func verifyTeams(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	var claims struct {
		Service string `json:"serviceurl"`
		// The name is written both ways.
		ServiceURL string `json:"serviceUrl"`
	}
	key, ok := m.vouched(c, r, "https://api.botframework.com", c.Settings["clientId"], &claims, m.teamsKeySet(c))
	if !ok || !slices.Contains(key.For, "msteams") {
		return Inbound{}, errUnverified
	}
	type account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var in struct {
		Type         string    `json:"type"`
		ID           string    `json:"id"`
		Timestamp    time.Time `json:"timestamp"`
		Service      string    `json:"serviceUrl"`
		Channel      string    `json:"channelId"`
		From         account   `json:"from"`
		Recipient    account   `json:"recipient"`
		Conversation struct {
			ID     string `json:"id"`
			Type   string `json:"conversationType"`
			Tenant string `json:"tenantId"`
		} `json:"conversation"`
		Text     string `json:"text"`
		ReplyTo  string `json:"replyToId"`
		Entities []struct {
			Type      string  `json:"type"`
			Text      string  `json:"text"`
			Mentioned account `json:"mentioned"`
		} `json:"entities"`
		Value json.RawMessage `json:"value"`
		Data  struct {
			Tenant  struct{ ID string } `json:"tenant"`
			Channel struct{ ID string } `json:"channel"`
		} `json:"channelData"`
	}
	if json.Unmarshal(body, &in) != nil || in.Channel != "msteams" {
		return Inbound{}, errUnverified
	}
	claimed := claims.Service
	if claimed == "" {
		claimed = claims.ServiceURL
	}
	if claimed == "" || strings.TrimRight(claimed, "/") != strings.TrimRight(in.Service, "/") {
		return Inbound{}, errUnverified
	}
	of := in.Data.Tenant.ID
	if of == "" {
		of = in.Conversation.Tenant
	}
	if !strings.EqualFold(of, c.Settings["tenantId"]) || !m.fresh(in.Timestamp) {
		return Inbound{}, errUnverified
	}
	if in.Type != "message" || in.ID == "" || in.From.ID == "" || in.Conversation.ID == "" {
		// Being added to a team, and other things Core does not use.
		return Inbound{Answer: map[string]any{}}, nil
	}
	e := Event{ID: digest("teams", in.Conversation.ID, in.From.ID, in.ID), UserID: in.From.ID, UserName: in.From.Name, ChannelID: in.Data.Channel.ID, MessageID: in.ReplyTo, Trigger: "card"}
	if e.ChannelID == "" {
		e.ChannelID, _, _ = strings.Cut(in.Conversation.ID, ";")
	}
	if at := teamsService(in.Service); at != "" {
		e.Place = at + " " + in.Conversation.ID
	}
	var value map[string]any
	if json.Unmarshal(in.Value, &value) == nil && value != nil {
		e.Value, _ = value["wmi"].(string)
		e.Form, _ = value["wmiForm"].(string)
	}
	switch {
	case e.Form != "":
		e.Value = ""
		e.Named = map[string]string{}
		for k, v := range value {
			if name, ok := strings.CutPrefix(k, "field."); ok && v != nil {
				e.Named[name] = fmt.Sprint(v)
			}
		}
	case e.Value == "":
		text := in.Text
		for _, x := range in.Entities {
			if x.Type == "mention" && x.Mentioned.ID == in.Recipient.ID && x.Text != "" {
				text = strings.Replace(text, x.Text, " ", 1)
			}
		}
		text = strings.TrimSpace(strings.ReplaceAll(html.UnescapeString(text), "\u00a0", " "))
		if rest, ok := command(text, "/wmi"); ok {
			text = rest
		}
		if e.Text = text; text == "" {
			e.Text = "help"
		}
	}
	return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
}
