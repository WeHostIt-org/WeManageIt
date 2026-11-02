package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/incidents"
)

// TestAppriseContactMethod adds an Apprise contact method against a fake
// Apprise API: the SSRF guard covers the address and the Apprise URLs,
// the URLs never come back or reach the audit trail, a test sends title,
// body and type with the address's credentials, and a failure is stored
// without the URLs the server echoed.
func TestAppriseContactMethod(t *testing.T) {
	f := newIncidentFixture(t)
	var mu sync.Mutex
	var got struct {
		path, user, pass string
		body             map[string]any
	}
	fail := false
	apprise := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got.path = r.URL.Path
		got.user, got.pass, _ = r.BasicAuth()
		raw, _ := io.ReadAll(r.Body)
		got.body = nil
		_ = json.Unmarshal(raw, &got.body)
		if fail {
			w.WriteHeader(424)
			_, _ = w.Write([]byte("Failed: matrix://ada:SECRET-m1@matrix.example/!room"))
		}
	}))
	defer apprise.Close()
	address := strings.Replace(apprise.URL, "http://", "http://wmi:SECRET-pw@", 1) + "/notify"
	method := map[string]any{"kind": "apprise", "label": "Matrix and Signal", "fields": map[string]string{"url": address, "targets": "matrix://ada:SECRET-m1@matrix.example/!room, signal://signal.example/+15550001\ntgram://123456789:AAHtoken/456"}}

	// The Apprise API is on a private address until an administrator
	// allows it.
	f.call(f.viewer, "POST", "/api/me/contact-methods", method, 400)
	var settings incidents.Settings
	f.decode(f.call(f.admin, "GET", "/api/incidents/settings", nil, 200), &settings)
	settings.PrivateHosts = []string{"127.0.0.1"}
	f.call(f.admin, "PUT", "/api/incidents/settings", settings, 200)
	// Apprise URLs aimed at private or metadata addresses are refused
	// too: the Apprise API would reach them on the person's behalf.
	for _, target := range []string{"json://169.254.169.254/latest", "json://10.1.2.3/hook", "xml://localhost:9000/x", "json://167772161/x", "jsons://u:p@[::1]:443/x"} {
		f.call(f.viewer, "POST", "/api/me/contact-methods", map[string]any{"kind": "apprise", "label": "x", "fields": map[string]string{"url": address, "targets": target}}, 400)
	}
	// /notify needs Apprise URLs; a tag needs a saved configuration.
	f.call(f.viewer, "POST", "/api/me/contact-methods", map[string]any{"kind": "apprise", "label": "x", "fields": map[string]string{"url": address}}, 400)
	f.call(f.viewer, "POST", "/api/me/contact-methods", map[string]any{"kind": "apprise", "label": "x", "fields": map[string]string{"url": address, "targets": "tgram://123:abc/456", "tag": "oncall"}}, 400)

	var cm incidents.ContactMethod
	body := f.call(f.viewer, "POST", "/api/me/contact-methods", method, 201)
	f.decode(body, &cm)
	if cm.Kind != "apprise" || cm.Verified || cm.Fields != nil || !strings.HasPrefix(cm.Hint, "127.0.0.1") || strings.Contains(string(body), "SECRET") {
		t.Fatalf("contact method %s", body)
	}
	list := f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200)
	if strings.Contains(string(list), "SECRET") || strings.Contains(string(list), "matrix") {
		t.Fatalf("list shows the destination: %s", list)
	}

	var tested incidents.TestResult
	f.decode(f.call(f.viewer, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, 200), &tested)
	if !tested.OK || tested.CodeSent {
		t.Fatalf("test page %+v", tested)
	}
	mu.Lock()
	if got.path != "/notify" || got.user != "wmi" || got.pass != "SECRET-pw" || got.body["title"] != "WeManageIt test page" || got.body["type"] != "info" ||
		got.body["urls"] != "matrix://ada:SECRET-m1@matrix.example/!room,signal://signal.example/+15550001,tgram://123456789:AAHtoken/456" || !strings.Contains(got.body["body"].(string), "This is how incident pages reach you.") {
		t.Errorf("request %+v", got)
	}
	fail = true
	mu.Unlock()
	var mine []incidents.ContactMethod
	f.decode(f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200), &mine)
	if len(mine) != 1 || !mine[0].Verified || mine[0].LastResult != "sent" {
		t.Fatalf("after the test %+v", mine)
	}

	// A failure is reported and stored without the echoed URL.
	f.decode(f.call(f.viewer, "POST", "/api/me/contact-methods/"+cm.ID+"/test", nil, 200), &tested)
	if tested.OK || !strings.Contains(tested.Message, "HTTP 424") || strings.Contains(tested.Message, "SECRET") {
		t.Fatalf("failed test %+v", tested)
	}
	list = f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200)
	if strings.Contains(string(list), "SECRET") || !strings.Contains(string(list), "HTTP 424") {
		t.Fatalf("stored result %s", list)
	}

	// Changing only the label keeps the URLs and the verification.
	f.call(f.viewer, "PUT", "/api/me/contact-methods/"+cm.ID, map[string]any{"label": "Matrix", "fields": map[string]string{}, "version": cm.Version}, 200)
	f.decode(f.call(f.viewer, "GET", "/api/me/contact-methods", nil, 200), &mine)
	if mine[0].Label != "Matrix" || !mine[0].Verified {
		t.Fatalf("after renaming %+v", mine[0])
	}

	// Nothing the audit trail stores carries the address or the URLs.
	var saved, leaked int
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='incident.contact.save'`).Scan(&saved)
	f.app.Audit.DB.QueryRow(f.ctx, `SELECT count(*) FROM audit a WHERE a::text LIKE '%SECRET%' OR a::text LIKE '%matrix.example%'`).Scan(&leaked)
	if saved != 2 || leaked != 0 {
		t.Fatalf("audit: %d saves, %d entries with the destination", saved, leaked)
	}
}
