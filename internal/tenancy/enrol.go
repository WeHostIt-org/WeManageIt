package tenancy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Servers a tenant connects itself (docs/TENANTS.md, "Connect a Server").
// Where the platform allows it (TenantLimits.OwnServers), a tenant's Owners
// and Admins make a one-use install command; the server it enrols is
// dedicated to the tenant in the same transaction, and its identity names
// the tenant for good, so no offer can hand it to another.

// ServerEnrolment is what the agents module does for it.
type ServerEnrolment interface {
	Command(ctx context.Context, actor platform.User, t tenant.ID, name string, hours int) (EnrolCommand, error)
	Pending(ctx context.Context, t tenant.ID) ([]PendingServer, error)
	Cancel(ctx context.Context, t tenant.ID, id string) error
	Revoke(ctx context.Context, server string) error
}

// EnrolCommand is a one-use install command, shown once.
type EnrolCommand struct {
	ID        string    `json:"id"`
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// PendingServer is an install command no server used yet.
type PendingServer struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Enrolment is whether the tenant may connect servers, and its unused
// commands.
type Enrolment struct {
	Allowed bool            `json:"allowed"`
	Pending []PendingServer `json:"pending"`
}

// EnrolmentInput asks for an install command.
type EnrolmentInput struct {
	Name string `json:"name"`
	// Hours the command can be used, 1 to 168; 24 when 0.
	Hours int `json:"hours"`
}

// RemoveServerInput confirms with the server's name.
type RemoveServerInput struct {
	Confirm string `json:"confirm"`
}

func (m *Module) ownServers(ctx context.Context, t tenant.ID) (bool, error) {
	l, err := reach(ctx, m.DB, t)
	return l.OwnServers && m.Enrolment != nil, err
}

// OwnEnrolment answers whether the tenant may connect servers.
func (m *Module) OwnEnrolment(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	out := Enrolment{Pending: []PendingServer{}}
	var err error
	if out.Allowed, err = m.ownServers(r.Context(), a.Tenant); err == nil && out.Allowed {
		out.Pending, err = m.Enrolment.Pending(r.Context(), a.Tenant)
	}
	if err != nil {
		platform.Error(w, 500, "Could not load your install commands")
		return
	}
	platform.JSON(w, 200, out)
}

// CreateEnrolment makes an install command for one server.
func (m *Module) CreateEnrolment(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in EnrolmentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 || strings.ContainsFunc(in.Name, func(c rune) bool { return !unicode.IsPrint(c) }) {
		platform.Error(w, 400, "Use a server name of 1 to 60 characters")
		return
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Hours < 1 || in.Hours > 168 {
		platform.Error(w, 400, "The install command can stay valid for 1 to 168 hours")
		return
	}
	ctx := r.Context()
	allowed, err := m.ownServers(ctx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not make the install command")
		return
	}
	if !allowed {
		platform.Error(w, 403, "Your provider does not let your tenant connect servers of its own")
		return
	}
	// Refused now rather than on the server; checked again when it enrols.
	if hit, err := serverRoom(tenant.AsPlatform(ctx), m.DB, int64(a.Tenant)); err != nil || hit != "" {
		if err != nil {
			platform.Error(w, 500, "Could not make the install command")
			return
		}
		platform.Error(w, 409, hit)
		return
	}
	out, err := m.Enrolment.Command(ctx, platform.CurrentUser(r), a.Tenant, in.Name, in.Hours)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	m.audit(r, a.Tenant, "tenancy.server.command", in.Name, nil, map[string]any{"hours": in.Hours})
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, out)
}

// DeleteEnrolment makes an unused install command useless.
func (m *Module) DeleteEnrolment(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	err := pgx.ErrNoRows
	if m.Enrolment != nil && uuidPattern.MatchString(id) {
		err = m.Enrolment.Cancel(r.Context(), a.Tenant, id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Install command not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not cancel the install command")
		return
	}
	m.audit(r, a.Tenant, "tenancy.server.command.cancel", id, nil, nil)
	w.WriteHeader(204)
}

// RemoveServer ends the identity of a server the tenant connected itself.
// What runs on it goes on; it is the tenant's machine.
func (m *Module) RemoveServer(w http.ResponseWriter, r *http.Request) {
	a, ok := managing(w, r)
	if !ok || !m.stepUp(w, r, true) {
		return
	}
	var in RemoveServerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, id := tenant.AsPlatform(r.Context()), r.PathValue("id")
	var name string
	if m.Enrolment == nil || !uuidPattern.MatchString(id) || m.DB.QueryRow(ctx, `SELECT e.name FROM agents a JOIN environments e ON e.id=a.id JOIN tenant_nodes n ON n.environment_id=a.id AND n.tenant_id=$2
 WHERE a.id::text=$1 AND a.for_tenant=$2`, id, int64(a.Tenant)).Scan(&name) != nil {
		platform.Error(w, 404, "Server not found")
		return
	}
	if in.Confirm != name {
		platform.Error(w, 400, "Type the server's name to confirm")
		return
	}
	err := m.Enrolment.Revoke(ctx, id)
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE tenant_nodes SET mode='platform',tenant_id=NULL,changed_by=$2,changed_at=now(),version=version+1 WHERE environment_id::text=$1`, id, platform.CurrentUser(r).Username)
	}
	m.audit(r, a.Tenant, "tenancy.server.remove", id, err, map[string]any{"server": name})
	if err != nil {
		platform.Error(w, 500, "Could not remove the server")
		return
	}
	w.WriteHeader(204)
}

// BindServer dedicates a server that just enrolled with a tenant's key to
// it, in the enrolment's transaction. refused is for the person installing.
func (m *Module) BindServer(ctx context.Context, tx pgx.Tx, id, name string, t tenant.ID) (refused string, err error) {
	ctx = tenant.AsPlatform(ctx)
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM tenants WHERE id=$1 AND id<>1 FOR SHARE`, int64(t)).Scan(&status); err != nil {
		return "", err
	}
	if status != "active" {
		return "This key's tenant is suspended or archived", nil
	}
	if hit, err := serverRoom(ctx, tx, int64(t)); err != nil || hit != "" {
		return hit, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_nodes(environment_id,mode,tenant_id,changed_by) VALUES($1::uuid,'dedicated',$2,'enrolment')`, id, int64(t)); err != nil {
		return "", err
	}
	return "", both(ctx, tx, t, platform.AuditEntry{Actor: "enrolment", Action: "tenancy.server.enrol", Resource: id, Outcome: "success", Category: "change", Details: map[string]any{"server": name}})
}

// serverRoom answers why one more server cannot be dedicated to t, or "".
// In a transaction, two dedications at once queue here, so both cannot take
// the last place; it is the lock the quota's trigger takes.
func serverRoom(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, t int64) (string, error) {
	kind, _ := KindOf("servers")
	var used int64
	var locked bool
	if err := q.QueryRow(ctx, `SELECT true FROM (SELECT pg_advisory_xact_lock(hashtextextended(current_schema()||':wmi.quota:servers:'||$1::bigint::text,0))) l`, t).Scan(&locked); err != nil {
		return "", err
	}
	most, err := hardLimit(ctx, q, tenant.ID(t), "servers")
	if err != nil || most == nil {
		return "", err
	}
	if err := q.QueryRow(ctx, `SELECT `+kind.usedSQL("$1::bigint"), t).Scan(&used); err != nil {
		return "", err
	}
	if used < *most {
		return "", nil
	}
	return platform.QuotaMessage(platform.QuotaHit{Kind: "servers", Limit: *most, Message: "This tenant has reached its limit of " + amount(kind, *most) + " servers."}), nil
}
