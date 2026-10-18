package vulnerabilities

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// PlanFilter chooses the findings a remediation plan covers.
type PlanFilter struct {
	Environment string   `json:"environment"`
	Artifact    string   `json:"artifact"`
	Priority    []string `json:"priority"`
	Severity    []string `json:"severity"`
	// Findings limits the plan to these findings, as Fix on a finding does.
	Findings []string `json:"findings,omitempty"`
}

// PlanFinding is a finding a plan item fixes.
type PlanFinding struct {
	ID        string `json:"id"`
	Advisory  string `json:"advisory"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"`
	Status    string `json:"status"`
	Bucket    string `json:"bucket"`
	KEV       bool   `json:"kev"`
}

// PlanItem is one remediation step. Actions:
//   - upgrade-packages: upgrade a server's packages (Command suggests how);
//   - update-image: deploy a fix candidate (CandidateID), a newer digest or
//     tag of the image that was pulled and scanned without these findings
//     (FixedImage, FixedArtifactID);
//   - use-fixed-image: deploy an image already scanned without these
//     findings (FixedArtifactID);
//   - rebuild: run a saved image build (BuildID) so it picks up the fixes;
//   - rebuild-image: rebuild or update the image or component;
//   - mitigated: a configuration mitigation recorded on the findings;
//   - no-fix: no fixed version exists; mitigate or accept the risk.
type PlanItem struct {
	Action          string `json:"action"`
	ArtifactID      string `json:"artifactId"`
	Kind            string `json:"kind"`
	Target          string `json:"target"`
	Detail          string `json:"detail"`
	Command         string `json:"command,omitempty"`
	BuildID         string `json:"buildId,omitempty"`
	BuildName       string `json:"buildName,omitempty"`
	FixedArtifactID string `json:"fixedArtifactId,omitempty"`
	FixedImage      string `json:"fixedImage,omitempty"`
	CandidateID     string `json:"candidateId,omitempty"`
	Change          string `json:"change,omitempty"`
	Risk            string `json:"risk,omitempty"`
	// Changes are what an update-image step does on each server; App and
	// Plugin are the release or version it applies; Artifacts are every
	// SBOM it fixes, when one app release fixes several images.
	Changes   []PlanChange     `json:"changes,omitempty"`
	App       *CandidateApp    `json:"app,omitempty"`
	Plugin    *CandidatePlugin `json:"plugin,omitempty"`
	Artifacts []string         `json:"artifacts,omitempty"`
	// Packages are what an install-packages step installs.
	Packages []PackageChange `json:"packages,omitempty"`
	// Inputs is a digest of what the step was planned from; a run skips it
	// as stale when that changed.
	Inputs   string        `json:"inputs,omitempty"`
	Findings []PlanFinding `json:"findings"`
}

// Plan is a remediation plan, reviewed by an administrator before use.
type Plan struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Filter     PlanFilter `json:"filter"`
	Items      []PlanItem `json:"items"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	ReviewedBy string     `json:"reviewedBy"`
	ReviewedAt *time.Time `json:"reviewedAt"`
	ReviewNote string     `json:"reviewNote"`
	// Version 2 plans have a summary; pending plans wait for ApprovalID in
	// Approvals; Auto names the policy rule that approved it; DryRun is the
	// last dry run.
	Version    int         `json:"version"`
	Summary    PlanSummary `json:"summary"`
	DryRun     *DryRun     `json:"dryRun"`
	ApprovalID string      `json:"approvalId"`
	Auto       string      `json:"auto"`
}

// PlanRequest generates a plan.
type PlanRequest struct {
	Name   string     `json:"name"`
	Filter PlanFilter `json:"filter"`
}

// PlanReview marks a plan reviewed.
type PlanReview struct {
	Note string `json:"note"`
}

// repository is an image name without its tag or digest.
func repository(name string) string {
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	return name
}

// upgradeCommand suggests the package manager command for a system.
func upgradeCommand(os string, packages []string) string {
	family := strings.ToLower(strings.Fields(os + " x")[0])
	list := strings.Join(packages, " ")
	switch family {
	case "debian", "ubuntu":
		return "apt-get update && apt-get install --only-upgrade " + list
	case "alpine", "wolfi", "chainguard":
		return "apk upgrade " + list
	case "redhat", "rocky", "alma", "centos", "fedora", "oracle", "amazon", "azurelinux", "cbl-mariner":
		return "dnf upgrade " + list
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "sles", "slem":
		return "zypper update " + list
	}
	return ""
}

type planArtifact struct {
	id, kind, name, os string
	created            time.Time
	findings           []PlanFinding
	notes              map[string]string
}

func (m *Module) generatePlan(ctx context.Context, filter PlanFilter) ([]PlanItem, error) {
	if filter.Findings == nil {
		filter.Findings = []string{}
	}
	if filter.Priority == nil {
		filter.Priority = []string{}
	}
	if filter.Severity == nil {
		filter.Severity = []string{}
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.kind,a.name,a.os,a.created_at,f.id::text,f.advisory,f.package,f.installed,f.fixed,f.status,f.bucket,f.kev,COALESCE(x.kind,''),
 COALESCE(x.mitigation || ', residual risk ' || x.residual_risk || ', until ' || to_char(x.expires_at,'YYYY-MM-DD') || ': ' || x.justification,'')
 FROM vuln_findings f JOIN vuln_artifacts a ON a.id=f.artifact_id LEFT JOIN vuln_exceptions x ON x.id=f.exception_id
 WHERE f.resolved_at IS NULL AND (f.exception_id IS NULL OR x.kind='mitigate') AND NOT f.disputed
 AND ($1='' OR EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id AND l.environment_id::text=$1)) AND ($2='' OR a.id::text=$2)
 AND (cardinality($3::text[])=0 OR f.bucket=ANY($3)) AND (cardinality($4::text[])=0 OR f.severity=ANY($4))
 AND (cardinality($5::text[])=0 OR f.id::text=ANY($5))
 ORDER BY a.kind,a.name,f.priority DESC,f.advisory`, filter.Environment, filter.Artifact, filter.Priority, filter.Severity, filter.Findings)
	if err != nil {
		return nil, err
	}
	artifacts := []*planArtifact{}
	byID := map[string]*planArtifact{}
	mitigations := map[string]map[string]string{}
	for rows.Next() {
		var a planArtifact
		var f PlanFinding
		var exceptionKind, note string
		if err = rows.Scan(&a.id, &a.kind, &a.name, &a.os, &a.created, &f.ID, &f.Advisory, &f.Package, &f.Installed, &f.Fixed, &f.Status, &f.Bucket, &f.KEV, &exceptionKind, &note); err != nil {
			rows.Close()
			return nil, err
		}
		p := byID[a.id]
		if p == nil {
			p = &a
			byID[a.id] = p
			artifacts = append(artifacts, p)
		}
		if exceptionKind == "mitigate" {
			if mitigations[a.id] == nil {
				mitigations[a.id] = map[string]string{}
			}
			mitigations[a.id][f.ID] = note
		}
		p.findings = append(p.findings, f)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// Other scanned images of the same repositories, newest first, with the
	// advisories still open in them.
	type candidate struct {
		id, name string
		created  time.Time
		open     map[string]bool
	}
	candidates := map[string][]candidate{}
	crow, err := m.DB.Query(ctx, `SELECT a.id::text,a.name,a.created_at,COALESCE(array_agg(f.advisory || ' ' || f.package) FILTER (WHERE f.id IS NOT NULL),'{}')
 FROM vuln_artifacts a LEFT JOIN vuln_findings f ON f.artifact_id=a.id AND f.resolved_at IS NULL
 WHERE a.kind='image' AND EXISTS(SELECT 1 FROM vuln_scans s WHERE s.artifact_id=a.id AND s.status IN ('supported','eosl')) GROUP BY a.id ORDER BY a.created_at DESC`)
	if err != nil {
		return nil, err
	}
	for crow.Next() {
		var c candidate
		var open []string
		if err = crow.Scan(&c.id, &c.name, &c.created, &open); err != nil {
			crow.Close()
			return nil, err
		}
		c.open = map[string]bool{}
		for _, o := range open {
			c.open[o] = true
		}
		candidates[repository(c.name)] = append(candidates[repository(c.name)], c)
	}
	crow.Close()
	builds := map[string][2]string{}
	var hasBuilds bool
	if err = m.DB.QueryRow(ctx, `SELECT to_regclass('builds') IS NOT NULL`).Scan(&hasBuilds); err == nil && hasBuilds {
		brow, err := m.DB.Query(ctx, `SELECT id::text,name,image FROM builds ORDER BY name`)
		if err != nil {
			return nil, err
		}
		for brow.Next() {
			var id, name, image string
			if err = brow.Scan(&id, &name, &image); err != nil {
				brow.Close()
				return nil, err
			}
			if _, ok := builds[repository(image)]; !ok && image != "" {
				builds[repository(image)] = [2]string{id, name}
			}
		}
		brow.Close()
	}
	ids := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		ids = append(ids, a.id)
	}
	updates, err := m.bestCandidates(ctx, ids, filter.Environment)
	if err != nil {
		return nil, err
	}
	items := []PlanItem{}
	for _, a := range artifacts {
		fixable, unfixed, mitigated := []PlanFinding{}, []PlanFinding{}, []PlanFinding{}
		// A server's checked packages: install what clears findings; what
		// the repositories have no fix for is said so.
		if a.kind == "host" {
			item, rest, err := m.hostPlan(ctx, a)
			if err != nil {
				return nil, err
			}
			if item != nil {
				items = append(items, *item)
			}
			a.findings = rest
			if none := m.noPackage(ctx, a); none != nil {
				items = append(items, *none)
			}
		}
		// A checked update clears what it verifiably clears, fix or not.
		if u, ok := updates[a.id]; ok {
			item := PlanItem{ArtifactID: a.id, Kind: a.kind, Target: a.name, Action: "update-image", CandidateID: u.id, FixedImage: u.reference, FixedArtifactID: u.artifact,
				Change: u.change, Risk: u.risk, Findings: []PlanFinding{}}
			rest := []PlanFinding{}
			for _, f := range a.findings {
				if u.clears[f.ID] && mitigations[a.id][f.ID] == "" {
					item.Findings = append(item.Findings, f)
				} else {
					rest = append(rest, f)
				}
			}
			if len(item.Findings) > 0 {
				item.App, item.Plugin, item.Artifacts = u.app, u.plugin, []string{a.id}
				switch {
				case u.app != nil:
					item.Target = u.app.Label + " (" + u.app.Project + ")"
					item.Detail = fmt.Sprintf("Update %s from %s to %s: its images were pulled and scanned, and no longer have these %d findings", u.app.Label, u.app.Current, u.app.Version, len(item.Findings))
				case u.plugin != nil:
					item.Detail = fmt.Sprintf("Update the %s plugin from %s to %s, which runs %s: it was pulled and scanned, and no longer has these %d findings", u.plugin.Name, u.plugin.Current, u.plugin.Version, u.reference, len(item.Findings))
				default:
					item.Detail = fmt.Sprintf("Update to %s (%s): it was pulled and scanned, and no longer has these %d findings", u.reference, changeLabel[u.change], len(item.Findings))
				}
				if u.introduces > 0 {
					item.Detail += fmt.Sprintf("; it has %d others the current image does not", u.introduces)
				}
				item.Changes = m.planChanges(ctx, u)
				manual := 0
				for _, c := range item.Changes {
					if c.Kind == "manual" {
						manual++
					}
				}
				if manual == len(item.Changes) {
					item.Action = "manual-update"
				}
				// One app release fixes all its images in one step.
				merged := false
				for i := range items {
					if o := &items[i]; u.app != nil && o.App != nil && o.Action == item.Action && o.App.Plugin == u.app.Plugin && o.App.App == u.app.App && o.App.Project == u.app.Project && o.App.Version == u.app.Version {
						o.Findings = append(o.Findings, item.Findings...)
						o.Artifacts = append(o.Artifacts, a.id)
						o.Detail = fmt.Sprintf("Update %s from %s to %s: its images were pulled and scanned, and no longer have these %d findings", u.app.Label, u.app.Current, u.app.Version, len(o.Findings))
						merged = true
					}
				}
				if !merged {
					items = append(items, item)
				}
				a.findings = rest
			}
		}
		for _, f := range a.findings {
			switch {
			case mitigations[a.id][f.ID] != "":
				mitigated = append(mitigated, f)
			case f.Fixed == "":
				unfixed = append(unfixed, f)
			default:
				fixable = append(fixable, f)
			}
		}
		base := PlanItem{ArtifactID: a.id, Kind: a.kind, Target: a.name}
		if len(fixable) > 0 {
			item := base
			item.Findings = fixable
			packages := []string{}
			upgrades := []string{}
			for _, f := range fixable {
				if !slices.Contains(packages, f.Package) {
					packages = append(packages, f.Package)
					upgrades = append(upgrades, f.Package+" "+f.Installed+" → "+f.Fixed)
				}
			}
			switch a.kind {
			case "host":
				item.Action = "upgrade-packages"
				item.Detail = fmt.Sprintf("Upgrade %d packages on %s to their fixed versions: %s", len(packages), a.name, strings.Join(upgrades, ", "))
				item.Command = upgradeCommand(a.os, packages)
			case "image":
				repo := repository(a.name)
				for _, c := range candidates[repo] {
					if c.id == a.id || !c.created.After(a.created) {
						continue
					}
					clean := true
					for _, f := range fixable {
						if c.open[f.Advisory+" "+f.Package] {
							clean = false
							break
						}
					}
					if clean {
						item.Action, item.FixedArtifactID, item.FixedImage = "use-fixed-image", c.id, c.name
						item.Detail = fmt.Sprintf("%s (scanned) no longer has these %d findings; deploy it instead of %s", c.name, len(fixable), a.name)
						break
					}
				}
				if item.Action == "" {
					if b, ok := builds[repo]; ok {
						item.Action, item.BuildID, item.BuildName = "rebuild", b[0], b[1]
						item.Detail = fmt.Sprintf("Run the build %s again with an updated base image so it picks up: %s", b[1], strings.Join(upgrades, ", "))
					} else {
						item.Action = "rebuild-image"
						item.Detail = fmt.Sprintf("Rebuild or update %s (newer base image or packages): %s", a.name, strings.Join(upgrades, ", "))
					}
				}
			default:
				item.Action = "rebuild-image"
				item.Detail = fmt.Sprintf("Update the components of %s: %s", a.name, strings.Join(upgrades, ", "))
			}
			items = append(items, item)
		}
		if len(mitigated) > 0 {
			item := base
			item.Action, item.Findings = "mitigated", mitigated
			notes := []string{}
			for _, f := range mitigated {
				if n := mitigations[a.id][f.ID]; !slices.Contains(notes, n) {
					notes = append(notes, n)
				}
			}
			item.Detail = "Compensating mitigation, not a fix: " + strings.Join(notes, "; ")
			items = append(items, item)
		}
		if len(unfixed) > 0 {
			item := base
			item.Action, item.Findings = "no-fix", unfixed
			statuses := []string{}
			for _, f := range unfixed {
				if s := label(f.Status); !slices.Contains(statuses, s) {
					statuses = append(statuses, s)
				}
			}
			sort.Strings(statuses)
			item.Detail = fmt.Sprintf("No fixed version exists (%s). Mitigate by configuration and record it, or request a risk acceptance", strings.Join(statuses, ", "))
			items = append(items, item)
		}
	}
	return items, nil
}

const planColumns = `id::text,name,status,filter,items,created_by,created_at,reviewed_by,reviewed_at,review_note,version,summary,dry_run,COALESCE(approval_id::text,''),auto`

func scanPlan(row pgx.Row) (Plan, error) {
	var p Plan
	var filter, items, summary, dry []byte
	err := row.Scan(&p.ID, &p.Name, &p.Status, &filter, &items, &p.CreatedBy, &p.CreatedAt, &p.ReviewedBy, &p.ReviewedAt, &p.ReviewNote, &p.Version, &summary, &dry, &p.ApprovalID, &p.Auto)
	_ = json.Unmarshal(filter, &p.Filter)
	_ = json.Unmarshal(items, &p.Items)
	_ = json.Unmarshal(summary, &p.Summary)
	if len(dry) > 0 {
		_ = json.Unmarshal(dry, &p.DryRun)
	}
	return p, err
}

func (m *Module) plans(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+planColumns+` FROM vuln_plans WHERE $1 OR filter->>'environment'=ANY($2) ORDER BY created_at DESC LIMIT 100`, sc.all, sc.envs)
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	defer rows.Close()
	out := []Plan{}
	for rows.Next() {
		p, err := scanPlan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load plans")
			return
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	p, err := scanPlan(m.DB.QueryRow(r.Context(), `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")))
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	if err != nil || !(sc.all || sc.environment(p.Filter.Environment)) {
		platform.Error(w, 404, "Plan not found")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) createPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in PlanRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		platform.Error(w, 400, "Name the plan, up to 120 characters")
		return
	}
	for _, b := range in.Filter.Priority {
		if !slices.Contains(Buckets, b) {
			platform.Error(w, 400, "Priorities are P1 to P4")
			return
		}
	}
	if in.Filter.Priority == nil {
		in.Filter.Priority = []string{}
	}
	if in.Filter.Severity == nil {
		in.Filter.Severity = []string{}
	}
	if sc, ok := m.requestScope(w, r); !ok {
		return
	} else if !sc.all && !sc.environment(in.Filter.Environment) {
		platform.Error(w, 403, "Choose one of the servers you may see")
		return
	}
	items, err := m.generatePlan(r.Context(), in.Filter)
	if err != nil {
		platform.Error(w, 500, "Could not generate the plan")
		return
	}
	if len(items) == 0 {
		platform.Error(w, 400, "No open finding matches; there is nothing to plan")
		return
	}
	for i := range items {
		items[i].Inputs = m.itemInputs(r.Context(), items[i])
	}
	filter, _ := json.Marshal(in.Filter)
	raw, _ := json.Marshal(items)
	summary, _ := json.Marshal(summarize(items))
	id := platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO vuln_plans(id,name,filter,items,created_by,version,summary) VALUES($1,$2,$3,$4,$5,2,$6)`, id, in.Name, filter, raw, platform.CurrentUser(r).Username, summary); err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.create", id, "success")
	p, err := scanPlan(m.DB.QueryRow(r.Context(), `SELECT `+planColumns+` FROM vuln_plans WHERE id=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) reviewPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PlanReview
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Note) > 2000 {
		platform.Error(w, 400, "Notes are limited to 2000 characters")
		return
	}
	if g, err := m.governance(r.Context()); err == nil && g.Patching.Approval.Mode == "approvals" {
		platform.Error(w, 409, "Plans are approved in Approvals; request an approval instead")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE vuln_plans SET status='reviewed',reviewed_by=$2,reviewed_at=now(),review_note=$3 WHERE id::text=$1 AND status IN ('draft','rejected')`,
		r.PathValue("id"), platform.CurrentUser(r).Username, strings.TrimSpace(in.Note))
	if err != nil {
		platform.Error(w, 500, "Could not review the plan")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The plan was reviewed already or deleted")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.review", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) removePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM vuln_plans WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Plan not found")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

var changeLabel = map[string]string{"digest": "the same tag, rebuilt", "patch": "a patch release", "minor": "a minor release", "major": "a major release"}

type bestUpdate struct {
	id, reference, artifact, change, risk, source string
	clears                                        map[string]bool
	introduces                                    int
	app                                           *CandidateApp
	plugin                                        *CandidatePlugin
	// rows are the candidate on each server it was checked on.
	rows []Candidate
}

// bestCandidates picks, for each SBOM, the checked update that clears the
// most findings on every server it was checked on, at the lowest risk.
func (m *Module) bestCandidates(ctx context.Context, artifacts []string, environment string) (map[string]bestUpdate, error) {
	list, err := m.loadCandidates(ctx, `c.state='checked' AND c.subject_kind='image' AND c.artifact_id::text=ANY($1) AND ($2='' OR c.environment_id::text=$2)`, artifacts, environment)
	if err != nil {
		return nil, err
	}
	type group struct {
		bestUpdate
		ok bool
	}
	groups := map[string]map[string]*group{}
	order := []string{}
	for _, c := range list {
		if groups[c.ArtifactID] == nil {
			groups[c.ArtifactID] = map[string]*group{}
		}
		g := groups[c.ArtifactID][c.Candidate]
		clears := map[string]bool{}
		for _, v := range c.Verdicts {
			if v.Verdict == "clears" {
				clears[v.FindingID] = true
			}
		}
		if g == nil {
			g = &group{bestUpdate{c.ID, c.Detail.Reference, c.CandidateArtifactID, c.Detail.Change, c.Risk, c.Source, clears, len(c.Detail.Introduces), c.Detail.App, c.Detail.Plugin, nil}, true}
			groups[c.ArtifactID][c.Candidate] = g
			order = append(order, c.ArtifactID+"\x00"+c.Candidate)
		} else {
			// On several servers, only what it clears on all of them.
			for id := range g.clears {
				if !clears[id] {
					delete(g.clears, id)
				}
			}
			if rank := riskRank[c.Risk]; rank > riskRank[g.risk] {
				g.risk = c.Risk
			}
		}
		g.rows = append(g.rows, c)
	}
	out := map[string]bestUpdate{}
	for _, key := range order {
		artifact, reference, _ := strings.Cut(key, "\x00")
		g := groups[artifact][reference]
		if !g.ok || len(g.clears) == 0 {
			continue
		}
		b, ok := out[artifact]
		same := ok && len(g.clears) == len(b.clears)
		// Among equal app releases, the newest, so all of an app's images move together.
		newer := same && g.risk == b.risk && g.app != nil && b.app != nil && compareVersions(g.app.Version, b.app.Version) > 0
		if !ok || len(g.clears) > len(b.clears) || (same && riskRank[g.risk] < riskRank[b.risk]) || newer {
			out[artifact] = g.bestUpdate
		}
	}
	return out, nil
}

var riskRank = map[string]int{"low": 0, "medium": 1, "high": 2}
