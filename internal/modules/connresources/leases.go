package connresources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Short-lived database accounts: a database resource whose Authentication
// is dynamic has no password. For each run Core borrows an account from an
// OpenBao or Vault database role, renews its lease while the run lasts and
// revokes it when the run ends, so the database drops the account.
//
// Which roles exist is not a workspace's to choose: an administrator lists
// them on the backend, whoever's run it is. The password only travels over
// verified TLS, from the backend and to the database.

const (
	leasePurpose = "connresources.lease"
	// leaseMargin is how much time a borrowed account must have left to be
	// handed out again.
	leaseMargin = 30 * time.Second
	// leaseStep is the longest one renewal asks for.
	leaseStep = time.Hour
)

var errVerified = errors.New("A short-lived account needs a database connection with verified TLS: verify-full for PostgreSQL, TLS for MySQL, encryption for SQL Server")

var roleRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}/[A-Za-z0-9_.-]{1,128}$`)

// Lease is a borrowed account as administrators see it: never the account
// itself.
type Lease struct {
	ID           string     `json:"id"`
	Backend      string     `json:"backend"`
	Role         string     `json:"role"`
	WorkspaceID  string     `json:"workspaceId"`
	ResourceID   string     `json:"resourceId"`
	ResourceName string     `json:"resourceName"`
	JobID        string     `json:"jobId"`
	State        string     `json:"state"`
	Renewals     int        `json:"renewals"`
	IssuedAt     time.Time  `json:"issuedAt"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	EndedAt      *time.Time `json:"endedAt"`
	Error        string     `json:"error"`
}

// account is what a lease's sealed column holds.
type account struct {
	Lease    string `json:"lease"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// verified says whether a database resource checks the server's
// certificate.
func verified(kind string, v map[string]any) bool {
	switch kind {
	case "postgresql":
		return text(v, "sslmode") == "verify-full"
	case "mysql":
		return v["tls"] == true
	case "mssql":
		return text(v, "encrypt") == "true" || text(v, "encrypt") == "strict"
	}
	return false
}

// borrow fills in a dynamic resource's user and password: the run's own
// account when it has one with time left, or a new one.
func (m *Module) borrow(ctx context.Context, s stored, job string, v map[string]any) (map[string]any, error) {
	name, role := text(v, "backend"), strings.Trim(text(v, "role"), "/")
	mount, short, _ := strings.Cut(role, "/")
	if !verified(s.Type, v) {
		return nil, errVerified
	}
	var backend string
	var listed []string
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT id::text,workspaces::text[],config FROM secret_backends WHERE name=$1`, name).Scan(&backend, &listed, &raw); err != nil {
		return nil, fmt.Errorf("There is no secret backend %s", name)
	}
	var c BackendConfig
	_ = json.Unmarshal(raw, &c)
	if !slices.Contains(listed, s.WorkspaceID) || !slices.Contains(c.DynamicRoles, role) {
		return nil, fmt.Errorf("Secret backend %s does not lend accounts of role %s to this workspace. An administrator lists both on the backend.", name, role)
	}
	client, _, _, err := m.openBackend(ctx, backend)
	if err != nil {
		return nil, err
	}
	var out account
	var lent string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// Two steps of one run share an account.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.lease:' || $1 || ':' || $2))`, s.ID, job); err != nil {
			return errors.New("Lease storage unavailable")
		}
		var id, sealed string
		err := tx.QueryRow(ctx, `SELECT id::text,account FROM secret_leases WHERE resource_id=$1 AND job_id=$2 AND backend_id::text=$3 AND role=$4 AND state='active' AND expires_at>$5 ORDER BY expires_at DESC LIMIT 1`,
			s.ID, job, backend, role, time.Now().Add(leaseMargin)).Scan(&id, &sealed)
		if err == nil {
			if plain, err := m.Vault.OpenBound(leasePurpose, id, sealed); err == nil && json.Unmarshal([]byte(plain), &out) == nil {
				return nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return errors.New("Lease storage unavailable")
		}
		l, err := client.NewLease(ctx, mount, short)
		if err != nil {
			return err
		}
		lent = l.ID
		out = account{l.ID, l.Username, l.Password}
		plain, _ := json.Marshal(out)
		id = platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO secret_leases(id,backend_id,workspace_id,resource_id,resource_name,job_id,role,account,state,lifetime,renewable,expires_at) VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,'active',$9,$10,$11)`,
			id, backend, s.WorkspaceID, s.ID, s.Name, job, role, m.Vault.SealFor(leasePurpose, id, string(plain)), int(l.Duration.Seconds()), l.Renewable, time.Now().Add(l.Duration)); err == nil {
			err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "secret.lease", Resource: name + "/" + role, Outcome: "success", Category: "change", Details: map[string]any{"resource": s.Name, "job": job, "lease": id}})
		}
		if err != nil {
			return errors.New("Lease storage unavailable")
		}
		return nil
	})
	if err != nil {
		if lent != "" {
			// Nobody would revoke an account Core has no record of.
			_ = client.RevokeLease(context.WithoutCancel(ctx), lent)
		}
		return nil, err
	}
	with := map[string]any{}
	for k, x := range v {
		if k != "backend" && k != "role" {
			with[k] = x
		}
	}
	with["auth"], with["user"], with["password"] = "password", out.Username, out.Password
	return with, nil
}

// TendLeases renews the accounts of runs that still run, and revokes those
// of runs that ended. An account borrowed without a run, for a test or a
// page, is left to its lease.
func (m *Module) TendLeases(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.backend_id::text,l.account,l.lifetime,l.renewable,l.expires_at,
 l.job_id<>'' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=l.job_id AND j.finished_at IS NULL)
  OR NOT EXISTS(SELECT 1 FROM connection_resources r WHERE r.id::text=l.resource_id),l.job_id<>''
 FROM secret_leases l WHERE l.state='active' ORDER BY l.expires_at`)
	if err != nil {
		return err
	}
	type row struct {
		id, backend, account string
		lifetime             int
		renewable            bool
		expires              time.Time
		over, run            bool
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.backend, &x.account, &x.lifetime, &x.renewable, &x.expires, &x.over, &x.run)
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		left := time.Until(x.expires)
		life := time.Duration(x.lifetime) * time.Second
		switch {
		case left <= 0:
			// The backend has ended it by itself.
			if err = m.endLease(ctx, x.id, "expired", ""); err != nil {
				return err
			}
		case x.over:
			_ = m.revoke(ctx, x.id, x.backend, x.account)
		case x.run && x.renewable && left < life/2:
			m.renew(ctx, x.id, x.backend, x.account, min(life, leaseStep))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM secret_leases WHERE state<>'active' AND ended_at<now()-interval '30 days'`)
	return err
}

func (m *Module) endLease(ctx context.Context, id, state, message string) error {
	_, err := m.DB.Exec(ctx, `UPDATE secret_leases SET state=$2,account='',ended_at=now(),error=$3 WHERE id::text=$1 AND state='active'`, id, state, message)
	return err
}

func (m *Module) renew(ctx context.Context, id, backend, sealed string, by time.Duration) {
	var a account
	plain, err := m.Vault.OpenBound(leasePurpose, id, sealed)
	if err == nil {
		err = json.Unmarshal([]byte(plain), &a)
	}
	var left time.Duration
	if err == nil {
		c, _, _, oerr := m.openBackend(ctx, backend)
		if err = oerr; err == nil {
			left, err = c.RenewLease(ctx, a.Lease, by)
		}
	}
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_leases SET error=$2 WHERE id::text=$1`, id, clip("Not renewed: "+err.Error(), 300))
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE secret_leases SET expires_at=$2,renewals=renewals+1,error='' WHERE id::text=$1 AND state='active'`, id, time.Now().Add(left))
}

// revoke ends an account at the backend. A backend that does not answer is
// asked again until the lease ends by itself.
func (m *Module) revoke(ctx context.Context, id, backend, sealed string) error {
	var a account
	plain, err := m.Vault.OpenBound(leasePurpose, id, sealed)
	if err == nil {
		err = json.Unmarshal([]byte(plain), &a)
	}
	if err == nil {
		c, _, _, oerr := m.openBackend(ctx, backend)
		if err = oerr; err == nil {
			err = c.RevokeLease(ctx, a.Lease)
		}
	}
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_leases SET error=$2 WHERE id::text=$1`, id, clip("Not revoked: "+err.Error(), 300))
		return err
	}
	return m.endLease(ctx, id, "revoked", "")
}

func (m *Module) leases(w http.ResponseWriter, r *http.Request) {
	if !administrator(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT l.id::text,b.name,l.role,l.workspace_id::text,l.resource_id,l.resource_name,l.job_id,l.state,l.renewals,l.issued_at,l.expires_at,l.ended_at,l.error
 FROM secret_leases l JOIN secret_backends b ON b.id=l.backend_id ORDER BY l.state='active' DESC,l.issued_at DESC LIMIT 200`)
	if err != nil {
		platform.Error(w, 500, "Could not load the leases")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Lease, error) {
		var l Lease
		return l, row.Scan(&l.ID, &l.Backend, &l.Role, &l.WorkspaceID, &l.ResourceID, &l.ResourceName, &l.JobID, &l.State, &l.Renewals, &l.IssuedAt, &l.ExpiresAt, &l.EndedAt, &l.Error)
	})
	if err != nil {
		platform.Error(w, 500, "Could not load the leases")
		return
	}
	if out == nil {
		out = []Lease{}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) revokeLease(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	var backend, sealed, name string
	err := m.DB.QueryRow(r.Context(), `SELECT l.backend_id::text,l.account,b.name||'/'||l.role FROM secret_leases l JOIN secret_backends b ON b.id=l.backend_id WHERE l.id::text=$1 AND l.state='active'`, r.PathValue("id")).Scan(&backend, &sealed, &name)
	if err != nil {
		platform.Error(w, 404, "This account has ended already")
		return
	}
	if err = m.revoke(r.Context(), r.PathValue("id"), backend, sealed); err != nil {
		platform.Audit(m.DB, r, "secret.lease.revoke", name, "failed")
		platform.Error(w, 502, err.Error())
		return
	}
	platform.Audit(m.DB, r, "secret.lease.revoke", name, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
