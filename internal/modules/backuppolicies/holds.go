package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Holds keep recovery points through retention: a held snapshot is never
// forgotten by a policy's retention until the hold is released or expires.
// A hold is WeManageIt's own protection, separate from storage that refuses
// deletions (immutability); it does not stop someone with the repository
// password from deleting the snapshot with restic directly.
const schemaHolds = `CREATE TABLE backup_holds(snapshot_id uuid PRIMARY KEY REFERENCES backup_snapshots(id) ON DELETE CASCADE,
 reason text NOT NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz);
INSERT INTO module_migrations VALUES('backuppolicies',21);`

type Hold struct {
	SnapshotID string     `json:"snapshotId"`
	Snapshot   string     `json:"snapshot"`
	Repository string     `json:"repository"`
	Policy     string     `json:"policy"`
	Time       time.Time  `json:"time"`
	Reason     string     `json:"reason"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
}

func (m *Module) listHolds(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT h.snapshot_id::text,s.snapshot,s.repository_name,s.policy_name,s.time,h.reason,h.created_by,h.created_at,h.expires_at
 FROM backup_holds h JOIN backup_snapshots s ON s.id=h.snapshot_id WHERE h.expires_at IS NULL OR h.expires_at>now() ORDER BY h.created_at DESC`)
	if err != nil {
		platform.Error(w, 500, "Could not load holds")
		return
	}
	defer rows.Close()
	out := []Hold{}
	for rows.Next() {
		var h Hold
		if err = rows.Scan(&h.SnapshotID, &h.Snapshot, &h.Repository, &h.Policy, &h.Time, &h.Reason, &h.CreatedBy, &h.CreatedAt, &h.ExpiresAt); err != nil {
			platform.Error(w, 500, "Could not load holds")
			return
		}
		out = append(out, h)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) hold(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Reason    string     `json:"reason"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 300 {
		platform.Error(w, 400, "Say why the snapshot is held, in up to 300 characters")
		return
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(m.now()) {
		platform.Error(w, 400, "The hold must expire in the future, or not at all")
		return
	}
	id := r.PathValue("id")
	var snapshot string
	if err := m.DB.QueryRow(r.Context(), `SELECT snapshot FROM backup_snapshots WHERE id::text=$1`, id).Scan(&snapshot); err != nil {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO backup_holds(snapshot_id,reason,created_by,expires_at) VALUES($1,$2,$3,$4)
 ON CONFLICT(snapshot_id) DO UPDATE SET reason=EXCLUDED.reason,created_by=EXCLUDED.created_by,created_at=now(),expires_at=EXCLUDED.expires_at`,
		id, in.Reason, platform.CurrentUser(r).Username, in.ExpiresAt); err != nil {
		platform.Error(w, 500, "Could not hold the snapshot")
		return
	}
	platform.Audit(m.DB, r, "backup.snapshot.hold", snapshot, "success")
	platform.JSON(w, 200, map[string]bool{"held": true})
}

func (m *Module) release(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var snapshot string
	err := m.DB.QueryRow(r.Context(), `DELETE FROM backup_holds h USING backup_snapshots s WHERE s.id=h.snapshot_id AND h.snapshot_id::text=$1 RETURNING s.snapshot`, r.PathValue("id")).Scan(&snapshot)
	if err != nil {
		platform.Error(w, 404, "That snapshot is not held")
		return
	}
	platform.Audit(m.DB, r, "backup.snapshot.release", snapshot, "success")
	platform.JSON(w, 200, map[string]bool{"held": false})
}

// heldSnapshots are the restic IDs of a policy's snapshots held now.
func (m *Module) heldSnapshots(ctx context.Context, policy string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.snapshot FROM backup_holds h JOIN backup_snapshots s ON s.id=h.snapshot_id
 WHERE s.policy_id::text=$1 AND (h.expires_at IS NULL OR h.expires_at>now()) ORDER BY s.snapshot`, policy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// applyHolds adds a policy's held snapshots to its retention. An agent that
// cannot preview retention would ignore the holds, so retention is left
// out of that run instead, and the output says why.
func (m *Module) applyHolds(ctx context.Context, p Policy, spec *agentprotocol.Backup, out io.Writer) error {
	if spec.Retention == nil {
		return nil
	}
	held, err := m.heldSnapshots(ctx, p.ID)
	if err != nil {
		return errors.New("Could not read the held snapshots")
	}
	if len(held) == 0 {
		return nil
	}
	r := *spec.Retention
	r.Hold = held
	if _, err := m.previewOn(ctx, p.EnvironmentID, agentprotocol.Backup{Policy: p.ID, Name: "holds", Retention: &r}); err != nil {
		fmt.Fprintf(out, "Retention is skipped in this run: %d held snapshot(s) need an agent that honours holds, and %s's agent does not; upgrade it.\n", len(held), p.Server)
		spec.Retention = nil
		return nil
	}
	spec.Retention = &r
	return nil
}

// previewOn asks a server's agent for a retention preview.
func (m *Module) previewOn(ctx context.Context, environmentID string, spec agentprotocol.Backup) ([]agentprotocol.BackupRetentionPreview, error) {
	if m.Agent == nil {
		return nil, errors.New("Server agents are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var buf bytes.Buffer
	if err := m.agent(ctx, environmentID, "retention-preview", spec, &buf); err != nil {
		return nil, err
	}
	out := []agentprotocol.BackupRetentionPreview{}
	if json.Unmarshal(buf.Bytes(), &out) != nil {
		return nil, errors.New("The server's agent cannot preview retention; upgrade it")
	}
	return out, nil
}

// RetentionPreview answers what a policy's retention would keep and forget
// in each destination now. A retention in the request previews a change
// before it is saved.
type RetentionPreview struct {
	Retention    *agentprotocol.BackupRetention         `json:"retention"`
	Destinations []agentprotocol.BackupRetentionPreview `json:"destinations"`
	Held         int                                    `json:"held"`
	Prune        bool                                   `json:"prune"`
}

func (m *Module) previewRetention(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Retention *agentprotocol.BackupRetention `json:"retention"`
	}
	if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
		return
	}
	p, env, err := m.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Backup policy not found")
		return
	}
	if in.Retention != nil {
		// Holds come from Core, never from the request.
		in.Retention.Hold = nil
		if p.Retention, err = validateRetention(in.Retention); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	spec, _, err := m.spec(r.Context(), p, env)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	out := RetentionPreview{Retention: p.Retention, Destinations: []agentprotocol.BackupRetentionPreview{}}
	if p.Retention != nil {
		held, err := m.heldSnapshots(r.Context(), p.ID)
		if err != nil {
			platform.Error(w, 500, "Could not read the held snapshots")
			return
		}
		r2 := *p.Retention
		r2.Hold, out.Held, out.Prune = held, len(held), r2.Prune
		spec.Retention = &r2
	}
	if out.Destinations, err = m.previewOn(r.Context(), p.EnvironmentID, spec); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}
