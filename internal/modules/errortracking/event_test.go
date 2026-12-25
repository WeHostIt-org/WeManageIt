package errortracking

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// pythonEvent is what a server library sends.
const pythonEvent = `{"event_id":"0123456789ABCDEF0123456789abcdef","timestamp":"2026-12-16T11:59:58.123456Z","platform":"python","level":"error","environment":"staging","release":"shop@1.4.0",
"server_name":"web-1","sdk":{"name":"example.python","version":"2.1.0"},"transaction":"/orders/{id}",
"exception":{"values":[
 {"type":"KeyError","value":"'price'","module":"builtins","stacktrace":{"frames":[{"filename":"shop/cart.py","abs_path":"/srv/shop/cart.py","function":"total","module":"shop.cart","lineno":41,"context_line":"    return item['price']","pre_context":["def total(item):"],"post_context":[""],"in_app":true,"vars":{"password":"hunter22","item":{"id":4}}}]}},
 {"type":"OrderError","value":"Order 4711 of ann@example.com failed","mechanism":{"type":"wsgi","handled":false},"stacktrace":{"frames":[
  {"filename":"flask/app.py","function":"dispatch","module":"flask.app","lineno":1200,"in_app":false},
  {"filename":"shop/orders.py","function":"place","module":"shop.orders","lineno":88,"in_app":true}]}}]},
"breadcrumbs":{"values":[{"timestamp":1797422390.5,"type":"http","category":"httplib","data":{"url":"https://pay.example.com/v1?api_key=abc123def","status_code":502}},{"category":"query","message":"SELECT 1"}]},
"request":{"method":"POST","url":"https://www.example.com/orders/4711","query_string":"token=abcdef&page=2","headers":{"Cookie":"sid=1","Authorization":"Bearer abcdefghijklmnopqrst","User-Agent":"Mozilla/5.0 Chrome/140.0.0.0","X-Forwarded-For":"198.51.100.4"},"cookies":{"sid":"1"},"data":{"card":"4111 1111 1111 1111"}},
"user":{"id":"42","email":"ann@example.com","ip_address":"198.51.100.4"},
"tags":[["region","eu"],["peer","198.51.100.9"]],"extra":{"db":"postgres://shop:s3cret@db.example.com/shop","nested":{"api_token":"zzz","ok":1}},
"contexts":{"trace":{"trace_id":"771a43a4192642f0b136d5159a501700","span_id":"9cdb1b9b5e1c1b0a"},"runtime":{"name":"CPython","version":"3.12.1.0"}}}`

func parse(t *testing.T, raw string) *Event {
	t.Helper()
	e, err := parseEvent([]byte(raw), noon)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestParseEvent(t *testing.T) {
	e := parse(t, pythonEvent)
	if e.ID != "0123456789abcdef0123456789abcdef" || e.Environment != "staging" || e.Release != "shop@1.4.0" || e.Library != "example.python 2.1.0" || e.TraceID != "771a43a4192642f0b136d5159a501700" || e.At.Second() != 58 {
		t.Fatalf("%+v", e)
	}
	if len(e.Exceptions) != 2 || *e.Exceptions[1].Handled || e.Exceptions[1].Frames[0].InApp || e.Exceptions[0].Frames[0].Code == "" {
		t.Fatalf("%+v", e.Exceptions)
	}
	if len(e.Crumbs) != 2 || e.Crumbs[0].At == nil || e.Crumbs[0].Data["status_code"] != "502" || e.Tags["region"] != "eu" || e.person != "id:42" {
		t.Fatalf("%+v %v %q", e.Crumbs, e.Tags, e.person)
	}
	if name, culprit := title(e); name != "OrderError: Order 4711 of ann@example.com failed" || culprit != "place in shop.orders" {
		t.Fatal(name, culprit)
	}
	// Other shapes libraries use.
	for _, raw := range []string{
		`{"exception":[{"type":"E","value":"v"}]}`, `{"exception":{"type":"E","value":"v"}}`,
		`{"message":"E","timestamp":1797422390}`, `{"logentry":{"message":"E %s","params":["x"],"formatted":"E x"}}`, `{"message":{"formatted":"E"}}`,
	} {
		if name, _ := title(parse(t, raw)); !strings.HasPrefix(name, "E") {
			t.Errorf("%s: %q", raw, name)
		}
	}
	for _, raw := range []string{`{}`, `[]`, `null`, `{"message":""}`, `x`, `{"exception":5}`} {
		if _, err := parseEvent([]byte(raw), noon); err == nil {
			t.Errorf("%s was taken", raw)
		}
	}
	// A wrong clock does not hide an event, and a huge one is cut.
	var frames []string
	for i := range 500 {
		frames = append(frames, fmt.Sprintf(`{"function":"f%d","lineno":%d}`, i, i))
	}
	big := parse(t, `{"timestamp":"2036-01-01T00:00:00Z","exception":{"values":[{"type":"E","value":"`+strings.Repeat("é", 9000)+`","stacktrace":{"frames":[`+strings.Join(frames, ",")+`]}}]}}`)
	if !big.At.Equal(noon) || len(big.Exceptions[0].Frames) != maxFrames || big.Exceptions[0].Frames[maxFrames-1].Function != "f499" || len([]rune(big.Exceptions[0].Value)) > maxText+1 {
		t.Fatal(big.At, len(big.Exceptions[0].Frames))
	}
	if got := clip("a\u202Eb\x00c", 10); got != "abc" {
		t.Errorf("hidden characters stay: %q", got)
	}
}

func TestScrub(t *testing.T) {
	e := parse(t, pythonEvent)
	e.Message = `Login failed: password=hunter22 and {"client_secret": "very-secret"} from 198.51.100.4 or 2001:db8::7, key AKIAIOSFODNN7EXAMPLE`
	newScrubber(Privacy{}).event(e)
	b, _ := json.Marshal(e)
	kept := string(b)
	for _, secret := range []string{"hunter22", "ann@", "198.51.100", "2001:db8", "abc123def", "abcdef&", "abcdefghijklmnop", "sid", "4111", "s3cret", "zzz", "very-secret", "AKIAIOSF"} {
		if strings.Contains(kept, secret) {
			t.Errorf("%q was kept: %s", secret, kept)
		}
	}
	for _, want := range []string{"Chrome/140.0.0.0", "3.12.1.0", "page=2", "db.example.com", `"id":"42"`, "eu", "CPython"} {
		if !strings.Contains(kept, want) {
			t.Errorf("%q is gone: %s", want, kept)
		}
	}
	// Scrubbing twice changes nothing more.
	newScrubber(Privacy{}).event(e)
	if again, _ := json.Marshal(e); string(again) != kept {
		t.Errorf("a second time:\n%s\n%s", kept, again)
	}
	// What a project chooses to keep, and what more it removes.
	e = parse(t, pythonEvent)
	newScrubber(Privacy{KeepEmails: true, KeepAddresses: true, KeepVariables: true, Names: []string{"region"}, Patterns: []string{`Order \d+`}}).event(e)
	b, _ = json.Marshal(e)
	kept = string(b)
	if !strings.Contains(kept, "ann@example.com") || !strings.Contains(kept, "198.51.100.4") || !strings.Contains(kept, `"item.id":"4"`) || strings.Contains(kept, "hunter22") || strings.Contains(kept, `"eu"`) || strings.Contains(kept, "Order 4711") {
		t.Error(kept)
	}
	// Texts that are no secrets stay.
	for _, s := range []string{"Cannot read properties of undefined (reading 'token')", "shop 1.2.3", "order 1234567890123", "a::b::c"} {
		if got := newScrubber(Privacy{}).text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

func TestGrouping(t *testing.T) {
	js := func(file, function, value string, line int) *Event {
		return parse(t, fmt.Sprintf(`{"platform":"javascript","exception":{"values":[{"type":"TypeError","value":%q,"stacktrace":{"frames":[{"filename":%q,"function":%q,"lineno":%d,"colno":3}]}}]}}`, value, file, function, line))
	}
	same := func(name string, want bool, a, b *Event, rules ...Rule) {
		t.Helper()
		if got := string(groupHash(a, rules)) == string(groupHash(b, rules)); got != want {
			t.Errorf("%s: same is %v", name, got)
		}
	}
	a := js("https://www.example.com/assets/main.3f2a1c.js?v=1", "load", "x is undefined", 10)
	same("another build, line and message", true, a, js("https://cdn.example.com/assets/main.99bb0d.js", "load", "y is undefined", 99))
	same("another function", false, a, js("https://www.example.com/assets/main.3f2a1c.js", "save", "x is undefined", 10))
	same("another file", false, a, js("https://www.example.com/assets/cart.3f2a1c.js", "load", "x is undefined", 10))
	text := func(s string) *Event { return parse(t, fmt.Sprintf(`{"message":%q}`, s)) }
	same("numbers and IDs", true, text("User 12 not found (6ba7b810-9dad-11d1-80b4-00c04fd430c8)"), text("User 9 not found (6ba7b811-9dad-11d1-80b4-00c04fd430c9)"))
	same("other words", false, text("User 12 not found"), text("Order 12 not found"))
	fp := func(s string) *Event {
		e := js("a.js", s, s, 1)
		e.fingerprint = []string{"mine", "{{ default }}"}
		return e
	}
	same("own fingerprint with the default", false, fp("a"), fp("b"))
	same("a rule", true, js("a.js", "f", "Network down", 1), js("b.js", "g", "network lost", 2), Rule{"message", "network*", "network"})
	same("a rule by type", true, js("a.js", "f", "1", 1), js("b.js", "g", "2", 2), Rule{"type", "TypeError", "types {{ type }}"})
	for _, c := range []struct {
		pattern, text string
		want          bool
	}{{"a*c", "abc", true}, {"a*c", "abcd", false}, {"*b*", "abc", true}, {"ab", "abc", false}, {"a*b*a", "aba", true}, {"a*a", "a", false}, {"*", "", true}} {
		if matches(c.pattern, c.text) != c.want {
			t.Errorf("%s on %s", c.pattern, c.text)
		}
	}
}

func envelope(raw string) (string, [][]byte, error) {
	return readEnvelope(bufio.NewReaderSize(strings.NewReader(raw), maxHeader))
}

func TestEnvelope(t *testing.T) {
	big := strings.Repeat("x", 3<<20)
	id, events, err := envelope("{\"event_id\":\"a\"}\n{\"type\":\"attachment\",\"length\":" + strconv.Itoa(len(big)) + "}\n" + big + "\n{\"type\":\"event\",\"length\":7}\n{\"a\":\n1\n{\"type\":\"session\"}\n" + big + "\n{\"type\":\"attachment\",\"length\":0}\n\n{\"type\":\"event\"}\n{\"b\":2}")
	if err != nil || id != "a" || len(events) != 2 || string(events[0]) != "{\"a\":\n1" || string(events[1]) != `{"b":2}` {
		t.Fatalf("%v %q %q", err, id, events)
	}
	half := `{"type":"event"}` + "\n" + strings.Repeat("x", maxEvent/2+1) + "\n"
	for raw, want := range map[string]error{
		"": nil, "x\n": nil, "{}\n{\"type\":\"event\",\"length\":99}\n{}": nil, "{}\n{\"type\":\"x\",\"length\":99}\n{}": nil, "{}\n{\"type\":\"event\",\"length\":-1}\n{}": nil, "{}\nx\n": nil, "{}\n{}\n{}": nil,
		"{\"a\":\"" + big + "\"}\n": errSize, "{}\n{\"type\":\"event\",\"length\":1048577}\n": errEventSize, "{}\n{\"type\":\"event\"}\n" + big: errEventSize, "{}\n" + half + half: errEventSize,
	} {
		if _, _, err := envelope(raw); err == nil || (want != nil && err != want) {
			t.Errorf("%.40q: %v", raw, err)
		}
	}
}

func TestManyValues(t *testing.T) {
	now := time.Now()
	if _, err := parseEvent([]byte(`{"extra":[`+strings.Repeat("{},", maxValues/2)+`1]}`), now); err != errValues {
		t.Error(err)
	}
	if _, err := parseEvent([]byte(`{"message":"\"`+strings.Repeat("{[,", maxValues)+`"}`), now); err != nil {
		t.Error(err)
	}
}

// appMap maps line 1, column 1 of /assets/app.js to line 2, column 3 of
// src/cart.ts, where the name is total.
const appMap = `{"version":3,"file":"app.js","sources":["webpack://shop/./src/cart.ts"],"sourcesContent":["export function total(item) {\n  return item.price\n}\n"],"names":["total"],"mappings":"AACEA"}`

func TestSourceMap(t *testing.T) {
	c, err := parseMap([]byte(appMap))
	if err != nil {
		t.Fatal(err)
	}
	f := Frame{Function: "t", File: "https://www.example.com/assets/app.js", Line: 1, Column: 1}
	if !lookup(c, &f) || f.File != "shop/src/cart.ts" || f.Line != 2 || f.Function != "total" || f.Code != "  return item.price" || len(f.Before) != 1 || !f.InApp {
		t.Fatalf("%+v", f)
	}
	if fileName("https://www.example.com/assets/app.js?v=2") != "/assets/app.js" || fileName("~/assets/app.js") != "/assets/app.js" {
		t.Error("names")
	}
	// A map that points outside its own lists is no crash.
	for _, raw := range []string{`{"version":3,"sources":[],"names":[],"mappings":"AACEA"}`, `{"version":3,"sections":[{"offset":{"line":0,"column":0}}]}`, `{"version":2}`, `{"version":3,"mappings":"!!"}`, `[]`} {
		if c, err := parseMap([]byte(raw)); err == nil {
			lookup(c, &Frame{Line: 1, Column: 1})
		}
	}
	if id, err := readMap([]byte(strings.Replace(appMap, `"version":3`, `"version":3,"debug_id":"395835F4-03e0-4436-80d3-136f0749a893"`, 1))); err != nil || id != "395835f403e0443680d3136f0749a893" {
		t.Error(id, err)
	}
}
