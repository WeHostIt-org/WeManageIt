package secanalytics

// What a Case can do about what it found. Banning an address, isolating a
// Server and rotating a secret are asked for in the modules that own them,
// with their rights, confirmations and approvals; the Case records the
// request (recordResponse). Closing an account is asked for here, because
// it otherwise happens at once: from a Case another administrator approves
// it first.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const caseAccountSchema = `
CREATE TABLE sec_account_requests(
 id uuid PRIMARY KEY, case_id uuid NOT NULL REFERENCES sec_cases(id) ON DELETE CASCADE,
 user_id text NOT NULL, username text NOT NULL, op text NOT NULL CHECK(op IN ('suspend','disable')), reason text NOT NULL,
 state text NOT NULL CHECK(state IN ('approval','running','done','failed','rejected')), message text NOT NULL DEFAULT '', approval_id text NOT NULL DEFAULT '',
 requested_by text NOT NULL, requested_by_name text NOT NULL, answered_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, finished_at timestamptz);
CREATE UNIQUE INDEX sec_account_requests_one ON sec_account_requests(user_id) WHERE state IN ('approval','running');
CREATE INDEX sec_account_requests_case ON sec_account_requests(case_id);
INSERT INTO module_migrations VALUES('secanalytics',9);`

// AccountApprovalKind is the kind of approvals closing an account waits for.
const AccountApprovalKind = "case_account"

// accountStates are the account states each request leads to.
var accountStates = map[string]string{"suspend": "suspended", "disable": "disabled"}

// Accounts closes accounts (the auth module).
type Accounts interface {
	MayChangeAccount(ctx context.Context, actor platform.User, id string) bool
	SetUserStatus(ctx context.Context, actor, id, to, reason string, reactivate bool) (int, error)
}

// responseTools are where a Case's responses are requested, and how to read
// a request there: what it does, to what, how it stands, and who asked.
var responseTools = map[string]struct{ name, query string }{
	"crowdsec": {"CrowdSec", `SELECT op,value,state,requested_by::text,created_at FROM crowdsec_requests WHERE id::text=$1`},
	"fail2ban": {"Fail2ban", `SELECT op,host(address),state,requested_by::text,created_at FROM fail2ban_requests WHERE id::text=$1`},
	"firewall": {"the firewall", `SELECT kind,server_name,state,requested_by,created_at FROM fw_rule_applications WHERE id::text=$1 AND kind IN ('isolate','release')`},
	"secret":   {"Secrets", `SELECT 'rotate',s.name,r.state,COALESCE((SELECT u.id::text FROM users u WHERE u.username=r.requested_by),''),r.created_at FROM secret_rotation_runs r JOIN secret_inventory s ON s.id=r.secret_id WHERE r.id::text=$1`},
	"account":  {"an account request", `SELECT op,username,state,requested_by,created_at FROM sec_account_requests WHERE id::text=$1`},
}

type responseRequest struct {
	op, target, state, by string
	at                    time.Time
}

func (m *Module) responseRequest(ctx context.Context, tool, id string) (responseRequest, error) {
	var q responseRequest
	t, ok := responseTools[tool]
	if !ok || !isUUID(id) {
		return q, pgx.ErrNoRows
	}
	return q, m.DB.QueryRow(ctx, t.query, id).Scan(&q.op, &q.target, &q.state, &q.by, &q.at)
}

// responseTitle is a response as the timeline names it.
func responseTitle(tool string, q responseRequest) string {
	switch tool {
	case "firewall":
		return map[string]string{"isolate": "Isolate ", "release": "Release "}[q.op] + q.target
	case "secret":
		return "Rotate the secret " + q.target
	case "account":
		return severityName(q.op) + " the account " + q.target
	}
	return fmt.Sprintf("%s %s with %s", severityName(q.op), q.target, responseTools[tool].name)
}

// AccountInput asks to close an account from a Case. Confirm is the
// account's name typed back.
type AccountInput struct {
	UserID string `json:"userId"`
	// Action is suspend (a hold that can be lifted, keys stay but do not
	// work) or disable (API keys are deleted too).
	Action  string `json:"action"`
	Reason  string `json:"reason"`
	Confirm string `json:"confirm"`
}

func (m *Module) requestAccount(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.loadCase(w, r)
	if !ok {
		return
	}
	if !contains(c.Can, "respond") {
		platform.Error(w, 403, "Responses from Cases are off, or you may not change this Case")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var in AccountInput
	if !decode(w, r, 4096, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if m.Accounts == nil || m.OpenApproval == nil {
		platform.Error(w, 409, "Accounts cannot be closed from here")
		return
	}
	switch {
	case accountStates[in.Action] == "":
		platform.Error(w, 400, "Suspend or disable the account")
		return
	case len(in.Reason) < 5 || len(in.Reason) > 250:
		platform.Error(w, 400, "Give a reason of 5 to 250 characters")
		return
	case in.UserID == u.ID:
		platform.Error(w, 409, "You cannot close your own account")
		return
	}
	if _, delegated := platform.DelegationFrom(ctx); delegated || !m.Accounts.MayChangeAccount(ctx, u, in.UserID) {
		platform.Error(w, 403, "Closing an account needs an administrator, and an administrator's account a super administrator")
		return
	}
	name, active := m.activeUser(ctx, in.UserID)
	if !active {
		platform.Error(w, 409, "That account is not active")
		return
	}
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type the account's name to confirm")
		return
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO sec_account_requests(id,case_id,user_id,username,op,reason,state,requested_by,requested_by_name,created_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,'approval',$7,$8,$9) ON CONFLICT DO NOTHING`, id, c.ID, in.UserID, name, in.Action, in.Reason, u.ID, u.Username, m.now().UTC())
	if err != nil {
		platform.Error(w, 500, "Could not ask for this")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Closing this account was already asked for and waits for an answer")
		return
	}
	what := "suspend the account " + name + ": it is signed out everywhere and cannot sign in until it is made active again"
	if in.Action == "disable" {
		what = "disable the account " + name + ": it is signed out everywhere, cannot sign in, and its API keys are deleted"
	}
	a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: AccountApprovalKind, RunID: id, Key: "account", SourceID: c.ID,
		SourceName: fmt.Sprintf("CASE-%d", c.Number), Title: severityName(in.Action) + " the account " + name,
		Description: fmt.Sprintf("%s asks to %s. Reason: %s", u.Username, what, in.Reason),
		RequireAuth: true, DisallowSelf: true, SoleAdmin: true, Roles: []string{"admin"}, Timeout: 24 * time.Hour, StartedBy: u, Binding: in.Action + ":" + in.UserID})
	if err != nil {
		_, _ = m.DB.Exec(ctx, `DELETE FROM sec_account_requests WHERE id::text=$1`, id)
		platform.Error(w, 400, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE sec_account_requests SET approval_id=$2 WHERE id::text=$1`, id, a.ID)
	q := responseRequest{op: in.Action, target: name}
	m.insertItems(w, r, v, c, []newItem{responseItem("account", id, q, m.now())}, "cases.response", map[string]any{"tool": "account", "request": id, "op": in.Action, "account": name, "reason": in.Reason})
}

func responseItem(tool, id string, q responseRequest, at time.Time) newItem {
	return newItem{Kind: "response", Source: tool, Ref: strings.ToLower(id), Title: responseTitle(tool, q), Data: map[string]string{"op": q.op, "value": q.target}, ObservedAt: ptrTime(at)}
}

// AccountApprovalPermit: only someone who could close the account
// themselves answers.
func (m *Module) AccountApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	var target string
	if m.DB.QueryRow(ctx, `SELECT user_id FROM sec_account_requests WHERE id::text=$1`, a.RunID).Scan(&target) != nil {
		return false, "The request is not found"
	}
	if target == u.ID {
		return false, "This is about your own account"
	}
	if m.Accounts == nil || !m.Accounts.MayChangeAccount(ctx, u, target) {
		return false, "Answering needs an administrator, and for an administrator's account a super administrator"
	}
	return true, ""
}

// AccountApprovalResolved closes the account once approved, if whoever
// asked may still do so.
func (m *Module) AccountApprovalResolved(ctx context.Context, a approvals.Approval) {
	ctx = context.WithoutCancel(ctx)
	next, message := "running", ""
	if a.State != "approved" {
		next, message = "rejected", a.Failure()
	}
	var target, name, op, reason, by, byName string
	if m.DB.QueryRow(ctx, `UPDATE sec_account_requests SET state=$2,message=$3,answered_by=$4,finished_at=CASE WHEN $2='rejected' THEN $5::timestamptz END
 WHERE id::text=$1 AND state='approval' RETURNING user_id,username,op,reason,requested_by,requested_by_name`, a.RunID, next, message, a.Responder, m.now().UTC()).
		Scan(&target, &name, &op, &reason, &by, &byName) != nil {
		return
	}
	details := map[string]any{"approval": a.ID, "by": a.Responder, "case": a.SourceName, "account": name, "reason": reason}
	if next == "rejected" {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, ActorID: a.ResponderID, Action: "cases.account.rejected", Resource: target, Outcome: "success", Details: details})
		return
	}
	to := accountStates[op]
	err := errors.New("Whoever asked may not close this account any more")
	if m.Accounts.MayChangeAccount(ctx, platform.User{ID: by, Username: byName}, target) {
		_, err = m.Accounts.SetUserStatus(ctx, by, target, to, a.SourceName+": "+reason, false)
	}
	outcome, state := "success", "done"
	if err != nil {
		outcome, state, message = "failure", "failed", err.Error()
		details["error"] = message
	}
	_, _ = m.DB.Exec(ctx, `UPDATE sec_account_requests SET state=$2,message=$3,finished_at=$4 WHERE id::text=$1`, a.RunID, state, message, m.now().UTC())
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: byName, ActorID: by, Action: "user." + to, Resource: target, Outcome: outcome, Details: details})
}

// settleAccounts closes requests whose approval ended without an answer,
// or that a stopped Core left half done.
func (m *Module) settleAccounts(ctx context.Context) error {
	now := m.now().UTC()
	_, err := m.DB.Exec(ctx, `UPDATE sec_account_requests SET state='failed',finished_at=$1,
 message=CASE WHEN state='approval' THEN 'No one answered in time' ELSE 'Interrupted; look at the account' END
 WHERE state='approval' AND created_at < $1::timestamptz - interval '25 hours' OR state='running' AND created_at < $1::timestamptz - interval '26 hours'`, now)
	return err
}
