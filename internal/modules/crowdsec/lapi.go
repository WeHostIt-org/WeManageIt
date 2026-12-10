package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// sealPurpose is what CrowdSec connection credentials are sealed for.
const sealPurpose = "crowdsec.lapi"

// Connection is a CrowdSec connection: a Local API read for the fleet's
// decisions (and, with a machine credential, its alerts), without an
// agent on every Server. Its credential is never returned.
type Connection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	// Auth is bouncer (an API key: decisions only, read-only) or machine
	// (a machine login: decisions, alerts, Ban and Unban).
	Auth      string `json:"auth"`
	MachineID string `json:"machineId"`
	// RelayServer is the Server whose agent reaches the Local API, when it
	// is on a private network; empty for a direct connection.
	RelayServer     string     `json:"relayServer"`
	RelayServerName string     `json:"relayServerName,omitempty"`
	HasSecret       bool       `json:"hasSecret"`
	State           string     `json:"state"`
	Message         string     `json:"message"`
	CheckedAt       *time.Time `json:"checkedAt"`
	OKAt            *time.Time `json:"okAt"`
	Decisions       int        `json:"decisions"`
	Alerts24h       int        `json:"alerts24h"`
	Revision        int        `json:"revision"`
	CreatedAt       time.Time  `json:"createdAt"`
}

// ConnectionInput creates or changes a connection. Secret is the bouncer
// API key or the machine password; empty when changing keeps the one
// saved. Revision is required when changing.
type ConnectionInput struct {
	Name        string `json:"name"`
	URL         string `json:"url"`
	Auth        string `json:"auth"`
	MachineID   string `json:"machineId"`
	Secret      string `json:"secret"`
	RelayServer string `json:"relayServer"`
	Revision    int    `json:"revision"`
}

// ConnectionTest is what testing a connection found.
type ConnectionTest struct {
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Decisions int    `json:"decisions"`
	Alerts    int    `json:"alerts"`
}

var lapiName = regexp.MustCompile(`^[\p{L}\p{N} ._()-]{1,80}$`)

// normalizeURL checks a Local API address and returns it without a
// trailing slash or /v1.
func normalizeURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Give the Local API's address, such as https://lapi.example.com:8080")
	}
	u.Path = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/v1")
	return strings.TrimSuffix(u.String(), "/"), nil
}

func (in *ConnectionInput) check(creating bool) error {
	in.Name, in.MachineID = strings.TrimSpace(in.Name), strings.TrimSpace(in.MachineID)
	u, err := normalizeURL(in.URL)
	if err != nil {
		return err
	}
	in.URL = u
	switch {
	case !lapiName.MatchString(in.Name):
		return errors.New("Name the connection in up to 80 letters, digits and spaces")
	case in.Auth != "bouncer" && in.Auth != "machine":
		return errors.New("The credential is a bouncer API key or a machine login")
	case in.Auth == "machine" && (in.MachineID == "" || len(in.MachineID) > 200):
		return errors.New("Give the machine's name")
	case creating && in.Secret == "":
		return errors.New("Give the API key or the machine's password")
	case len(in.Secret) > 512:
		return errors.New("The credential is too long")
	}
	if in.Auth == "bouncer" {
		in.MachineID = ""
	}
	return nil
}

// lapiConn is a connection with its credential opened.
type lapiConn struct {
	ID, Name, URL, Auth, MachineID, Secret, RelayAgent string
	Revision                                           int
}

func (m *Module) seal(id, secret string) string {
	return m.Vault.SealFor(sealPurpose, id, secret)
}

func (m *Module) openConn(ctx context.Context, id string) (lapiConn, error) {
	var c lapiConn
	var sealed string
	var relay *string
	err := m.DB.QueryRow(ctx, `SELECT l.id::text,l.name,l.url,l.auth,l.machine_id,l.secret,l.revision,substr(e.endpoint,9) FROM crowdsec_lapis l
 LEFT JOIN environments e ON e.id=l.relay_environment_id AND e.endpoint LIKE 'agent://%' WHERE l.id::text=$1`, id).
		Scan(&c.ID, &c.Name, &c.URL, &c.Auth, &c.MachineID, &sealed, &c.Revision, &relay)
	if err != nil {
		return c, errors.New("There is no such CrowdSec connection")
	}
	if relay != nil {
		c.RelayAgent = *relay
	}
	if c.Secret, _, err = m.Vault.OpenFor(sealPurpose, c.ID, sealed); err != nil {
		return c, errors.New("The connection's credential could not be opened; save it again")
	}
	return c, nil
}

// client is the HTTP client for Local APIs: through the probe guard
// (metadata addresses never; private networks allowed, since an
// administrator typed the address), without a proxy, following redirects
// only on the same scheme and host so a credential stays with its host.
func (m *Module) client() *http.Client {
	if m.Client != nil {
		return m.Client(true)
	}
	return &http.Client{
		Timeout: time.Minute,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           probe.GuardedDialer(true, 10*time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
			MaxIdleConnsPerHost:   2,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// errLAPI is a Local API failure described without its credential.
type errLAPI struct {
	Status  int
	Message string
}

func (e *errLAPI) Error() string { return e.Message }

// send makes one request to a Local API, directly or through the relay
// agent.
func (m *Module) send(ctx context.Context, c lapiConn, method, path string, q url.Values, header http.Header, body []byte) (int, []byte, error) {
	target := c.URL + "/v1" + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	var res *http.Response
	var err error
	if c.RelayAgent != "" {
		if m.Relay == nil {
			return 0, nil, &errLAPI{Message: "The agent relay is not available"}
		}
		res, err = m.Relay(ctx, c.RelayAgent, method, target, header, body)
	} else {
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
		if err != nil {
			return 0, nil, &errLAPI{Message: "Invalid Local API address"}
		}
		req.Header = header
		res, err = m.client().Do(req)
	}
	if err != nil {
		msg := "The Local API did not answer"
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			msg += ": " + scrub(ue.Err.Error(), c.Secret)
		}
		return 0, nil, &errLAPI{Message: msg}
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return res.StatusCode, nil, &errLAPI{Status: res.StatusCode, Message: "The Local API's answer was cut short"}
	}
	return res.StatusCode, b, nil
}

func scrub(s, secret string) string {
	if secret != "" {
		s = strings.ReplaceAll(s, secret, "[redacted]")
	}
	return clip(s, 300)
}

type token struct {
	value    string
	revision int
	expires  time.Time
}

// login signs a machine in (POST /v1/watchers/login) and keeps its token
// until shortly before it expires.
func (m *Module) login(ctx context.Context, c lapiConn, fresh bool) (string, error) {
	if t, ok := m.tokens.Load(c.ID); ok && !fresh {
		if t := t.(token); t.revision == c.Revision && m.now().Before(t.expires) {
			return t.value, nil
		}
	}
	body, _ := json.Marshal(map[string]any{"machine_id": c.MachineID, "password": c.Secret, "scenarios": []string{}})
	h := http.Header{"Content-Type": {"application/json"}, "User-Agent": {"WeManageIt"}}
	code, b, err := m.send(ctx, c, http.MethodPost, "/watchers/login", nil, h, body)
	if err != nil {
		return "", err
	}
	if code == http.StatusForbidden || code == http.StatusUnauthorized {
		return "", &errLAPI{Status: code, Message: "The Local API refused the machine's name or password"}
	}
	var out struct {
		Token  string `json:"token"`
		Expire string `json:"expire"`
	}
	if code != http.StatusOK || json.Unmarshal(b, &out) != nil || out.Token == "" {
		return "", &errLAPI{Status: code, Message: fmt.Sprintf("The Local API's sign-in answered %d", code)}
	}
	exp := m.now().Add(30 * time.Minute)
	if t, err := time.Parse(time.RFC3339, out.Expire); err == nil && t.Add(-2*time.Minute).Before(exp) {
		exp = t.Add(-2 * time.Minute)
	}
	m.tokens.Store(c.ID, token{value: out.Token, revision: c.Revision, expires: exp})
	return out.Token, nil
}

// call sends an authenticated request: the bouncer key in X-Api-Key, or
// the machine's token as a bearer (signing in again once when it is
// refused). out, when set, receives the JSON answer.
func (m *Module) call(ctx context.Context, c lapiConn, method, path string, q url.Values, in, out any) error {
	var body []byte
	if in != nil {
		body, _ = json.Marshal(in)
	}
	for attempt := 0; attempt < 2; attempt++ {
		h := http.Header{"User-Agent": {"WeManageIt"}, "Accept": {"application/json"}}
		if body != nil {
			h.Set("Content-Type", "application/json")
		}
		if c.Auth == "bouncer" {
			h.Set("X-Api-Key", c.Secret)
		} else {
			t, err := m.login(ctx, c, attempt > 0)
			if err != nil {
				return err
			}
			h.Set("Authorization", "Bearer "+t)
		}
		code, b, err := m.send(ctx, c, method, path, q, h, body)
		if err != nil {
			return err
		}
		if (code == http.StatusUnauthorized || code == http.StatusForbidden) && c.Auth == "machine" && attempt == 0 {
			continue
		}
		switch {
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			if c.Auth == "bouncer" {
				return &errLAPI{Status: code, Message: "The Local API refused the bouncer key"}
			}
			return &errLAPI{Status: code, Message: "The Local API refused the machine"}
		case code >= 300:
			var e struct {
				Message string `json:"message"`
			}
			_ = json.Unmarshal(b, &e)
			return &errLAPI{Status: code, Message: fmt.Sprintf("The Local API answered %d %s", code, scrub(e.Message, c.Secret))}
		}
		if out != nil && len(bytes.TrimSpace(b)) > 0 && string(bytes.TrimSpace(b)) != "null" {
			if err := json.Unmarshal(b, out); err != nil {
				return &errLAPI{Status: code, Message: "The Local API answered in a form WeManageIt does not read"}
			}
		}
		return nil
	}
	return &errLAPI{Message: "The Local API refused the machine"}
}

// LAPI models, as the Local API's swagger (v1) defines them.
type lapiOrigin struct {
	Scope    string `json:"scope"`
	Value    string `json:"value"`
	IP       string `json:"ip,omitempty"`
	Range    string `json:"range,omitempty"`
	ASName   string `json:"as_name,omitempty"`
	ASNumber string `json:"as_number,omitempty"`
	CN       string `json:"cn,omitempty"`
}

type lapiDecision struct {
	ID        int64  `json:"id,omitempty"`
	Origin    string `json:"origin"`
	Type      string `json:"type"`
	Scope     string `json:"scope"`
	Value     string `json:"value"`
	Duration  string `json:"duration"`
	Until     string `json:"until,omitempty"`
	Scenario  string `json:"scenario"`
	Simulated bool   `json:"simulated,omitempty"`
}

type lapiAlert struct {
	ID              int64          `json:"id,omitempty"`
	MachineID       string         `json:"machine_id,omitempty"`
	CreatedAt       string         `json:"created_at,omitempty"`
	Scenario        string         `json:"scenario"`
	ScenarioHash    string         `json:"scenario_hash"`
	ScenarioVersion string         `json:"scenario_version"`
	Message         string         `json:"message"`
	EventsCount     int            `json:"events_count"`
	StartAt         string         `json:"start_at"`
	StopAt          string         `json:"stop_at"`
	Capacity        int            `json:"capacity"`
	Leakspeed       string         `json:"leakspeed"`
	Simulated       bool           `json:"simulated"`
	Remediation     bool           `json:"remediation,omitempty"`
	Events          []any          `json:"events"`
	Source          *lapiOrigin    `json:"source"`
	Decisions       []lapiDecision `json:"decisions,omitempty"`
}

func lapiTime(s string) *time.Time {
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s)); err == nil && t.Year() > 2000 {
		t = t.UTC()
		return &t
	}
	return nil
}

func (d lapiDecision) decision(now time.Time, alert *lapiAlert) agentprotocol.CrowdSecDecision {
	x := agentprotocol.CrowdSecDecision{ID: d.ID, Origin: d.Origin, Type: d.Type, Scope: d.Scope, Value: d.Value, Scenario: d.Scenario, Simulated: d.Simulated, Until: lapiTime(d.Until)}
	if x.Until == nil {
		if dur, err := time.ParseDuration(d.Duration); err == nil {
			t := now.Add(dur).Truncate(time.Second)
			x.Until = &t
		}
	}
	if alert != nil {
		x.AlertID = alert.ID
		if alert.Source != nil {
			x.Country, x.ASName = alert.Source.CN, alert.Source.ASName
		}
	}
	return x
}

func (a lapiAlert) alert() agentprotocol.CrowdSecAlert {
	x := agentprotocol.CrowdSecAlert{ID: a.ID, Scenario: a.Scenario, EventsCount: a.EventsCount, Decisions: len(a.Decisions), MachineID: a.MachineID, CreatedAt: lapiTime(a.CreatedAt)}
	if x.CreatedAt == nil {
		x.CreatedAt = lapiTime(a.StartAt)
	}
	if a.Source != nil {
		x.SourceScope, x.SourceValue, x.Country, x.ASName, x.ASNumber = a.Source.Scope, a.Source.Value, a.Source.CN, a.Source.ASName, a.Source.ASNumber
	}
	return x
}

const (
	lapiMaxDecisions = 5000
	lapiMaxAlerts    = 1000
)

// readLAPI reads a Local API: with a bouncer key the active decisions
// (GET /v1/decisions); with a machine the active decisions behind alerts
// (community blocklists left out) and the alerts of the last 24 hours (GET
// /v1/alerts).
func (m *Module) readLAPI(ctx context.Context, c lapiConn) ([]agentprotocol.CrowdSecDecision, []agentprotocol.CrowdSecAlert, error) {
	now := m.now().UTC()
	decisions := []agentprotocol.CrowdSecDecision{}
	alerts := []agentprotocol.CrowdSecAlert{}
	if c.Auth == "bouncer" {
		var list []lapiDecision
		if err := m.call(ctx, c, http.MethodGet, "/decisions", nil, nil, &list); err != nil {
			return nil, nil, err
		}
		for _, d := range list {
			if len(decisions) >= lapiMaxDecisions {
				break
			}
			decisions = append(decisions, d.decision(now, nil))
		}
		return decisions, alerts, nil
	}
	var active []lapiAlert
	q := url.Values{"has_active_decision": {"true"}, "include_capi": {"false"}, "limit": {strconv.Itoa(lapiMaxDecisions)}}
	if err := m.call(ctx, c, http.MethodGet, "/alerts", q, nil, &active); err != nil {
		return nil, nil, err
	}
	for i := range active {
		for _, d := range active[i].Decisions {
			if len(decisions) < lapiMaxDecisions && (d.Until == "" || lapiTime(d.Until) == nil || lapiTime(d.Until).After(now)) {
				decisions = append(decisions, d.decision(now, &active[i]))
			}
		}
	}
	var recent []lapiAlert
	if err := m.call(ctx, c, http.MethodGet, "/alerts", url.Values{"since": {"24h"}, "limit": {strconv.Itoa(lapiMaxAlerts)}}, nil, &recent); err != nil {
		return nil, nil, err
	}
	for _, a := range recent {
		if len(alerts) < lapiMaxAlerts {
			alerts = append(alerts, a.alert())
		}
	}
	return decisions, alerts, nil
}

// lapiBan adds a decision through a machine, as cscli decisions add does:
// an alert carrying the decision (POST /v1/alerts).
func (m *Module) lapiBan(ctx context.Context, c lapiConn, in agentprotocol.CrowdSecAction, actor string) error {
	if c.Auth != "machine" {
		return errors.New("Banning through a Local API needs a machine credential")
	}
	now := m.now().UTC().Format(time.RFC3339)
	scope := "Ip"
	if strings.EqualFold(in.Scope, "range") {
		scope = "Range"
	}
	reason := in.Reason
	if reason == "" {
		reason = "manual '" + in.Type + "' from WeManageIt"
	}
	a := lapiAlert{Scenario: reason, Message: fmt.Sprintf("%s asked WeManageIt to %s %s for %s", actor, in.Type, in.Value, in.Duration), EventsCount: 1,
		StartAt: now, StopAt: now, Leakspeed: "0", Events: []any{}, Remediation: true, Source: &lapiOrigin{Scope: scope, Value: in.Value},
		Decisions: []lapiDecision{{Origin: "cscli", Type: in.Type, Scope: scope, Value: in.Value, Duration: in.Duration, Scenario: reason}}}
	if scope == "Ip" {
		a.Source.IP = in.Value
	} else {
		a.Source.Range = in.Value
	}
	var ids []string
	return m.call(ctx, c, http.MethodPost, "/alerts", nil, []lapiAlert{a}, &ids)
}

// lapiUnban deletes the decisions on an address or range through a
// machine (DELETE /v1/decisions), or one decision by its ID.
func (m *Module) lapiUnban(ctx context.Context, c lapiConn, in agentprotocol.CrowdSecAction) error {
	if c.Auth != "machine" {
		return errors.New("Unbanning through a Local API needs a machine credential")
	}
	if in.DecisionID > 0 {
		return m.call(ctx, c, http.MethodDelete, "/decisions/"+strconv.FormatInt(in.DecisionID, 10), nil, nil, nil)
	}
	key := "ip"
	if strings.EqualFold(in.Scope, "range") {
		key = "range"
	}
	return m.call(ctx, c, http.MethodDelete, "/decisions", url.Values{key: {in.Value}}, nil, nil)
}

// pollLAPIs reads the connections that are due (all of them with force).
func (m *Module) pollLAPIs(ctx context.Context, force bool) {
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM crowdsec_lapis WHERE $1 OR checked_at IS NULL OR checked_at < $2 ORDER BY checked_at NULLS FIRST LIMIT 50`,
		force, m.now().Add(-time.Duration(s.PollMinutes)*time.Minute+30*time.Second))
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if err := m.pollLAPI(ctx, id); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "CrowdSec: reading a Local API failed", "connection", id, "error", err)
		}
	}
}

// pollLAPI reads one connection and keeps what it found.
func (m *Module) pollLAPI(ctx context.Context, id string) error {
	// One read of a connection at a time; a second waits for the first.
	lock, _ := m.lapiLocks.LoadOrStore(id, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	c, err := m.openConn(ctx, id)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_lapis SET state='error',message=$2,checked_at=$3 WHERE id::text=$1`, id, err.Error(), m.now())
		return nil
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	decisions, alertList, readErr := m.readLAPI(rctx, c)
	cancel()
	now := m.now().UTC()
	src := connSource(c.ID, c.Name)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var prevState string
	var okAt *time.Time
	if err = tx.QueryRow(ctx, `SELECT state,ok_at FROM crowdsec_lapis WHERE id::text=$1 FOR UPDATE`, id).Scan(&prevState, &okAt); err != nil {
		return nil
	}
	if readErr == nil {
		if _, err = m.keep(ctx, tx, src, decisions, alertList, okAt == nil, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE crowdsec_lapis SET state='ok',message='',checked_at=$2,ok_at=$2 WHERE id::text=$1`, id, now)
	} else {
		_, err = tx.Exec(ctx, `UPDATE crowdsec_lapis SET state='error',message=$2,checked_at=$3 WHERE id::text=$1`, id, clip(readErr.Error(), 500), now)
	}
	if err != nil {
		return err
	}
	if err = publish(ctx, tx, src); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	key := "crowdsec:lapi:" + id
	if readErr != nil {
		return m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecLAPIUnreachable, Level: "warning", ResourceKind: "crowdsec", ResourceID: id, ResourceName: c.Name,
			Title: "CrowdSec Local API " + c.Name + " is unreachable", Message: readErr.Error()})
	}
	m.resolve(ctx, key, "The Local API answers again")
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	return m.evaluateSource(ctx, src, s, "crowdsec", id)
}

// Connections lists the CrowdSec connections, without credentials.
func (m *Module) Connections(ctx context.Context) ([]Connection, error) {
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.name,l.url,l.auth,l.machine_id,COALESCE(l.relay_environment_id::text,''),COALESCE(e.name,''),l.secret<>'',
 l.state,l.message,l.checked_at,l.ok_at,l.revision,l.created_at,
 (SELECT count(*) FROM crowdsec_decisions d WHERE d.lapi_id=l.id),
 (SELECT count(*) FROM crowdsec_alerts a WHERE a.lapi_id=l.id AND a.created_at>$1)
 FROM crowdsec_lapis l LEFT JOIN environments e ON e.id=l.relay_environment_id ORDER BY l.name`, m.now().Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		var c Connection
		if err := rows.Scan(&c.ID, &c.Name, &c.URL, &c.Auth, &c.MachineID, &c.RelayServer, &c.RelayServerName, &c.HasSecret, &c.State, &c.Message, &c.CheckedAt, &c.OKAt, &c.Revision, &c.CreatedAt, &c.Decisions, &c.Alerts24h); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (m *Module) listLAPIs(w http.ResponseWriter, r *http.Request) {
	list, err := m.Connections(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec connections")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) readInput(w http.ResponseWriter, r *http.Request, creating bool) (ConnectionInput, bool) {
	var in ConnectionInput
	if !platform.RequireRole(w, r, "admin") {
		return in, false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid connection")
		return in, false
	}
	if err := in.check(creating); err != nil {
		platform.Error(w, 400, err.Error())
		return in, false
	}
	if in.RelayServer != "" {
		var ok bool
		_ = m.DB.QueryRow(r.Context(), `SELECT endpoint LIKE 'agent://%' FROM environments WHERE id::text=$1`, in.RelayServer).Scan(&ok)
		if !ok {
			platform.Error(w, 400, "The relay must be an agent-managed Server")
			return in, false
		}
	}
	return in, true
}

// auditOf describes a connection for the audit trail: never its secret.
func auditOf(in ConnectionInput, secretChanged bool) map[string]any {
	return map[string]any{"name": in.Name, "url": in.URL, "auth": in.Auth, "machineId": in.MachineID, "relayServer": in.RelayServer, "loginReplaced": secretChanged}
}

func (m *Module) createLAPI(w http.ResponseWriter, r *http.Request) {
	in, ok := m.readInput(w, r, true)
	if !ok {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_lapis(id,name,url,auth,machine_id,secret,relay_environment_id,created_by) VALUES($1,$2,$3,$4,$5,$6,$7::uuid,$8)`,
		id, in.Name, in.URL, in.Auth, in.MachineID, m.seal(id, in.Secret), nullable(in.RelayServer), u.Username); err != nil {
		platform.Error(w, 409, "A CrowdSec connection with this name exists")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "crowdsec.connection.create", id, "success", auditOf(in, true))); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	_ = live.Publish(ctx, tx, "/crowdsec")
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
		defer cancel()
		_ = m.pollLAPI(ctx, id)
	}()
	m.respondConn(w, r, id, 201)
}

func (m *Module) respondConn(w http.ResponseWriter, r *http.Request, id string, status int) {
	list, err := m.Connections(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the connection")
		return
	}
	for _, c := range list {
		if c.ID == id {
			platform.JSON(w, status, c)
			return
		}
	}
	platform.Error(w, 404, "There is no such CrowdSec connection")
}

func (m *Module) updateLAPI(w http.ResponseWriter, r *http.Request) {
	in, ok := m.readInput(w, r, false)
	if !ok {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	defer tx.Rollback(ctx)
	var before ConnectionInput
	var revision int
	if err = tx.QueryRow(ctx, `SELECT name,url,auth,machine_id,COALESCE(relay_environment_id::text,''),revision FROM crowdsec_lapis WHERE id::text=$1 FOR UPDATE`, id).
		Scan(&before.Name, &before.URL, &before.Auth, &before.MachineID, &before.RelayServer, &revision); errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "There is no such CrowdSec connection")
		return
	} else if err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	if revision != in.Revision {
		platform.Error(w, 409, "The connection changed since you opened it; reload and try again")
		return
	}
	// A credential stays with the address and login it was given for:
	// changing either needs it again.
	if in.Secret == "" && (in.URL != before.URL || in.Auth != before.Auth || in.MachineID != before.MachineID) {
		platform.Error(w, 400, "Give the credential again when the address or the login changes")
		return
	}
	q := `UPDATE crowdsec_lapis SET name=$2,url=$3,auth=$4,machine_id=$5,relay_environment_id=$6::uuid,revision=revision+1,updated_at=now() WHERE id::text=$1`
	args := []any{id, in.Name, in.URL, in.Auth, in.MachineID, nullable(in.RelayServer)}
	if in.Secret != "" {
		q = `UPDATE crowdsec_lapis SET name=$2,url=$3,auth=$4,machine_id=$5,relay_environment_id=$6::uuid,secret=$7,revision=revision+1,updated_at=now() WHERE id::text=$1`
		args = append(args, m.seal(id, in.Secret))
	}
	if _, err = tx.Exec(ctx, q, args...); err != nil {
		platform.Error(w, 409, "A CrowdSec connection with this name exists")
		return
	}
	changed := in.Secret != ""
	in.Secret = ""
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "crowdsec.connection.update", id, "success", map[string]any{"before": auditOf(before, false), "after": auditOf(in, changed)})); err != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	_ = live.Publish(ctx, tx, "/crowdsec")
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	m.tokens.Delete(id)
	m.respondConn(w, r, id, 200)
}

func (m *Module) deleteLAPI(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	defer tx.Rollback(ctx)
	var name string
	if err = tx.QueryRow(ctx, `DELETE FROM crowdsec_lapis WHERE id::text=$1 RETURNING name`, id).Scan(&name); err != nil {
		platform.Error(w, 404, "There is no such CrowdSec connection")
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "crowdsec.connection.delete", id, "success", map[string]any{"name": name})); err != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	_ = live.Publish(ctx, tx, "/crowdsec")
	if tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the connection")
		return
	}
	m.tokens.Delete(id)
	m.resolve(ctx, "crowdsec:lapi:"+id, "The connection was removed")
	w.WriteHeader(204)
}

// testLAPI reads the Local API once, without keeping anything.
func (m *Module) testLAPI(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	c, err := m.openConn(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	d, a, err := m.readLAPI(ctx, c)
	res := ConnectionTest{OK: err == nil, Decisions: len(d), Alerts: len(a), Message: "The Local API answers"}
	if err != nil {
		res.Message = err.Error()
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "crowdsec.connection.test", c.ID, map[bool]string{true: "success", false: "failed"}[res.OK], map[string]any{"name": c.Name}))
	platform.JSON(w, 200, res)
}

func (m *Module) refreshLAPI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := m.pollLAPI(r.Context(), id); err != nil {
		platform.Error(w, 500, "Could not keep what the Local API answered")
		return
	}
	m.respondConn(w, r, id, 200)
}
