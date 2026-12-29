package errortracking

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Deploys names the Stack that runs an application, so each deploy records
// the release its events will name.
type Deploys struct {
	// Stack is the Stack's ID; empty records nothing.
	Stack string `json:"stack"`
	// Service is the one whose image tag is the version. Empty takes the
	// Git commit the Stack was deployed at.
	Service string `json:"service"`
	// Prefix comes before the version, such as shop@, as the application
	// itself names its releases.
	Prefix      string `json:"prefix"`
	Environment string `json:"environment"`
}

// StackRun is what a Stack runs after a deploy.
type StackRun struct {
	Commit string
	// Images reads each service's image reference from its Server.
	Images func(ctx context.Context) (map[string]string, error)
}

var stackID = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

func (d *Deploys) check() string {
	d.Service, d.Prefix, d.Environment = line(d.Service, 100), line(d.Prefix, 100), line(d.Environment, 64)
	if d.Stack == "" {
		*d = Deploys{}
	} else if !stackID.MatchString(d.Stack) {
		return "Choose a Stack"
	}
	return ""
}

// stackAllowed refuses a Stack the person cannot see. One that was chosen
// before stays, so others may still save the project's other settings.
func (m *Module) stackAllowed(w http.ResponseWriter, r *http.Request, id, before string) bool {
	if id == "" || id == before {
		return true
	}
	if inTenant(r) || m.CanReadStack == nil || !m.CanReadStack(r.Context(), platform.CurrentUser(r).ID, id) {
		platform.Error(w, 400, "Choose a Stack you can see")
		return false
	}
	return true
}

// imageVersion is the tag of an image reference. One that only says latest,
// or no tag, names no version.
func imageVersion(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	i := strings.LastIndex(ref, ":")
	if i <= strings.LastIndex(ref, "/") || ref[i+1:] == "latest" {
		return ""
	}
	return ref[i+1:]
}

// StackDeployed records the release of every project that a Stack runs.
func (m *Module) StackDeployed(ctx context.Context, stack string) {
	if stack == "" || m.StackRun == nil {
		return
	}
	ctx, cancel := context.WithTimeout(tenant.With(ctx, tenant.Platform), time.Minute)
	defer cancel()
	rows, err := m.DB.Query(ctx, `SELECT id::text,settings->'deploys' FROM error_projects WHERE enabled AND tenant_id=$1 AND settings->'deploys'->>'stack'=$2`, int64(tenant.Platform), stack)
	if err != nil {
		slog.WarnContext(ctx, "Errors: a deploy was not recorded", "stack", stack, "error", err)
		return
	}
	list := map[string]Deploys{}
	for rows.Next() {
		var id string
		var raw []byte
		var d Deploys
		if rows.Scan(&id, &raw) == nil && json.Unmarshal(raw, &d) == nil {
			list[id] = d
		}
	}
	rows.Close()
	if len(list) == 0 {
		return
	}
	run, err := m.StackRun(ctx, stack)
	if err != nil {
		slog.WarnContext(ctx, "Errors: a deploy was not recorded", "stack", stack, "error", err)
		return
	}
	var images map[string]string
	for id, d := range list {
		version := run.Commit
		if d.Service != "" {
			if images == nil {
				if images, err = run.Images(ctx); err != nil {
					slog.WarnContext(ctx, "Errors: a deployed image could not be read", "stack", stack, "error", err)
					images = map[string]string{}
				}
			}
			version = imageVersion(images[d.Service])
		}
		if version == "" {
			continue
		}
		// Deploying the version that already runs is not a new deployment.
		now := m.now().UTC()
		if _, err = m.DB.Exec(ctx, `INSERT INTO error_releases(id,project_id,version,commit,environment,created_at,deployed_at,tenant_id) VALUES($1,$2,$3,$4,$5,$6,$6,$7)
 ON CONFLICT(project_id,version) DO UPDATE SET commit=COALESCE(NULLIF(EXCLUDED.commit,''),error_releases.commit),environment=COALESCE(NULLIF(EXCLUDED.environment,''),error_releases.environment),
 deployed_at=CASE WHEN error_releases.deployed_at=(SELECT max(deployed_at) FROM error_releases o WHERE o.project_id=EXCLUDED.project_id) THEN error_releases.deployed_at ELSE EXCLUDED.deployed_at END`,
			platform.ID(), id, line(d.Prefix+version, 200), run.Commit, d.Environment, now, int64(tenant.Platform)); err != nil {
			slog.WarnContext(ctx, "Errors: a deploy was not recorded", "project", id, "error", err)
		}
	}
}
