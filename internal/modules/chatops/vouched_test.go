package chatops

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"image/png"
	"io"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"wemanageit/internal/platform"
)

const (
	teamsBot     = "11111111-2222-3333-4444-555555555555"
	teamsOrg     = "66666666-7777-8888-9999-000000000000"
	teamsAddress = "https://smba.trafficmanager.net/amer/"
)

// vouchedKey signs as the platforms do, and is the service account's too.
var vouchedKey = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

var googleFile = sync.OnceValue(func() string {
	b, _ := x509.MarshalPKCS8PrivateKey(vouchedKey())
	out, _ := json.MarshalIndent(map[string]string{"type": "service_account", "client_email": "bot@example.iam.gserviceaccount.com", "private_key_id": "k", "token_uri": "https://evil.example/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}))}, "", "  ")
	return string(out)
})

var vouchedCert = sync.OnceValue(func() string {
	x := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "chat"}, NotAfter: time.Now().Add(time.Hour)}
	b, err := x509.CreateCertificate(rand.Reader, x, x, &vouchedKey().PublicKey, vouchedKey())
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: b}))
})

func vouchedAnswers(base string) map[string]any {
	key := func(id string, more map[string]any) map[string]any {
		b, _ := json.Marshal(jose.JSONWebKey{Key: &vouchedKey().PublicKey, KeyID: id})
		out := map[string]any{}
		_ = json.Unmarshal(b, &out)
		maps.Copy(out, more)
		return out
	}
	token := map[string]any{"access_token": "platform-access-token", "expires_in": 3600}
	return map[string]any{
		"/v1/.well-known/openidconfiguration": map[string]any{"jwks_uri": base + "/keys"},
		"/keys":                               map[string]any{"keys": []any{key("k1", map[string]any{"endorsements": []string{"msteams"}}), key("skype", map[string]any{"endorsements": []string{"skype"}})}},
		"/service_accounts/v1/metadata/x509/" + googleIssuer: map[string]string{"k1": vouchedCert()},
		"/" + teamsOrg + "/oauth2/v2.0/token":                token,
		"/token":                                             token,
	}
}

func vouchedToken(key string, claims map[string]any) string {
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: vouchedKey(), KeyID: key}}, nil)
	if err != nil {
		panic(err)
	}
	out, err := jwt.Signed(s).Claims(claims).Serialize()
	if err != nil {
		panic(err)
	}
	return out
}

func vouchedClaims(c Connection, at time.Time) map[string]any {
	if c.Provider == "teams" {
		return map[string]any{"iss": "https://api.botframework.com", "aud": teamsBot, "exp": at.Add(time.Hour).Unix(), "nbf": at.Unix(), "serviceurl": teamsAddress}
	}
	return map[string]any{"iss": googleIssuer, "aud": "123456789012", "exp": at.Add(time.Hour).Unix(), "iat": at.Unix()}
}

// vouchedBody is a request's body as the platform writes it.
func vouchedBody(c Connection, x message) map[string]any {
	if c.Provider == "teams" {
		in := map[string]any{"type": "message", "id": x.id, "timestamp": x.at.UTC(), "serviceUrl": teamsAddress, "channelId": "msteams", "from": map[string]string{"id": x.user, "name": "Ann Example"},
			"recipient": map[string]string{"id": "28:" + teamsBot, "name": "WeManageIt"}, "conversation": map[string]any{"id": x.channel, "conversationType": "personal"},
			"channelData": map[string]any{"tenant": map[string]string{"id": teamsOrg}}}
		if strings.HasPrefix(x.channel, "19:") {
			in["conversation"] = map[string]any{"id": x.channel + ";messageid=42", "conversationType": "channel"}
			in["channelData"] = map[string]any{"tenant": map[string]string{"id": teamsOrg}, "channel": map[string]string{"id": x.channel}}
			in["entities"] = []any{map[string]any{"type": "mention", "text": "<at>WeManageIt</at>", "mentioned": map[string]string{"id": "28:" + teamsBot}}}
			in["text"] = "<at>WeManageIt</at>&nbsp;" + x.text + "\n"
		} else {
			in["text"] = x.text
		}
		if raw, ok := strings.CutPrefix(x.text, "\x00/"); ok {
			in["text"] = raw
		}
		if x.value != "" {
			delete(in, "text")
			in["value"], in["replyToId"] = map[string]any{"wmi": x.value}, "9"
		}
		return in
	}
	in := map[string]any{"type": "MESSAGE", "eventTime": x.at.UTC(), "user": map[string]string{"name": "users/" + x.user, "displayName": "Ann Example", "type": "HUMAN"}, "space": map[string]string{"name": "spaces/" + x.channel, "type": "ROOM"},
		"message": map[string]any{"name": "spaces/" + x.channel + "/messages/T1." + x.id, "text": "/wmi " + x.text, "argumentText": " " + x.text, "slashCommand": map[string]string{"commandId": "1"}, "thread": map[string]string{"name": "spaces/" + x.channel + "/threads/T1"}}}
	if raw, ok := strings.CutPrefix(x.text, "\x00/"); ok {
		_, rest, _ := strings.Cut(raw, " ")
		in["message"].(map[string]any)["text"], in["message"].(map[string]any)["argumentText"] = "/"+raw, rest
	}
	if x.value != "" {
		in["type"], in["action"] = "CARD_CLICKED", map[string]any{"actionMethodName": "wmi", "parameters": []any{map[string]string{"key": "value", "value": x.value}}}
	}
	return in
}

func vouchedRequest(c Connection, x message, path string) *http.Request {
	b, _ := json.Marshal(vouchedBody(c, x))
	q := httptest.NewRequest("POST", path, bytes.NewReader(b))
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("Authorization", "Bearer "+vouchedToken("k1", vouchedClaims(c, x.at)))
	return q
}

// A token has to be the platform's own, for this app and for now, and what
// comes with it has to be this organization's.
func TestVouched(t *testing.T) {
	r := newRig(t)
	admin := r.user("ann", "admin")
	for _, name := range []string{"teams", "googlechat"} {
		c := r.connect(admin, r.input(name))
		r.link(c, admin)
		send := func(key string, change func(claims, body map[string]any)) *http.Request {
			r.seq++
			x := message{user: r.person(name), channel: r.room(name), text: "whoami", at: r.now, id: platform.ID()}
			claims, body := vouchedClaims(c, x.at), vouchedBody(c, x)
			change(claims, body)
			b, _ := json.Marshal(body)
			q := httptest.NewRequest("POST", "/hooks/chatops/"+c.ID, bytes.NewReader(b))
			q.Header.Set("Authorization", "Bearer "+vouchedToken(key, claims))
			return q
		}
		r.deliver(send("k1", func(_, _ map[string]any) {}), 200)
		wrong := map[string]func(claims, body map[string]any){
			"audience": func(c, _ map[string]any) { c["aud"] = "another" },
			"issuer":   func(c, _ map[string]any) { c["iss"] = "https://evil.example" },
			"expired":  func(c, _ map[string]any) { c["exp"] = r.now.Add(-10 * time.Minute).Unix() },
			"no end":   func(c, _ map[string]any) { delete(c, "exp") },
			"old": func(_, b map[string]any) {
				b["timestamp"], b["eventTime"] = r.now.Add(-time.Hour).UTC(), r.now.Add(-time.Hour).UTC()
			},
		}
		if name == "teams" {
			wrong["service"] = func(_, b map[string]any) { b["serviceUrl"] = "https://evil.example/" }
			wrong["organization"] = func(_, b map[string]any) {
				b["channelData"] = map[string]any{"tenant": map[string]string{"id": teamsBot}}
			}
			wrong["platform"] = func(_, b map[string]any) { b["channelId"] = "skype" }
			r.deliver(send("skype", func(_, _ map[string]any) {}), 401)
		}
		for what, change := range wrong {
			r.now = r.now.Add(time.Minute)
			q := send("k1", change)
			w := httptest.NewRecorder()
			r.public.ServeHTTP(w, q)
			if w.Code != 401 {
				t.Fatal(name, what, "answered", w.Code)
			}
		}
		// An unknown key is asked for once in a while, not with every request.
		r.now = r.now.Add(6 * time.Minute)
		r.chat.take()
		for range 3 {
			r.deliver(send("unknown", func(_, _ map[string]any) {}), 401)
		}
		asked := 0
		for _, x := range r.chat.take() {
			if x.path == "/keys" || strings.HasPrefix(x.path, "/service_accounts/") {
				asked++
			}
		}
		if asked != 1 {
			t.Fatal(name, "keys were read", asked, "times")
		}
	}
}

func TestTeams(t *testing.T) {
	r := newRig(t)
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "e1", "name": "web-01", "status": "online"}}
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": "p1", "key": "OPS", "name": "Operations"}}
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("teams"))
	r.link(c, admin)
	r.chat.take()
	r.deliver(r.request(c, message{text: "status"}), 200)
	sent := r.chat.take()
	if len(sent) != 1 || sent[0].path != "/v3/conversations/19:ops@thread.tacv2;messageid=42/activities" || sent[0].auth != "Bearer platform-access-token" {
		t.Fatal("sent:", sent)
	}
	has(t, string(sent[0].raw), `"recipient":{"id":"29:ann"`, "AdaptiveCard", "TextBlock")
	// Without a message for one person, the answer goes to their own chat.
	real := r.m.Client.Transport
	r.m.Client.Transport = tripper(func(q *http.Request) (*http.Response, error) {
		if q.URL.Query().Get("isTargetedActivity") != "" {
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("Bad argument")), Header: http.Header{}, Request: q}, nil
		}
		return real.RoundTrip(q)
	})
	r.deliver(r.request(c, message{text: "status"}), 200)
	sent = r.chat.take()
	if len(sent) != 2 || sent[0].path != "/v3/conversations" || strings.Contains(sent[1].path, "19:ops") {
		t.Fatal("the private chat:", sent)
	}
	lacks(t, string(sent[1].raw), "recipient")
	r.m.Client.Transport = real
	// A form is a card with inputs.
	heard := r.say(c, "issue")
	has(t, heard, "Input.ChoiceSet", `"wmiForm":"wmi:issue"`, "field.summary")
	x := message{user: "29:ann", channel: r.room("teams"), at: r.now, id: "77", value: "x"}
	body := vouchedBody(c, x)
	body["value"] = map[string]any{"wmiForm": "wmi:issue", "field.project": "OPS", "field.summary": "Disk is full"}
	b, _ := json.Marshal(body)
	q := r.request(c, x)
	q.Body, q.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.deliver(q, 200)
	has(t, r.heard(), "Disk is full")

	p := providers["teams"]
	full, err := r.m.connection(r.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Post(r.ctx, r.m, full, r.room("teams"), "42", Message{Title: "Down", Color: 0xe5484d, Lines: []string{"<b>@everyone</b>"}, Buttons: []Button{{Label: "Restart", Value: "v", Danger: true}}, Picture: &Picture{PNG: []byte("\x89PNG")}}); err != nil {
		t.Fatal(err)
	}
	sent = r.chat.take()
	has(t, string(sent[0].raw), `"style":"attention"`, `"style":"destructive"`, "data:image/png;base64,"+base64.StdEncoding.EncodeToString([]byte("\x89PNG")))
	if sent[0].path != "/v3/conversations/19:ops@thread.tacv2;messageid=42/activities" {
		t.Fatal(sent[0].path)
	}
	if teamsService("https://evil.trafficmanager.net/amer/") != "" || teamsService("https://smba.trafficmanager.net/amer/") != "https://smba.trafficmanager.net/amer" {
		t.Fatal("the addresses of Teams")
	}

	// The app package.
	raw := r.web(admin, "", "GET", "/api/chatops/connections/"+c.ID+"/teams-app", nil, 200)
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) != 3 {
		t.Fatal(err)
	}
	for _, f := range z.File {
		in, _ := f.Open()
		b, _ := io.ReadAll(in)
		if f.Name == "manifest.json" {
			has(t, string(b), `"supportsTargetedMessages": true`, teamsBot, `"wmi.example.com"`)
			lacks(t, string(b), "teams-client-secret")
			continue
		}
		img, err := png.Decode(bytes.NewReader(b))
		if want := map[string]int{"color.png": 192, "outline.png": 32}[f.Name]; err != nil || img.Bounds().Dx() != want {
			t.Fatal(f.Name, err)
		}
	}
	r.web(r.user("bob", "viewer"), "", "GET", "/api/chatops/connections/"+c.ID+"/teams-app", nil, 403)
}

func TestGoogleChat(t *testing.T) {
	r := newRig(t)
	r.core.reply["GET /api/environments"] = []map[string]any{{"id": "e1", "name": "web-01", "status": "online"}}
	r.core.reply["GET /api/work/projects"] = []map[string]any{{"id": "p1", "key": "OPS", "name": "Operations"}}
	admin := r.user("ann", "admin")
	c := r.connect(admin, r.input("googlechat"))
	r.link(c, admin)
	r.chat.take()
	r.deliver(r.request(c, message{text: "status"}), 200)
	sent := r.chat.take()
	if len(sent) != 1 || sent[0].path != "/v1/spaces/AAAAops/messages" || sent[0].auth != "Bearer platform-access-token" {
		t.Fatal("sent:", sent)
	}
	has(t, string(sent[0].raw), `"privateMessageViewer":{"name":"users/1080042"}`, `"name":"spaces/AAAAops/threads/T1"`, "cardsV2")
	has(t, r.say(c, "issue"), "selectionInput", `"key":"form","value":"wmi:issue"`)
	x := message{user: r.person("googlechat"), channel: r.room("googlechat"), at: r.now, id: "77", value: "x"}
	body := vouchedBody(c, x)
	input := func(v string) map[string]any {
		return map[string]any{"stringInputs": map[string]any{"value": []string{v}}}
	}
	body["action"] = map[string]any{"parameters": []any{map[string]string{"key": "form", "value": "wmi:issue"}}}
	body["common"] = map[string]any{"formInputs": map[string]any{"field.project": input("OPS"), "field.summary": input("Disk is full")}}
	b, _ := json.Marshal(body)
	q := r.request(c, x)
	q.Body, q.ContentLength = io.NopCloser(bytes.NewReader(b)), int64(len(b))
	r.deliver(q, 200)
	has(t, r.heard(), "Disk is full")

	r.chat.mu.Lock()
	r.chat.answers["/v1/spaces/AAAAops/messages"] = map[string]any{"name": "spaces/AAAAops/messages/T9.M9", "thread": map[string]string{"name": "spaces/AAAAops/threads/T9"}}
	r.chat.mu.Unlock()
	p := providers["googlechat"]
	full, err := r.m.connection(r.ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := p.Post(r.ctx, r.m, full, "AAAAops", "", Message{Title: "Down", Lines: []string{"<users/all> <b>x</b>"}, Color: 0xe5484d})
	if err != nil || id != "T9.M9~T9" {
		t.Fatal(id, err)
	}
	has(t, r.heard(), "&lt;users/all&gt;", "#e5484d")
	if _, err := p.Post(r.ctx, r.m, full, "AAAAops", id, Message{Code: true, Lines: []string{"a  <users/all>"}}); err != nil {
		t.Fatal(err)
	}
	has(t, r.heard(), "spaces/AAAAops/threads/T9", "```", "<\u200busers/all>")
	if err := p.Edit(r.ctx, r.m, full, "AAAAops", id, Message{Title: "Up"}); err != nil {
		t.Fatal(err)
	}
	if s := r.chat.take(); s[0].path != "/v1/spaces/AAAAops/messages/T9.M9" || s[0].method != "PATCH" {
		t.Fatal(s[0].path)
	}
	in := r.input("googlechat")
	in.Secrets = map[string]string{"serviceAccount": `{"type":"service_account"}`}
	has(t, string(r.web(admin, "", "POST", "/api/chatops/connections", in, 400)), "JSON file")
}
