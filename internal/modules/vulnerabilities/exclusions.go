package vulnerabilities

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Exclusion keeps a plan step, or part of it, from running: the whole step
// (no EnvironmentID), one server, or containers on it. Auto exclusions are
// Compose projects WeManageIt does not manage (no saved Stack); people
// exclude with a reason and may undo it before a run. Excluding only
// shrinks what was approved, so the plan keeps its review; undoing it
// widens the plan, which returns it to draft.
type Exclusion struct {
	Step          int       `json:"step"`
	EnvironmentID string    `json:"environmentId,omitempty"`
	Environment   string    `json:"environment,omitempty"`
	Containers    []string  `json:"containers,omitempty"`
	Project       string    `json:"project,omitempty"`
	Reason        string    `json:"reason"`
	Auto          bool      `json:"auto"`
	By            string    `json:"by"`
	At            time.Time `json:"at"`
}

// ExcludeRequest excludes the steps listed, or, without steps, every
// executable step on a server, for a Compose project or for a container;
// environmentId, project and container narrow it. A reason is required.
type ExcludeRequest struct {
	Steps         []int  `json:"steps"`
	EnvironmentID string `json:"environmentId"`
	Project       string `json:"project"`
	Container     string `json:"container"`
	Reason        string `json:"reason"`
}

// unmanagedReason is what an automatic exclusion says.
func unmanagedReason(project string) string {
	return "Managed outside " + product() + " (Compose project " + project + ")"
}

// excludes says whether an exclusion covers a container (or, for "", the
// server itself) on a server.
func (x Exclusion) excludes(environmentID, container string) bool {
	switch {
	case x.EnvironmentID == "":
		return true
	case x.EnvironmentID != environmentID:
		return false
	case len(x.Containers) == 0:
		return true
	default:
		return container != "" && slices.Contains(x.Containers, container)
	}
}

// stepExclusions are a step's exclusions in force: automatic ones give way
// to a substituted Procedure, which can update what WeManageIt cannot.
func stepExclusions(p Plan, step int, procedures map[string]string) []Exclusion {
	out := []Exclusion{}
	for _, x := range p.Exclusions {
		if x.Step == step && (!x.Auto || procedures[strconv.Itoa(step)] == "") {
			out = append(out, x)
		}
	}
	return out
}

// splitPlaces divides a step's places into what runs and what is excluded
// (with the reasons).
func splitPlaces(places []PlanPlace, exclusions []Exclusion) (run []PlanPlace, excluded []string) {
	run = []PlanPlace{}
	excluded = []string{}
	for _, p := range places {
		why := func(container string) string {
			for _, x := range exclusions {
				if x.excludes(p.EnvironmentID, container) {
					return x.Reason
				}
			}
			return ""
		}
		if reason := why(""); reason != "" {
			excluded = append(excluded, p.Environment+": "+reason)
			continue
		}
		kept := PlanPlace{EnvironmentID: p.EnvironmentID, Environment: p.Environment, Containers: []string{}}
		for _, c := range p.Containers {
			if reason := why(c); reason != "" {
				excluded = append(excluded, c+" on "+p.Environment+": "+reason)
				continue
			}
			kept.Containers = append(kept.Containers, c)
		}
		if len(p.Containers) > 0 && len(kept.Containers) == 0 {
			continue
		}
		run = append(run, kept)
	}
	return run, excluded
}

// savedStack is the ID of the saved Stack for a Compose project on a
// server, or "". Without Stacks in the edition no project is one: their
// containers are left to a person.
func (m *Module) savedStack(ctx context.Context, environmentID, project string) string {
	if !m.stacksIncluded() {
		return ""
	}
	var id string
	_ = m.DB.QueryRow(ctx, `SELECT id::text FROM stacks WHERE environment_id::text=$1 AND name=$2`, environmentID, project).Scan(&id)
	return id
}

// redeployed are the actions that redeploy a step's containers through
// their saved Stacks.
func redeployed(item PlanItem) bool {
	return item.Kind == "image" && slices.Contains([]string{"update-image", "use-fixed-image", "rebuild", "rebuild-image"}, item.Action) &&
		!(item.Action == "update-image" && len(item.Changes) > 0)
}

// autoExclusions excludes, on a new plan, the containers of steps that
// would be redeployed but belong to Compose projects that are not saved
// Stacks: WeManageIt cannot redeploy them (Komodo, Compose run by hand).
// Containers whose project the last scan did not record are checked again
// by the dry run and the run.
func (m *Module) autoExclusions(ctx context.Context, items []PlanItem, by string) []Exclusion {
	out := []Exclusion{}
	now := m.now()
	for i, item := range items {
		if !redeployed(item) {
			continue
		}
		artifacts := item.Artifacts
		if len(artifacts) == 0 {
			artifacts = []string{item.ArtifactID}
		}
		for _, p := range item.Places {
			projects := map[string][]string{}
			names := []string{}
			for _, c := range p.Containers {
				var project *string
				_ = m.DB.QueryRow(ctx, `SELECT project FROM vuln_links WHERE artifact_id::text=ANY($1) AND environment_id::text=$2 AND kind='container' AND resource=$3 LIMIT 1`,
					artifacts, p.EnvironmentID, c).Scan(&project)
				if project == nil || *project == "" || m.savedStack(ctx, p.EnvironmentID, *project) != "" {
					continue
				}
				if projects[*project] == nil {
					names = append(names, *project)
				}
				projects[*project] = append(projects[*project], c)
			}
			for _, project := range names {
				out = append(out, Exclusion{Step: i, EnvironmentID: p.EnvironmentID, Environment: p.Environment, Containers: projects[project], Project: project,
					Reason: unmanagedReason(project), Auto: true, By: by, At: now})
			}
		}
	}
	return out
}

// excludePlan adds exclusions to a plan. It keeps the plan's review or
// approval: what runs only shrinks.
func (m *Module) excludePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ExcludeRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if in.Reason == "" || len(in.Reason) > 500 {
		platform.Error(w, 400, "Give a reason, up to 500 characters")
		return
	}
	ctx := r.Context()
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if !planActive(w, plan) {
		return
	}
	if plan.Status == "stale" {
		platform.Error(w, 409, "Make the plan again; stale plans are not changed")
		return
	}
	steps := in.Steps
	if len(steps) == 0 {
		if in.EnvironmentID == "" && in.Project == "" && in.Container == "" {
			platform.Error(w, 400, "Choose steps, or a server, Compose project or container")
			return
		}
		for i, item := range plan.Items {
			if slices.Contains(executable, item.Action) {
				steps = append(steps, i)
			}
		}
	}
	u := platform.CurrentUser(r)
	added := []Exclusion{}
	for _, i := range steps {
		if i < 0 || i >= len(plan.Items) {
			platform.Error(w, 400, "Steps are the plan's step numbers, from 0")
			return
		}
		item := plan.Items[i]
		whole := in.EnvironmentID == "" && in.Project == "" && in.Container == ""
		if whole {
			added = append(added, Exclusion{Step: i, Reason: in.Reason, By: u.Username, At: m.now()})
			continue
		}
		for _, p := range item.Places {
			if in.EnvironmentID != "" && p.EnvironmentID != in.EnvironmentID {
				continue
			}
			x := Exclusion{Step: i, EnvironmentID: p.EnvironmentID, Environment: p.Environment, Project: in.Project, Reason: in.Reason, By: u.Username, At: m.now()}
			if in.Project != "" || in.Container != "" {
				for _, c := range p.Containers {
					if in.Container != "" && c != in.Container {
						continue
					}
					if in.Project != "" && m.containerProject(ctx, item, p.EnvironmentID, c) != in.Project {
						continue
					}
					x.Containers = append(x.Containers, c)
				}
				if len(x.Containers) == 0 {
					continue
				}
			}
			added = append(added, x)
		}
	}
	if len(added) == 0 {
		platform.Error(w, 400, "No step of the plan runs there")
		return
	}
	raw, _ := json.Marshal(append(plan.Exclusions, added...))
	tag, err := m.DB.Exec(ctx, `UPDATE vuln_plans SET exclusions=$2 WHERE id::text=$1 AND exclusions=$3 AND status<>'stale' AND archived_at IS NULL`, plan.ID, raw, mustJSON(plan.Exclusions))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The plan changed; load it again")
		return
	}
	m.refreshApprovalText(ctx, plan.ID)
	platform.Audit(m.DB, r, "vulnerability.plan.exclude", plan.ID, "success")
	m.writePlan(w, ctx, plan.ID)
}

// includePlan undoes a person's exclusion (by its position in the list).
// The plan then covers more than was approved, so it returns to draft and
// is reviewed or approved again; with noSelfApproval by someone else.
func (m *Module) includePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if !planActive(w, plan) {
		return
	}
	n, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || n < 0 || n >= len(plan.Exclusions) {
		platform.Error(w, 404, "Exclusion not found")
		return
	}
	if plan.Exclusions[n].Auto {
		if !m.stacksIncluded() {
			platform.Error(w, 409, product()+" does not redeploy Compose projects; update this one where it is managed, then scan again")
			return
		}
		platform.Error(w, 409, product()+" does not manage this Compose project; save it as a Stack and make the plan again, or substitute a Procedure for the step")
		return
	}
	if plan.Status == "stale" || plan.Auto != "" {
		platform.Error(w, 409, "Make the plan again; stale and automatic plans are not changed")
		return
	}
	var busy bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM vuln_runs WHERE plan_id::text=$1 AND status IN ('scheduled','queued','running'))`, plan.ID).Scan(&busy)
	if busy {
		platform.Error(w, 409, "A run of this plan is scheduled or running; cancel it first")
		return
	}
	rest := slices.Delete(slices.Clone(plan.Exclusions), n, n+1)
	raw, _ := json.Marshal(rest)
	tag, err := m.DB.Exec(ctx, `UPDATE vuln_plans SET exclusions=$2,included_by=$4,status='draft',approval_id=NULL,reviewed_by='',reviewed_at=NULL,review_note=''
 WHERE id::text=$1 AND exclusions=$3 AND status IN ('draft','pending','reviewed','rejected') AND archived_at IS NULL`, plan.ID, raw, mustJSON(plan.Exclusions), platform.CurrentUser(r).Username)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The plan changed; load it again")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.include", plan.ID, "success")
	m.writePlan(w, ctx, plan.ID)
}

// containerProject is a container's Compose project as the last scan saw
// it.
func (m *Module) containerProject(ctx context.Context, item PlanItem, environmentID, container string) string {
	artifacts := item.Artifacts
	if len(artifacts) == 0 {
		artifacts = []string{item.ArtifactID}
	}
	var project string
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(project,'') FROM vuln_links WHERE artifact_id::text=ANY($1) AND environment_id::text=$2 AND kind='container' AND resource=$3 LIMIT 1`,
		artifacts, environmentID, container).Scan(&project)
	return project
}

// refreshApprovalText keeps a waiting approval's description current.
func (m *Module) refreshApprovalText(ctx context.Context, planID string) {
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, planID))
	if err != nil || p.ApprovalID == "" || !m.hasTable(ctx, "approvals") {
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE approvals SET description=$2 WHERE id::text=$1 AND state='waiting'`, p.ApprovalID, approvalText(p))
}

func (m *Module) writePlan(w http.ResponseWriter, ctx context.Context, id string) {
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	platform.JSON(w, 200, p)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// exclusionLines describes a plan's exclusions for its approval.
func exclusionLines(p Plan) []string {
	out := []string{}
	for _, x := range p.Exclusions {
		where := "the whole step"
		switch {
		case x.EnvironmentID != "" && len(x.Containers) > 0:
			where = strings.Join(x.Containers, ", ") + " on " + x.Environment
		case x.EnvironmentID != "":
			where = x.Environment
		}
		who := "by " + x.By
		if x.Auto {
			who = "automatically"
		}
		out = append(out, fmt.Sprintf("Step %d excluded (%s), %s: %s", x.Step+1, where, who, x.Reason))
	}
	return out
}
