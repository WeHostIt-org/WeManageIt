package approvals

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The only administrator. An approval that needs someone other than whoever
// asked would lock out an installation with one administrator. Where the
// module that opened it allows that (Request.SoleAdmin), and nobody else
// could answer it, that administrator may approve it: in the app, with a
// recent sign-in and a written reason, which is audited and announced.
// While anyone else could answer it, someone else must.
//
// Settings.SoleAdministrator turns this off. Changing it is held the same
// way: another administrator approves it, or the only one gives a reason.

const soleSchema = `ALTER TABLE approvals ADD COLUMN IF NOT EXISTS sole_admin boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS approval_settings(id int PRIMARY KEY CHECK(id=1),sole_administrator boolean NOT NULL,version int NOT NULL DEFAULT 1,
 updated_by text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO approval_settings(id,sole_administrator) VALUES(1,true) ON CONFLICT DO NOTHING;`

// SettingsKind is the kind of approval a change to the settings waits for.
const SettingsKind = "approval-settings"

const (
	minReason = 10
	maxReason = 1000
)

// Settings are the approval settings.
type Settings struct {
	// SoleAdministrator lets an installation's only administrator approve
	// their own requests, with a recent sign-in and a reason.
	SoleAdministrator bool `json:"soleAdministrator"`
	// OtherAdministrators reports whether the caller is not the only one,
	// so another must approve a change to these settings.
	OtherAdministrators bool `json:"otherAdministrators"`
	// Pending is a change waiting for another administrator.
	Pending   *PendingSettings `json:"pending,omitempty"`
	Version   int              `json:"version"`
	UpdatedBy string           `json:"updatedBy"`
	UpdatedAt time.Time        `json:"updatedAt"`
}

// PendingSettings is a settings change waiting for its approval.
type PendingSettings struct {
	ApprovalID        string    `json:"approvalId"`
	SoleAdministrator bool      `json:"soleAdministrator"`
	RequestedBy       string    `json:"requestedBy"`
	ExpiresAt         time.Time `json:"expiresAt"`
}

// SettingsInput changes the approval settings.
type SettingsInput struct {
	SoleAdministrator bool   `json:"soleAdministrator"`
	Reason            string `json:"reason"`
	Version           int    `json:"version"`
}

// goodReason checks a written reason.
func goodReason(s string) (string, bool) {
	s = strings.TrimSpace(s)
	return s, len([]rune(s)) >= minReason && len(s) <= maxReason
}

var reasonNeeded = fmt.Sprintf("You are the only administrator, so say why you approve your own request (%d to %d characters)", minReason, maxReason)

// others counts the people other than user who could answer an approval of
// this kind: active administrators (also by a temporary elevation), the
// approvers named by its groups, and, when it names neither roles nor
// groups, the workspace's administrators.
func (m *Module) others(ctx context.Context, a Approval, user string) (int, error) {
	var n int
	err := m.DB.QueryRow(ctx, `SELECT count(*) FROM users u WHERE u.id::text<>$1
 AND COALESCE(to_jsonb(u)->>'status','active')='active' AND COALESCE(to_jsonb(u)->>'kind','person')='person'
 AND COALESCE((to_jsonb(u)->>'expires_at')::timestamptz>now(),true)
 AND (u.role='admin' OR u.id::text=ANY($2) OR ($3 AND EXISTS(SELECT 1 FROM workspace_members wm
 WHERE wm.workspace_id::text=$4 AND wm.user_id=u.id AND wm.role IN ('owner','admin'))))`,
		user, append([]string{}, a.approvers...), len(a.Roles) == 0 && len(a.Groups) == 0, a.WorkspaceID).Scan(&n)
	if err != nil || n > 0 {
		return n, err
	}
	var elevations bool
	if err = m.DB.QueryRow(ctx, `SELECT to_regclass('auth_elevations') IS NOT NULL`).Scan(&elevations); err != nil || !elevations {
		return 0, err
	}
	err = m.DB.QueryRow(ctx, `SELECT count(*) FROM auth_elevations e JOIN users u ON u.id=e.user_id
 WHERE e.state='active' AND e.expires_at>now() AND e.role='admin' AND u.id::text<>$1 AND COALESCE(to_jsonb(u)->>'status','active')='active'`, user).Scan(&n)
	return n, err
}

// soleOn reads the setting; it is off when it cannot be read.
func (m *Module) soleOn(ctx context.Context) bool {
	var on bool
	return m.DB.QueryRow(ctx, `SELECT sole_administrator FROM approval_settings WHERE id=1`).Scan(&on) == nil && on
}

// soleMay reports whether u, who asked for a, may approve it as the only
// administrator. It must have been so when the request was made too, so
// that removing the other administrator does not release what waits.
func (m *Module) soleMay(ctx context.Context, a Approval, u platform.User) (bool, string) {
	const another = "You started this run; someone else must approve it"
	if !a.soleOpened || u.Role != "admin" || m.DB == nil {
		return false, another
	}
	if n, err := m.others(ctx, a, u.ID); err != nil || n > 0 {
		return false, another
	}
	if !m.soleOn(ctx) {
		return false, "You started this run and are the only administrator, but the approval settings require someone else"
	}
	return true, ""
}

// BySelf reports whether whoever started the approval may answer it
// themselves, as the only administrator.
func (m *Module) BySelf(ctx context.Context, a Approval) bool {
	return a.DisallowSelf && a.soleOpened && m.soleOn(ctx)
}

// announce tells the administrators' channels, which reach other people
// and places than the one account that acted.
func (m *Module) announce(ctx context.Context, key, title, text string, details map[string]string) {
	if m.Notify == nil {
		return
	}
	if err := m.Notify(ctx, key, "warning", title, text, details); err != nil {
		slog.ErrorContext(ctx, "Approvals: could not announce", "key", key, "error", err)
	}
}

func (m *Module) readSettings(ctx context.Context, user string) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT sole_administrator,version,updated_by,updated_at FROM approval_settings WHERE id=1`).
		Scan(&s.SoleAdministrator, &s.Version, &s.UpdatedBy, &s.UpdatedAt)
	if err != nil {
		return s, err
	}
	n, err := m.others(ctx, Approval{Roles: []string{"admin"}}, user)
	if err != nil {
		return s, err
	}
	s.OtherAdministrators = n > 0
	rows, err := m.DB.Query(ctx, `SELECT `+columns+` FROM approvals WHERE kind=$1 AND state='waiting' AND expires_at>=now() ORDER BY created_at DESC LIMIT 1`, SettingsKind)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scan(rows)
		if err != nil {
			return s, err
		}
		s.Pending = &PendingSettings{ApprovalID: a.ID, SoleAdministrator: a.SourceID == "on", RequestedBy: a.StartedBy, ExpiresAt: a.ExpiresAt}
	}
	return s, rows.Err()
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	u := workspaces.Caller(r.Context())
	if u.Role != "admin" {
		platform.Error(w, 403, "Only administrators see the approval settings")
		return
	}
	s, err := m.readSettings(r.Context(), u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the approval settings")
		return
	}
	platform.JSON(w, 200, s)
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// saveSettings changes the settings: at once for the only administrator,
// with a reason, and otherwise once another administrator approves.
func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := workspaces.Caller(ctx)
	if d, ok := platform.DelegationFrom(ctx); ok {
		u.Role = d.Role
	}
	if u.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		platform.Error(w, 403, "Only administrators change the approval settings")
		return
	}
	if !m.isPerson(ctx, notBrowser(r)) {
		platform.Error(w, 403, "Change this in the app, signed in as yourself: API keys and tokens cannot")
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
	s, err := m.readSettings(ctx, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load the approval settings")
		return
	}
	switch {
	case in.Version != s.Version:
		platform.Error(w, 409, "The settings changed since you opened them; reload and try again")
		return
	case in.SoleAdministrator == s.SoleAdministrator:
		platform.JSON(w, 200, s)
		return
	case s.Pending != nil:
		platform.Error(w, 409, "A change already waits for an approval")
		return
	}
	if m.StepUp == nil {
		platform.Error(w, 503, "Step-up is unavailable, so this cannot be changed")
		return
	}
	if !m.StepUp(w, r) {
		return
	}
	if s.OtherAdministrators {
		a, err := m.Open(ctx, Request{WorkspaceID: workspaces.DefaultID, Kind: SettingsKind, RunID: platform.ID(), Key: fmt.Sprintf("v%d", s.Version),
			SourceID: onOff(in.SoleAdministrator), SourceName: "Approval Settings", Title: "Turn the Only Administrator Rule " + map[bool]string{true: "On", false: "Off"}[in.SoleAdministrator],
			Description: fmt.Sprintf("%s asks to turn **%s** the rule that lets an installation's only administrator approve their own requests.\n\nReason:\n%s", u.Username, onOff(in.SoleAdministrator), quoted(reason)),
			RequireAuth: true, DisallowSelf: true, StepUp: true, Roles: []string{"admin"}, Timeout: 72 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 500, "Could not open the approval")
			return
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "approval.settings.request", a.ID, "waiting", map[string]any{"soleAdministrator": in.SoleAdministrator, "reason": reason}))
		if s, err = m.readSettings(ctx, u.ID); err != nil {
			platform.Error(w, 500, "Could not load the approval settings")
			return
		}
		platform.JSON(w, 202, s)
		return
	}
	if err := m.applySettings(ctx, in.SoleAdministrator, s.Version, u.Username); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "approval.settings", "sole-administrator", "success",
		map[string]any{"soleAdministrator": in.SoleAdministrator, "reason": reason, "onlyAdministrator": true}))
	m.announceSettings(ctx, in.SoleAdministrator, u.Username, "")
	if s, err = m.readSettings(ctx, u.ID); err != nil {
		platform.Error(w, 500, "Could not load the approval settings")
		return
	}
	platform.JSON(w, 200, s)
}

// quoted shows a reason as a Markdown code block, so it cannot pass for
// the rest of the description.
func quoted(s string) string {
	return "    " + strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", "\n    ")
}

func (m *Module) applySettings(ctx context.Context, on bool, version int, by string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE approval_settings SET sole_administrator=$1,version=version+1,updated_by=$2,updated_at=now() WHERE id=1 AND version=$3`, on, by, version)
	if err != nil || tag.RowsAffected() == 0 {
		return fmt.Errorf("The settings changed meanwhile; reload and try again")
	}
	return nil
}

func (m *Module) announceSettings(ctx context.Context, on bool, by, approver string) {
	text := by + " turned " + onOff(on) + " the rule that lets the only administrator approve their own requests."
	if approver != "" {
		text += " " + approver + " approved it."
	}
	m.announce(ctx, "approvals.sole.settings:"+platform.ID(), "Approval settings changed", text, map[string]string{"user": by})
}

// settingsResolved applies a settings change another administrator
// approved, unless the settings changed meanwhile.
func (m *Module) settingsResolved(ctx context.Context, a Approval) {
	if a.State != "approved" {
		return
	}
	var version int
	_, err := fmt.Sscanf(a.Key, "v%d", &version)
	if err == nil {
		err = m.applySettings(ctx, a.SourceID == "on", version, a.StartedBy)
	}
	outcome := "success; approved by " + a.Responder
	if err != nil {
		outcome = "failure: " + err.Error()
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.StartedBy, ActorID: a.startedID, Action: "approval.settings", Resource: "sole-administrator", Outcome: outcome,
		Details: map[string]any{"soleAdministrator": a.SourceID == "on", "approval": a.ID, "approver": a.Responder}})
	if err == nil {
		m.announceSettings(ctx, a.SourceID == "on", a.StartedBy, a.Responder)
	}
}
