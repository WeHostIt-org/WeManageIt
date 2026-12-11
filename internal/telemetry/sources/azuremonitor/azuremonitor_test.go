package azuremonitor

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const (
	tenant = "11111111-2222-3333-4444-555555555555"
	client = "66666666-7777-8888-9999-000000000000"
	sub    = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	ws     = "12345678-1234-1234-1234-123456789abc"
)

func settings() map[string]any {
	return map[string]any{"tenantId": tenant, "clientId": client, "subscriptionId": sub}
}

func TestMetricsLogsAndGraph(t *testing.T) {
	var tokens atomic.Int32
	var metricsPath string
	var metricsQuery url.Values
	var logsBody map[string]any
	var scopes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/"+tenant+"/oauth2/v2.0/token":
			b, _ := io.ReadAll(r.Body)
			f, _ := url.ParseQuery(string(b))
			if f.Get("client_secret") != "az-secret" || f.Get("client_id") != client || f.Get("grant_type") != "client_credentials" {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided.\r\nTrace ID: x"}`)
				return
			}
			scopes = append(scopes, f.Get("scope"))
			tokens.Add(1)
			_, _ = io.WriteString(w, `{"access_token":"eyJ.test","expires_in":3599}`)
		case strings.HasSuffix(r.URL.Path, "/providers/microsoft.insights/metrics"):
			if r.Header.Get("Authorization") != "Bearer eyJ.test" {
				w.WriteHeader(401)
				return
			}
			metricsPath, metricsQuery = r.URL.Path, r.URL.Query()
			_, _ = io.WriteString(w, `{"value":[{"name":{"value":"Percentage CPU"},"unit":"Percent","timeseries":[
				{"metadatavalues":[],"data":[{"timeStamp":"2026-10-01T11:00:00Z","average":12.5},{"timeStamp":"2026-10-01T11:01:00Z"}]}]}]}`)
		case r.URL.Path == "/v1/workspaces/"+ws+"/query":
			_ = json.NewDecoder(r.Body).Decode(&logsBody)
			_, _ = io.WriteString(w, `{"tables":[{"name":"PrimaryResult","columns":[{"name":"TimeGenerated","type":"datetime"},{"name":"Computer","type":"string"},{"name":"n","type":"long"}],
				"rows":[["2026-10-01T11:00:00Z","vm1",3],["2026-10-01T11:05:00Z","vm1",5]]}]}`)
		case r.URL.Path == "/providers/Microsoft.ResourceGraph/resources":
			_, _ = io.WriteString(w, `{"data":{"columns":[{"name":"name","type":"string"},{"name":"location","type":"string"}],"rows":[["vm1","westeurope"]]}}`)
		case r.URL.Path == "/subscriptions":
			_, _ = io.WriteString(w, `{"value":[{"subscriptionId":"`+sub+`"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	old := Clouds["azuremonitor"]
	Clouds["azuremonitor"] = Cloud{srv.URL, srv.URL, srv.URL}
	defer func() { Clouds["azuremonitor"] = old }()

	src := sourcetest.Open(t, sourcetest.Config("azuremonitor", "", settings(), map[string]string{"clientSecret": "az-secret"}))
	ctx := context.Background()
	if err := src.Health(ctx); err != nil {
		t.Fatal(err)
	}
	frames, err := src.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"queryType": "Azure Monitor", "azureMonitor": map[string]any{
		"resources":       []map[string]any{{"resourceGroup": "web", "metricNamespace": "Microsoft.Compute/virtualMachines", "resourceName": "vm1"}},
		"metricNamespace": "Microsoft.Compute/virtualMachines", "metricName": "Percentage CPU", "aggregation": "Average", "timeGrain": "auto",
		"dimensionFilters": []map[string]any{{"dimension": "LUN", "operator": "eq", "filters": []string{"0", "1'"}}},
	}})))
	if err != nil {
		t.Fatal(err)
	}
	if metricsPath != "/subscriptions/"+sub+"/resourceGroups/web/providers/Microsoft.Compute/virtualMachines/vm1/providers/microsoft.insights/metrics" {
		t.Fatalf("path %s", metricsPath)
	}
	if metricsQuery.Get("interval") != "PT1M" || metricsQuery.Get("$filter") != "(LUN eq '0' or LUN eq '1''')" || metricsQuery.Get("top") != "10" ||
		metricsQuery.Get("timespan") != "2026-10-01T11:00:00Z/2026-10-01T12:00:00Z" {
		t.Fatalf("query %v", metricsQuery)
	}
	f := frames[0]
	if f.Len() != 2 || f.Fields[1].Values[0] != 12.5 || f.Fields[1].Values[1] != nil || f.Fields[1].Config["unit"] != "percent" {
		t.Fatalf("frame %+v", f.Fields)
	}

	frames, err = src.Query(ctx, sourcetest.Request(sourcetest.Query("B", map[string]any{"queryType": "Azure Log Analytics", "azureLogAnalytics": map[string]any{
		"workspace": ws, "query": "Heartbeat | where $__timeFilter() | summarize n=count() by bin(TimeGenerated, 5m), Computer", "resultFormat": "time_series"}})))
	if err != nil {
		t.Fatal(err)
	}
	if q, _ := logsBody["query"].(string); !strings.Contains(q, "TimeGenerated >= datetime(2026-10-01T11:00:00Z) and TimeGenerated <= datetime(2026-10-01T12:00:00Z)") {
		t.Fatalf("kql %v", logsBody)
	}
	if len(frames) != 1 || frames[0].Fields[1].Labels["Computer"] != "vm1" || frames[0].Fields[1].Values[1] != 5.0 {
		t.Fatalf("series %+v", frames)
	}
	frames, err = src.Query(ctx, sourcetest.Request(sourcetest.Query("C", map[string]any{"queryType": "Azure Resource Graph", "azureResourceGraph": map[string]any{
		"query": "Resources | project name, location"}})))
	if err != nil || frames[0].Fields[1].Values[0] != "westeurope" || frames[0].Fields[0].Type != model.FieldString {
		t.Fatalf("graph %+v %v", frames, err)
	}
	// Every API is the one test server here, so one token serves them all.
	if tokens.Load() != 1 || scopes[0] != srv.URL+"/.default" {
		t.Fatalf("tokens %d scopes %v", tokens.Load(), scopes)
	}

	bad := sourcetest.Open(t, sourcetest.Config("azuremonitor", "", settings(), map[string]string{"clientSecret": "wrong-secret-value"}))
	err = bad.Health(ctx)
	if err == nil || !strings.Contains(err.Error(), "AADSTS7000215") || strings.Contains(err.Error(), "wrong-secret-value") || strings.Contains(err.Error(), "Trace ID") {
		t.Fatalf("sign-in error %v", err)
	}
}

func TestResourceURIAndChecks(t *testing.T) {
	u, err := Resource{ResourceGroup: "rg", MetricNamespace: "Microsoft.Sql/servers/databases", ResourceName: "srv/db1"}.URI(sub)
	if err != nil || u != "/subscriptions/"+sub+"/resourceGroups/rg/providers/Microsoft.Sql/servers/srv/databases/db1" {
		t.Fatalf("%s %v", u, err)
	}
	for _, r := range []Resource{
		{ResourceGroup: "rg", MetricNamespace: "Microsoft.Compute/virtualMachines", ResourceName: "../../x"},
		{ResourceGroup: "rg/..", MetricNamespace: "Microsoft.Compute/virtualMachines", ResourceName: "vm"},
		{ResourceGroup: "rg", MetricNamespace: "Microsoft.Compute/virtualMachines", ResourceName: "a/b"},
		{Subscription: "nope", ResourceGroup: "rg", MetricNamespace: "Microsoft.Compute/virtualMachines", ResourceName: "vm"},
	} {
		if _, err := r.URI(sub); err == nil {
			t.Errorf("%+v: want an error", r)
		}
	}
	if Grain("auto", 4*time.Minute) != "PT5M" || Grain("", 2*time.Hour) != "PT6H" || Grain("PT1H", 0) != "PT1H" {
		t.Fatal("grain")
	}
	for _, s := range []map[string]any{{}, {"tenantId": tenant}, {"tenantId": tenant, "clientId": client, "cloudName": "mars"}} {
		if _, err := New(sourcetest.Config("azuremonitor", "", s, nil), sources.Deps{}); err == nil {
			t.Errorf("%v: want an error", s)
		}
	}
}

func TestGuard(t *testing.T) {
	var hit atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Store(true) }))
	defer srv.Close()
	old := Clouds["azuremonitor"]
	Clouds["azuremonitor"] = Cloud{srv.URL, srv.URL, srv.URL}
	defer func() { Clouds["azuremonitor"] = old }()
	cfg := sourcetest.Config("azuremonitor", "", settings(), map[string]string{"clientSecret": "az-secret"})
	cfg.AllowPrivate = false
	src, err := sources.Open(cfg, sources.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "private network") || hit.Load() {
		t.Fatalf("want a private network refusal, got %v", err)
	}
}
