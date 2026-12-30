package dashboards

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func widget(id, kind, config string) Widget {
	w := Widget{ID: id, Type: kind}
	if config != "" {
		w.Config = json.RawMessage(config)
	}
	return w
}

func TestWidgetSettings(t *testing.T) {
	ok := []Widget{
		widget("a", "attention", `{"limit":5,"level":"critical"}`),
		widget("b", "alerts", `{"levels":["warning","critical"],"limit":10}`),
		widget("c", "monitors", `{"tag":"0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f","states":["down"],"beats":true}`),
		widget("d", "clock", `{"zones":["Europe/Berlin","America/New_York"],"hour12":false}`),
		widget("e", "bookmarks", `{"folders":[{"name":"Tools","links":[{"title":"Docs","url":"https://example.com/docs"}]}],"newTab":true}`),
		widget("f", "heading", `{"text":"Production","level":3}`),
		widget("g", "group", `{"mode":"tabs","children":[{"id":"x","type":"clock"},{"id":"y","type":"markdown","config":{"text":"# Hi"}}]}`),
		widget("h", "servers", `{"tags":["prod"],"problems":true}`),
		widget("i", "verdict", ""),
		widget("j", "slos", `{"service":"0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f","states":["low","exhausted"],"limit":5}`),
		widget("k", "readiness", `{"owner":"none","tier":"1","below":true,"limit":5}`),
		widget("l", "errors", `{"project":"0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f","sort":"events","limit":5}`),
	}
	for _, w := range ok {
		if err := checkWidget(&w, false); err != nil {
			t.Errorf("%s: %v", w.Type, err)
		}
	}
	bad := map[string]Widget{
		"unknown type":       widget("a", "nope", ""),
		"unknown setting":    widget("a", "attention", `{"colour":"red"}`),
		"limit too large":    widget("a", "alerts", `{"limit":5000}`),
		"limit not whole":    widget("a", "alerts", `{"limit":2.5}`),
		"unknown level":      widget("a", "alerts", `{"levels":["meh"]}`),
		"bad time zone":      widget("a", "clock", `{"zones":["Mars/Olympus"]}`),
		"script link":        widget("a", "bookmarks", `{"folders":[{"name":"x","links":[{"title":"x","url":"javascript:alert(1)"}]}]}`),
		"credentials":        widget("a", "bookmarks", `{"folders":[{"name":"x","links":[{"title":"x","url":"https://u:p@example.com"}]}]}`),
		"tag not an ID":      widget("a", "monitors", `{"tag":"../x"}`),
		"service not an ID":  widget("a", "slos", `{"service":"x&state=low"}`),
		"unknown SLO state":  widget("a", "slos", `{"states":["fine"]}`),
		"team not an ID":     widget("a", "readiness", `{"owner":"x&tier=1"}`),
		"project not an ID":  widget("a", "errors", `{"project":"x&status=all"}`),
		"unknown order":      widget("a", "errors", `{"sort":"users"}`),
		"unknown tier":       widget("a", "readiness", `{"tier":"9"}`),
		"group in a group":   widget("a", "group", `{"children":[{"id":"x","type":"group"}]}`),
		"group child is bad": widget("a", "group", `{"children":[{"id":"x","type":"alerts","config":{"limit":0}}]}`),
		"settings not obj":   widget("a", "clock", `[1]`),
		"bad id":             widget("a b", "clock", ""),
	}
	for name, w := range bad {
		if err := checkWidget(&w, false); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	long := widget("a", "clock", "")
	long.Title = strings.Repeat("x", 81)
	if checkWidget(&long, false) == nil {
		t.Error("an 81-character title was accepted")
	}
}

func TestLayouts(t *testing.T) {
	ws := []Widget{widget("a", "clock", ""), widget("b", "alerts", "")}
	good := Layouts{"lg": {{ID: "a", X: 0, Y: 0, W: 3, H: 4}, {ID: "b", X: 3, Y: 0, W: 9, H: 8}}, "xs": {{ID: "b", X: 0, Y: 0, W: 1, H: 8}}}
	if err := good.check(ws, 12); err != nil {
		t.Fatal(err)
	}
	cases := map[string]Layouts{
		"missing lg":        {"md": {{ID: "a", W: 2, H: 2}}},
		"lg misses one":     {"lg": {{ID: "a", W: 3, H: 4}}},
		"past the edge":     {"lg": {{ID: "a", X: 10, W: 3, H: 4}, {ID: "b", W: 6, H: 8}}},
		"too small":         {"lg": {{ID: "a", W: 1, H: 4}, {ID: "b", W: 6, H: 8}}},
		"unknown widget":    {"lg": {{ID: "a", W: 3, H: 4}, {ID: "b", W: 6, H: 8}, {ID: "z", W: 3, H: 4}}},
		"twice":             {"lg": {{ID: "a", W: 3, H: 4}, {ID: "a", W: 3, H: 4}, {ID: "b", W: 6, H: 8}}},
		"unknown width":     {"lg": {{ID: "a", W: 3, H: 4}, {ID: "b", W: 6, H: 8}}, "huge": {}},
		"negative position": {"lg": {{ID: "a", X: -1, W: 3, H: 4}, {ID: "b", W: 6, H: 8}}},
	}
	for name, l := range cases {
		if l.check(ws, 12) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	// One column is enough on a phone, whatever the widget's minimum.
	if err := (Layouts{"lg": good["lg"], "xs": {{ID: "a", W: 1, H: 4}}}).check(ws, 12); err != nil {
		t.Fatal(err)
	}
}

func TestValidateDashboard(t *testing.T) {
	in := Input{Name: "  Ops  ", Widgets: []Widget{widget("a", "clock", "")}, Layouts: Layouts{"lg": {{ID: "a", W: 3, H: 4}}}}
	if err := validate(&in); err != nil {
		t.Fatal(err)
	}
	if in.Name != "Ops" || string(in.Look) != "{}" || in.Compact == nil || !*in.Compact {
		t.Fatalf("not normalized: %+v", in)
	}
	dup := Input{Name: "x", Widgets: []Widget{widget("a", "clock", ""), widget("a", "clock", "")}}
	if validate(&dup) == nil {
		t.Fatal("duplicate widget IDs were accepted")
	}
	if validate(&Input{Name: ""}) == nil {
		t.Fatal("an empty name was accepted")
	}
	if validate(&Input{Name: "x", Look: json.RawMessage(`"dark"`)}) == nil {
		t.Fatal("a look that is not an object was accepted")
	}
	many := Input{Name: "x"}
	for i := range maxWidgets + 1 {
		many.Widgets = append(many.Widgets, widget("w"+strconv.Itoa(i), "clock", ""))
	}
	if validate(&many) == nil {
		t.Fatal("too many widgets were accepted")
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{"Ops home": "ops-home", "  ": "dashboard", "Prod / EU-West!": "prod-eu-west", "Ünïcode": "n-code"} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if len(slugify(strings.Repeat("abc ", 40))) > 48 {
		t.Error("slug longer than 48 characters")
	}
}

func TestCollectSharesReads(t *testing.T) {
	ws := []Widget{
		widget("a", "estate-summary", ""),
		widget("b", "attention", ""),
		widget("c", "verdict", ""),
		widget("d", "alerts", `{"limit":10}`),
		widget("e", "group", `{"children":[{"id":"x","type":"alerts","config":{"limit":10}},{"id":"y","type":"monitors","config":{"tag":"0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f"}}]}`),
		widget("f", "clock", ""),
		widget("g", "errors", `{"project":"0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f","sort":"first"}`),
	}
	keys, by := collect(ws)
	want := []string{"/api/alerts?state=open&limit=10", "/api/attention", "/api/errors/issues?limit=10&project=0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f&sort=first", "/api/summary", "/api/uptime/monitors?recent=1&tag=0b9f2a64-5d1c-4c1e-9f55-0f3b1c2d3e4f", "/api/uptime/overview"}
	if strings.Join(keys, " ") != strings.Join(want, " ") {
		t.Fatalf("keys %v", keys)
	}
	if len(by["e"]) != 2 || len(by["f"]) != 0 || len(by["a"]) != 2 {
		t.Fatalf("by widget %v", by)
	}
}

func TestResolveReadsAsTheViewer(t *testing.T) {
	var calls atomic.Int32
	m := &Module{API: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("Cookie") != "session=abc" || r.Header.Get("X-WMI-Request") != "1" || r.Method != "GET" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/summary":
			w.Write([]byte(`{"servers":{"total":2}}`))
		case "/api/attention":
			w.WriteHeader(403)
			w.Write([]byte(`{"error":"You do not have permission"}`))
		case "/api/uptime/overview":
			w.Write([]byte(`not json`))
		default:
			w.WriteHeader(404)
		}
	})}
	r := httptest.NewRequest("GET", "/api/dashboards/x/data", nil)
	r.Header.Set("Cookie", "session=abc")
	d := m.resolve(r, []Widget{widget("a", "estate-summary", ""), widget("b", "verdict", ""), widget("c", "attention", "")})
	if calls.Load() != 3 {
		t.Fatalf("%d reads for 3 distinct keys", calls.Load())
	}
	if s := d.Keys["/api/summary"]; s.Status != 200 || string(s.Data) != `{"servers":{"total":2}}` {
		t.Fatalf("summary %+v", s)
	}
	if a := d.Keys["/api/attention"]; a.Status != 403 || a.Error != "You do not have permission" || a.Data != nil {
		t.Fatalf("attention %+v", a)
	}
	if u := d.Keys["/api/uptime/overview"]; u.Status != 502 {
		t.Fatalf("overview %+v", u)
	}
}

func TestTemplatesAreValid(t *testing.T) {
	all, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) < 5 || all[0].Key != "overview" || all[1].Key != "operator-home" || all[3].Key != "postgres" || all[4].Key != "valkey" {
		t.Fatalf("templates %+v", all)
	}
	for _, tpl := range all {
		in := Input{Name: tpl.Name, Widgets: tpl.Widgets, Layouts: tpl.Layouts}
		if err := validate(&in); err != nil {
			t.Errorf("%s: %v", tpl.Key, err)
		}
		if err := allowedFor("viewer", in.Widgets, nil); err != nil {
			t.Errorf("%s: %v", tpl.Key, err)
		}
	}
}

func TestCatalogCoversCategories(t *testing.T) {
	for _, s := range specs {
		if !strings.Contains(strings.Join(Categories, "|"), s.Category) || s.MinW < 1 || s.MinW > s.W || s.MinH > s.H || s.W > 12 || roleRank[s.Role] == 0 || s.check == nil || s.keys == nil {
			t.Errorf("%s is incomplete: %+v", s.Type, s)
		}
	}
}
