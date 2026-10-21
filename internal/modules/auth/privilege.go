package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Privileged access, emergency access and security evidence. Temporary
// elevation raises one person's role for a bounded time after independent
// approval (two approvers for administrator when the policy says so) and a
// step-up at activation; it ends on its own. Emergency accounts are local
// accounts with a second factor that provider enforcement never blocks;
// every use alerts administrators. Security-relevant events reach the
// existing alert pipeline as identity alerts, visible only to
// administrators and the person concerned.
const privilegeSchema = `
CREATE TABLE IF NOT EXISTS auth_elevations(id uuid PRIMARY KEY,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 role text NOT NULL CHECK(role IN ('operator','admin')),justification text NOT NULL,minutes integer NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','approved','active','denied','expired','revoked','cancelled')),
 required_approvals integer NOT NULL DEFAULT 1,approvals jsonb NOT NULL DEFAULT '[]',requested_at timestamptz NOT NULL DEFAULT now(),
 decided_at timestamptz,activated_at timestamptz,expires_at timestamptz,ended_at timestamptz,ended_by text NOT NULL DEFAULT '',note text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS auth_elevations_active ON auth_elevations(user_id) WHERE state='active';
CREATE TABLE IF NOT EXISTS auth_policy_history(id bigserial PRIMARY KEY,kind text NOT NULL,target text NOT NULL,before jsonb NOT NULL,after jsonb NOT NULL,
 actor text NOT NULL,created_at timestamptz NOT NULL DEFAULT now());
`

// notify sends an identity alert through the shared alert pipeline.
func (m *Module) notify(ctx context.Context, userID, level, title, message string) {
	if m.Notify == nil {
		return
	}
	key := fmt.Sprintf("identity:%s:%d", userID, time.Now().UnixNano())
	_ = m.Notify(ctx, key, level, title, message, map[string]string{"userId": userID})
}

// notifyUser names the person in an identity alert.
func (m *Module) notifyUser(ctx context.Context, userID, level, title, message string) {
	var name string
	_ = m.DB.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, userID).Scan(&name)
	m.notify(ctx, userID, level, strings.ReplaceAll(title, "{user}", name), message)
}

// history keeps a policy's before and after. Policies hold no secrets;
// provider secrets are stored elsewhere and never reach this table.
func (m *Module) history(r *http.Request, kind, target string, before, after any) {
	b, _ := json.Marshal(before)
	a, _ := json.Marshal(after)
	if string(a) == string(b) {
		return
	}
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO auth_policy_history(kind,target,before,after,actor) VALUES($1,$2,$3,$4,$5)`, kind, target, b, a, platform.CurrentUser(r).Username)
}

// PolicyChange is one recorded policy edit.
type PolicyChange struct {
	ID        int64           `json:"id"`
	Kind      string          `json:"kind"`
	Target    string          `json:"target"`
	Before    json.RawMessage `json:"before"`
	After     json.RawMessage `json:"after"`
	Actor     string          `json:"actor"`
	CreatedAt time.Time       `json:"createdAt"`
}

func (m *Module) policyHistory(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,kind,target,before,after,actor,created_at FROM auth_policy_history WHERE $1='' OR kind=$1 ORDER BY id DESC LIMIT 200`, r.URL.Query().Get("kind"))
	if err != nil {
		platform.Error(w, 500, "Could not load policy history")
		return
	}
	defer rows.Close()
	out := []PolicyChange{}
	for rows.Next() {
		var c PolicyChange
		if rows.Scan(&c.ID, &c.Kind, &c.Target, &c.Before, &c.After, &c.Actor, &c.CreatedAt) == nil {
			out = append(out, c)
		}
	}
	platform.JSON(w, 200, out)
}

// recordDevice remembers where an account signs in from, and alerts on a
// browser and address the account has not used in 90 days, or when a
// sign-in follows several failures.
func (m *Module) recordDevice(ctx context.Context, userID, userAgent, address string) {
	fingerprint := browserFamily(userAgent)
	var known, any bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_devices WHERE user_id::text=$1 AND fingerprint=$2 AND address=$3 AND last_seen>now()-interval '90 days'),
 EXISTS(SELECT 1 FROM auth_devices WHERE user_id::text=$1)`, userID, fingerprint, address).Scan(&known, &any)
	_, _ = m.DB.Exec(ctx, `INSERT INTO auth_devices(user_id,fingerprint,address) VALUES($1,$2,$3) ON CONFLICT(user_id,fingerprint,address) DO UPDATE SET last_seen=now()`, userID, fingerprint, address)
	var failures int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit a JOIN users u ON u.id::text=$1 WHERE a.action='auth.login' AND a.outcome='failed' AND a.resource IN ('local',u.id::text) AND a.created_at>now()-interval '15 minutes'`, userID).Scan(&failures)
	switch {
	case any && !known:
		m.notifyUser(ctx, userID, "warning", "New sign-in for {user}", fmt.Sprintf("A sign-in from %s at %s, which this account has not used recently. If it was not you, sign out that session and change your credentials.", fingerprint, address))
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('security','auth.suspicious',$1,$2)`, userID, "new browser and address: "+fingerprint+" "+address)
	case failures >= 5:
		m.notifyUser(ctx, userID, "warning", "Sign-in after failed attempts for {user}", fmt.Sprintf("%d failed password attempts preceded this sign-in from %s.", failures, address))
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('security','auth.suspicious',$1,$2)`, userID, fmt.Sprintf("sign-in after %d failures", failures))
	}
}

// browserFamily reduces a user agent to browser and platform.
func browserFamily(agent string) string {
	name := "Browser"
	for _, b := range []struct{ token, name string }{{"Edg/", "Edge"}, {"Firefox/", "Firefox"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(agent, b.token) {
			name = b.name
			break
		}
	}
	for _, os := range []struct{ token, name string }{{"Windows", "Windows"}, {"Mac OS X", "macOS"}, {"Android", "Android"}, {"iPhone", "iOS"}, {"iPad", "iOS"}, {"Linux", "Linux"}} {
		if strings.Contains(agent, os.token) {
			return name + " on " + os.name
		}
	}
	if agent == "" {
		return "Unknown client"
	}
	return name
}

// SecuritySummary lists what deserves attention in identity security.
type SecuritySummary struct {
	Administrators     int         `json:"administrators"`
	AdminsWithoutMFA   []string    `json:"adminsWithoutMfa"`
	AdminsFromMappings []string    `json:"adminsFromMappings"`
	ActiveWithoutMFA   int         `json:"activeWithoutMfa"`
	MFARequiredMissing []string    `json:"mfaRequiredMissing"`
	DormantAdmins      []string    `json:"dormantAdmins"`
	StaleProviders     []string    `json:"staleProviders"`
	UnusedAPIKeys      []string    `json:"unusedApiKeys"`
	EmergencyAccounts  []Emergency `json:"emergencyAccounts"`
	LocalAdmins        int         `json:"localAdmins"`
	ActiveElevations   int         `json:"activeElevations"`
	PendingElevations  int         `json:"pendingElevations"`
	SuspiciousSignIns  int         `json:"suspiciousSignIns"`
	Findings           []string    `json:"findings"`
}

// Emergency is an emergency account and when it last proved its factor.
type Emergency struct {
	Username   string     `json:"username"`
	VerifiedAt *time.Time `json:"verifiedAt"`
	HasFactor  bool       `json:"hasFactor"`
	Active     bool       `json:"active"`
}

func (m *Module) securitySummary(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	s := SecuritySummary{AdminsWithoutMFA: []string{}, AdminsFromMappings: []string{}, MFARequiredMissing: []string{}, DormantAdmins: []string{}, StaleProviders: []string{}, UnusedAPIKeys: []string{}, EmergencyAccounts: []Emergency{}, Findings: []string{}}
	policy := m.securityPolicy(ctx)
	rows, err := m.DB.Query(ctx, `SELECT u.username,u.role,u.role_source,u.password_hash<>'',COALESCE(u.last_seen_at,u.created_at),
 EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id),EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id),u.emergency,u.emergency_verified_at
 FROM users u WHERE u.status='active' ORDER BY u.username`)
	if err != nil {
		platform.Error(w, 500, "Could not load accounts")
		return
	}
	for rows.Next() {
		var name, role, source string
		var local, totp, passkey, emergency bool
		var seen time.Time
		var verified *time.Time
		if rows.Scan(&name, &role, &source, &local, &seen, &totp, &passkey, &emergency, &verified) != nil {
			continue
		}
		mfa := totp || passkey
		if !mfa {
			s.ActiveWithoutMFA++
		}
		need := policy.required(role)
		if (need == "mfa" && !mfa) || (need == "phishing-resistant" && !passkey) {
			s.MFARequiredMissing = append(s.MFARequiredMissing, name)
		}
		if role == "admin" {
			s.Administrators++
			if !mfa {
				s.AdminsWithoutMFA = append(s.AdminsWithoutMFA, name)
			}
			if strings.HasPrefix(source, "provider:") {
				s.AdminsFromMappings = append(s.AdminsFromMappings, name)
			}
			if time.Since(seen) > 90*24*time.Hour {
				s.DormantAdmins = append(s.DormantAdmins, name)
			}
			if local {
				s.LocalAdmins++
			}
		}
		if emergency {
			s.EmergencyAccounts = append(s.EmergencyAccounts, Emergency{Username: name, VerifiedAt: verified, HasFactor: mfa, Active: true})
		}
	}
	rows.Close()
	if rows, err := m.DB.Query(ctx, `SELECT name,kind,enabled,sync_error,last_sync,health FROM auth_providers ORDER BY name`); err == nil {
		for rows.Next() {
			var name, kind, syncErr string
			var enabled bool
			var last *time.Time
			var raw []byte
			if rows.Scan(&name, &kind, &enabled, &syncErr, &last, &raw) != nil || !enabled {
				continue
			}
			var h ProviderHealth
			_ = json.Unmarshal(raw, &h)
			switch {
			case syncErr != "":
				s.StaleProviders = append(s.StaleProviders, name+": "+syncErr)
			case h.LastFailure != nil && (h.LastSuccess == nil || h.LastFailure.After(*h.LastSuccess)):
				s.StaleProviders = append(s.StaleProviders, name+": latest sign-in failed")
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT u.username||' · '||k.name FROM auth_api_keys k JOIN users u ON u.id=k.user_id WHERE k.expires_at>now() AND ((k.last_used IS NULL AND k.created_at<now()-interval '7 days') OR k.last_used<now()-interval '30 days') ORDER BY 1`); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil {
				s.UnusedAPIKeys = append(s.UnusedAPIKeys, k)
			}
		}
		rows.Close()
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state='active' AND expires_at>now()),count(*) FILTER (WHERE state IN ('pending','approved')) FROM auth_elevations`).Scan(&s.ActiveElevations, &s.PendingElevations)
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM audit WHERE action='auth.suspicious' AND created_at>now()-interval '7 days'`).Scan(&s.SuspiciousSignIns)
	add := func(ok bool, line string) {
		if ok {
			s.Findings = append(s.Findings, line)
		}
	}
	add(len(s.AdminsWithoutMFA) > 0, count(len(s.AdminsWithoutMFA), "administrator has", "administrators have")+" no second factor")
	add(s.Administrators > 5, fmt.Sprintf("%d administrators: consider operator roles with temporary elevation", s.Administrators))
	add(len(s.MFARequiredMissing) > 0, count(len(s.MFARequiredMissing), "person cannot", "people cannot")+" meet the factor policy for their role yet")
	add(len(s.DormantAdmins) > 0, count(len(s.DormantAdmins), "administrator has", "administrators have")+" not been seen for 90 days")
	add(len(s.StaleProviders) > 0, count(len(s.StaleProviders), "provider is", "providers are")+" failing or out of sync")
	add(len(s.UnusedAPIKeys) > 0, count(len(s.UnusedAPIKeys), "API key is", "API keys are")+" unused")
	add(s.LocalAdmins == 0, "No administrator can sign in without an identity provider: mark an emergency account")
	add(len(s.EmergencyAccounts) == 0, "No emergency account is set up for identity provider outages")
	for _, e := range s.EmergencyAccounts {
		add(e.VerifiedAt == nil || time.Since(*e.VerifiedAt) > 90*24*time.Hour, "Emergency account "+e.Username+" has not been tested in 90 days")
	}
	add(s.SuspiciousSignIns > 0, count(s.SuspiciousSignIns, "suspicious sign-in", "suspicious sign-ins")+" in the last 7 days")
	m.refreshProxies(ctx, false)
	if warning := platform.ProxyWarning(r); warning != "" {
		add(true, warning)
	}
	var locked int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM auth_failures WHERE locked_until>now()`).Scan(&locked)
	add(locked > 0, count(locked, "sign-in factor is", "sign-in factors are")+" locked after repeated failures")
	platform.JSON(w, 200, s)
}

// setEmergency marks an account for emergency access. It must sign in
// without a provider (a local password) and have a second factor, so an
// emergency login is never weaker than a normal one.
func (m *Module) setEmergency(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	var in struct {
		Emergency bool `json:"emergency"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	var role, status, name string
	var local, mfa bool
	if err := m.DB.QueryRow(r.Context(), `SELECT username,role,status,password_hash<>'',EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys p WHERE p.user_id=u.id) FROM users u WHERE id::text=$1`, id).Scan(&name, &role, &status, &local, &mfa); err != nil {
		platform.Error(w, 404, "User not found")
		return
	}
	if in.Emergency && (role != "admin" || status != "active" || !local || !mfa) {
		platform.Error(w, 409, "An emergency account is an active administrator with a local password and a second factor")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not update the account")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `UPDATE users SET emergency=$2 WHERE id::text=$1`, id, in.Emergency); err != nil {
		platform.Error(w, 500, "Could not update the account")
		return
	}
	// Unmarking must not leave administrators whom a provider policy
	// requires to use that provider without a way in.
	if !in.Emergency {
		rows, err := tx.Query(r.Context(), `SELECT id::text,policy FROM auth_providers WHERE enabled`)
		if err != nil {
			platform.Error(w, 500, "Could not update the account")
			return
		}
		policies := map[string]ProviderPolicy{}
		for rows.Next() {
			var pid string
			var raw []byte
			var pol ProviderPolicy
			if rows.Scan(&pid, &raw) == nil && json.Unmarshal(raw, &pol) == nil {
				policies[pid] = pol
			}
		}
		rows.Close()
		for pid, pol := range policies {
			if err = m.checkPolicy(r.Context(), tx, pid, ProviderPolicy{EnforceRoles: pol.EnforceRoles}, true); err != nil {
				platform.Error(w, 409, "Administrators must sign in with a provider and no other administrator can: keep this emergency account")
				return
			}
		}
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not update the account")
		return
	}
	platform.Audit(m.DB, r, "auth.emergency.set", id, fmt.Sprint(in.Emergency))
	m.notifyUser(r.Context(), id, "warning", "Emergency access changed for {user}", fmt.Sprintf("%s %s emergency access.", platform.CurrentUser(r).Username, map[bool]string{true: "granted", false: "removed"}[in.Emergency]))
	platform.JSON(w, 200, map[string]bool{"emergency": in.Emergency})
}

// ElevationInput requests temporary elevation.
type ElevationInput struct {
	Role          string `json:"role"`
	Minutes       int    `json:"minutes"`
	Justification string `json:"justification"`
}

// Elevation is a privileged-access request and what happened to it.
type Elevation struct {
	ID                string     `json:"id"`
	UserID            string     `json:"userId"`
	Username          string     `json:"username"`
	Role              string     `json:"role"`
	BaseRole          string     `json:"baseRole"`
	Justification     string     `json:"justification"`
	Minutes           int        `json:"minutes"`
	State             string     `json:"state"`
	RequiredApprovals int        `json:"requiredApprovals"`
	Approvals         []Approval `json:"approvals"`
	RequestedAt       time.Time  `json:"requestedAt"`
	ActivatedAt       *time.Time `json:"activatedAt"`
	ExpiresAt         *time.Time `json:"expiresAt"`
	EndedAt           *time.Time `json:"endedAt"`
	EndedBy           string     `json:"endedBy"`
	Note              string     `json:"note"`
	// Usage is the audited actions taken while it was active.
	Usage []HistoryEntry `json:"usage,omitempty"`
}

// Approval is one approver's decision.
type Approval struct {
	By string `json:"by"`
	// ByID is the approver's account: approvals count once per account,
	// whatever it is called (a renamed account cannot approve twice).
	ByID string    `json:"byId,omitempty"`
	At   time.Time `json:"at"`
	Note string    `json:"note"`
}

func (m *Module) requestElevation(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Request elevation from a browser session")
		return
	}
	var in ElevationInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	policy := m.securityPolicy(r.Context())
	in.Justification = strings.TrimSpace(in.Justification)
	var base string
	_ = m.DB.QueryRow(r.Context(), `SELECT role FROM users WHERE id=$1`, u.ID).Scan(&base)
	switch {
	case in.Role != "operator" && in.Role != "admin":
		platform.Error(w, 400, "Request operator or admin")
		return
	case roleRank(in.Role) <= roleRank(base):
		platform.Error(w, 400, "You already have that role")
		return
	case in.Minutes < 5 || in.Minutes > policy.MaxElevationMinutes:
		platform.Error(w, 400, fmt.Sprintf("Request 5–%d minutes", policy.MaxElevationMinutes))
		return
	case len(in.Justification) < 10 || len(in.Justification) > 1000:
		platform.Error(w, 400, "Explain why (10–1000 characters); approvers and the audit log see it")
		return
	}
	var open bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_elevations WHERE user_id=$1 AND state IN ('pending','approved','active'))`, u.ID).Scan(&open)
	if open {
		platform.Error(w, 409, "You already have an open elevation request")
		return
	}
	required := 1
	if in.Role == "admin" && policy.TwoPersonAdmin {
		required = 2
	}
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO auth_elevations(id,user_id,role,justification,minutes,required_approvals) VALUES($1,$2,$3,$4,$5,$6)`, id, u.ID, in.Role, in.Justification, in.Minutes, required); err != nil {
		platform.Error(w, 500, "Could not request elevation")
		return
	}
	platform.Audit(m.DB, r, "auth.elevation.request", id, fmt.Sprintf("%s for %d minutes: %s", in.Role, in.Minutes, in.Justification))
	m.notify(r.Context(), u.ID, "warning", u.Username+" requests temporary "+in.Role, fmt.Sprintf("For %d minutes: %s. Approve or deny it in Identity & access.", in.Minutes, in.Justification))
	platform.JSON(w, 201, map[string]any{"id": id, "requiredApprovals": required})
}

const elevationColumns = `e.id,e.user_id,u.username,e.role,u.role,e.justification,e.minutes,e.state,e.required_approvals,e.approvals,e.requested_at,e.activated_at,e.expires_at,e.ended_at,e.ended_by,e.note`

func scanElevation(row interface{ Scan(...any) error }) (Elevation, error) {
	var e Elevation
	err := row.Scan(&e.ID, &e.UserID, &e.Username, &e.Role, &e.BaseRole, &e.Justification, &e.Minutes, &e.State, &e.RequiredApprovals, &e.Approvals, &e.RequestedAt, &e.ActivatedAt, &e.ExpiresAt, &e.EndedAt, &e.EndedBy, &e.Note)
	if e.Approvals == nil {
		e.Approvals = []Approval{}
	}
	if e.State == "active" && e.ExpiresAt != nil && e.ExpiresAt.Before(time.Now()) {
		e.State = "expired"
	}
	return e, err
}

func (m *Module) elevations(ctx context.Context, where string, args ...any) ([]Elevation, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+elevationColumns+` FROM auth_elevations e JOIN users u ON u.id=e.user_id WHERE `+where+` ORDER BY e.requested_at DESC LIMIT 200`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Elevation{}
	for rows.Next() {
		e, err := scanElevation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (m *Module) myElevations(w http.ResponseWriter, r *http.Request) {
	list, err := m.elevations(r.Context(), `e.user_id::text=$1`, platform.CurrentUser(r).ID)
	if err != nil {
		platform.Error(w, 500, "Could not load elevations")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) listElevations(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.elevations(r.Context(), `true`)
	if err != nil {
		platform.Error(w, 500, "Could not load elevations")
		return
	}
	for i := range list {
		if list[i].ActivatedAt != nil {
			end := time.Now()
			if list[i].EndedAt != nil {
				end = *list[i].EndedAt
			} else if list[i].ExpiresAt != nil && list[i].ExpiresAt.Before(end) {
				end = *list[i].ExpiresAt
			}
			list[i].Usage = []HistoryEntry{}
			if rows, err := m.DB.Query(r.Context(), `SELECT created_at,actor,action,resource,outcome FROM audit WHERE actor=$1 AND created_at BETWEEN $2 AND $3 ORDER BY id LIMIT 100`, list[i].Username, *list[i].ActivatedAt, end); err == nil {
				for rows.Next() {
					var h HistoryEntry
					if rows.Scan(&h.At, &h.Actor, &h.Action, &h.Resource, &h.Outcome) == nil {
						list[i].Usage = append(list[i].Usage, h)
					}
				}
				rows.Close()
			}
		}
	}
	platform.JSON(w, 200, list)
}

// decideElevation approves or denies. Requesters never approve their own
// request, and each approver counts once.
func (m *Module) decideElevation(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardElevation(w, r) {
		return
	}
	var in struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	me := platform.CurrentUser(r)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not decide")
		return
	}
	defer tx.Rollback(r.Context())
	e, err := scanElevation(tx.QueryRow(r.Context(), `SELECT `+elevationColumns+` FROM auth_elevations e JOIN users u ON u.id=e.user_id WHERE e.id::text=$1 FOR UPDATE OF e`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Request not found")
		return
	}
	switch {
	case e.State != "pending":
		platform.Error(w, 409, "This request is "+e.State)
		return
	case e.UserID == me.ID:
		platform.Error(w, 403, "Someone else approves your elevation")
		return
	}
	for _, a := range e.Approvals {
		// Approvals recorded before IDs were kept match by name.
		if a.ByID == me.ID || (a.ByID == "" && a.By == me.Username) {
			platform.Error(w, 409, "You already approved this request; it needs another approver")
			return
		}
	}
	state := "pending"
	if !in.Approve {
		state = "denied"
	} else {
		e.Approvals = append(e.Approvals, Approval{By: me.Username, ByID: me.ID, At: time.Now(), Note: strings.TrimSpace(in.Note)})
		if len(e.Approvals) >= e.RequiredApprovals {
			state = "approved"
		}
	}
	raw, _ := json.Marshal(e.Approvals)
	if _, err = tx.Exec(r.Context(), `UPDATE auth_elevations SET state=$2,approvals=$3,decided_at=CASE WHEN $2<>'pending' THEN now() END,note=CASE WHEN $2='denied' THEN $4 ELSE note END WHERE id::text=$1`, e.ID, state, raw, in.Note); err != nil || tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not decide")
		return
	}
	platform.Audit(m.DB, r, "auth.elevation."+map[bool]string{true: "approve", false: "deny"}[in.Approve], e.ID, state)
	if state != "pending" {
		m.notifyUser(r.Context(), e.UserID, "info", "Elevation "+state+" for {user}", fmt.Sprintf("Temporary %s was %s by %s.", e.Role, state, me.Username))
	}
	platform.JSON(w, 200, map[string]any{"state": state, "approvals": len(e.Approvals), "required": e.RequiredApprovals})
}

// activateElevation starts an approved elevation, after a step-up. Its
// clock starts now; sessions pick the role up at their next request.
func (m *Module) activateElevation(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	var role string
	var minutes int
	err := m.DB.QueryRow(r.Context(), `UPDATE auth_elevations SET state='active',activated_at=now(),expires_at=now()+make_interval(mins=>minutes) WHERE id::text=$1 AND user_id=$2 AND state='approved' AND decided_at>now()-interval '24 hours' RETURNING role,minutes`, r.PathValue("id"), u.ID).Scan(&role, &minutes)
	if err != nil {
		platform.Error(w, 409, "Only your own approved request can be activated, within a day of approval")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id=$1`, u.ID)
	platform.Audit(m.DB, r, "auth.elevation.activate", r.PathValue("id"), fmt.Sprintf("%s for %d minutes", role, minutes))
	m.notify(r.Context(), u.ID, "warning", u.Username+" is temporarily "+role, fmt.Sprintf("For %d minutes. Actions are attributed to them and listed with the elevation.", minutes))
	platform.JSON(w, 200, map[string]any{"role": role, "minutes": minutes})
}

// endElevation ends an elevation early: the requester cancels or ends
// their own, an administrator revokes anyone's.
func (m *Module) endElevation(w http.ResponseWriter, r *http.Request) {
	me := platform.CurrentUser(r)
	state := "cancelled"
	if me.Role == "admin" {
		state = "revoked"
	}
	var user, prior string
	err := m.DB.QueryRow(r.Context(), `UPDATE auth_elevations e SET state=CASE WHEN e.user_id::text=$2 THEN 'cancelled' ELSE $3 END,ended_at=now(),ended_by=$4
 FROM (SELECT state FROM auth_elevations WHERE id::text=$1) old WHERE e.id::text=$1 AND e.state IN ('pending','approved','active') AND (e.user_id::text=$2 OR $5) RETURNING e.user_id::text,old.state`,
		r.PathValue("id"), me.ID, state, me.Username, me.Role == "admin").Scan(&user, &prior)
	if err != nil {
		platform.Error(w, 404, "No open elevation of yours with that ID")
		return
	}
	if prior == "active" {
		m.endElevated(r.Context(), user)
	}
	platform.Audit(m.DB, r, "auth.elevation.end", r.PathValue("id"), "ended by "+me.Username)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// endElevated applies the end of an elevation: sessions get a new token
// at their next request, with the base role, and terminals opened with
// the elevated role close. Queued and running jobs keep the authority
// they were started with.
func (m *Module) endElevated(ctx context.Context, userID string) {
	var name string
	_ = m.DB.QueryRow(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id::text=$1 RETURNING username`, userID).Scan(&name)
	if m.Terminals != nil && name != "" {
		m.Terminals(name, true)
	}
}

// expireElevations closes elevations whose time is up.
func (m *Module) expireElevations(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE auth_elevations SET state='expired',ended_at=expires_at WHERE state='active' AND expires_at<=now() RETURNING user_id::text,id::text`)
	if err != nil {
		return
	}
	type ended struct{ user, id string }
	list := []ended{}
	for rows.Next() {
		var e ended
		if rows.Scan(&e.user, &e.id) == nil {
			list = append(list, e)
		}
	}
	rows.Close()
	for _, e := range list {
		m.endElevated(ctx, e.user)
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('elevation','auth.elevation.expire',$1,'expired')`, e.id)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE auth_elevations SET state='expired',ended_at=now() WHERE state IN ('pending','approved') AND requested_at<now()-interval '7 days'`)
}

// count writes a number with the singular or plural words after it.
func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
