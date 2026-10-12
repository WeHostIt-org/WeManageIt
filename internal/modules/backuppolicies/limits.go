package backuppolicies

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

const schemaLimits = `CREATE TABLE backup_limits(scope text NOT NULL CHECK(scope IN ('server','policy','repository')),target text NOT NULL,
 upload_kib integer NOT NULL DEFAULT 0,download_kib integer NOT NULL DEFAULT 0,updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(scope,target));
INSERT INTO module_migrations VALUES('backuppolicies',18);`

// MaxLimit is the highest bandwidth limit, in KiB/s (about 10 GB/s).
const MaxLimit = 10_000_000

// Limit bounds the transfers of backups, restores and repository work for
// a server (its agent), a policy or a repository, in KiB/s; 0 is no limit.
type Limit struct {
	Scope string `json:"scope"`
	// Target is the server's, policy's or repository's ID; Name its name.
	Target      string `json:"target"`
	Name        string `json:"name"`
	UploadKiB   int    `json:"uploadKiB"`
	DownloadKiB int    `json:"downloadKiB"`
}

// EffectiveLimit is the limit that applies to one repository for a
// server and, for backups, a policy: the lowest one set, with where it
// comes from.
type EffectiveLimit struct {
	RepositoryID string `json:"repositoryId"`
	Repository   string `json:"repository"`
	UploadKiB    int    `json:"uploadKiB"`
	UploadFrom   string `json:"uploadFrom"`
	DownloadKiB  int    `json:"downloadKiB"`
	DownloadFrom string `json:"downloadFrom"`
}

// LimitList is the limits set and, for a server (and policy), the
// effective limit of each repository.
type LimitList struct {
	Limits    []Limit          `json:"limits"`
	Effective []EffectiveLimit `json:"effective"`
}

// effective combines the limits of a server, policy and repository.
func (m *Module) effective(ctx context.Context, environmentID, policyID, repositoryID string) (EffectiveLimit, error) {
	e := EffectiveLimit{RepositoryID: repositoryID}
	rows, err := m.DB.Query(ctx, `SELECT scope,upload_kib,download_kib FROM backup_limits WHERE (scope='server' AND target=$1) OR (scope='policy' AND target=$2) OR (scope='repository' AND target=$3)`,
		environmentID, policyID, repositoryID)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var scope string
		var up, down int
		if err = rows.Scan(&scope, &up, &down); err != nil {
			return e, err
		}
		if up > 0 && (e.UploadKiB == 0 || up < e.UploadKiB) {
			e.UploadKiB, e.UploadFrom = up, scope
		}
		if down > 0 && (e.DownloadKiB == 0 || down < e.DownloadKiB) {
			e.DownloadKiB, e.DownloadFrom = down, scope
		}
	}
	return e, rows.Err()
}

// logged are the actions whose output is a log, where the limits are
// stated; the others' output is parsed or streamed.
var logged = map[string]bool{"run": true, "restore": true, "restore-test": true, "verify": true}

// agent runs a task on a server with each repository's effective
// bandwidth limits, saying which apply.
func (m *Module) agent(ctx context.Context, environmentID, action string, spec agentprotocol.Backup, out io.Writer) error {
	for i, d := range spec.Destinations {
		e, err := m.effective(ctx, environmentID, spec.Policy, d.ID)
		if err != nil {
			return errors.New("Could not read the bandwidth limits")
		}
		spec.Destinations[i].LimitUpload, spec.Destinations[i].LimitDownload = e.UploadKiB, e.DownloadKiB
		if (e.UploadKiB > 0 || e.DownloadKiB > 0) && logged[action] {
			fmt.Fprintf(out, "Bandwidth to %s: %s.\n", d.Name, describe(e))
		}
	}
	return m.Agent(ctx, environmentID, action, spec, out)
}

func describe(e EffectiveLimit) string {
	part := func(dir string, kib int, from string) string {
		if kib == 0 {
			return dir + " unlimited"
		}
		return fmt.Sprintf("%s at most %d KiB/s (%s limit)", dir, kib, from)
	}
	return part("upload", e.UploadKiB, e.UploadFrom) + ", " + part("download", e.DownloadKiB, e.DownloadFrom)
}

// listLimits returns the limits set, and with environmentId (and
// policyId) the effective limit for each repository.
func (m *Module) listLimits(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	out := LimitList{[]Limit{}, []EffectiveLimit{}}
	rows, err := m.DB.Query(ctx, `SELECT l.scope,l.target,COALESCE(e.name,p.name,b.name),l.upload_kib,l.download_kib FROM backup_limits l
 LEFT JOIN environments e ON l.scope='server' AND e.id::text=l.target
 LEFT JOIN backup_policies p ON l.scope='policy' AND p.id::text=l.target
 LEFT JOIN backup_repositories b ON l.scope='repository' AND b.id::text=l.target
 WHERE COALESCE(e.name,p.name,b.name) IS NOT NULL ORDER BY l.scope,3`)
	if err != nil {
		platform.Error(w, 500, "Could not load bandwidth limits")
		return
	}
	for rows.Next() {
		var l Limit
		if rows.Scan(&l.Scope, &l.Target, &l.Name, &l.UploadKiB, &l.DownloadKiB) == nil {
			out.Limits = append(out.Limits, l)
		}
	}
	rows.Close()
	if env := r.URL.Query().Get("environmentId"); env != "" {
		policy := r.URL.Query().Get("policyId")
		query := `SELECT id::text,name FROM backup_repositories ORDER BY name`
		args := []any{}
		if policy != "" {
			query = `SELECT b.id::text,b.name FROM backup_repositories b JOIN backup_policy_repositories pr ON pr.repository_id=b.id WHERE pr.policy_id::text=$1 ORDER BY pr.priority`
			args = append(args, policy)
		}
		repos, err := m.DB.Query(ctx, query, args...)
		if err != nil {
			platform.Error(w, 500, "Could not load repositories")
			return
		}
		type repo struct{ id, name string }
		list := []repo{}
		for repos.Next() {
			var x repo
			if repos.Scan(&x.id, &x.name) == nil {
				list = append(list, x)
			}
		}
		repos.Close()
		for _, x := range list {
			e, err := m.effective(ctx, env, policy, x.id)
			if err != nil {
				platform.Error(w, 500, "Could not load bandwidth limits")
				return
			}
			e.Repository = x.name
			out.Effective = append(out.Effective, e)
		}
	}
	platform.JSON(w, 200, out)
}

// saveLimit sets a server's, policy's or repository's limits; zero for
// both removes them.
func (m *Module) saveLimit(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Limit
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.UploadKiB < 0 || in.DownloadKiB < 0 || in.UploadKiB > MaxLimit || in.DownloadKiB > MaxLimit {
		platform.Error(w, 400, fmt.Sprintf("Limits are 0 (none) to %d KiB/s", MaxLimit))
		return
	}
	ctx := r.Context()
	var exists bool
	var err error
	switch in.Scope {
	case "server":
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.Target).Scan(&exists)
	case "policy":
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_policies WHERE id::text=$1)`, in.Target).Scan(&exists)
	case "repository":
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_repositories WHERE id::text=$1)`, in.Target).Scan(&exists)
	default:
		platform.Error(w, 400, "scope must be server, policy or repository")
		return
	}
	if err != nil || !exists {
		platform.Error(w, 404, "Not found")
		return
	}
	if in.UploadKiB == 0 && in.DownloadKiB == 0 {
		_, err = m.DB.Exec(ctx, `DELETE FROM backup_limits WHERE scope=$1 AND target=$2`, in.Scope, in.Target)
	} else {
		_, err = m.DB.Exec(ctx, `INSERT INTO backup_limits(scope,target,upload_kib,download_kib,updated_at) VALUES($1,$2,$3,$4,now())
 ON CONFLICT(scope,target) DO UPDATE SET upload_kib=EXCLUDED.upload_kib,download_kib=EXCLUDED.download_kib,updated_at=now()`, in.Scope, in.Target, in.UploadKiB, in.DownloadKiB)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 500, "Could not save the limit")
		return
	}
	platform.Audit(m.DB, r, "backup.limits.save", in.Scope+":"+in.Target, "success")
	platform.JSON(w, 200, in)
}
