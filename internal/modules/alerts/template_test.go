package alerts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// redirectTransport sends every request to one test server, keeping its
// path and query, so presets can keep their providers' real addresses.
type redirectTransport struct{ target *url.URL }

func (t redirectTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-Original-Host", r.URL.Host)
	r.URL.Scheme, r.URL.Host, r.Host = t.target.Scheme, t.target.Host, ""
	return http.DefaultTransport.RoundTrip(r)
}

type captured struct {
	method, host, path, rawQuery, contentType string
	header                                    http.Header
	body                                      []byte
}

// recorder is a stand-in provider that records requests and answers with
// a fixed status and body.
type recorder struct {
	mu     sync.Mutex
	got    []captured
	status int
	answer func(r *http.Request) []byte
	srv    *httptest.Server
}

func newRecorder(t *testing.T) *recorder {
	rec := &recorder{status: 200}
	rec.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.got = append(rec.got, captured{r.Method, r.Header.Get("X-Original-Host"), r.URL.Path, r.URL.RawQuery, r.Header.Get("Content-Type"), r.Header.Clone(), b})
		status, answer := rec.status, rec.answer
		rec.mu.Unlock()
		w.WriteHeader(status)
		if answer != nil {
			w.Write(answer(r))
		}
	}))
	t.Cleanup(rec.srv.Close)
	return rec
}

func (rec *recorder) module() *Module {
	target, _ := url.Parse(rec.srv.URL)
	at := time.Date(2026, 10, 18, 9, 30, 0, 0, time.UTC)
	return &Module{Now: func() time.Time { return at }, Client: &http.Client{Timeout: 5 * time.Second, Transport: redirectTransport{target},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (rec *recorder) last() captured {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return rec.got[len(rec.got)-1]
}

func sampleNotifications() map[string]Notification {
	at := time.Date(2026, 10, 18, 9, 0, 0, 0, time.UTC)
	resolved := at.Add(30 * time.Minute)
	open := Alert{ID: 42, Type: UptimeMonitor, Level: "critical", Environment: "production", ResourceKind: "monitor", ResourceID: "m1",
		ResourceName: "shop.example.org", Title: "Monitor down: shop", Message: `Connection refused "quoted" & <tagged>`,
		Details: map[string]string{"URL": "https://shop.example.org", "Status": "down"}, StartedAt: at}
	closed := open
	closed.ResolvedAt = &resolved
	return map[string]Notification{
		"open":    {Event: "open", Alert: open},
		"resolve": {Event: "resolve", Alert: closed},
		"test":    {Event: "test", Alert: Alert{Type: Test, Level: "info", Title: "Test notification from WeManageIt", Message: "Alerter is set up", StartedAt: at}},
	}
}

// sampleFields fills every setting of a kind with a plausible value.
func sampleFields(fields []KindField, patterns map[string]string) map[string]string {
	f := map[string]string{}
	for _, x := range fields {
		v := x.Default
		switch {
		case patterns[x.Key] != "":
			v = "1,2"
		case v != "":
		case len(x.Options) > 0:
			v = x.Options[0]
		case x.Type == "url":
			v = "https://provider.example.org/base"
			if x.Placeholder != "" && checkURL(x.Placeholder, "", true) == nil {
				v = x.Placeholder
			}
		case x.Type == "secret" && strings.HasSuffix(strings.ToLower(x.Key), "url"):
			v = "https://hooks.example.org/s-" + strings.ToLower(x.Key)
		case x.Type == "number":
			v = "7"
		case x.Type == "bool":
			v = "true"
		case x.Placeholder != "" && !strings.Contains(x.Placeholder, "…"):
			v = x.Placeholder
		default:
			v = "s-" + strings.ToLower(x.Key) + "-1"
		}
		f[x.Key] = v
	}
	return f
}

// successBody is an answer a preset's success rule accepts.
func successBody(s *presetSuccess) []byte {
	if s == nil {
		return []byte(`{"ok":true}`)
	}
	if s.Contains != "" {
		return []byte(s.Contains + " 12345")
	}
	if s.Field == "" {
		return []byte(`{"ok":true}`)
	}
	var v any = "accepted"
	if len(s.Equals) > 0 {
		v = s.Equals[0]
	}
	parts := strings.Split(s.Field, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		if _, err := strconv.Atoi(parts[i]); err == nil {
			v = []any{v}
		} else {
			v = map[string]any{parts[i]: v}
		}
	}
	b, _ := json.Marshal(v)
	return b
}

func TestTemplatePresets(t *testing.T) {
	presets, err := loadPresets()
	if err != nil {
		t.Fatal(err)
	}
	if len(presets) < 55 {
		t.Fatalf("only %d presets", len(presets))
	}
	for _, p := range presets {
		t.Run(p.spec.Name, func(t *testing.T) {
			k := kindOf(p.spec.Name)
			if k == nil || !k.Preset {
				t.Fatal("not registered as a preset")
			}
			f := sampleFields(k.Fields, p.spec.Patterns)
			if err := validateFields(k, f); err != nil {
				t.Fatalf("sample settings refused: %v", err)
			}
			rec := newRecorder(t)
			rec.answer = func(*http.Request) []byte { return successBody(p.spec.Success) }
			m := rec.module()
			for _, event := range []string{"open", "resolve", "test"} {
				n := sampleNotifications()[event]
				if err := k.Send(context.Background(), m, f, n); err != nil {
					t.Fatalf("%s: %v", event, err)
				}
				got := rec.last()
				if got.method != p.spec.Method {
					t.Fatalf("%s: method %s", event, got.method)
				}
				if got.header.Get("User-Agent") != "WeManageIt" {
					t.Fatalf("%s: user agent %q", event, got.header.Get("User-Agent"))
				}
				haystack := got.host + got.path + "?" + got.rawQuery + "\n" + string(got.body)
				if q, err := url.QueryUnescape(got.rawQuery); err == nil {
					haystack += "\n" + q
				}
				for name, values := range got.header {
					haystack += "\n" + name + ": " + strings.Join(values, ",")
					if user, pass, ok := (&http.Request{Header: http.Header{"Authorization": values}}).BasicAuth(); ok && name == "Authorization" {
						haystack += "\n" + user + ":" + pass
					}
				}
				switch mt, params, _ := mime.ParseMediaType(got.contentType); {
				case got.method == "GET":
					if len(got.body) != 0 {
						t.Fatalf("%s: GET with a body", event)
					}
				case mt == "application/json":
					if !json.Valid(got.body) {
						t.Fatalf("%s: invalid JSON %s", event, got.body)
					}
				case mt == "application/x-www-form-urlencoded":
					form, err := url.ParseQuery(string(got.body))
					if err != nil || len(form) == 0 {
						t.Fatalf("%s: bad form %q", event, got.body)
					}
					for _, vs := range form {
						haystack += "\n" + strings.Join(vs, ",")
					}
				case mt == "multipart/form-data":
					r := multipart.NewReader(strings.NewReader(string(got.body)), params["boundary"])
					form, err := r.ReadForm(1 << 20)
					if err != nil || len(form.Value) == 0 {
						t.Fatalf("%s: bad multipart body: %v", event, err)
					}
					for _, vs := range form.Value {
						haystack += "\n" + strings.Join(vs, ",")
					}
				default:
					t.Fatalf("%s: content type %q", event, got.contentType)
				}
				// Every setting the provider needs reaches it somewhere.
				for _, x := range k.Fields {
					v := f[x.Key]
					if x.Type == "bool" || x.Type == "select" || v == "" || slices.Contains([]string{"includeMessage"}, x.Key) {
						continue
					}
					if !strings.Contains(haystack, v) && !strings.Contains(haystack, base64.StdEncoding.EncodeToString([]byte(v))) &&
						!strings.Contains(haystack, strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://"), "/")) {
						if x.Key == "sender" && strings.Contains(haystack, v[:min(len(v), 11)]) {
							continue
						}
						t.Fatalf("%s: setting %s (%q) is not sent:\n%s", event, x.Key, v, haystack)
					}
				}
				if strings.Contains(haystack, "<no value>") {
					t.Fatalf("%s: a template printed <no value>:\n%s", event, haystack)
				}
			}
			// Failures: an HTTP error, and an answer the success rule refuses.
			rec.mu.Lock()
			rec.status = 500
			rec.mu.Unlock()
			if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
				t.Fatalf("an HTTP 500 was not an error: %v", err)
			}
			if s := p.spec.Success; s != nil && (s.Field != "" || s.Contains != "" || s.NotContains != "") {
				rec.mu.Lock()
				rec.status = 200
				rec.answer = func(*http.Request) []byte {
					if s.NotContains != "" {
						return []byte(s.NotContains + " bad credentials")
					}
					return []byte(`{"unexpected":1}`)
				}
				rec.mu.Unlock()
				if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err == nil || !strings.Contains(err.Error(), "refused") {
					t.Fatalf("a refusal was not an error: %v", err)
				}
			}
			if s := p.spec.Success; s != nil && s.Redirect {
				rec.mu.Lock()
				rec.status, rec.answer = 302, nil
				rec.mu.Unlock()
				if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err != nil {
					t.Fatalf("a redirect was refused: %v", err)
				}
			}
			// Required settings are required.
			for _, x := range k.Fields {
				if x.Required && x.Default == "" {
					g := sampleFields(k.Fields, p.spec.Patterns)
					delete(g, x.Key)
					if err := validateFields(k, g); err == nil {
						t.Fatalf("missing %s was accepted", x.Key)
					}
				}
			}
		})
	}
}

func TestPresetDetails(t *testing.T) {
	rec := newRecorder(t)
	m := rec.module()
	presets, _ := loadPresets()
	send := func(kind string, f map[string]string, event string) captured {
		t.Helper()
		for _, p := range presets {
			if p.spec.Name == kind {
				rec.answer = func(*http.Request) []byte { return successBody(p.spec.Success) }
			}
		}
		k := kindOf(kind)
		if err := validateFields(k, f); err != nil {
			t.Fatal(kind, err)
		}
		if err := k.Send(context.Background(), m, f, sampleNotifications()[event]); err != nil {
			t.Fatal(kind, err)
		}
		return rec.last()
	}
	// PagerTree opens and resolves the same incident.
	open := send("pagertree", map[string]string{"integrationUrl": "https://api.pagertree.com/integration/int_x"}, "open")
	resolve := send("pagertree", map[string]string{"integrationUrl": "https://api.pagertree.com/integration/int_x"}, "resolve")
	var a, b map[string]any
	json.Unmarshal(open.body, &a)
	json.Unmarshal(resolve.body, &b)
	if a["event_type"] != "create" || b["event_type"] != "resolve" || a["id"] != "wmi-42" || b["id"] != "wmi-42" || a["urgency"] != "critical" {
		t.Fatalf("pagertree: %v %v", a, b)
	}
	if !strings.Contains(a["title"].(string), "Monitor down: shop") {
		t.Fatalf("pagertree title %v", a["title"])
	}
	// Heii On-Call resolves through its own endpoint.
	if got := send("heii-oncall", map[string]string{"apiKey": "k", "triggerId": "t 1"}, "resolve"); got.path != "/triggers/t%201/resolve" && got.path != "/triggers/t 1/resolve" {
		t.Fatalf("heii path %q", got.path)
	}
	// CallMeBot picks its service's endpoint and parameters.
	got := send("callmebot", map[string]string{"service": "telegram", "recipient": "@me"}, "open")
	q, _ := url.ParseQuery(got.rawQuery)
	if got.host != "api.callmebot.com" || got.path != "/text.php" || q.Get("user") != "@me" || q.Has("phone") || q.Has("apikey") {
		t.Fatalf("callmebot telegram %s %s %v", got.host, got.path, q)
	}
	got = send("callmebot", map[string]string{"service": "signal", "recipient": "+3460", "apiKey": "k1"}, "open")
	q, _ = url.ParseQuery(got.rawQuery)
	if got.host != "signal.callmebot.com" || q.Get("phone") != "+3460" || q.Get("apikey") != "k1" || !strings.Contains(q.Get("text"), "Monitor down") {
		t.Fatalf("callmebot signal %s %v", got.host, q)
	}
	// ServerChan³ keys go to their own host.
	if got = send("serverchan", map[string]string{"sendKey": "sctp123tABC"}, "open"); got.host != "123.push.ft07.com" || got.path != "/send/sctp123tABC.send" {
		t.Fatalf("serverchan %s %s", got.host, got.path)
	}
	if got = send("serverchan", map[string]string{"sendKey": "SCT1"}, "open"); got.host != "sctapi.ftqq.com" {
		t.Fatalf("serverchan turbo %s", got.host)
	}
	// Flashduty accepts a key or a full URL; resolves are Ok.
	got = send("flashduty", map[string]string{"integrationKey": "abc"}, "resolve")
	json.Unmarshal(got.body, &a)
	if got.host != "api.flashcat.cloud" || !strings.Contains(got.rawQuery, "integration_key=abc") || a["event_status"] != "Ok" || a["alert_key"] != "wmi-42" {
		t.Fatalf("flashduty %s %s %v", got.host, got.rawQuery, a)
	}
	// Basic auth and form bodies.
	got = send("46elks", map[string]string{"username": "u1", "password": "p1", "from": "WMI", "to": "+46700"}, "open")
	if user, pass, _ := (&http.Request{Header: got.header}).BasicAuth(); user != "u1" || pass != "p1" {
		t.Fatalf("46elks auth %q %q", user, pass)
	}
	form, _ := url.ParseQuery(string(got.body))
	if form.Get("to") != "+46700" || !strings.HasPrefix(form.Get("message"), "🔴 CRITICAL: Monitor down") {
		t.Fatalf("46elks form %v", form)
	}
	// ASCII-only SMS gateways lose the emoji, JSON text keeps quotes intact.
	got = send("octopush", map[string]string{"apiLogin": "a@b.c", "apiKey": "k", "phoneNumber": "+336", "smsType": "sms_premium", "sender": "WMI"}, "open")
	json.Unmarshal(got.body, &a)
	if text := a["text"].(string); strings.ContainsFunc(text, func(r rune) bool { return r > 127 }) || !strings.Contains(text, `"quoted" & <tagged>`) {
		t.Fatalf("octopush text %q", text)
	}
	// Lists become JSON arrays.
	got = send("wxpusher", map[string]string{"spt": "SPT_a, SPT_b,"}, "open")
	json.Unmarshal(got.body, &a)
	if list, _ := a["sptList"].([]any); len(list) != 2 || list[1] != "SPT_b" {
		t.Fatalf("wxpusher %v", a["sptList"])
	}
	// Empty optional headers are left out.
	got = send("halopsa", map[string]string{"webhookUrl": "https://halo.example.org/hook"}, "open")
	if got.header.Get("Authorization") != "" {
		t.Fatal("halopsa sent an empty Authorization header")
	}
	// Patterns guard values inserted as JSON.
	if err := validateFields(kindOf("smseagle"), map[string]string{"url": "https://eagle.example.org", "token": "t", "contacts": `1], "x": [2`}); err == nil {
		t.Fatal("smseagle accepted a malformed contact list")
	}
	// Amoot SMS sends Tehran time.
	got = send("amootsms", map[string]string{"apiToken": "t", "mobiles": "0912"}, "open")
	form, _ = url.ParseQuery(string(got.body))
	if form.Get("SendDateTime") != "2026-10-18 13:00:00" || got.header.Get("Authorization") != "t" {
		t.Fatalf("amoot %v %q", form, got.header.Get("Authorization"))
	}
}

func TestAliyunSMS(t *testing.T) {
	rec := newRecorder(t)
	m := rec.module()
	old := aliyunSMSAPI
	aliyunSMSAPI = "https://dysmsapi.aliyuncs.com/"
	t.Cleanup(func() { aliyunSMSAPI = old })
	k := kindOf("aliyun-sms")
	f := map[string]string{"accessKeyId": "LTAI1", "accessKeySecret": "secret1", "phoneNumbers": "13800000000", "signName": "WMI", "templateCode": "SMS_1", "includeMessage": "true"}
	if err := validateFields(k, f); err != nil {
		t.Fatal(err)
	}
	if err := validateFields(k, map[string]string{"accessKeyId": "a", "accessKeySecret": "b", "phoneNumbers": "1 2", "signName": "s", "templateCode": "c"}); err == nil {
		t.Fatal("spaces between numbers accepted")
	}
	rec.answer = func(*http.Request) []byte { return []byte(`{"Code":"OK","Message":"OK","BizId":"1"}`) }
	for _, event := range []string{"open", "resolve", "test"} {
		if err := k.Send(context.Background(), m, f, sampleNotifications()[event]); err != nil {
			t.Fatal(event, err)
		}
		got := rec.last()
		form, err := url.ParseQuery(string(got.body))
		if err != nil || got.method != "POST" || got.host != "dysmsapi.aliyuncs.com" {
			t.Fatal(got.method, got.host, err)
		}
		signature := form.Get("Signature")
		form.Del("Signature")
		if signature == "" || aliyunSign("POST", form, "secret1") != signature {
			t.Fatalf("%s: signature %q does not verify", event, signature)
		}
		var vars map[string]string
		json.Unmarshal([]byte(form.Get("TemplateParam")), &vars)
		want := map[string]string{"open": "DOWN", "resolve": "UP", "test": "TEST"}[event]
		if form.Get("Action") != "SendSms" || form.Get("AccessKeyId") != "LTAI1" || vars["status"] != want || vars["msg"] == "" {
			t.Fatalf("%s: %v %v", event, form, vars)
		}
	}
	// The signature matches Alibaba Cloud's documented escaping.
	if got := aliyunEscape("a b*~'"); got != "a%20b%2A~%27" {
		t.Fatalf("escape %q", got)
	}
	rec.answer = func(*http.Request) []byte {
		return []byte(`{"Code":"isv.BUSINESS_LIMIT_CONTROL","Message":"limit reached"}`)
	}
	if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err == nil || !strings.Contains(err.Error(), "limit reached") {
		t.Fatalf("refusal: %v", err)
	}
}

func TestTeltonika(t *testing.T) {
	rec := newRecorder(t)
	m := rec.module()
	k := kindOf("teltonika")
	f := map[string]string{"url": "https://192.168.1.1/cgi-bin", "username": "admin", "password": "pw", "modem": "1-1", "phoneNumber": "+37060000000"}
	if err := validateFields(k, f); err != nil {
		t.Fatal(err)
	}
	if err := validateFields(k, map[string]string{"url": "https://r", "password": "p", "phoneNumber": "call me"}); err == nil {
		t.Fatal("a bad phone number was accepted")
	}
	login := `{"success":true,"data":{"token":"tok1"}}`
	rec.answer = func(r *http.Request) []byte {
		if r.URL.Path == "/api/login" {
			return []byte(login)
		}
		if r.Header.Get("Authorization") != "Bearer tok1" {
			return []byte(`{"success":false,"errors":[{"error":"unauthorized"}]}`)
		}
		return []byte(`{"success":true,"data":{"sms_used":1}}`)
	}
	if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err != nil {
		t.Fatal(err)
	}
	if len(rec.got) != 2 || rec.got[0].path != "/api/login" || rec.got[1].path != "/api/messages/actions/send" {
		t.Fatalf("requests %+v", rec.got)
	}
	var creds map[string]string
	json.Unmarshal(rec.got[0].body, &creds)
	var sms struct{ Data map[string]string }
	json.Unmarshal(rec.got[1].body, &sms)
	if creds["password"] != "pw" || sms.Data["number"] != "+37060000000" || sms.Data["modem"] != "1-1" || len(sms.Data["message"]) > 159 ||
		strings.ContainsFunc(sms.Data["message"], func(r rune) bool { return r > 127 }) {
		t.Fatalf("login %v sms %v", creds, sms.Data)
	}
	login = `{"success":false,"errors":[{"error":"bad password"}]}`
	if err := k.Send(context.Background(), m, f, sampleNotifications()["open"]); err == nil || !strings.Contains(err.Error(), "login") {
		t.Fatalf("a failed login: %v", err)
	}
}

func TestTemplateKind(t *testing.T) {
	k := kindOf("template")
	valid := func(f map[string]string) error {
		t.Helper()
		return validateFields(k, f)
	}
	for name, c := range map[string]struct {
		f    map[string]string
		want string
	}{
		"ok":          {map[string]string{"url": "https://example.org/hook/{{.Fields.token}}", "token": "t", "body": `{"text": {{json .Text}}}`}, ""},
		"no url":      {map[string]string{"body": "x"}, "needs url"},
		"unparsable":  {map[string]string{"url": "https://example.org", "body": "{{.Title"}, "Body:"},
		"define":      {map[string]string{"url": "https://example.org", "body": `{{define "x"}}a{{end}}`}, "define"},
		"block":       {map[string]string{"url": "https://example.org", "body": `{{block "x" .}}a{{end}}`}, "define"},
		"range int":   {map[string]string{"url": "https://example.org", "body": `{{range 100000000}}x{{end}}`}, "range only"},
		"range deep":  {map[string]string{"url": "https://example.org", "body": `{{range .Details}}{{range $.Fields}}{{range $.Details}}{{end}}{{end}}{{end}}`}, "two deep"},
		"range ok":    {map[string]string{"url": "https://example.org", "contentType": "text/plain", "body": `{{range $k, $v := .Details}}{{$k}}={{$v}} {{end}}`}, ""},
		"bad scheme":  {map[string]string{"url": "ftp://example.org/{{.Event}}"}, "http or https"},
		"empty url":   {map[string]string{"url": "{{.Fields.token}}"}, "http or https"},
		"bad json":    {map[string]string{"url": "https://example.org", "body": `{"text": {{.Text}}}`}, "valid JSON"},
		"bad header":  {map[string]string{"url": "https://example.org", "headers": "Bad Header: x"}, "Name: value"},
		"bad method":  {map[string]string{"url": "https://example.org", "method": "DELETE"}, "Method must be"},
		"huge printf": {map[string]string{"url": "https://example.org", "contentType": "text/plain", "body": `{{printf "%01000000d" 1}}`}, "widths"},
		"call":        {map[string]string{"url": "https://example.org", "contentType": "text/plain", "body": `{{call .Title}}`}, "call"},
		"method on":   {map[string]string{"url": "https://example.org", "contentType": "text/plain", "body": `{{.Title.Len}}`}, "Len"},
	} {
		err := valid(c.f)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}

	rec := newRecorder(t)
	m := rec.module()
	f := map[string]string{"method": "POST", "url": "https://hooks.example.org/x?level={{urlquery .Level}}&k={{.Fields.token}}", "token": "tok",
		"headers": "Authorization: Bearer {{.Fields.token}}\nX-Event: {{.Event}}\nX-Empty: {{if eq .Event `none`}}x{{end}}",
		"body":    `{"title": {{json .Title}}, "short": {{json (truncate 10 .Message)}}, "env": {{json (default "none" .Environment)}}, "details": {{json .Details}}, "key": {{json .Key}}, "resolved": {{json .ResolvedAt}}}`}
	if err := valid(f); err != nil {
		t.Fatal(err)
	}
	if f["contentType"] != "application/json" {
		t.Fatalf("default content type %q", f["contentType"])
	}
	for _, event := range []string{"open", "resolve"} {
		if err := k.Send(context.Background(), m, f, sampleNotifications()[event]); err != nil {
			t.Fatal(err)
		}
		got := rec.last()
		var body map[string]any
		if err := json.Unmarshal(got.body, &body); err != nil {
			t.Fatalf("%s %v", got.body, err)
		}
		if got.method != "POST" || got.rawQuery != "level=critical&k=tok" || got.header.Get("Authorization") != "Bearer tok" ||
			got.header.Get("X-Event") != event || got.header.Values("X-Empty") != nil || got.contentType != "application/json" {
			t.Fatalf("%s: %+v", event, got)
		}
		if body["short"] != "Connect..." || body["env"] != "production" || body["key"] != "wmi-42" || body["details"].(map[string]any)["Status"] != "down" ||
			(event == "resolve") != (body["resolved"] != "") {
			t.Fatalf("%s: %v", event, body)
		}
	}
	// GET sends no body.
	g := map[string]string{"method": "GET", "url": "https://hooks.example.org/?t={{urlquery .Title}}", "body": "ignored"}
	if err := valid(g); err != nil {
		t.Fatal(err)
	}
	if err := k.Send(context.Background(), m, g, sampleNotifications()["open"]); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(); got.method != "GET" || len(got.body) != 0 || !strings.HasPrefix(got.rawQuery, "t=%F0%9F%94%B4+CRITICAL") {
		t.Fatalf("GET %+v", got)
	}
	// Data cannot add headers.
	h := map[string]string{"url": "https://hooks.example.org/", "headers": "X-Title: {{.Message}}"}
	n := sampleNotifications()["open"]
	n.Alert.Message = "a\r\nX-Injected: 1"
	if err := k.Send(context.Background(), m, h, n); err == nil || !strings.Contains(err.Error(), "one line") {
		t.Fatalf("header injection: %v", err)
	}
	// Errors never show the address, which can carry a token.
	rec.status = 403
	rec.answer = func(*http.Request) []byte { return []byte("forbidden") }
	err := k.Send(context.Background(), m, f, sampleNotifications()["open"])
	if err == nil || !strings.Contains(err.Error(), "HTTP 403 forbidden") || strings.Contains(err.Error(), "tok") {
		t.Fatalf("failure %v", err)
	}
}

func TestTemplateLimits(t *testing.T) {
	data := newTmplData(time.Now(), map[string]string{"big": strings.Repeat("x", 40<<10)}, sampleNotifications()["open"])
	tpl, err := tmplCompile("Body", "{{.Fields.big}}{{.Fields.big}}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tmplRun(tpl, data); err == nil || !strings.Contains(err.Error(), "64 KiB") {
		t.Fatalf("output limit: %v", err)
	}
	for src, want := range map[string]string{
		`{{truncate 5 "abcdefgh"}}`:                              "ab...",
		`{{truncate 3 "héllo"}}`:                                 "hé…",
		`{{"" | default "x"}}|{{"y" | default "x"}}`:             "x|y",
		`{{json "a\"b<"}}`:                                       `"a\"b<"`,
		`{{urlquery "a b&c"}}|{{pathescape "a b/c"}}`:            "a+b%26c|a%20b%2Fc",
		`{{upper "ab"}}{{lower "CD"}}`:                           "ABcd",
		`{{json (split "," " a, ,b ")}}`:                         `["a","b"]`,
		`{{submatch "^x(\\d+)" "x12y"}}`:                         "12",
		`{{formatTime "15:04" "+03:30" "2026-01-01T10:00:00Z"}}`: "13:30",
		`{{unix "1970-01-01T00:01:00Z"}}`:                        "60",
		`{{"a/b//" | trimSuffix "/"}}`:                           "a/b",
		`{{basic "u" "p"}}`:                                      "Basic dTpw",
		`{{ascii "✅ ok"}}`:                                       " ok",
		`{{.Fields.missing}}|{{.Details.missing}}`:               "|",
	} {
		tpl, err := tmplCompile("T", src)
		if err != nil {
			t.Fatal(src, err)
		}
		if got, err := tmplRun(tpl, data); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %q", src, got, err, want)
		}
	}
}

// TestKindRegistry checks every registered kind, including other files',
// is described well enough for the form and keeps its secrets.
func TestKindRegistry(t *testing.T) {
	groups := []string{"chat", "incident", "push", "sms", "email", "automation", "other"}
	types := []string{"text", "url", "secret", "textarea", "select", "number", "bool", "chat-channel"}
	kindsMu.RLock()
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	kindsMu.RUnlock()
	slices.Sort(names)
	for _, name := range names {
		k := kindOf(name)
		if k.Name != name || strings.TrimSpace(k.Label) == "" || !slices.Contains(groups, k.Group) || k.Send == nil || k.Builtin {
			t.Errorf("%s: name %q label %q group %q", name, k.Name, k.Label, k.Group)
		}
		// ChatOps is set up in Core, not on a provider's page.
		if err := checkURL(k.Docs, "docs", true); err != nil && name != "chatops" {
			t.Errorf("%s: docs %q", name, k.Docs)
		}
		seen := map[string]bool{}
		f := map[string]string{}
		for _, x := range k.Fields {
			if !fieldKey.MatchString(x.Key) || seen[x.Key] || strings.TrimSpace(x.Label) == "" || !slices.Contains(types, x.Type) {
				t.Errorf("%s: field %+v", name, x)
			}
			if x.Type == "select" && (len(x.Options) == 0 || x.Default != "" && !slices.Contains(x.Options, x.Default)) {
				t.Errorf("%s: select %s options %v default %q", name, x.Key, x.Options, x.Default)
			}
			seen[x.Key] = true
			f[x.Key] = "value-of-" + x.Key
		}
		a := redact(Alerter{Kind: name, Destination: Destination{Fields: f}})
		for _, x := range k.Fields {
			secret := x.Type == "secret"
			if secret && (a.Destination.Fields[x.Key] != "" || !slices.Contains(a.Configured, "fields."+x.Key)) {
				t.Errorf("%s: secret %s came back from the list API", name, x.Key)
			}
			if !secret && a.Destination.Fields[x.Key] != "value-of-"+x.Key {
				t.Errorf("%s: setting %s was lost", name, x.Key)
			}
		}
		b, _ := json.Marshal(a)
		for _, x := range k.Fields {
			if x.Type == "secret" && strings.Contains(string(b), "value-of-"+x.Key) {
				t.Errorf("%s: secret %s is in the JSON", name, x.Key)
			}
		}
	}
}
