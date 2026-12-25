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
	"wemanageit/internal/secretref"
)

// Short-lived database accounts: a database resource whose Authentication
// is dynamic has no password. For each run Core borrows an account from an
// OpenBao or Vault database role, renews its lease while the run lasts and
// revokes it when the run ends, so the database drops the account.
//
// A record is written before the backend is asked. The account is lent to a
// token below Core's own, which the record holds, so Core can take back an
// account it never heard of because it stopped in between. A backend whose
// policy does not let Core make tokens lends to Core's own.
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
	// leaseAsking is how long asking for an account may take. A record that
	// is still pending after it is left over.
	leaseAsking = 2 * time.Minute
	// leaseFailures is how often in a row an account could not be revoked
	// before somebody is told, about a minute.
	leaseFailures = 4
)

// schemaLeaseIntent adds records of accounts that are being asked for, and
// how often revoking one failed.
const schemaLeaseIntent = `
ALTER TABLE secret_leases ADD COLUMN failures integer NOT NULL DEFAULT 0;
ALTER TABLE secret_leases DROP CONSTRAINT secret_leases_state_check;
ALTER TABLE secret_leases ADD CONSTRAINT secret_leases_state_check CHECK(state IN ('pending','active','revoked','expired','unknown'));
INSERT INTO module_migrations VALUES('connresources',7);`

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
	// Token is the one it was lent to, below Core's own; empty when it is
	// Core's own.
	Token    string `json:"token,omitempty"`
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
	hours := 24
	if m.HealthSettings != nil {
		_, _, hours = m.HealthSettings(ctx)
	}
	longest := time.Duration(hours) * time.Hour
	id, out, err := m.reserve(ctx, s, job, backend, role, longest)
	if err != nil {
		return nil, err
	}
	if out.Lease == "" {
		if out, err = m.lend(ctx, client, id, mount, short, longest); err != nil {
			return nil, err
		}
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: "system", Action: "secret.lease", Resource: name + "/" + role, Outcome: "success", Category: "change", Details: map[string]any{"resource": s.Name, "job": job, "lease": id}})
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

// reserve is the account the run has already, or a record for a new one.
func (m *Module) reserve(ctx context.Context, s stored, job, backend, role string, longest time.Duration) (id string, out account, err error) {
	busy := false
	step := func(tx pgx.Tx) error {
		busy = false
		// Two steps of one run share an account.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.lease:' || $1 || ':' || $2))`, s.ID, job); err != nil {
			return errors.New("Lease storage unavailable")
		}
		var sealed string
		err := tx.QueryRow(ctx, `SELECT id::text,account FROM secret_leases WHERE resource_id=$1 AND job_id=$2 AND backend_id::text=$3 AND role=$4 AND state='active' AND expires_at>$5 ORDER BY expires_at DESC LIMIT 1`,
			s.ID, job, backend, role, time.Now().Add(leaseMargin)).Scan(&id, &sealed)
		if err == nil {
			if plain, err := m.Vault.OpenBound(leasePurpose, id, sealed); err == nil && json.Unmarshal([]byte(plain), &out) == nil {
				return nil
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return errors.New("Lease storage unavailable")
		}
		out = account{}
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM secret_leases WHERE resource_id=$1 AND job_id=$2 AND backend_id::text=$3 AND role=$4 AND state='pending' AND failures=0 AND issued_at>now()-interval '1 minute')`, s.ID, job, backend, role).Scan(&busy); err != nil {
			return errors.New("Lease storage unavailable")
		}
		if busy {
			return nil
		}
		id = platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO secret_leases(id,backend_id,workspace_id,resource_id,resource_name,job_id,role,account,state,lifetime,renewable,expires_at) VALUES($1,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,'pending',0,false,$9)`,
			id, backend, s.WorkspaceID, s.ID, s.Name, job, role, m.sealAccount(id, account{}), time.Now().Add(longest+time.Hour)); err != nil {
			return errors.New("Lease storage unavailable")
		}
		return nil
	}
	// Another step of the run may be asking right now.
	for range 120 {
		if err = pgx.BeginFunc(ctx, m.DB, step); err != nil || !busy {
			return id, out, err
		}
		select {
		case <-ctx.Done():
			return "", out, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	return "", out, errors.New("Another step of this run is still waiting for its database account. Try again.")
}

func (m *Module) sealAccount(id string, a account) string {
	plain, _ := json.Marshal(a)
	return m.Vault.SealFor(leasePurpose, id, string(plain))
}

// lend asks the backend for the account of a record. When it fails, what
// may exist is taken back, or left to TendLeases with the record.
func (m *Module) lend(ctx context.Context, client *secretref.Client, id, mount, role string, longest time.Duration) (account, error) {
	var a account
	token, err := client.Child(ctx, longest+time.Hour)
	if err == nil {
		a.Token = token
		if _, err = m.DB.Exec(ctx, `UPDATE secret_leases SET account=$2 WHERE id::text=$1`, id, m.sealAccount(id, a)); err != nil {
			err = errors.New("Lease storage unavailable")
		}
	} else if secretref.Refused(err) {
		err = nil // Not allowed there.
	}
	made := false // Whether the backend may have made an account.
	if err == nil {
		from := client
		if a.Token != "" {
			from = client.With(a.Token)
		}
		var l secretref.Lease
		l, err = from.NewLease(ctx, mount, role)
		made = err == nil || ctx.Err() != nil || !secretref.Refused(err)
		if err == nil {
			a.Lease, a.Username, a.Password = l.ID, l.Username, l.Password
			tag, uerr := m.DB.Exec(ctx, `UPDATE secret_leases SET account=$2,state='active',lifetime=$3,renewable=$4,expires_at=$5,issued_at=now() WHERE id::text=$1 AND state='pending'`,
				id, m.sealAccount(id, a), int(l.Duration.Seconds()), l.Renewable, time.Now().Add(min(l.Duration, longest+time.Hour)))
			if uerr == nil && tag.RowsAffected() == 1 {
				return a, nil
			}
			err = errors.New("Lease storage unavailable")
		}
	}
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if end := m.takeBack(clean, client, a); end == nil && (a.Token != "" || a.Lease != "" || !made) {
		_, _ = m.DB.Exec(clean, `DELETE FROM secret_leases WHERE id::text=$1 AND state='pending'`, id)
	} else {
		_, _ = m.DB.Exec(clean, `UPDATE secret_leases SET failures=failures+1 WHERE id::text=$1 AND state='pending'`, id)
	}
	return account{}, err
}

// takeBack ends an account at the backend, with its token when it has one.
func (m *Module) takeBack(ctx context.Context, c *secretref.Client, a account) error {
	if a.Token != "" {
		return c.With(a.Token).RevokeSelf(ctx)
	}
	if a.Lease != "" {
		return c.RevokeLease(ctx, a.Lease)
	}
	return nil
}

// TendLeases renews the accounts of runs that still run, and revokes those
// of runs that ended. An account borrowed without a run, for a test or a
// page, is left to its lease.
func (m *Module) TendLeases(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT l.id::text,l.backend_id::text,l.account,l.lifetime,l.renewable,l.expires_at,
 l.job_id<>'' AND NOT EXISTS(SELECT 1 FROM jobs j WHERE j.id::text=l.job_id AND j.finished_at IS NULL)
  OR NOT EXISTS(SELECT 1 FROM connection_resources r WHERE r.id::text=l.resource_id),l.job_id<>'',l.state='pending',l.issued_at,l.error
 FROM secret_leases l WHERE l.state IN ('active','pending') ORDER BY l.expires_at`)
	if err != nil {
		return err
	}
	type row struct {
		id, backend, account string
		lifetime             int
		renewable            bool
		expires              time.Time
		over, run, pending   bool
		issued               time.Time
		message              string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.backend, &x.account, &x.lifetime, &x.renewable, &x.expires, &x.over, &x.run, &x.pending, &x.issued, &x.message)
	})
	if err != nil {
		return err
	}
	hours := 24
	if m.HealthSettings != nil {
		_, _, hours = m.HealthSettings(ctx)
	}
	for _, x := range list {
		left := time.Until(x.expires)
		most := time.Until(x.issued.Add(time.Duration(hours) * time.Hour))
		life := time.Duration(x.lifetime) * time.Second
		switch {
		case left <= 0:
			// The backend has ended it by itself.
			if err = m.endLease(ctx, x.id, "expired", ""); err != nil {
				return err
			}
		case x.pending && time.Since(x.issued) < leaseAsking:
			// Somebody is asking for it.
		case x.pending:
			var a account
			if plain, err := m.Vault.OpenBound(leasePurpose, x.id, x.account); err == nil {
				_ = json.Unmarshal([]byte(plain), &a)
			}
			if a.Token == "" {
				err = m.endLease(ctx, x.id, "unknown", "Core stopped while it asked for this account. If the backend made one, it ends there with its lease.")
				if err != nil {
					return err
				}
				continue
			}
			_ = m.revoke(ctx, x.id, x.backend, x.account)
		case x.over:
			_ = m.revoke(ctx, x.id, x.backend, x.account)
		case x.run && x.renewable && left < life/2 && most <= left:
			if x.message == "" {
				if _, err = m.DB.Exec(ctx, `UPDATE secret_leases SET error=$2 WHERE id::text=$1`, x.id, fmt.Sprintf("Not renewed any more: it has lasted for the longest time the settings allow, %d hours", hours)); err != nil {
					return err
				}
			}
		case x.run && x.renewable && left < life/2:
			m.renew(ctx, x.id, x.backend, x.account, min(life, leaseStep, most))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM secret_leases WHERE state NOT IN ('active','pending') AND ended_at<now()-interval '30 days'`)
	if err != nil {
		return err
	}
	return m.tellLeases(ctx)
}

// tellLeases alerts about a backend whose accounts Core cannot take back.
func (m *Module) tellLeases(ctx context.Context) error {
	if m.Alert == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT b.id::text,b.name,count(*) FILTER(WHERE l.state IN ('active','pending') AND l.failures>=$1),count(*) FILTER(WHERE l.state='unknown' AND l.ended_at>now()-interval '1 day')
 FROM secret_leases l JOIN secret_backends b ON b.id=l.backend_id GROUP BY b.id,b.name`, leaseFailures)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID, Name       string
		Stuck, Unknown int
	}])
	if err != nil {
		return err
	}
	for _, b := range list {
		text := ""
		if b.Stuck > 0 {
			text = fmt.Sprintf("Core tries to revoke %d and gets no agreement. ", b.Stuck)
		}
		if b.Unknown > 0 {
			text += fmt.Sprintf("Core stopped while it asked for %d, which may exist. ", b.Unknown)
		}
		if text != "" {
			text += "They work until their lease ends. See Lent Database Accounts, and revoke them in the backend if that is too long."
		}
		if err = m.Alert(ctx, text != "", "secret_backend_lease:"+b.ID, b.ID, b.Name, "warning", "Database accounts lent by "+b.Name+" were not taken back", text); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) endLease(ctx context.Context, id, state, message string) error {
	_, err := m.DB.Exec(ctx, `UPDATE secret_leases SET state=$2,account='',ended_at=now(),error=$3 WHERE id::text=$1 AND state IN ('active','pending')`, id, state, message)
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
			err = m.takeBack(ctx, c, a)
		}
	}
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE secret_leases SET error=$2,failures=failures+1 WHERE id::text=$1`, id, clip("Not revoked: "+err.Error(), 300))
		return err
	}
	return m.endLease(ctx, id, "revoked", "")
}

func (m *Module) leases(w http.ResponseWriter, r *http.Request) {
	if !administrator(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT l.id::text,b.name,l.role,l.workspace_id::text,l.resource_id,l.resource_name,l.job_id,l.state,l.renewals,l.issued_at,l.expires_at,l.ended_at,l.error
 FROM secret_leases l JOIN secret_backends b ON b.id=l.backend_id ORDER BY l.state IN ('active','pending') DESC,l.issued_at DESC LIMIT 200`)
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
