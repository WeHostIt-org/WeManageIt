package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Rights for changes (CP2).
const (
	// ProvisionRight creates servers on connections that allow changes,
	// within their rails, and protects servers.
	ProvisionRight = "cloud.provision"
	// DestroyRight destroys servers WeManageIt created, on connections that
	// allow it. Separated from administration.
	DestroyRight = "cloud.destroy"
	// ApprovalKind is Cloud's kind in Approvals.
	ApprovalKind = "cloud"
)

// Limits on changes.
const (
	// destroyCap is the most destroys per connection in an hour, manual
	// and automatic together: there is no bulk destroy beyond it.
	destroyCap = 5
	// recoveryWindow is how long WeManageIt looks for a server whose
	// create answer never came before it calls the outcome unknown. It
	// never creates the server again.
	recoveryWindow = 15 * time.Minute
	// catalogMaxAge is the oldest catalog a create's price is taken from;
	// the catalog is read every 6 hours.
	catalogMaxAge = 24 * time.Hour
)

// schemaV2 is CP2: operations (each create's ID is its idempotency key,
// written to the provider as the wmi-op tag) and the enrolment key and
// deadline of a server WeManageIt created.
const schemaV2 = `
CREATE TABLE cloud_operations(
 id uuid PRIMARY KEY,
 provider_id uuid NOT NULL REFERENCES cloud_providers(id),
 server_id uuid NOT NULL REFERENCES cloud_servers(id),
 kind text NOT NULL CHECK(kind IN ('create','destroy')),
 origin text NOT NULL DEFAULT 'manual' CHECK(origin IN ('manual','autoscale')),
 state text NOT NULL CHECK(state IN ('approval','queued','sending','sent','done','failed','unknown','rejected','cancelled')),
 request jsonb NOT NULL DEFAULT '{}',
 approval_id text NOT NULL DEFAULT '', key_id text NOT NULL DEFAULT '',
 monthly bigint NOT NULL DEFAULT 0,
 requested_by text NOT NULL DEFAULT '', requested_by_id text NOT NULL DEFAULT '', answered_by text NOT NULL DEFAULT '',
 message text NOT NULL DEFAULT '', answer text NOT NULL DEFAULT '',
 attempts integer NOT NULL DEFAULT 0, pool_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(), sent_at timestamptz, finished_at timestamptz);
CREATE UNIQUE INDEX cloud_operations_one_open ON cloud_operations(server_id) WHERE state IN ('approval','queued','sending','sent');
CREATE INDEX cloud_operations_open ON cloud_operations(state, created_at) WHERE state IN ('approval','queued','sending','sent');
CREATE INDEX cloud_operations_provider ON cloud_operations(provider_id, created_at);
ALTER TABLE cloud_servers ADD COLUMN key_id text NOT NULL DEFAULT '', ADD COLUMN enrol_by timestamptz, ADD COLUMN message text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('cloud',2);`

// Operation is one create, destroy, resize, stop or start.
type Operation struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerId"`
	Connection string `json:"connection"`
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	Kind       string `json:"kind"`
	Origin     string `json:"origin"`
	// State: approval (waiting for Approvals), queued, sending (claimed,
	// the request may be on its way), sent (the answer did not arrive;
	// WeManageIt looks the server up by its wmi-op tag, never creating it
	// again), done, failed, unknown (not found after the recovery window:
	// it may exist), rejected or cancelled.
	State       string            `json:"state"`
	Request     map[string]string `json:"request"`
	ApprovalID  string            `json:"approvalId"`
	Monthly     string            `json:"monthly"`
	Currency    string            `json:"currency"`
	RequestedBy string            `json:"requestedBy"`
	AnsweredBy  string            `json:"answeredBy"`
	Message     string            `json:"message"`
	Answer      string            `json:"answer"`
	PoolID      string            `json:"poolId"`
	CreatedAt   time.Time         `json:"createdAt"`
	SentAt      *time.Time        `json:"sentAt"`
	FinishedAt  *time.Time        `json:"finishedAt"`
}

const operationColumns = `o.id::text,o.provider_id::text,p.name,o.server_id::text,s.name,o.kind,o.origin,o.state,o.request,o.approval_id,o.monthly,p.currency,
 o.requested_by,o.answered_by,o.message,o.answer,o.pool_id,o.created_at,o.sent_at,o.finished_at`

func scanOperation(row pgx.Row) (Operation, error) {
	var o Operation
	var req []byte
	var monthly int64
	err := row.Scan(&o.ID, &o.ProviderID, &o.Connection, &o.ServerID, &o.ServerName, &o.Kind, &o.Origin, &o.State, &req, &o.ApprovalID, &monthly, &o.Currency,
		&o.RequestedBy, &o.AnsweredBy, &o.Message, &o.Answer, &o.PoolID, &o.CreatedAt, &o.SentAt, &o.FinishedAt)
	o.Request = map[string]string{}
	_ = json.Unmarshal(req, &o.Request)
	o.Monthly = formatMicros(monthly)
	return o, err
}

func (m *Module) operation(ctx context.Context, id string) (Operation, error) {
	return scanOperation(m.DB.QueryRow(ctx, `SELECT `+operationColumns+` FROM cloud_operations o JOIN cloud_providers p ON p.id=o.provider_id JOIN cloud_servers s ON s.id=o.server_id WHERE o.id::text=$1`, id))
}

func (m *Module) listOperations(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOf(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := `SELECT ` + operationColumns + ` FROM cloud_operations o JOIN cloud_providers p ON p.id=o.provider_id JOIN cloud_servers s ON s.id=o.server_id`
	args := []any{}
	if readable := m.readable(ctx, v); readable != nil {
		args = append(args, readable)
		q += ` WHERE s.environment_id::text = ANY($1)`
	}
	q += ` ORDER BY o.created_at DESC LIMIT 500`
	rows, err := m.DB.Query(ctx, q, args...)
	if err != nil {
		platform.Error(w, 500, "Could not read Cloud activity")
		return
	}
	defer rows.Close()
	out := []Operation{}
	for rows.Next() {
		o, err := scanOperation(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read Cloud activity")
			return
		}
		out = append(out, o)
	}
	platform.JSON(w, 200, out)
}

// may says whether a person holds a right (administrators hold every one
// that is not separated; separated rights are checked by HasRight).
func (m *Module) may(ctx context.Context, u platform.User, right string) bool {
	if m.HasRight != nil && m.HasRight(ctx, u.ID, right) {
		return true
	}
	return u.Role == "admin" && right != DestroyRight
}

// CreateInput asks for a new server.
type CreateInput struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Location   string `json:"location"`
	Image      string `json:"image"`
	// Count creates several alike, named name-1, name-2 and so on.
	Count int `json:"count"`
	// TTLHours destroys the server by itself after so many hours; 0 keeps
	// it.
	TTLHours int `json:"ttlHours"`
	// Check answers what would be done, with every check, and does nothing.
	Check bool `json:"check"`
	Extras
}

// usage is what WeManageIt created on a connection and still counts:
// every server not certainly gone, including ones asked for and ones whose
// create outcome is unknown, and their estimated monthly cost.
func usage(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, provider, exclude string) (count int, monthly int64, err error) {
	// A server with a resize waiting counts at the larger of its price and
	// the new one, from the moment it is asked for until it is done: a
	// create in between cannot use the headroom the resize will take.
	// Snapshots, volumes and addresses WeManageIt created cost as well,
	// from the moment one is asked for.
	err = q.QueryRow(ctx, `SELECT count(*),COALESCE(sum(GREATEST(s.monthly,COALESCE((SELECT max(o.monthly) FROM cloud_operations o
 WHERE o.server_id=s.id AND o.kind='resize' AND o.state IN ('approval','queued','sending','sent')),0))),0)::bigint
 +(SELECT COALESCE(sum(x.monthly),0) FROM cloud_resources x WHERE x.provider_id::text=$1 AND x.origin='created' AND x.gone_at IS NULL)::bigint
 +(SELECT COALESCE(sum(o.monthly),0) FROM cloud_operations o WHERE o.provider_id::text=$1 AND o.kind='snapshot' AND o.state IN ('approval','queued','sending','sent'))::bigint
 +(SELECT COALESCE(sum(o.monthly),0) FROM cloud_resource_operations o WHERE o.provider_id::text=$1 AND o.kind='create' AND o.state IN ('approval','queued','sending','sent'))::bigint
 FROM cloud_servers s WHERE s.provider_id::text=$1 AND s.origin='created' AND s.id::text<>$2 AND s.state = ANY($3)`,
		provider, exclude, liveStates).Scan(&count, &monthly)
	return
}

// railError is a request the rails or settings refuse; price says the
// price is unknown or too old, which stops a pool's autoscaler.
type railError struct {
	msg   string
	price bool
}

func (e railError) Error() string { return e.msg }

// checkRails checks one more server of a type at a location against the
// connection's rails, under the connection's lock.
func (m *Module) checkRails(ctx context.Context, tx pgx.Tx, c Connection, typ, location, exclude string) (monthly int64, vcpus, memoryMB int, err error) {
	price, vcpus, memoryMB, known := m.priceOf(ctx, tx, c.ID, typ, location)
	if !known {
		return 0, 0, 0, railError{"The price of " + typ + " at " + location + " is not known; read the catalog again", true}
	}
	// A price read long ago may no longer be the provider's.
	var readAt time.Time
	if err := tx.QueryRow(ctx, `SELECT read_at FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind='type' AND item=$2`, c.ID, typ).Scan(&readAt); err != nil || m.now().Sub(readAt) > catalogMaxAge {
		return 0, 0, 0, railError{"The catalog's prices were last read more than a day ago; read the catalog again", true}
	}
	if vcpus > c.MaxVCPUs || memoryMB > c.MaxMemoryGB*1024 {
		return 0, 0, 0, railError{msg: fmt.Sprintf("%s is larger than the connection allows (%d vCPU, %d GB)", typ, c.MaxVCPUs, c.MaxMemoryGB)}
	}
	count, total, err := usage(ctx, tx, c.ID, exclude)
	if err != nil {
		return 0, 0, 0, err
	}
	if count+1 > c.MaxServers {
		return 0, 0, 0, railError{msg: fmt.Sprintf("The connection allows at most %d servers created by WeManageIt", c.MaxServers)}
	}
	max, _ := parseMicros(c.MaxMonthly)
	if total+price > max {
		return 0, 0, 0, railError{msg: fmt.Sprintf("This would bring the estimated monthly cost to %s %s, above the connection's %s", formatMicros(total+price), c.Currency, c.MaxMonthly)}
	}
	return price, vcpus, memoryMB, nil
}

func (m *Module) lockProvider(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.cloud.provider:' || $1))`, id)
	return err
}

// gate asks the Change Calendar.
func (m *Module) gate(ctx context.Context, u platform.User, kind, label string, servers []string, automatic bool) error {
	if m.ChangeGate == nil {
		return nil
	}
	return m.ChangeGate(ctx, u, kind, label, servers, automatic)
}

func (m *Module) createServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Creating cloud servers needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.TTLHours != 0 && !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "A time to live destroys the server by itself, so it needs the Destroy Cloud Servers right")
		return
	}
	a := m.asker(w, r, in.Check)
	o, code, msg := m.requestCreate(ctx, u, in, a, func(serverID string, details map[string]any) platform.AuditEntry {
		return platform.Entry(r, "cloud.server.create", serverID, "success", details)
	})
	a.answer(w, o, code, msg)
}

// requestCreate asks for a new server as u: through the API, or for a
// recovery drill's ephemeral target (RequestDrillServer). Every rail, the
// Change Calendar and the create Approval apply to both; a asks for
// the recent sign-in once the request is known to be valid (a drill, which
// asked for it when it started, passes none). code is 0 on success, -1 when
// the step-up answered,
// or the HTTP status, with why.
func (m *Module) requestCreate(ctx context.Context, u platform.User, in CreateInput, a *asker, audit func(serverID string, details map[string]any) platform.AuditEntry) (Operation, int, string) {
	in.Name = strings.TrimSpace(in.Name)
	if !hostname.MatchString(in.Name) {
		return Operation{}, 400, "The name is a host name: lower-case letters, digits and hyphens, up to 63"
	}
	if in.Count == 0 {
		in.Count = 1
	}
	if in.Count < 1 || in.Count > maxCount {
		return Operation{}, 400, fmt.Sprintf("Create 1 to %d servers at a time", maxCount)
	}
	names := []string{in.Name}
	if in.Count > 1 {
		if len(in.Name) > 60 {
			return Operation{}, 400, "The name is too long to number the servers"
		}
		names = names[:0]
		for i := 1; i <= in.Count; i++ {
			names = append(names, fmt.Sprintf("%s-%d", in.Name, i))
		}
	}
	if in.TTLHours < 0 || in.TTLHours > maxTTLHours {
		return Operation{}, 400, "A time to live is 1 hour to 30 days"
	}
	s, _, err := m.settings(ctx)
	if err != nil {
		return Operation{}, 500, "Could not read the Cloud settings"
	}
	if s.Paused {
		return Operation{}, 409, errPaused.Error()
	}
	c, err := m.connection(ctx, in.Connection)
	if err != nil {
		return Operation{}, 404, "There is no such provider connection"
	}
	if !c.Actions {
		return Operation{}, 409, "This connection does not allow changes; an administrator turns them on"
	}
	if in.TTLHours > 0 && !c.Destroy {
		return Operation{}, 409, "A time to live needs a connection that allows destroying servers"
	}
	for kind, item := range map[string]string{"location": in.Location, "image": in.Image} {
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_catalog_cache WHERE provider_id::text=$1 AND kind=$2 AND item=$3)`, c.ID, kind, item).Scan(&ok)
		if !ok {
			return Operation{}, 400, "Choose a " + kind + " from the connection's catalog"
		}
	}
	fields := map[string]string{"type": in.Type, "location": in.Location, "image": in.Image}
	if err := m.fields(ctx, c, in.Location, u.ID, in.Extras, fields); err != nil {
		return Operation{}, 400, err.Error()
	}
	if in.TTLHours > 0 {
		fields["ttlHours"] = itoa(in.TTLHours)
	}
	var taken bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE lower(name) = ANY($1)) OR EXISTS(SELECT 1 FROM cloud_servers WHERE lower(name) = ANY($1) AND state = ANY($2))`, names, liveStates).Scan(&taken)
	if taken {
		// A new server is linked to the Server its agent enrols as, by name.
		return Operation{}, 409, "A Server or cloud server already has this name"
	}
	if !a.signedIn() {
		return Operation{}, -1, ""
	}
	shown := strings.Join(names, ", ")
	label := "Create cloud server " + shown + " (" + in.Type + ", " + in.Location + ") on " + c.Name
	if err := m.gate(ctx, u, "cloud.server.create", label, nil, false); err != nil {
		return Operation{}, 409, err.Error()
	}
	const failed = "Could not ask for the server"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Operation{}, 500, failed
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		return Operation{}, 500, failed
	}
	state, approvedBy := "queued", a.approvedBy(s)
	if s.ApproveCreate && approvedBy == "" {
		state = "approval"
	}
	var first string
	var each int64
	if a != nil && (a.check || a.flow) {
		// The price is part of what is approved.
		each, _, _, err = m.checkRails(ctx, tx, c, in.Type, in.Location, "")
		var re railError
		if errors.As(err, &re) {
			return Operation{}, 409, re.msg
		}
		if err != nil {
			return Operation{}, 500, failed
		}
		more := ""
		if in.TTLHours > 0 {
			more += fmt.Sprintf(", destroyed by itself after %d hours", in.TTLHours)
		}
		if fields["firewallName"] != "" {
			more += ", behind the firewall " + fields["firewallName"]
		}
		if fields["flowName"] != "" {
			more += ", finished by the Flow " + fields["flowName"]
		}
		total := each * int64(len(names))
		if done, code, msg := m.settle(ctx, a, u, label+" with "+in.Image+", about "+formatMicros(total)+" "+c.Currency+" a month"+more, c.Currency, total, "create", c.ID, names, fields); done {
			return Operation{}, code, msg
		}
	}
	for _, name := range names {
		// Each server is checked with the ones before it already counted.
		monthly, vcpus, memoryMB, err := m.checkRails(ctx, tx, c, in.Type, in.Location, "")
		if err != nil {
			var re railError
			if errors.As(err, &re) {
				return Operation{}, 409, re.msg
			}
			return Operation{}, 500, failed
		}
		each = monthly
		serverID, opID := platform.ID(), platform.ID()
		if first == "" {
			first = opID
		}
		fields["name"] = name
		if len(names) > 1 {
			// One approval answers for all of them.
			fields["batch"] = first
		}
		req, _ := json.Marshal(fields)
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_servers(id,provider_id,name,origin,ownership,state,status,type,location,image,vcpus,memory_mb,monthly,created_by)
 VALUES($1::uuid,$2::uuid,$3,'created','this','requested','unknown',$4,$5,$6,$7,$8,$9,$10)`, serverID, c.ID, name, in.Type, in.Location, in.Image, vcpus, memoryMB, monthly, u.Username); err != nil {
			return Operation{}, 500, failed
		}
		if _, err = tx.Exec(ctx, labelsSQL, labelArgs(serverID, fields)...); err != nil {
			return Operation{}, 500, failed
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,request,monthly,requested_by,requested_by_id,created_at,answered_by)
 VALUES($1::uuid,$2::uuid,$3::uuid,'create',$4,$5,$6,$7,$8,$9,$10)`, opID, c.ID, serverID, state, req, monthly, u.Username, u.ID, m.now().UTC(), approvedBy); err != nil {
			return Operation{}, 500, failed
		}
		details := map[string]any{"operation": opID, "connection": c.Name, "name": name, "type": in.Type, "location": in.Location, "image": in.Image,
			"monthly": formatMicros(monthly) + " " + c.Currency, "approval": state == "approval"}
		if approvedBy != "" {
			details["approvedBy"] = approvedBy
		}
		for _, k := range []string{"firewallName", "flowName", "ttlHours", "role", "customer", "game"} {
			if fields[k] != "" {
				details[k] = fields[k]
			}
		}
		if err = platform.WriteAudit(ctx, tx, audit(serverID, details)); err != nil {
			return Operation{}, 500, failed
		}
	}
	if state == "approval" {
		text := fmt.Sprintf("%s asks to create %s (%s, %s, %s) on %s, about %s %s a month", u.Username, shown, in.Type, in.Location, in.Image, c.Name, formatMicros(each*int64(len(names))), c.Currency)
		if in.TTLHours > 0 {
			text += fmt.Sprintf(", destroyed by itself after %d hours", in.TTLHours)
		}
		if fields["flowName"] != "" {
			text += ", finished by the Flow " + fields["flowName"]
		}
		if err := m.openApproval(ctx, tx, s, u, first, "Create cloud server "+shown, text+"."); err != nil {
			return Operation{}, 409, err.Error()
		}
		if _, err = tx.Exec(ctx, `UPDATE cloud_operations SET approval_id=(SELECT approval_id FROM cloud_operations WHERE id::text=$1) WHERE request->>'batch'=$1`, first); err != nil {
			return Operation{}, 500, failed
		}
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return Operation{}, 500, failed
	}
	m.syncSoon("")
	o, _ := m.operation(ctx, first)
	return o, 0, ""
}

func (m *Module) openApproval(ctx context.Context, tx pgx.Tx, s Settings, u platform.User, opID, title, description string) error {
	a, err := m.approval(ctx, s, u, opID, title, description)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE cloud_operations SET approval_id=$2 WHERE id::text=$1`, opID, a)
	return err
}

// approval opens the approval of a change named opID.
func (m *Module) approval(ctx context.Context, s Settings, u platform.User, opID, title, description string) (string, error) {
	if m.OpenApproval == nil {
		return "", errors.New("This change needs approval, and Approvals are not available in this edition")
	}
	a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ApprovalKind, RunID: opID, Key: "change", SourceID: opID, SourceName: "Cloud",
		Title: title, Description: description, RequireAuth: true, DisallowSelf: !s.SelfApproval, Groups: s.ApprovalGroups, Roles: []string{"admin"}, Timeout: 24 * time.Hour, StartedBy: u})
	return a.ID, err
}

// ApprovalPermit: only administrators answer Cloud changes.
func (m *Module) ApprovalPermit(_ context.Context, _ approvals.Approval, u platform.User) (bool, string) {
	if u.Role != "admin" {
		return false, "Only administrators answer Cloud changes"
	}
	return true, ""
}

// ApprovalResolved queues an approved change, or closes a rejected one.
// The answer counts only for the approval opened for that change: the
// change's server and action never change after it is asked for.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	now := m.now().UTC()
	if a.ID == "" || (a.Kind != "" && a.Kind != ApprovalKind) {
		return
	}
	if a.State != "approved" {
		if tag, err := m.DB.Exec(ctx, `WITH done AS (UPDATE cloud_operations SET state='rejected',message=$2,answered_by=$3,finished_at=$4 WHERE (id::text=$1 OR request->>'batch'=$1) AND state='approval' AND approval_id=$5 RETURNING server_id,kind)
 UPDATE cloud_servers SET state='failed',message='Not approved' WHERE state='requested' AND id IN (SELECT server_id FROM done WHERE kind='create')`,
			a.RunID, clip(a.Failure(), 300), a.Responder, now, a.ID); err == nil && tag.RowsAffected() >= 0 {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_resource_operations SET state='rejected',message=$2,answered_by=$3,finished_at=$4 WHERE id::text=$1 AND state='approval' AND approval_id=$5`,
				a.RunID, clip(a.Failure(), 300), a.Responder, now, a.ID)
			_ = live.Publish(ctx, m.DB, "/cloud")
		}
		return
	}
	queued := int64(0)
	for _, q := range []string{`UPDATE cloud_operations SET state='queued',answered_by=$2 WHERE (id::text=$1 OR request->>'batch'=$1) AND state='approval' AND approval_id=$3`,
		`UPDATE cloud_resource_operations SET state='queued',answered_by=$2 WHERE id::text=$1 AND state='approval' AND approval_id=$3`} {
		if tag, err := m.DB.Exec(ctx, q, a.RunID, a.Responder, a.ID); err == nil {
			queued += tag.RowsAffected()
		}
	}
	if queued > 0 {
		_ = live.Publish(ctx, m.DB, "/cloud")
		m.syncSoon("")
	}
}

// DestroyInput confirms a destroy with the server's name.
type DestroyInput struct {
	Confirm string `json:"confirm"`
	// Snapshot takes a last snapshot first: nothing is destroyed until it
	// is finished.
	Snapshot bool `json:"snapshot"`
	// Check answers what would be done, with every check, and does nothing.
	Check bool `json:"check"`
}

// destroyOptions say how a destroy was asked for. Teardown is a recovery
// drill's own server (requestDestroy). Origin is manual, expiry (its time
// to live ended) or cleanup (it never enrolled); Ask sends one of those to
// Approvals, with Reason.
type destroyOptions struct {
	Teardown bool
	Snapshot bool
	Origin   string
	Ask      bool
	Reason   string
}

// destroyable says why a server may not be destroyed through WeManageIt,
// from its record alone; the provider's tags are checked as well before
// anything is sent.
func destroyable(s Server, c Connection) string {
	switch {
	case s.Origin != "created" || s.Ownership != "this" || s.ExternalID == "":
		return "WeManageIt destroys only servers it created itself"
	case s.Protected || s.ProviderProtected:
		return "This server is protected"
	case s.Volumes > 0:
		return "This server has data volumes attached; WeManageIt does not destroy it"
	case !c.Destroy:
		return "This connection does not allow destroying servers"
	case !slicesContains([]string{"booting", "enrolled", "enrol_failed"}, s.State):
		return "This server cannot be destroyed in its current state"
	}
	return ""
}

func slicesContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// owned fetches the server fresh from the provider and proves it is the
// one this WeManageIt created: both its installation tag and its server
// tag must match WeManageIt's record. Anything else in the account is never
// destroyed.
func (m *Module) owned(ctx context.Context, p Provider, s Server) (Machine, bool, error) {
	_, installation, err := m.settings(ctx)
	if err != nil {
		return Machine{}, false, err
	}
	x, found, err := p.Get(ctx, s.ExternalID)
	if err != nil || !found {
		return x, found, err
	}
	if x.Tags[tagInstall] != installation || x.Tags[tagServer] != s.ID || x.ID != s.ExternalID {
		return x, true, errOwnership
	}
	if x.Protected {
		return x, true, errors.New("The provider protects this server from deletion")
	}
	if x.Volumes > 0 {
		return x, true, errors.New("The server has data volumes attached")
	}
	return x, true, nil
}

var errOwnership = errors.New("The provider's tags on this server do not prove WeManageIt created it; nothing was destroyed")

// recentDestroys counts a connection's destroys in the last hour.
func (m *Module) recentDestroys(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, provider string) int {
	var n int
	_ = q.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE provider_id::text=$1 AND kind='destroy' AND created_at > $2 AND state NOT IN ('rejected','cancelled')`,
		provider, m.now().Add(-time.Hour)).Scan(&n)
	return n
}

func (m *Module) destroyServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, DestroyRight) {
		platform.Error(w, 403, "Destroying cloud servers needs the Destroy Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in DestroyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Holding the right is what lets a person act on any cloud server; the
	// checks below decide whether this one may be changed.
	sv, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	a := m.asker(w, r, in.Check)
	o, code, msg := m.requestDestroy(ctx, u, sv, in.Confirm, destroyOptions{Snapshot: in.Snapshot}, a, func(details map[string]any) platform.AuditEntry {
		return platform.Entry(r, "cloud.server.destroy", sv.ID, "success", details)
	})
	a.answer(w, o, code, msg)
}

// requestDestroy asks to destroy a server WeManageIt created, as u: through
// the API or when a recovery drill's ephemeral target is removed
// (RemoveDrillServer). Every check, the hourly cap, the Change Calendar and
// the destroy Approval apply to both; code is as for requestCreate.
//
// teardown is a recovery drill removing the server it made for itself
// (RemoveDrillServer): it is exempt from the Change Calendar and the
// hourly cap, and may be asked for while Cloud is paused (nothing is sent
// until Cloud is resumed), so a drill never leaves a paid server behind.
// The exemption is recorded in the audit entry; every other check and the
// destroy Approval still apply.
func (m *Module) requestDestroy(ctx context.Context, u platform.User, sv Server, confirm string, opts destroyOptions, a *asker, audit func(details map[string]any) platform.AuditEntry) (Operation, int, string) {
	teardown := opts.Teardown
	st, _, err := m.settings(ctx)
	if err != nil {
		return Operation{}, 500, "Could not read the Cloud settings"
	}
	if st.Paused && !teardown {
		return Operation{}, 409, errPaused.Error()
	}
	c, err := m.connection(ctx, sv.ProviderID)
	if err != nil {
		return Operation{}, 404, "There is no such provider connection"
	}
	if why := destroyable(sv, c); why != "" {
		return Operation{}, 409, why
	}
	if (a == nil || !a.check) && strings.TrimSpace(confirm) != sv.Name {
		return Operation{}, 400, "Type the server's name, " + sv.Name + ", to confirm"
	}
	if opts.Snapshot {
		if sv.PoolID != "" && opts.Origin == "" {
			// A pool's own policy takes the snapshot.
			return Operation{}, 409, "The pool's policy takes a last snapshot; this server cannot ask for its own"
		}
		if why := m.finalSnapshot(ctx, st, sv, c); why != "" {
			return Operation{}, 409, why
		}
	}
	if !teardown && m.recentDestroys(ctx, m.DB, c.ID) >= destroyCap {
		return Operation{}, 429, fmt.Sprintf("At most %d servers are destroyed on a connection in an hour", destroyCap)
	}
	p, _, err := m.provider(ctx, c.ID)
	if err != nil {
		return Operation{}, 502, err.Error()
	}
	if _, found, err := m.owned(ctx, p, sv); err != nil || !found {
		if err == nil {
			err = errors.New("The provider no longer has this server")
		}
		return Operation{}, 409, clip(err.Error(), 300)
	}
	if !a.signedIn() {
		return Operation{}, -1, ""
	}
	servers := []string{}
	if sv.EnvironmentID != "" {
		servers = append(servers, sv.EnvironmentID)
	}
	if !teardown {
		if err := m.gate(ctx, u, "cloud.server.destroy", "Destroy cloud server "+sv.Name+" on "+c.Name, servers, opts.Origin != ""); err != nil {
			return Operation{}, 409, err.Error()
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Operation{}, 500, "Could not ask for the destroy"
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		return Operation{}, 500, "Could not ask for the destroy"
	}
	if !teardown && m.recentDestroys(ctx, tx, c.ID) >= destroyCap {
		return Operation{}, 429, fmt.Sprintf("At most %d servers are destroyed on a connection in an hour", destroyCap)
	}
	label := "Destroy cloud server " + sv.Name + " (" + sv.Type + ", " + sv.Location + ", " + firstNonEmpty(sv.IPv4, "no address") + ") on " + c.Name
	if opts.Snapshot {
		label += " after a last snapshot"
	}
	if done, code, msg := m.settle(ctx, a, u, label+"; it cannot be undone", c.Currency, 0, "destroy", sv.ID, sv.ExternalID, opts.Snapshot); done {
		return Operation{}, code, msg
	}
	opID, state, approvedBy := platform.ID(), "queued", a.approvedBy(st)
	if st.ApproveDestroy && opts.Origin == "" && approvedBy == "" || opts.Ask {
		state = "approval"
	}
	fields := map[string]string{"name": sv.Name, "externalId": sv.ExternalID}
	if opts.Snapshot {
		fields["finalSnapshot"] = "wanted"
	}
	if teardown {
		// Read when the destroy is sent: the exemption holds then too.
		fields["teardown"] = "recovery-drill"
	}
	req, _ := json.Marshal(fields)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,state,request,requested_by,requested_by_id,created_at,origin,answered_by)
 VALUES($1::uuid,$2::uuid,$3::uuid,'destroy',$4,$5,$6,$7,$8,$9,$10)`, opID, c.ID, sv.ID, state, req, u.Username, u.ID, m.now().UTC(), firstNonEmpty(opts.Origin, "manual"), approvedBy); err != nil {
		if strings.Contains(err.Error(), "cloud_operations_one_open") {
			return Operation{}, 409, "This server already has a change waiting"
		}
		return Operation{}, 500, "Could not ask for the destroy"
	}
	if state == "approval" {
		text := fmt.Sprintf("%s asks to destroy %s (%s, %s) on %s. It cannot be undone.", u.Username, sv.Name, sv.Type, sv.Location, c.Name)
		if opts.Reason != "" {
			text += " " + opts.Reason + "."
		}
		if opts.Snapshot {
			text += " A last snapshot is taken first."
		}
		if err := m.openApproval(ctx, tx, st, u, opID, "Destroy cloud server "+sv.Name, text); err != nil {
			return Operation{}, 409, err.Error()
		}
	}
	details := map[string]any{"operation": opID, "connection": c.Name, "name": sv.Name, "externalId": sv.ExternalID, "approval": state == "approval", "snapshot": opts.Snapshot}
	if approvedBy != "" {
		details["approvedBy"] = approvedBy
	}
	if teardown {
		details["exemption"] = "automatic: a recovery drill removing its own server is exempt from the Change Calendar and the hourly destroy cap"
	}
	if err = platform.WriteAudit(ctx, tx, audit(details)); err != nil {
		return Operation{}, 500, "Could not ask for the destroy"
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return Operation{}, 500, "Could not ask for the destroy"
	}
	m.syncSoon("")
	o, _ := m.operation(ctx, opID)
	return o, 0, ""
}

// ProtectInput sets WeManageIt's own protection on a server.
type ProtectInput struct {
	Protected bool `json:"protected"`
	Version   int  `json:"version"`
}

func (m *Module) protectServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Protecting cloud servers needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in ProtectInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// Holding the right is what lets a person act on any cloud server; the
	// checks below decide whether this one may be changed.
	sv, ok := m.visible(w, r, viewer{user: u, admin: true}, r.PathValue("id"))
	if !ok {
		return
	}
	if !in.Protected && sv.Protected && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the protection")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_servers SET protected=$2,version=version+1 WHERE id::text=$1 AND version=$3`, sv.ID, in.Protected, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The server changed since you opened it; reload and try again")
		return
	}
	action := "cloud.server.unprotect"
	if in.Protected {
		action = "cloud.server.protect"
	}
	if err = platform.AuditTx(ctx, tx, r, action, sv.ID, "success", map[string]any{"name": sv.Name, "protected": sv.Protected}, map[string]any{"name": sv.Name, "protected": in.Protected}); err != nil {
		platform.Error(w, 500, "Could not save the protection")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the protection")
		return
	}
	out, _ := m.server(ctx, sv.ID)
	platform.JSON(w, 200, out)
}

func (m *Module) cancelOperation(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	o, err := m.operation(ctx, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such Cloud change")
		return
	}
	var by string
	_ = m.DB.QueryRow(ctx, `SELECT requested_by_id FROM cloud_operations WHERE id::text=$1`, o.ID).Scan(&by)
	if u.Role != "admin" && by != u.ID {
		platform.Error(w, 403, "Only the person who asked or an administrator cancels a change")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not cancel the change")
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE cloud_operations SET state='cancelled',answered_by=$2,finished_at=$3,message='Cancelled' WHERE id::text=$1 AND state IN ('approval','queued')`, o.ID, u.Username, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Only a change that has not started can be cancelled")
		return
	}
	if o.Kind == "create" {
		_, _ = tx.Exec(ctx, `UPDATE cloud_servers SET state='failed',message='Cancelled' WHERE id::text=$1 AND state='requested'`, o.ServerID)
	}
	if err = platform.AuditTx(ctx, tx, r, "cloud.operation.cancel", o.ID, "success", map[string]string{"kind": o.Kind, "server": o.ServerName}, nil); err != nil {
		platform.Error(w, 500, "Could not cancel the change")
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not cancel the change")
		return
	}
	if o.ApprovalID != "" && m.CloseApproval != nil {
		// An approval for several servers closes with the last of them.
		var left int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE approval_id=$1 AND state='approval'`, o.ApprovalID).Scan(&left)
		if left == 0 {
			m.CloseApproval(ctx, ApprovalKind, firstNonEmpty(o.Request["batch"], o.ID))
		}
	}
	o, _ = m.operation(ctx, o.ID)
	platform.JSON(w, 200, o)
}

// execute runs on the active Core only: it first settles changes whose
// outcome is open (a crash, a lost answer or a leader handover between
// asking the provider and recording its answer), then runs queued ones,
// then checks enrolment deadlines.
func (m *Module) execute(ctx context.Context) {
	m.reconcile(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind FROM cloud_operations WHERE state='queued' ORDER BY created_at LIMIT 20`)
	if err != nil {
		return
	}
	type op struct{ id, kind string }
	var todo []op
	for rows.Next() {
		var o op
		if rows.Scan(&o.id, &o.kind) == nil {
			todo = append(todo, o)
		}
	}
	rows.Close()
	for _, o := range todo {
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		var err error
		switch {
		case o.kind == "create":
			err = m.runCreate(c, o.id)
		case changeKinds[o.kind]:
			err = m.runChange(c, o.id)
		default:
			err = m.runDestroy(c, o.id)
		}
		cancel()
		if err != nil {
			slog.WarnContext(ctx, "Cloud: a change failed", "operation", o.id, "error", err)
		}
	}
	m.checkEnrolment(ctx)
}

// opRow is what the executor needs of an operation.
type opRow struct {
	id, provider, server, kind, origin, requestedBy, requestedByID, keyID, poolID string
	request                                                                       map[string]string
	sentAt                                                                        *time.Time
	attempts                                                                      int
}

func (m *Module) claim(ctx context.Context, tx pgx.Tx, id string) (opRow, bool, error) {
	var o opRow
	var req []byte
	err := tx.QueryRow(ctx, `UPDATE cloud_operations SET state='sending',sent_at=$2,attempts=attempts+1 WHERE id::text=$1 AND state='queued'
 RETURNING id::text,provider_id::text,server_id::text,kind,origin,requested_by,requested_by_id,key_id,pool_id,request,sent_at,attempts`, id, m.now().UTC()).
		Scan(&o.id, &o.provider, &o.server, &o.kind, &o.origin, &o.requestedBy, &o.requestedByID, &o.keyID, &o.poolID, &req, &o.sentAt, &o.attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, false, nil
	}
	_ = json.Unmarshal(req, &o.request)
	return o, err == nil, err
}

// finish closes an operation and audits it as the person (or the
// autoscaler) that asked, with the provider's answer and never a secret.
func (m *Module) finish(ctx context.Context, o opRow, state, serverState, message, answer string) {
	now := m.now().UTC()
	message, answer = clip(message, 300), clip(answer, 300)
	// Only an open change closes: one already done, failed, unknown,
	// rejected or cancelled is never changed or audited again.
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_operations SET state=$2,message=$3,answer=$4,finished_at=CASE WHEN $2 IN ('done','failed','unknown') THEN $5 ELSE finished_at END
 WHERE id::text=$1 AND state IN ('queued','sending','sent')`, o.id, state, message, answer, now)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	if o.kind == "create" && state == "done" {
		// It exists: its time to live runs, and its Flow waits for its agent.
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET setup=CASE WHEN flow_id<>'' THEN 'waiting' ELSE '' END,setup_event=CASE WHEN flow_id<>'' THEN 'ready' ELSE '' END,
 expires_at=CASE WHEN $2>0 THEN $3::timestamptz+make_interval(hours=>$2) ELSE expires_at END WHERE id::text=$1`, o.server, atoi(o.request["ttlHours"]), now)
	}
	if serverState != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state=$2,message=$3 WHERE id::text=$1`, o.server, serverState, message)
	}
	outcome := "success"
	if state != "done" {
		outcome = "failure"
	}
	actor := o.requestedBy
	if o.origin == "autoscale" {
		actor = "autoscaler"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, ActorID: o.requestedByID, Action: "cloud.server." + o.kind + "." + state, Resource: o.server, Outcome: outcome,
		Details: map[string]any{"operation": o.id, "name": o.request["name"], "provider": answer, "message": message}})
	_ = live.Publish(ctx, m.DB, "/cloud")
	m.poolOutcome(ctx, o, state, message)
}

func (m *Module) alert(ctx context.Context, key, level, title, msg string) {
	if m.Raise != nil {
		_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.CloudProvisioning, Level: level, Title: title, Message: msg, Details: map[string]string{"detail": "operation"}})
	}
}

// runCreate sends one create, at most once. Before the request goes out,
// the operation is recorded as sending; whatever happens after, WeManageIt
// only looks the server up by its wmi-op tag and never sends the create
// again.
func (m *Module) runCreate(ctx context.Context, id string) error {
	st, installation, err := m.settings(ctx)
	if err != nil {
		return err
	}
	if st.Paused {
		return nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var provider string
	if err = tx.QueryRow(ctx, `SELECT provider_id::text FROM cloud_operations WHERE id::text=$1`, id).Scan(&provider); err != nil {
		return err
	}
	if err = m.lockProvider(ctx, tx, provider); err != nil {
		return err
	}
	// The kill switch again, under the lock: one flipped since is obeyed.
	// FOR SHARE: turning it on waits for this claim, so a change claimed
	// after it is never sent.
	var paused bool
	if err = tx.QueryRow(ctx, `SELECT paused FROM cloud_settings WHERE id FOR SHARE`).Scan(&paused); err != nil || paused {
		return err
	}
	o, ok, err := m.claim(ctx, tx, id)
	if err != nil || !ok {
		return err
	}
	c, err := m.connection(ctx, o.provider)
	refuse := func(msg string) error {
		if _, err := tx.Exec(ctx, `UPDATE cloud_operations SET state='queued',sent_at=NULL WHERE id::text=$1`, o.id); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		m.finish(ctx, o, "failed", "failed", msg, "")
		return nil
	}
	if err != nil || !c.Actions {
		return refuse("The connection no longer allows changes; nothing was sent")
	}
	// The hourly cap on creates, manual and automatic together, counted by
	// the creates actually sent and under the connection's lock.
	var sent int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE provider_id::text=$1 AND kind='create' AND id::text<>$2 AND sent_at > $3`,
		o.provider, o.id, m.now().UTC().Add(-time.Hour)).Scan(&sent); err != nil {
		return err
	}
	if sent >= createCap {
		return refuse(fmt.Sprintf("At most %d servers are created on a connection in an hour; nothing was sent", createCap))
	}
	// The change calendar again: a freeze that began while the change
	// waited for its approval is obeyed.
	label := "Create cloud server " + o.request["name"] + " (" + o.request["type"] + ", " + o.request["location"] + ") on " + c.Name
	if err := m.gate(ctx, platform.User{ID: o.requestedByID, Username: o.requestedBy}, "cloud.server.create", label, nil, o.origin == "autoscale"); err != nil {
		return refuse("The change calendar refuses it now: " + clip(err.Error(), 200) + "; nothing was sent")
	}
	// The rails again, under the lock, with this server counted once.
	if _, _, _, err := m.checkRails(ctx, tx, c, o.request["type"], o.request["location"], o.server); err != nil {
		var re railError
		if errors.As(err, &re) {
			return refuse(re.msg + "; nothing was sent")
		}
		return err
	}
	// A pool's create, asked for by the autoscaler, again against the pool
	// as it is now: one approved after the pool was stopped, turned to Off
	// or Simulate, given a smaller maximum or another size is not sent.
	if o.origin == "autoscale" {
		if why := m.poolMayCreate(ctx, tx, o); why != "" {
			return refuse(why + "; nothing was sent")
		}
	}
	if m.Install == nil {
		return refuse("New servers cannot enrol in this edition; nothing was sent")
	}
	name := o.request["name"]
	in, err := m.Install(ctx, "Cloud: "+name, name, time.Duration(st.EnrolMinutes)*time.Minute, true)
	if err != nil {
		return refuse(clip(err.Error(), 200) + "; nothing was sent")
	}
	revoke := func() {
		if m.RevokeKey != nil {
			_ = m.RevokeKey(context.WithoutCancel(ctx), in.KeyID)
		}
	}
	var baseline *Baseline
	if st.Baseline {
		baseline = &Baseline{Rules: m.templateRules(ctx, o.request["firewallTemplate"])}
	}
	ud, err := userData(in, name, baseline)
	if err != nil {
		revoke()
		return refuse(err.Error() + "; nothing was sent")
	}
	if _, err = tx.Exec(ctx, `UPDATE cloud_operations SET key_id=$2 WHERE id::text=$1`, o.id, in.KeyID); err != nil {
		revoke()
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE cloud_servers SET state='creating',key_id=$2,enrol_by=$3 WHERE id::text=$1`, o.server, in.KeyID, in.ExpiresAt); err != nil {
		revoke()
		return err
	}
	// Recorded as sending before anything is sent.
	if err = tx.Commit(ctx); err != nil {
		revoke()
		return err
	}
	p, _, err := m.provider(ctx, o.provider)
	if err != nil {
		// Nothing was sent: the token could not be opened.
		revoke()
		m.finish(ctx, o, "failed", "failed", clip(err.Error(), 200)+"; nothing was sent", "")
		return nil
	}
	tags := map[string]string{tagInstall: installation, tagServer: o.server, tagOp: o.id}
	if o.poolID != "" {
		tags[tagPool] = o.poolID
	}
	body := createRequest(o.request, tags)
	body.UserData = ud
	if t := o.request["firewallTemplate"]; t != "" {
		if body.Firewall, err = m.ensureFirewall(ctx, p, o.provider, body.Location, t); err != nil {
			revoke()
			m.finish(ctx, o, "failed", "failed", "The firewall could not be made: "+clip(err.Error(), 200)+"; no server was created", "")
			return nil
		}
	}
	x, err := p.Create(ctx, body)
	if err == nil {
		return m.bindCreated(ctx, o, x, "Created server "+x.ID, "answer")
	}
	var pe *ProviderError
	if errors.As(err, &pe) && pe.Definite {
		revoke()
		// A provider may echo the request, user data and key included, in
		// its answer: the key never reaches the record, audit or alerts.
		answer := pe.Error()
		if strings.Contains(answer, in.Token[:8]) || strings.Contains(answer, "cloud-config") {
			// Even cut short, the key's start is enough to drop the answer.
			answer = fmt.Sprintf("The provider answered %d; its message repeated the request and is not kept", pe.Status)
		}
		m.finish(ctx, o, "failed", "failed", "The provider refused the create", answer)
		m.alert(ctx, "cloud-operation:"+o.id, "warning", "Creating cloud server "+name+" failed", clip(answer, 300))
		return nil
	}
	// The answer did not arrive: the server may exist. Look it up.
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='sent',message=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, clip("The provider's answer did not arrive; looking the server up by its tag", 300))
	_ = live.Publish(ctx, m.DB, "/cloud")
	m.reconcileOne(ctx, o.id)
	return nil
}

// bindCreated records the provider's server on WeManageIt's record.
// how is answer (from the create's own answer) or tag (found by its tags
// after the answer was lost); only answer servers are chosen for scale-in.
func (m *Module) bindCreated(ctx context.Context, o opRow, x Machine, answer, how string) error {
	tags, _ := json.Marshal(x.Tags)
	if _, err := m.DB.Exec(ctx, `UPDATE cloud_servers SET external_id=$2,ownership='this',state='booting',status=$3,ipv4=$4,ipv6=$5,tags=$6,provider_protected=$7,volumes=$8,
 provider_created=$9,seen_at=$10,gone_at=NULL,bound=$14,
 vcpus=CASE WHEN $11>0 THEN $11 ELSE vcpus END,memory_mb=CASE WHEN $12>0 THEN $12 ELSE memory_mb END,disk_gb=CASE WHEN $13>0 THEN $13 ELSE disk_gb END
 WHERE id::text=$1`, o.server, x.ID, x.Status, x.IPv4, x.IPv6, tags, x.Protected, x.Volumes, x.Created, m.now().UTC(), x.VCPUs, x.MemoryMB, x.DiskGB, how); err != nil {
		return err
	}
	m.finish(ctx, o, "done", "", "", answer)
	if m.Resolve != nil {
		_ = m.Resolve(ctx, "cloud-operation:"+o.id, "Found")
	}
	return nil
}

// reconcile settles every change whose outcome is open.
func (m *Module) reconcile(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM cloud_operations WHERE state IN ('sending','sent') ORDER BY created_at LIMIT 50`)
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
		// Bounded like a run: a provider that stops answering cannot hold
		// the loop.
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		m.reconcileOne(c, id)
		cancel()
	}
}

func (m *Module) reconcileOne(ctx context.Context, id string) {
	var o opRow
	var req []byte
	var state string
	if err := m.DB.QueryRow(ctx, `SELECT id::text,provider_id::text,server_id::text,kind,origin,requested_by,requested_by_id,key_id,pool_id,request,sent_at,attempts,state
 FROM cloud_operations WHERE id::text=$1 AND state IN ('sending','sent')`, id).
		Scan(&o.id, &o.provider, &o.server, &o.kind, &o.origin, &o.requestedBy, &o.requestedByID, &o.keyID, &o.poolID, &req, &o.sentAt, &o.attempts, &state); err != nil {
		return
	}
	_ = json.Unmarshal(req, &o.request)
	p, _, err := m.provider(ctx, o.provider)
	if err != nil {
		return
	}
	if o.kind == "destroy" {
		m.reconcileDestroy(ctx, p, o)
		return
	}
	if changeKinds[o.kind] {
		m.reconcileChange(ctx, p, o)
		return
	}
	_, installation, err := m.settings(ctx)
	if err != nil {
		return
	}
	// The record may already be bound (the periodic read found the server
	// by its tags first).
	var ext string
	_ = m.DB.QueryRow(ctx, `SELECT external_id FROM cloud_servers WHERE id::text=$1`, o.server).Scan(&ext)
	if ext != "" {
		m.finish(ctx, o, "done", "", "", "Found server "+ext+" by its tag")
		return
	}
	list, err := p.List(ctx, tagOp, o.id)
	if err != nil {
		return
	}
	for _, x := range list {
		if x.Tags[tagOp] == o.id && x.Tags[tagInstall] == installation && x.Tags[tagServer] == o.server && tagProof(x, o.request["name"], o.sentAt) {
			_ = m.bindCreated(ctx, o, x, "Found server "+x.ID+" by its tag after the answer was lost", "tag")
			return
		}
	}
	if o.sentAt != nil && m.now().Sub(*o.sentAt) >= recoveryWindow {
		// Not found: it may still exist. It keeps counting against the
		// rails, and the periodic read adopts it if its tags turn up.
		if o.keyID != "" && m.RevokeKey != nil {
			_ = m.RevokeKey(ctx, o.keyID)
		}
		m.finish(ctx, o, "unknown", "lost", "No server with this request's tag was found; it was not created again. Check the provider account.", "")
		m.alert(ctx, "cloud-operation:"+o.id, "critical", "Cloud server "+o.request["name"]+" may exist without a record",
			"Creating "+o.request["name"]+" got no answer, and no server with its tag was found in "+recoveryWindow.String()+". WeManageIt did not create it again. Check the provider account.")
	}
}

// runDestroy destroys one server WeManageIt created, after proving from
// the provider's own tags that it is that server.
func (m *Module) runDestroy(ctx context.Context, id string) error {
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var provider string
	if err = tx.QueryRow(ctx, `SELECT provider_id::text FROM cloud_operations WHERE id::text=$1`, id).Scan(&provider); err != nil {
		return err
	}
	if err = m.lockProvider(ctx, tx, provider); err != nil {
		return err
	}
	// FOR SHARE: turning the kill switch on waits for this claim, so a
	// change claimed after it is never sent.
	var paused bool
	if err = tx.QueryRow(ctx, `SELECT paused FROM cloud_settings WHERE id FOR SHARE`).Scan(&paused); err != nil || paused {
		return err
	}
	o, ok, err := m.claim(ctx, tx, id)
	if err != nil || !ok {
		return err
	}
	// The hourly cap, counted by the destroys actually sent and under the
	// connection's lock: changes approved together, a restart or a new
	// leader cannot pass it.
	var sent int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM cloud_operations WHERE provider_id::text=$1 AND kind='destroy' AND id::text<>$2 AND state IN ('sending','sent','done') AND sent_at > $3`,
		o.provider, o.id, m.now().UTC().Add(-time.Hour)).Scan(&sent); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	if sent >= destroyCap && o.request["teardown"] == "" {
		m.finish(ctx, o, "failed", "", fmt.Sprintf("At most %d servers are destroyed on a connection in an hour; nothing was destroyed", destroyCap), "")
		return nil
	}
	p, _, err := m.provider(ctx, o.provider)
	if err != nil {
		m.finish(ctx, o, "failed", "", clip(err.Error(), 200)+"; nothing was destroyed", "")
		return nil
	}
	// What must happen first (the Flow that takes the server out of its
	// panel, a last snapshot) puts the destroy back in the queue until it
	// is done.
	if ready := m.beforeDestroy(ctx, p, o); !ready {
		return nil
	}
	return m.sendDestroy(ctx, p, o)
}

// mayDestroy is checked immediately before every DELETE, the first and
// any sent again after a lost answer, from fresh records: the kill switch,
// the connection allowing destroys, WeManageIt's record of the server
// (created here, not protected, no volumes), the server being the one the
// change was asked and approved for, and the change calendar. The
// provider's tags are proved after it, by owned.
func (m *Module) mayDestroy(ctx context.Context, o opRow, sv Server) string {
	st, _, err := m.settings(ctx)
	if err != nil {
		return "Could not read the Cloud settings"
	}
	if st.Paused {
		return errPaused.Error()
	}
	c, err := m.connection(ctx, o.provider)
	if err != nil || sv.ProviderID != o.provider {
		return "The connection is gone"
	}
	if sv.State == "destroying" {
		// Sent before, its answer lost: judged as the server was.
		sv.State = o.request["priorState"]
	}
	if why := destroyable(sv, c); why != "" {
		return why
	}
	if sv.ID != o.server || sv.ExternalID == "" || sv.ExternalID != o.request["externalId"] {
		return "The server's record no longer names the server this change was asked for"
	}
	if o.origin == "autoscale" {
		if why := m.poolMayRemove(ctx, o, sv, false); why != "" {
			return why
		}
	}
	servers := []string{}
	if sv.EnvironmentID != "" {
		servers = append(servers, sv.EnvironmentID)
	}
	// A recovery drill tearing down its own server is exempt (requestDestroy).
	if o.request["teardown"] == "" {
		if err := m.gate(ctx, platform.User{ID: o.requestedByID, Username: o.requestedBy}, "cloud.server.destroy", "Destroy cloud server "+sv.Name+" on "+c.Name, servers, o.origin != "manual"); err != nil {
			return "The change calendar refuses it now: " + clip(err.Error(), 200)
		}
	}
	return ""
}

// stopDestroy closes a destroy that may not go on, putting the server
// back as it was.
func (m *Module) stopDestroy(ctx context.Context, o opRow, sv Server, why string) {
	if prior := o.request["priorState"]; prior != "" {
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state=$2 WHERE id::text=$1 AND state='destroying'`, sv.ID, prior)
	}
	if o.attempts > 1 {
		msg := "The destroy was not confirmed, and was not sent again: " + why + ". Check the provider account."
		m.finish(ctx, o, "failed", "", msg, "")
		m.alert(ctx, "cloud-operation:"+o.id, "warning", "Destroying cloud server "+sv.Name+" is not confirmed", clip(msg, 300))
		return
	}
	m.finish(ctx, o, "failed", "", why+"; nothing was destroyed", "")
}

func (m *Module) sendDestroy(ctx context.Context, p Provider, o opRow) error {
	sv, err := m.server(ctx, o.server)
	if err != nil {
		m.finish(ctx, o, "failed", "", "The server's record is gone; nothing was destroyed", "")
		return nil
	}
	if why := m.mayDestroy(ctx, o, sv); why != "" {
		m.stopDestroy(ctx, o, sv, why)
		return nil
	}
	_, found, err := m.owned(ctx, p, sv)
	if err == nil && !found {
		m.finish(ctx, o, "done", "destroyed", "", "The provider no longer has the server")
		return nil
	}
	if err != nil {
		if errors.Is(err, errOwnership) {
			m.stopDestroy(ctx, o, sv, err.Error())
			m.alert(ctx, "cloud-operation:"+o.id, "critical", "Cloud server "+sv.Name+" was not destroyed", err.Error())
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET ownership='claimed' WHERE id::text=$1`, sv.ID)
			return nil
		}
		if errors.Is(err, errUncertain) {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='sent',message=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, clip(err.Error(), 300))
			return nil
		}
		m.stopDestroy(ctx, o, sv, clip(err.Error(), 300))
		return nil
	}
	// A pool's removal: the last check, after the provider's answer above,
	// from the record read again and the Server's engine asked afresh, so
	// nothing slower than the DELETE itself separates it from the send.
	if o.origin == "autoscale" {
		last, err := m.server(ctx, o.server)
		if err != nil {
			m.stopDestroy(ctx, o, sv, "The server's record is gone")
			return nil
		}
		if last.State == "destroying" {
			last.State = o.request["priorState"]
		}
		if why := m.poolMayRemove(ctx, o, last, true); why != "" {
			m.stopDestroy(ctx, o, sv, why)
			return nil
		}
	}
	if sv.State != "destroying" {
		// The state to go back to, kept with the change for a second try.
		o.request["priorState"] = sv.State
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET request=request || jsonb_build_object('priorState',$2::text) WHERE id::text=$1`, o.id, sv.State)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state='destroying' WHERE id::text=$1`, sv.ID)
	if err := p.Delete(ctx, sv.ExternalID); err != nil {
		var pe *ProviderError
		if errors.As(err, &pe) && pe.Definite {
			_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET state=$2 WHERE id::text=$1 AND state='destroying'`, sv.ID, o.request["priorState"])
			m.finish(ctx, o, "failed", "", "The provider refused the destroy", pe.Error())
			m.alert(ctx, "cloud-operation:"+o.id, "warning", "Destroying cloud server "+sv.Name+" failed", clip(pe.Error(), 300))
			return nil
		}
		// Deleting a server by its ID is safe to repeat: the next round
		// checks everything again and sends it again (at most three times).
		_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET state='sent',message=$2 WHERE id::text=$1 AND state IN ('sending','sent')`, o.id, clip(err.Error(), 300))
		return nil
	}
	var key string
	_ = m.DB.QueryRow(ctx, `SELECT key_id FROM cloud_servers WHERE id::text=$1`, sv.ID).Scan(&key)
	if key != "" && m.RevokeKey != nil {
		_ = m.RevokeKey(ctx, key)
	}
	m.finish(ctx, o, "done", "destroying", "", "Deleted server "+sv.ExternalID)
	return nil
}

func (m *Module) reconcileDestroy(ctx context.Context, p Provider, o opRow) {
	sv, err := m.server(ctx, o.server)
	if err != nil {
		return
	}
	if o.request == nil {
		o.request = map[string]string{}
	}
	if o.attempts >= 3 {
		m.finish(ctx, o, "failed", "", "The provider did not confirm the destroy after three tries", "")
		m.alert(ctx, "cloud-operation:"+o.id, "warning", "Destroying cloud server "+sv.Name+" is not confirmed", "Check the provider account.")
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE cloud_operations SET attempts=attempts+1 WHERE id::text=$1`, o.id)
	o.attempts++
	_ = m.sendDestroy(ctx, p, o)
}

// checkEnrolment gives up on servers that did not enrol in time: the key
// is revoked and an alert raised; the server is left for a person to look
// at, never destroyed automatically for it.
func (m *Module) checkEnrolment(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE cloud_servers SET state='enrol_failed',message='The agent did not enrol in time' WHERE origin='created' AND state='booting' AND enrol_by < $1 RETURNING id::text,name,key_id`, m.now().UTC())
	if err != nil {
		return
	}
	type row struct{ id, name, key string }
	var late []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.id, &x.name, &x.key) == nil {
			late = append(late, x)
		}
	}
	rows.Close()
	for _, x := range late {
		if x.key != "" && m.RevokeKey != nil {
			_ = m.RevokeKey(ctx, x.key)
		}
		m.alert(ctx, "cloud-enrol:"+x.id, "warning", "Cloud server "+x.name+" did not enrol", "The agent on "+x.name+" did not enrol before its key expired. The server was left running; look at its console, or destroy it.")
	}
	if len(late) > 0 {
		_ = live.Publish(ctx, m.DB, "/cloud")
	}
}
