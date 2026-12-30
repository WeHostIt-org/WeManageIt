package observability

import (
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/ingest"
)

// The Datadog agent's API under /ingest/datadog, for agents and libraries
// whose Datadog address (dd_url) is set to it. The API key is an ingest
// token. Metrics, distributions, service checks, events and logs are
// kept; host details, process lists and flares are not.

func (m *Module) registerDatadog(public *http.ServeMux) {
	const base = "/ingest/datadog"
	public.HandleFunc("GET "+base+"/api/v1/validate", m.datadogValidate)
	public.HandleFunc("POST "+base+"/api/v1/series", m.datadogPush("metrics", func(p pushRequest, _ string) (ingest.Batch, ingest.PushReport, error) {
		return ingest.DecodeDatadogSeriesJSON(m.delta.For(p.token.ID), p.body)
	}))
	public.HandleFunc("POST "+base+"/api/v2/series", m.datadogPush("metrics", func(p pushRequest, ct string) (ingest.Batch, ingest.PushReport, error) {
		if strings.Contains(ct, "json") {
			return ingest.DecodeDatadogSeriesJSON(m.delta.For(p.token.ID), p.body)
		}
		return ingest.DecodeDatadogSeries(m.delta.For(p.token.ID), p.body)
	}))
	public.HandleFunc("POST "+base+"/api/beta/sketches", m.datadogPush("metrics", func(p pushRequest, ct string) (ingest.Batch, ingest.PushReport, error) {
		if strings.TrimSpace(string(p.body)) == "{}" {
			// The agent's connectivity check.
			return ingest.Batch{}, ingest.PushReport{}, nil
		}
		return ingest.DecodeDatadogSketches(m.delta.For(p.token.ID), p.body)
	}))
	public.HandleFunc("POST "+base+"/api/v1/check_run", m.datadogPush("metrics", func(p pushRequest, _ string) (ingest.Batch, ingest.PushReport, error) {
		return ingest.DecodeDatadogChecks(p.body, time.Now())
	}))
	logs := m.datadogPush("logs", func(p pushRequest, _ string) (ingest.Batch, ingest.PushReport, error) {
		return ingest.DecodeDatadogLogs(p.body, time.Now())
	})
	public.HandleFunc("POST "+base+"/api/v2/logs", logs)
	public.HandleFunc("POST "+base+"/v1/input", logs)
	public.HandleFunc("POST "+base+"/api/v1/events", m.datadogPush("logs", func(p pushRequest, _ string) (ingest.Batch, ingest.PushReport, error) {
		return ingest.DecodeDatadogEvents(p.body, time.Now())
	}))
	// Every agent posts to /intake/, whatever its token may send, so a
	// token without logs has its events left out rather than refused.
	public.HandleFunc("POST "+base+"/intake/", m.datadogIntake)
	public.HandleFunc("POST "+base+"/api/v1/metadata", m.datadogIntake)
}

// datadogValidate answers the agent's API key check, which sends the key
// in the query.
func (m *Module) datadogValidate(w http.ResponseWriter, r *http.Request) {
	key := credential(r, "DD-API-KEY")
	if key == "" {
		key = r.URL.Query().Get("api_key")
	}
	if t, err := m.lookupToken(r.Context(), key); err != nil || listenerToken(t) {
		platform.JSON(w, http.StatusForbidden, map[string]any{"errors": []string{"Forbidden"}})
		return
	}
	platform.JSON(w, 200, map[string]any{"valid": true})
}

func (m *Module) datadogPush(signal string, decode func(p pushRequest, contentType string) (ingest.Batch, ingest.PushReport, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := m.acceptPush(w, r, "datadog", signal, false)
		if !ok {
			return
		}
		b, rep, err := decode(p, strings.ToLower(r.Header.Get("Content-Type")))
		if err != nil {
			m.pushes.record(p.statsKey("datadog"), ingest.PushReport{Rejected: 1, Rejections: []ingest.Rejection{{Reason: err.Error()}}})
			platform.JSON(w, 400, map[string]any{"errors": []string{err.Error()}})
			return
		}
		if m.storePush(w, r.Context(), p, "datadog", b, &rep) {
			datadogAccepted(w, rep)
		}
	}
}

func (m *Module) datadogIntake(w http.ResponseWriter, r *http.Request) {
	signal := "logs"
	if t, err := m.lookupToken(r.Context(), credential(r, "DD-API-KEY")); err == nil && !containsStr(t.Signals, "logs") && len(t.Signals) > 0 {
		signal = t.Signals[0]
	}
	p, ok := m.acceptPush(w, r, "datadog", signal, false)
	if !ok {
		return
	}
	var b ingest.Batch
	var rep ingest.PushReport
	if signal == "logs" && !strings.HasSuffix(r.URL.Path, "/metadata") {
		// What is not JSON with events holds nothing that is kept.
		b, rep, _ = ingest.DecodeDatadogEvents(p.body, time.Now())
	}
	if len(b.Logs) == 0 && rep.Rejected == 0 {
		datadogAccepted(w, rep)
		return
	}
	if m.storePush(w, r.Context(), p, "datadog", b, &rep) {
		datadogAccepted(w, rep)
	}
}

// datadogAccepted answers 202 as Datadog does. What was refused is named,
// but is no error: the agent would send the good entries again.
func datadogAccepted(w http.ResponseWriter, rep ingest.PushReport) {
	errs := []string{}
	if s := rep.Summary(); s != "" {
		errs = append(errs, s)
	}
	platform.JSON(w, http.StatusAccepted, map[string]any{"status": "ok", "errors": errs})
}
