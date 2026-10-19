package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type chatRequest struct {
	method, path, query string
	header              http.Header
	body                []byte
}

func (r chatRequest) json(t *testing.T) map[string]any {
	t.Helper()
	var v map[string]any
	if err := json.Unmarshal(r.body, &v); err != nil {
		t.Fatalf("body is not JSON: %v %s", err, r.body)
	}
	return v
}

func chatAt(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			a, _ := v.([]any)
			if k >= len(a) {
				return nil
			}
			v = a[k]
		}
	}
	return v
}

func TestKindsChat(t *testing.T) {
	var mu sync.Mutex
	var last chatRequest
	reply := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = chatRequest{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Clone(), b}
		out := reply
		mu.Unlock()
		w.Write([]byte(out))
	}))
	defer srv.Close()
	saved := [4]string{chatLineAPI, chatThreemaAPI, chatKookAPI, chatBaleAPI}
	chatLineAPI, chatThreemaAPI, chatKookAPI, chatBaleAPI = srv.URL, srv.URL, srv.URL, srv.URL
	defer func() { chatLineAPI, chatThreemaAPI, chatKookAPI, chatBaleAPI = saved[0], saved[1], saved[2], saved[3] }()

	at := time.Date(2026, 10, 18, 9, 30, 0, 0, time.UTC)
	m := &Module{Now: func() time.Time { return at }}
	alert := Alert{ID: 77, Type: "monitor.down", Level: "critical", Environment: "web-01", Title: "API is down @here",
		Message: "Connection refused <b>", Details: map[string]string{"Monitor": "API", "URL": "https://api.example.org"}, StartedAt: at}
	resolvedAt := at.Add(time.Hour)
	resolved := alert
	resolved.ResolvedAt = &resolvedAt
	test := Alert{Title: "Test notification", Level: "info", Message: "This is a test", StartedAt: at}

	cases := []struct {
		kind   string
		fields map[string]string
		reply  string
		check  func(t *testing.T, r chatRequest, n Notification)
	}{
		{"teams", map[string]string{"webhookUrl": srv.URL + "/workflows/abc"}, "", func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/workflows/abc" || v["type"] != "message" || chatAt(v, "attachments", 0, "contentType") != "application/vnd.microsoft.card.adaptive" {
				t.Fatalf("teams %s %s", r.path, r.body)
			}
			card := chatAt(v, "attachments", 0, "content")
			if chatAt(card, "type") != "AdaptiveCard" || chatAt(card, "body", 0, "text") != n.title() {
				t.Fatalf("teams card %s", r.body)
			}
			if n.Event != "test" && chatAt(card, "body", 2, "type") != "FactSet" {
				t.Fatalf("teams facts %s", r.body)
			}
			if n.Event == "open" && chatAt(card, "body", 2, "facts", 1, "title") != "Monitor" {
				t.Fatalf("teams details %s", r.body)
			}
		}},
		{"googlechat", map[string]string{"webhookUrl": srv.URL + "/v1/spaces/X/messages?key=k&token=t"}, "", func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/v1/spaces/X/messages" || r.query != "key=k&token=t" || !strings.HasPrefix(v["text"].(string), "*"+n.title()+"*\n") {
				t.Fatalf("googlechat %s %s", r.path, r.body)
			}
		}},
		{"matrix", map[string]string{"homeserverUrl": srv.URL + "/", "accessToken": "syt_tok", "roomId": "!room:example.org"}, `{"event_id":"$e"}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.method != "PUT" || !strings.HasPrefix(r.path, "/_matrix/client/v3/rooms/%21room:example.org/send/m.room.message/wmi-") || r.header.Get("Authorization") != "Bearer syt_tok" {
				t.Fatalf("matrix %s %s %s", r.method, r.path, r.header)
			}
			if v["msgtype"] != "m.text" || v["format"] != "org.matrix.custom.html" || !strings.HasPrefix(v["formatted_body"].(string), "<strong>") {
				t.Fatalf("matrix %s", r.body)
			}
			if n.Event == "open" && (!strings.Contains(v["formatted_body"].(string), "Connection refused &lt;b&gt;") || strings.Contains(v["body"].(string), "@here")) {
				t.Fatalf("matrix escaping %s", r.body)
			}
		}},
		{"rocketchat", map[string]string{"webhookUrl": srv.URL + "/hooks/id/tok", "channel": "#ops", "username": "WMI"}, `{"success":true}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/hooks/id/tok" || v["channel"] != "#ops" || v["alias"] != "WMI" || !strings.HasPrefix(v["text"].(string), "*") {
				t.Fatalf("rocketchat %s %s", r.path, r.body)
			}
			if strings.Contains(v["text"].(string), "@here") {
				t.Fatalf("rocketchat mass mention %s", r.body)
			}
		}},
		{"nextcloudtalk", map[string]string{"serverUrl": srv.URL, "conversationToken": "abc123", "botSecret": "s3cret-s3cret-s3cret-s3cret-s3cret-s3cret"}, "", func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/ocs/v2.php/apps/spreed/api/v1/bot/abc123/message" || r.header.Get("OCS-APIRequest") != "true" {
				t.Fatalf("nextcloudtalk %s %s", r.path, r.header)
			}
			random, msg := r.header.Get("X-Nextcloud-Talk-Bot-Random"), v["message"].(string)
			mac := hmac.New(sha256.New, []byte("s3cret-s3cret-s3cret-s3cret-s3cret-s3cret"))
			mac.Write([]byte(random + msg))
			if random == "" || r.header.Get("X-Nextcloud-Talk-Bot-Signature") != hex.EncodeToString(mac.Sum(nil)) || !strings.HasPrefix(msg, "**"+n.title()+"**") || len(v["referenceId"].(string)) != 64 {
				t.Fatalf("nextcloudtalk signature %s %s", r.header, r.body)
			}
		}},
		{"pumble", map[string]string{"webhookUrl": srv.URL + "/workspaces/w/x"}, "", func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); r.path != "/workspaces/w/x" || !strings.HasPrefix(v["text"].(string), "*") {
				t.Fatalf("pumble %s", r.body)
			}
		}},
		{"zohocliq", map[string]string{"webhookUrl": srv.URL + "/api/v2/channelsbyname/alerts/message?zapikey=z"}, "", func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); r.query != "zapikey=z" || !strings.HasPrefix(v["text"].(string), "*"+chatDefuse(n.title())+"*\n") {
				t.Fatalf("zohocliq %s %s", r.query, r.body)
			}
		}},
		{"feishu", map[string]string{"webhookUrl": srv.URL + "/open-apis/bot/v2/hook/h", "signingSecret": "fs"}, `{"code":0,"msg":"success"}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			ts := v["timestamp"].(string)
			mac := hmac.New(sha256.New, []byte(ts+"\nfs"))
			if v["msg_type"] != "post" || chatAt(v, "content", "post", "zh_cn", "title") != n.title() || ts != "1792315800" || v["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
				t.Fatalf("feishu %s", r.body)
			}
			if chatAt(v, "content", "post", "zh_cn", "content", 0, 0, "tag") != "text" {
				t.Fatalf("feishu content %s", r.body)
			}
		}},
		{"feishu", map[string]string{"webhookUrl": srv.URL + "/open-apis/bot/v2/hook/h", "messageType": "text"}, `{"code":0}`, func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); v["msg_type"] != "text" || !strings.HasPrefix(chatAt(v, "content", "text").(string), n.title()) || v["sign"] != nil {
				t.Fatalf("feishu text %s", r.body)
			}
		}},
		{"dingtalk", map[string]string{"webhookUrl": srv.URL + "/robot/send?access_token=a", "signingSecret": "SECx"}, `{"errcode":0,"errmsg":"ok"}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			q, _ := url.ParseQuery(r.query)
			mac := hmac.New(sha256.New, []byte("SECx"))
			mac.Write([]byte(q.Get("timestamp") + "\nSECx"))
			if q.Get("access_token") != "a" || q.Get("timestamp") != "1792315800000" || q.Get("sign") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
				t.Fatalf("dingtalk query %s", r.query)
			}
			if v["msgtype"] != "markdown" || chatAt(v, "markdown", "title") != n.title() || !strings.HasPrefix(chatAt(v, "markdown", "text").(string), "### ") {
				t.Fatalf("dingtalk %s", r.body)
			}
		}},
		{"wecom", map[string]string{"webhookUrl": srv.URL + "/cgi-bin/webhook/send?key=k"}, `{"errcode":0}`, func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); v["msgtype"] != "markdown" || !strings.HasPrefix(chatAt(v, "markdown", "content").(string), "**"+n.title()) || r.query != "key=k" {
				t.Fatalf("wecom %s", r.body)
			}
		}},
		{"wecom", map[string]string{"webhookUrl": srv.URL + "/cgi-bin/webhook/send?key=k", "messageType": "text"}, `{"errcode":0}`, func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); v["msgtype"] != "text" || !strings.HasPrefix(chatAt(v, "text", "content").(string), n.title()) {
				t.Fatalf("wecom text %s", r.body)
			}
		}},
		{"line", map[string]string{"accessToken": "lt", "to": "U4af4980629" + strings.Repeat("0", 22)}, "{}", func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/v2/bot/message/push" || r.header.Get("Authorization") != "Bearer lt" || v["to"] != "U4af4980629"+strings.Repeat("0", 22) ||
				chatAt(v, "messages", 0, "type") != "text" || !strings.HasPrefix(chatAt(v, "messages", 0, "text").(string), n.title()) {
				t.Fatalf("line %s %s", r.path, r.body)
			}
		}},
		{"threema", map[string]string{"gatewayId": "*ABCDEFG", "apiSecret": "ts", "recipient": "+41 79 123 45 67"}, "abcdef0123456789", func(t *testing.T, r chatRequest, n Notification) {
			q, _ := url.ParseQuery(string(r.body))
			if r.path != "/send_simple" || !strings.HasPrefix(r.header.Get("Content-Type"), "application/x-www-form-urlencoded") ||
				q.Get("from") != "*ABCDEFG" || q.Get("phone") != "41791234567" || q.Get("secret") != "ts" || !strings.HasPrefix(q.Get("text"), n.title()) {
				t.Fatalf("threema %s %s", r.path, r.body)
			}
		}},
		{"threema", map[string]string{"gatewayId": "*ABCDEFG", "apiSecret": "ts", "recipient": "echoecho"}, "id", func(t *testing.T, r chatRequest, n Notification) {
			if q, _ := url.ParseQuery(string(r.body)); q.Get("to") != "ECHOECHO" || q.Has("phone") {
				t.Fatalf("threema id %s", r.body)
			}
		}},
		{"signal", map[string]string{"apiUrl": srv.URL + "/", "number": "+15551234567", "recipients": "+15557654321, group.abc ,"}, `{"timestamp":"1"}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/v2/send" || v["number"] != "+15551234567" || chatAt(v, "recipients", 1) != "group.abc" || chatAt(v, "recipients", 2) != nil || !strings.HasPrefix(v["message"].(string), n.title()) {
				t.Fatalf("signal %s %s", r.path, r.body)
			}
		}},
		{"kook", map[string]string{"botToken": "kt", "channelId": "123"}, `{"code":0,"message":"操作成功"}`, func(t *testing.T, r chatRequest, n Notification) {
			v := r.json(t)
			if r.path != "/api/v3/message/create" || r.header.Get("Authorization") != "Bot kt" || v["type"] != float64(9) || v["target_id"] != "123" || !strings.HasPrefix(v["content"].(string), "**") {
				t.Fatalf("kook %s %s", r.path, r.body)
			}
			if n.Event == "open" && !strings.Contains(v["content"].(string), `Connection refused <b\>`) {
				t.Fatalf("kook escaping %s", r.body)
			}
		}},
		{"bale", map[string]string{"botToken": "123:abc", "chatId": "42"}, `{"ok":true}`, func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); r.path != "/bot123:abc/sendMessage" || v["chat_id"] != "42" || !strings.HasPrefix(v["text"].(string), n.title()) {
				t.Fatalf("bale %s %s", r.path, r.body)
			}
		}},
		{"stackfield", map[string]string{"webhookUrl": srv.URL + "/apiv1/Webhook/x"}, "", func(t *testing.T, r chatRequest, n Notification) {
			if v := r.json(t); r.path != "/apiv1/Webhook/x" || !strings.HasPrefix(v["Title"].(string), n.title()+"\n") {
				t.Fatalf("stackfield %s", r.body)
			}
		}},
	}
	seen := map[string]bool{}
	for _, c := range cases {
		seen[c.kind] = true
		k := kindOf(c.kind)
		if k == nil || k.Group != "chat" || k.Docs == "" {
			t.Fatalf("%s is not registered as a chat kind with docs", c.kind)
		}
		a := Alerter{Name: c.kind, Kind: c.kind, MinLevel: "info", Destination: Destination{Fields: c.fields}}
		if err := validate(a); err != nil {
			t.Fatalf("%s: %v", c.kind, err)
		}
		for _, n := range []Notification{{Event: "open", Alert: alert}, {Event: "resolve", Alert: resolved}, {Event: "test", Alert: test}} {
			mu.Lock()
			reply, last = c.reply, chatRequest{}
			mu.Unlock()
			if err := m.send(context.Background(), a, n); err != nil {
				t.Fatalf("%s %s: %v", c.kind, n.Event, err)
			}
			mu.Lock()
			r := last
			mu.Unlock()
			if c.kind != "matrix" && r.method != "POST" {
				t.Fatalf("%s method %s", c.kind, r.method)
			}
			c.check(t, r, n)
		}
	}
	if len(seen) != 16 {
		t.Fatalf("tested %d kinds", len(seen))
	}
}

func TestKindsChatErrors(t *testing.T) {
	var reply string
	var status int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte(reply))
	}))
	defer srv.Close()
	saved := chatKookAPI
	chatKookAPI = srv.URL
	defer func() { chatKookAPI = saved }()
	m := &Module{}
	n := Notification{Event: "test", Alert: Alert{Title: "Test", Level: "info"}}
	for _, c := range []struct {
		kind   string
		fields map[string]string
		status int
		reply  string
		want   string
	}{
		{"feishu", map[string]string{"webhookUrl": srv.URL + "/hook/secret-token"}, 200, `{"code":19021,"msg":"sign match fail"}`, "error 19021: sign match fail"},
		{"dingtalk", map[string]string{"webhookUrl": srv.URL + "/robot/send?access_token=secret-token"}, 200, `{"errcode":310000,"errmsg":"sign not match"}`, "error 310000"},
		{"wecom", map[string]string{"webhookUrl": srv.URL + "/send?key=secret-token"}, 200, `{"errcode":93000,"errmsg":"invalid webhook url"}`, "error 93000"},
		{"kook", map[string]string{"botToken": "secret-token", "channelId": "1"}, 200, `{"code":40100,"message":"unauthorized"}`, "error 40100"},
		{"matrix", map[string]string{"homeserverUrl": srv.URL, "accessToken": "secret-token", "roomId": "!r"}, 403, `{"errcode":"M_FORBIDDEN"}`, "HTTP 403"},
		{"teams", map[string]string{"webhookUrl": "http://127.0.0.1:1/secret-token"}, 200, "", ""},
	} {
		status, reply = c.status, c.reply
		err := m.send(context.Background(), Alerter{Kind: c.kind, Destination: Destination{Fields: c.fields}}, n)
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "secret-token") {
			t.Fatalf("%s: %v", c.kind, err)
		}
	}
}

func TestKindsChatValidation(t *testing.T) {
	for _, c := range []struct {
		kind   string
		fields map[string]string
	}{
		{"teams", map[string]string{}},
		{"teams", map[string]string{"webhookUrl": "not a url"}},
		{"googlechat", map[string]string{"webhookUrl": "ftp://x"}},
		{"matrix", map[string]string{"homeserverUrl": "https://m.org", "accessToken": "t"}},
		{"matrix", map[string]string{"homeserverUrl": "https://m.org", "accessToken": "t", "roomId": "#alias:m.org"}},
		{"rocketchat", map[string]string{"webhookUrl": "https://r.org/hooks/x", "channel": "ops"}},
		{"nextcloudtalk", map[string]string{"serverUrl": "https://c.org", "conversationToken": "a/b", "botSecret": "s"}},
		{"nextcloudtalk", map[string]string{"serverUrl": "https://c.org", "botSecret": "s"}},
		{"pumble", map[string]string{}},
		{"zohocliq", map[string]string{"webhookUrl": "zoho"}},
		{"feishu", map[string]string{"webhookUrl": "https://f.cn/h", "messageType": "card"}},
		{"dingtalk", map[string]string{"signingSecret": "SEC"}},
		{"wecom", map[string]string{"webhookUrl": "https://q.com/s", "messageType": "news"}},
		{"line", map[string]string{"accessToken": "t", "to": "@lineid"}},
		{"threema", map[string]string{"gatewayId": "ABCDEFGH", "apiSecret": "s", "recipient": "ECHOECHO"}},
		{"threema", map[string]string{"gatewayId": "*ABCDEFG", "apiSecret": "s", "recipient": "nobody"}},
		{"signal", map[string]string{"apiUrl": "http://s:8080", "number": "15551234567", "recipients": "+1555"}},
		{"signal", map[string]string{"apiUrl": "http://s:8080", "number": "+15551234567", "recipients": " , "}},
		{"kook", map[string]string{"botToken": "t"}},
		{"bale", map[string]string{"botToken": "1:a/b", "chatId": "1"}},
		{"stackfield", map[string]string{"webhookUrl": "https://s.com/x", "extra": "y"}},
	} {
		if err := validate(Alerter{Name: "x", Kind: c.kind, MinLevel: "info", Destination: Destination{Fields: c.fields}}); err == nil {
			t.Errorf("%s %v was accepted", c.kind, c.fields)
		}
	}
	if s := chatClip("abcdef", 4); s != "abc…" {
		t.Errorf("chatClip %q", s)
	}
	if s := chatClipBytes("ééé", 5); s != "…" && len(s) > 5 {
		t.Errorf("chatClipBytes %q", s)
	}
	if s := chatDefuse("ping @all and @Here, not @alice"); strings.Contains(s, "@all") || strings.Contains(s, "@Here") || !strings.Contains(s, "@alice") {
		t.Errorf("chatDefuse %q", s)
	}
}
