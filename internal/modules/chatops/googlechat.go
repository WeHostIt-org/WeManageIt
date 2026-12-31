package chatops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Google Chat sends events with a token that Google signed for the app's
// Google Cloud project. The bot answers as the project's service account.
// In a space, answers are private messages to the person.
//
// A space's ID is what follows spaces/ in its name, and a message's ID here
// is that of the message and, after a tilde, of its thread.

const (
	googleAPI    = "https://chat.googleapis.com"
	googleToken  = "https://oauth2.googleapis.com/token"
	googleIssuer = "chat@system.gserviceaccount.com"
	googleKeys   = "https://www.googleapis.com/service_accounts/v1/metadata/x509/" + googleIssuer
	googleScope  = "https://www.googleapis.com/auth/chat.bot"
)

var googleProject = regexp.MustCompile(`^[0-9]{6,20}$`)

// serviceAccount is the part of Google's key file that is used. The address
// it names for tokens is not: that is always Google's.
type serviceAccount struct {
	Type  string `json:"type"`
	Email string `json:"client_email"`
	KeyID string `json:"private_key_id"`
	Key   string `json:"private_key"`
}

func (c Connection) serviceAccount() (serviceAccount, jose.Signer, error) {
	var a serviceAccount
	if json.Unmarshal([]byte(c.secrets["serviceAccount"]), &a) != nil || a.Type != "service_account" || !strings.Contains(a.Email, "@") {
		return a, nil, refuse(400, "The service account's key is the JSON file that Google Cloud gave when the key was created")
	}
	key, err := rsaKey(a.Key)
	if err != nil {
		return a, nil, refuse(400, "The service account's file has no private key that can be read")
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: a.KeyID}}, (&jose.SignerOptions{}).WithType("JWT"))
	return a, signer, err
}

var _ = provider(&Provider{
	Name: "googlechat", Label: "Google Chat",
	Settings: []string{"projectNumber"}, Secrets: []string{"serviceAccount"}, Private: true,
	Check: func(c Connection) error {
		if !googleProject.MatchString(c.Settings["projectNumber"]) {
			return refuse(400, "The project number is the digits on the Google Cloud project's dashboard, such as 123456789012")
		}
		_, _, err := c.serviceAccount()
		return err
	},
	Verify: verifyGoogle,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error) {
		return m.googleAnswer(ctx, c, e, googleMessage(msg))
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		body := googleMessage(msg)
		if _, id, _ := strings.Cut(thread, "~"); id != "" {
			body["thread"] = map[string]string{"name": "spaces/" + channel + "/threads/" + id}
		}
		return m.googleSend(ctx, c, channel, body)
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		id, _, _ := strings.Cut(message, "~")
		return m.google(ctx, c, "PATCH", "/v1/spaces/"+url.PathEscape(channel)+"/messages/"+url.PathEscape(id)+"?updateMask=text,cardsV2", googleMessage(msg), nil)
	},
	Direct: func(ctx context.Context, m *Module, c Connection, user string) (string, error) {
		var out struct {
			Name string `json:"name"`
		}
		if err := m.google(ctx, c, "GET", "/v1/spaces:findDirectMessage?name="+url.QueryEscape("users/"+user), nil, &out); err != nil {
			return "", fmt.Errorf("write to the bot in Google Chat once, so that it can write to you: %w", err)
		}
		id, ok := strings.CutPrefix(out.Name, "spaces/")
		if !ok {
			return "", errors.New("Google Chat named no direct message with this person")
		}
		return id, nil
	},
	Open: func(ctx context.Context, m *Module, c Connection, e Event, f Form) error {
		_, err := m.googleAnswer(ctx, c, e, googleForm(f))
		return err
	},
	MaxFields: 20,
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if err := m.google(ctx, c, "GET", "/v1/spaces?pageSize=1", nil, nil); err != nil {
			return "", err
		}
		return "The service account works. In the Google Chat API's Configuration, use " + endpoint + " as the HTTP endpoint URL, with Project Number as the authentication audience.", nil
	},
})

func (m *Module) google(ctx context.Context, c Connection, method, path string, in, out any) error {
	token, err := m.accessToken(ctx, c, func() (string, url.Values, error) {
		a, signer, err := c.serviceAccount()
		if err != nil {
			return "", nil, err
		}
		now := m.now()
		said, err := jwt.Signed(signer).Claims(jwt.Claims{Issuer: a.Email, Audience: jwt.Audience{googleToken}, IssuedAt: jwt.NewNumericDate(now), Expiry: jwt.NewNumericDate(now.Add(time.Hour))}).
			Claims(map[string]any{"scope": googleScope}).Serialize()
		return m.address(c, strings.TrimSuffix(googleToken, "/token")) + "/token", url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {said}}, err
	})
	if err != nil {
		return err
	}
	return m.call(ctx, c, method, m.address(c, googleAPI)+path, bearer(token), in, out)
}

type googleSent struct {
	Name   string `json:"name"`
	Thread struct {
		Name string `json:"name"`
	} `json:"thread"`
}

func (x googleSent) id() string {
	last := func(s string) string { return s[strings.LastIndex(s, "/")+1:] }
	if x.Name == "" {
		return ""
	}
	return last(x.Name) + "~" + last(x.Thread.Name)
}

func (m *Module) googleSend(ctx context.Context, c Connection, channel string, body map[string]any) (string, error) {
	var out googleSent
	err := m.google(ctx, c, "POST", "/v1/spaces/"+url.PathEscape(channel)+"/messages?messageReplyOption=REPLY_MESSAGE_FALLBACK_TO_NEW_THREAD", body, &out)
	return out.id(), err
}

// googleAnswer answers a person. What only they see is not changed later.
func (m *Module) googleAnswer(ctx context.Context, c Connection, e Event, body map[string]any) (string, error) {
	if e.Place == "direct" {
		return m.googleSend(ctx, c, e.ChannelID, body)
	}
	body["privateMessageViewer"] = map[string]string{"name": "users/" + e.UserID}
	if e.Place != "" {
		body["thread"] = map[string]string{"name": e.Place}
	}
	_, err := m.googleSend(ctx, c, e.ChannelID, body)
	return "", err
}

// googleText is text for a card, which reads a few HTML tags.
func googleText(s string) string {
	return strings.ReplaceAll(html.EscapeString(plain(s)), "\n", "<br>")
}

func googleCard(title string, sections []map[string]any) map[string]any {
	return map[string]any{"cardsV2": []map[string]any{{"cardId": "wmi", "card": map[string]any{"sections": sections}}}, "fallbackText": clip(plain(title), 300)}
}

func googleParagraph(text string) map[string]any {
	return map[string]any{"textParagraph": map[string]string{"text": text}}
}

// googleMessage writes a message as a card.
func googleMessage(msg Message) map[string]any {
	widgets := []map[string]any{}
	if msg.Title != "" {
		title := "<b>" + googleText(clip(msg.Title, 300)) + "</b>"
		if msg.Color != 0 {
			title = fmt.Sprintf(`<font color="#%06x">●</font> `, msg.Color) + title
		}
		widgets = append(widgets, googleParagraph(title))
	}
	if msg.Compact {
		flat := msg
		flat.Title = ""
		msg.Lines, msg.Fields = flat.flat().Lines, nil
	}
	text := clip(strings.Join(msg.Lines, "\n"), 7000)
	if text != "" && !msg.Code {
		widgets = append(widgets, googleParagraph(googleText(text)))
	}
	for _, f := range msg.Fields {
		widgets = append(widgets, map[string]any{"decoratedText": map[string]any{"topLabel": plain(f.Name), "text": googleText(clip(f.Value, 1000)), "wrapText": true}})
	}
	buttons := []map[string]any{}
	for _, b := range msg.Buttons {
		x := map[string]any{"text": clip(b.Label, 75), "onClick": map[string]any{"action": map[string]any{"function": "wmi", "parameters": []map[string]string{{"key": "value", "value": b.Value}}}}}
		if b.Danger {
			x["color"] = map[string]float64{"red": 0.75, "green": 0.15, "blue": 0.15, "alpha": 1}
		}
		buttons = append(buttons, x)
	}
	for _, l := range msg.Links {
		buttons = append(buttons, map[string]any{"text": clip(l.Label, 75), "onClick": map[string]any{"openLink": map[string]string{"url": l.URL}}})
	}
	if len(buttons) > 0 {
		widgets = append(widgets, map[string]any{"buttonList": map[string]any{"buttons": buttons}})
	}
	title := msg.Title
	if title == "" {
		title = text
	}
	out := map[string]any{"text": ""}
	if len(widgets) > 0 {
		out = googleCard(title, []map[string]any{{"widgets": widgets}})
		out["text"] = ""
	}
	if msg.Code && text != "" {
		// Only a message's text has a fixed-width font. In it, <…> is a
		// mention or a link.
		out["text"] = "```\n" + strings.ReplaceAll(plain(text), "<", "<\u200b") + "\n```"
	}
	return out
}

func googleForm(f Form) map[string]any {
	widgets := []map[string]any{googleParagraph("<b>" + googleText(clip(f.Title, 200)) + "</b>")}
	needed := []string{}
	for _, x := range f.Fields {
		name := "field." + x.Name
		if x.Required {
			needed = append(needed, name)
		}
		if len(x.Choices) > 0 {
			items := []map[string]any{}
			for _, v := range x.Choices {
				items = append(items, map[string]any{"text": v.Name, "value": v.Value, "selected": strings.EqualFold(v.Value, x.Value)})
			}
			widgets = append(widgets, map[string]any{"selectionInput": map[string]any{"name": name, "label": x.Label, "type": "DROPDOWN", "items": items}})
			continue
		}
		kind := "SINGLE_LINE"
		if x.Long {
			kind = "MULTIPLE_LINE"
		}
		widgets = append(widgets, map[string]any{"textInput": map[string]any{"name": name, "label": x.Label, "type": kind, "hintText": clip(x.Help, 150), "value": clip(x.Value, 2000)}})
	}
	action := map[string]any{"function": "wmi", "parameters": []map[string]string{{"key": "form", "value": f.ID}}}
	if len(needed) > 0 {
		action["requiredWidgets"] = needed
	}
	widgets = append(widgets, map[string]any{"buttonList": map[string]any{"buttons": []map[string]any{{"text": "Continue", "onClick": map[string]any{"action": action}}}}})
	return googleCard(f.Title, []map[string]any{{"widgets": widgets}})
}

func (m *Module) googleKeySet(c Connection) func(ctx context.Context) (map[string]platformKey, error) {
	return func(ctx context.Context) (map[string]platformKey, error) {
		address := googleKeys
		if h := m.Hosts[c.Provider]; h != "" {
			address = h + strings.TrimPrefix(googleKeys, "https://www.googleapis.com")
		}
		var list map[string]string
		if err := m.call(ctx, c, "GET", address, nil, nil, &list); err != nil {
			return nil, err
		}
		return certificates(list), nil
	}
}

func verifyGoogle(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	if _, ok := m.vouched(c, r, googleIssuer, c.Settings["projectNumber"], &struct{}{}, m.googleKeySet(c)); !ok {
		return Inbound{}, errUnverified
	}
	type user struct {
		Name    string `json:"name"`
		Display string `json:"displayName"`
		Type    string `json:"type"`
	}
	var in struct {
		Type  string    `json:"type"`
		Time  time.Time `json:"eventTime"`
		User  user      `json:"user"`
		Space struct {
			Name string `json:"name"`
			Type string `json:"type"`
			Kind string `json:"spaceType"`
		} `json:"space"`
		Message struct {
			googleSent
			Text     string `json:"text"`
			Argument string `json:"argumentText"`
			Slash    *struct {
				ID json.RawMessage `json:"commandId"`
			} `json:"slashCommand"`
		} `json:"message"`
		Action struct {
			Parameters []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			} `json:"parameters"`
		} `json:"action"`
		Common struct {
			Parameters map[string]string `json:"parameters"`
			Inputs     map[string]struct {
				Strings struct {
					Value []string `json:"value"`
				} `json:"stringInputs"`
			} `json:"formInputs"`
		} `json:"common"`
	}
	if json.Unmarshal(body, &in) != nil || !m.fresh(in.Time) {
		return Inbound{}, errUnverified
	}
	who, isUser := strings.CutPrefix(in.User.Name, "users/")
	space, isSpace := strings.CutPrefix(in.Space.Name, "spaces/")
	if !isUser || !isSpace || who == "" || space == "" || in.User.Type == "BOT" || !slices.Contains([]string{"MESSAGE", "CARD_CLICKED"}, in.Type) {
		return Inbound{Answer: map[string]any{}}, nil
	}
	e := Event{UserID: who, UserName: in.User.Display, ChannelID: space, Trigger: "card", Place: in.Message.Thread.Name}
	if in.Space.Type == "DM" || in.Space.Kind == "DIRECT_MESSAGE" {
		e.Place = "direct"
	}
	given := in.Common.Parameters
	if given == nil {
		given = map[string]string{}
	}
	for _, p := range in.Action.Parameters {
		given[p.Key] = p.Value
	}
	if in.Type == "CARD_CLICKED" {
		e.Value, e.Form, e.MessageID = given["value"], given["form"], in.Message.id()
		if e.Form != "" {
			e.Value, e.Named = "", map[string]string{}
			for k, v := range in.Common.Inputs {
				if name, ok := strings.CutPrefix(k, "field."); ok && len(v.Strings.Value) > 0 {
					e.Named[name] = v.Strings.Value[0]
				}
			}
		}
		if e.Value == "" && e.Form == "" {
			return Inbound{Answer: map[string]any{}}, nil
		}
		e.ID = digest("googlechat", "click", in.Message.Name, who, in.Time.Format(time.RFC3339Nano), e.Value, e.Form)
		return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
	}
	if in.Message.Name == "" {
		return Inbound{}, errUnverified
	}
	e.ID = digest("googlechat", in.Message.Name)
	// argumentText is the message without the mention or the command.
	e.Text = strings.TrimSpace(in.Message.Argument)
	if in.Message.Slash != nil {
		first, _, _ := strings.Cut(strings.TrimSpace(in.Message.Text), " ")
		if e.Slash = strings.ToLower(strings.TrimPrefix(first, "/")); e.Slash == "wmi" {
			e.Slash = ""
		}
	}
	if e.Text == "" && e.Slash == "" {
		e.Text = "help"
	}
	return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
}
