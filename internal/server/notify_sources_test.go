package server

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"wemanageit/internal/modules/notify"
)

// TestNotifySourceHook posts to a webhook source through the whole server:
// the public hook needs no session or request header, and only
// administrators create sources.
func TestNotifySourceHook(t *testing.T) {
	f := newIncidentFixture(t)
	f.call(f.operator, "POST", "/api/notify/sources", map[string]any{"name": "Shop"}, 403)
	var created notify.SourceSecret
	f.decode(f.call(f.admin, "POST", "/api/notify/sources", map[string]any{"name": "Shop", "verification": map[string]any{"method": "token", "header": "X-Shop-Token"},
		"mapping": map[string]any{"type": "shop.{{.body.kind}}", "title": "{{.body.title}}", "severity": "{{.body.level}}"}}, 201), &created)
	if !strings.HasSuffix(created.Endpoint, "/hooks/notify/shop") {
		t.Fatalf("endpoint %q", created.Endpoint)
	}
	var sources []notify.Source
	f.decode(f.call(f.operator, "GET", "/api/notify/sources", nil, 200), &sources)
	if len(sources) != 2 {
		t.Fatalf("sources %+v", sources)
	}
	f.call(f.viewer, "GET", "/api/notify/sources", nil, 403)

	send := func(token string) (int, string) {
		req, _ := http.NewRequestWithContext(f.ctx, "POST", f.srv.URL+"/hooks/notify/shop", bytes.NewReader([]byte(`{"kind":"refund","title":"Refund issued","level":"warn"}`)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Shop-Token", token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if code, _ := send("wrong-token"); code != 401 {
		t.Fatalf("wrong token: %d", code)
	}
	code, body := send(created.Secret)
	if code != 200 || !strings.Contains(body, `"accepted"`) {
		t.Fatalf("accepted: %d %s", code, body)
	}
	var page notify.EventPage
	f.decode(f.call(f.operator, "GET", "/api/notify/events?source="+created.Source.ID, nil, 200), &page)
	if len(page.Events) != 1 || page.Events[0].Type != "shop.refund" || page.Events[0].Severity != "warning" || page.Events[0].Source != "Shop" {
		t.Fatalf("events %+v", page.Events)
	}
	var rejects []notify.Reject
	f.decode(f.call(f.operator, "GET", "/api/notify/sources/"+created.Source.ID+"/rejects", nil, 200), &rejects)
	if len(rejects) != 1 || rejects[0].Address == "" {
		t.Fatalf("rejects %+v", rejects)
	}
	f.call(f.operator, "POST", "/api/notify/sources/"+created.Source.ID+"/rotate-secret", nil, 403)
	f.call(f.admin, "DELETE", "/api/notify/sources/"+created.Source.ID, nil, 200)
	if code, _ := send(created.Secret); code != 404 {
		t.Fatalf("trashed: %d", code)
	}
}
