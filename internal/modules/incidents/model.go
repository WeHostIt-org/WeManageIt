package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Incident is one problem a person owns.
type Incident struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Severity int    `json:"severity"`
	Urgency  string `json:"urgency"`
	State    string `json:"state"`
	Source   string `json:"source"`
	DedupKey string `json:"dedupKey"`
	RuleID   string `json:"ruleId,omitempty"`
	// IntegrationID is the inbound integration that opened it.
	IntegrationID      string     `json:"integrationId,omitempty"`
	EscalationPolicyID string     `json:"escalationPolicyId,omitempty"`
	EscalationPolicy   string     `json:"escalationPolicy,omitempty"`
	EscalationStep     int        `json:"escalationStep"`
	EscalationRound    int        `json:"escalationRound"`
	NextEscalationAt   *time.Time `json:"nextEscalationAt"`
	// Suppressed is maintenance or rule when nobody is paged for it.
	Suppressed  string `json:"suppressed"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	// MadeIn is the id of the workspace it was declared in, such as
	// infrastructure, when that is not Incidents. Workspaces are all it
	// belongs to; only the list says them.
	MadeIn         string     `json:"madeIn,omitempty"`
	Workspaces     []string   `json:"workspaces,omitempty"`
	SignalCount    int        `json:"signalCount"`
	LastSignalAt   time.Time  `json:"lastSignalAt"`
	TriggeredAt    time.Time  `json:"triggeredAt"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt"`
	MitigatedAt    *time.Time `json:"mitigatedAt"`
	ResolvedAt     *time.Time `json:"resolvedAt"`
	AcknowledgedBy string     `json:"acknowledgedBy,omitempty"`
	ResolvedBy     string     `json:"resolvedBy,omitempty"`
	ResolveReason  string     `json:"resolveReason"`
	MergedInto     string     `json:"mergedInto,omitempty"`
	CreatedBy      string     `json:"createdBy,omitempty"`
	Version        int        `json:"version"`
	UpdatedAt      time.Time  `json:"updatedAt"`

	Resources  []Resource  `json:"resources"`
	Responders []Responder `json:"responders"`
	// Can lists what the viewer may do: acknowledge, resolve, edit, merge,
	// review, manage.
	Can []string `json:"can,omitempty"`
	// Runbooks, Pages and the like are added by the detail read.
	Runbooks []Runbook `json:"runbooks,omitempty"`
	// SuggestedRunbooks are the Runbooks offered for it and its runs.
	SuggestedRunbooks any           `json:"suggestedRunbooks,omitempty"`
	Pages             *PagesSummary `json:"pages,omitempty"`
	Commander         string        `json:"commander,omitempty"`
	// Notify is the Notifications route that opened it and the events
	// that opened or joined it, when an Escalate step did.
	Notify *NotifyOrigin `json:"notify,omitempty"`
}

// Resource is something an incident is about: a permission kind (server,
// stack, swarm, uptime-monitor, backup-policy …), a workspace item
// (workspace_item, id kind:id) or an inventory asset.
type Resource struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId,omitempty"`
	AssetID       string `json:"assetId,omitempty"`
}

// Responder is a person on an incident.
type Responder struct {
	UserID         string     `json:"userId"`
	Username       string     `json:"username"`
	Role           string     `json:"role"`
	AddedBy        string     `json:"addedBy"`
	AddedAt        time.Time  `json:"addedAt"`
	AcknowledgedAt *time.Time `json:"acknowledgedAt"`
}

// PagesSummary counts an incident's pages by state.
type PagesSummary struct {
	Sent    int `json:"sent"`
	Pending int `json:"pending"`
	Failed  int `json:"failed"`
	// Delivered and Acknowledged are among the sent ones.
	Delivered    int `json:"delivered"`
	Acknowledged int `json:"acknowledged"`
}

// Event is one entry of an incident's own timeline.
type Event struct {
	ID        int64          `json:"id"`
	At        time.Time      `json:"at"`
	Kind      string         `json:"kind"`
	ActorKind string         `json:"actorKind"`
	ActorID   string         `json:"actorId,omitempty"`
	ActorName string         `json:"actorName"`
	Body      string         `json:"body"`
	Data      map[string]any `json:"data"`
	Pinned    bool           `json:"pinned"`
	EditedAt  *time.Time     `json:"editedAt,omitempty"`
	Deleted   bool           `json:"deleted,omitempty"`
}

// Actor is who did something.
type Actor struct {
	Kind, ID, Name string
}

var system = Actor{Kind: "system", Name: "WeManageIt"}

const incidentColumns = `i.id,i.number,i.title,i.summary,i.severity,i.urgency,i.state,i.source,i.dedup_key,COALESCE(i.rule_id::text,''),COALESCE(i.integration_id::text,''),
 COALESCE(i.escalation_policy_id::text,''),i.escalation_step,i.escalation_round,i.next_escalation_at,i.suppressed,COALESCE(i.workspace_id::text,''),i.signal_count,i.last_signal_at,
 i.triggered_at,i.acknowledged_at,i.mitigated_at,i.resolved_at,COALESCE((SELECT username FROM users WHERE id=i.acknowledged_by),''),COALESCE((SELECT username FROM users WHERE id=i.resolved_by),''),
 i.resolve_reason,COALESCE(i.merged_into::text,''),i.created_by_name,i.version,i.updated_at,i.made_in`

func scanIncident(row pgx.Row) (Incident, error) {
	var i Incident
	err := row.Scan(&i.ID, &i.Number, &i.Title, &i.Summary, &i.Severity, &i.Urgency, &i.State, &i.Source, &i.DedupKey, &i.RuleID, &i.IntegrationID,
		&i.EscalationPolicyID, &i.EscalationStep, &i.EscalationRound, &i.NextEscalationAt, &i.Suppressed, &i.WorkspaceID, &i.SignalCount, &i.LastSignalAt,
		&i.TriggeredAt, &i.AcknowledgedAt, &i.MitigatedAt, &i.ResolvedAt, &i.AcknowledgedBy, &i.ResolvedBy,
		&i.ResolveReason, &i.MergedInto, &i.CreatedBy, &i.Version, &i.UpdatedAt, &i.MadeIn)
	i.Resources, i.Responders = []Resource{}, []Responder{}
	return i, err
}

type rowsQuerier interface {
	querier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// byRef reads one incident by its UUID or number, with its resources and
// responders.
func (m *Module) byRef(ctx context.Context, q rowsQuerier, ref string) (Incident, error) {
	where := "i.id::text=$1"
	if _, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(ref), "INC-"), 10, 64); err == nil {
		where = "i.number::text=$1"
		ref = strings.TrimPrefix(strings.ToUpper(ref), "INC-")
	}
	i, err := scanIncident(q.QueryRow(ctx, `SELECT `+incidentColumns+` FROM incidents i WHERE `+where, ref))
	if errors.Is(err, pgx.ErrNoRows) {
		return i, errNotFound
	}
	if err != nil {
		return i, err
	}
	if err = m.attach(ctx, q, []*Incident{&i}); err != nil {
		return i, err
	}
	return i, nil
}

// attach loads resources and responders for incidents.
func (m *Module) attach(ctx context.Context, q rowsQuerier, list []*Incident) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]string, len(list))
	index := map[string]*Incident{}
	for n, i := range list {
		ids[n] = i.ID
		index[i.ID] = i
	}
	rows, err := q.Query(ctx, `SELECT incident_id::text,kind,resource_id,name,COALESCE(environment_id::text,''),COALESCE(asset_id::text,'') FROM incident_resources
 WHERE incident_id::text=ANY($1) ORDER BY kind,name`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id string
		var r Resource
		if err = rows.Scan(&id, &r.Kind, &r.ID, &r.Name, &r.EnvironmentID, &r.AssetID); err != nil {
			rows.Close()
			return err
		}
		index[id].Resources = append(index[id].Resources, r)
	}
	rows.Close()
	rows, err = q.Query(ctx, `SELECT r.incident_id::text,r.user_id::text,u.username,r.role,r.added_by,r.added_at,r.acknowledged_at FROM incident_responders r JOIN users u ON u.id=r.user_id
 WHERE r.incident_id::text=ANY($1) ORDER BY r.role='commander' DESC,r.added_at`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var p Responder
		if err = rows.Scan(&id, &p.UserID, &p.Username, &p.Role, &p.AddedBy, &p.AddedAt, &p.AcknowledgedAt); err != nil {
			return err
		}
		index[id].Responders = append(index[id].Responders, p)
		if p.Role == "commander" {
			index[id].Commander = p.Username
		}
	}
	return rows.Err()
}

// addEvent writes a timeline entry.
func addEvent(ctx context.Context, tx pgx.Tx, incidentID, kind string, a Actor, body string, data map[string]any) (int64, error) {
	if data == nil {
		data = map[string]any{}
	}
	raw, _ := json.Marshal(data)
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO incident_events(incident_id,kind,actor_kind,actor_id,actor_name,body,data) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		incidentID, kind, a.Kind, a.ID, a.Name, body, raw).Scan(&id)
	return id, err
}

func scanEvent(row pgx.Row) (Event, error) {
	var e Event
	var raw []byte
	err := row.Scan(&e.ID, &e.At, &e.Kind, &e.ActorKind, &e.ActorID, &e.ActorName, &e.Body, &raw, &e.Pinned, &e.EditedAt, &e.Deleted)
	e.Data = map[string]any{}
	_ = json.Unmarshal(raw, &e.Data)
	if e.Deleted {
		e.Body = ""
	}
	return e, err
}

const eventColumns = `id,at,kind,actor_kind,actor_id,actor_name,body,data,pinned,edited_at,deleted`
