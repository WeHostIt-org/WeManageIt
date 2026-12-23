package chatops

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// Telegram sends updates to the address Core registers with a secret of
// its own making, which comes back in a header of every update. Answers are
// seen by the whole chat, so people may prefer a private chat with the bot.

const telegramAPI = "https://api.telegram.org"

var telegramToken = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,100}$`)

var _ = provider(&Provider{
	Name: "telegram", Label: "Telegram",
	// webhookSecret is made by Core (http.go); nobody types it.
	Secrets: []string{"botToken"},
	Check: func(c Connection) error {
		if !telegramToken.MatchString(c.secrets["botToken"]) {
			return refuse(400, "The bot token is the one BotFather gave, such as 123456789:AAExample…")
		}
		return nil
	},
	Verify: verifyTelegram,
	Reply: func(ctx context.Context, m *Module, c Connection, e Event, msg Message) error {
		if e.Token != "" {
			// Ends the button's progress mark; the answer is the message.
			_, _ = m.telegram(ctx, c, "answerCallbackQuery", map[string]any{"callback_query_id": e.Token})
		}
		body := telegramMessage(msg)
		body["chat_id"] = e.ChannelID
		if e.MessageID != "" {
			body["reply_parameters"] = telegramReply(e.MessageID)
		}
		_, err := m.telegram(ctx, c, "sendMessage", body)
		return err
	},
	Post: func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error) {
		body := telegramMessage(msg)
		body["chat_id"] = channel
		if thread != "" {
			body["reply_parameters"] = telegramReply(thread)
		}
		return m.telegram(ctx, c, "sendMessage", body)
	},
	Edit: func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error {
		body := telegramMessage(msg)
		body["chat_id"] = channel
		body["message_id"], _ = strconv.ParseInt(message, 10, 64)
		_, err := m.telegram(ctx, c, "editMessageText", body)
		return err
	},
	Register: func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error) {
		if _, err := m.telegram(ctx, c, "setWebhook", map[string]any{"url": endpoint, "secret_token": c.secrets["webhookSecret"],
			"allowed_updates": []string{"message", "callback_query"}, "max_connections": 10}); err != nil {
			return "", err
		}
		_, _ = m.telegram(ctx, c, "setMyCommands", map[string]any{"commands": []map[string]string{{"command": "wmi", "description": "Ask WeManageIt. Try: /wmi help"}}})
		return "Telegram now sends the bot's messages to WeManageIt.", nil
	},
})

func telegramReply(message string) map[string]any {
	id, _ := strconv.ParseInt(message, 10, 64)
	return map[string]any{"message_id": id, "allow_sending_without_reply": true}
}

func (m *Module) telegram(ctx context.Context, c Connection, method string, body map[string]any) (string, error) {
	var out struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := m.call(ctx, c, "POST", m.address(c, telegramAPI)+"/bot"+c.secrets["botToken"]+"/"+method, nil, body, &out); err != nil {
		return "", err
	}
	if !out.OK {
		return "", errors.New("Telegram answered: " + clip(c.scrub(oneLine(out.Description)), 200))
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	if json.Unmarshal(out.Result, &sent) == nil && sent.MessageID != 0 {
		return strconv.FormatInt(sent.MessageID, 10), nil
	}
	return "", nil
}

// telegramMessage is plain text: no parse mode, so nothing in it is markup.
func telegramMessage(msg Message) map[string]any {
	rows := [][]map[string]string{}
	row := []map[string]string{}
	for _, b := range msg.Buttons {
		row = append(row, map[string]string{"text": b.Label, "callback_data": b.Value})
	}
	for _, l := range msg.Links {
		row = append(row, map[string]string{"text": l.Label, "url": l.URL})
	}
	for len(row) > 0 {
		n := min(3, len(row))
		rows = append(rows, row[:n])
		row = row[n:]
	}
	msg.Code = false
	return map[string]any{"text": markdown(msg, "", 3900), "link_preview_options": map[string]bool{"is_disabled": true}, "reply_markup": map[string]any{"inline_keyboard": rows}}
}

func verifyTelegram(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error) {
	secret := c.secrets["webhookSecret"]
	if secret == "" || !hmac.Equal([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(secret)) {
		return Inbound{}, errUnverified
	}
	type user struct {
		ID       int64  `json:"id"`
		Bot      bool   `json:"is_bot"`
		Username string `json:"username"`
	}
	type message struct {
		ID   int64 `json:"message_id"`
		Date int64 `json:"date"`
		From user  `json:"from"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		Text string `json:"text"`
	}
	var in struct {
		ID       int64    `json:"update_id"`
		Message  *message `json:"message"`
		Callback *struct {
			ID      string   `json:"id"`
			From    user     `json:"from"`
			Data    string   `json:"data"`
			Message *message `json:"message"`
		} `json:"callback_query"`
	}
	if json.Unmarshal(body, &in) != nil || in.ID == 0 {
		return Inbound{}, errUnverified
	}
	ignored := Inbound{Answer: map[string]any{}}
	e := Event{ID: digest("telegram", strconv.FormatInt(in.ID, 10))}
	var from user
	switch {
	case in.Callback != nil && in.Callback.Message != nil:
		from = in.Callback.From
		e.Value, e.Token, e.MessageID = in.Callback.Data, in.Callback.ID, strconv.FormatInt(in.Callback.Message.ID, 10)
		e.ChannelID = strconv.FormatInt(in.Callback.Message.Chat.ID, 10)
	case in.Message != nil:
		// An update delivered late (Core was down) is dropped, not refused:
		// Telegram would send it again.
		if !m.fresh(time.Unix(in.Message.Date, 0)) {
			return ignored, nil
		}
		from = in.Message.From
		text, ok := command(in.Message.Text, "/wmi")
		if !ok {
			return ignored, nil
		}
		if text == "" {
			text = "help"
		}
		e.Text, e.MessageID, e.ChannelID = text, strconv.FormatInt(in.Message.ID, 10), strconv.FormatInt(in.Message.Chat.ID, 10)
	default:
		return ignored, nil
	}
	// A bot, and a group's anonymous administrators, are nobody in
	// particular.
	if from.ID == 0 || from.Bot {
		return ignored, nil
	}
	e.UserID, e.UserName = strconv.FormatInt(from.ID, 10), from.Username
	return Inbound{Events: []Event{e}, Ack: map[string]any{}}, nil
}
