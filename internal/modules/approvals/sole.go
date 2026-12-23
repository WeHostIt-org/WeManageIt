package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The only administrator. An approval that needs someone other than whoever
// asked would lock out an installation with one administrator. Where the
// module that opened it allows that (Request.SoleAdmin), and nobody else
// could answer it, that administrator may approve it: in the app, with a
// recent sign-in and a written reason, which is audited and announced
// outside the app. While anyone else could answer it, someone else must.
//
// Off until someone turns it on (Settings.SoleAdministrator). Changing the
// settings is held the same way: another administrator approves it, or the
// only one gives a reason. It does not apply for some days after an
// administrator was removed (Settings.ChangeDays), so that suspending the
// other administrator is not a way to approve alone.

// soleSchema: a trigger records administrators who stop being one, by
// whatever means (a person, SCIM, a directory, the command line).
const soleSchema = `ALTER TABLE approvals ADD COLUMN IF NOT EXISTS sole_admin boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS approval_settings(id int PRIMARY KEY CHECK(id=1),sole_administrator boolean NOT NULL DEFAULT false,
 change_days int NOT NULL DEFAULT 7 CHECK(change_days BETWEEN 1 AND 90),alerter_id text NOT NULL DEFAULT '',version int NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO approval_settings(id) VALUES(1) ON CONFLICT DO NOTHING;
CREATE TABLE IF NOT EXISTS approval_notice_tests(alerter_id text PRIMARY KEY,version int NOT NULL,tested_by text NOT NULL,tested_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS approval_admin_changes(id bigserial PRIMARY KEY,username text NOT NULL,change text NOT NULL,at timestamptz NOT NULL DEFAULT now());
CREATE OR REPLACE FUNCTION wmi_admin_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE o jsonb := to_jsonb(OLD); n jsonb; what text;
BEGIN
 IF COALESCE(o->>'status','active')<>'active' OR COALESCE(o->>'kind','person')<>'person' OR COALESCE((o->>'emergency')::boolean,false) THEN RETURN NULL; END IF;
 IF TG_OP='UPDATE' THEN n := to_jsonb(NEW); END IF;
 what := CASE WHEN n IS NULL THEN 'deleted'
  WHEN COALESCE(n->>'status','active')<>'active' THEN n->>'status'
  WHEN n->>'role'<>'admin' THEN 'made '||(n->>'role')
  WHEN COALESCE(n->>'kind','person')<>'person' THEN 'made a '||(n->>'kind')||' account'
  WHEN COALESCE((n->>'emergency')::boolean,false) THEN 'made an emergency account' END;
 IF what IS NOT NULL THEN INSERT INTO approval_admin_changes(username,change) VALUES(o->>'username',what); END IF;
 RETURN NULL;
END $$;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM pg_trigger WHERE tgrelid='users'::regclass AND tgname='users_admin_changed') THEN
  CREATE TRIGGER users_admin_changed AFTER UPDATE OR DELETE ON users FOR EACH ROW WHEN (OLD.role='admin') EXECUTE FUNCTION wmi_admin_changed();
  INSERT INTO approval_admin_changes(username,change,at)
   SELECT u.username,to_jsonb(u)->>'status',(to_jsonb(u)->>'status_changed_at')::timestamptz FROM users u
   WHERE u.role='admin' AND COALESCE(to_jsonb(u)->>'status','active')<>'active' AND to_jsonb(u)->>'status_changed_at' IS NOT NULL
   AND NOT EXISTS(SELECT 1 FROM approval_admin_changes);
 END IF;
END $$;`

// SettingsKind is the kind of approval a change to the settings waits for.
const SettingsKind = "approval-settings"

const (
	minReason     = 10
	maxReason     = 1000
	maxChangeDays = 90
)

// settingsPlace says where the rule is turned on, in refusals.
const settingsPlace = "The Only Administrator May Approve Their Own Requests under Automation > Approvals > Approval Settings"

// Channel is a place outside the app a notice can go (an Alerter).
type Channel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Tested reports that a test notice reached it since it last changed.
	Tested  bool `json:"tested"`
	Version int  `json:"-"`
}

// Settings are the approval settings.
type Settings struct {
	// SoleAdministrator lets an installation's only administrator approve
	// their own requests, with a recent sign-in and a reason.
	SoleAdministrator bool `json:"soleAdministrator"`
	// ChangeDays is how long that waits after an administrator was
	// suspended, demoted or deleted.
	ChangeDays int `json:"changeDays"`
	// AlerterID is the Alerter that tells people outside the app.
	AlerterID string `json:"alerterId"`
	// Channels are the Alerters that could.
	Channels []Channel `json:"channels"`
	// OtherAdministrators reports whether the caller is not the only one,
	// so another must approve a change to these settings.
	OtherAdministrators bool `json:"otherAdministrators"`
	// EmergencyAccounts are the other active emergency administrators, who
	// do not count as another administrator.
	EmergencyAccounts []string `json:"emergencyAccounts"`
	// RecentChange is an administrator's removal that holds the rule back.
	RecentChange *AdminChange `json:"recentChange,omitempty"`
	// Pending is a change waiting for another administrator.
	Pending   *PendingSettings `json:"pending,omitempty"`
	Version   int              `json:"version"`
	UpdatedBy string           `json:"updatedBy"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

// AdminChange is an administrator who stopped being one, and until when
// that keeps the only one left from approving their own requests.
type AdminChange struct {
	Username string    `json:"username"`
	Change   string    `json:"change"`
	At       time.Time `json:"at"`
	Until    time.Time `json:"until"`
}

// PendingSettings is a settings change waiting for its approval.
type PendingSettings struct {
	ApprovalID  string       `json:"approvalId"`
	Wanted      SoleSettings `json:"wanted"`
	RequestedBy string       `json:"requestedBy"`
	ExpiresAt   time.Time    `json:"expiresAt"`
	// NoApprover: there is no other administrator any more, so a new
	// change replaces it.
	NoApprover bool `json:"noApprover"`
}

// SoleSettings are the settings a change asks for.
type SoleSettings struct {
	SoleAdministrator bool   `json:"soleAdministrator"`
	ChangeDays        int    `json:"changeDays"`
	AlerterID         string `json:"alerterId"`
}

// SettingsInput changes the approval settings.
type SettingsInput struct {
	SoleAdministrator bool   `json:"soleAdministrator"`
	ChangeDays        int    `json:"changeDays"`
	AlerterID         string `json:"alerterId"`
	Reason            string `json:"reason"`
	Version           int    `json:"version"`
}

// NoticeTestInput sends a test notice.
type NoticeTestInput struct {
	AlerterID string `json:"alerterId"`
}

// Notice is what every administrator should hear: it goes to their
// notifications and to the Alerter it names.
type Notice struct {
	Key, Title, Text, AlerterID string
	Details                     map[string]string
}

// store is what the checks read through: the pool, or the transaction that
// approves.
type store interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// refusal is an answer the caller is told as it is.
type refusal struct {
	code int
	msg  string
}

func (e refusal) Error() string { return e.msg }

// goodReason checks a written reason.
func goodReason(s string) (string, bool) {
	s = strings.TrimSpace(s)
	n := len([]rune(s))
	return s, n >= minReason && n <= maxReason
}

var reasonNeeded = fmt.Sprintf("You are the only administrator, so say why you approve your own request (%d to %d characters)", minReason, maxReason)

// standing selects people with an active account who approve day to day:
// not service accounts, nor emergency ones.
const standing = `COALESCE(to_jsonb(u)->>'status','active')='active' AND COALESCE(to_jsonb(u)->>'kind','person')='person'
 AND COALESCE((to_jsonb(u)->>'expires_at')::timestamptz>now(),true) AND NOT COALESCE((to_jsonb(u)->>'emergency')::boolean,false)`

// others counts the people other than user who could answer an approval of
// this kind: active administrators, holders of the roles it names in its
// workspace (both also by a temporary elevation), the approvers named by
// its groups, and, when it names neither roles nor groups, the workspace's
// administrators. Emergency accounts are not day-to-day approvers and do
// not count, nor do accounts still waiting to be let in or invitations
// nobody accepted. A tenant's administrators are no administrators of this
// installation: they count only by their role in the workspace.
func others(ctx context.Context, q store, a Approval, user string) (int, error) {
	var n int
	roles := append([]string{}, a.Roles...)
	err := q.QueryRow(ctx, `SELECT count(*) FROM users u WHERE u.id::text<>$1 AND `+standing+`
 AND (u.role='admin' OR u.id::text=ANY($2) OR EXISTS(SELECT 1 FROM workspace_members wm
 WHERE wm.workspace_id::text=$4 AND wm.user_id=u.id AND (u.role=ANY($5) OR ($3 AND wm.role IN ('owner','admin')))))`,
		user, append([]string{}, a.approvers...), len(a.Roles) == 0 && len(a.Groups) == 0, a.WorkspaceID, roles).Scan(&n)
	if err != nil || n > 0 {
		return n, err
	}
	var elevations bool
	if err = q.QueryRow(ctx, `SELECT to_regclass('auth_elevations') IS NOT NULL`).Scan(&elevations); err != nil || !elevations {
		return 0, err
	}
	err = q.QueryRow(ctx, `SELECT count(*) FROM auth_elevations e JOIN users u ON u.id=e.user_id
 WHERE e.state='active' AND e.expires_at>now() AND u.id::text<>$1 AND `+standing+` AND (e.role='admin' OR (e.role=ANY($2)
 AND EXISTS(SELECT 1 FROM workspace_members wm WHERE wm.workspace_id::text=$3 AND wm.user_id=u.id)))`, user, roles, a.WorkspaceID).Scan(&n)
	return n, err
}

// emergencies names the active emergency administrators other than user.
func emergencies(ctx context.Context, q store, user string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT u.username FROM users u WHERE u.role='admin' AND u.id::text<>$1 AND COALESCE(to_jsonb(u)->>'status','active')='active'
 AND COALESCE((to_jsonb(u)->>'emergency')::boolean,false) ORDER BY 1`, user)
	if err != nil {
		return nil, err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return append([]string{}, names...), err
}

// recentChange is the last administrator who stopped being one within the
// past days, including by their account's end date.
func recentChange(ctx context.Context, q store, days int) (*AdminChange, error) {
	var c AdminChange
	err := q.QueryRow(ctx, `SELECT username,change,at FROM (SELECT username,change,at FROM approval_admin_changes
 UNION ALL SELECT u.username,'expired',(to_jsonb(u)->>'expires_at')::timestamptz FROM users u WHERE u.role='admin' AND COALESCE(to_jsonb(u)->>'kind','person')='person'
 AND NOT COALESCE((to_jsonb(u)->>'emergency')::boolean,false) AND (to_jsonb(u)->>'expires_at')::timestamptz<=now()) c
 WHERE at>now()-make_interval(days => $1) ORDER BY at DESC LIMIT 1`, days).Scan(&c.Username, &c.Change, &c.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Until = c.At.Add(time.Duration(days) * 24 * time.Hour)
	return &c, nil
}

func (c *AdminChange) why() string {
	const at = "2 January 2006 15:04 UTC"
	return fmt.Sprintf("%s stopped being an administrator (%s) on %s. Until %s, someone else must approve what the only administrator left asks for",
		c.Username, c.Change, c.At.UTC().Format(at), c.Until.UTC().Format(at))
}

// channels lists the Alerters, and which had a test notice since they last
// changed.
func (m *Module) channels(ctx context.Context, q store) ([]Channel, error) {
	out := []Channel{}
	if m.Channels == nil {
		return out, nil
	}
	list, err := m.Channels(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM approval_notice_tests WHERE alerter_id=$1 AND version=$2)`, c.ID, c.Version).Scan(&c.Tested); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// unreachable says why the notice's Alerter cannot be relied on, or "".
func (m *Module) unreachable(ctx context.Context, q store, id string) (string, error) {
	list, err := m.channels(ctx, q)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(c Channel) bool { return c.ID == id })
	switch {
	case i < 0:
		return "The notice about it needs an Alerter that is turned on: choose one for " + settingsPlace, nil
	case !list[i].Tested:
		return "Send a test notice to the Alerter " + list[i].Name + " first, under Automation > Approvals > Approval Settings: it was not tested since it last changed", nil
	}
	return "", nil
}

const another = "You started this run; someone else must approve it"

// sole says why user may not approve a, which they asked for, as the only
// administrator; "" when they may. It must have been so when the request
// was made too, so that removing the other administrator does not release
// what waits.
func (m *Module) sole(ctx context.Context, q store, a Approval, user string) (string, error) {
	if !a.soleOpened {
		return another, nil
	}
	var admin, on bool
	var days int
	var alerter string
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users u WHERE u.id::text=$1 AND u.role='admin' AND COALESCE(to_jsonb(u)->>'status','active')='active'),
 sole_administrator,change_days,alerter_id FROM approval_settings WHERE id=1`, user).Scan(&admin, &on, &days, &alerter); err != nil || !admin {
		return another, err
	}
	if n, err := others(ctx, q, a, user); err != nil || n > 0 {
		return another, err
	}
	if !on {
		return "This needs another administrator's approval and you are the only one: add a second administrator, or turn on " + settingsPlace, nil
	}
	if c, err := recentChange(ctx, q, days); err != nil {
		return another, err
	} else if c != nil {
		return c.why(), nil
	}
	return m.unreachable(ctx, q, alerter)
}

// soleMay reports whether u, who asked for a, may approve it as the only
// administrator.
func (m *Module) soleMay(ctx context.Context, a Approval, u platform.User) (bool, string) {
	if m.DB == nil || u.Role != "admin" {
		return false, another
	}
	why, err := m.sole(ctx, m.DB, a, u.ID)
	if err != nil {
		slog.ErrorContext(ctx, "Approvals: could not tell who else may approve", "approval", a.ID, "error", err)
		return false, another
	}
	return why == "", why
}

// OwnAnswer tells whoever asked for an approval nobody else can give what
// comes next: how to approve it, or what stops them and where to change
// that. It is "" when someone else can approve.
func (m *Module) OwnAnswer(ctx context.Context, a Approval) string {
	if !a.DisallowSelf || !a.soleOpened {
		return ""
	}
	why, err := m.sole(ctx, m.DB, a, a.startedID)
	switch {
	case err != nil:
		return ""
	case why != "":
		return "Waiting for approval. " + why
	}
	return "You are the only administrator: approve this yourself under Approvals, with a recent sign-in and a reason"
}

// holdPeople keeps who may approve, and the settings, as they are until tx
// ends, so a second administrator cannot appear between the count and the
// approval.
func holdPeople(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='10s'`); err != nil {
		return err
	}
	for _, t := range []string{"users", "workspace_members", "auth_elevations"} {
		var there bool
		if err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, t).Scan(&there); err != nil {
			return err
		}
		if there {
			if _, err := tx.Exec(ctx, "LOCK TABLE "+t+" IN SHARE MODE"); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `SELECT 1 FROM approval_settings WHERE id=1 FOR UPDATE`)
	return err
}

// announce queues a notice; what it is about does not happen when it
// cannot be queued. Delivery is retried like any alert's.
func (m *Module) announce(ctx context.Context, n Notice) error {
	if m.Notify == nil {
		return refusal{503, "Notices are unavailable, so nothing was done"}
	}
	if err := m.Notify(ctx, n); err != nil {
		slog.ErrorContext(ctx, "Approvals: could not queue a notice", "key", n.Key, "error", err)
		return refusal{503, "The notice about this could not be queued, so nothing was done. Try again"}
	}
	return nil
}

// recorded passes an audit entry's error on: what it records must not
// happen without it.
func recorded(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	slog.ErrorContext(ctx, "Approvals: an audit entry could not be written, so nothing was done", "error", err)
	return refusal{503, "The audit entry could not be written, so nothing was done. Try again"}
}

func (m *Module) readSettings(ctx context.Context, q store, user string) (Settings, error) {
	var s Settings
	err := q.QueryRow(ctx, `SELECT sole_administrator,change_days,alerter_id,version,updated_by,updated_at FROM approval_settings WHERE id=1`).
		Scan(&s.SoleAdministrator, &s.ChangeDays, &s.AlerterID, &s.Version, &s.UpdatedBy, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	n, err := others(ctx, q, Approval{Roles: []string{"admin"}}, user)
	if err != nil {
		return s, err
	}
	s.OtherAdministrators = n > 0
	if s.EmergencyAccounts, err = emergencies(ctx, q, user); err != nil {
		return s, err
	}
	if s.RecentChange, err = recentChange(ctx, q, s.ChangeDays); err != nil {
		return s, err
	}
	if s.Channels, err = m.channels(ctx, q); err != nil {
		return s, err
	}
	a, err := scan(q.QueryRow(ctx, `SELECT `+columns+` FROM approvals WHERE kind=$1 AND state='waiting' AND expires_at>=now() ORDER BY created_at DESC LIMIT 1`, SettingsKind))
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Pending = &PendingSettings{ApprovalID: a.ID, RequestedBy: a.StartedBy, ExpiresAt: a.ExpiresAt, NoApprover: n == 0}
	return s, json.Unmarshal([]byte(a.SourceID), &s.Pending.Wanted)
}

func (m *Module) sendSettings(w http.ResponseWriter, r *http.Request, code int) {
	s, err := m.readSettings(r.Context(), m.DB, workspaces.Caller(r.Context()).ID)
	if err != nil {
		slog.ErrorContext(r.Context(), "Approvals: could not load the settings", "error", err)
		platform.Error(w, 500, "Could not load the approval settings")
		return
	}
	platform.JSON(w, code, s)
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if workspaces.Caller(r.Context()).Role != "admin" {
		platform.Error(w, 403, "Only administrators see the approval settings")
		return
	}
	m.sendSettings(w, r, 200)
}

// settingsPerson answers unless an administrator asks in person.
func (m *Module) settingsPerson(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	ctx := r.Context()
	u := workspaces.Caller(ctx)
	if u.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		platform.Error(w, 403, "Only administrators change the approval settings")
		return u, false
	}
	if !m.isPerson(ctx, notBrowser(r)) {
		platform.Error(w, 403, "Change this in the app, signed in as yourself: API keys and tokens cannot")
		return u, false
	}
	return u, true
}

// testNotice sends a test notice through an Alerter and remembers that it
// was accepted, for as long as the Alerter does not change.
func (m *Module) testNotice(w http.ResponseWriter, r *http.Request) {
	u, ok := m.settingsPerson(w, r)
	if !ok {
		return
	}
	var in NoticeTestInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	list, err := m.channels(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load the Alerters")
		return
	}
	i := slices.IndexFunc(list, func(c Channel) bool { return c.ID == in.AlerterID })
	if i < 0 || m.SendTest == nil {
		platform.Error(w, 404, "Choose an Alerter that is turned on")
		return
	}
	if err := m.SendTest(ctx, in.AlerterID, "Test of approval notices", u.Username+" checks that this place hears when the only administrator approves their own request."); err != nil {
		platform.Audit(m.DB, r, "approval.settings.test", in.AlerterID, "failed")
		platform.Error(w, 502, "The test notice failed: "+err.Error())
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := recorded(ctx, platform.WriteAudit(ctx, tx, platform.Entry(r, "approval.settings.test", in.AlerterID, "success", nil))); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO approval_notice_tests(alerter_id,version,tested_by) VALUES($1,$2,$3)
 ON CONFLICT(alerter_id) DO UPDATE SET version=EXCLUDED.version,tested_by=EXCLUDED.tested_by,tested_at=now()`, in.AlerterID, list[i].Version, u.Username)
		return err
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	m.sendSettings(w, r, 200)
}

func writeRefusal(w http.ResponseWriter, err error) {
	var no refusal
	if errors.As(err, &no) {
		platform.Error(w, no.code, no.msg)
		return
	}
	slog.Error("Approvals: the settings were not saved", "error", err)
	platform.Error(w, 500, "Could not save the approval settings")
}

// describe says what settings do, for approvers, notices and audits.
func (m *Module) describe(ctx context.Context, x SoleSettings) string {
	if !x.SoleAdministrator {
		return "the only administrator may not approve their own requests"
	}
	name := x.AlerterID
	if list, err := m.channels(ctx, m.DB); err == nil {
		for _, c := range list {
			if c.ID == x.AlerterID {
				name = c.Name
			}
		}
	}
	return fmt.Sprintf("the only administrator may approve their own requests, but not for %d days after another stops being one, and the notice goes to %s", x.ChangeDays, name)
}

func (s Settings) current() SoleSettings {
	return SoleSettings{s.SoleAdministrator, s.ChangeDays, s.AlerterID}
}

// weakens reports whether a change allows more than old did.
func (x SoleSettings) weakens(old SoleSettings) bool {
	return x.ChangeDays < old.ChangeDays || (x.SoleAdministrator && (!old.SoleAdministrator || x.AlerterID != old.AlerterID))
}

// saveSettings changes the settings: at once for the only administrator,
// with a reason, and otherwise once another administrator approves.
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, ok := m.settingsPerson(w, r)
	if !ok {
		return
	}
	var in SettingsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, ok := goodReason(in.Reason)
	if !ok {
		platform.Error(w, 400, fmt.Sprintf("Say why, in %d to %d characters", minReason, maxReason))
		return
	}
	if in.ChangeDays < 1 || in.ChangeDays > maxChangeDays {
		platform.Error(w, 400, fmt.Sprintf("Wait 1 to %d days after an administrator stops being one", maxChangeDays))
		return
	}
	s, err := m.readSettings(ctx, m.DB, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the approval settings")
		return
	}
	want := SoleSettings{in.SoleAdministrator, in.ChangeDays, in.AlerterID}
	switch {
	case in.Version != s.Version:
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	case want == s.current():
		platform.JSON(w, 200, s)
		return
	case s.Pending != nil && !s.Pending.NoApprover:
		platform.Error(w, 409, "A change already waits for an approval")
		return
	}
	if want.SoleAdministrator {
		why, err := m.unreachable(ctx, m.DB, want.AlerterID)
		if err != nil {
			platform.Error(w, 500, "Could not load the Alerters")
			return
		}
		if why != "" {
			platform.Error(w, 400, why)
			return
		}
	}
	if m.StepUp == nil {
		platform.Error(w, 503, "Step-up is unavailable, so this cannot be changed")
		return
	}
	if !m.StepUp(w, r) {
		return
	}
	if s.OtherAdministrators {
		raw, _ := json.Marshal(want)
		if err := recorded(ctx, platform.WriteAudit(ctx, m.DB, platform.Entry(r, "approval.settings.request", "sole-administrator", "asked", map[string]any{"wanted": want, "reason": reason}))); err != nil {
			writeRefusal(w, err)
			return
		}
		if _, err := m.Open(ctx, Request{WorkspaceID: workspaces.DefaultID, Kind: SettingsKind, RunID: platform.ID(), Key: fmt.Sprintf("v%d", s.Version),
			SourceID: string(raw), SourceName: "Approval Settings", Title: "Change the Only Administrator Rule",
			Description: fmt.Sprintf("%s asks for these approval settings: %s.\n\nReason:\n\n%s", u.Username, m.describe(ctx, want), quoted(reason)),
			RequireAuth: true, DisallowSelf: true, StepUp: true, Roles: []string{"admin"}, Timeout: 72 * time.Hour, StartedBy: u}); err != nil {
			platform.Error(w, 500, "Could not open the approval")
			return
		}
		m.sendSettings(w, r, 202)
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := holdPeople(ctx, tx); err != nil {
			return err
		}
		now, err := m.readSettings(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		if now.OtherAdministrators {
			return refusal{409, "There is another administrator now, who has to approve this; reload and try again"}
		}
		if now.RecentChange != nil && want.weakens(now.current()) {
			return refusal{403, now.RecentChange.why()}
		}
		if now.Pending != nil {
			const gone = "Replaced: there is no other administrator any more to approve it"
			if err := recorded(ctx, platform.WriteAudit(ctx, tx, platform.Entry(r, "approval.cancelled", now.Pending.ApprovalID, "success", map[string]any{"message": gone}))); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE approvals SET state='cancelled',message=$2,resolved_at=now() WHERE id=$1 AND state='waiting'`, now.Pending.ApprovalID, gone); err != nil {
				return err
			}
		}
		return m.applySettings(ctx, tx, platform.Entry(r, "approval.settings", "sole-administrator", "success",
			map[string]any{"before": now.current(), "after": want, "reason": reason, "onlyAdministrator": true}), now, want, s.Version, u.Username, "")
	})
	if err != nil {
		writeRefusal(w, err)
		return
	}
	m.sendSettings(w, r, 200)
}

// quoted shows a reason as a Markdown code block, so it cannot pass for
// the rest of the description.
func quoted(s string) string {
	return "    " + strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "\n    ")
}

// applySettings records the change, makes it and announces it, also to the
// Alerter that was told until now; all of it or nothing.
func (m *Module) applySettings(ctx context.Context, tx pgx.Tx, entry platform.AuditEntry, now Settings, want SoleSettings, version int, by, approver string) error {
	if err := recorded(ctx, platform.WriteAudit(ctx, tx, entry)); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE approval_settings SET sole_administrator=$1,change_days=$2,alerter_id=$3,version=version+1,updated_by=$4,updated_at=now() WHERE id=1 AND version=$5`,
		want.SoleAdministrator, want.ChangeDays, want.AlerterID, by, version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return refusal{409, "The settings changed meanwhile; reload and try again"}
	}
	n := Notice{Key: "approvals.sole.settings:" + platform.ID(), Title: "Approval settings changed", AlerterID: want.AlerterID, Details: map[string]string{"user": by},
		Text: by + " changed the approval settings: " + m.describe(ctx, want) + "."}
	if approver != "" {
		n.Text += " " + approver + " approved it."
	}
	if now.AlerterID != "" && now.AlerterID != want.AlerterID {
		old := n
		old.Key, old.AlerterID = n.Key+":before", now.AlerterID
		if err := m.announce(ctx, old); err != nil {
			return err
		}
	}
	return m.announce(ctx, n)
}

// settingsResolved applies a settings change another administrator
// approved, unless the settings changed meanwhile.
func (m *Module) settingsResolved(ctx context.Context, a Approval) {
	if a.State != "approved" {
		return
	}
	var version int
	var want SoleSettings
	entry := platform.AuditEntry{Actor: a.StartedBy, ActorID: a.startedID, Action: "approval.settings", Resource: "sole-administrator"}
	err := func() error {
		if _, err := fmt.Sscanf(a.Key, "v%d", &version); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(a.SourceID), &want); err != nil {
			return err
		}
		entry.Details = map[string]any{"after": want, "approval": a.ID, "approver": a.Responder}
		if want.SoleAdministrator {
			if why, err := m.unreachable(ctx, m.DB, want.AlerterID); err != nil {
				return err
			} else if why != "" {
				return errors.New(why)
			}
		}
		return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			now, err := m.readSettings(ctx, tx, a.startedID)
			if err != nil {
				return err
			}
			made := entry
			made.Outcome = "success; approved by " + a.Responder
			return m.applySettings(ctx, tx, made, now, want, version, a.StartedBy, a.Responder)
		})
	}()
	if err != nil {
		slog.ErrorContext(ctx, "Approvals: an approved settings change was not made", "approval", a.ID, "error", err)
		entry.Outcome = "failure: " + err.Error()
		if err := platform.WriteAudit(ctx, m.DB, entry); err != nil {
			slog.ErrorContext(ctx, "Approvals: could not audit that", "approval", a.ID, "error", err)
		}
	}
}
