package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// schemaCatalog (version 5) keeps a catalog of the snapshots in
// repositories: those backups made, and those imported from repositories
// WeManageIt did not write. Rows keep the repository's and policy's names,
// so the history outlives them.
const schemaCatalog = `CREATE TABLE backup_snapshots(id uuid PRIMARY KEY,repository_key text NOT NULL,
 repository_id uuid REFERENCES backup_repositories(id) ON DELETE SET NULL,repository_name text NOT NULL,snapshot text NOT NULL,
 time timestamptz NOT NULL,host text NOT NULL,paths jsonb NOT NULL,tags jsonb NOT NULL,bytes bigint NOT NULL DEFAULT 0,files bigint NOT NULL DEFAULT 0,
 added bigint NOT NULL DEFAULT 0,policy_id uuid REFERENCES backup_policies(id) ON DELETE SET NULL,policy_name text NOT NULL DEFAULT '',
 source text NOT NULL DEFAULT '',volume text NOT NULL DEFAULT '',run_id uuid,job_id uuid,provenance text NOT NULL,recorded_by text NOT NULL DEFAULT '',
 recorded_at timestamptz NOT NULL DEFAULT now(),UNIQUE(repository_key,snapshot));
CREATE INDEX backup_snapshots_time ON backup_snapshots(time DESC);
ALTER TABLE backup_repositories ADD COLUMN imported_at timestamptz,ADD COLUMN imported_by text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('backuppolicies',5);`

// ImportInput reads a repository's snapshots from a server that can reach
// it: any agent, not necessarily the one that wrote them.
type ImportInput struct {
	EnvironmentID string `json:"environmentId"`
}

// ImportResult is what an import found.
type ImportResult struct {
	Snapshots int `json:"snapshots"`
	Added     int `json:"added"`
	// Hosts and Policies name the servers and WeManageIt policies the
	// snapshots came from.
	Hosts    []string `json:"hosts"`
	Policies []string `json:"policies"`
}

// listSnapshots asks a server's agent for repositories' snapshots.
func (m *Module) listSnapshots(ctx context.Context, environmentID string, dests []agentprotocol.BackupDestination) ([]agentprotocol.BackupSnapshotList, error) {
	if m.Agent == nil {
		return nil, errors.New("Server agents are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	var out bytes.Buffer
	if err := m.agent(ctx, environmentID, "snapshots", agentprotocol.Backup{Name: "snapshots", Destinations: dests}, &out); err != nil {
		return nil, err
	}
	lists := []agentprotocol.BackupSnapshotList{}
	if json.Unmarshal(out.Bytes(), &lists) != nil || len(lists) != len(dests) {
		return nil, errors.New("The server's agent cannot list snapshots; upgrade it")
	}
	return lists, nil
}

// tagValue finds a WeManageIt tag's value, such as wmi:policy:<id>.
func tagValue(tags []string, prefix string) string {
	for _, t := range tags {
		if v, ok := strings.CutPrefix(t, prefix); ok {
			return v
		}
	}
	return ""
}

// recordSnapshots adds snapshots to the catalog, once each; provenance says
// how they came (backup, imported or synced). It returns how many were new.
func (m *Module) recordSnapshots(ctx context.Context, repositoryID, repositoryName string, snapshots []agentprotocol.BackupSnapshotInfo, provenance, actor string, run, job *string) (int, error) {
	added := 0
	for _, s := range snapshots {
		at, err := time.Parse(time.RFC3339Nano, s.Time)
		if err != nil {
			continue
		}
		var policyID any
		policyName := ""
		if id := tagValue(s.Tags, "wmi:policy:"); id != "" {
			if m.DB.QueryRow(ctx, `SELECT name FROM backup_policies WHERE id::text=$1`, id).Scan(&policyName) == nil {
				policyID = id
			}
		}
		paths, _ := json.Marshal(s.Paths)
		tags, _ := json.Marshal(s.Tags)
		tag, err := m.DB.Exec(ctx, `INSERT INTO backup_snapshots(id,repository_key,repository_id,repository_name,snapshot,time,host,paths,tags,bytes,files,added,
 policy_id,policy_name,source,volume,run_id,job_id,provenance,recorded_by,repository_url) VALUES($1,$2::text,($2::text)::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,
 COALESCE((SELECT url FROM backup_repositories WHERE id=($2::text)::uuid),''))
 ON CONFLICT(repository_key,snapshot) DO NOTHING`, platform.ID(), repositoryID, repositoryName, s.ID, at, s.Host, paths, tags, s.Bytes, s.Files, s.Added,
			policyID, policyName, tagValue(s.Tags, "wmi:source:"), tagValue(s.Tags, "wmi:volume:"), run, job, provenance, actor)
		if err != nil {
			return added, err
		}
		added += int(tag.RowsAffected())
	}
	return added, nil
}

// importRepository reads a repository's history into the catalog: its
// snapshots, by whatever wrote them, from any server that can reach it.
func (m *Module) importRepository(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if _, err := m.agentServer(r.Context(), in.EnvironmentID); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	dest, _, err := m.destination(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	lists, err := m.listSnapshots(r.Context(), in.EnvironmentID, []agentprotocol.BackupDestination{dest})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if lists[0].Error != "" {
		platform.Error(w, 400, "Could not list the repository's snapshots: "+lists[0].Error)
		return
	}
	u := platform.CurrentUser(r)
	added, err := m.recordSnapshots(r.Context(), dest.ID, dest.Name, lists[0].Snapshots, "imported", u.Username, nil, nil)
	if err != nil {
		platform.Error(w, 500, "Could not record the snapshots")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE backup_repositories SET imported_at=now(),imported_by=$2 WHERE id::text=$1`, dest.ID, u.Username)
	res := ImportResult{Snapshots: len(lists[0].Snapshots), Added: added, Hosts: []string{}, Policies: []string{}}
	for _, s := range lists[0].Snapshots {
		if s.Host != "" && !contains(res.Hosts, s.Host) {
			res.Hosts = append(res.Hosts, s.Host)
		}
		if id := tagValue(s.Tags, "wmi:policy:"); id != "" && !contains(res.Policies, id) {
			res.Policies = append(res.Policies, id)
		}
	}
	platform.Audit(m.DB, r, "backup.repository.import", dest.ID, "success")
	platform.JSON(w, 200, res)
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
