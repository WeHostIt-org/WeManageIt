package crowdsec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/intrusion"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// requestTimeout bounds a request's run.
const requestTimeout = 10 * time.Minute

// ActionInput asks to ban or unban an address or range. Scope is ip (the
// default) or range; Duration (default 4h, 1 minute to 10 years), Type
// (ban, captcha or throttle) and Reason apply to bans. On one Server the
// route names it; across the fleet Servers and Connections list where
// (unbanning without either reaches every Server and connection holding a
// decision on the value). DecisionID unbans one decision of one source.
// Confirm must repeat Value: the caller confirmed the target by name.
type ActionInput struct {
	Scope       string   `json:"scope"`
	Value       string   `json:"value"`
	Duration    string   `json:"duration"`
	Type        string   `json:"type"`
	Reason      string   `json:"reason"`
	DecisionID  int64    `json:"decisionId"`
	Servers     []string `json:"servers"`
	Connections []string `json:"connections"`
	Confirm     string   `json:"confirm"`
	// Check answers what the request would do, every check included, and
	// records nothing.
	Check bool `json:"check,omitempty"`
}

// ChangeInput asks for a reviewed change on one Server: allowlist-add or
// allowlist-remove (Name is the allowlist, Value the address or range,
// Comment and ExpiresHours for adding, 0 for no expiry), hub-upgrade, or
// bouncer-delete and machine-delete (Name). Confirm must repeat what the
// change names: Value for allowlists, Name for bouncers and machines, the
// Server's name for hub updates.
type ChangeInput struct {
	Op           string `json:"op"`
	Name         string `json:"name"`
	Value        string `json:"value"`
	Comment      string `json:"comment"`
	ExpiresHours int    `json:"expiresHours"`
	Confirm      string `json:"confirm"`
	// AcknowledgeBroad confirms allowing a very broad range (a /16 or
	// wider for IPv4, a /32 or wider for IPv6).
	AcknowledgeBroad bool `json:"acknowledgeBroad"`
}

// broadRange reports a range so wide that allowing it needs a second
// look.
// unmapPrefix turns an IPv4-mapped IPv6 address or range into the IPv4
// one it names, so the broad-range check sees it as IPv4; a mapped range
// wider than the whole IPv4 space is refused.
func unmapPrefix(p netip.Prefix) (netip.Prefix, bool) {
	if !p.Addr().Is4In6() {
		return p, true
	}
	if p.Bits() < 96 {
		return p, false
	}
	return netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96).Masked(), true
}

func broadRange(v4 bool, bits int) bool {
	if v4 {
		return bits <= 16
	}
	return bits <= 32
}

// Step is one change a request makes on a Server or connection.
type Step struct {
	// Kind is server or connection.
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// State is pending, done or failed.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// Request is a Ban, Unban or reviewed change someone asked for. State is
// approval, queued, running, done, partial, failed or rejected; checked for
// one that was only checked, whose Fingerprint names exactly what it would
// do.
type Request struct {
	ID          string         `json:"id"`
	Op          string         `json:"op"`
	Scope       string         `json:"scope"`
	Value       string         `json:"value"`
	Params      map[string]any `json:"params"`
	Steps       []Step         `json:"steps"`
	State       string         `json:"state"`
	ApprovalID  string         `json:"approvalId,omitempty"`
	Message     string         `json:"message,omitempty"`
	RequestedBy string         `json:"requestedBy"`
	CreatedAt   time.Time      `json:"createdAt"`
	StartedAt   *time.Time     `json:"startedAt,omitempty"`
	FinishedAt  *time.Time     `json:"finishedAt,omitempty"`
	Fingerprint string         `json:"fingerprint,omitempty"`
}

// statusErr is a refusal with its HTTP status.
type statusErr struct {
	code int
	msg  string
}

func (e *statusErr) Error() string { return e.msg }

func refuse(code int, msg string) error { return &statusErr{code, msg} }

func answer(w http.ResponseWriter, err error) {
	var se *statusErr
	if errors.As(err, &se) {
		platform.Error(w, se.code, se.msg)
		return
	}
	platform.Error(w, 500, "Could not record the request")
}

// mayBlock reports whether a person may ban and unban: administrators,
// and others holding the Block and Unblock Addresses right.
func (m *Module) mayBlock(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, Right))
}

// normalizeAction checks an action's scope, value and ban parameters.
func normalizeAction(op string, in *ActionInput) error {
	in.Scope = strings.ToLower(strings.TrimSpace(in.Scope))
	if in.Scope == "" {
		in.Scope = "ip"
		if strings.Contains(in.Value, "/") {
			in.Scope = "range"
		}
	}
	v := strings.TrimSpace(in.Value)
	switch in.Scope {
	case "ip":
		a, err := netip.ParseAddr(v)
		if err != nil || a.Zone() != "" {
			return refuse(400, "Give one IPv4 or IPv6 address")
		}
		in.Value = a.Unmap().String()
	case "range":
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return refuse(400, "Give a range such as 203.0.113.0/24")
		}
		var ok bool
		if p, ok = unmapPrefix(p.Masked()); !ok {
			return refuse(400, "Give IPv4 ranges in IPv4 form, such as 203.0.113.0/24")
		}
		if (p.Addr().Is4() && p.Bits() < 8) || (p.Addr().Is6() && p.Bits() < 16) {
			return refuse(400, "A range is at most a /8 (IPv4) or a /16 (IPv6)")
		}
		in.Value = p.String()
	default:
		return refuse(400, "The scope is ip or range")
	}
	if strings.TrimSpace(in.Confirm) != strings.TrimSpace(v) && strings.TrimSpace(in.Confirm) != in.Value {
		return refuse(400, "Confirm the address or range by naming it")
	}
	if op != "ban" {
		return nil
	}
	if in.Duration == "" {
		in.Duration = "4h"
	}
	d, err := parseDuration(in.Duration)
	if err != nil || d < time.Minute || d > 10*365*24*time.Hour {
		return refuse(400, "The duration is 1 minute to 10 years, such as 30m, 4h or 7d")
	}
	in.Duration = d.String()
	if in.Type == "" {
		in.Type = "ban"
	}
	if in.Type != "ban" && in.Type != "captcha" && in.Type != "throttle" {
		return refuse(400, "The type is ban, captcha or throttle")
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) > 200 || strings.HasPrefix(in.Reason, "-") || strings.ContainsAny(in.Reason, "\r\n\t") {
		return refuse(400, "The reason is one line of up to 200 characters")
	}
	return nil
}

var dayDuration = regexp.MustCompile(`^(\d{1,4})d$`)

// parseDuration reads a Go duration, or days as 7d.
func parseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if m := dayDuration.FindStringSubmatch(s); m != nil {
		var n int
		fmt.Sscan(m[1], &n)
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// submission is a request being made, before it is recorded.
type submission struct {
	user    platform.User
	client  string
	op      string
	in      ActionInput
	change  *ChangeInput
	fleet   bool
	steps   []Step
	sources int
	s       Settings
	// plan applies a reviewed hub or configuration plan (params carry it).
	plan   bool
	params map[string]any
	label  string
	// expires is when the plan expires.
	expires time.Time
}

// prepare checks a Ban or Unban and plans its steps. The requester's own
// address (client), WeManageIt's and the Never Ban list are refused.
func (m *Module) prepare(ctx context.Context, u platform.User, client, op string, in ActionInput, fleet bool) (*submission, error) {
	if !m.mayBlock(ctx, u) {
		return nil, refuse(403, "Banning and unbanning needs the Block and Unblock Addresses right")
	}
	if err := normalizeAction(op, &in); err != nil {
		return nil, err
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if op == "ban" && hits(m.protected(ctx, client), in.Scope, in.Value) {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "crowdsec.ban", Resource: in.Value, Outcome: "denied",
			Details: map[string]any{"reason": "protected"}})
		return nil, refuse(400, "This address is protected: it is WeManageIt's own, yours or on the Never Ban list")
	}
	steps, err := m.plan(ctx, u, op, in, fleet)
	if err != nil {
		return nil, err
	}
	return &submission{user: u, client: client, op: op, in: in, fleet: fleet, steps: steps, sources: len(steps), s: s}, nil
}

// plan works out where a Ban or Unban goes: Servers where CrowdSec runs
// and the person may run things, and machine connections.
func (m *Module) plan(ctx context.Context, u platform.User, op string, in ActionInput, fleet bool) ([]Step, error) {
	var steps []Step
	add := func(q string, args ...any) error {
		rows, err := m.DB.Query(ctx, q, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s Step
			if err := rows.Scan(&s.Kind, &s.ID, &s.Name); err != nil {
				return err
			}
			s.State = "pending"
			steps = append(steps, s)
		}
		return rows.Err()
	}
	servers, conns := in.Servers, in.Connections
	if servers == nil {
		servers = []string{}
	}
	if conns == nil {
		conns = []string{}
	}
	if op == "unban" && fleet && len(servers) == 0 && len(conns) == 0 {
		// Everywhere a decision on the value is held.
		if err := add(`SELECT DISTINCT CASE WHEN d.environment_id IS NOT NULL THEN 'server' ELSE 'connection' END,COALESCE(d.environment_id::text,d.lapi_id::text),COALESCE(e.name,l.name)
 FROM crowdsec_decisions d LEFT JOIN environments e ON e.id=d.environment_id LEFT JOIN crowdsec_lapis l ON l.id=d.lapi_id
 WHERE d.value=$1 AND (d.lapi_id IS NULL OR l.auth='machine') ORDER BY 3`, in.Value); err != nil {
			return nil, err
		}
	} else {
		if err := add(`SELECT 'server',e.id::text,e.name FROM crowdsec_servers s JOIN environments e ON e.id=s.environment_id
 WHERE s.state='ok' AND e.id::text = ANY($1) ORDER BY e.name`, servers); err != nil {
			return nil, err
		}
		if err := add(`SELECT 'connection',id::text,name FROM crowdsec_lapis WHERE auth='machine' AND id::text = ANY($1) ORDER BY name`, conns); err != nil {
			return nil, err
		}
	}
	if fleet && m.CanExecute != nil {
		kept := steps[:0]
		for _, s := range steps {
			if s.Kind != "server" || m.CanExecute(ctx, u.ID, "server", s.ID) {
				kept = append(kept, s)
			}
		}
		steps = kept
	}
	if len(steps) == 0 {
		if op == "ban" {
			return nil, refuse(400, "None of the chosen Servers runs CrowdSec, and no chosen connection has a machine credential")
		}
		return nil, refuse(400, "No chosen Server or connection holds a decision on this value")
	}
	if in.DecisionID > 0 && len(steps) != 1 {
		return nil, refuse(400, "A decision ID names one Server or connection")
	}
	if len(steps) > 500 {
		return nil, refuse(400, "A request reaches at most 500 Servers and connections")
	}
	return steps, nil
}

// record checks no other request for the same target is open, records the
// request, opens an approval when the policy asks and launches it
// otherwise. Each request is audited.
func (m *Module) record(ctx context.Context, r *http.Request, sub *submission) (Request, error) {
	u := sub.user
	params := map[string]any{}
	value, scope := sub.in.Value, sub.in.Scope
	action := "crowdsec." + sub.op
	if sub.change != nil {
		value, scope = sub.change.Value, ""
		if sub.change.Name != "" {
			params["name"] = sub.change.Name
		}
		if sub.change.Comment != "" {
			params["comment"] = sub.change.Comment
		}
		if sub.change.ExpiresHours > 0 {
			params["expiresHours"] = sub.change.ExpiresHours
		}
		action = "crowdsec.change." + sub.op
	} else if sub.op == "ban" {
		params["duration"], params["type"] = sub.in.Duration, sub.in.Type
		if sub.in.Reason != "" {
			params["reason"] = sub.in.Reason
		}
	}
	if sub.in.DecisionID > 0 {
		params["decisionId"] = sub.in.DecisionID
	}
	if sub.plan {
		for k, v := range sub.params {
			params[k] = v
		}
		action = "crowdsec.plan.apply"
	}
	req := Request{ID: platform.ID(), Op: sub.op, Scope: scope, Value: value, Params: params, Steps: sub.steps, State: "queued", RequestedBy: u.Username, CreatedAt: m.now()}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return req, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.crowdsec.request'))`); err != nil {
		return req, err
	}
	var open bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM crowdsec_requests WHERE state IN ('approval','queued','running') AND op=$1 AND value=$2 AND COALESCE(params->>'name','')=$3)`,
		sub.op, value, changeName(sub)).Scan(&open); err != nil {
		return req, err
	}
	if !open && sub.plan && len(sub.steps) == 1 {
		// One plan at a time per Server: a second would be made against a
		// state the first changes.
		// A plan waiting for approval holds the lock only until the plan
		// expires; a run Core never heard the end of holds it until the
		// agent reports that no change runs (unsettled, see readConfig).
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM crowdsec_requests q WHERE q.op='plan-apply' AND q.params->>'server'=$1
 AND (q.state IN ('queued','running') OR q.params->>'unsettled'='true'
  OR (q.state='approval' AND NOT EXISTS(SELECT 1 FROM crowdsec_plans p WHERE p.id::text=q.params->>'plan' AND p.expires_at < $2))))`, sub.steps[0].ID, m.now()).Scan(&open)
		if err != nil {
			return req, err
		}
	}
	if open {
		return req, refuse(409, "A request for this is already waiting or running; wait for it to finish")
	}
	rawSteps, _ := json.Marshal(req.Steps)
	rawParams, _ := json.Marshal(params)
	if _, err = tx.Exec(ctx, `INSERT INTO crowdsec_requests(id,op,scope,value,params,targets,state,requested_by,requested_by_name,requested_by_role,created_at)
 VALUES($1,$2,$3,$4,$5,$6,'queued',$7,$8,$9,$10)`, req.ID, sub.op, scope, value, rawParams, rawSteps, u.ID, u.Username, u.Role, req.CreatedAt); err != nil {
		return req, err
	}
	details := map[string]any{"value": value, "scope": scope, "targets": len(sub.steps), "request": req.ID}
	for k, v := range params {
		details[k] = v
	}
	held := sub.s.Approval.Needs(sub.op)
	if sub.change != nil {
		held = sub.s.ReviewChanges
	}
	noSelf, roles := sub.s.Approval.NoSelfApproval, []string{"admin", "operator"}
	if sub.plan {
		// The second approver of a hub or configuration plan is another
		// administrator.
		held, noSelf, roles = sub.s.ConfigApproval, true, []string{"admin"}
	}
	if held && m.OpenApproval != nil {
		where := fmt.Sprintf("%d places", len(sub.steps))
		if len(sub.steps) == 1 {
			where = sub.steps[0].Name
		}
		what := strings.TrimSpace(opLabel(sub.op) + " " + value)
		if sub.change != nil && sub.change.Name != "" && sub.op != "allowlist-add" && sub.op != "allowlist-remove" {
			what = opLabel(sub.op) + " " + sub.change.Name
		}
		if sub.plan {
			what = sub.label
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: firstNonEmpty(sub.s.Approval.Workspace, workspaces.DefaultID), Kind: ApprovalKind, RunID: req.ID, Key: "request",
			SourceID: req.ID, SourceName: "CrowdSec", Title: fmt.Sprintf("CrowdSec: %s on %s", what, where),
			Description:  fmt.Sprintf("%s asks to %s on %s.", u.Username, strings.ToLower(what), where),
			DisallowSelf: noSelf, Groups: sub.s.Approval.Groups, Roles: roles,
			Timeout: approvalTimeout(sub, m.now()), StartedBy: u})
		if err != nil {
			return req, refuse(400, err.Error())
		}
		req.State, req.ApprovalID = "approval", a.ID
		if _, err = tx.Exec(ctx, `UPDATE crowdsec_requests SET state='approval',approval_id=$2 WHERE id=$1`, req.ID, a.ID); err != nil {
			return req, err
		}
		details["approval"] = a.ID
	}
	if err = publishRequest(ctx, tx, sub.steps); err != nil {
		return req, err
	}
	entry := platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: firstNonEmpty(value, changeName(sub)), Outcome: "success", Details: details}
	if r != nil {
		entry = platform.Entry(r, action, entry.Resource, "success", details)
	}
	if err = platform.WriteAudit(ctx, tx, entry); err != nil {
		return req, err
	}
	if err = tx.Commit(ctx); err != nil {
		return req, err
	}
	if req.State == "queued" {
		m.launch(req.ID)
	}
	return req, nil
}

// approvalTimeout is how long an approval waits: the settings' expiry,
// and for a plan no longer than the plan itself lasts.
func approvalTimeout(sub *submission, now time.Time) time.Duration {
	d := time.Duration(sub.s.Approval.ExpiresHours) * time.Hour
	if sub.plan && !sub.expires.IsZero() {
		if left := sub.expires.Sub(now); left < d {
			d = max(left, time.Minute)
		}
	}
	return d
}

// changeName is what a reviewed change names: an allowlist, bouncer or
// machine; empty for Ban and Unban.
func changeName(sub *submission) string {
	if sub.change == nil {
		return ""
	}
	return sub.change.Name
}

func opLabel(op string) string {
	return map[string]string{"ban": "Ban", "unban": "Unban", "allowlist-add": "Allow", "allowlist-remove": "Stop allowing", "hub-upgrade": "Update the hub",
		"bouncer-delete": "Remove bouncer", "machine-delete": "Remove machine", "plan-apply": "Apply plan"}[op]
}

func publishRequest(ctx context.Context, tx pgx.Tx, steps []Step) error {
	for _, s := range steps {
		if s.Kind == "server" {
			if err := live.Publish(ctx, tx, "/environments/"+s.ID+"/crowdsec"); err != nil {
				return err
			}
		}
	}
	return live.Publish(ctx, tx, "/crowdsec/requests")
}

func (m *Module) launch(id string) {
	if m.Launch != nil {
		m.Launch(id)
		return
	}
	go func() {
		// A plan's run is the longest (backup, apply and putting back);
		// other requests are bounded by requestTimeout in execute.
		ctx, cancel := context.WithTimeout(context.Background(), planRunTimeout)
		defer cancel()
		_ = m.execute(ctx, id)
	}()
}

func (m *Module) serverAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in ActionInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			platform.Error(w, 400, "Invalid request")
			return
		}
		// The route's own authorization already checked this Server.
		in.Servers, in.Connections = []string{r.PathValue("id")}, nil
		m.request(w, r, op, in, false)
	}
}

func (m *Module) fleetAction(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in ActionInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil || len(in.Servers) > 1000 || len(in.Connections) > 100 {
			platform.Error(w, 400, "Invalid request")
			return
		}
		m.request(w, r, op, in, true)
	}
}

func (m *Module) request(w http.ResponseWriter, r *http.Request, op string, in ActionInput, fleet bool) {
	sub, err := m.prepare(r.Context(), platform.CurrentUser(r), platform.ClientAddress(r), op, in, fleet)
	if err != nil {
		answer(w, err)
		return
	}
	exact := sub.fingerprint()
	if in.Check {
		platform.JSON(w, 200, Request{Op: op, Scope: sub.in.Scope, Value: sub.in.Value, Steps: sub.steps, State: "checked", RequestedBy: sub.user.Username, CreatedAt: m.now(), Fingerprint: exact,
			Params: map[string]any{"duration": sub.in.Duration, "type": sub.in.Type, "reason": sub.in.Reason}})
		return
	}
	// A Flow's step runs once someone approved exactly this, with a recent
	// sign-in: that stands in for the one a run cannot give, when whoever
	// approved may ban too. Whoever let the step ban without an Approval
	// stands in the same way.
	step, fromStep := platform.ApprovedStep(r.Context())
	if fromStep && step.Fingerprint != exact {
		platform.Error(w, 409, "What this would do changed since it was approved; run the Flow again")
		return
	}
	if fleet && sub.sources > 1 && sub.s.StepUpFleet && m.StepUp != nil {
		if fromStep {
			if !m.UserMayBlock(r.Context(), step.ByID) {
				platform.Error(w, 403, "Banning in several places needs an approver who may ban addresses too")
				return
			}
		} else if !m.StepUp(w, r) {
			return
		}
	}
	req, err := m.record(r.Context(), r, sub)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 202, req)
}

// UserMayBlock reports whether a person, such as whoever approved a Flow's
// step, is still active and may ban addresses.
func (m *Module) UserMayBlock(ctx context.Context, id string) bool {
	if m.ActiveUser == nil {
		return false
	}
	u, ok := m.ActiveUser(ctx, id)
	return ok && m.mayBlock(ctx, u)
}

// fingerprint names exactly what a Ban or Unban would do, and where.
func (sub *submission) fingerprint() string {
	parts := []string{sub.op, sub.in.Scope, sub.in.Value, sub.in.Duration, sub.in.Type, sub.in.Reason, fmt.Sprint(sub.in.DecisionID)}
	for _, s := range sub.steps {
		parts = append(parts, s.Kind+":"+s.ID)
	}
	sort.Strings(parts[7:])
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var changeOps = map[string]bool{"allowlist-add": true, "allowlist-remove": true, "hub-upgrade": true, "bouncer-delete": true, "machine-delete": true}

// objectName is a bouncer, machine or allowlist name: never a flag.
var objectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}$`)

// serverChange asks for a reviewed change on one Server (administrators).
func (m *Module) serverChange(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ChangeInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid request")
		return
	}
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	var name string
	var state string
	var hasLAPI bool
	if err := m.DB.QueryRow(ctx, `SELECT e.name,s.state,s.lapi FROM crowdsec_servers s JOIN environments e ON e.id=s.environment_id WHERE e.id::text=$1`, env).Scan(&name, &state, &hasLAPI); err != nil || state != "ok" {
		platform.Error(w, 409, "CrowdSec is not running on this Server")
		return
	}
	if !changeOps[in.Op] {
		platform.Error(w, 400, "Unknown CrowdSec change")
		return
	}
	in.Name, in.Value, in.Comment, in.Confirm = strings.TrimSpace(in.Name), strings.TrimSpace(in.Value), strings.TrimSpace(in.Comment), strings.TrimSpace(in.Confirm)
	want := in.Name
	switch in.Op {
	case "allowlist-add", "allowlist-remove":
		if !hasLAPI {
			platform.Error(w, 409, "Allowlists are kept where the Local API runs")
			return
		}
		if !objectName.MatchString(in.Name) {
			platform.Error(w, 400, "Choose an allowlist")
			return
		}
		p, err := intrusion.ParsePrefix(in.Value)
		if err != nil {
			platform.Error(w, 400, "Give an address or a range")
			return
		}
		var ok bool
		if p, ok = unmapPrefix(p); !ok {
			platform.Error(w, 400, "Give IPv4 ranges in IPv4 form, such as 203.0.113.0/24")
			return
		}
		if p.IsSingleIP() {
			in.Value = p.Addr().String()
		} else {
			in.Value = p.String()
		}
		if len(in.Comment) > 200 || strings.HasPrefix(in.Comment, "-") || strings.ContainsAny(in.Comment, "\r\n\t") || in.ExpiresHours < 0 || in.ExpiresHours > 24*3650 {
			platform.Error(w, 400, "The comment is one line of up to 200 characters; entries expire within 10 years")
			return
		}
		if in.Op == "allowlist-add" {
			// A record of why, and a broad range only when confirmed.
			if in.Comment == "" {
				platform.Error(w, 400, "Say why this address or range is allowed")
				return
			}
			if broadRange(p.Addr().Is4(), p.Bits()) && !in.AcknowledgeBroad {
				platform.Error(w, 400, "This range is very broad: CrowdSec would never act on any address in it. Confirm the broad range to allow it")
				return
			}
		}
		want = in.Value
	case "hub-upgrade":
		// Held items are left out when it runs (and collections that
		// include one): one hold blocks only itself.
		want, in.Name, in.Value = name, "", ""
		if m.ChangeGate != nil {
			if err := m.ChangeGate(ctx, u, "crowdsec.hub.upgrade", "CrowdSec hub update on "+name, []string{env}); err != nil {
				_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.change.hub-upgrade", env, "denied", map[string]any{"reason": err.Error()}))
				platform.Error(w, 409, err.Error())
				return
			}
		}
	case "bouncer-delete", "machine-delete":
		if !hasLAPI {
			platform.Error(w, 409, "Bouncers and machines are kept where the Local API runs")
			return
		}
		if !objectName.MatchString(in.Name) {
			platform.Error(w, 400, "Invalid name")
			return
		}
	}
	if in.Confirm != want {
		platform.Error(w, 400, "Confirm the change by naming "+want)
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the CrowdSec settings")
		return
	}
	sub := &submission{user: u, client: platform.ClientAddress(r), op: in.Op, change: &in, steps: []Step{{Kind: "server", ID: env, Name: name, State: "pending"}}, sources: 1, s: s}
	req, err := m.record(ctx, r, sub)
	if err != nil {
		answer(w, err)
		return
	}
	platform.JSON(w, 202, req)
}

// NewBouncer is a bouncer just created, with its key shown this once, or
// handed to a secret Shared Value (SharedValue, Stored) and not shown.
type NewBouncer struct {
	Name        string `json:"name"`
	Key         string `json:"key,omitempty"`
	SharedValue string `json:"sharedValue,omitempty"`
	Stored      bool   `json:"stored"`
	Note        string `json:"note,omitempty"`
}

// Handoff asks for a new credential to go into a secret Shared Value
// instead of being shown: SharedValue names it, Replace replaces an
// existing secret of that name.
type Handoff struct {
	SharedValue string `json:"sharedValue"`
	Replace     bool   `json:"replaceSharedValue"`
}

// checkHandoff checks a hand-off before anything is created: an
// administrator in their own right, in a browser, and a name that can be
// used. It reports false after answering.
func (m *Module) checkHandoff(w http.ResponseWriter, r *http.Request, h Handoff) bool {
	if h.SharedValue == "" {
		return true
	}
	if !strictAdmin(w, r) || !browserOnly(w, r) {
		return false
	}
	switch err := sharedvalues.CheckSecretName(r.Context(), m.DB, h.SharedValue, h.Replace); {
	case errors.Is(err, sharedvalues.ErrExists):
		platform.Error(w, 409, "Shared Value "+h.SharedValue+" exists; choose Replace It to overwrite it")
		return false
	case err != nil:
		platform.Error(w, 400, err.Error())
		return false
	}
	return true
}

// handOff saves a new credential into its Shared Value. When that fails
// the credential is shown once instead, so it is never lost.
func (m *Module) handOff(r *http.Request, h Handoff, secret string) (stored bool, note string) {
	if h.SharedValue == "" {
		return false, ""
	}
	if err := sharedvalues.StoreSecret(r.Context(), m.DB, m.Vault, h.SharedValue, secret, platform.CurrentUser(r).Username, h.Replace); err != nil {
		return false, "It could not be saved to Shared Value " + h.SharedValue + " (" + err.Error() + "), so it is shown here once instead"
	}
	return true, "Saved to Shared Value " + h.SharedValue + ": bind it in the stack or deployment that uses it and redeploy, then check its Last Seen here"
}

// addBouncer creates a bouncer on a Server where the Local API runs and
// returns its key once: administrators, after a recent sign-in. Core keeps
// no copy, and the key is never logged or audited.
func (m *Module) addBouncer(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name string `json:"name"`
		Handoff
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || !objectName.MatchString(strings.TrimSpace(in.Name)) {
		platform.Error(w, 400, "Name the bouncer in letters, digits, dots, dashes and underscores")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !m.checkHandoff(w, r, in.Handoff) {
		return
	}
	ctx, env := r.Context(), r.PathValue("id")
	var hasLAPI bool
	if err := m.DB.QueryRow(ctx, `SELECT lapi FROM crowdsec_servers WHERE environment_id::text=$1 AND state='ok'`, env).Scan(&hasLAPI); err != nil || !hasLAPI {
		platform.Error(w, 409, "Bouncers are added where CrowdSec's Local API runs")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	agent, err := m.agentOf(ctx, env)
	if err != nil || m.Act == nil {
		platform.Error(w, 409, "CrowdSec needs an agent-managed Server")
		return
	}
	res, err := m.Act(ctx, agent, agentprotocol.CrowdSecAction{Op: agentprotocol.CrowdSecBouncerAdd, Name: in.Name})
	outcome, msg := "success", ""
	switch {
	case err != nil:
		outcome, msg = "failed", err.Error()
	case !res.OK:
		outcome, msg = "failed", res.Message
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.bouncer.create", in.Name, outcome, map[string]any{"server": env, "message": msg, "sharedValue": in.SharedValue}))
	if outcome != "success" {
		platform.Error(w, 502, firstNonEmpty(msg, "CrowdSec did not add the bouncer"))
		return
	}
	out := NewBouncer{Name: in.Name, SharedValue: in.SharedValue}
	out.Stored, out.Note = m.handOff(r, in.Handoff, res.Secret)
	if !out.Stored {
		out.Key = res.Secret
	}
	res = agentprotocol.CrowdSecActionResult{}
	if t, err := m.target(ctx, env); err == nil && m.Status != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Minute)
			defer cancel()
			_ = m.poll(ctx, t)
		}()
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, out)
}

// ApprovalPermit decides who may answer a CrowdSec approval beyond what
// the approval names: a person in their own right, never an AI client or
// a role raised by delegation. (Approving also needs a recent browser
// sign-in, which API keys never have: the kind asks for step-up.)
func (m *Module) ApprovalPermit(ctx context.Context, _ approvals.Approval, _ platform.User) (bool, string) {
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false, "AI clients cannot answer CrowdSec approvals"
	}
	if d, ok := platform.DelegationFrom(ctx); (ok && d.Role != "admin") || platform.RaisedWithoutGrant(ctx) {
		return false, "Answering CrowdSec approvals needs the role in your own right, not through delegation"
	}
	return true, ""
}

// ApprovalResolved runs an approved request, or closes a rejected,
// expired or cancelled one.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state='rejected',message=$2,finished_at=$3 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Failure(), m.now())
		if err == nil && tag.RowsAffected() > 0 {
			_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state='queued' WHERE id::text=$1 AND state='approval'`, a.RunID)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	m.launch(a.RunID)
}

// execute makes a request's changes one place at a time, recording each
// in history and the audit trail, then reads those places again.
func (m *Module) execute(ctx context.Context, id string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state='running',started_at=$2 WHERE id::text=$1 AND state='queued'`, id, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The CrowdSec request is not waiting to run")
	}
	var op, scope, value, actor, name, role string
	var rawSteps, rawParams []byte
	if err := m.DB.QueryRow(ctx, `SELECT op,scope,value,targets,params,requested_by,requested_by_name,requested_by_role FROM crowdsec_requests WHERE id::text=$1`, id).
		Scan(&op, &scope, &value, &rawSteps, &rawParams, &actor, &name, &role); err != nil {
		return errors.New("The CrowdSec request is gone")
	}
	if op == "plan-apply" {
		return m.executePlan(ctx, id, value, rawSteps, rawParams, actor, name, role)
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var steps []Step
	var params map[string]any
	if err := json.Unmarshal(rawSteps, &steps); err != nil {
		return err
	}
	_ = json.Unmarshal(rawParams, &params)
	str := func(k string) string {
		if s, ok := params[k].(string); ok {
			return s
		}
		return ""
	}
	in := agentprotocol.CrowdSecAction{Op: op, Scope: scope, Value: value, Duration: str("duration"), Type: str("type"), Reason: str("reason"), Name: str("name"), Comment: str("comment")}
	if n, ok := params["decisionId"].(float64); ok {
		in.DecisionID = int64(n)
	}
	if n, ok := params["expiresHours"].(float64); ok && n > 0 {
		in.Duration = (time.Duration(n) * time.Hour).String()
	}
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	failed := 0
	var servers []target
	var conns []string
	for i := range steps {
		s := &steps[i]
		if ctx.Err() != nil {
			s.State, s.Message = "failed", "Cancelled"
			failed++
			continue
		}
		var err error
		if s.Kind == "server" {
			var agent string
			agent, err = m.agentOf(ctx, s.ID)
			if err == nil {
				var res agentprotocol.CrowdSecActionResult
				act := in
				if op == "hub-upgrade" {
					// Held items, as they are when it runs, are left out.
					for k := range m.holds(ctx, s.ID) {
						act.Except = append(act.Except, k)
					}
					sort.Strings(act.Except)
				}
				res, err = m.Act(ctx, agent, act)
				if err == nil && res.OK && res.Output != "" {
					s.Message = clip(res.Output, 500)
				}
				if err == nil && !res.OK {
					err = errors.New(res.Message)
				}
			}
			servers = append(servers, target{ID: s.ID, Name: s.Name, Agent: agent})
		} else {
			var c lapiConn
			c, err = m.openConn(ctx, s.ID)
			if err == nil {
				switch op {
				case "ban":
					err = m.lapiBan(ctx, c, in, name)
				case "unban":
					err = m.lapiUnban(ctx, c, in)
				default:
					err = errors.New("Only Ban and Unban go through a Local API")
				}
			}
			conns = append(conns, s.ID)
		}
		outcome := "success"
		if err != nil {
			s.State, s.Message = "failed", clip(err.Error(), 500)
			failed++
			outcome = "failed"
		} else {
			s.State = "done"
			if op == "ban" || op == "unban" {
				src := source{Key: "env:" + s.ID, Env: s.ID}
				if s.Kind != "server" {
					src = source{Key: "lapi:" + s.ID, LAPI: s.ID}
				}
				_, _ = m.DB.Exec(ctx, `INSERT INTO crowdsec_events(source,environment_id,lapi_id,kind,value,scope,type,origin,scenario,actor,at) VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,'wemanageit',$8,$9,$10)`,
					src.Key, nullable(src.Env), nullable(src.LAPI), op, value, scope, in.Type, in.Reason, name, m.now())
			}
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: name, ActorID: actor, Action: "crowdsec." + op + ".run", Resource: firstNonEmpty(value, in.Name), Outcome: outcome, Category: "execution",
			Details: map[string]any{"request": id, "target": s.Name, "kind": s.Kind, "id": s.ID, "message": s.Message}})
	}
	state := "done"
	switch {
	case failed == len(steps):
		state = "failed"
	case failed > 0:
		state = "partial"
	}
	rawSteps, _ = json.Marshal(steps)
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_requests SET state=$2,targets=$3,finished_at=$4 WHERE id::text=$1`, id, state, rawSteps, m.now())
	_ = live.Publish(ctx, m.DB, "/crowdsec/requests")
	for _, t := range servers {
		if t.Agent != "" && m.Status != nil {
			_ = m.poll(ctx, t)
		}
	}
	for _, c := range conns {
		_ = m.pollLAPI(ctx, c)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d failed", failed, len(steps))
	}
	return nil
}

// agentOf is a Server's agent.
func (m *Module) agentOf(ctx context.Context, env string) (string, error) {
	var endpoint string
	if err := m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, env).Scan(&endpoint); err != nil {
		return "", errors.New("The Server is gone")
	}
	agent, ok := strings.CutPrefix(endpoint, "agent://")
	if !ok {
		return "", errNoAgent
	}
	return agent, nil
}

// target is an eligible Server, for reading it now.
func (m *Module) target(ctx context.Context, env string) (target, error) {
	var t target
	err := m.DB.QueryRow(ctx, `SELECT * FROM (`+m.eligible()+`) t(id,name,agent) WHERE id=$1`, env).Scan(&t.ID, &t.Name, &t.Agent)
	return t, err
}
