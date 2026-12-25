package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sharedvalues"
)

// An Action, a Flow or an infrastructure project is code, and code can hand
// on what it is given. So a secret that needs a second administrator to be
// revealed needs one for each consumer too. That is decided where the
// value is handed over, for what runs at that moment: a draft, an inline
// script and a definition from a repository pass here like a saved one.
// An agreement is for the secret, the consumer and the consumer's print
// (its code, its settings and where it runs), and holds until one of them
// changes or an administrator revokes it.

// handoverSchema is migration 17: the agreements, and the consumer of each
// running execution, for its children and its calls to the API.
const handoverSchema = `
CREATE TABLE secret_handovers(
 id uuid PRIMARY KEY, consumer text NOT NULL, print text NOT NULL, name text NOT NULL, title text NOT NULL, label text NOT NULL,
 username text NOT NULL, approver text NOT NULL, reason text NOT NULL DEFAULT '', agreed_at timestamptz NOT NULL DEFAULT now(), used_at timestamptz);
CREATE UNIQUE INDEX secret_handovers_use ON secret_handovers(consumer,print,name);
CREATE TABLE secret_runs(
 job_id text PRIMARY KEY, consumer jsonb NOT NULL, guarded boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX secret_runs_age ON secret_runs(created_at);
INSERT INTO module_migrations VALUES('secrets',17);`

const handoverKind = "handover"

// handoverAsk is the target of a request: exactly what is agreed to.
type handoverAsk struct {
	Consumer string   `json:"c"`
	Print    string   `json:"p"`
	Names    []string `json:"n"`
	Title    string   `json:"t"`
}

// consumerKinds word a consumer for people.
var consumerKinds = map[string]string{
	"stack": "the Stack ", "action": "the Action ", "script": "the script ", "flow": "the Flow ", "infrastructure": "the infrastructure environment ",
	"gitops": "the GitOps deployment ", "plugin": "the plugin connection ", "run": "the execution ", "connection": "the connection ",
	"app": "the app ", "cache": "the dependency cache in ", "registry": "the package registry for ", "trigger": "the trigger ", "backup": "the backup repository ", "notification": "the notification ", "monitor": "the monitor ",
}

func consumerKey(c sharedvalues.Consumer) string { return c.Kind + ":" + c.ID }

func consumerTitle(c sharedvalues.Consumer) string { return consumerKinds[c.Kind] + c.Name }

// labelled words names for people: a Credential by its name.
func (m *Module) labelled(ctx context.Context, names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		if id, ok := strings.CutPrefix(n, sharedvalues.CredentialName("")); ok {
			name := id
			_ = m.DB.QueryRow(ctx, `SELECT name FROM connection_resources WHERE id::text=$1`, id).Scan(&name)
			out[i] = "the Credential " + name
		}
	}
	return out
}

// handover answers sharedvalues.Handover: whether a consumer may be given
// these secrets now. Without the agreement it needs it asks for it, and
// answers an error that says so.
func (m *Module) handover(ctx context.Context, c sharedvalues.Consumer, names []string) error {
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return errors.New("Could not read the secrets settings")
	}
	need, err := m.second(ctx, m.DB, s, names)
	if err != nil {
		return errors.New("Could not check which secrets need a second administrator")
	}
	if len(need) == 0 {
		return nil
	}
	if c.Kind == "" {
		return Unapproved{"A second administrator has to agree to " + strings.Join(m.labelled(ctx, need), ", ") + ", and what reads it here does not say what for"}
	}
	own, consumer := tenant.AsPlatform(ctx), consumerKey(c)
	var agreed []string
	if err = m.DB.QueryRow(own, `WITH u AS (UPDATE secret_handovers SET used_at=$4 WHERE consumer=$1 AND print=$2 AND name=ANY($3) RETURNING name) SELECT COALESCE(array_agg(name),'{}') FROM u`,
		consumer, c.Print, need, m.now()).Scan(&agreed); err != nil {
		return errors.New("Could not check the approvals")
	}
	missing := slices.DeleteFunc(slices.Clone(need), func(n string) bool { return slices.Contains(agreed, n) })
	if len(missing) == 0 {
		job := c.Job
		if job == "" {
			job = jobs.Current(ctx)
		}
		if c.Kind == "run" {
			// An execution that began before anything needed a second
			// administrator.
			if err = m.beginRun(ctx, job, sharedvalues.Consumer{Kind: c.Kind, ID: c.ID, Name: c.Name, Job: job}); err != nil {
				return err
			}
		}
		if job != "" {
			_, err = m.DB.Exec(own, `UPDATE secret_runs SET guarded=true WHERE job_id=$1 AND NOT guarded`, job)
		}
		return err
	}
	labels, title := strings.Join(m.labelled(ctx, missing), ", "), consumerTitle(c)
	u := m.asker(ctx, c)
	if u.ID == "" {
		return Unapproved{"A second administrator has to agree that " + title + " gets " + labels + ". Run it yourself once, so that they are asked"}
	}
	raw, _ := json.Marshal(handoverAsk{consumer, c.Print, missing, title})
	target := string(raw)
	var refused bool
	if err = m.DB.QueryRow(own, `SELECT EXISTS(SELECT 1 FROM secret_admin_requests WHERE kind=$1 AND target=$2 AND state='rejected' AND answered_at>$3)`, handoverKind, target, m.now().Add(-adminWait)).Scan(&refused); err != nil {
		return errors.New("Could not check the approvals")
	}
	if refused {
		return Unapproved{"Another administrator did not agree that " + title + " gets " + labels + ". They can be asked again a day after that"}
	}
	excluded, err := grantors(own, m.DB, u.ID, missing)
	if err != nil {
		return errors.New("Could not check who gave the access")
	}
	var editors []string
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE(array_agg(id::text),'{}') FROM users WHERE username=ANY($1)`, append([]string{}, c.Editors...)).Scan(&editors); err != nil {
		return errors.New("Could not check who wrote this")
	}
	reason := "Running " + title
	_, err = m.askAs(own, u, append(excluded, editors...), handoverKind, reason, target, "Give secrets to "+title,
		"It then gets the values of "+labels+" whenever it runs, and what it runs decides where they go. Read its code and settings first. You are asked again when they change."+space(c.Note), "secret.handover",
		func(tx pgx.Tx, action, _ string) error {
			return platform.WriteAudit(own, tx, platform.AuditEntry{Actor: u.Username, Action: action, Resource: title, Outcome: "success", Category: "change", Details: map[string]any{"references": missing}})
		})
	switch {
	case errors.Is(err, errPending):
		return Unapproved{"Another administrator was asked to agree that " + title + " gets " + labels + " and has not answered. Run it again after that"}
	case errors.Is(err, errNobody):
		return Unapproved{"A second administrator has to agree that " + title + " gets " + labels + ", and nobody else can. Whoever wrote it does not count"}
	case err != nil:
		return errors.New("Could not ask for approval")
	}
	return Unapproved{"Another administrator has to agree that " + title + " gets " + labels + ". They were asked under Approvals. Run it again after that"}
}

// asker is the person a missing agreement is asked for: who the consumer
// acts for, who called, or who started the execution. Guests and accounts
// that are not people ask for nothing.
func (m *Module) asker(ctx context.Context, c sharedvalues.Consumer) platform.User {
	id := c.User.ID
	if id == "" {
		id = platform.ContextUser(ctx).ID
	}
	var u platform.User
	_ = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE kind='person' AND status='active' AND id::text=COALESCE(NULLIF($1,''),(SELECT actor_id::text FROM jobs WHERE id::text=$2))`, id, jobs.Current(ctx)).Scan(&u.ID, &u.Username, &u.Role)
	return u
}

// handoverAnswered keeps an agreement.
func (m *Module) handoverAnswered(ctx context.Context, a approvals.Approval, username, reason, target string) {
	var ask handoverAsk
	if json.Unmarshal([]byte(target), &ask) != nil {
		return
	}
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := m.keepAgreement(ctx, tx, ask, username, a.Responder, reason); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_admin_requests SET state='done' WHERE id::text=$1`, a.RunID); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: a.Responder, Action: "secret.handover", Resource: ask.Title, Outcome: "success", Category: "change",
			Details: map[string]any{"references": ask.Names, "asked": username}})
	})
}

// keepAgreement notes that a consumer may be given secrets.
func (m *Module) keepAgreement(ctx context.Context, tx pgx.Tx, ask handoverAsk, username, approver, reason string) error {
	labels := m.labelled(ctx, ask.Names)
	for i, n := range ask.Names {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_handovers(id,consumer,print,name,title,label,username,approver,reason,agreed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
 ON CONFLICT(consumer,print,name) DO NOTHING`, platform.ID(), ask.Consumer, ask.Print, n, ask.Title, labels[i], username, approver, reason, m.now()); err != nil {
			return err
		}
	}
	return nil
}

// beginRun keeps the consumer of an execution while a second administrator
// is asked for anything at all.
func (m *Module) beginRun(ctx context.Context, job string, c sharedvalues.Consumer) error {
	s, err := m.settings(ctx, m.DB)
	if err != nil || strictness(s) == 0 {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = m.DB.Exec(tenant.AsPlatform(ctx), `INSERT INTO secret_runs(job_id,consumer) VALUES($1,$2) ON CONFLICT(job_id) DO UPDATE SET consumer=EXCLUDED.consumer`, job, raw)
	return err
}

func (m *Module) runConsumer(ctx context.Context, job string) (c sharedvalues.Consumer, ok bool) {
	var raw []byte
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT consumer FROM secret_runs WHERE job_id=$1`, job).Scan(&raw)
	return c, err == nil && json.Unmarshal(raw, &c) == nil
}

// guardedRun says whether an execution was given a secret that needs a
// second administrator, so that what it returns is masked as well.
func (m *Module) guardedRun(ctx context.Context, job string) bool {
	var guarded bool
	err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE((SELECT guarded FROM secret_runs WHERE job_id=$1),false)`, job).Scan(&guarded)
	return guarded || err != nil
}

// Handover is an agreement that a consumer gets a secret.
type Handover struct {
	ID       string     `json:"id"`
	Secret   string     `json:"secret"`
	Consumer string     `json:"consumer"`
	Username string     `json:"username"`
	Approver string     `json:"approver"`
	AgreedAt time.Time  `json:"agreedAt"`
	UsedAt   *time.Time `json:"usedAt"`
}

func (m *Module) registerHandovers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-handovers", m.listHandovers)
	mux.HandleFunc("DELETE /api/secret-handovers/{id}", m.revokeHandover)
}

func (m *Module) listHandovers(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,label,title,username,approver,agreed_at,used_at FROM secret_handovers ORDER BY agreed_at DESC,label LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not load the agreed uses")
		return
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Handover])
	if err != nil {
		platform.Error(w, 500, "Could not load the agreed uses")
		return
	}
	platform.JSON(w, 200, append([]Handover{}, out...))
}

func (m *Module) revokeHandover(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	ctx := r.Context()
	var label, title, consumer, print string
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `DELETE FROM secret_handovers WHERE id::text=$1 RETURNING label,title,consumer,print`, r.PathValue("id")).Scan(&label, &title, &consumer, &print); err != nil {
			return err
		}
		// Its files in memory go in the next round.
		if _, err := tx.Exec(ctx, `UPDATE secret_stack_files SET revoked=true WHERE (consumer->>'kind')||':'||(consumer->>'id')=$1 AND consumer->>'print'=$2`, consumer, print); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "secret.handover.revoke", title, "success", nil, map[string]any{"reference": label})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "This use is not agreed to any more")
	case err != nil:
		platform.Error(w, 500, "Could not revoke it")
	default:
		m.wakeFiles()
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}
