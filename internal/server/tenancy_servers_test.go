package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/modules/observability"
	"wemanageit/internal/telemetry/model"
)

// tenantServersAndTelemetry is the part of TestTenancyOpenModules for a
// tenant's servers, containers, logs and metrics (TN5 part three). alpha
// and bravo each get a dedicated server, share one, and the platform keeps
// one; telemetry of every owner is written to the shared server. alpha's
// members see their servers and only their own containers' lines and
// series; every refusal of a server answers "Server not found"; matchers on
// the owner label cannot widen the scope; an owner an agent claims on a
// server not offered to that tenant is not believed.
func (f tenancyFixture) tenantServersAndTelemetry(cover func(...string), clean func(string, string, []byte), markers *[]string,
	alphaID, bravoID int64, ann, vera, ben *http.Client, annKey string) {
	t := f.t
	db := f.app.Auth.DB
	cover("GET /api/tenant/servers", "GET /api/tenant/servers/{id}/containers", "GET /api/tenant/logs", "GET /api/tenant/metrics")
	server := func(name, mode string, owner int64) string {
		var id string
		if err := db.QueryRow(f.ctx, `INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),$1,'agent://x','{}') RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(f.ctx, `UPDATE environments SET endpoint='agent://'||id::text WHERE id::text=$1`, id); err != nil {
			t.Fatal(err)
		}
		if mode != "" {
			var tid any
			if owner != 0 {
				tid = owner
			}
			if _, err := db.Exec(f.ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id) VALUES($1::uuid,$2,$3)`, id, mode, tid); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	alphaServer := server("alpha-box", "dedicated", alphaID)
	bravoServer := server("bravo-secret box", "dedicated", bravoID)
	shared := server("shared-box", "shared", 0)
	platformServer := server("platform-secret box", "platform", 0)
	hidden := server("platform-secret unoffered", "", 0)
	*markers = append(*markers, bravoServer, platformServer, hidden)

	var list []struct{ ID, Name, Mode string }
	for _, c := range []*http.Client{ann, vera} {
		body := f.expect(c, "GET", "/api/tenant/servers", nil, nil, 200, "")
		clean("alpha", "GET /api/tenant/servers", body)
		f.decode(body, &list)
		if len(list) != 2 || !(list[0].ID == alphaServer && list[1].ID == shared) || list[0].Mode != "dedicated" || list[1].Mode != "shared" {
			t.Fatalf("alpha's servers %s", body)
		}
		// Host facts are not shown.
		if strings.Contains(string(body), "agent://") || strings.Contains(string(body), "endpoint") {
			t.Fatalf("a host fact reached the tenant: %s", body)
		}
	}
	body := f.expect(anonymous(), "GET", "/api/tenant/servers", nil, map[string]string{"Authorization": "Bearer " + annKey}, 200, "")
	clean("alpha's key", "GET /api/tenant/servers", body)
	f.decode(f.expect(ben, "GET", "/api/tenant/servers", nil, nil, 200, ""), &list)
	if len(list) != 2 || list[0].ID != bravoServer {
		t.Fatalf("bravo's servers %+v", list)
	}
	// Every refusal answers the same: another tenant's server, the
	// platform's, one never offered, one that does not exist, and a
	// malformed ID.
	var answers []string
	for _, id := range []string{bravoServer, platformServer, hidden, "00000000-0000-4000-8000-000000000000", "not-an-id", strings.ToUpper(alphaServer)} {
		code, data := f.do(ann, "GET", "/api/tenant/servers/"+id+"/containers", nil, nil)
		if code != 404 {
			t.Fatalf("containers of %s: %d %s", id, code, data)
		}
		clean("alpha", "GET /api/tenant/servers/{id}/containers", data)
		var e struct{ Error string }
		f.decode(data, &e)
		answers = append(answers, e.Error)
	}
	for _, a := range answers {
		if a != answers[0] || a != "Server not found" {
			t.Fatalf("refusals differ: %q / %q", a, answers[0])
		}
	}
	// alpha's own server has no agent here: the agents module is asked, as
	// alpha, and says so without naming anything else.
	code, data := f.do(ann, "GET", "/api/tenant/servers/"+alphaServer+"/containers", nil, nil)
	if code != 502 {
		t.Fatalf("alpha's server without an agent: %d %s", code, data)
	}
	clean("alpha", "GET /api/tenant/servers/{id}/containers", data)

	// Telemetry. Observe on; an agent on the shared server reports lines
	// and series of alpha's, bravo's and the platform's containers, and
	// the agent of bravo's server claims a container of alpha's.
	var settings map[string]any
	f.decode(f.expect(f.admin, "GET", "/api/observe/settings", nil, nil, 200, ""), &settings)
	settings["enabled"] = true
	f.expect(f.admin, "PUT", "/api/observe/settings", settings, nil, 200, "")
	now := time.Now()
	series := func(owner int64, marker string, v float64) model.Series {
		ls := map[string]string{model.MetricName: "tn5_probe", "marker": marker, "container": fmt.Sprintf("t%d-web", owner)}
		if owner != 0 {
			ls[model.Owner] = fmt.Sprint(owner)
		}
		return model.Series{Labels: model.FromMap(ls), Samples: []model.Sample{{T: now.UnixMilli(), V: v}}}
	}
	line := func(owner int64, body string) model.LogLine {
		ls := map[string]string{"source": "container", "container": fmt.Sprintf("t%d-web", owner)}
		if owner != 0 {
			ls[model.Owner] = fmt.Sprint(owner)
		}
		return model.LogLine{T: now.UnixNano(), Labels: model.FromMap(ls), Body: body}
	}
	checkin := func(env string, p observability.AgentPayload) {
		raw, _ := json.Marshal(p)
		f.app.Observability.AgentCheckin(context.Background(), env, raw)
	}
	checkin(shared, observability.AgentPayload{
		Metrics: []model.Series{series(alphaID, "alpha-own", 3), series(bravoID, "bravo-secret series", 1000), series(0, "platform-secret series", 50000)},
		Logs:    []model.LogLine{line(alphaID, "alpha line"), line(bravoID, "bravo-secret line"), line(0, "platform-secret line")},
	})
	checkin(bravoServer, observability.AgentPayload{
		Metrics: []model.Series{series(alphaID, "bravo-secret forged", 7)},
		Logs:    []model.LogLine{line(alphaID, "bravo-secret forged line")},
	})

	metrics := func(c *http.Client, q string, status int) []byte {
		t.Helper()
		return f.expect(c, "GET", "/api/tenant/metrics?from=now-1h&query="+url.QueryEscape(q), nil, nil, status, "")
	}
	var res struct {
		Series []struct {
			Labels map[string]string
			Points [][2]float64
		}
	}
	for _, q := range []string{`tn5_probe`, `tn5_probe{wmi_owner=~".*"}`, `tn5_probe{wmi_owner!="0"} or tn5_probe{marker=~".+"}`, `{__name__=~"tn5.*"}`} {
		body := metrics(ann, q, 200)
		clean("alpha", "GET /api/tenant/metrics "+q, body)
		f.decode(body, &res)
		if len(res.Series) != 1 || res.Series[0].Labels["marker"] != "alpha-own" {
			t.Fatalf("%s: %s", q, body)
		}
		if _, ok := res.Series[0].Labels[model.Owner]; ok {
			t.Fatalf("%s: the owner label was shown: %s", q, body)
		}
	}
	body = metrics(vera, `sum(tn5_probe)`, 200)
	f.decode(body, &res)
	if len(res.Series) != 1 || len(res.Series[0].Points) == 0 || res.Series[0].Points[len(res.Series[0].Points)-1][1] != 3 {
		t.Fatalf("sum over alpha's series: %s", body)
	}
	// Nothing may write the owner label, and other owners match nothing.
	metrics(ann, `label_replace(tn5_probe, "wmi_owner", "1", "", "")`, 400)
	f.decode(metrics(ann, fmt.Sprintf(`tn5_probe{wmi_owner="%d"}`, bravoID), 200), &res)
	if len(res.Series) != 0 {
		t.Fatalf("bravo's owner matcher reached %+v", res.Series)
	}
	f.decode(metrics(ben, `tn5_probe`, 200), &res)
	if len(res.Series) != 1 || res.Series[0].Labels["marker"] != "bravo-secret series" {
		t.Fatalf("bravo's series %+v", res.Series)
	}

	var logs struct {
		Lines []struct{ Body, Container, Server string }
	}
	body = f.expect(ann, "GET", "/api/tenant/logs?from=now-1h", nil, nil, 200, "")
	clean("alpha", "GET /api/tenant/logs", body)
	f.decode(body, &logs)
	if len(logs.Lines) != 1 || logs.Lines[0].Body != "alpha line" || logs.Lines[0].Container != "web" || logs.Lines[0].Server != shared {
		t.Fatalf("alpha's lines %s", body)
	}
	// A search or a server of someone else's finds nothing.
	for _, q := range []string{"?from=now-1h&q=secret", "?from=now-1h&server=" + bravoServer, "?from=now-1h&container=" + url.QueryEscape(fmt.Sprintf("t%d-web", bravoID))} {
		body = f.expect(ann, "GET", "/api/tenant/logs"+q, nil, nil, 200, "")
		clean("alpha", "GET /api/tenant/logs"+q, body)
		f.decode(body, &logs)
		if len(logs.Lines) != 0 {
			t.Fatalf("%s: %s", q, body)
		}
	}
	// What a tenant keeps: read, exported, limited and deleted as itself.
	cover("GET /api/tenant/telemetry", "PUT /api/tenant/telemetry", "POST /api/tenant/telemetry/delete", "GET /api/tenant/telemetry/export")
	export := func(c *http.Client, signal string) string {
		t.Helper()
		return string(f.expect(c, "GET", "/api/tenant/telemetry/export?from=now-1h&signal="+signal, nil, nil, 200, ""))
	}
	for _, signal := range []string{"logs", "metrics"} {
		out := export(ann, signal)
		clean("alpha", "GET /api/tenant/telemetry/export "+signal, []byte(out))
		if !strings.Contains(out, `"records":1`) {
			t.Fatalf("alpha's export of %s: %s", signal, out)
		}
	}
	f.expect(ann, "GET", "/api/tenant/telemetry/export?signal=logs&server="+bravoServer, nil, nil, 404, "Server not found")
	clean("alpha", "GET /api/tenant/telemetry", f.expect(ann, "GET", "/api/tenant/telemetry", nil, nil, 200, ""))
	clean("alpha", "PUT /api/tenant/telemetry", f.expect(ann, "PUT", "/api/tenant/telemetry", map[string]any{"logDays": 1, "metricDays": 1, "version": 0}, nil, 200, ""))
	clean("alpha", "POST /api/tenant/telemetry/delete", f.expect(ann, "POST", "/api/tenant/telemetry/delete",
		map[string]any{"logs": true, "metrics": true, "server": shared, "confirm": "alpha"}, nil, 200, ""))
	for _, signal := range []string{"logs", "metrics"} {
		if out := export(ann, signal); !strings.Contains(out, `"records":0`) {
			t.Fatalf("alpha's %s after deleting them: %s", signal, out)
		}
		if out := export(ben, signal); !strings.Contains(out, `"records":1`) {
			t.Fatalf("bravo's %s after alpha deleted its own: %s", signal, out)
		}
	}
	// The workspace's own routes stay closed inside tenants.
	for _, path := range []string{"/api/observe/settings", "/api/observe/tail?query=%7B%7D", "/api/observe/history"} {
		f.expect(ann, "GET", path, nil, nil, 404, "")
	}
	f.expect(ann, "POST", "/api/observe/query", map[string]any{"queries": []any{}}, nil, 404, "")
}
