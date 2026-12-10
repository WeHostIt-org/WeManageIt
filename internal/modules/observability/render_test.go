package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/query"
)

func setRendering(t *testing.T, m *Module, on bool) {
	t.Helper()
	s := m.Current()
	sh := s.sharing()
	sh.Rendering = on
	s.Sharing = &sh
	if err := m.saveSettings(context.Background(), s, s.Version); err != nil {
		t.Fatal(err)
	}
}

func TestRenderRequestRules(t *testing.T) {
	m, private, _, _ := publicSetup(t)
	body := map[string]any{"dashboardId": pubDash, "format": "png"}
	if w := call(t, private, "POST", "/api/observe/render", body, adminUser, nil); w.Code != 403 {
		t.Fatalf("rendering off: %d", w.Code)
	}
	setRendering(t, m, true)
	if w := call(t, private, "POST", "/api/observe/render", body, adminUser, nil); w.Code != 503 {
		t.Fatalf("no renderer: %d %s", w.Code, w.Body)
	}
	for _, bad := range []map[string]any{
		{"dashboardId": pubDash, "format": "gif"},
		{"dashboardId": pubDash, "width": 10000},
		{"dashboardId": pubDash, "height": 50},
		{"dashboardId": pubDash, "rangeSeconds": 365 * 86400},
	} {
		if w := call(t, private, "POST", "/api/observe/render", bad, adminUser, nil); w.Code != 400 {
			t.Fatalf("%v: %d", bad, w.Code)
		}
	}
	// Someone who cannot see the dashboard cannot draw it.
	m.Renderers = func(context.Context) []RendererState {
		return []RendererState{{URL: "http://127.0.0.1:1", Status: "running"}}
	}
	other := platform.User{ID: "00000000-0000-0000-0000-0000000000d1", Username: "other", Role: "viewer"}
	if w := call(t, private, "POST", "/api/observe/render", body, other, onlyA); w.Code != 404 {
		t.Fatalf("render of an unseen dashboard: %d", w.Code)
	}
	// The body is limited before it is read.
	big := map[string]any{"dashboardId": pubDash, "pad": strings.Repeat("x", renderBodyLimit+10)}
	if w := call(t, private, "POST", "/api/observe/render", big, adminUser, nil); w.Code < 400 || w.Code == 200 {
		t.Fatalf("oversized body: %d", w.Code)
	}
}

// A Renderer whose DevTools port is open to every address is not driven,
// and the answer says why.
func TestRenderRefusesExposedRenderer(t *testing.T) {
	m, private, _, _ := publicSetup(t)
	setRendering(t, m, true)
	m.CoreURL = func(context.Context) string { return "https://core.test" }
	m.Renderers = func(context.Context) []RendererState {
		return []RendererState{{URL: "", Status: "exposed"}}
	}
	w := call(t, private, "POST", "/api/observe/render", map[string]any{"dashboardId": pubDash}, adminUser, nil)
	if w.Code != 503 || !strings.Contains(w.Body.String(), "listens on every address") {
		t.Fatalf("exposed renderer: %d %s", w.Code, w.Body)
	}
}

func TestRenderConcurrencyLimit(t *testing.T) {
	m, private, _, _ := publicSetup(t)
	setRendering(t, m, true)
	m.Renderers = func(context.Context) []RendererState {
		return []RendererState{{URL: "http://127.0.0.1:1", Status: "running"}}
	}
	m.CoreURL = func(context.Context) string { return "https://core.test" }
	sem := m.renders.slots()
	for i := 0; i < renderConcurrent; i++ {
		sem <- struct{}{}
	}
	defer func() {
		for i := 0; i < renderConcurrent; i++ {
			<-sem
		}
	}()
	if w := call(t, private, "POST", "/api/observe/render", map[string]any{"dashboardId": pubDash}, adminUser, nil); w.Code != 429 {
		t.Fatalf("third concurrent render: %d", w.Code)
	}
}

// renderGet calls a render job route with a credential, and with an
// administrator's session to show it adds nothing.
func renderGet(h http.Handler, path, token string, admin bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if token != "" {
		r.Header.Set(renderHeader, token)
	}
	if admin {
		r.Header.Set("Cookie", "wmi_session=admin")
		r = r.WithContext(platform.WithUser(r.Context(), adminUser))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestRenderJobCredential(t *testing.T) {
	m, _, public, w := publicSetup(t)
	tokenA, dA := newKey()
	tokenB, dB := newKey()
	m.renders.add("job-a", &renderJob{digest: dA, userID: viewerUser.ID, dashboardID: pubDash, rangeSeconds: 900, vars: query.Vars{}, expires: time.Now().Add(time.Minute)})
	m.renders.add("job-b", &renderJob{digest: dB, userID: adminUser.ID, dashboardID: pubDash, rangeSeconds: 900, vars: query.Vars{}, expires: time.Now().Add(time.Minute)})
	m.renders.add("job-old", &renderJob{digest: dA, userID: viewerUser.ID, dashboardID: pubDash, rangeSeconds: 900, expires: time.Now().Add(-time.Second)})
	for _, c := range []struct {
		path, token string
		admin       bool
	}{
		{"/render/api/jobs/job-a", "", false},
		{"/render/api/jobs/job-a", "", true}, // a session is no credential
		{"/render/api/jobs/job-a", "wrong", false},
		{"/render/api/jobs/job-a", tokenB, false}, // another job's credential
		{"/render/api/jobs/job-old/data", tokenA, false},
	} {
		if got := renderGet(public, c.path, c.token, c.admin); got.Code != 404 {
			t.Fatalf("%s token=%q admin=%v: %d", c.path, c.token, c.admin, got.Code)
		}
	}
	if got := renderGet(public, "/render/api/jobs/job-a", tokenA, false); got.Code != 200 {
		t.Fatalf("job config: %d %s", got.Code, got.Body)
	}
	// The job reads as the person who asked: the viewer reaches server A.
	got := renderGet(public, "/render/api/jobs/job-a/data", tokenA, true)
	if n, _ := series(t, got, "p1"); n != 1 {
		t.Fatalf("viewer's render shows %d series, want 1", n)
	}
	got = renderGet(public, "/render/api/jobs/job-b/data", tokenB, false)
	if n, _ := series(t, got, "p1"); n != 2 {
		t.Fatalf("administrator's render shows %d series, want 2", n)
	}
	// Access is read when the page reads: losing the dashboard stops it.
	w.set(func() { w.access[viewerUser.ID] = "" })
	if got := renderGet(public, "/render/api/jobs/job-a/data", tokenA, false); got.Code != 404 {
		t.Fatalf("after losing the dashboard: %d", got.Code)
	}
	// The page itself needs the credential too.
	page := http.NewServeMux()
	page.HandleFunc("GET /render/jobs/{id}", m.RenderPage("does-not-matter.html"))
	if got := renderGet(page, "/render/jobs/job-b", "", true); got.Code != 404 {
		t.Fatalf("page without credential: %d", got.Code)
	}
	var d PublicDashboard
	_ = json.Unmarshal(renderGet(public, "/render/api/jobs/job-b", tokenB, false).Body.Bytes(), &d)
	for _, p := range d.Panels {
		if p.ID == "p2" && p.Hidden == "" {
			t.Fatal("custom panel drawn in a render")
		}
	}
}
