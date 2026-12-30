package incidents

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/probe"
)

// PagingProvider is the email or SMS account that sends a team's, a
// workspace's or the instance's pages (decision 3). Its destination is
// write-only.
type PagingProvider struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Scope      string            `json:"scope"`
	ScopeID    string            `json:"scopeId,omitempty"`
	ScopeName  string            `json:"scopeName,omitempty"`
	Channel    string            `json:"channel"`
	Kind       string            `json:"kind"`
	Enabled    bool              `json:"enabled"`
	Fields     map[string]string `json:"fields,omitempty"`
	Configured []string          `json:"configured"`
	LastSentAt *time.Time        `json:"lastSentAt"`
	LastError  string            `json:"lastError"`
	Version    int               `json:"version"`

	destination alerts.Destination
	// adminSaved: an administrator saved it, so its SMTP server may be at
	// a private address.
	adminSaved bool
}

func (m *Module) registerProviders(private *http.ServeMux) {
	private.HandleFunc("GET /api/incident-providers", m.listProviders)
	private.HandleFunc("GET /api/incident-providers/kinds", m.providerKinds)
	private.HandleFunc("POST /api/incident-providers", m.saveProvider)
	private.HandleFunc("PUT /api/incident-providers/{id}", m.saveProvider)
	private.HandleFunc("DELETE /api/incident-providers/{id}", m.deleteProvider)
	private.HandleFunc("POST /api/incident-providers/{id}/test", m.testProvider)
}

// providerKind says whether an alerts kind can send a channel: the SMTP
// email kind and registered email kinds with a "to" field for email, SMS
// kinds with a "to" field for SMS.
func providerKind(channel, kind string) bool {
	group := alerts.KindGroup(kind)
	switch channel {
	case "email":
		return kind == "email" || (group == "email" && kind != "email")
	case "sms":
		return group == "sms"
	}
	return false
}

// providerKinds lists what a provider can be, with its settings: SMTP, and
// the email and SMS services. The recipient is each page's, so the setting
// for it is left out.
func (m *Module) providerKinds(w http.ResponseWriter, r *http.Request) {
	out := []alerts.Kind{}
	for _, k := range alerts.Kinds() {
		if k.Name != "email" && (!slices.ContainsFunc(k.Fields, func(f alerts.KindField) bool { return f.Key == "to" }) || !providerKind(k.Group, k.Name)) {
			continue
		}
		k.Fields = slices.DeleteFunc(slices.Clone(k.Fields), func(f alerts.KindField) bool { return f.Key == "to" })
		out = append(out, k)
	}
	platform.JSON(w, 200, out)
}

const providerColumns = `p.id::text,p.name,p.scope,COALESCE(p.scope_id::text,''),COALESCE(g.name,w.name,''),p.channel,p.kind,p.enabled,p.destination,p.last_sent_at,p.last_error,p.version,p.admin_saved`

const providerFrom = ` FROM incident_paging_providers p LEFT JOIN iam_groups g ON p.scope='team' AND g.id=p.scope_id LEFT JOIN workspaces w ON p.scope='workspace' AND w.id=p.scope_id`

func (m *Module) scanProvider(ctx context.Context, row interface{ Scan(...any) error }) (PagingProvider, error) {
	var p PagingProvider
	var sealed string
	err := row.Scan(&p.ID, &p.Name, &p.Scope, &p.ScopeID, &p.ScopeName, &p.Channel, &p.Kind, &p.Enabled, &sealed, &p.LastSentAt, &p.LastError, &p.Version, &p.adminSaved)
	if err != nil {
		return p, err
	}
	plain, err := m.keys().Open(ctx, int64(tenant.Of(ctx)), "incidents.provider", p.ID, sealed)
	if err != nil {
		return p, err
	}
	err = json.Unmarshal([]byte(plain), &p.destination)
	p.Configured = configured(p.destination)
	return p, err
}

// configured lists which settings are stored, never their values.
func configured(d alerts.Destination) []string {
	out := []string{}
	if d.Host != "" {
		out = append(out, "host")
	}
	if d.Password != "" {
		out = append(out, "password")
	}
	for k, v := range d.Fields {
		if v != "" {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// mayManageProvider: instance providers are for administrators and
// Incident management; team providers also for the team's managers;
// workspace providers also for that workspace's admins.
func (m *Module) mayManageProvider(ctx context.Context, v viewer, scope, scopeID string) bool {
	if v.admin() || v.manager {
		return true
	}
	switch scope {
	case "team":
		return v.manages[scopeID]
	case "workspace":
		var role string
		_ = m.DB.QueryRow(ctx, `SELECT role FROM workspace_members WHERE workspace_id::text=$1 AND user_id::text=$2`, scopeID, v.user.ID).Scan(&role)
		return role == "admin"
	}
	return false
}

func (m *Module) listProviders(w http.ResponseWriter, r *http.Request) {
	v := m.viewerOf(r)
	rows, err := m.DB.Query(r.Context(), `SELECT `+providerColumns+providerFrom+` ORDER BY p.scope,lower(p.name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load paging providers")
		return
	}
	defer rows.Close()
	out := []PagingProvider{}
	for rows.Next() {
		p, err := m.scanProvider(r.Context(), rows)
		if err == nil && m.mayManageProvider(r.Context(), v, p.Scope, p.ScopeID) {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

// PagingProviderInput adds or changes a provider; empty secret fields keep
// the stored ones.
type PagingProviderInput struct {
	Name        string             `json:"name"`
	Scope       string             `json:"scope"`
	ScopeID     string             `json:"scopeId"`
	Channel     string             `json:"channel"`
	Kind        string             `json:"kind"`
	Enabled     *bool              `json:"enabled"`
	Destination alerts.Destination `json:"destination"`
	Version     int                `json:"version"`
}

func (m *Module) saveProvider(w http.ResponseWriter, r *http.Request) {
	var in PagingProviderInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	v := m.viewerOf(r)
	id := r.PathValue("id")
	var before *PagingProvider
	if id != "" {
		old, err := m.scanProvider(ctx, m.DB.QueryRow(ctx, `SELECT `+providerColumns+providerFrom+` WHERE p.id::text=$1`, id))
		if err != nil {
			platform.Error(w, 404, "Paging provider not found")
			return
		}
		if old.Version != in.Version {
			platform.Error(w, 409, "The provider changed since you loaded it")
			return
		}
		in.Scope, in.ScopeID = old.Scope, old.ScopeID
		if in.Kind == "" {
			in.Kind = old.Kind
		}
		if in.Channel == "" {
			in.Channel = old.Channel
		}
		keep(&in.Destination, old.destination)
		before = &old
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "A provider needs a name of up to 80 characters")
		return
	}
	if !slices.Contains([]string{"instance", "team", "workspace"}, in.Scope) || (in.Scope == "instance") != (in.ScopeID == "") {
		platform.Error(w, 400, "scope is instance, or team or workspace with scopeId")
		return
	}
	if inTenant(ctx) && in.Scope != "instance" {
		platform.Error(w, 400, "A tenant's paging providers are for the whole tenant: scope is instance")
		return
	}
	if !m.mayManageProvider(ctx, v, in.Scope, in.ScopeID) {
		platform.Error(w, 403, "You may not manage paging providers for that scope")
		return
	}
	if !providerKind(in.Channel, in.Kind) {
		platform.Error(w, 400, "channel must be email or sms, with a kind that sends it")
		return
	}
	// The recipient is each page's; a placeholder satisfies the kind's
	// own validation.
	probeDest := in.Destination
	if in.Kind == "email" {
		probeDest.To = []string{"page@example.org"}
	} else {
		probeDest.Fields = map[string]string{}
		for k, val := range in.Destination.Fields {
			probeDest.Fields[k] = val
		}
		probeDest.Fields["to"] = map[string]string{"sms": "+15555550100", "email": "page@example.org"}[in.Channel]
	}
	if err := alerts.ValidateDestination(in.Kind, probeDest); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, val := range in.Destination.Fields {
		if u, err := url.Parse(val); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && !v.admin() {
			if err := m.guardHost(ctx, u.Hostname()); err != nil {
				platform.Error(w, 400, err.Error())
				return
			}
		}
	}
	if in.Kind == "email" && !v.admin() {
		if err := m.guardHost(ctx, in.Destination.Host); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	in.Destination.To = nil
	if in.Destination.Fields != nil {
		delete(in.Destination.Fields, "to")
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if id == "" {
			id = newID()
		}
		raw, _ := json.Marshal(in.Destination)
		sealed, err := m.keys().Seal(ctx, int64(tenant.Of(ctx)), "incidents.provider", id, string(raw))
		if err != nil {
			return err
		}
		if before == nil {
			_, err = tx.Exec(ctx, `INSERT INTO incident_paging_providers(id,name,scope,scope_id,channel,kind,destination,enabled,created_by,admin_saved) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				id, in.Name, in.Scope, nullID(in.ScopeID), in.Channel, in.Kind, sealed, enabled, v.user.ID, v.admin())
		} else {
			_, err = tx.Exec(ctx, `UPDATE incident_paging_providers SET name=$2,channel=$3,kind=$4,destination=$5,enabled=$6,admin_saved=$7,version=version+1,updated_at=now() WHERE id::text=$1`,
				id, in.Name, in.Channel, in.Kind, sealed, enabled, v.admin())
		}
		if err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return httpError{409, "That scope already has an enabled provider for this channel"}
			}
			if errors.As(err, &pg) && pg.Code == "23503" {
				return httpError{400, "Unknown team or workspace"}
			}
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.provider.save", id, "success", nil, map[string]any{"name": in.Name, "scope": in.Scope, "scopeId": in.ScopeID, "channel": in.Channel, "kind": in.Kind})
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	p, _ := m.scanProvider(ctx, m.DB.QueryRow(ctx, `SELECT `+providerColumns+providerFrom+` WHERE p.id::text=$1`, id))
	status := 200
	if before == nil {
		status = 201
	}
	platform.JSON(w, status, p)
}

// keep fills empty secret settings from the stored destination.
func keep(d *alerts.Destination, old alerts.Destination) {
	if d.Host == "" {
		d.Host, d.Port, d.Security = old.Host, old.Port, old.Security
	}
	if d.Username == "" {
		d.Username = old.Username
	}
	if d.Password == "" {
		d.Password = old.Password
	}
	if d.From == "" {
		d.From = old.From
	}
	if d.Fields == nil {
		d.Fields = map[string]string{}
	}
	for k, v := range old.Fields {
		if d.Fields[k] == "" {
			d.Fields[k] = v
		}
	}
}

func (m *Module) deleteProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := m.scanProvider(ctx, m.DB.QueryRow(ctx, `SELECT `+providerColumns+providerFrom+` WHERE p.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Paging provider not found")
		return
	}
	if !m.mayManageProvider(ctx, m.viewerOf(r), p.Scope, p.ScopeID) {
		platform.Error(w, 403, "You may not manage this provider")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM incident_paging_providers WHERE id::text=$1`, p.ID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "incident.provider.delete", p.ID, "success", map[string]any{"name": p.Name, "scope": p.Scope}, nil)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) testProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := m.scanProvider(ctx, m.DB.QueryRow(ctx, `SELECT `+providerColumns+providerFrom+` WHERE p.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Paging provider not found")
		return
	}
	v := m.viewerOf(r)
	if !m.mayManageProvider(ctx, v, p.Scope, p.ScopeID) {
		platform.Error(w, 403, "You may not manage this provider")
		return
	}
	var recent int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM incident_contact_tests WHERE user_id::text=$1 AND at>now()-interval '1 hour'`, v.user.ID).Scan(&recent)
	if recent >= 5 {
		platform.Error(w, 429, "At most 5 tests an hour")
		return
	}
	var sealed string
	if err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT destination FROM contact_methods WHERE user_id::text=$1 AND kind=$2 AND verified_at IS NOT NULL ORDER BY created_at LIMIT 1`, v.user.ID, p.Channel).Scan(&sealed); err != nil {
		platform.Error(w, 409, "Add and verify your own "+p.Channel+" contact method first; the test goes there")
		return
	}
	f, err := m.openContact(v.user.ID, sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read your contact method")
		return
	}
	recipient := f["address"]
	if p.Channel == "sms" {
		recipient = f["number"]
	}
	if err := m.allowedProvider(ctx, p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	d := p.destination
	if p.Kind == "email" {
		d.To = []string{recipient}
	} else {
		if d.Fields == nil {
			d.Fields = map[string]string{}
		}
		d.Fields["to"] = recipient
	}
	n := alerts.Notification{Event: "test", Alert: alerts.Alert{Title: "WeManageIt paging provider test: " + p.Name, Level: "info", Message: "Pages for this scope go out through this provider.", StartedAt: m.now(), Details: map[string]string{}}}
	err = alerts.Send(m.providerContext(ctx, p), m.pageClient(ctx), alerts.Alerter{Name: p.Name, Kind: p.Kind, Destination: d}, n)
	m.providerResult(ctx, p.ID, err)
	_ = m.recordTest(ctx, owner{col: "user_id", id: v.user.ID}, "")
	out := TestResult{OK: err == nil, Message: "Sent"}
	if err != nil {
		out.Message = scrub(err.Error())
	}
	m.audit(r, "incident.provider.test", p.ID, map[bool]string{true: "success", false: "failed"}[out.OK])
	platform.JSON(w, 200, out)
}

// providerContext has a provider's SMTP connections checked when they are
// made: the host was checked when a non-administrator saved it, but a name
// can resolve elsewhere later (audit 2026-11 L-12). Metadata addresses are
// always refused; private ones unless an administrator saved the provider
// or listed the host in Incident settings.
func (m *Module) providerContext(ctx context.Context, p PagingProvider) context.Context {
	allow := p.adminSaved
	if !allow {
		if s, err := m.settings(ctx, m.DB); err == nil && slices.Contains(s.PrivateHosts, strings.ToLower(p.destination.Host)) {
			allow = true
		}
	}
	return alerts.WithSMTPDialer(ctx, probe.GuardedDialer(allow, 15*time.Second))
}

// allowedProvider holds a tenant's mail server to the hosts the platform
// allows it; other kinds are sent through pageClient, which checks each.
func (m *Module) allowedProvider(ctx context.Context, p PagingProvider) error {
	if p.destination.Host == "" {
		return nil
	}
	return m.allowed(ctx, p.destination.Host)
}

func (m *Module) providerResult(ctx context.Context, id string, err error) {
	if id == "" {
		return
	}
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE incident_paging_providers SET last_sent_at=now(),last_error='' WHERE id::text=$1`, id)
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE incident_paging_providers SET last_error=$2 WHERE id::text=$1`, id, scrub(err.Error()))
}

// providerFor picks the provider that sends a page about an incident by
// a channel: the team owning its escalation policy, the owner team of its
// first asset, its workspace, then the instance. Email without any
// provider falls back to the instance's mail settings (ID "").
func (m *Module) providerFor(ctx context.Context, incidentID, channel string) (PagingProvider, error) {
	scopes := [][2]string{}
	if incidentID != "" {
		var team, workspace string
		_ = m.DB.QueryRow(ctx, `SELECT COALESCE(p.team_id::text,''),COALESCE(i.workspace_id::text,'') FROM incidents i LEFT JOIN escalation_policies p ON p.id=i.escalation_policy_id WHERE i.id::text=$1`, incidentID).Scan(&team, &workspace)
		if team != "" {
			scopes = append(scopes, [2]string{"team", team})
		}
		if owner := m.assetOwner(ctx, incidentID); owner != "" {
			scopes = append(scopes, [2]string{"team", owner})
		}
		if workspace != "" {
			scopes = append(scopes, [2]string{"workspace", workspace})
		}
	}
	scopes = append(scopes, [2]string{"instance", ""})
	for _, s := range scopes {
		p, err := m.scanProvider(ctx, m.DB.QueryRow(ctx, `SELECT `+providerColumns+providerFrom+` WHERE p.enabled AND p.channel=$1 AND p.scope=$2 AND COALESCE(p.scope_id::text,'')=$3`, channel, s[0], s[1]))
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
	}
	if channel == "email" {
		return PagingProvider{Kind: "instance-mail"}, nil
	}
	return PagingProvider{}, errors.New("no SMS provider applies to this incident")
}

// assetOwner is the owner team of an incident's first asset.
func (m *Module) assetOwner(ctx context.Context, incidentID string) string {
	if m.Assets == nil || inTenant(ctx) {
		return ""
	}
	var keys []string
	rows, err := m.DB.Query(ctx, `SELECT kind,resource_id FROM incident_resources WHERE incident_id::text=$1`, incidentID)
	if err != nil {
		return ""
	}
	for rows.Next() {
		var r Resource
		if rows.Scan(&r.Kind, &r.ID) == nil {
			if k := assetKey(r); k != "" {
				keys = append(keys, k)
			}
		}
	}
	rows.Close()
	found, err := m.Assets(ctx, keys)
	if err != nil {
		return ""
	}
	for _, k := range keys {
		if a, ok := found[k]; ok && a.OwnerGroup != "" {
			return a.OwnerGroup
		}
	}
	return ""
}
