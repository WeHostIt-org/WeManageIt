// Package approvals holds the approvals and resume events that durable
// workflows and Flows wait for. Runs poll it: nothing waits on a worker.
package approvals

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

const schema = `
CREATE TABLE approvals(id uuid PRIMARY KEY,workspace_id uuid NOT NULL,kind text NOT NULL CHECK(kind IN ('workflow','flow')),run_id text NOT NULL,
 key text NOT NULL,source_id text NOT NULL DEFAULT '',source_name text NOT NULL DEFAULT '',title text NOT NULL,description text NOT NULL DEFAULT '',
 form jsonb,require_auth boolean NOT NULL DEFAULT false,disallow_self boolean NOT NULL DEFAULT false,groups text[] NOT NULL DEFAULT '{}',
 started_by uuid,started_by_name text NOT NULL DEFAULT '',state text NOT NULL DEFAULT 'waiting' CHECK(state IN ('waiting','approved','rejected','cancelled')),
 response jsonb,message text NOT NULL DEFAULT '',responder text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,resolved_at timestamptz,UNIQUE(kind,run_id,key));
CREATE INDEX approvals_waiting ON approvals(workspace_id,created_at DESC) WHERE state='waiting';
CREATE TABLE approval_secrets(kind text NOT NULL,run_id text NOT NULL,secret text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(kind,run_id));
INSERT INTO module_migrations VALUES('approvals',1);`

// MaxTimeout is the longest an approval waits.
const MaxTimeout = 30 * 24 * time.Hour

// Approval is one wait of a run for an approval or a resume event.
type Approval struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	// Kind is workflow or flow; RunID is the workflow run or the Flow
	// run's first execution, and Key the approval's name in a workflow or
	// its step path in a Flow.
	Kind        string          `json:"kind"`
	RunID       string          `json:"runId"`
	Key         string          `json:"key"`
	SourceID    string          `json:"sourceId"`
	SourceName  string          `json:"sourceName"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Form        json.RawMessage `json:"form,omitempty"`
	RequireAuth bool            `json:"requireAuth"`
	// DisallowSelf stops whoever started the run from approving it.
	DisallowSelf bool     `json:"disallowSelf"`
	Groups       []string `json:"groups"`
	// Roles are the Core roles that may answer it (any when empty).
	Roles     []string       `json:"roles"`
	StartedBy string         `json:"startedBy"`
	State     string         `json:"state"`
	Response  map[string]any `json:"response,omitempty"`
	Message   string         `json:"message,omitempty"`
	Responder string         `json:"responder,omitempty"`
	// ResponderID is the account that answered ("" for a resume link).
	ResponderID string `json:"-"`
	// Binding is what the approval covers, as it was asked for ("" for
	// approvals from before it was kept).
	Binding string `json:"-"`
	// StepUp: approving it needs a recent sign-in (Request.StepUp).
	StepUp     bool       `json:"stepUp,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	// CanRespond reports whether the caller may approve or reject it.
	CanRespond bool `json:"canRespond"`
	// Why says why the caller may not respond.
	Why string `json:"why,omitempty"`
	// SoleAdmin: the caller asked for it and may approve it only as the
	// installation's only administrator, with a written reason (sole.go).
	SoleAdmin bool `json:"soleAdmin,omitempty"`
	// URLs are its links, for those who can see it.
	URLs      *URLs `json:"urls,omitempty"`
	startedID string
	// soleOpened: the kind allows the only administrator to answer their
	// own request, and nobody else could answer it when it opened.
	soleOpened bool
	// approvers are who belonged to Groups when it opened (snapshot is
	// false for approvals from before they were kept).
	approvers []string
	snapshot  bool
}

// StarterID is the account ID of whoever started the run, for kinds'
// Permit checks.
func (a Approval) StarterID() string { return a.startedID }

// Result is what a run receives once an approval is resolved.
func (a Approval) Result() map[string]any {
	resp := a.Response
	if resp == nil {
		resp = map[string]any{}
	}
	return map[string]any{"approved": a.State == "approved", "payload": resp, "approver": a.Responder, "message": a.Message}
}

// Failure is the error a run receives for an approval that was not given,
// or "" while waiting or once approved.
func (a Approval) Failure() string {
	who := a.Responder
	if who == "" {
		who = "someone"
	}
	switch a.State {
	case "rejected":
		if a.Message != "" {
			return "Rejected by " + who + ": " + a.Message
		}
		return "Rejected by " + who
	case "expired":
		return "No one responded before the approval expired"
	case "cancelled":
		return "The approval was cancelled"
	}
	return ""
}

// Request opens an approval.
type Request struct {
	WorkspaceID, Kind, RunID, Key string
	SourceID, SourceName          string
	Title, Description            string
	Form                          json.RawMessage
	RequireAuth, DisallowSelf     bool
	Groups                        []string
	Roles                         []string
	Timeout                       time.Duration
	StartedBy                     platform.User
	// StepUp asks the approver for a recent sign-in whatever the kind: for
	// a Flow step whose Approval stands in for the person's own sign-in.
	StepUp bool
	// SoleAdmin lets whoever asked approve it when they are the
	// installation's only administrator and nobody else could, despite
	// DisallowSelf: with a recent sign-in, a written reason, an audit entry
	// and a notice, while the approval settings allow it (sole.go).
	SoleAdmin bool
	// Binding names exactly what is approved, for the run that asked to
	// compare when it goes on. People read Description instead.
	Binding string
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Base is the address people open approval pages at.
	Base func(ctx context.Context) string
	// Apply checks a response against a form (an Action input schema).
	Apply func(form json.RawMessage, values map[string]any) (map[string]any, error)
	// Resolved is told when an approval is answered, for kinds that do
	// not poll (remediation plans).
	Resolved func(ctx context.Context, a Approval)
	// Answered is told about every approval someone answers, whatever its
	// kind, for WeManageIt Event triggers.
	Answered func(ctx context.Context, a Approval)
	// Opened is told about every new approval and the people who may
	// answer it, so they hear that it waits for them.
	Opened func(ctx context.Context, a Approval, people []string)
	// Separated reports whether someone may use a right separated from
	// administration (always, while duties are not separated); nil does
	// not check.
	Separated func(ctx context.Context, userID, right string) bool
	// StepUp requires a recent sign-in before approving kinds that need it
	// (see Kind); it answers the request when not.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Session reports whether a request came with a person's browser
	// session (the web app or the desktop client), not an API key, a run or
	// plugin token, a service account's token or an AI client. Nil checks
	// only for AI clients and an Authorization header.
	Session func(ctx context.Context) bool
	// Notify queues a notice about what the only administrator approved
	// for themselves or a change to the approval settings, for every
	// administrator and the Alerter it names; Channels lists the Alerters
	// that are turned on, and SendTest sends through one at once.
	Notify   func(ctx context.Context, n Notice) error
	Channels func(ctx context.Context) ([]Channel, error)
	SendTest func(ctx context.Context, id, title, text string) error
	kinds    map[string]Kind
}

// Kind is what a module that opens approvals of its own kind adds: who
// else may not answer them (Permit, after the usual checks), whether
// approving needs step-up, and what to do once one is answered.
//
// The safe rules are the default, so a kind cannot forget them: only a
// person in a browser session approves (never an API key, a token, a
// service account or an AI client), with their own role (a role raised for
// one request by a permission or right does not count), never the person
// who started it when DisallowSelf is set (compared by account ID), and
// with a recent sign-in. A kind relaxes a rule only by naming why.
type Kind struct {
	Permit func(ctx context.Context, a Approval, u platform.User) (bool, string)
	// StepUp is kept for kinds that set it: every kind but workflow and
	// flow needs a recent sign-in to approve unless NoStepUp says why not.
	StepUp bool
	// NoStepUp is why approving this kind needs no recent sign-in; empty
	// (the default) requires one.
	NoStepUp string
	// Machine is why API keys and run, plugin or service account tokens
	// may approve this kind; empty (the default) refuses them. AI clients
	// never approve, whatever a kind says.
	Machine  string
	Resolved func(ctx context.Context, a Approval)
	// Hidden keeps an approval from someone who may not see what it is
	// about, administrators included: they do not list, read or answer it. A kind with Hidden raises no approval Events for Flows,
	// whose owners it cannot check.
	Hidden func(ctx context.Context, a Approval, u platform.User) bool
}

// userDefined are the kinds whose approvals people configure themselves in
// workflows and Flows: they may be open to anyone with the link, and need
// a recent sign-in only when their kind's registration asks for it.
func userDefined(kind string) bool { return kind == "workflow" || kind == "flow" }

// needsStepUp reports whether approving a needs a recent sign-in.
func (m *Module) needsStepUp(a Approval) bool {
	k := m.kinds[a.Kind]
	if k.StepUp || a.StepUp {
		return true
	}
	return !userDefined(a.Kind) && k.NoStepUp == ""
}

// RegisterKind adds a kind of approval opened by another module, such as
// plugin calls (plugin API 6) and compliance.
func (m *Module) RegisterKind(kind string, k Kind) {
	if m.kinds == nil {
		m.kinds = map[string]Kind{}
	}
	m.kinds[kind] = k
}

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.approvals.schema'))`); err != nil {
		return nil, err
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='approvals' AND version=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, schema); err != nil {
			return nil, err
		}
	}
	// Version 2: remediation plans wait for approvals too, and an approval
	// can require a Core role of whoever answers it.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='approvals' AND version=2)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE approvals DROP CONSTRAINT approvals_kind_check;
ALTER TABLE approvals ADD CONSTRAINT approvals_kind_check CHECK(kind IN ('workflow','flow','remediation')),ADD COLUMN roles text[] NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('approvals',2);`); err != nil {
			return nil, err
		}
	}
	// Version 3: an approval keeps who belonged to its groups when it
	// opened; NULL for earlier approvals, which check the groups live.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='approvals' AND version=3)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE approvals ADD COLUMN approvers uuid[];
INSERT INTO module_migrations VALUES('approvals',3);`); err != nil {
			return nil, err
		}
	}
	// Version 4: kinds are validated in Go (RegisterKind), so modules add
	// kinds (plugin, compliance, incident) without a migration each.
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='approvals' AND version=4)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		if _, err = tx.Exec(ctx, `ALTER TABLE approvals DROP CONSTRAINT IF EXISTS approvals_kind_check;
INSERT INTO module_migrations VALUES('approvals',4);`); err != nil {
			return nil, err
		}
	}
	// Who answered is kept by account too, so kinds compare people by ID.
	if _, err = tx.Exec(ctx, `ALTER TABLE approvals ADD COLUMN IF NOT EXISTS responder_id text NOT NULL DEFAULT ''`); err != nil {
		return nil, err
	}
	// An approval a run opens may ask for a recent sign-in whatever its
	// kind (a Flow step that stands in for the person's own, see
	// Request.StepUp).
	if _, err = tx.Exec(ctx, `ALTER TABLE approvals ADD COLUMN IF NOT EXISTS step_up boolean NOT NULL DEFAULT false`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `ALTER TABLE approvals ADD COLUMN IF NOT EXISTS binding text NOT NULL DEFAULT ''`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, soleSchema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	m := &Module{DB: db, Vault: vault}
	m.RegisterKind(SettingsKind, Kind{StepUp: true, Resolved: m.settingsResolved})
	return m, nil
}

// separatedRight is the right a kind of approval needs under separation of
// duties: approving a remediation plan runs it; a compliance approval lets
// a held change through, accepts a risk or runs a fix.
func separatedRight(a Approval) (string, string) {
	switch {
	case a.Kind == "remediation":
		return "remediation.approve", "the Remediation approval right"
	case a.Kind == "compliance" && strings.HasPrefix(a.Key, "plan"):
		return "compliance.remediate", "the Compliance remediation right"
	case a.Kind == "compliance":
		return "compliance.approve", "the Compliance approval right"
	case a.Kind == "iac.apply":
		return "iac.apply", "the Apply Infrastructure Changes right"
	}
	return "", ""
}

// columns reads an approval; a waiting approval past its expiry reads as
// expired.
const columns = `id,workspace_id,kind,run_id,key,source_id,source_name,title,description,form,require_auth,disallow_self,groups,
 COALESCE(started_by::text,''),started_by_name,CASE WHEN state='waiting' AND expires_at<now() THEN 'expired' ELSE state END,
 response,message,responder,created_at,expires_at,resolved_at,roles,approvers IS NOT NULL,COALESCE(approvers::text[],'{}'),responder_id,step_up,sole_admin,binding`

func scan(row pgx.Row) (Approval, error) {
	var a Approval
	var form, resp []byte
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.Kind, &a.RunID, &a.Key, &a.SourceID, &a.SourceName, &a.Title, &a.Description, &form, &a.RequireAuth,
		&a.DisallowSelf, &a.Groups, &a.startedID, &a.StartedBy, &a.State, &resp, &a.Message, &a.Responder, &a.CreatedAt, &a.ExpiresAt, &a.ResolvedAt, &a.Roles,
		&a.snapshot, &a.approvers, &a.ResponderID, &a.StepUp, &a.soleOpened, &a.Binding)
	if len(form) > 0 && string(form) != "null" {
		a.Form = form
	}
	if len(resp) > 0 {
		_ = json.Unmarshal(resp, &a.Response)
	}
	if a.Groups == nil {
		a.Groups = []string{}
	}
	if a.Roles == nil {
		a.Roles = []string{}
	}
	return a, err
}

// Check validates the options of an approval before a run waits on it.
func (m *Module) Check(ctx context.Context, workspaceID string, groups []string, timeout time.Duration) error {
	if timeout < 0 || timeout > MaxTimeout {
		return errors.New("an approval waits at most 30 days")
	}
	if missing := workspaces.GroupsExist(ctx, m.DB, workspaceID, groups); len(missing) > 0 {
		return errors.New("no group named " + strings.Join(missing, ", ") + " in this workspace")
	}
	return nil
}

// Open starts waiting for an approval, or returns the one already open
// under the same key.
func (m *Module) Open(ctx context.Context, q Request) (Approval, error) {
	return m.open(ctx, q, false)
}

// Rehearse does the work of Open and leaves nothing behind, for a caller
// whose answer may not take less time when there is nothing to approve.
func (m *Module) Rehearse(ctx context.Context, q Request) error {
	if _, err := m.open(ctx, q, true); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return nil
}

func (m *Module) open(ctx context.Context, q Request, rehearse bool) (Approval, error) {
	if q.Key == "" || len(q.Key) > 300 {
		return Approval{}, errors.New("an approval needs a name of up to 300 characters")
	}
	if q.Title == "" {
		q.Title = q.Key
	}
	// An AI request shows its approver every argument it runs with, so it
	// may be longer (up to the AI module's MaxShown, 32,000 bytes).
	maxDesc := 10000
	if q.Kind == "ai" {
		maxDesc = 32000
	}
	if len(q.Title) > 200 || len(q.Description) > maxDesc {
		return Approval{}, fmt.Errorf("use a title of up to 200 characters and a description of up to %d", maxDesc)
	}
	if q.Timeout == 0 {
		q.Timeout = 7 * 24 * time.Hour
	}
	if err := m.Check(ctx, q.WorkspaceID, q.Groups, q.Timeout); err != nil {
		return Approval{}, err
	}
	if q.Groups == nil {
		q.Groups = []string{}
	}
	if q.Roles == nil {
		q.Roles = []string{}
	}
	var form any
	if len(q.Form) > 0 && string(q.Form) != "null" {
		form = string(q.Form)
	}
	var started any
	if q.StartedBy.ID != "" {
		started = q.StartedBy.ID
	}
	// Who may answer is decided now: joining a group later does not make
	// someone an approver of an approval already waiting.
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return Approval{}, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO approvals(id,workspace_id,kind,run_id,key,source_id,source_name,title,description,form,require_auth,disallow_self,groups,started_by,started_by_name,expires_at,roles,step_up,binding,approvers)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11,$12,$13,$14,$15,now()+make_interval(secs => $16),$17,$18,$19,
 ARRAY(SELECT DISTINCT unnest(g.members) FROM workspace_groups g WHERE g.workspace_id=$2 AND lower(g.name)=ANY(SELECT lower(x) FROM unnest($13::text[]) x)))
 ON CONFLICT (kind,run_id,key) DO NOTHING`,
		platform.ID(), q.WorkspaceID, q.Kind, q.RunID, q.Key, q.SourceID, q.SourceName, q.Title, q.Description, form, q.RequireAuth, q.DisallowSelf,
		q.Groups, started, q.StartedBy.Username, q.Timeout.Seconds(), q.Roles, q.StepUp, q.Binding)
	if err == nil {
		if rehearse {
			err = tx.Rollback(ctx)
		} else {
			err = tx.Commit(ctx)
		}
	}
	if err != nil {
		return Approval{}, err
	}
	a, err := m.Get(ctx, q.Kind, q.RunID, q.Key)
	if err != nil || tag.RowsAffected() == 0 {
		return a, err
	}
	if q.SoleAdmin && q.DisallowSelf && q.StartedBy.ID != "" {
		// When it cannot be told, someone else must answer.
		if n, err := others(ctx, m.DB, a, a.startedID); err == nil && n == 0 {
			if _, err = m.DB.Exec(ctx, `UPDATE approvals SET sole_admin=true WHERE id=$1`, a.ID); err == nil {
				a.soleOpened = true
			}
		}
	}
	if m.Opened != nil {
		// Whoever opened it does not wait for the messages, and who may
		// answer is each person's own right, not the opener's.
		go m.tellApprovers(a)
	}
	return a, nil
}

// tellApprovers tells the people who may answer an approval that it waits: its
// groups' members, else the people with its roles, else administrators.
func (m *Module) tellApprovers(a Approval) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT u.id::text,u.username,u.role FROM users u WHERE u.kind='person' AND u.status='active' AND CASE WHEN $4='ai' THEN u.id::text=$5
 WHEN cardinality($1::text[])>0 THEN u.id::text=ANY($2) WHEN cardinality($3::text[])>0 THEN u.role=ANY($3) ELSE u.role='admin' END ORDER BY lower(u.username) LIMIT 50`,
		a.Groups, a.approvers, a.Roles, a.Kind, a.startedID)
	if err != nil {
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (platform.User, error) {
		var u platform.User
		err := row.Scan(&u.ID, &u.Username, &u.Role)
		return u, err
	})
	if err != nil {
		return
	}
	people := []string{}
	for _, u := range list {
		if ok, _ := m.permit(ctx, a, u); ok && !m.hidden(ctx, a, u) {
			people = append(people, u.ID)
		}
	}
	if len(people) > 0 {
		m.Opened(ctx, a, people)
	}
}

// Get reads an approval by its run and key.
func (m *Module) Get(ctx context.Context, kind, run, key string) (Approval, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM approvals WHERE kind=$1 AND run_id=$2 AND key=$3`, kind, run, key))
}

// ByID reads an approval.
func (m *Module) ByID(ctx context.Context, id string) (Approval, error) {
	return scan(m.DB.QueryRow(ctx, `SELECT `+columns+` FROM approvals WHERE id::text=$1`, id))
}

// Run lists a run's approvals in the order they opened.
func (m *Module) Run(ctx context.Context, kind, run string) ([]Approval, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM approvals WHERE kind=$1 AND run_id=$2 ORDER BY created_at`, kind, run)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Approval{}
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Waiting counts a run's approvals still waiting (not expired).
func (m *Module) Waiting(ctx context.Context, kind, run string) (int, error) {
	var n int
	err := m.DB.QueryRow(ctx, `SELECT count(*) FROM approvals WHERE kind=$1 AND run_id=$2 AND state='waiting' AND expires_at>=now()`, kind, run).Scan(&n)
	return n, err
}

// Close cancels a run's waiting approvals, when the run is cancelled.
func (m *Module) Close(ctx context.Context, kind, run string) {
	_, _ = m.DB.Exec(ctx, `UPDATE approvals SET state='cancelled',resolved_at=now() WHERE kind=$1 AND run_id=$2 AND state='waiting'`, kind, run)
}

// Settle records an answer given outside WeManageIt (Teleport resolving
// one of its access requests): a waiting approval becomes approved,
// rejected or cancelled with that responder. It does not call the kind's
// Resolved, so the answer is not sent back where it came from. It reports
// whether the approval was still waiting.
func (m *Module) Settle(ctx context.Context, kind, run, key, state, responder, message string) (bool, error) {
	if state != "approved" && state != "rejected" && state != "cancelled" {
		return false, errors.New("settle an approval as approved, rejected or cancelled")
	}
	if len(message) > 2000 {
		message = message[:2000]
	}
	tag, err := m.DB.Exec(ctx, `UPDATE approvals SET state=$4,message=$5,responder=$6,resolved_at=now() WHERE kind=$1 AND run_id=$2 AND key=$3 AND state='waiting'`,
		kind, run, key, state, message, responder)
	return err == nil && tag.RowsAffected() > 0, err
}

// Secret is a run's resume secret, created on first use. Approval tokens
// are derived from it, so a run can hand out links before it waits.
func (m *Module) Secret(ctx context.Context, kind, run string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	if _, err := m.DB.Exec(ctx, `INSERT INTO approval_secrets(kind,run_id,secret) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, kind, run, m.Vault.Seal(hex.EncodeToString(b))); err != nil {
		return "", err
	}
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT secret FROM approval_secrets WHERE kind=$1 AND run_id=$2`, kind, run).Scan(&sealed); err != nil {
		return "", err
	}
	return m.Vault.Open(sealed)
}

// Token is the resume token for one key of a run.
func Token(secret, key string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(key))
	return hex.EncodeToString(h.Sum(nil))
}

// URLs are an approval's links: the page people open, and the resume and
// cancel endpoints for other systems.
type URLs struct {
	Page   string `json:"page"`
	Resume string `json:"resume"`
	Cancel string `json:"cancel"`
}

// Links builds an approval's links from a run's secret.
func Links(base, kind, run, key, secret string) URLs {
	path := url.PathEscape(kind) + "/" + url.PathEscape(run) + "/" + url.PathEscape(key)
	q := "?token=" + Token(secret, key)
	return URLs{
		Page:   base + "/approve/" + path + q,
		Resume: base + "/hooks/approvals/" + path + "/resume" + q,
		Cancel: base + "/hooks/approvals/" + path + "/cancel" + q,
	}
}

// URLs returns an approval's links.
func (m *Module) URLs(ctx context.Context, kind, run, key string) (URLs, error) {
	secret, err := m.Secret(ctx, kind, run)
	if err != nil {
		return URLs{}, err
	}
	base := ""
	if m.Base != nil {
		base = strings.TrimRight(m.Base(ctx), "/")
	}
	return Links(base, kind, run, key, secret), nil
}

// tokenValid checks a resume token in constant time.
func (m *Module) tokenValid(ctx context.Context, a Approval, token string) bool {
	var sealed string
	if token == "" || m.DB.QueryRow(ctx, `SELECT secret FROM approval_secrets WHERE kind=$1 AND run_id=$2`, a.Kind, a.RunID).Scan(&sealed) != nil {
		return false
	}
	secret, err := m.Vault.Open(sealed)
	return err == nil && hmac.Equal([]byte(Token(secret, a.Key)), []byte(token))
}

// permit decides whether u may respond; u is empty for a token.
func (m *Module) permit(ctx context.Context, a Approval, u platform.User) (bool, string) {
	if a.State != "waiting" {
		return false, "This approval is " + a.State
	}
	if u.ID == "" {
		if !a.tokenAnswers() {
			return false, "Sign in to respond to this approval"
		}
		return true, ""
	}
	// An AI client never answers an approval, whatever its kind.
	if _, ai := platform.AIPrincipalFrom(ctx); ai {
		return false, "An AI client cannot answer approvals"
	}
	// A role raised for one request (a permission or right that covers an
	// operation, see auth's serveAs) is not the person's own: they answer
	// with the role they hold. A raise that names no grant is refused.
	if platform.RaisedWithoutGrant(ctx) {
		return false, "This request runs with a raised role; answer approvals with your own"
	}
	if d, ok := platform.DelegationFrom(ctx); ok && platform.ContextUser(ctx).ID == u.ID {
		u.Role = d.Role
	}
	// An AI client's request belongs to its person, whatever their
	// workspaces; its kind decides (see the ai module).
	if workspaces.Role(ctx, m.DB, a.WorkspaceID, u) == "" && !(a.Kind == "ai" && u.ID == a.startedID) {
		return false, "You are not a member of this workspace"
	}
	if len(a.Roles) > 0 && !slices.Contains(a.Roles, u.Role) {
		return false, "Only " + strings.Join(a.Roles, " or ") + " users may respond"
	}
	// Approving a remediation plan runs it, so it needs the separated
	// right like reviewing one does (see auth's separation of duties).
	if right, label := separatedRight(a); right != "" && m.Separated != nil && !m.Separated(ctx, u.ID, right) {
		return false, "This needs " + label + ", which is separated from administration"
	}
	if a.DisallowSelf && u.ID == a.startedID {
		ok, why := m.soleMay(ctx, a, u)
		if !ok {
			return false, why
		}
		a.SoleAdmin = true
	}
	if len(a.Groups) > 0 && !a.SoleAdmin {
		member := slices.Contains(a.approvers, u.ID)
		if !a.snapshot {
			member = workspaces.InGroups(ctx, m.DB, a.WorkspaceID, u.ID, a.Groups)
		}
		if !member {
			return false, "Only members of " + strings.Join(a.Groups, ", ") + " when it opened may respond"
		}
	}
	if k, ok := m.kinds[a.Kind]; ok && k.Permit != nil {
		return k.Permit(ctx, a, u)
	}
	return true, ""
}

// tokenAnswers reports whether an approval's resume link may answer it,
// so its links may be shown: only an open workflow or Flow approval. The
// kinds other modules open (bans, firewall and cloud changes, freezes and
// the like) say who answers them, which a link could not check.
func (a Approval) tokenAnswers() bool {
	return userDefined(a.Kind) && !a.RequireAuth && !a.DisallowSelf && len(a.Groups) == 0 && len(a.Roles) == 0
}

// machineRefusal says why the request in ctx may not approve a: "" for a
// person in a browser session. API keys, run, plugin and service account
// tokens approve only a kind that allows it (Kind.Machine) or an open
// workflow or Flow approval, which its resume link answers anyway.
func (m *Module) machineRefusal(ctx context.Context, a Approval, person bool) string {
	if person || a.tokenAnswers() || m.kinds[a.Kind].Machine != "" {
		return ""
	}
	return "Approve in the app, signed in as yourself: API keys and tokens cannot approve this"
}

// isPerson reports whether ctx is a person's browser session (the web app
// or the desktop client) rather than an API key, a token or a service or
// share account. notBrowser is what the HTTP handler saw of the request
// itself (see notBrowser in http.go).
func (m *Module) isPerson(ctx context.Context, notBrowser bool) bool {
	if _, ai := platform.AIPrincipalFrom(ctx); ai || notBrowser {
		return false
	}
	if m.Session != nil && !m.Session(ctx) {
		return false
	}
	// Service, guest and share accounts are not people who answer
	// approvals; the sign-in rules keep them out already.
	var kind string
	if u := platform.ContextUser(ctx); u.ID != "" && m.DB.QueryRow(ctx, `SELECT COALESCE(to_jsonb(u)->>'kind','person') FROM users u WHERE id::text=$1`, u.ID).Scan(&kind) == nil && kind != "person" {
		return false
	}
	return true
}

var (
	errForbidden = errors.New("forbidden")
	errChanged   = errors.New("This approval was already answered or has expired")
)

// respond resolves an approval: approved with a response, or rejected
// with a message. Responder is a user name, or "" for a token. entry is the
// answer's audit entry: it is written first, in the transaction that
// answers, and nothing happens without it. What waits for the answer is
// told once that is done.
func (m *Module) respond(ctx context.Context, a Approval, approve bool, payload map[string]any, message, responder string, entry platform.AuditEntry) (Approval, error) {
	state := "rejected"
	var resp any
	if approve {
		state = "approved"
		if payload == nil {
			payload = map[string]any{}
		}
		if a.Form != nil && m.Apply != nil {
			checked, err := m.Apply(a.Form, payload)
			if err != nil {
				return a, err
			}
			payload = checked
		}
		raw, err := json.Marshal(payload)
		if err != nil || len(raw) > 1<<20 {
			return a, errors.New("Send a JSON object of up to 1 MiB")
		}
		resp = string(raw)
	}
	if len([]rune(message)) > 2000 {
		return a, errors.New("Use a message of up to 2000 characters")
	}
	responderID := ""
	if u := platform.ContextUser(ctx); responder != "" && u.Username == responder {
		responderID = u.ID
	}
	if responder == "" {
		responder = "resume link"
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var alerter string
		own := a.SoleAdmin && approve
		if own {
			// Who else could approve is counted, and the approval given,
			// while nobody can join or leave.
			if err := holdPeople(ctx, tx); err != nil {
				return err
			}
			why, err := m.sole(ctx, tx, a, responderID)
			if err != nil {
				return err
			}
			if why != "" {
				return refusal{403, why}
			}
			if err = tx.QueryRow(ctx, `SELECT alerter_id FROM approval_settings WHERE id=1`).Scan(&alerter); err != nil {
				return err
			}
		}
		if err := recorded(ctx, platform.WriteAudit(ctx, tx, entry)); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE approvals SET state=$2,response=$3::jsonb,message=$4,responder=$5,responder_id=$6,resolved_at=now() WHERE id=$1 AND state='waiting' AND expires_at>=now()`,
			a.ID, state, resp, message, responder, responderID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
		}
		if own {
			return m.announce(ctx, Notice{Key: "approvals.sole:" + a.ID, Title: "An administrator approved their own request", AlerterID: alerter,
				Text:    responder + " is the only administrator and approved what they asked for: " + a.Title + ". " + message,
				Details: map[string]string{"user": responder, "approval": a.ID}})
		}
		return nil
	})
	if err != nil {
		return a, err
	}
	out, err := m.ByID(ctx, a.ID)
	// A registered kind's Resolved replaces the single Resolved hook.
	if err == nil {
		if k, ok := m.kinds[out.Kind]; ok && k.Resolved != nil {
			k.Resolved(ctx, out)
		} else if m.Resolved != nil {
			m.Resolved(ctx, out)
		}
		// AI requests belong to their person: they raise no Event that would
		// tell other people about them.
		if m.Answered != nil && out.Kind != "ai" && m.kinds[out.Kind].Hidden == nil {
			go m.Answered(context.WithoutCancel(ctx), out)
		}
	}
	return out, err
}
