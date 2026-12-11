package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/ingest"
)

// ScrapeJob is a Prometheus scrape job.
type ScrapeJob struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Scraper     string    `json:"scraper"` // core or agent
	AgentServer string    `json:"agentServer"`
	Targets     []string  `json:"targets"` // host:port
	Discovery   Discovery `json:"discovery"`
	// IntervalS is the job's own interval; 0 follows the instance default,
	// and EffectiveIntervalS is what it scrapes at.
	IntervalS          int `json:"intervalSeconds"`
	EffectiveIntervalS int `json:"effectiveIntervalSeconds"`
	TimeoutS           int `json:"timeoutSeconds"`
	// ActiveSeries counts the job's series seen in the last hour (scrapes
	// Core makes), for the samples-per-second estimate.
	ActiveSeries  int64                  `json:"activeSeries"`
	MetricsPath   string                 `json:"metricsPath"`
	Scheme        string                 `json:"scheme"`
	HonorLabels   bool                   `json:"honorLabels"`
	Relabel       []ingest.RelabelConfig `json:"relabel"`
	MetricRelabel []ingest.RelabelConfig `json:"metricRelabel"`
	Auth          map[string]bool        `json:"auth"` // has-flags: basicPassword, bearerToken
	BasicUser     string                 `json:"basicUser"`
	AllowPrivate  bool                   `json:"allowPrivate"`
	SampleLimit   int                    `json:"sampleLimit"`
	EnvironmentID string                 `json:"environmentId"`
	Enabled       bool                   `json:"enabled"`
	LastScrape    *time.Time             `json:"lastScrape"`
	LastError     string                 `json:"lastError"`
	TargetsUp     int                    `json:"targetsUp"`
	TargetsDown   int                    `json:"targetsDown"`
	Version       int                    `json:"version"`
}

// Discovery finds targets: containers with prometheus.io/scrape labels on
// the agent's server, or a URL returning Prometheus HTTP SD JSON.
type Discovery struct {
	Containers bool   `json:"containers"`
	HTTPSD     string `json:"httpSd"`
}

// ScrapeJobInput creates or replaces a job; empty secrets keep stored ones.
type ScrapeJobInput struct {
	ScrapeJob
	BasicPassword *string `json:"basicPassword"`
	BearerToken   *string `json:"bearerToken"`
}

const scrapePurpose = "observability.scrape"

func (m *Module) loadJobs(ctx context.Context, where string, args ...any) ([]ScrapeJob, []map[string]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text, name, scraper, coalesce(agent_environment::text,''), targets, discovery, interval_s, timeout_s, metrics_path, scheme,
		honor_labels, relabel, metric_relabel, sealed, allow_private, sample_limit, coalesce(environment_id::text,''), enabled, last_scrape, last_error, targets_up, targets_down, version
		FROM obs_scrape_jobs `+where+` ORDER BY name`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var jobs []ScrapeJob
	var seals []map[string]string
	def := m.Current().interval()
	for rows.Next() {
		var j ScrapeJob
		var targets, disc, rel, mrel, sealed []byte
		if err := rows.Scan(&j.ID, &j.Name, &j.Scraper, &j.AgentServer, &targets, &disc, &j.IntervalS, &j.TimeoutS, &j.MetricsPath, &j.Scheme, &j.HonorLabels,
			&rel, &mrel, &sealed, &j.AllowPrivate, &j.SampleLimit, &j.EnvironmentID, &j.Enabled, &j.LastScrape, &j.LastError, &j.TargetsUp, &j.TargetsDown, &j.Version); err != nil {
			return nil, nil, err
		}
		_ = json.Unmarshal(targets, &j.Targets)
		_ = json.Unmarshal(disc, &j.Discovery)
		_ = json.Unmarshal(rel, &j.Relabel)
		_ = json.Unmarshal(mrel, &j.MetricRelabel)
		s := map[string]string{}
		_ = json.Unmarshal(sealed, &s)
		j.Auth = map[string]bool{}
		for k := range s {
			if k != "basicUser" {
				j.Auth[k] = true
			}
		}
		j.BasicUser = s["basicUser"]
		j.EffectiveIntervalS = j.IntervalS
		if j.EffectiveIntervalS <= 0 {
			j.EffectiveIntervalS = def
		}
		if j.TimeoutS > j.EffectiveIntervalS {
			j.TimeoutS = j.EffectiveIntervalS
		}
		jobs = append(jobs, j)
		seals = append(seals, s)
	}
	return jobs, seals, rows.Err()
}

func (m *Module) listScrapeJobs(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	jobs, _, err := m.loadJobs(r.Context(), "")
	if err != nil {
		platform.Error(w, 500, "Scrape jobs could not be read")
		return
	}
	if jobs == nil {
		jobs = []ScrapeJob{}
	}
	series := m.activeSeriesBy(r.Context(), "scrape")
	for i := range jobs {
		jobs[i].ActiveSeries = series[jobs[i].Name]
	}
	platform.JSON(w, 200, jobs)
}

// validJob checks a job; def is the instance's default interval, which an
// interval of 0 follows.
func validJob(in *ScrapeJobInput, def int) string {
	in.Name = strings.TrimSpace(in.Name)
	if !nameRe.MatchString(in.Name) {
		return "name: 1–80 letters, digits, spaces and . _ - ( ) /"
	}
	if in.Scraper != "core" && in.Scraper != "agent" {
		return "scraper: core or agent"
	}
	if in.Scraper == "agent" {
		if _, err := uuid.Parse(in.AgentServer); err != nil {
			return "agentServer: the server whose agent scrapes"
		}
	}
	every := in.IntervalS
	if every == 0 {
		every = def
	}
	if in.TimeoutS == 0 {
		in.TimeoutS = min(10, every)
	}
	if every < 5 || every > 3600 || in.TimeoutS < 1 || in.TimeoutS > every {
		return "intervalSeconds 0 (the default) or 5–3600, and timeoutSeconds 1–interval"
	}
	if in.MetricsPath == "" {
		in.MetricsPath = "/metrics"
	}
	if !strings.HasPrefix(in.MetricsPath, "/") {
		return "metricsPath must start with /"
	}
	if in.Scheme == "" {
		in.Scheme = "http"
	}
	if in.Scheme != "http" && in.Scheme != "https" {
		return "scheme: http or https"
	}
	if len(in.Targets) > 1000 {
		return "targets: at most 1000"
	}
	for _, t := range in.Targets {
		u, err := url.Parse(in.Scheme + "://" + t + in.MetricsPath)
		if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(t, "/?#@") {
			return "targets: host:port entries"
		}
		if in.Scraper == "core" {
			if err := guard.ValidURL(u.String()); err != nil {
				return "targets: " + err.Error()
			}
		}
	}
	if in.Discovery.HTTPSD != "" {
		if err := guard.ValidURL(in.Discovery.HTTPSD); err != nil {
			return "discovery.httpSd: " + err.Error()
		}
	}
	if in.Discovery.Containers && in.Scraper == "core" && in.EnvironmentID == "" {
		return "discovery.containers: choose the Server whose containers are scraped (label data with Server)"
	}
	if in.SampleLimit == 0 {
		in.SampleLimit = 50000
	}
	for _, rc := range append(append([]ingest.RelabelConfig{}, in.Relabel...), in.MetricRelabel...) {
		if err := ingest.ValidateRelabel([]ingest.RelabelConfig{rc}); err != nil {
			return "relabel: " + err.Error()
		}
	}
	return ""
}

func (m *Module) saveJob(w http.ResponseWriter, r *http.Request, id string, old map[string]string, version int) {
	var in ScrapeJobInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := validJob(&in, m.Current().interval()); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if in.Discovery.Containers && !m.serves("containers") {
		platform.Error(w, 400, containerDiscoveryNotIncluded())
		return
	}
	secretChange := (in.BasicPassword != nil && *in.BasicPassword != "") || (in.BearerToken != nil && *in.BearerToken != "")
	if (secretChange || (in.AllowPrivate && old == nil)) && !m.stepUp(w, r) {
		return
	}
	creating := old == nil
	if creating {
		id, old = uuid.NewString(), map[string]string{}
	}
	sealed := map[string]string{}
	for k, v := range old {
		sealed[k] = v
	}
	if in.BasicUser != "" {
		sealed["basicUser"] = in.BasicUser
	} else {
		delete(sealed, "basicUser")
	}
	for name, v := range map[string]*string{"basicPassword": in.BasicPassword, "bearerToken": in.BearerToken} {
		switch {
		case v == nil:
		case *v == "":
		case *v == "-":
			delete(sealed, name)
		default:
			sealed[name] = m.Vault.SealFor(scrapePurpose+"."+name, id, *v)
		}
	}
	targets, _ := json.Marshal(in.Targets)
	disc, _ := json.Marshal(in.Discovery)
	rel, _ := json.Marshal(in.Relabel)
	mrel, _ := json.Marshal(in.MetricRelabel)
	sb, _ := json.Marshal(sealed)
	var err error
	if creating {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO obs_scrape_jobs(id,name,scraper,agent_environment,targets,discovery,interval_s,timeout_s,metrics_path,scheme,honor_labels,
			relabel,metric_relabel,sealed,allow_private,sample_limit,environment_id,enabled) VALUES($1,$2,$3,nullif($4,'')::uuid,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,nullif($17,'')::uuid,$18)`,
			id, in.Name, in.Scraper, in.AgentServer, targets, disc, in.IntervalS, in.TimeoutS, in.MetricsPath, in.Scheme, in.HonorLabels, rel, mrel, sb, in.AllowPrivate, in.SampleLimit, in.EnvironmentID, in.Enabled)
	} else {
		var ok bool
		err = m.DB.QueryRow(r.Context(), `UPDATE obs_scrape_jobs SET name=$2,scraper=$3,agent_environment=nullif($4,'')::uuid,targets=$5,discovery=$6,interval_s=$7,timeout_s=$8,
			metrics_path=$9,scheme=$10,honor_labels=$11,relabel=$12,metric_relabel=$13,sealed=$14,allow_private=$15,sample_limit=$16,environment_id=nullif($17,'')::uuid,
			enabled=$18,version=version+1 WHERE id=$1 AND version=$19 RETURNING true`,
			id, in.Name, in.Scraper, in.AgentServer, targets, disc, in.IntervalS, in.TimeoutS, in.MetricsPath, in.Scheme, in.HonorLabels, rel, mrel, sb, in.AllowPrivate,
			in.SampleLimit, in.EnvironmentID, in.Enabled, version).Scan(&ok)
		if err != nil && notFound(err) {
			platform.Error(w, 409, "The job changed elsewhere; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 400, "The job could not be saved (names are unique)")
		return
	}
	action := "observability.scrape_job.update"
	if creating {
		action = "observability.scrape_job.create"
	}
	m.audit(r, action, "scrape-job:"+id, "success", map[string]any{"name": in.Name, "scraper": in.Scraper, "targets": len(in.Targets), "allowPrivate": in.AllowPrivate, "credentialsChanged": secretChange})
	if in.Scraper == "agent" && m.PushAgentConfig != nil {
		_ = m.PushAgentConfig(r.Context(), in.AgentServer)
	}
	jobs, _, _ := m.loadJobs(r.Context(), `WHERE id=$1`, id)
	status := 200
	if creating {
		status = 201
	}
	if len(jobs) == 1 {
		platform.JSON(w, status, jobs[0])
		return
	}
	platform.JSON(w, status, map[string]string{"id": id})
}

func (m *Module) createScrapeJob(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	m.saveJob(w, r, "", nil, 0)
}

func (m *Module) updateScrapeJob(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	jobs, seals, err := m.loadJobs(r.Context(), `WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || len(jobs) == 0 {
		platform.Error(w, 404, "Scrape job not found")
		return
	}
	var peek struct {
		Version int `json:"version"`
	}
	m.saveJobVersion(w, r, jobs[0].ID, seals[0], &peek)
}

// saveJobVersion reads the version from the body before saving.
func (m *Module) saveJobVersion(w http.ResponseWriter, r *http.Request, id string, seal map[string]string, peek *struct {
	Version int `json:"version"`
}) {
	body, err := readAllLimited(r, 1<<20)
	if err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	_ = json.Unmarshal(body, peek)
	r.Body = nopCloser(body)
	m.saveJob(w, r, id, seal, peek.Version)
}

func (m *Module) deleteScrapeJob(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	ct, err := m.DB.Exec(r.Context(), `DELETE FROM obs_scrape_jobs WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || ct.RowsAffected() == 0 {
		platform.Error(w, 404, "Scrape job not found")
		return
	}
	m.audit(r, "observability.scrape_job.delete", "scrape-job:"+r.PathValue("id"), "success", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// TargetState is one target's last scrape.
type TargetState struct {
	Target   string    `json:"target"`
	Up       bool      `json:"up"`
	Error    string    `json:"error"`
	Samples  int       `json:"samples"`
	Duration float64   `json:"durationSeconds"`
	At       time.Time `json:"at"`
}

var (
	targetMu     sync.Mutex
	targetStates = map[string][]TargetState{}
)

func (m *Module) scrapeTargets(w http.ResponseWriter, r *http.Request) {
	if !m.requireObsAdmin(w, r) {
		return
	}
	targetMu.Lock()
	out := append([]TargetState{}, targetStates[r.PathValue("id")]...)
	targetMu.Unlock()
	platform.JSON(w, 200, out)
}

// agentScrapes lists the scrapes a server's agent runs: each job's
// targets after discovery and target relabelling, in a stable order so the
// settings' digest only changes when they do. It also remembers the labels
// each target's series get when the agent sends them.
func (m *Module) agentScrapes(ctx context.Context, environmentID string) []AgentScrapeJob {
	jobs, _, err := m.loadJobs(ctx, `WHERE enabled AND scraper='agent' AND agent_environment::text=$1`, environmentID)
	if err != nil {
		return nil
	}
	var out []AgentScrapeJob
	states := map[string]agentJobState{}
	for _, j := range jobs {
		st := agentJobState{honor: j.HonorLabels, metric: j.MetricRelabel, targets: map[string]map[string]string{}}
		targets := []string{}
		for _, rt := range m.resolveTargets(ctx, j) {
			t := agentTarget(j, rt)
			if _, dup := st.targets[t]; dup {
				continue
			}
			st.targets[t] = rt.Labels
			targets = append(targets, t)
		}
		sort.Strings(targets)
		if len(targets) > maxAgentTargets {
			targets = targets[:maxAgentTargets]
		}
		states[j.Name] = st
		out = append(out, AgentScrapeJob{Job: j.Name, Targets: targets, Path: j.MetricsPath, Scheme: j.Scheme, Interval: j.EffectiveIntervalS})
	}
	rememberAgentTargets(environmentID, states)
	return out
}

// maxAgentTargets is what an agent accepts for one job.
const maxAgentTargets = 100

// scrapeLoop runs Core-side scrape jobs on the active Core.
func (m *Module) scrapeLoop(ctx context.Context) {
	// next is each job's next scrape. It advances by the interval, not from
	// when the one-second tick noticed it, so a 5 s job scrapes every 5 s
	// rather than drifting towards 6.
	next := map[string]time.Time{}
	var loaded time.Time
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !m.Current().Enabled {
			continue
		}
		now := time.Now()
		if due := nextDue(next); due.After(now) && now.Sub(loaded) < time.Second {
			continue
		}
		jobs, seals, err := m.loadJobs(ctx, `WHERE enabled AND scraper='core'`)
		loaded = now
		if err != nil {
			continue
		}
		present := make(map[string]bool, len(jobs))
		for _, j := range jobs {
			present[j.ID] = true
		}
		for id := range next {
			if !present[id] {
				delete(next, id) // deleted or disabled
			}
		}
		for i, j := range jobs {
			every := time.Duration(j.EffectiveIntervalS) * time.Second
			at, seen := next[j.ID]
			if seen && now.Before(at) {
				continue
			}
			if !seen || now.Sub(at) > every {
				at = now // first run, or far behind: start again from now
			}
			next[j.ID] = at.Add(every)
			go m.scrapeJob(ctx, j, seals[i])
		}
	}
}

// nextDue is the soonest next scrape, or far ahead when none is planned
// (the job list is then read again each second).
func nextDue(next map[string]time.Time) time.Time {
	soonest := time.Now().Add(time.Hour)
	for _, at := range next {
		if at.Before(soonest) {
			soonest = at
		}
	}
	return soonest
}

func (m *Module) scrapeJob(ctx context.Context, j ScrapeJob, sealed map[string]string) {
	open := func(name string) string {
		v, ok := sealed[name]
		if !ok {
			return ""
		}
		plain, _, err := m.Vault.OpenFor(scrapePurpose+"."+name, j.ID, v)
		if err != nil {
			return ""
		}
		return plain
	}
	client := guard.Client(guard.Options{AllowPrivate: j.AllowPrivate, Timeout: time.Duration(j.TimeoutS) * time.Second})
	var states []TargetState
	up, down := 0, 0
	for _, rt := range m.resolveTargets(ctx, j) {
		target := rt.Labels["instance"]
		tctx, cancel := context.WithTimeout(ctx, time.Duration(j.TimeoutS)*time.Second)
		b, rep, err := (&ingest.Scraper{}).Scrape(tctx, client, ingest.Target{
			URL: rt.URL(), Instance: target, Labels: rt.Labels, Timeout: time.Duration(j.TimeoutS) * time.Second,
			BasicAuthUser: sealed["basicUser"], BasicAuthPassword: open("basicPassword"), BearerToken: open("bearerToken"),
			HonorLabels: j.HonorLabels, MetricRelabel: j.MetricRelabel, SampleLimit: j.SampleLimit,
		})
		cancel()
		st := TargetState{Target: target, Up: err == nil, Samples: rep.SamplesPostRelabel, Duration: rep.Duration.Seconds(), At: time.Now()}
		if err != nil {
			st.Error = guard.Scrub(err.Error())
			down++
		} else {
			up++
		}
		states = append(states, st)
		// up and the scrape series are written even when the scrape failed.
		wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
		_ = m.write(wctx, ingest.Sender{Environment: j.EnvironmentID, Source: "scrape:" + j.Name}, b)
		wcancel()
	}
	targetMu.Lock()
	changed := !sameTargets(targetStates[j.ID], states)
	targetStates[j.ID] = states
	targetMu.Unlock()
	if changed {
		// The job list counts targets up and down; Targets lists them.
		defer m.publishSoon("/observe/scrape-jobs/" + j.ID)
	}
	errText := ""
	if down > 0 && len(states) > 0 {
		for _, s := range states {
			if s.Error != "" {
				errText = s.Target + ": " + s.Error
				break
			}
		}
	}
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = m.DB.Exec(c, `UPDATE obs_scrape_jobs SET last_scrape=now(), last_error=$2, targets_up=$3, targets_down=$4 WHERE id::text=$1`, j.ID, errText, up, down)
}

// sdTarget is one target from HTTP service discovery with its group's labels.
type sdTarget struct {
	target string
	labels map[string]string
}

// sameTargets reports whether two scrapes found the same targets in the
// same health, so a steady job publishes nothing.
func sameTargets(a, b []TargetState) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Target != b[i].Target || a[i].Up != b[i].Up || a[i].Error != b[i].Error {
			return false
		}
	}
	return true
}

// httpSD reads Prometheus HTTP service discovery: [{targets:[...], labels:{}}].
// The group's labels (including __meta_* ones) go into target relabelling.
func httpSD(ctx context.Context, client *http.Client, u string) []sdTarget {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := guard.ReadLimited(resp.Body, 4<<20)
	if err != nil {
		return nil
	}
	var groups []struct {
		Targets []string          `json:"targets"`
		Labels  map[string]string `json:"labels"`
	}
	if json.Unmarshal(body, &groups) != nil {
		return nil
	}
	var out []sdTarget
	for _, g := range groups {
		for _, t := range g.Targets {
			if !strings.ContainsAny(t, "/?#@ ") && t != "" && len(out) < maxTargets {
				out = append(out, sdTarget{t, g.Labels})
			}
		}
	}
	return out
}
