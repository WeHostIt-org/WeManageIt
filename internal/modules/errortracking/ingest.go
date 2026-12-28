package errortracking

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

const (
	// perAddress is the most requests of one address in a minute.
	perAddress = 600
	// keptADay is how many events of one issue are kept in a day; the rest
	// only count.
	keptADay = 100
	// spikeFrom is the number of events in an hour that is never a spike,
	// and spikeTimes how many times the usual number is.
	spikeFrom  = 1000
	spikeTimes = 10
)

// cors lets any page read the answer: which websites may send is decided by
// the project. Credentials are never allowed.
func cors(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Retry-After, X-Sentry-Error, X-Sentry-Rate-Limits")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("Cache-Control", "no-store")
}

func preflight(w http.ResponseWriter, _ *http.Request) {
	cors(w)
	w.Header().Set("Access-Control-Allow-Methods", "POST")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Encoding, X-Sentry-Auth")
	w.Header().Set("Access-Control-Max-Age", "3600")
	w.WriteHeader(http.StatusNoContent)
}

// refuse answers in the way client libraries understand.
func refuse(w http.ResponseWriter, status int, why string) {
	w.Header().Set("X-Sentry-Error", why)
	platform.Error(w, status, why)
}

// later tells a client library to stop sending for a while.
func later(w http.ResponseWriter, wait time.Duration, why string) {
	s := strconv.Itoa(max(1, int(wait.Seconds())))
	w.Header().Set("Retry-After", s)
	w.Header().Set("X-Sentry-Rate-Limits", s+"::project")
	refuse(w, http.StatusTooManyRequests, why)
}

// sentKey is the project key a request names: in its header, or in its
// address, which browsers use.
func sentKey(r *http.Request) string {
	h := r.Header.Get("X-Sentry-Auth")
	if h == "" {
		h = r.Header.Get("Authorization")
	}
	if rest, ok := strings.CutPrefix(h, "Sentry "); ok {
		for _, f := range strings.Split(rest, ",") {
			if k, v, _ := strings.Cut(strings.TrimSpace(f), "="); k == "sentry_key" && v != "" {
				return v
			}
		}
	}
	return r.URL.Query().Get("sentry_key")
}

// known is a project as ingestion needs it, kept for a few seconds.
type known struct {
	Project
	secret []byte
	scrub  scrubber
	at     time.Time
}

const cacheFor = 10 * time.Second

func (m *Module) byKey(ctx context.Context, key string) (*known, error) {
	if len(key) != 32 {
		return nil, nil
	}
	d := digest(key)
	if v, ok := m.projects.Load(d); ok && m.now().Sub(v.(*known).at) < cacheFor {
		return v.(*known), nil
	}
	m.projects.Delete(d)
	list, err := m.list(ctx, `p.enabled AND p.id=(SELECT k.project_id FROM error_keys k WHERE k.digest=$1 AND k.enabled)`, d)
	if err != nil || len(list) != 1 {
		return nil, err
	}
	p := list[0]
	if p.tenant != tenant.Platform && m.TenantOpen != nil && !m.TenantOpen(ctx, p.tenant) {
		return nil, nil
	}
	secret, err := m.Vault.OpenBytesFor("errors.salt", p.ID, p.salt)
	if err != nil {
		return nil, err
	}
	k := &known{Project: p, secret: secret, scrub: newScrubber(p.Privacy), at: m.now()}
	m.projects.Store(d, k)
	return k, nil
}

// allows says whether a website's pages may send errors.
func (p Project) allows(origin string) bool {
	origin = strings.ToLower(origin)
	for _, o := range p.Origins {
		if o == "*" || o == origin {
			return true
		}
		if scheme, host, ok := strings.Cut(o, "://*."); ok {
			if s, h, ok := strings.Cut(origin, "://"); ok && s == scheme && strings.HasSuffix(h, "."+host) {
				return true
			}
		}
	}
	return false
}

// ingest takes what a client library sends.
func (m *Module) ingest(end string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cors(w)
		now := m.now()
		if !m.rate.Address("a:", platform.ClientIP(r), perAddress, now) {
			later(w, time.Minute, "Too many requests")
			return
		}
		ctx := tenant.AsPlatform(r.Context())
		p, err := m.byKey(ctx, sentKey(r))
		if err != nil {
			refuse(w, http.StatusServiceUnavailable, "Try again shortly")
			return
		}
		if p == nil || r.PathValue("project") != strconv.FormatInt(p.Number, 10) {
			refuse(w, http.StatusForbidden, "Unknown project or key")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !p.allows(origin) {
			m.refused(ctx, p, "A page of "+line(origin, 200)+" sent an error, and it is not one of the project's websites")
			refuse(w, http.StatusForbidden, "This website may not send errors to the project")
			return
		}
		// Libraries send other things than errors too; those do not count
		// as events, but they are not free either.
		if !m.rate.Key("q:"+p.ID, 600+10*p.PerMinute, now) {
			later(w, time.Minute, "Too many requests")
			return
		}
		// Reading and keeping an event takes memory, so only so many
		// requests are worked on at once; none of them may dawdle.
		leave, ok := m.taking.Enter(m.Limits.Get(ctx).seats(p, platform.ClientIP(r))...)
		if !ok {
			why := "Too many requests at once"
			m.refused(ctx, p, why)
			later(w, 5*time.Second, why)
			return
		}
		defer leave()
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(readFor))
		id, events, err := readBody(w, r, end == "envelope")
		switch {
		case errors.Is(err, errEventSize):
			m.refused(ctx, p, err.Error())
			refuse(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		case errors.Is(err, errSize):
			refuse(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		case errors.Is(err, errPacking):
			refuse(w, http.StatusUnsupportedMediaType, err.Error())
			return
		case err != nil:
			refuse(w, http.StatusBadRequest, err.Error())
			return
		}
		if id = strings.ToLower(strings.ReplaceAll(id, "-", "")); !hex32.MatchString(id) {
			id = ""
		}
		for _, raw := range events {
			got, wait, status, why := m.take(ctx, p, raw, r)
			switch {
			case wait > 0:
				m.refused(ctx, p, why)
				later(w, wait, why)
				return
			case status != 0:
				if status != http.StatusServiceUnavailable {
					m.refused(ctx, p, why)
				}
				refuse(w, status, why)
				return
			}
			id = got
		}
		platform.JSON(w, 200, map[string]string{"id": id})
	}
}

// refused counts an event that was not taken, and keeps why. A flood of them
// is written a few times a minute only: refusing must cost less than taking.
func (m *Module) refused(ctx context.Context, p *known, why string) {
	v, _ := m.refusals.LoadOrStore(p.ID, &atomic.Int64{})
	waiting := v.(*atomic.Int64)
	waiting.Add(1)
	if !m.rate.Key("f:"+p.ID, 10, m.now()) {
		return
	}
	if _, err := m.DB.Exec(ctx, `UPDATE error_projects SET refusal=$2,refused_at=$3 WHERE id=$1`, p.ID, line(p.scrub.text(why), 300), m.now().UTC()); err != nil {
		slog.WarnContext(ctx, "Errors: a refusal was not kept", "project", p.ID, "error", err)
	}
	m.count(ctx, p, "refused", waiting.Swap(0))
}

func (m *Module) used(ctx context.Context, p *known, column string) { m.count(ctx, p, column, 1) }

// count adds events of this month. column is one of this file's own.
func (m *Module) count(ctx context.Context, p *known, column string, n int64) {
	month := m.now().UTC().Format("2006-01") + "-01"
	if _, err := m.DB.Exec(ctx, `INSERT INTO error_usage(project_id,month,`+column+`,tenant_id) VALUES($1,$2::date,$4,$3) ON CONFLICT(project_id,month) DO UPDATE SET `+column+`=error_usage.`+column+`+EXCLUDED.`+column, p.ID, month, int64(p.tenant), n); err != nil {
		slog.WarnContext(ctx, "Errors: an event was not counted", "project", p.ID, "error", err)
	}
}

// take keeps one event. It answers the event's ID, or how long to wait, or
// a status and why.
func (m *Module) take(ctx context.Context, p *known, raw []byte, r *http.Request) (id string, wait time.Duration, status int, why string) {
	now := m.now().UTC()
	if !m.rate.Key("e:"+p.ID, p.PerMinute, now) {
		return "", time.Minute, 0, "More events in a minute than the project takes"
	}
	l, err := m.load(ctx, p, now)
	switch {
	case err != nil:
		return "", 0, http.StatusServiceUnavailable, "Try again shortly"
	case l.most != nil && l.month >= *l.most:
		return "", time.Hour, 0, "This month's events are used up"
	case p.Protect && l.hour >= l.spike():
		if p.Alerts.Spike && l.told.CompareAndSwap(false, true) {
			m.tell(ctx, p, Alert{Kind: "spike", Title: "Far more errors than usual in " + p.Name,
				Detail: "The project had " + strconv.FormatInt(l.hour, 10) + " events this hour, more than " + strconv.Itoa(spikeTimes) + " times the usual number. Further events are refused until the hour ends."})
		}
		return "", now.Truncate(time.Hour).Add(time.Hour).Sub(now) + time.Second, 0, "Far more events than usual; the rest of this hour's are not taken"
	}
	e, err := parseEvent(raw, now)
	if err != nil {
		return "", 0, http.StatusBadRequest, err.Error()
	}
	if e.ID == "" {
		e.ID = strings.ReplaceAll(platform.ID(), "-", "")
	}
	if p.leavesOut(e, r) || (p.Sample < 100 && rand.IntN(100) >= p.Sample) {
		m.used(ctx, p, "filtered")
		return e.ID, 0, 0, ""
	}
	waiting, stop := context.WithTimeout(ctx, mapWait)
	m.resolve(waiting, p.tenant, p.ID, e)
	stop()
	person := []byte(nil)
	if e.person == "ip_address:{{auto}}" || (e.person == "" && e.User["ip_address"] == "{{auto}}") {
		e.person = "ip_address:" + platform.ClientIP(r)
	}
	if e.person != "" {
		h := hmac.New(sha256.New, p.secret)
		h.Write([]byte(e.person))
		person = h.Sum(nil)[:16]
	}
	p.scrub.event(e)
	alert, change, fresh, err := m.keep(ctx, p, e, person, now)
	if err != nil {
		slog.WarnContext(ctx, "Errors: an event was not kept", "project", p.ID, "error", err)
		return "", 0, http.StatusServiceUnavailable, "Try again shortly"
	}
	if fresh {
		l.add()
		m.used(ctx, p, "events")
	}
	if alert != nil {
		m.tell(ctx, p, *alert)
	}
	if change != nil {
		m.changed(ctx, p, *change)
	}
	return e.ID, 0, 0, ""
}

var (
	crawler   = regexp.MustCompile(`(?i)bot\b|bot/|crawl|spider|headless|lighthouse|slurp|preview`)
	extension = regexp.MustCompile(`^(chrome|moz|safari|safari-web|ms-browser)-extension:`)
)

// leavesOut says whether the project's filters leave an event out.
func (p *known) leavesOut(e *Event, r *http.Request) bool {
	f := p.Filters
	agent, page := r.UserAgent(), ""
	if e.Request != nil {
		page = e.Request.URL
		for k, v := range e.Request.Headers {
			if strings.EqualFold(strings.TrimSuffix(k, ".0"), "User-Agent") {
				agent = v
			}
		}
	}
	if f.Crawlers && crawler.MatchString(agent) {
		return true
	}
	if u, err := url.Parse(page); f.Local && err == nil && page != "" {
		if h := strings.ToLower(u.Hostname()); h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost") {
			return true
		}
	}
	if n := len(e.Exceptions); f.Extensions && n > 0 {
		for _, fr := range e.Exceptions[n-1].Frames {
			if extension.MatchString(fr.address) {
				return true
			}
		}
	}
	any := func(patterns []string, texts ...string) bool {
		for _, x := range patterns {
			for _, t := range texts {
				if t != "" && matches(x, t) {
					return true
				}
			}
		}
		return false
	}
	texts := []string{e.Message}
	for _, x := range e.Exceptions {
		texts = append(texts, x.Value, x.Type+": "+x.Value)
	}
	return any(f.Messages, texts...) || any(f.Releases, e.Release) || any(f.Environments, e.Environment)
}

// tell sends an alert, a few a minute at most: a broken release can bring
// many new issues at once.
func (m *Module) tell(ctx context.Context, p *known, a Alert) {
	// A tenant has no Alerters; its members see the issues themselves.
	if m.Notify == nil || p.tenant != tenant.Platform || !m.rate.Key("n:"+p.ID, 10, m.now()) {
		return
	}
	a.Project, a.Level = p.Name, p.Alerts.Level
	// Whoever has the key of a public web page chose these texts.
	a.Title, a.Detail, a.Environment, a.Release = intake.Quote(a.Title), intake.Quote(a.Detail), intake.Quote(a.Environment), intake.Quote(a.Release)
	if err := m.Notify(ctx, a); err != nil {
		slog.WarnContext(ctx, "Errors: an alert was not sent", "project", p.ID, "error", err)
	}
}

// changed starts the Flows that listen for an issue, a few a minute at most.
func (m *Module) changed(ctx context.Context, p *known, c Change) {
	if m.Changed == nil || p.tenant != tenant.Platform || !m.rate.Key("f:"+p.ID, 10, m.now()) {
		return
	}
	// Whoever has the key of a public web page chose these texts.
	c.Project, c.ProjectID = p.Name, p.ID
	c.Title, c.Culprit, c.Environment, c.Release = intake.Quote(c.Title), intake.Quote(c.Culprit), intake.Quote(c.Environment), intake.Quote(c.Release)
	m.Changed(ctx, c)
}

// keep adds an event to its issue. fresh is false for one sent twice, and
// change is nil unless the issue is new or came back.
func (m *Module) keep(ctx context.Context, p *known, e *Event, person []byte, now time.Time) (alert *Alert, change *Change, fresh bool, err error) {
	hash := groupHash(e, p.Rules)
	name, culprit := title(e)
	owner := int64(p.tenant)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, nil, false, err
	}
	defer tx.Rollback(ctx)
	// Events of one group wait for each other, so a new one makes a single
	// issue, and one sent twice is seen.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, p.ID+digest(string(hash))); err != nil {
		return nil, nil, false, err
	}
	var sent bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM error_events WHERE project_id=$1 AND event_id=$2)`, p.ID, e.ID).Scan(&sent); err != nil || sent {
		return nil, nil, false, err
	}
	if e.Release != "" {
		if _, err = tx.Exec(ctx, `INSERT INTO error_releases(id,project_id,version,created_at,environment,last_at,events,tenant_id) VALUES($1,$2,$3,$4,$5,$4,1,$6)
 ON CONFLICT(project_id,version) DO UPDATE SET last_at=EXCLUDED.last_at,events=error_releases.events+1`, platform.ID(), p.ID, e.Release, now, e.Environment, owner); err != nil {
			return nil, nil, false, err
		}
	}
	var i struct {
		id, status, resolvedIn string
		number                 int
		next                   bool
		resolvedAt             *time.Time
		wakeAt                 *int64
		events                 int64
	}
	err = tx.QueryRow(ctx, `SELECT i.id::text,i.number,i.status,i.resolved_in,i.next_release,i.resolved_at,i.ignored_events,i.events FROM error_groups g JOIN error_issues i ON i.id=g.issue_id WHERE g.project_id=$1 AND g.hash=$2 FOR UPDATE OF i`, p.ID, hash).
		Scan(&i.id, &i.number, &i.status, &i.resolvedIn, &i.next, &i.resolvedAt, &i.wakeAt, &i.events)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		i.id, i.status = platform.ID(), "unresolved"
		var number int
		if err = tx.QueryRow(ctx, `UPDATE error_projects SET last_issue=last_issue+1 WHERE id=$1 RETURNING last_issue`, p.ID).Scan(&number); err != nil {
			return nil, nil, false, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO error_issues(id,project_id,number,title,culprit,platform,level,first_at,last_at,first_release,last_release,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$8,$9,$9,$10)`,
			i.id, p.ID, number, name, culprit, e.Platform, e.Level, e.At, e.Release, owner); err != nil {
			return nil, nil, false, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO error_groups(project_id,hash,issue_id,title,tenant_id) VALUES($1,$2,$3,$4,$5)`, p.ID, hash, i.id, name, owner); err != nil {
			return nil, nil, false, err
		}
		change = &Change{Kind: "new", Number: number}
		if p.Alerts.New {
			alert = &Alert{Kind: "new", Title: "New error in " + p.Name + ": " + name}
		}
	case err != nil:
		return nil, nil, false, err
	}
	back := false
	switch i.status {
	case "resolved":
		if back, err = m.returned(ctx, tx, p.ID, e, i.resolvedIn, i.next, i.resolvedAt); err != nil {
			return nil, nil, false, err
		}
		if back && p.Alerts.Regression {
			alert = &Alert{Kind: "regression", Title: "A resolved error is back in " + p.Name + ": " + name}
		}
	case "ignored":
		if back = i.wakeAt != nil && i.events+1 >= *i.wakeAt; back && p.Alerts.Regression {
			alert = &Alert{Kind: "regression", Title: "An ignored error happened as often as you set in " + p.Name + ": " + name}
		}
	}
	if back {
		change = &Change{Kind: "returned", Number: i.number}
	}
	people := 0
	if person != nil {
		tag, err := tx.Exec(ctx, `INSERT INTO error_people(issue_id,person,tenant_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, i.id, person, owner)
		if err != nil {
			return nil, nil, false, err
		}
		people = int(tag.RowsAffected())
	}
	// A merged issue keeps its name, whichever of its errors happens.
	if _, err = tx.Exec(ctx, `UPDATE error_issues SET events=events+1,users=users+$2,last_at=GREATEST(last_at,$3),level=$4,
 title=CASE WHEN alone THEN $5 ELSE title END,culprit=CASE WHEN alone THEN $6 ELSE culprit END,last_release=CASE WHEN $7='' THEN last_release ELSE $7 END,
 status=CASE WHEN $8 THEN 'unresolved' ELSE status END,regressed_at=CASE WHEN $8 AND status='resolved' THEN $9 ELSE regressed_at END,
 ignored_until=CASE WHEN $8 THEN NULL ELSE ignored_until END,ignored_events=CASE WHEN $8 THEN NULL ELSE ignored_events END,revision=CASE WHEN $8 THEN revision+1 ELSE revision END
 FROM (SELECT count(*)=1 alone FROM error_groups WHERE issue_id=$1) g WHERE id=$1`,
		i.id, people, e.At, e.Level, name, culprit, e.Release, back, now); err != nil {
		return nil, nil, false, err
	}
	hour := e.At.Truncate(time.Hour)
	if _, err = tx.Exec(ctx, `INSERT INTO error_hours(project_id,issue_id,hour,environment,events,tenant_id) VALUES($1,$2,$3,$4,1,$5) ON CONFLICT(issue_id,hour,environment) DO UPDATE SET events=error_hours.events+1`,
		p.ID, i.id, hour, e.Environment, owner); err != nil {
		return nil, nil, false, err
	}
	if p.Alerts.Hourly > 0 && i.status != "ignored" {
		var n int64
		if err = tx.QueryRow(ctx, `SELECT sum(events) FROM error_hours WHERE issue_id=$1 AND hour=$2`, i.id, hour).Scan(&n); err != nil {
			return nil, nil, false, err
		}
		if n == int64(p.Alerts.Hourly) {
			alert = &Alert{Kind: "volume", Title: strconv.FormatInt(n, 10) + " errors in an hour in " + p.Name + ": " + name}
		}
	}
	var kept int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM error_events WHERE issue_id=$1 AND at>$2 LIMIT $3) x`, i.id, now.Add(-24*time.Hour), keptADay).Scan(&kept); err != nil {
		return nil, nil, false, err
	}
	if kept < keptADay {
		data, err := json.Marshal(e)
		if err != nil {
			return nil, nil, false, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO error_events(id,project_id,issue_id,hash,event_id,at,environment,release,trace_id,data,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11) ON CONFLICT DO NOTHING`,
			platform.ID(), p.ID, i.id, hash, e.ID, e.At, e.Environment, e.Release, e.TraceID, string(data), owner); err != nil {
			return nil, nil, false, err
		}
	}
	if alert != nil {
		alert.IssueID, alert.Detail, alert.Environment, alert.Release = i.id, culprit, e.Environment, e.Release
	}
	if change != nil {
		change.IssueID, change.Title, change.Culprit, change.Level, change.Environment, change.Release = i.id, name, culprit, e.Level, e.Environment, e.Release
	}
	return alert, change, true, tx.Commit(ctx)
}

// returned says whether an event brings a resolved issue back. An issue
// resolved in a release comes back with that release or a later one, and
// one resolved in the next release with one made after it was resolved.
// Older releases still in use keep failing without that.
func (m *Module) returned(ctx context.Context, tx pgx.Tx, project string, e *Event, in string, next bool, at *time.Time) (bool, error) {
	if at == nil || !e.At.After(*at) {
		return false, nil
	}
	if (in == "" && !next) || e.Release == "" {
		return true, nil
	}
	if in == e.Release {
		return true, nil
	}
	since := *at
	if in != "" {
		err := tx.QueryRow(ctx, `SELECT created_at FROM error_releases WHERE project_id=$1 AND version=$2`, project, in).Scan(&since)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
	}
	var made time.Time
	if err := tx.QueryRow(ctx, `SELECT created_at FROM error_releases WHERE project_id=$1 AND version=$2`, project, e.Release).Scan(&made); err != nil {
		return false, err
	}
	return made.After(since), nil
}
