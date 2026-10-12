package backuppolicies

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Snapshot is a catalog record of one restic snapshot. Provenance is backup
// (made by a WeManageIt run: RunID and JobID name it) or imported (found in
// the repository, recorded by RecordedBy). The repository, policy and
// source names are kept when those are deleted.
type Snapshot struct {
	ID             string `json:"id"`
	Snapshot       string `json:"snapshot"`
	RepositoryID   string `json:"repositoryId"`
	RepositoryName string `json:"repositoryName"`
	// RepositoryURL is the repository's location; RepositoryID is empty
	// once its record is deleted.
	RepositoryURL string    `json:"repositoryUrl"`
	Time          time.Time `json:"time"`
	Host          string    `json:"host"`
	Paths         []string  `json:"paths"`
	Tags          []string  `json:"tags"`
	Bytes         int64     `json:"bytes"`
	Files         int64     `json:"files"`
	Added         int64     `json:"added"`
	PolicyID      string    `json:"policyId"`
	PolicyName    string    `json:"policyName"`
	Source        string    `json:"source"`
	Volume        string    `json:"volume"`
	RunID         string    `json:"runId"`
	JobID         string    `json:"jobId"`
	Provenance    string    `json:"provenance"`
	RecordedBy    string    `json:"recordedBy"`
	RecordedAt    time.Time `json:"recordedAt"`
	// LastTest is the snapshot's latest finished restore test.
	LastTest *LastTest `json:"lastTest"`
	// Hold keeps it through retention while it lasts.
	Hold *SnapshotHold `json:"hold,omitempty"`
}

// SnapshotHold is why a snapshot is held, by whom and until when.
type SnapshotHold struct {
	Reason    string     `json:"reason"`
	By        string     `json:"by"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// LastTest is a snapshot's latest finished restore test.
type LastTest struct {
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

// SnapshotPage is a page of snapshots, newest first. NextCursor continues
// it; empty ends it. Hosts lists every host in the catalog, for filtering.
type SnapshotPage struct {
	Items      []Snapshot `json:"items"`
	NextCursor string     `json:"nextCursor"`
	Hosts      []string   `json:"hosts"`
	// Detached lists deleted repository records whose snapshots are kept.
	Detached []Detached `json:"detached"`
}

// snapshotPage lists catalog snapshots, newest first, filtered by policy,
// repository, host, time (from, to; RFC 3339) and provenance, limit per
// page (1–200, default 50) from cursor.
func (m *Module) snapshotPage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	limit := 50
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 200 {
			platform.Error(w, 400, "limit is 1–200")
			return
		}
		limit = n
	}
	parseTime := func(name string) (*time.Time, bool) {
		v := q.Get(name)
		if v == "" {
			return nil, true
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			platform.Error(w, 400, name+" is a time such as 2026-01-31T00:00:00Z")
			return nil, false
		}
		return &t, true
	}
	from, ok := parseTime("from")
	if !ok {
		return
	}
	to, ok := parseTime("to")
	if !ok {
		return
	}
	provenance := q.Get("provenance")
	if provenance != "" && provenance != "backup" && provenance != "imported" {
		platform.Error(w, 400, "provenance is backup or imported")
		return
	}
	// The cursor is the last row's time and ID.
	var afterTime *time.Time
	afterID := ""
	if c := q.Get("cursor"); c != "" {
		raw, err := base64.RawURLEncoding.DecodeString(c)
		at, id, found := strings.Cut(string(raw), "|")
		t, terr := time.Parse(time.RFC3339Nano, at)
		if err != nil || !found || terr != nil {
			platform.Error(w, 400, "Invalid cursor")
			return
		}
		afterTime, afterID = &t, id
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,snapshot,COALESCE(repository_id::text,''),repository_name,repository_url,time,host,paths,tags,bytes,files,added,
 COALESCE(policy_id::text,''),policy_name,source,volume,COALESCE(run_id::text,''),COALESCE(job_id::text,''),provenance,recorded_by,recorded_at,
 (SELECT t.status FROM backup_restore_tests t WHERE t.snapshot_id=backup_snapshots.id AND t.finished_at IS NOT NULL ORDER BY t.started_at DESC LIMIT 1),
 (SELECT t.finished_at FROM backup_restore_tests t WHERE t.snapshot_id=backup_snapshots.id AND t.finished_at IS NOT NULL ORDER BY t.started_at DESC LIMIT 1),
 h.reason,h.created_by,h.expires_at
 FROM backup_snapshots LEFT JOIN backup_holds h ON h.snapshot_id=backup_snapshots.id AND (h.expires_at IS NULL OR h.expires_at>now()) WHERE ($1='' OR policy_id::text=$1) AND ($2='' OR repository_id::text=$2) AND ($3='' OR host=$3)
 AND ($4::timestamptz IS NULL OR time>=$4) AND ($5::timestamptz IS NULL OR time<$5) AND ($6='' OR provenance=$6)
 AND ($7::timestamptz IS NULL OR (time,id::text)<($7,$8)) ORDER BY time DESC,id::text DESC LIMIT $9`,
		q.Get("policy"), q.Get("repository"), q.Get("host"), from, to, provenance, afterTime, afterID, limit+1)
	if err != nil {
		platform.Error(w, 500, "Could not load snapshots")
		return
	}
	defer rows.Close()
	page := SnapshotPage{Items: []Snapshot{}, Hosts: []string{}}
	for rows.Next() {
		var s Snapshot
		var paths, tags []byte
		var testStatus, holdReason, holdBy *string
		var testAt, holdUntil *time.Time
		if err := rows.Scan(&s.ID, &s.Snapshot, &s.RepositoryID, &s.RepositoryName, &s.RepositoryURL, &s.Time, &s.Host, &paths, &tags, &s.Bytes, &s.Files, &s.Added,
			&s.PolicyID, &s.PolicyName, &s.Source, &s.Volume, &s.RunID, &s.JobID, &s.Provenance, &s.RecordedBy, &s.RecordedAt, &testStatus, &testAt, &holdReason, &holdBy, &holdUntil); err != nil {
			platform.Error(w, 500, "Could not load snapshots")
			return
		}
		_ = json.Unmarshal(paths, &s.Paths)
		_ = json.Unmarshal(tags, &s.Tags)
		if s.Paths == nil {
			s.Paths = []string{}
		}
		if s.Tags == nil {
			s.Tags = []string{}
		}
		if testStatus != nil && testAt != nil {
			s.LastTest = &LastTest{Status: *testStatus, At: *testAt}
		}
		if holdReason != nil && holdBy != nil {
			s.Hold = &SnapshotHold{Reason: *holdReason, By: *holdBy, ExpiresAt: holdUntil}
		}
		page.Items = append(page.Items, s)
	}
	rows.Close()
	if len(page.Items) > limit {
		last := page.Items[limit-1]
		page.Items = page.Items[:limit]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(last.Time.Format(time.RFC3339Nano) + "|" + last.ID))
	}
	hosts, err := m.DB.Query(r.Context(), `SELECT DISTINCT host FROM backup_snapshots WHERE host<>'' ORDER BY host`)
	if err == nil {
		for hosts.Next() {
			var h string
			if hosts.Scan(&h) == nil {
				page.Hosts = append(page.Hosts, h)
			}
		}
		hosts.Close()
	}
	if page.Detached, err = m.detached(r.Context()); err != nil {
		platform.Error(w, 500, "Could not load snapshots")
		return
	}
	platform.JSON(w, 200, page)
}

// RemoveRecord confirms removing a catalog record: Confirm is the
// snapshot's short ID (its first 8 characters).
type RemoveRecord struct {
	Confirm string `json:"confirm"`
}

// removeSnapshot removes a snapshot's record from the catalog. The snapshot
// itself stays in its repository: deleting snapshots and their data is
// retention's job (forget and prune), and while the snapshot is there, the
// next synchronization records it again.
func (m *Module) removeSnapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RemoveRecord
	if !platform.Decode(w, r, &in) {
		return
	}
	var snapshot, repository string
	if m.DB.QueryRow(r.Context(), `SELECT snapshot,repository_name FROM backup_snapshots WHERE id::text=$1`, r.PathValue("id")).Scan(&snapshot, &repository) != nil {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	short := snapshot[:min(8, len(snapshot))]
	if in.Confirm != short {
		platform.Error(w, 400, "Confirm with the snapshot's short ID, "+short+". Only the catalog record is removed; the snapshot stays in "+repository)
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM backup_snapshots WHERE id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not remove the record")
		return
	}
	platform.Audit(m.DB, r, "backup.snapshot.record.remove", repository+"/"+short, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
