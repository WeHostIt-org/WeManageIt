package incidents

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Integration is an inbound endpoint other systems send events to:
// PagerDuty Events v2-shaped, Alertmanager, Grafana or generic. Its token
// is shown once and stored as a digest.
type Integration struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Format             string     `json:"format"`
	TokenHint          string     `json:"tokenHint"`
	Enabled            bool       `json:"enabled"`
	DefaultSeverity    int        `json:"defaultSeverity"`
	AssetID            string     `json:"assetId,omitempty"`
	EscalationPolicyID string     `json:"escalationPolicyId,omitempty"`
	LastEventAt        *time.Time `json:"lastEventAt"`
	EventsTotal        int64      `json:"eventsTotal"`
	LastError          string     `json:"lastError"`
	Version            int        `json:"version"`
	Endpoint           string     `json:"endpoint"`
}

// IntegrationCreated carries the token, once.
type IntegrationCreated struct {
	Integration
	Token string `json:"token"`
}

var formats = []string{"events_v2", "alertmanager", "grafana", "generic"}

func (m *Module) registerInbound(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/incident-integrations", m.listIntegrations)
	private.HandleFunc("POST /api/incident-integrations", m.saveIntegration)
	private.HandleFunc("PUT /api/incident-integrations/{id}", m.saveIntegration)
	private.HandleFunc("DELETE /api/incident-integrations/{id}", m.deleteIntegration)
	private.HandleFunc("POST /api/incident-integrations/{id}/token", m.rotateIntegration)
	public.HandleFunc("POST /hooks/incidents/events/{integration}", m.receiveEvents)
}

const integrationColumns = `id::text,name,format,token_hint,enabled,default_severity,COALESCE(asset_id::text,''),COALESCE(escalation_policy_id::text,''),last_event_at,events_total,last_error,version`

func (m *Module) scanIntegration(ctx context.Context, row interface{ Scan(...any) error }) (Integration, error) {
	var i Integration
	err := row.Scan(&i.ID, &i.Name, &i.Format, &i.TokenHint, &i.Enabled, &i.DefaultSeverity, &i.AssetID, &i.EscalationPolicyID, &i.LastEventAt, &i.EventsTotal, &i.LastError, &i.Version)
	i.Endpoint = m.base(ctx) + "/hooks/incidents/events/" + i.ID
	return i, err
}

func (m *Module) listIntegrations(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+integrationColumns+` FROM incident_integrations ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load integrations")
		return
	}
	defer rows.Close()
	out := []Integration{}
	for rows.Next() {
		if i, err := m.scanIntegration(r.Context(), rows); err == nil {
			out = append(out, i)
		}
	}
	platform.JSON(w, 200, out)
}

func newToken() (string, []byte) {
	raw := make([]byte, 32)
	_, _ = rand.Read(raw)
	token := "wmi_inc_" + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:]
}

func (m *Module) saveIntegration(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	var in Integration
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 || !slices.Contains(formats, in.Format) {
		platform.Error(w, 400, "An integration needs a name of up to 80 characters and a format: events_v2, alertmanager, grafana or generic")
		return
	}
	if in.DefaultSeverity == 0 {
		in.DefaultSeverity = 3
	}
	if in.DefaultSeverity < 1 || in.DefaultSeverity > 4 {
		platform.Error(w, 400, "defaultSeverity must be 1–4")
		return
	}
	ctx := r.Context()
	if in.EscalationPolicyID != "" && !m.policyKnown(ctx, m.DB, in.EscalationPolicyID) {
		platform.Error(w, 400, "Unknown escalation policy")
		return
	}
	if inTenant(ctx) && in.AssetID != "" {
		platform.Error(w, 400, "A tenant's integrations name no asset")
		return
	}
	id := r.PathValue("id")
	token := ""
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == "" {
			id = newID()
			var digest []byte
			token, digest = newToken()
			_, err = tx.Exec(ctx, `INSERT INTO incident_integrations(id,name,format,token_digest,token_hint,enabled,default_severity,asset_id,escalation_policy_id,created_by) VALUES($1,$2,$3,$4,$5,true,$6,$7,$8,$9)`,
				id, in.Name, in.Format, digest, token[len(token)-4:], in.DefaultSeverity, nullID(in.AssetID), nullID(in.EscalationPolicyID), platform.CurrentUser(r).ID)
		} else {
			var tag pgconn.CommandTag
			tag, err = tx.Exec(ctx, `UPDATE incident_integrations SET name=$2,format=$3,enabled=$4,default_severity=$5,asset_id=$6,escalation_policy_id=$7,version=version+1 WHERE id::text=$1 AND version=$8`,
				id, in.Name, in.Format, in.Enabled, in.DefaultSeverity, nullID(in.AssetID), nullID(in.EscalationPolicyID), in.Version)
			if err == nil && tag.RowsAffected() == 0 {
				return httpError{409, "The integration changed or was removed"}
			}
		}
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpError{409, "An integration with that name exists"}
			}
			if errors.As(err, &pg) && pg.Code == "23503" {
				return httpError{400, "Unknown escalation policy"}
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.integration.save", id, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	out, _ := m.scanIntegration(ctx, m.DB.QueryRow(ctx, `SELECT `+integrationColumns+` FROM incident_integrations WHERE id::text=$1`, id))
	if token != "" {
		platform.JSON(w, 201, IntegrationCreated{Integration: out, Token: token})
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) deleteIntegration(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	err := m.tx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM incident_integrations WHERE id::text=$1`, r.PathValue("id"))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "Integration not found"}
		}
		return platform.AuditTx(r.Context(), tx, r, "incident.integration.delete", r.PathValue("id"), "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) rotateIntegration(w http.ResponseWriter, r *http.Request) {
	if !manage(w, r) {
		return
	}
	token, digest := newToken()
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE incident_integrations SET token_digest=$2,token_hint=$3,version=version+1 WHERE id::text=$1`, r.PathValue("id"), digest, token[len(token)-4:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{404, "Integration not found"}
		}
		return platform.AuditTx(ctx, tx, r, "incident.integration.token", r.PathValue("id"), "success", nil, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	out, _ := m.scanIntegration(ctx, m.DB.QueryRow(ctx, `SELECT `+integrationColumns+` FROM incident_integrations WHERE id::text=$1`, r.PathValue("id")))
	platform.JSON(w, 200, IntegrationCreated{Integration: out, Token: token})
}

// bucket is a token bucket per integration: 60 a minute, bursts of 120.
type bucket struct {
	mu    sync.Mutex
	level map[string]float64
	at    map[string]time.Time
}

var inboundLimit = &bucket{level: map[string]float64{}, at: map[string]time.Time{}}

func (b *bucket) take(key string, now time.Time, n int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if last, ok := b.at[key]; ok {
		b.level[key] = minf(120, b.level[key]+now.Sub(last).Seconds())
	} else {
		b.level[key] = 120
	}
	b.at[key] = now
	if b.level[key] < float64(n) {
		return false
	}
	b.level[key] -= float64(n)
	return true
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// inboundEvent is one event of a delivery, whatever its format.
type inboundEvent struct {
	DedupKey, Action, Summary, Severity, Source string
	Details                                     map[string]any
	Links                                       []map[string]string
}

// InboundAccepted answers a delivery.
type InboundAccepted struct {
	Status    string   `json:"status"`
	DedupKeys []string `json:"dedupKeys"`
	// Duplicates are events that repeat the last one processed for their
	// deduplication key within the duplicate window (Performance settings):
	// answered, not queued again. "duplicate" is the status when all are.
	Duplicates int `json:"duplicates,omitempty"`
}

func (m *Module) receiveEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("integration")
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Token "))
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ") {
		token = strings.TrimSpace(r.Header.Get("Authorization")[7:])
	}
	var digest []byte
	var format string
	var enabled bool
	var of int64
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT token_digest,format,enabled,tenant_id FROM incident_integrations WHERE id::text=$1`, id).Scan(&digest, &format, &enabled, &of)
	sum := sha256.Sum256([]byte(token))
	if err != nil || token == "" || subtle.ConstantTimeCompare(sum[:], digest) != 1 {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "incident integration", Action: "auth.failed", Resource: "incident integration " + id, Outcome: "denied", Category: "authentication", Address: platform.ClientAddress(r)})
		platform.Error(w, 401, "Send the integration's token as Authorization: Token <token>")
		return
	}
	// From here on this is the work of the integration's tenant.
	ctx, live := m.ofHook(ctx, of)
	if !enabled || !live {
		platform.Error(w, 503, "This integration is disabled")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		platform.Error(w, 413, "Send at most 256 KiB")
		return
	}
	events, err := parseEvents(format, body)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE incident_integrations SET last_error=$2 WHERE id::text=$1`, id, err.Error())
		platform.Error(w, 400, err.Error())
		return
	}
	// An alert storm repeats the same events: an event identical to the
	// last one processed for its deduplication key within the duplicate
	// window is answered without queueing it again. Only the latest event
	// per key is remembered, so a trigger after a resolve is always queued.
	owner := tenant.Of(ctx)
	out := InboundAccepted{Status: "queued", DedupKeys: []string{}}
	type mark struct{ key, digest string }
	var fresh []inboundEvent
	var marks []mark
	for _, e := range events {
		raw, _ := json.Marshal(e)
		sum := sha256.Sum256(raw)
		mk := mark{id + ":" + e.DedupKey, base64.RawURLEncoding.EncodeToString(sum[:])}
		out.DedupKeys = append(out.DedupKeys, e.DedupKey)
		if _, dup := m.Limits.Duplicate(ctx, owner, "alert", mk.key, mk.digest); dup {
			out.Duplicates++
			continue
		}
		fresh, marks = append(fresh, e), append(marks, mk)
	}
	if len(fresh) == 0 {
		out.Status = "duplicate"
		platform.JSON(w, 202, out)
		return
	}
	if !inboundLimit.take(id, m.now(), len(fresh)) || m.Limits.Over(ctx, owner, perfcache.LimitWebhook, "incidents:"+id, len(fresh)) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many events for this integration; try again in a minute")
		return
	}
	refs := make([]int64, len(fresh))
	err = m.tx(ctx, func(tx pgx.Tx) error {
		for i, e := range fresh {
			details, _ := json.Marshal(e.Details)
			links, _ := json.Marshal(e.Links)
			var ref int64
			if err := tx.QueryRow(ctx, `INSERT INTO incident_inbound(integration_id,dedup_key,action,summary,severity,source,details,links) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
				id, e.DedupKey, e.Action, e.Summary, e.Severity, e.Source, details, links).Scan(&ref); err != nil {
				return err
			}
			refs[i] = ref
			if _, err := tx.Exec(ctx, `INSERT INTO incident_signal_queue(kind,ref,event) VALUES('event',$1,$2)`, strconv.FormatInt(ref, 10), map[string]string{"trigger": "open", "acknowledge": "acknowledge", "resolve": "resolve"}[e.Action]); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE incident_integrations SET last_event_at=now(),events_total=events_total+$2,last_error='' WHERE id::text=$1`, id, len(fresh))
		return err
	})
	if err != nil {
		platform.Error(w, 500, "Could not queue the events")
		return
	}
	// Each mark carries its row's ID, so one committed late never replaces
	// a newer event's mark.
	for i, mk := range marks {
		m.Limits.Delivered(ctx, owner, "alert", mk.key, refs[i], mk.digest, "queued")
	}
	m.signal()
	platform.JSON(w, 202, out)
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// parseEvents reads a delivery in an integration's format.
func parseEvents(format string, body []byte) ([]inboundEvent, error) {
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, errors.New("send a JSON object")
	}
	out := []inboundEvent{}
	switch format {
	case "events_v2":
		e := inboundEvent{Action: str(v["event_action"]), DedupKey: str(v["dedup_key"]), Details: map[string]any{}}
		p, _ := v["payload"].(map[string]any)
		if p != nil {
			e.Summary, e.Severity, e.Source = str(p["summary"]), str(p["severity"]), str(p["source"])
			if d, ok := p["custom_details"].(map[string]any); ok {
				e.Details = d
			}
		}
		if links, ok := v["links"].([]any); ok {
			for _, l := range links {
				if lm, ok := l.(map[string]any); ok && strings.HasPrefix(str(lm["href"]), "https://") {
					e.Links = append(e.Links, map[string]string{"href": str(lm["href"]), "text": clip(str(lm["text"]), 200)})
				}
			}
		}
		out = append(out, e)
	case "alertmanager", "grafana":
		list, _ := v["alerts"].([]any)
		if len(list) == 0 || len(list) > 100 {
			return nil, errors.New("send 1–100 alerts")
		}
		for _, a := range list {
			am, _ := a.(map[string]any)
			labels, _ := am["labels"].(map[string]any)
			annotations, _ := am["annotations"].(map[string]any)
			e := inboundEvent{DedupKey: str(am["fingerprint"]), Action: "trigger", Details: map[string]any{}, Source: str(labels["instance"])}
			if str(am["status"]) == "resolved" {
				e.Action = "resolve"
			}
			for k, x := range labels {
				e.Details["label."+k] = str(x)
			}
			for k, x := range annotations {
				e.Details["annotation."+k] = str(x)
			}
			e.Summary = str(annotations["summary"])
			if e.Summary == "" {
				e.Summary = str(labels["alertname"])
			}
			e.Severity = str(labels["severity"])
			if g := str(am["generatorURL"]); strings.HasPrefix(g, "https://") {
				e.Links = append(e.Links, map[string]string{"href": g, "text": "Source"})
			}
			if e.DedupKey == "" {
				keys := make([]string, 0, len(labels))
				for k := range labels {
					keys = append(keys, k+"="+str(labels[k]))
				}
				slices.Sort(keys)
				sum := sha256.Sum256([]byte(strings.Join(keys, ",")))
				e.DedupKey = fmt.Sprintf("%x", sum[:8])
			}
			out = append(out, e)
		}
	case "generic":
		e := inboundEvent{Action: str(v["action"]), DedupKey: str(v["dedupKey"]), Summary: str(v["title"]), Severity: str(v["severity"]), Details: map[string]any{}}
		if e.Action == "" {
			e.Action = "trigger"
		}
		if d, ok := v["details"].(map[string]any); ok {
			e.Details = d
		}
		out = append(out, e)
	}
	for i := range out {
		e := &out[i]
		if !slices.Contains([]string{"trigger", "acknowledge", "resolve"}, e.Action) {
			return nil, errors.New("event_action must be trigger, acknowledge or resolve")
		}
		if e.Action == "trigger" && strings.TrimSpace(e.Summary) == "" {
			return nil, errors.New("a trigger needs a summary")
		}
		if e.DedupKey == "" {
			if e.Action != "trigger" {
				return nil, errors.New("acknowledge and resolve need the dedup_key of the trigger")
			}
			sum := sha256.Sum256([]byte(e.Summary + "|" + e.Source))
			e.DedupKey = fmt.Sprintf("%x", sum[:8])
		}
		e.DedupKey, e.Summary, e.Source, e.Severity = clip(e.DedupKey, 255), clip(e.Summary, 1024), clip(e.Source, 255), clip(strings.ToLower(e.Severity), 20)
	}
	return out, nil
}

// handleInbound turns a queued inbound event into a signal: triggers go
// through the event rules (or the integration's own routing), acknowledge
// and resolve act on the key's open incident as the integration.
func (m *Module) handleInbound(ctx context.Context, tx pgx.Tx, ref string) error {
	var integration, name, key, action, summary, severity, source, policy, asset string
	var defaultSeverity int
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT x.id::text,x.name,e.dedup_key,e.action,e.summary,e.severity,e.source,e.details,x.default_severity,COALESCE(x.escalation_policy_id::text,''),COALESCE(x.asset_id::text,'')
 FROM incident_inbound e JOIN incident_integrations x ON x.id=e.integration_id WHERE e.id::text=$1`, ref).
		Scan(&integration, &name, &key, &action, &summary, &severity, &source, &raw, &defaultSeverity, &policy, &asset)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	details := map[string]any{}
	_ = json.Unmarshal(raw, &details)
	s := Signal{Source: "event", Key: integration + ":" + key, Title: summary, Integration: integration, SourceName: source, Details: map[string]string{}, Level: map[string]string{"critical": "critical", "error": "warning", "warning": "warning"}[severity]}
	if s.Level == "" {
		s.Level = "info"
	}
	for k, v := range details {
		s.Details[k] = clip(str(v), 2000)
	}
	s.Severity = map[string]int{"critical": 2, "error": 3, "warning": 3, "info": 4}[severity]
	if s.Severity == 0 {
		s.Severity = defaultSeverity
	}
	s.EventID, _ = strconv.ParseInt(ref, 10, 64)
	if asset != "" {
		s.Resources = []Resource{{Kind: "asset", ID: asset, AssetID: asset, Name: name}}
	}
	a := Actor{Kind: "integration", ID: integration, Name: name}
	if action != "trigger" {
		var id string
		err := tx.QueryRow(ctx, `SELECT id::text FROM incidents WHERE dedup_key=$1 AND state<>'resolved'`, "event:"+s.Key).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if action == "resolve" {
			return m.transition(ctx, tx, id, "resolved", a, "Resolved by "+name, "event")
		}
		var state string
		_ = tx.QueryRow(ctx, `SELECT state FROM incidents WHERE id::text=$1`, id).Scan(&state)
		if state == "triggered" {
			return m.transition(ctx, tx, id, "acknowledged", a, "Acknowledged by "+name, "")
		}
		return nil
	}
	rules, err := m.rules(ctx, tx)
	if err != nil {
		return err
	}
	applied := decide(rules, s)
	rule := Rule{Action: "incident", AutoResolve: true, EscalationPolicyID: policy, AssetID: asset}
	if len(applied) > 0 {
		rule = applied[len(applied)-1]
		if rule.Action == "ignore" {
			return nil
		}
		if rule.EscalationPolicyID == "" {
			rule.EscalationPolicyID = policy
		}
	}
	id, err := m.openOrJoin(ctx, tx, s, rule)
	if err == nil && id != "" {
		_, err = tx.Exec(ctx, `UPDATE incidents SET integration_id=COALESCE(integration_id,$2::uuid) WHERE id::text=$1`, id, integration)
	}
	return err
}
