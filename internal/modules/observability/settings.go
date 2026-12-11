package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/pgstore"
)

func (m *Module) registerSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/observe/settings", m.getSettings)
	mux.HandleFunc("PUT /api/observe/settings", m.putSettings)
	mux.HandleFunc("GET /api/observe/storage", m.storage)
	mux.HandleFunc("POST /api/observe/storage/backends/{signal}", m.setBackend)
	mux.HandleFunc("GET /api/observe/cardinality", m.cardinality)
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s := m.Current()
	if !isAdmin(r) {
		// Others see whether it is on and the retention, not where data goes.
		s.Backends = Backends{}
		s.Budgets = Budgets{}
	}
	platform.JSON(w, 200, s)
}

func validSettings(s *Settings) string {
	r := &s.Retention
	switch {
	case r.RawDays < 1 || r.RawDays > 400:
		return "retention.rawDays: 1 to 400"
	case r.FiveMinDays < r.RawDays || r.FiveMinDays > 1100:
		return "retention.fiveMinDays: at least rawDays, at most 1100"
	case r.HourDays < r.FiveMinDays || r.HourDays > 3700:
		return "retention.hourDays: at least fiveMinDays, at most 3700"
	case r.LogDays < 1 || r.LogDays > 400:
		return "retention.logDays: 1 to 400"
	case r.TraceDays < 1 || r.TraceDays > 90:
		return "retention.traceDays: 1 to 90"
	}
	b := &s.Budgets
	if b.TimeoutSeconds < 5 || b.TimeoutSeconds > 300 || b.MaxSeries < 100 || b.MaxSeries > 100000 || b.MaxPoints < 100 || b.MaxPoints > 50000 ||
		b.MaxSamples < 1_000_000 || b.MaxSamples > 1_000_000_000 || b.MaxLines < 100 || b.MaxLines > 50000 || b.ConcurrentUser < 1 || b.ConcurrentUser > 64 ||
		b.ConcurrentGlobal < 1 || b.ConcurrentGlobal > 512 || b.SeriesPerSender < 100 || b.SeriesPerSender > 1_000_000 {
		return "budgets: a value is out of range"
	}
	switch s.AgentLogs {
	case "all", "errors", "off":
	default:
		return "agentLogs: all, errors or off"
	}
	l := &s.Live
	if l.DefaultIntervalSeconds < minCollectSeconds || l.DefaultIntervalSeconds > maxCollectSeconds {
		return "live.defaultIntervalSeconds: 5 to 300"
	}
	if l.MinRefreshSeconds < minRefreshFloor || l.MinRefreshSeconds > 3600 {
		return "live.minRefreshSeconds: 5 to 3600"
	}
	return ""
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	cur := m.Current()
	in.Backends = cur.Backends // changed through /storage/backends only
	if in.Live == (LiveSettings{}) {
		in.Live = cur.Live // a client that does not know live settings keeps them
	}
	if in.Sharing == nil {
		in.Sharing = cur.Sharing // likewise sharing (publicdash.go)
	}
	if msg := validSettings(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if err := m.saveSettings(r.Context(), in, in.Version); err != nil {
		if err == errConflict {
			platform.Error(w, 409, "The settings changed elsewhere; reload and try again")
			return
		}
		platform.Error(w, 500, "The settings could not be saved")
		return
	}
	m.audit(r, "observability.settings.update", "observability:settings", "success", map[string]any{
		"enabled": in.Enabled, "retention": in.Retention, "agentLogs": in.AgentLogs, "grafanaCom": in.GrafanaCom, "live": in.Live, "sharing": in.sharing()})
	if in.sharing() != cur.sharing() {
		m.audit(r, "observability.sharing.update", "observability:sharing", "success", map[string]any{
			"publicDashboards": in.sharing().PublicDashboards, "rendering": in.sharing().Rendering})
	}
	if in.Live.DefaultIntervalSeconds != cur.Live.DefaultIntervalSeconds && m.PushAgentConfig != nil {
		// Servers on the default interval collect at the new one.
		go m.pushDefaultAgents(context.WithoutCancel(r.Context()))
	}
	platform.JSON(w, 200, m.Current())
}

var errConflict = fmt.Errorf("conflict")

func (m *Module) saveSettings(ctx context.Context, s Settings, version int) error {
	// Engine tokens live beside the settings, sealed, and are kept.
	b, _ := json.Marshal(s)
	var merged []byte
	err := m.DB.QueryRow(ctx, `UPDATE obs_settings SET value = $1::jsonb || jsonb_build_object('engineTokens', coalesce(value->'engineTokens','{}'::jsonb)),
		version = version + 1 WHERE version = $2 RETURNING value`, b, version).Scan(&merged)
	if notFound(err) {
		return errConflict
	}
	if err != nil {
		return err
	}
	s.Version = version + 1
	m.apply(s)
	// Background work (a finished migration) saves settings too.
	m.publishNow("/observe/settings", "/observe/storage")
	return nil
}

// Threshold is one measure behind the "switch to an engine" advice (§4.2).
type Threshold struct {
	Signal         string  `json:"signal"`
	Measure        string  `json:"measure"`
	Value          float64 `json:"value"`
	Limit          float64 `json:"limit"`
	Exceeded       bool    `json:"exceeded"`
	Recommendation string  `json:"recommendation"`
}

// AddonState is an installed Core add-on that can store a signal.
type AddonState struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Signal    string `json:"signal"`
	Installed bool   `json:"installed"`
	Server    string `json:"server"`
	URL       string `json:"url"`
	State     string `json:"state"`
	InUse     bool   `json:"inUse"`
}

// Addons lists installed engine add-ons; set by server wiring when the
// add-ons module is present.
type AddonLister func(ctx context.Context) []AddonState

func (m *Module) storage(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	u, err := m.Store.Usage(ctx)
	if err != nil {
		platform.Error(w, 500, "Storage could not be measured")
		return
	}
	s := m.Current()
	var samplesPerSec, linesPerDay float64
	_ = m.Store.DB.QueryRow(ctx, `SELECT coalesce(count(*)/300.0,0) FROM obs_samples_head WHERE ts_ms > $1`, time.Now().Add(-5*time.Minute).UnixMilli()).Scan(&samplesPerSec)
	_ = m.Store.DB.QueryRow(ctx, `SELECT coalesce(count(*),0) FROM obs_logs WHERE ts_ns > $1`, time.Now().Add(-24*time.Hour).UnixNano()).Scan(&linesPerDay)
	var spansPerSec float64
	_ = m.Store.DB.QueryRow(ctx, `SELECT coalesce(count(*)/3600.0,0) FROM obs_spans WHERE start_ns > $1`, time.Now().Add(-time.Hour).UnixNano()).Scan(&spansPerSec)
	gib := float64(1 << 30)
	th := []Threshold{
		{Signal: "metrics", Measure: "Active series", Value: float64(u.ActiveSeries), Limit: 50000},
		{Signal: "metrics", Measure: "Samples per second", Value: samplesPerSec, Limit: samplesPerSecondLimit},
		{Signal: "metrics", Measure: "Metric storage (GiB)", Value: float64(u.Bytes["metrics"]) / gib, Limit: 20},
		{Signal: "metrics", Measure: "Raw retention wanted (days)", Value: float64(s.Retention.RawDays), Limit: 30},
		{Signal: "logs", Measure: "Lines per day", Value: linesPerDay, Limit: 5_000_000},
		{Signal: "logs", Measure: "Log retention wanted (days)", Value: float64(s.Retention.LogDays), Limit: 14},
		{Signal: "traces", Measure: "Spans per second", Value: spansPerSec, Limit: 100},
		{Signal: "traces", Measure: "Trace retention wanted (days)", Value: float64(s.Retention.TraceDays), Limit: 7},
	}
	engine := map[string]string{"metrics": "VictoriaMetrics", "logs": "VictoriaLogs", "traces": "Jaeger v2"}
	for i := range th {
		th[i].Exceeded = th[i].Value > th[i].Limit
		if th[i].Exceeded && m.enginesIncluded() {
			th[i].Recommendation = fmt.Sprintf("%s is above what Postgres handles comfortably here; consider %s.", th[i].Measure, engine[th[i].Signal])
		} else if th[i].Exceeded {
			// Without engines: shorten retention, or move up to the full
			// WeManageIt, which runs them (docs/WEOBSERVEIT.md).
			th[i].Recommendation = fmt.Sprintf("%s is above what Postgres handles comfortably here; shorten retention, give the database more room, or move to the full WeManageIt and %s.", th[i].Measure, engine[th[i].Signal])
		}
		if th[i].Exceeded && th[i].Measure == "Samples per second" {
			// The rate follows the collection interval: a 5 s interval makes
			// three times the samples of the 15 s default.
			th[i].Recommendation += fmt.Sprintf(" A longer collection interval also lowers it (the default is %d s).", s.interval())
		}
	}
	var addons []AddonState
	if m.Addons != nil {
		addons = m.Addons(ctx)
		for i := range addons {
			b := backendFor(s.Backends, addons[i].Signal)
			addons[i].InUse = b.Addon != "" && b.Addon == addons[i].ID
			if addons[i].Signal == "profiles" {
				// No choice to make: the running Pyroscope is the store.
				store, ok := m.profileStore(ctx)
				addons[i].InUse = ok && store.ID == addons[i].ID
			}
		}
	}
	m.mu.Lock()
	progress := map[string]string{}
	for k, v := range m.migrating {
		progress[k] = v
	}
	m.mu.Unlock()
	platform.JSON(w, 200, map[string]any{"usage": u, "counters": m.Stats(), "trigram": m.Trigram, "thresholds": th, "addons": addons,
		"backends": s.Backends, "retention": s.Retention, "migrationProgress": progress,
		"freshness": m.ages.report(), "sampleRates": sampleRates(u.ActiveSeries), "live": s.Live, "samplesPerSecond": samplesPerSec})
}

func backendFor(b Backends, signal string) Backend {
	switch signal {
	case "metrics":
		return b.Metrics
	case "logs":
		return b.Logs
	}
	return b.Traces
}

// BackendInput switches a signal's store.
type BackendInput struct {
	Kind         string `json:"kind"`
	Addon        string `json:"addon"`
	URL          string `json:"url"`
	AllowPrivate bool   `json:"allowPrivate"`
	Token        string `json:"token"`
	Experimental bool   `json:"experimental"`
	// Migrate copies existing history to the engine (dual-write first).
	Migrate bool `json:"migrate"`
}

func (m *Module) setBackend(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	signal := r.PathValue("signal")
	var in BackendInput
	if !platform.Decode(w, r, &in) {
		return
	}
	allowed := map[string][]string{"metrics": {"postgres", "victoriametrics"}, "logs": {"postgres", "victorialogs"}, "traces": {"postgres", "jaeger", "victoriatraces"}}
	kinds, ok := allowed[signal]
	if !ok {
		platform.Error(w, 404, "Unknown signal")
		return
	}
	valid := false
	for _, k := range kinds {
		valid = valid || k == in.Kind
	}
	if !valid {
		platform.Error(w, 400, fmt.Sprintf("kind for %s: one of %v", signal, kinds))
		return
	}
	// Without Core add-ons (WeObserveIt) signals stay in PostgreSQL; a
	// store moved down from the full WeManageIt can still go back to it.
	if in.Kind != "postgres" && !m.enginesIncluded() {
		platform.Error(w, 400, enginesNotIncluded())
		return
	}
	if in.Kind == "victoriatraces" && !in.Experimental {
		platform.Error(w, 400, "VictoriaTraces is experimental; confirm with experimental: true")
		return
	}
	if in.Addon != "" && m.Addons != nil {
		for _, a := range m.Addons(r.Context()) {
			if a.ID == in.Addon && a.Installed {
				in.URL, in.AllowPrivate = a.URL, true
			}
		}
	}
	if in.Kind != "postgres" {
		if err := guard.ValidURL(in.URL); err != nil {
			platform.Error(w, 400, "url: "+err.Error())
			return
		}
	}
	if !m.stepUp(w, r) {
		return
	}
	b := Backend{Kind: in.Kind, Addon: in.Addon, URL: in.URL, AllowPrivate: in.AllowPrivate, Experimental: in.Experimental}
	if in.Kind == "postgres" {
		b = Backend{Kind: "postgres"}
	}
	// Check the engine answers before switching.
	if in.Kind != "postgres" {
		c := m.engine(b, signal)
		c.token = in.Token
		health := map[string]string{"victoriametrics": "/health", "victorialogs": "/health", "jaeger": "/", "victoriatraces": "/health"}[in.Kind]
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		_, err := c.do(ctx, "GET", health, nil, nil, "")
		cancel()
		if err != nil {
			platform.Error(w, 400, "The engine did not answer: "+err.Error())
			return
		}
	}
	s := m.Current()
	if in.Migrate && in.Kind != "postgres" {
		b.Migration = "copying"
	}
	switch signal {
	case "metrics":
		s.Backends.Metrics = b
	case "logs":
		s.Backends.Logs = b
	default:
		s.Backends.Traces = b
	}
	b.HasToken = in.Token != ""
	if in.Token != "" {
		sealed := m.Vault.SealFor(enginePurpose, signal, in.Token)
		_, _ = m.DB.Exec(r.Context(), `UPDATE obs_settings SET value = jsonb_set(value, ARRAY['engineTokens', $1::text], to_jsonb($2::text), true)`, signal, sealed)
	}
	if err := m.saveSettings(r.Context(), s, s.Version); err != nil {
		platform.Error(w, 409, "The settings changed elsewhere; reload and try again")
		return
	}
	m.audit(r, "observability.storage.backend", "observability:"+signal, "success", map[string]any{"kind": in.Kind, "addon": in.Addon, "migrate": in.Migrate, "experimental": in.Experimental})
	if b.Migration == "copying" {
		go m.migrateHistory(context.Background(), signal)
	}
	platform.JSON(w, 200, m.Current().Backends)
}

// migrateHistory copies Postgres history to a new engine, then switches
// reads (dual-write continues until the copy is verified).
func (m *Module) migrateHistory(ctx context.Context, signal string) {
	s := m.Current()
	ret := s.StoreRetention()
	now := time.Now()
	var err error
	m.progress(signal, "Starting")
	switch signal {
	case "metrics":
		err = m.copyMetrics(ctx, now.Add(-ret.Raw), now)
	case "logs":
		err = m.copyLogs(ctx, now.Add(-ret.Logs), now)
	}
	m.progress(signal, "")
	s = m.Current()
	b := backendFor(s.Backends, signal)
	if err != nil {
		b.Migration = "failed: " + guard.Scrub(err.Error())
	} else {
		b.Migration = "done"
	}
	switch signal {
	case "metrics":
		s.Backends.Metrics = b
	case "logs":
		s.Backends.Logs = b
	default:
		s.Backends.Traces = b
	}
	_ = m.saveSettings(ctx, s, s.Version)
}

func (m *Module) copyMetrics(ctx context.Context, from, to time.Time) error {
	m.mu.Lock()
	vm := m.writer.metrics
	m.mu.Unlock()
	if vm == nil {
		return fmt.Errorf("the metrics engine is not configured")
	}
	windows := int(to.Sub(from)/(6*time.Hour)) + 1
	done := 0
	for start := from; start.Before(to); start = start.Add(6 * time.Hour) {
		done++
		m.progress("metrics", fmt.Sprintf("Copying %d of %d six-hour windows", done, windows))
		end := start.Add(6 * time.Hour)
		ss, err := m.Store.SelectWith(ctx, start.UnixMilli(), end.UnixMilli(), nil, pgstore.Retention{Raw: 10000 * time.Hour, FiveMin: 10000 * time.Hour, Hour: 10000 * time.Hour}, 0)
		if err != nil {
			return err
		}
		for i := 0; i < len(ss); i += 500 {
			if err := vm.Write(ctx, ss[i:minInt(i+500, len(ss))]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Module) copyLogs(ctx context.Context, from, to time.Time) error {
	m.mu.Lock()
	vl := m.writer.logs
	m.mu.Unlock()
	if vl == nil {
		return fmt.Errorf("the log engine is not configured")
	}
	cursor := ""
	copied := 0
	for {
		page, err := m.Store.Logs(ctx, logql.Request{From: from.UnixNano(), To: to.UnixNano(), Limit: 5000, Forward: true, Cursor: cursor})
		if err != nil {
			return err
		}
		if len(page.Lines) > 0 {
			if err := vl.Write(ctx, page.Lines); err != nil {
				return err
			}
			copied += len(page.Lines)
			m.progress("logs", fmt.Sprintf("Copied %d log lines", copied))
		}
		if page.Cursor == "" {
			return nil
		}
		cursor = page.Cursor
	}
}

// progress records how far a history copy has got (empty when it ends)
// and tells the Storage page, throttled.
func (m *Module) progress(signal, text string) {
	m.mu.Lock()
	if m.migrating == nil {
		m.migrating = map[string]string{}
	}
	if text == "" {
		delete(m.migrating, signal)
	} else {
		m.migrating[signal] = text
	}
	m.mu.Unlock()
	m.publishSoon("/observe/storage")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (m *Module) cardinality(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	type count struct {
		Name   string `json:"name"`
		Series int64  `json:"series"`
	}
	// A label's count is of its distinct values, which the web reads as
	// values; sharing count's "series" left it undefined there.
	type labelCount struct {
		Name   string `json:"name"`
		Values int64  `json:"values"`
	}
	ctx := r.Context()
	metric := r.URL.Query().Get("metric")
	var metrics []count
	var labels []labelCount
	rows, err := m.Store.DB.Query(ctx, `SELECT metric, count(*) FROM obs_series WHERE last_seen > now() - interval '1 hour' AND ($1='' OR metric=$1) GROUP BY 1 ORDER BY 2 DESC LIMIT 50`, metric)
	if err == nil {
		for rows.Next() {
			var c count
			if rows.Scan(&c.Name, &c.Series) == nil {
				metrics = append(metrics, c)
			}
		}
		rows.Close()
	}
	rows, err = m.Store.DB.Query(ctx, `SELECT k, count(DISTINCT v) FROM obs_series, jsonb_each_text(labels) AS l(k, v)
		WHERE last_seen > now() - interval '1 hour' AND ($1='' OR metric=$1) AND k <> '__name__' GROUP BY 1 ORDER BY 2 DESC LIMIT 50`, metric)
	if err == nil {
		for rows.Next() {
			var c labelCount
			if rows.Scan(&c.Name, &c.Values) == nil {
				labels = append(labels, c)
			}
		}
		rows.Close()
	}
	sort.SliceStable(metrics, func(i, j int) bool { return metrics[i].Series > metrics[j].Series })
	platform.JSON(w, 200, map[string]any{"metrics": metrics, "labels": labels})
}

func readAllLimited(r *http.Request, max int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r.Body, max))
}

func nopCloser(b []byte) io.ReadCloser { return io.NopCloser(bytes.NewReader(b)) }
