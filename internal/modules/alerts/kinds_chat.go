package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
)

// Hosted chat APIs; tests point them at local servers.
var (
	chatLineAPI    = "https://api.line.me"
	chatThreemaAPI = "https://msgapi.threema.ch"
	chatKookAPI    = "https://www.kookapp.cn"
	chatBaleAPI    = "https://tapi.bale.ai"
)

// chatClip shortens s to at most n characters, ending in … when cut.
func chatClip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// chatClipBytes shortens s to at most n bytes of UTF-8, ending in … when
// cut.
func chatClipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

var chatMassMention = regexp.MustCompile(`(?i)@(all|here|channel|everyone|room)\b`)

// chatDefuse breaks @all, @here, @channel, @everyone and @room so chat
// servers that parse mentions from text do not notify everyone.
func chatDefuse(s string) string {
	return chatMassMention.ReplaceAllString(s, "@​$1")
}

// chatDo sends a request like Module.post and returns the response body,
// for APIs that report errors inside a 200 response.
func chatDo(ctx context.Context, m *Module, method, address string, headers map[string]string, body []byte, contentType string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		// Do not echo addresses, which can carry tokens.
		return nil, errors.New("the destination address is not valid")
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "WeManageIt")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := m.client().Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		detail, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return nil, fmt.Errorf("HTTP %d %s", res.StatusCode, strings.TrimSpace(string(detail)))
	}
	return io.ReadAll(io.LimitReader(res.Body, 64<<10))
}

func chatJSON(ctx context.Context, m *Module, method, address string, headers map[string]string, v any) ([]byte, error) {
	body, _ := json.Marshal(v)
	return chatDo(ctx, m, method, address, headers, body, "application/json")
}

// chatCode turns a non-zero numeric code field of a JSON response into an
// error, with the provider's message.
func chatCode(b []byte, key string) error {
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	code, ok := v[key].(float64)
	if !ok || code == 0 {
		return nil
	}
	msg := ""
	for _, k := range []string{"msg", "errmsg", "message", "description"} {
		if s, ok := v[k].(string); ok && s != "" {
			msg = s
			break
		}
	}
	return fmt.Errorf("error %d: %s", int64(code), chatClip(msg, 200))
}

// chatTime is when the notified event happened.
func chatTime(n Notification) string {
	at := n.Alert.StartedAt
	if n.Event == "resolve" && n.Alert.ResolvedAt != nil {
		at = *n.Alert.ResolvedAt
	}
	return at.UTC().Format(time.RFC1123)
}

func chatSecretURL(label string) func(string) error {
	return func(v string) error { return checkURL(v, label, true) }
}

// chatFields checks each named field with its check.
func chatFields(checks map[string]func(string) error) func(map[string]string) error {
	return func(f map[string]string) error {
		keys := make([]string, 0, len(checks))
		for k := range checks {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if f[k] == "" {
				continue
			}
			if err := checks[k](f[k]); err != nil {
				return err
			}
		}
		return nil
	}
}

func chatNoSlash(label string) func(string) error {
	return func(v string) error {
		if strings.ContainsAny(v, "/?#% ") {
			return fmt.Errorf("%s must not contain /, ?, #, %% or spaces", label)
		}
		return nil
	}
}

// chatText is the plain title and body, for providers without formatting.
func chatText(n Notification) string {
	return n.title() + "\n\n" + n.body()
}

var (
	chatThreemaID    = regexp.MustCompile(`^[A-Z0-9*]{8}$`)
	chatThreemaFrom  = regexp.MustCompile(`^\*[A-Z0-9]{7}$`)
	chatPhoneChars   = regexp.MustCompile(`[\s\-().]`)
	chatPhone        = regexp.MustCompile(`^\+?[0-9]{6,15}$`)
	chatLineTarget   = regexp.MustCompile(`^[UCR][0-9a-f]{32}$`)
	chatKMarkdownEsc = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `~`, `\~`, `[`, `\[`, `]`, `\]`, `(`, `\(`, `)`, `\)`, "`", "\\`", `>`, `\>`, `-`, `\-`, `_`, `\_`, `|`, `\|`)
)

// threemaRecipient picks the send_simple parameter for a recipient: a
// Threema ID, an email address or a phone number.
func threemaRecipient(v string) (string, string, error) {
	v = strings.TrimSpace(v)
	if strings.Contains(v, "@") {
		return "email", v, nil
	}
	if id := strings.ToUpper(v); chatThreemaID.MatchString(id) && !chatPhone.MatchString(v) {
		return "to", id, nil
	}
	if p := chatPhoneChars.ReplaceAllString(v, ""); chatPhone.MatchString(p) {
		return "phone", strings.TrimPrefix(p, "+"), nil
	}
	return "", "", errors.New("Recipient must be a Threema ID (8 characters), a phone number or an email address")
}

func init() {
	RegisterKind(&Kind{
		Name: "teams", Label: "Microsoft Teams", Group: "chat",
		Docs: "https://support.microsoft.com/en-us/office/create-incoming-webhooks-with-workflows-for-microsoft-teams-8ae491c7-0394-4861-ba59-055e33f75498",
		Fields: []KindField{{Key: "webhookUrl", Label: "Workflow webhook URL", Type: "secret", Required: true,
			Hint: "In Teams, add the Workflows template \"Post to a channel when a webhook request is received\" and paste its URL. Older Office 365 connector URLs (webhook.office.com) take the same card."}},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Workflow webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			color := map[string]string{"info": "accent", "warning": "warning", "critical": "attention"}[n.Alert.Level]
			if n.Event == "resolve" {
				color = "good"
			}
			if n.Event == "test" || color == "" {
				color = "default"
			}
			body := []map[string]any{{"type": "TextBlock", "text": chatClip(n.title(), 300), "weight": "bolder", "size": "medium", "color": color, "wrap": true}}
			if n.Alert.Message != "" {
				body = append(body, map[string]any{"type": "TextBlock", "text": chatClip(n.Alert.Message, 4000), "wrap": true})
			}
			facts := []map[string]string{}
			if n.Alert.Environment != "" {
				facts = append(facts, map[string]string{"title": "Environment", "value": n.Alert.Environment})
			}
			keys := make([]string, 0, len(n.Alert.Details))
			for k := range n.Alert.Details {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				facts = append(facts, map[string]string{"title": chatClip(k, 100), "value": chatClip(n.Alert.Details[k], 1000)})
			}
			facts = append(facts, map[string]string{"title": "Time", "value": chatTime(n)})
			body = append(body, map[string]any{"type": "FactSet", "facts": facts})
			card := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.4", "body": body,
				"msteams": map[string]any{"width": "Full"}}
			return postJSON(ctx, m, f["webhookUrl"], nil, map[string]any{"type": "message",
				"attachments": []map[string]any{{"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card}}})
		},
	})

	RegisterKind(&Kind{
		Name: "googlechat", Label: "Google Chat", Group: "chat",
		Docs:     "https://developers.google.com/workspace/chat/quickstart/webhooks",
		Fields:   []KindField{{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Hint: "In the space, open Apps & integrations, add a webhook and paste its URL."}},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, f["webhookUrl"], nil, map[string]string{"text": chatClip("*"+n.title()+"*\n"+n.body(), 4000)})
		},
	})

	RegisterKind(&Kind{
		Name: "matrix", Label: "Matrix", Group: "chat",
		Docs: "https://spec.matrix.org/latest/client-server-api/#put_matrixclientv3roomsroomidsendeventtypetxnid",
		Fields: []KindField{
			{Key: "homeserverUrl", Label: "Homeserver URL", Type: "url", Required: true, Placeholder: "https://matrix.example.org"},
			{Key: "accessToken", Label: "Access token", Type: "secret", Required: true, Hint: "The access token of a bot account that has joined the room."},
			{Key: "roomId", Label: "Room ID", Type: "text", Required: true, Placeholder: "!abcdefg:example.org", Hint: "Room settings > Advanced shows the internal room ID; an alias such as #room:server does not work."},
		},
		Validate: chatFields(map[string]func(string) error{"roomId": func(v string) error {
			if !strings.HasPrefix(v, "!") || len(v) > 255 {
				return errors.New("Room ID must start with ! (an alias such as #room:server is not a room ID)")
			}
			return nil
		}}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			title, body := chatDefuse(n.title()), chatDefuse(chatClip(n.body(), 16000))
			formatted := "<strong>" + html.EscapeString(title) + "</strong><br>" + strings.ReplaceAll(html.EscapeString(body), "\n", "<br>")
			address := strings.TrimRight(f["homeserverUrl"], "/") + "/_matrix/client/v3/rooms/" + url.PathEscape(f["roomId"]) +
				"/send/m.room.message/" + url.PathEscape("wmi-"+platform.ID())
			_, err := chatJSON(ctx, m, "PUT", address, map[string]string{"Authorization": "Bearer " + f["accessToken"]},
				map[string]string{"msgtype": "m.text", "body": title + "\n" + body, "format": "org.matrix.custom.html", "formatted_body": formatted})
			return err
		},
	})

	RegisterKind(&Kind{
		Name: "rocketchat", Label: "Rocket.Chat", Group: "chat",
		Docs: "https://docs.rocket.chat/docs/integrations",
		Fields: []KindField{
			{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Hint: "Administration > Workspace > Integrations > New > Incoming, then paste the webhook URL."},
			{Key: "channel", Label: "Channel", Type: "text", Placeholder: "#alerts", Hint: "Leave empty to post to the integration's channel."},
			{Key: "username", Label: "Display name", Type: "text", Placeholder: "WeManageIt"},
		},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL"), "channel": func(v string) error {
			if !strings.HasPrefix(v, "#") && !strings.HasPrefix(v, "@") {
				return errors.New("Channel must start with # (or @ for a user)")
			}
			return nil
		}}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			payload := map[string]string{"text": chatClip(chatDefuse("*"+n.title()+"*\n"+n.body()), 5000)}
			if f["channel"] != "" {
				payload["channel"] = f["channel"]
			}
			if f["username"] != "" {
				payload["alias"] = f["username"]
			}
			return postJSON(ctx, m, f["webhookUrl"], nil, payload)
		},
	})

	RegisterKind(&Kind{
		Name: "nextcloudtalk", Label: "Nextcloud Talk", Group: "chat",
		Docs: "https://nextcloud-talk.readthedocs.io/en/latest/bots/",
		Fields: []KindField{
			{Key: "serverUrl", Label: "Nextcloud URL", Type: "url", Required: true, Placeholder: "https://cloud.example.org"},
			{Key: "conversationToken", Label: "Conversation token", Type: "text", Required: true, Placeholder: "a1b2c3d4", Hint: "The last part of the conversation's link (…/call/<token>)."},
			{Key: "botSecret", Label: "Bot secret", Type: "secret", Required: true,
				Hint: "Install a bot with occ talk:bot:install (feature: response), add it to the conversation with occ talk:bot:setup, and paste the same secret."},
		},
		Validate: chatFields(map[string]func(string) error{"conversationToken": chatNoSlash("Conversation token")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			message := chatClip("**"+n.title()+"**\n\n"+n.body(), 32000)
			random := make([]byte, 32)
			rand.Read(random)
			nonce := hex.EncodeToString(random)
			mac := hmac.New(sha256.New, []byte(f["botSecret"]))
			mac.Write([]byte(nonce + message))
			ref := sha256.Sum256([]byte(platform.ID()))
			headers := map[string]string{"OCS-APIRequest": "true", "Accept": "application/json",
				"X-Nextcloud-Talk-Bot-Random": nonce, "X-Nextcloud-Talk-Bot-Signature": hex.EncodeToString(mac.Sum(nil))}
			address := strings.TrimRight(f["serverUrl"], "/") + "/ocs/v2.php/apps/spreed/api/v1/bot/" + url.PathEscape(f["conversationToken"]) + "/message"
			_, err := chatJSON(ctx, m, "POST", address, headers, map[string]string{"message": message, "referenceId": hex.EncodeToString(ref[:])})
			return err
		},
	})

	RegisterKind(&Kind{
		Name: "pumble", Label: "Pumble", Group: "chat",
		Docs:     "https://pumble.com/help/integrations/add-pumble-apps/incoming-webhooks-for-pumble/",
		Fields:   []KindField{{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Hint: "Add the Incoming Webhooks app to a channel and paste its URL."}},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, f["webhookUrl"], nil, map[string]string{"text": chatClip(chatDefuse("*"+n.title()+"*\n"+n.body()), 4000)})
		},
	})

	RegisterKind(&Kind{
		Name: "zohocliq", Label: "Zoho Cliq", Group: "chat",
		Docs: "https://www.zoho.com/cliq/help/platform/webhook-tokens.html",
		Fields: []KindField{{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Placeholder: "https://cliq.zoho.com/api/v2/channelsbyname/alerts/message?zapikey=…",
			Hint: "A channel's message API URL with a webhook token as zapikey."}},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, f["webhookUrl"], nil, map[string]string{"text": chatClip(chatDefuse("*"+n.title()+"*\n"+n.body()), 4000)})
		},
	})

	RegisterKind(&Kind{
		Name: "feishu", Label: "Feishu / Lark", Group: "chat",
		Docs: "https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot",
		Fields: []KindField{
			{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Placeholder: "https://open.feishu.cn/open-apis/bot/v2/hook/…", Hint: "The custom bot's webhook; Lark uses open.larksuite.com."},
			{Key: "signingSecret", Label: "Signing secret", Type: "secret", Hint: "Only when the bot's signature verification is on."},
			{Key: "messageType", Label: "Message type", Type: "select", Options: []string{"post", "text"}, Default: "post"},
		},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			payload := map[string]any{}
			if f["messageType"] == "text" {
				payload["msg_type"] = "text"
				payload["content"] = map[string]string{"text": chatClip(chatText(n), 10000)}
			} else {
				lines := [][]map[string]string{}
				for _, line := range strings.Split(chatClip(n.body(), 10000), "\n") {
					lines = append(lines, []map[string]string{{"tag": "text", "text": line}})
				}
				payload["msg_type"] = "post"
				payload["content"] = map[string]any{"post": map[string]any{"zh_cn": map[string]any{"title": chatClip(n.title(), 200), "content": lines}}}
			}
			if f["signingSecret"] != "" {
				ts := strconv.FormatInt(m.now().Unix(), 10)
				mac := hmac.New(sha256.New, []byte(ts+"\n"+f["signingSecret"]))
				payload["timestamp"] = ts
				payload["sign"] = base64.StdEncoding.EncodeToString(mac.Sum(nil))
			}
			b, err := chatJSON(ctx, m, "POST", f["webhookUrl"], nil, payload)
			if err != nil {
				return err
			}
			if err = chatCode(b, "code"); err != nil {
				return err
			}
			return chatCode(b, "StatusCode")
		},
	})

	RegisterKind(&Kind{
		Name: "dingtalk", Label: "DingTalk", Group: "chat",
		Docs: "https://open.dingtalk.com/document/robots/custom-robot-access",
		Fields: []KindField{
			{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Placeholder: "https://oapi.dingtalk.com/robot/send?access_token=…"},
			{Key: "signingSecret", Label: "Signing secret", Type: "secret", Placeholder: "SEC…", Hint: "Only when the robot's security setting is Additional signature."},
		},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			address := f["webhookUrl"]
			if f["signingSecret"] != "" {
				u, err := url.Parse(address)
				if err != nil {
					return errors.New("the webhook URL is not valid")
				}
				ts := strconv.FormatInt(m.now().UnixMilli(), 10)
				mac := hmac.New(sha256.New, []byte(f["signingSecret"]))
				mac.Write([]byte(ts + "\n" + f["signingSecret"]))
				q := u.Query()
				q.Set("timestamp", ts)
				q.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
				u.RawQuery = q.Encode()
				address = u.String()
			}
			text := "### " + n.title() + "\n\n" + strings.ReplaceAll(n.body(), "\n", "\n\n")
			b, err := chatJSON(ctx, m, "POST", address, nil, map[string]any{"msgtype": "markdown",
				"markdown": map[string]string{"title": chatClip(n.title(), 100), "text": chatClipBytes(text, 5000)}})
			if err != nil {
				return err
			}
			return chatCode(b, "errcode")
		},
	})

	RegisterKind(&Kind{
		Name: "wecom", Label: "WeCom (WeChat Work)", Group: "chat",
		Docs: "https://developer.work.weixin.qq.com/document/path/91770",
		Fields: []KindField{
			{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Placeholder: "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…", Hint: "Add a group robot to the group chat and copy its webhook."},
			{Key: "messageType", Label: "Message type", Type: "select", Options: []string{"markdown", "text"}, Default: "markdown"},
		},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			payload := map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": chatClipBytes("**"+n.title()+"**\n"+n.body(), 4096)}}
			if f["messageType"] == "text" {
				payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": chatClipBytes(chatText(n), 2048)}}
			}
			b, err := chatJSON(ctx, m, "POST", f["webhookUrl"], nil, payload)
			if err != nil {
				return err
			}
			return chatCode(b, "errcode")
		},
	})

	RegisterKind(&Kind{
		Name: "line", Label: "LINE", Group: "chat",
		Docs: "https://developers.line.biz/en/reference/messaging-api/#send-push-message",
		Fields: []KindField{
			{Key: "accessToken", Label: "Channel access token", Type: "secret", Required: true, Hint: "From the Messaging API channel in the LINE Developers console."},
			{Key: "to", Label: "User, group or room ID", Type: "text", Required: true, Placeholder: "U4af4980629…", Hint: "The ID the bot sends to (it starts with U, C or R), not a LINE ID."},
		},
		Validate: chatFields(map[string]func(string) error{"to": func(v string) error {
			if !chatLineTarget.MatchString(v) {
				return errors.New("User, group or room ID must be U, C or R followed by 32 hex characters")
			}
			return nil
		}}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, chatLineAPI+"/v2/bot/message/push", map[string]string{"Authorization": "Bearer " + f["accessToken"]},
				map[string]any{"to": f["to"], "messages": []map[string]string{{"type": "text", "text": chatClip(chatText(n), 5000)}}})
		},
	})

	RegisterKind(&Kind{
		Name: "threema", Label: "Threema", Group: "chat",
		Docs: "https://gateway.threema.ch/en/developer/api",
		Fields: []KindField{
			{Key: "gatewayId", Label: "Gateway ID", Type: "text", Required: true, Placeholder: "*ABCDEFG", Hint: "A Threema Gateway ID in Basic mode."},
			{Key: "apiSecret", Label: "API secret", Type: "secret", Required: true},
			{Key: "recipient", Label: "Recipient", Type: "text", Required: true, Placeholder: "ECHOECHO", Hint: "A Threema ID, a phone number with country code, or an email address linked to Threema."},
		},
		Validate: chatFields(map[string]func(string) error{
			"gatewayId": func(v string) error {
				if !chatThreemaFrom.MatchString(v) {
					return errors.New("Gateway ID must be * followed by 7 capital letters or digits")
				}
				return nil
			},
			"recipient": func(v string) error { _, _, err := threemaRecipient(v); return err },
		}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			param, to, err := threemaRecipient(f["recipient"])
			if err != nil {
				return err
			}
			form := url.Values{"from": {f["gatewayId"]}, param: {to}, "text": {chatClipBytes(chatText(n), 3500)}, "secret": {f["apiSecret"]}}
			return m.post(ctx, chatThreemaAPI+"/send_simple", map[string]string{"Accept": "*/*"}, []byte(form.Encode()), "application/x-www-form-urlencoded; charset=utf-8")
		},
	})

	RegisterKind(&Kind{
		Name: "signal", Label: "Signal", Group: "chat",
		Docs: "https://github.com/bbernhard/signal-cli-rest-api",
		Fields: []KindField{
			{Key: "apiUrl", Label: "signal-cli REST API URL", Type: "url", Required: true, Placeholder: "http://signal-api:8080", Hint: "A signal-cli-rest-api server with the sender number registered or linked."},
			{Key: "number", Label: "Sender number", Type: "text", Required: true, Placeholder: "+15551234567"},
			{Key: "recipients", Label: "Recipients", Type: "text", Required: true, Placeholder: "+15557654321, group.ABC…", Hint: "Phone numbers, usernames or group IDs, separated by commas."},
		},
		Validate: chatFields(map[string]func(string) error{
			"number": func(v string) error {
				if !strings.HasPrefix(v, "+") || !chatPhone.MatchString(v) {
					return errors.New("Sender number must be in international format, like +15551234567")
				}
				return nil
			},
			"recipients": func(v string) error {
				if len(signalRecipients(v)) == 0 {
					return errors.New("Signal needs at least one recipient")
				}
				return nil
			},
		}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			_, err := chatJSON(ctx, m, "POST", strings.TrimRight(f["apiUrl"], "/")+"/v2/send", nil,
				map[string]any{"message": chatClip(chatText(n), 4000), "number": f["number"], "recipients": signalRecipients(f["recipients"])})
			return err
		},
	})

	RegisterKind(&Kind{
		Name: "kook", Label: "KOOK", Group: "chat",
		Docs: "https://developer.kookapp.cn/doc/http/message",
		Fields: []KindField{
			{Key: "botToken", Label: "Bot token", Type: "secret", Required: true, Hint: "From the KOOK developer center; invite the bot to the server first."},
			{Key: "channelId", Label: "Channel ID", Type: "text", Required: true, Hint: "Turn on developer mode in KOOK and copy the text channel's ID."},
		},
		Validate: chatFields(map[string]func(string) error{"channelId": chatNoSlash("Channel ID")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			content := "**" + chatKMarkdownEsc.Replace(n.title()) + "**\n" + chatKMarkdownEsc.Replace(chatClip(n.body(), 7000))
			b, err := chatJSON(ctx, m, "POST", chatKookAPI+"/api/v3/message/create", map[string]string{"Authorization": "Bot " + f["botToken"]},
				map[string]any{"type": 9, "target_id": f["channelId"], "content": content})
			if err != nil {
				return err
			}
			return chatCode(b, "code")
		},
	})

	RegisterKind(&Kind{
		Name: "bale", Label: "Bale", Group: "chat",
		Docs: "https://docs.bale.ai/",
		Fields: []KindField{
			{Key: "botToken", Label: "Bot token", Type: "secret", Required: true, Hint: "From @BotFather in Bale."},
			{Key: "chatId", Label: "Chat ID", Type: "text", Required: true, Placeholder: "123456789"},
		},
		Validate: chatFields(map[string]func(string) error{"botToken": chatNoSlash("Bot token"), "chatId": chatNoSlash("Chat ID")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			b, err := chatJSON(ctx, m, "POST", chatBaleAPI+"/bot"+f["botToken"]+"/sendMessage", nil,
				map[string]any{"chat_id": f["chatId"], "text": chatClip(chatText(n), 4000)})
			if err != nil {
				return err
			}
			var res struct {
				OK          *bool  `json:"ok"`
				Description string `json:"description"`
			}
			if json.Unmarshal(b, &res) == nil && res.OK != nil && !*res.OK {
				return errors.New("Bale refused the message: " + chatClip(res.Description, 200))
			}
			return nil
		},
	})

	RegisterKind(&Kind{
		Name: "stackfield", Label: "Stackfield", Group: "chat",
		Docs:     "https://www.stackfield.com/developer-api",
		Fields:   []KindField{{Key: "webhookUrl", Label: "Webhook URL", Type: "secret", Required: true, Hint: "In an unencrypted room, open Integrations, add a WebHook for chat messages and copy its POST URL."}},
		Validate: chatFields(map[string]func(string) error{"webhookUrl": chatSecretURL("Webhook URL")}),
		Send: func(ctx context.Context, m *Module, f map[string]string, n Notification) error {
			return postJSON(ctx, m, f["webhookUrl"], nil, map[string]string{"Title": chatClip(n.title()+"\n"+n.body(), 4000)})
		},
	})
}

// signalRecipients splits a comma separated recipient list.
func signalRecipients(v string) []string {
	out := []string{}
	for _, r := range strings.Split(v, ",") {
		if r = strings.TrimSpace(r); r != "" {
			out = append(out, r)
		}
	}
	return out
}
