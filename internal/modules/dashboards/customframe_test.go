package dashboards

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPanelFramePolicy(t *testing.T) {
	rec := httptest.NewRecorder()
	PanelFrame(rec, httptest.NewRequest("GET", "/panel-frame/v1", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	for _, want := range []string{"sandbox allow-scripts;", "connect-src 'none'", "default-src 'none'", "form-action 'none'", "frame-ancestors 'self'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("policy %q lacks %q", csp, want)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || strings.Contains(csp, "allow-popups") || strings.Contains(csp, "allow-top-navigation") {
		t.Errorf("policy %q must not let the frame out of its sandbox", csp)
	}
	if rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("headers %v", rec.Header())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `ev.source!==P||port`) {
		t.Error("the frame must take its port from its parent only, once")
	}
	// Data and replies go through the private port only: a document the
	// script navigates the frame to never gets them.
	if !strings.Contains(body, `function send(m){if(port)port.postMessage(m)}`) || strings.Count(body, `postMessage(`) != 2 {
		t.Error("the frame must send only through its port, after one ready message to its parent")
	}
	if strings.Contains(body, `addEventListener("message",function`) {
		t.Error("render messages must not come from the window, only the port")
	}
}

func TestCustomAndCanvasPanels(t *testing.T) {
	code := func(n int) string { s, _ := json.Marshal(strings.Repeat("x", n)); return string(s) }
	ok := []Widget{
		widget("a", "obs.custom", `{"options":{"html":"<div id=x></div>","css":"#x{color:red}","script":"panel.onRender(p=>{})"}}`),
		widget("b", "obs.custom", `{"options":{"script":`+code(64<<10)+`}}`),
		widget("c", "obs.canvas", `{"options":{"root":{"elements":[{"type":"text","links":[{"url":"/d/x"}]},{"type":"frame","elements":[{"type":"button","links":[{"url":"https://example.com"}]}]}]}}}`),
		widget("d", "obs.timeseries", `{"actions":[{"title":"Restart","action":"act_1","arguments":{"server":"${server}"}}]}`),
		widget("e", "obs.stat", `{"style":{"background":"#000000","text":"#ffffff","backgroundImage":"gradient"}}`),
	}
	for _, w := range ok {
		if err := checkWidget(&w, false); err != nil {
			t.Errorf("%s: %v", w.ID, err)
		}
	}
	bad := map[string]Widget{
		"script too long":      widget("a", "obs.custom", `{"options":{"script":`+code(64<<10+1)+`}}`),
		"script not text":      widget("a", "obs.custom", `{"options":{"html":5}}`),
		"canvas javascript":    widget("a", "obs.canvas", `{"options":{"root":{"elements":[{"type":"button","links":[{"url":"javascript:alert(1)"}]}]}}}`),
		"nested javascript":    widget("a", "obs.canvas", `{"options":{"root":{"elements":[{"type":"frame","elements":[{"type":"text","links":[{"url":"data:text/html,x"}]}]}]}}}`),
		"action without id":    widget("a", "obs.timeseries", `{"actions":[{"title":"Run"}]}`),
		"action unknown field": widget("a", "obs.timeseries", `{"actions":[{"action":"a1","script":"rm -rf"}]}`),
		"low contrast":         widget("a", "obs.stat", `{"style":{"background":"#777777","text":"#888888"}}`),
		"colour not allowed":   widget("a", "obs.stat", `{"style":{"background":"url(x)"}}`),
		"background image url": widget("a", "obs.stat", `{"style":{"backgroundImage":"https://example.com/a.png"}}`),
	}
	for name, w := range bad {
		if err := checkWidget(&w, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestContrastRatio(t *testing.T) {
	if r := ContrastRatio("#000000", "#ffffff"); r < 20.9 || r > 21.1 {
		t.Errorf("black on white = %v", r)
	}
	if r := ContrastRatio("#777777", "#ffffff"); r < 4.4 || r > 4.5 {
		t.Errorf("#777 on white = %v", r)
	}
}

func TestLookAndQuickRanges(t *testing.T) {
	good := []string{
		`{"palette":["blue","#112233"],"units":[{"id":"req","name":"Requests","suffix":" req","steps":[{"factor":1000,"symbol":"k"}]}]}`,
		`{"theme":"dark"}`,
	}
	for _, s := range good {
		var look map[string]any
		_ = json.Unmarshal([]byte(s), &look)
		if err := checkLook(look); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	bad := []string{
		`{"palette":["url(x)"]}`,
		`{"palette":["transparent"]}`,
		`{"units":[{"id":"Bad Id"}]}`,
		`{"units":[{"id":"x","format":"function(){}"}]}`,
		`{"units":[{"id":"x","factor":0}]}`,
	}
	for _, s := range bad {
		var look map[string]any
		_ = json.Unmarshal([]byte(s), &look)
		if checkLook(look) == nil {
			t.Errorf("%s: accepted", s)
		}
	}
	in := Input{Name: "x", Time: json.RawMessage(`{"quickRanges":[{"display":"Last shift","from":"now-8h","to":"now"}]}`)}
	if err := checkSettings(&in); err != nil {
		t.Errorf("quick ranges: %v", err)
	}
	in = Input{Name: "x", Time: json.RawMessage(`{"quickRanges":[{"display":"x","from":"now-8h"}]}`)}
	if checkSettings(&in) == nil {
		t.Error("a quick range without to was accepted")
	}
}
