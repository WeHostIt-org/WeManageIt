package flows

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// WeManageIt nodes call Core's own API in the coordinator, as the person
// the run acts as with their own role: the call is authorized, gated by
// the change calendar and audited as the same call made directly is. A
// node never does more than that person may.
//
// Infrastructure nodes (Procedures, Stack changes, commands on Servers
// and Actions that make changes) also ask for an Approval on every run:
// they check first that the run may do what it asks (so nobody approves
// what cannot run), then wait for someone to approve, then run and write
// a flow.node.<operation> audit entry.

// WMI is how WeManageIt nodes reach Core.
type WMI struct {
	// API is Core's private API behind authorization and the audit trail.
	API http.Handler
	// Can reports whether a request's user may call an operation, without
	// calling it.
	Can func(r *http.Request, method, path string) bool
	// CanRead reports whether a person may read a resource of a permission
	// kind, for event triggers.
	CanRead func(ctx context.Context, userID, kind, id string) bool
	// MayBan reports whether a person is active and may ban addresses in
	// their own right, for CrowdSec: Ban Address without an Approval; nil
	// allows nobody that.
	MayBan func(ctx context.Context, userID string) bool
}

const wmiSchema = `
CREATE TABLE IF NOT EXISTS flow_node_ops (
 run_id text NOT NULL, path text NOT NULL, idx int NOT NULL,
 ref text NOT NULL DEFAULT '', state text NOT NULL, result jsonb,
 updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (run_id, path, idx));`

// apiError is a refusal from Core's API.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string { return e.Message }

// wmiActor is whoever the run acts as, with their own role. A disabled or
// removed user's runs cannot call WeManageIt.
func (r *graphRun) wmiActor(ctx context.Context) (platform.User, error) {
	if r.m.WMI == nil || r.m.WMI.API == nil {
		return platform.User{}, errors.New("WeManageIt nodes are unavailable")
	}
	return r.runUser(ctx)
}

// runUser is whoever the run acts as, with their own role, while they are
// active.
func (r *graphRun) runUser(ctx context.Context) (platform.User, error) {
	var u platform.User
	err := r.m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE (id::text=$1 OR ($1='' AND username=$2)) AND status='active'`,
		r.actor.ID, r.actor.Username).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return platform.User{}, fmt.Errorf("%s can no longer run WeManageIt nodes", orName(r.actor.Username, "whoever started the run"))
	}
	return u, nil
}

func orName(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// wmiContext is ctx as u alone: any delegation that let the run start is
// dropped, and changes it makes are an automation's.
func wmiContext(ctx context.Context, u platform.User) context.Context {
	ctx = sharedvalues.Own(platform.WithoutDelegation(ctx))
	ctx = platform.WithChangeOrigin(ctx, platform.OriginAutomation)
	return platform.WithUser(ctx, u)
}

// nodeContext is ctx as u for a node's call into Core, keeping the caps
// of the request that started the run (a run token's authors), which
// authorize enforces on every call.
func (r *graphRun) nodeContext(ctx context.Context, u platform.User) context.Context {
	return platform.WithRunCaps(wmiContext(ctx, u), r.p.Caps)
}

// api calls Core's API as u; out receives the JSON response.
func (r *graphRun) api(ctx context.Context, u platform.User, method, path string, body, out any) error {
	var reader *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	} else {
		reader = bytes.NewReader(nil)
	}
	if inTenant(ctx) {
		// The gate confines the call as its own route needs, as this tenant.
		ctx = tenant.With(tenant.AsPlatform(ctx), tenant.Of(ctx))
		if r.m.Tenants.Call != nil {
			ctx = r.m.Tenants.Call(ctx)
		}
	}
	caused := withChain(platform.WithFlowRun(r.nodeContext(ctx, u), r.p.FlowID), append(slices.Clone(r.p.Chain), r.p.FlowID))
	req, err := http.NewRequestWithContext(caused, method, "http://core"+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WeManageIt-Flow-Run", r.id)
	if inTenant(ctx) {
		req.Header.Set("X-WMI-Tenant", tenant.Of(ctx).String())
	}
	rec := httptest.NewRecorder()
	r.m.WMI.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		if rec.Code == http.StatusLocked {
			e.Error = "the change calendar blocks this now: " + e.Error
		}
		return &apiError{Status: rec.Code, Message: e.Error}
	}
	if out != nil && rec.Body.Len() > 0 {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

// can reports whether u may call an operation.
func (r *graphRun) can(ctx context.Context, u platform.User, method, path string) bool {
	if r.m.WMI.Can == nil {
		return u.Role == "admin"
	}
	req, err := http.NewRequestWithContext(r.nodeContext(ctx, u), method, "http://core"+path, http.NoBody)
	if err != nil {
		return false
	}
	return r.m.WMI.Can(req, method, path)
}

// pathOf builds an API path from its literal first part (api) and the
// rest, each escaped, so a name from an expression stays one segment.
func pathOf(first string, parts ...string) string {
	var b strings.Builder
	b.WriteString("/" + first)
	for _, p := range parts {
		if strings.Trim(p, ".") == "" {
			// . and .. would climb out of the path.
			p = strings.ReplaceAll(p, ".", "%2E")
			b.WriteString("/" + p)
			continue
		}
		b.WriteString("/" + url.PathEscape(p))
	}
	return b.String()
}

// --- The gate ---------------------------------------------------------

// gateOp is one thing an infrastructure node will do.
type gateOp struct {
	// Label says what it does, for the Approval ("Deploy Stack web").
	Label string
	// Method and Path are the API call it makes, checked before asking;
	// a plugin node's operation has none.
	Method, Path string
	// Change, when set, is previewed against the change calendar.
	Change *changeCheck
	// Exact, when set, is Core's fingerprint of what the operation does and
	// where, by ID; the Approval is bound to it instead of the label.
	Exact string
}

// gateBinding names exactly what a set of operations does, whatever their
// order, for the Approval to be compared with when the run goes on.
func gateBinding(ops []gateOp) string {
	out := make([]string, 0, len(ops))
	for _, op := range ops {
		if op.Exact != "" {
			out = append(out, op.Exact)
			continue
		}
		b, _ := json.Marshal([]any{op.Method, op.Path, op.Label, op.Change})
		sum := sha256.Sum256(b)
		out = append(out, hex.EncodeToString(sum[:]))
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// changeCheck is a POST /api/changes/check request.
type changeCheck struct {
	Kind     string   `json:"kind"`
	Class    string   `json:"class,omitempty"`
	Resource string   `json:"resource,omitempty"`
	Label    string   `json:"label,omitempty"`
	Servers  []string `json:"servers,omitempty"`
	Stacks   []string `json:"stacks,omitempty"`
}

// changeVerdict is the change calendar's preview.
type changeVerdict struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	Freezes []struct {
		Name string `json:"name"`
	} `json:"freezes,omitempty"`
}

// gateSpec are the Approval settings every infrastructure node has.
var gateSpec = []ParamSpec{
	{Name: "approvers", Label: "Approvers", Type: "list", Description: "Groups who may approve each run; empty is workspace admins."},
	{Name: "approvalTimeout", Label: "Wait for approval (seconds)", Type: "number", Default: 24 * 3600},
	{Name: "approverNotStarter", Label: "Not whoever started the run", Type: "boolean", Default: true},
	stepUpSpec,
}

// stepUpSpec is the Require Recent Sign-In switch of approval nodes: the
// approver signs in again before approving (the Approval's step_up).
var stepUpSpec = ParamSpec{Name: "requireRecentSignIn", Label: "Require Recent Sign-In", Type: "boolean", Default: false}

// lockedStepUp is the switch on a node that changes infrastructure: always
// on, shown locked.
var lockedStepUp = ParamSpec{Name: "requireRecentSignIn", Label: "Require Recent Sign-In", Type: "boolean", Default: true, Locked: true,
	Description: "Require Recent Sign-In (always on: this node changes infrastructure)"}

// forcedStepUp are the nodes that start, stop, delete, restore or deploy
// things: their approvers always sign in recently, whatever the Flow
// saved (Flows saved before the switch existed ask for it too).
// SSH and SFTP run commands and change files on any host they reach.
var forcedStepUp = map[string]bool{"wmi.action": true, "wmi.procedure": true, "wmi.stack": true, "wmi.server.command": true, "wmi.proxmox.guest": true, "wmi.crowdsec.ban": true,
	"wmi.cloud.create": true, "wmi.cloud.destroy": true, "wmi.cloud.resize": true,
	"core.ssh": true, "core.sftp": true}

// withForcedGate is withGate for a node in forcedStepUp.
func withForcedGate(params ...ParamSpec) []ParamSpec { return lockGate(withGate(params...)) }

// lockGate shows the switch of a forced node locked on.
func lockGate(params []ParamSpec) []ParamSpec {
	out := slices.Clone(params)
	for i := range out {
		if out[i].Name == stepUpSpec.Name {
			out[i] = lockedStepUp
		}
	}
	return out
}

// wantsStepUp reports whether a node's Approval asks for a recent
// sign-in: a forced node always, another when its switch is on.
func wantsStepUp(n *Node) bool {
	if forcedStepUp[n.Type] {
		return true
	}
	v, _ := n.Parameters[stepUpSpec.Name].(bool)
	return v
}

func checkGate(n *Node, problem func(string, ...any)) {
	if t := paramInt(n, "approvalTimeout", 24*3600); t < 60 || t > maxApprovalWait {
		problem("wait for an approval between a minute and 30 days")
	}
}

// approved is who approved a gated run (name and account).
type approved struct {
	By, ByID, At string
}

// gate checks that u may do ops and that the change calendar allows them,
// then waits for an Approval of them; errSuspended while it waits. A run
// asks once per node, whatever its items.
func (r *graphRun) gate(ctx context.Context, c *NodeCall, u platform.User, what string, ops []gateOp) (approved, error) {
	return r.gateWith(ctx, c, u, what, ops, gateRule{})
}

// gateRule is what a plugin's guarded operation adds to the gate (plugin
// API 12): its manifest's approvers instead of the node's, never whoever
// started the run, and an Approval of its own for each pass of a loop.
type gateRule struct {
	// Fixed, when set, replaces the node's Approvers and Not Whoever
	// Started settings with Roles or Groups and DisallowSelf.
	Fixed         bool
	Roles, Groups []string
	// Timeout, when set, caps the node's wait.
	Timeout time.Duration
	// Pass is the node's pass in a loop: a later pass asks again.
	Pass int
	// StepUp asks the approver for a recent sign-in: for a node whose
	// Approval stands in for the person's own (Create Proxmox Guest).
	StepUp bool
}

func (r *graphRun) gateWith(ctx context.Context, c *NodeCall, u platform.User, what string, ops []gateOp, rule gateRule) (approved, error) {
	if r.m.Approvals == nil {
		return approved{}, errors.New("approvals are unavailable, so infrastructure nodes cannot run")
	}
	if len(ops) == 0 {
		return approved{}, errors.New("nothing to do")
	}
	var lines, verdicts []string
	for _, op := range ops {
		if op.Method != "" && !r.can(ctx, u, op.Method, op.Path) {
			return approved{}, fmt.Errorf("%s may not %s", u.Username, lowerFirst(op.Label))
		}
		lines = append(lines, "- "+op.Label)
		if op.Change != nil {
			var v changeVerdict
			if err := r.api(ctx, u, http.MethodPost, "/api/changes/check", op.Change, &v); err != nil {
				return approved{}, fmt.Errorf("checking the change calendar: %w", err)
			}
			switch v.Outcome {
			case "block", "defer":
				return approved{}, fmt.Errorf("the change calendar blocks %s now: %s", lowerFirst(op.Label), orName(v.Reason, v.Outcome))
			case "approval":
				return approved{}, fmt.Errorf("the change calendar needs an approved change request to %s now: %s", lowerFirst(op.Label), orName(v.Reason, "a freeze is on"))
			case "", "allow":
			default:
				verdicts = append(verdicts, fmt.Sprintf("- %s: %s (%s)", op.Label, v.Outcome, orName(v.Reason, "the change calendar")))
			}
		}
	}
	p := c.Node.Parameters
	var groups []string
	switch g := p["approvers"].(type) {
	case []any:
		for _, x := range g {
			if s, ok := x.(string); ok && strings.TrimSpace(s) != "" {
				groups = append(groups, strings.TrimSpace(s))
			}
		}
	case string:
		for _, s := range strings.Split(g, ",") {
			if s = strings.TrimSpace(s); s != "" {
				groups = append(groups, s)
			}
		}
	}
	var roles []string
	if len(groups) == 0 {
		roles = []string{"admin"}
	}
	notStarter := true
	if v, ok := p["approverNotStarter"].(bool); ok {
		notStarter = v
	}
	timeout := paramInt(c.Node, "approvalTimeout", 24*3600)
	if rule.Fixed {
		groups, roles, notStarter = rule.Groups, rule.Roles, true
	}
	if rule.Timeout > 0 && time.Duration(timeout)*time.Second > rule.Timeout {
		timeout = int(rule.Timeout / time.Second)
	}
	trigger := "run by " + u.Username
	if r.p.Trigger != "" {
		if t := r.byID[r.p.Trigger]; t != nil {
			trigger = "started by " + t.Name + ", acting as " + u.Username
		}
	}
	desc := fmt.Sprintf("Flow **%s** wants to %s:\n\n%s\n\nNode: %s · run %s · %s.",
		r.p.Name, lowerFirst(what), strings.Join(lines, "\n"), c.Node.Name, r.id, trigger)
	if len(verdicts) > 0 {
		desc += "\n\nThe change calendar:\n\n" + strings.Join(verdicts, "\n")
	}
	if r.p.Test {
		desc += "\n\nThis is a test run from the Builder."
	}
	key := c.Path + "#gate"
	if rule.Pass > 0 {
		key += fmt.Sprintf("@%d", rule.Pass)
	}
	if r.toolCall != "" {
		// Each tool call of an AI Agent is approved on its own.
		key += ":" + r.toolCall
	}
	a, err := r.m.Approvals.Open(ctx, approvals.Request{
		WorkspaceID: r.p.WorkspaceID, Kind: "flow", RunID: r.id, Key: key, SourceID: r.p.FlowID, SourceName: r.p.Name,
		Title: what, Description: desc, RequireAuth: true, DisallowSelf: notStarter,
		Groups: groups, Roles: roles, Timeout: time.Duration(timeout) * time.Second, StartedBy: u, StepUp: rule.StepUp || wantsStepUp(c.Node), Binding: gateBinding(ops),
	})
	if err != nil {
		return approved{}, err
	}
	// An approval is for exactly what it showed: if the node's targets
	// came out differently since, it does not cover them. One asked for
	// before bindings were kept has only its text to compare.
	same := a.Binding == gateBinding(ops)
	if a.Binding == "" {
		same = strings.Contains(a.Description, strings.Join(lines, "\n"))
	}
	if !same {
		return approved{}, errors.New("what this node would do changed since it asked for approval; run it again")
	}
	switch a.State {
	case "waiting":
		r.note(c.Path, "waiting for approval")
		r.logf("%s: waiting for approval to %s.", c.Node.Name, lowerFirst(what))
		return approved{}, errSuspended
	case "approved":
		r.note(c.Path, "approved by "+a.Responder)
		r.logf("%s: approved by %s.", c.Node.Name, a.Responder)
		return approved{By: a.Responder, ByID: a.ResponderID, At: time.Now().UTC().Format(time.RFC3339)}, nil
	}
	return approved{}, errors.New(a.Failure())
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// audit records what an infrastructure node did.
func (r *graphRun) audit(ctx context.Context, c *NodeCall, u platform.User, op, resource, outcome string, by approved, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["flow"], details["flowName"], details["run"], details["node"] = r.p.FlowID, r.p.Name, r.id, c.Node.Name
	details["approvedBy"], details["test"] = by.By, r.p.Test
	if err := platform.WriteAudit(ctx, r.m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "flow.node." + op,
		Resource: resource, Outcome: outcome, Category: "execution", Details: details}); err != nil {
		r.logf("%s: could not write the audit entry: %v", c.Node.Name, err)
	}
}

// --- Operations that survive a restart -------------------------------

// errMayHaveRun is an operation the coordinator lost track of: it
// started, but whether it finished is unknown, so it is not done again.
var errMayHaveRun = errors.New("this ran before the run was interrupted and may have finished; check it, then run the node again")

// op runs one operation of a node once per run: a resumed run follows a
// job it already started, or keeps a result it already had, instead of
// doing it again. A failed operation is forgotten, so a retry does it
// again. start returns the job it queued ("" for none) and, when it ran
// to the end itself, the result.
func (r *graphRun) op(ctx context.Context, c *NodeCall, idx int, start func() (job string, result any, err error), follow func(job string) (any, error)) (any, error) {
	var ref, state string
	var stored []byte
	err := r.m.DB.QueryRow(ctx, `SELECT ref,state,result FROM flow_node_ops WHERE run_id=$1 AND path=$2 AND idx=$3`, r.id, r.opPath(c), idx).Scan(&ref, &state, &stored)
	switch {
	case err == nil && state == "done":
		var v any
		_ = json.Unmarshal(stored, &v)
		return v, nil
	case err == nil && ref != "" && follow != nil:
		return r.settle(ctx, c, idx)(follow(ref))
	case err == nil:
		return nil, errMayHaveRun
	}
	if _, err := r.m.DB.Exec(ctx, `INSERT INTO flow_node_ops(run_id,path,idx,state) VALUES($1,$2,$3,'started') ON CONFLICT DO NOTHING`, r.id, r.opPath(c), idx); err != nil {
		return nil, err
	}
	job, result, err := start()
	if err != nil {
		r.forget(ctx, c, idx)
		return nil, err
	}
	if job == "" {
		return r.settle(ctx, c, idx)(result, nil)
	}
	_, _ = r.m.DB.Exec(ctx, `UPDATE flow_node_ops SET ref=$4,updated_at=now() WHERE run_id=$1 AND path=$2 AND idx=$3`, r.id, r.opPath(c), idx, job)
	if follow == nil {
		return r.settle(ctx, c, idx)(result, nil)
	}
	return r.settle(ctx, c, idx)(follow(job))
}

// opPath keys a node's operations: each tool call of an AI Agent's is
// its own.
func (r *graphRun) opPath(c *NodeCall) string {
	if r.toolCall != "" {
		return c.Path + ":" + r.toolCall
	}
	return c.Path
}

func (r *graphRun) settle(ctx context.Context, c *NodeCall, idx int) func(any, error) (any, error) {
	return func(v any, err error) (any, error) {
		if err != nil {
			if ctx.Err() == nil {
				r.forget(ctx, c, idx)
			}
			return nil, err
		}
		b, _ := json.Marshal(v)
		_, _ = r.m.DB.Exec(ctx, `UPDATE flow_node_ops SET state='done',result=$4,updated_at=now() WHERE run_id=$1 AND path=$2 AND idx=$3`, r.id, r.opPath(c), idx, b)
		return v, nil
	}
}

func (r *graphRun) forget(ctx context.Context, c *NodeCall, idx int) {
	_, _ = r.m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM flow_node_ops WHERE run_id=$1 AND path=$2 AND idx=$3`, r.id, r.opPath(c), idx)
}

// followJob waits for a job Core queued and returns its outcome; a job
// that did not succeed fails the node.
func (r *graphRun) followJob(ctx context.Context, c *NodeCall, id string) (map[string]any, error) {
	ticker := time.NewTicker(r.m.Jobs.PollInterval)
	defer ticker.Stop()
	for {
		j, err := r.m.Jobs.Get(ctx, id)
		if err == nil && j.State != "pending" && j.State != "running" {
			out := map[string]any{"job": j.ID, "kind": j.Kind, "state": j.State, "label": j.Label, "log": logTail(j.Output, 4000)}
			if j.StartedAt != nil && j.FinishedAt != nil {
				out["seconds"] = j.FinishedAt.Sub(*j.StartedAt).Seconds()
			}
			r.logf("%s: %s %s.", c.Node.Name, j.Label, j.State)
			if j.State != "succeeded" {
				if reason := failureReason(j.Output); reason != "" {
					return out, fmt.Errorf("%s (execution %s %s)", reason, id, j.State)
				}
				return out, fmt.Errorf("execution %s %s", id, j.State)
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// logTail is the end of a log, at most n bytes, from a line start.
func logTail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 && i < len(s)-1 {
		s = s[i+1:]
	}
	return s
}
