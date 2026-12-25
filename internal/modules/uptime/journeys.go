package uptime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
	"wemanageit/internal/sharedvalues"
)

// Journeys are monitors whose check is a list of steps (internal/probe).
// Beats, state, alerts, statistics and status pages treat them like any
// other monitor; this file keeps what each step of a run did, and guards
// what a journey is given to run with.

const schemaJourneys = `CREATE TABLE uptime_journey_runs(id uuid PRIMARY KEY,monitor_id uuid NOT NULL REFERENCES uptime_monitors(id) ON DELETE CASCADE,
 at timestamptz NOT NULL,vantage text NOT NULL DEFAULT 'core',up boolean NOT NULL,latency_ms integer NOT NULL DEFAULT 0,message text NOT NULL DEFAULT '',
 late boolean NOT NULL DEFAULT false,detail jsonb NOT NULL,screenshot text NOT NULL DEFAULT '',screenshot_until timestamptz);
CREATE INDEX uptime_journey_runs_monitor ON uptime_journey_runs(monitor_id,at DESC);
CREATE INDEX uptime_journey_runs_vantage ON uptime_journey_runs(monitor_id,vantage,at DESC);
CREATE INDEX uptime_journey_runs_time ON uptime_journey_runs(at);
ALTER TABLE uptime_settings ADD COLUMN journey_passed_days integer NOT NULL DEFAULT 3,ADD COLUMN journey_failed_days integer NOT NULL DEFAULT 30;`

// journeySecrets is the sealed path of a journey's own secrets.
const journeySecrets = "journey.secrets"

// Shortest intervals: a journey costs more than one request, on both ends.
const (
	journeyInterval        = 60
	browserJourneyInterval = 300
	// journeyDetailMax bounds what one run keeps.
	journeyDetailMax = 128 << 10
	// screenshotDays is how long a picture is kept unless the journey says.
	screenshotDays = 7
)

func isJourney(typ string) bool {
	return typ == probe.TypeJourney || typ == probe.TypeBrowserJourney
}

// checkJourney adds the rules a journey monitor has beyond its steps.
func checkJourney(in *MonitorInput, ps *probe.Spec) error {
	least := journeyInterval
	if in.Type == probe.TypeBrowserJourney {
		least = browserJourneyInterval
	}
	if in.IntervalSeconds < least {
		return fmt.Errorf("Run this journey every %s or less often", words(time.Duration(least)*time.Second))
	}
	if in.RetryIntervalSeconds < journeyInterval {
		return errors.New("Retry a journey after 1 minute or later")
	}
	if v := in.Vantage; v != nil && in.Type == probe.TypeBrowserJourney && v.Where != "" && v.Where != WhereCore && ps.RemoteBrowser == "" {
		return errors.New("Agents run a browser journey through a browser runner: enter its address")
	}
	return nil
}

// keepJourneySecrets fills the secrets an update names without a value from
// the stored ones. Those it does not name are gone.
func keepJourneySecrets(given, stored map[string]any) error {
	next, ok := given[journeySecrets].(map[string]any)
	if !ok {
		return nil
	}
	old, _ := stored[journeySecrets].(map[string]any)
	for name, v := range next {
		if v != "" && v != nil {
			continue
		}
		kept, ok := old[name]
		if !ok {
			return fmt.Errorf("Enter the secret %s", name)
		}
		next[name] = kept
	}
	return nil
}

// journeyOf reads the journey of a spec.
func journeyOf(spec map[string]any) *probe.Journey {
	b, _ := json.Marshal(spec["journey"])
	var j probe.Journey
	if json.Unmarshal(b, &j) != nil {
		return nil
	}
	return &j
}

// journeyKept lists the stored secrets an update would send to a host, or
// type into a browser, they were not entered for. moved says that the way
// there changed already.
func journeyKept(old, next, given, stored map[string]any, cleared []string, moved bool) []string {
	a, b := journeyOf(old), journeyOf(next)
	if a == nil || b == nil {
		return nil
	}
	for _, h := range b.AllowedHosts() {
		moved = moved || !a.Reaches(h)
	}
	// Without TLS is another place too.
	plain := func(j *probe.Journey) map[string]bool {
		out := map[string]bool{}
		for _, st := range j.Steps {
			if u := strings.ToLower(strings.TrimSpace(st.URL)); strings.HasPrefix(u, "http://") {
				host, _, _ := strings.Cut(u[len("http://"):], "/")
				out[host] = true
			}
		}
		return out
	}
	was := plain(a)
	for h := range plain(b) {
		moved = moved || !was[h]
	}
	if v, ok := given["remoteBrowser"]; ok && v != stored["remoteBrowser"] {
		moved = true
	}
	if !moved {
		return nil
	}
	kept := []string{}
	for k, v := range stored {
		if k == "remoteBrowser" || slices.Contains(cleared, k) {
			continue
		}
		if k != journeySecrets {
			if _, ok := given[k]; !ok {
				kept = append(kept, k)
			}
			continue
		}
		names, _ := v.(map[string]any)
		entered, all := given[k].(map[string]any)
		for name := range names {
			if x, named := entered[name]; !all || named && (x == "" || x == nil) {
				kept = append(kept, name)
			}
		}
	}
	slices.Sort(kept)
	return kept
}

// ownJourney records as whom each Credential of a journey is read: the
// person who last changed the journey, who must be able to use it. A save
// that leaves the journey as it was keeps that person.
func (m *Module) ownJourney(ctx context.Context, user string, in *MonitorInput, before *Monitor) error {
	if !isJourney(in.Type) || len(in.Spec) == 0 {
		return nil
	}
	spec := map[string]any{}
	if json.Unmarshal(in.Spec, &spec) != nil {
		return nil // validate reports it
	}
	j, _ := spec["journey"].(map[string]any)
	list, _ := j["credentials"].([]any)
	if len(list) == 0 {
		return nil
	}
	same := false
	if before != nil && before.Type == in.Type && reflect.DeepEqual(before.ProxyID, in.ProxyID) {
		same = sameJourney(before.Spec, in.Spec)
	}
	if same {
		old := map[string]any{}
		_ = json.Unmarshal(before.Spec, &old)
		j["credentials"] = old["journey"].(map[string]any)["credentials"]
	} else {
		if m.Credential == nil {
			return errors.New("This app has no Credentials store: enter the secret itself")
		}
		for _, x := range list {
			c, ok := x.(map[string]any)
			if !ok {
				return errors.New("The journey's Credentials are not valid")
			}
			c["userId"] = user
			b, _ := json.Marshal(c)
			var ref probe.JourneyCredential
			if json.Unmarshal(b, &ref) != nil {
				return errors.New("The journey's Credentials are not valid")
			}
			if _, err := m.Credential(sharedvalues.Checking(ctx), ref); err != nil {
				return fmt.Errorf("The Credential for %s: %w", ref.Name, err)
			}
		}
	}
	b, err := json.Marshal(spec)
	in.Spec = b
	return err
}

// sameJourney reports whether two specs check the same thing. Secrets given
// anew, and whom Credentials are read as, do not count; another browser
// does.
func sameJourney(a, b json.RawMessage) bool {
	bare := func(raw json.RawMessage) (map[string]any, bool) {
		spec := map[string]any{}
		if json.Unmarshal(raw, &spec) != nil {
			return nil, false
		}
		given := splitSecrets(spec)
		delete(spec, "type")
		delete(spec, "timeoutMs")
		if j, ok := spec["journey"].(map[string]any); ok {
			list, _ := j["credentials"].([]any)
			for _, x := range list {
				if c, ok := x.(map[string]any); ok {
					delete(c, "userId")
				}
			}
		}
		_, browser := given["remoteBrowser"]
		return spec, !browser
	}
	x, ok := bare(a)
	y, ok2 := bare(b)
	return ok && ok2 && reflect.DeepEqual(x, y)
}

// journeyPlace is what a journey's Credentials are read for: the monitor,
// and the agent they go to, if not Core.
type journeyPlace struct{ id, name, agent, agentName string }

// consumer is the journey as something that is given secrets. Its steps,
// hosts, proxy and browser decide where they go. Of its own secrets only
// the names count, since the print is stored.
func (p journeyPlace) consumer(s *probe.Spec, user string) sharedvalues.Consumer {
	j := *s.Journey
	names := slices.Sorted(maps.Keys(j.Secrets))
	j.Secrets, j.Credentials = nil, slices.Clone(j.Credentials)
	for i := range j.Credentials {
		j.Credentials[i].User = ""
	}
	proxy := ""
	if s.Proxy != nil {
		proxy = fmt.Sprintf("%s://%s:%d", s.Proxy.Protocol, s.Proxy.Host, s.Proxy.Port)
	}
	browser := s.RemoteBrowser
	if u, err := url.Parse(browser); err == nil {
		browser = u.Scheme + "://" + u.Host
	}
	c := sharedvalues.Consumer{Kind: "monitor", ID: p.id, Name: p.name, User: platform.User{ID: user},
		Print: sharedvalues.Print(s.Type, j, names, proxy, browser, s.IgnoreTLS, s.AllowMetadata, p.agent)}
	if c.ID == "" {
		c.ID = "test"
	}
	if p.agent != "" {
		c.ID, c.Name = c.ID+"/"+p.agent, c.Name+" on "+p.agentName
	}
	return c
}

// fillJourney reads a journey's Credentials into its secrets, just before
// it runs or goes to an agent.
func (m *Module) fillJourney(ctx context.Context, s *probe.Spec, p journeyPlace) error {
	if s.Journey == nil || len(s.Journey.Credentials) == 0 {
		return nil
	}
	j := *s.Journey
	secrets := map[string]string{}
	for k, v := range j.Secrets {
		secrets[k] = v
	}
	for _, c := range j.Credentials {
		if m.Credential == nil {
			return errors.New("there is no Credentials store")
		}
		v, err := m.Credential(sharedvalues.WithConsumer(ctx, p.consumer(s, c.User)), c)
		if sharedvalues.Waiting(err) {
			// Whoever may read the monitor sees this: no name of the secret.
			return fmt.Errorf("another administrator has to agree before this journey gets the Credential for %s", c.Name)
		}
		if err != nil {
			slog.WarnContext(ctx, "Uptime: a journey's Credential could not be read", "secret", c.Name, "error", err)
			return fmt.Errorf("the Credential for %s cannot be read", c.Name)
		}
		secrets[c.Name] = v
	}
	j.Secrets, j.Credentials = secrets, nil
	s.Journey = &j
	return nil
}

// JourneyRun is one run of a journey.
type JourneyRun struct {
	ID string    `json:"id"`
	At time.Time `json:"at"`
	// Vantage is where it ran: core or a server's ID, with its name.
	Vantage     string `json:"vantage"`
	VantageName string `json:"vantageName"`
	Up          bool   `json:"up"`
	LatencyMs   int    `json:"latencyMs"`
	Message     string `json:"message"`
	// Late marks a run an agent reported after Core was unreachable.
	Late  bool               `json:"late"`
	Steps []probe.StepResult `json:"steps"`
	// Screenshot says whether a picture of the failed page is kept.
	Screenshot bool `json:"screenshot"`
	// Requests, Console and Blocked come with a single browser run.
	Requests []probe.PageRequest `json:"requests,omitempty"`
	Console  []string            `json:"console,omitempty"`
	Blocked  []string            `json:"blocked,omitempty"`
}

// JourneyRuns are a journey's latest run from each vantage point, and its
// runs, newest first.
type JourneyRuns struct {
	Latest []JourneyRun `json:"latest"`
	Runs   []JourneyRun `json:"runs"`
}

// boundJourney cuts a run's detail to size: an agent's report is not taken
// at its word.
func boundJourney(j *probe.JourneyResult) []byte {
	cut := func(s string, n int) string {
		return truncate(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "?"), n)
	}
	out := probe.JourneyResult{Steps: slices.Clone(j.Steps[:min(len(j.Steps), 30)]), Requests: slices.Clone(j.Requests[:min(len(j.Requests), 40)])}
	for i := range out.Steps {
		st := &out.Steps[i]
		st.Name, st.Message = cut(st.Name, 330), cut(st.Message, 1200)
		if !slices.Contains([]string{"passed", "failed", "skipped"}, st.State) {
			st.State = "skipped"
		}
	}
	for i := range out.Requests {
		q := &out.Requests[i]
		q.Method, q.URL, q.Type, q.Error = cut(q.Method, 20), cut(q.URL, 400), cut(q.Type, 30), cut(q.Error, 200)
	}
	for _, s := range j.Console[:min(len(j.Console), 20)] {
		out.Console = append(out.Console, cut(s, 1200))
	}
	for _, s := range j.Blocked[:min(len(j.Blocked), 20)] {
		out.Blocked = append(out.Blocked, cut(s, 300))
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > journeyDetailMax {
		b, _ = json.Marshal(probe.JourneyResult{Steps: out.Steps})
	}
	return b
}

// storeRun keeps a run. days is how long its picture stays.
func (m *Module) storeRun(ctx context.Context, monitor, vantage string, at time.Time, late bool, r *probe.Result, days int) {
	if r.Journey == nil {
		return
	}
	shot, until := "", (*time.Time)(nil)
	if len(r.Screenshot) > 0 {
		if days <= 0 {
			days = screenshotDays
		}
		t := at.AddDate(0, 0, days)
		shot, until = m.Vault.Seal(string(r.Screenshot)), &t
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO uptime_journey_runs(id,monitor_id,at,vantage,up,latency_ms,message,late,detail,screenshot,screenshot_until)
 SELECT $1,m.id,$3,$4,$5,$6,$7,$8,$9,$10,$11 FROM uptime_monitors m WHERE m.id::text=$2 AND m.type=ANY($12)`,
		platform.ID(), monitor, at, vantage, r.Up, int(r.Latency/time.Millisecond), truncate(r.Message, 500), late, boundJourney(r.Journey), shot, until,
		[]string{probe.TypeJourney, probe.TypeBrowserJourney}); err != nil && ctx.Err() == nil {
		slog.ErrorContext(ctx, "Uptime: a journey's run was not stored", "monitor_id", monitor, "error", err)
	}
}

const runColumns = `r.id::text,r.at,r.vantage,COALESCE(e.name,''),r.up,r.latency_ms,r.message,r.late,r.detail,r.screenshot<>'' FROM uptime_journey_runs r
 LEFT JOIN environments e ON e.id::text=r.vantage`

func (m *Module) scanRun(row pgx.CollectableRow) (JourneyRun, error) {
	var run JourneyRun
	var detail []byte
	if err := row.Scan(&run.ID, &run.At, &run.Vantage, &run.VantageName, &run.Up, &run.LatencyMs, &run.Message, &run.Late, &detail, &run.Screenshot); err != nil {
		return run, err
	}
	var j probe.JourneyResult
	err := json.Unmarshal(detail, &j)
	run.Steps, run.Requests, run.Console, run.Blocked = j.Steps, j.Requests, j.Console, j.Blocked
	if run.Steps == nil {
		run.Steps = []probe.StepResult{}
	}
	switch {
	case run.Vantage == "core":
		run.VantageName = "WeManageIt"
	case run.VantageName == "":
		run.VantageName = m.agentName(run.Vantage)
	}
	return run, err
}

// hideRuns is hidePoints for runs.
func hideRuns(reach platform.Reach, lists ...[]JourneyRun) {
	if platform.Everything(reach) {
		return
	}
	names := map[string]string{}
	for _, list := range lists {
		for i := range list {
			v := list[i].Vantage
			if v == "core" || reach("server", v) {
				continue
			}
			if names[v] == "" {
				names[v] = fmt.Sprintf("hidden-%d", len(names)+1)
			}
			list[i].Vantage, list[i].VantageName = names[v], "Another server"
		}
	}
}

func (m *Module) journeyRuns(w http.ResponseWriter, r *http.Request) {
	id, q := r.PathValue("id"), r.URL.Query()
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Monitor not found")
		return
	}
	limit := 30
	if v, err := strconv.Atoi(q.Get("limit")); err == nil && v >= 1 && v <= 100 {
		limit = v
	}
	before := m.now().Add(time.Hour)
	if raw := q.Get("before"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			platform.Error(w, 400, "before is an RFC 3339 time")
			return
		}
		before = t
	}
	state, vantage := q.Get("state"), q.Get("vantage")
	if state != "" && state != "passed" && state != "failed" {
		platform.Error(w, 400, "state is passed or failed")
		return
	}
	out := JourneyRuns{}
	rows, err := m.DB.Query(r.Context(), `SELECT DISTINCT ON (r.vantage) `+runColumns+` WHERE r.monitor_id=$1 AND r.at>$2 ORDER BY r.vantage,r.at DESC`, id, m.now().AddDate(0, 0, -7))
	if err == nil {
		out.Latest, err = pgx.CollectRows(rows, m.scanRun)
	}
	if err == nil {
		rows, err = m.DB.Query(r.Context(), `SELECT `+runColumns+` WHERE r.monitor_id=$1 AND r.at<$2 AND ($3='' OR r.up=($3='passed')) AND ($4='' OR r.vantage=$4) ORDER BY r.at DESC LIMIT $5`,
			id, before, state, vantage, limit)
	}
	if err == nil {
		out.Runs, err = pgx.CollectRows(rows, m.scanRun)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the runs")
		return
	}
	for _, list := range [][]JourneyRun{out.Latest, out.Runs} {
		for i := range list {
			list[i].Requests, list[i].Console, list[i].Blocked = nil, nil, nil
		}
	}
	hideRuns(platform.Reaching(r, "read"), out.Latest, out.Runs)
	platform.JSON(w, 200, out)
}

func (m *Module) journeyRun(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+runColumns+` WHERE r.monitor_id::text=$1 AND r.id::text=$2`, r.PathValue("id"), r.PathValue("run"))
	if err != nil {
		platform.Error(w, 500, "Could not load the run")
		return
	}
	run, err := pgx.CollectExactlyOneRow(rows, m.scanRun)
	if err != nil {
		platform.Error(w, 404, "Run not found")
		return
	}
	list := []JourneyRun{run}
	hideRuns(platform.Reaching(r, "read"), list)
	platform.JSON(w, 200, list[0])
}

// journeyScreenshot is the picture of a failed run. It shows what the
// journey's own account saw, so it takes the right to change the monitor.
func (m *Module) journeyScreenshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !platform.Reaching(r, "write")("uptime-monitor", id) {
		platform.Error(w, 403, "You need write permission on this monitor to see its screenshots")
		return
	}
	var sealed string
	if m.DB.QueryRow(r.Context(), `SELECT screenshot FROM uptime_journey_runs WHERE monitor_id::text=$1 AND id::text=$2 AND (screenshot_until IS NULL OR screenshot_until>$3)`,
		id, r.PathValue("run"), m.now()).Scan(&sealed) != nil || sealed == "" {
		platform.Error(w, 404, "No screenshot")
		return
	}
	shot, err := m.Vault.Open(sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read the screenshot")
		return
	}
	platform.Audit(m.DB, r, "uptime.journey.screenshot", "uptime-monitor:"+id, "success")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = w.Write([]byte(shot))
}

// JourneyTest runs a journey once without saving it. MonitorID names the
// saved monitor whose stored secrets it may use.
type JourneyTest struct {
	MonitorID    string          `json:"monitorId"`
	Type         string          `json:"type"`
	Spec         json.RawMessage `json:"spec"`
	ProxyID      *string         `json:"proxyId"`
	ClearSecrets []string        `json:"clearSecrets"`
}

// JourneyTestResult is what a test run did. Screenshot is a JPEG as
// base64, when the journey asks for one and failed.
type JourneyTestResult struct {
	JourneyRun
	Image string `json:"image,omitempty"`
}

func (m *Module) testJourney(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in JourneyTest
	if !platform.Decode(w, r, &in) {
		return
	}
	if !isJourney(in.Type) {
		platform.Error(w, 400, "Only journeys can be tested")
		return
	}
	ctx := r.Context()
	stored := map[string]any{}
	var before *Monitor
	if in.MonitorID != "" {
		mon, err := m.one(ctx, in.MonitorID)
		if err != nil || !platform.Reaching(r, "write")("uptime-monitor", in.MonitorID) {
			platform.Error(w, 404, "Monitor not found")
			return
		}
		var sealed string
		if err = m.DB.QueryRow(ctx, `SELECT secrets FROM uptime_monitors WHERE id=$1`, mon.ID).Scan(&sealed); err == nil {
			stored, err = m.openSecrets(sealed)
		}
		if err != nil {
			platform.Error(w, 500, "Could not read the monitor's secrets")
			return
		}
		before = &mon
	}
	input := MonitorInput{Name: "Test", Type: in.Type, Spec: in.Spec, IntervalSeconds: browserJourneyInterval, ProxyID: in.ProxyID, ClearSecrets: in.ClearSecrets}
	if err := m.ownJourney(ctx, platform.CurrentUser(r).ID, &input, before); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if before != nil {
		if kept := keptAcrossHosts(before.Spec, before.ProxyID, &input, stored); len(kept) > 0 {
			platform.Error(w, 400, "The journey now reaches another host or uses another proxy, so its saved secrets are not sent there: re-enter or clear "+strings.Join(kept, ", "))
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not test the journey")
		return
	}
	spec, secrets, err := m.validate(ctx, tx, "", &input, stored)
	_ = tx.Rollback(ctx)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	mergeSecrets(spec, secrets)
	if p, ok := m.proxyOf(ctx, input.ProxyID); ok {
		spec["proxy"] = p
	}
	spec["type"] = in.Type
	var ps probe.Spec
	b, _ := json.Marshal(spec)
	if err := json.Unmarshal(b, &ps); err != nil {
		platform.Error(w, 400, "The journey's settings are not valid")
		return
	}
	place := journeyPlace{name: "Test of a journey"}
	if before != nil {
		place = journeyPlace{id: before.ID, name: before.Name}
	}
	if err := m.fillJourney(ctx, &ps, place); err != nil {
		platform.Error(w, 400, sentence(err.Error()))
		return
	}
	slot := m.sched.kinds[in.Type]
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	default:
		platform.Error(w, 429, "Other journeys are running; try again in a moment")
		return
	}
	target := "uptime-journey-test"
	if before != nil {
		target = "uptime-monitor:" + before.ID
	}
	platform.Audit(m.DB, r, "uptime.journey.test", target, "success")
	env := m.Env
	at := m.now()
	res := probe.Run(ctx, &ps, &env)
	run := JourneyRun{At: at, Vantage: "core", VantageName: "WeManageIt", Up: res.Up, LatencyMs: int(res.Latency / time.Millisecond), Message: res.Message, Steps: []probe.StepResult{}, Screenshot: len(res.Screenshot) > 0}
	if res.Journey != nil {
		run.Steps, run.Requests, run.Console, run.Blocked = res.Journey.Steps, res.Journey.Requests, res.Journey.Console, res.Journey.Blocked
	}
	platform.JSON(w, 200, JourneyTestResult{JourneyRun: run, Image: base64.StdEncoding.EncodeToString(res.Screenshot)})
}

// proxyOf is a stored proxy with its password.
func (m *Module) proxyOf(ctx context.Context, id *string) (probe.Proxy, bool) {
	var p probe.Proxy
	if id == nil {
		return p, false
	}
	var password string
	if err := m.DB.QueryRow(ctx, `SELECT protocol,host,port,username,password FROM uptime_proxies WHERE id::text=$1`, *id).
		Scan(&p.Protocol, &p.Host, &p.Port, &p.Username, &password); err != nil {
		return p, false
	}
	if password != "" {
		p.Password, _ = m.Vault.Open(password)
	}
	return p, true
}

func sentence(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r)) + s[n:]
}
