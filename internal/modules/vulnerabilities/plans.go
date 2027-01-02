package vulnerabilities

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strconv"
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
	// fixState is the finding's, when it is planned.
	fixState string
}

// PlanItem is one remediation step. Actions:
//   - upgrade-packages: upgrade a server's packages (Command suggests how);
//   - install-packages: install the versions a server's package manager
//     offers that the fix check found to clear the findings (Packages);
//   - kernel-upgrade: on apt, install the kernel metapackages (Packages)
//     that bring the next kernel for findings on versioned kernel
//     packages, then restart as the restart policy allows;
//   - update-image: deploy a fix candidate (CandidateID), a newer digest or
//     tag of the image that was pulled and scanned without these findings
//     (FixedImage, FixedArtifactID);
//   - use-fixed-image: deploy an image already scanned without these
//     findings (FixedArtifactID);
//   - rebuild: run a saved image build (BuildID) so it picks up the fixes;
//   - rebuild-image: rebuild or update the image or component;
//   - waiting-upstream: a pulled image whose fixed versions no newer image
//     of it has yet (checked for, or a step that changed nothing);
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
	// SBOM it fixes, when one app release fixes several images or a tag
	// runs as several images.
	Changes   []PlanChange     `json:"changes,omitempty"`
	App       *CandidateApp    `json:"app,omitempty"`
	Plugin    *CandidatePlugin `json:"plugin,omitempty"`
	Artifacts []string         `json:"artifacts,omitempty"`
	// Packages are what an install-packages or kernel-upgrade step
	// installs.
	Packages []PackageChange `json:"packages,omitempty"`
	// Inputs is a digest of what the step was planned from; a run skips it
	// as stale when that changed.
	Inputs string `json:"inputs,omitempty"`
	// Places are the servers and containers the step was planned for, and
	// approved with: a run changes only these, and is stale when the step's
	// images run anywhere else in the plan's scope. Plans made before they
	// were recorded have none (null) and are stale.
	Places   []PlanPlace   `json:"places"`
	Findings []PlanFinding `json:"findings"`
}

// PlanPlace is a server a step changes, with the containers on it that run
// the step's images (none for a server's packages).
type PlanPlace struct {
	EnvironmentID string   `json:"environmentId"`
	Environment   string   `json:"environment"`
	Containers    []string `json:"containers"`
	// projects are the containers' Compose projects, where the scan saw one.
	projects map[string]string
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
	// Procedures (step numbers from 0 to Procedures run instead) and
	// Override (the reason to run outside the maintenance windows) are part
	// of what is approved: AmendedBy set them, which returns the plan to
	// draft, and with NoSelfApproval someone else approves them.
	Procedures map[string]string `json:"procedures"`
	Override   string            `json:"override"`
	AmendedBy  string            `json:"amendedBy"`
	// Archived plans are hidden from the list and do not change or run
	// until restored; ArchivedBy is "system" when retention archived it.
	ArchivedAt *time.Time `json:"archivedAt"`
	ArchivedBy string     `json:"archivedBy"`
	// Exclusions keep steps, or servers and containers of them, from
	// running; IncludedBy undid one last, which needs a new approval.
	Exclusions []Exclusion `json:"exclusions"`
	IncludedBy string      `json:"includedBy"`
	// LastRun is the plan's latest run, in lists.
	LastRun *PlanRun `json:"lastRun,omitempty"`
}

// PlanRun is the status and times of a plan's latest run.
type PlanRun struct {
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt"`
}

// PlanAmendment sets a plan's Procedure substitutions and override reason.
type PlanAmendment struct {
	Procedures map[string]string `json:"procedures"`
	Override   string            `json:"override"`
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

// upgradeList lists findings' packages once each, as "package installed →
// fixed" with the highest fixed version any of them needs.
func upgradeList(findings []PlanFinding) []string {
	keys, fixed, name := highestFixes(findings)
	out := []string{}
	for _, k := range keys {
		out = append(out, name[k][0]+" "+name[k][1]+" → "+fixed[k])
	}
	return out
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
	// identity is an image's ID.
	id, kind, name, identity, os string
	// pulled images came from a registry: they have repository digests.
	pulled   bool
	created  time.Time
	findings []PlanFinding
	notes    map[string]string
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
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,a.kind,a.name,a.identity,a.os,jsonb_array_length(a.digests)>0,a.created_at,f.id::text,f.advisory,f.package,f.installed,f.fixed,f.status,f.bucket,f.kev,f.fix_state,COALESCE(x.kind,''),
 COALESCE(x.mitigation || ', residual risk ' || x.residual_risk || ', until ' || to_char(x.expires_at,'YYYY-MM-DD') || ': ' || x.justification,'')
 FROM vuln_findings f JOIN vuln_artifacts a ON a.id=f.artifact_id LEFT JOIN vuln_exceptions x ON x.id=f.exception_id
 WHERE f.resolved_at IS NULL AND (f.exception_id IS NULL OR x.kind='mitigate') AND NOT f.disputed
 AND (a.kind<>'image' OR EXISTS(SELECT 1 FROM vuln_links l WHERE l.artifact_id=a.id))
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
		if err = rows.Scan(&a.id, &a.kind, &a.name, &a.identity, &a.os, &a.pulled, &a.created, &f.ID, &f.Advisory, &f.Package, &f.Installed, &f.Fixed, &f.Status, &f.Bucket, &f.KEV, &f.fixState, &exceptionKind, &note); err != nil {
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
	// Saved builds are rebuilt only where the edition runs Builds.
	if err = m.DB.QueryRow(ctx, `SELECT to_regclass('builds') IS NOT NULL`).Scan(&hasBuilds); err == nil && hasBuilds && m.serves("builds") {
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
			kernel, rest, err := m.kernelPlan(ctx, a)
			if err != nil {
				return nil, err
			}
			if kernel != nil {
				items = append(items, *kernel)
			}
			a.findings = rest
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
		// Versioned kernel packages that no fix check covered: their fix ships
		// under a new name, so upgrading them installs nothing. A step of
		// their own upgrades the kernel metapackages installed on the server.
		if a.kind == "host" {
			var kernel *PlanItem
			kernel, fixable = kernelStep(base, a.os, fixable)
			if kernel != nil {
				items = append(items, *kernel)
			}
		}
		if len(fixable) > 0 {
			item := base
			item.Findings = fixable
			packages := []string{}
			upgrades := upgradeList(fixable)
			for _, f := range fixable {
				if !slices.Contains(packages, f.Package) {
					packages = append(packages, f.Package)
				}
			}
			switch a.kind {
			case "host":
				item.Action = "upgrade-packages"
				item.Detail = fmt.Sprintf("Upgrade %d packages on %s to their fixed versions: %s", len(packages), a.name, strings.Join(upgrades, ", "))
				item.Command = upgradeCommand(a.os, packages)
				if strings.HasPrefix(a.os, "Windows") {
					// Windows Update and the programs' own updates are run from
					// the computer's page, with plans of their own.
					item.Action, item.Command = "manual-update", ""
					item.Detail = fmt.Sprintf("Install the waiting updates of %s from its page in Devices, and update its programs: %s", a.name, strings.Join(upgrades, ", "))
				}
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
			// Pulling a published image again only helps once its publisher
			// has a fixed one. Findings checked for one without finding it
			// wait on upstream rather than being a step to run.
			if item.Action == "rebuild-image" && a.kind == "image" && a.pulled {
				waiting, rest := []PlanFinding{}, []PlanFinding{}
				for _, f := range item.Findings {
					if f.fixState == "no-candidate" || f.fixState == "update-insufficient" {
						waiting = append(waiting, f)
					} else {
						rest = append(rest, f)
					}
				}
				if len(waiting) > 0 {
					w := base
					w.Action, w.Findings = "waiting-upstream", waiting
					w.Detail = fmt.Sprintf("Waiting on upstream: no newer image of %s with the fix is published yet, so pulling it again changes nothing (%s). Fixes are checked for again; mitigate meanwhile, or ask the publisher", a.name, strings.Join(upgradeList(waiting), ", "))
					items = append(items, w)
				}
				item.Findings = rest
				item.Detail = fmt.Sprintf("Rebuild or update %s (newer base image or packages): %s", a.name, strings.Join(upgradeList(rest), ", "))
			}
			if len(item.Findings) > 0 {
				items = append(items, item)
			}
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
	return mergeTags(items, byID), nil
}

// mergeTags makes one step of a tag's rebuild-image or waiting-upstream
// items. Plans group findings by image ID, so a tag that runs as several
// images (another digest on another server or container, as when one was
// pulled later) had a step each, which pull and redeploy the same tag.
func mergeTags(items []PlanItem, artifacts map[string]*planArtifact) []PlanItem {
	out := []PlanItem{}
	for _, item := range items {
		i := slices.IndexFunc(out, func(o PlanItem) bool {
			return o.Kind == "image" && o.Action == item.Action && o.Target == item.Target && (o.Action == "rebuild-image" || o.Action == "waiting-upstream")
		})
		if item.Kind != "image" || i < 0 {
			out = append(out, item)
			continue
		}
		o := &out[i]
		if len(o.Artifacts) == 0 {
			o.Artifacts = []string{o.ArtifactID}
		}
		o.Artifacts = append(o.Artifacts, item.ArtifactID)
		o.Findings = append(o.Findings, item.Findings...)
		images := []string{}
		for _, id := range o.Artifacts {
			if a := artifacts[id]; a != nil {
				images = append(images, short(a.identity))
			}
		}
		runs := fmt.Sprintf("; %s runs as %d images (%s) on different servers or containers, which this one step covers", o.Target, len(images), strings.Join(images, ", "))
		if o.Action == "waiting-upstream" {
			o.Detail = fmt.Sprintf("Waiting on upstream: no newer image of %s with the fix is published yet, so pulling it again changes nothing (%s). Fixes are checked for again; mitigate meanwhile, or ask the publisher%s", o.Target, strings.Join(upgradeList(o.Findings), ", "), runs)
		} else {
			o.Detail = fmt.Sprintf("Rebuild or update %s (newer base image or packages): %s%s", o.Target, strings.Join(upgradeList(o.Findings), ", "), runs)
		}
	}
	return out
}

const planColumns = `id::text,name,status,filter,items,created_by,created_at,reviewed_by,reviewed_at,review_note,version,summary,dry_run,COALESCE(approval_id::text,''),auto,procedures,override,amended_by,
 archived_at,archived_by,exclusions,included_by`

func scanPlan(row pgx.Row, extra ...any) (Plan, error) {
	var p Plan
	var filter, items, summary, dry, procedures, exclusions []byte
	err := row.Scan(append([]any{&p.ID, &p.Name, &p.Status, &filter, &items, &p.CreatedBy, &p.CreatedAt, &p.ReviewedBy, &p.ReviewedAt, &p.ReviewNote, &p.Version, &summary, &dry, &p.ApprovalID, &p.Auto,
		&procedures, &p.Override, &p.AmendedBy, &p.ArchivedAt, &p.ArchivedBy, &exclusions, &p.IncludedBy}, extra...)...)
	_ = json.Unmarshal(filter, &p.Filter)
	_ = json.Unmarshal(items, &p.Items)
	_ = json.Unmarshal(summary, &p.Summary)
	p.Procedures = map[string]string{}
	_ = json.Unmarshal(procedures, &p.Procedures)
	p.Exclusions = []Exclusion{}
	_ = json.Unmarshal(exclusions, &p.Exclusions)
	if p.Exclusions == nil {
		p.Exclusions = []Exclusion{}
	}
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
	// Archived plans are listed apart, with ?archived=true.
	archived := r.URL.Query().Get("archived") == "true"
	rows, err := m.DB.Query(r.Context(), `SELECT `+planColumns+`,l.run_status,l.run_created,l.run_finished FROM vuln_plans
 LEFT JOIN LATERAL (SELECT status AS run_status,created_at AS run_created,finished_at AS run_finished FROM vuln_runs WHERE plan_id=vuln_plans.id ORDER BY created_at DESC LIMIT 1) l ON true
 WHERE ($1 OR filter->>'environment'=ANY($2)) AND (archived_at IS NOT NULL)=$3 ORDER BY created_at DESC LIMIT 500`, sc.all, sc.envs, archived)
	if err != nil {
		platform.Error(w, 500, "Could not load plans")
		return
	}
	defer rows.Close()
	out := []Plan{}
	for rows.Next() {
		var status *string
		var created, finished *time.Time
		p, err := scanPlan(rows, &status, &created, &finished)
		if err != nil {
			platform.Error(w, 500, "Could not load plans")
			return
		}
		if status != nil {
			p.LastRun = &PlanRun{Status: *status, CreatedAt: *created, FinishedAt: finished}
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
	if err = m.pinPlaces(r.Context(), items, in.Filter.Environment); err != nil {
		platform.Error(w, 500, "Could not generate the plan")
		return
	}
	filter, _ := json.Marshal(in.Filter)
	raw, _ := json.Marshal(items)
	summary, _ := json.Marshal(summarize(items))
	excluded, _ := json.Marshal(m.autoExclusions(r.Context(), items, platform.CurrentUser(r).Username))
	id := platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO vuln_plans(id,name,filter,items,created_by,version,summary,exclusions) VALUES($1,$2,$3,$4,$5,2,$6,$7)`, id, in.Name, filter, raw, platform.CurrentUser(r).Username, summary, excluded); err != nil {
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
	g, err := m.governance(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	if g.Patching.Approval.Mode == "approvals" {
		platform.Error(w, 409, "Plans are approved in Approvals; request an approval instead")
		return
	}
	u := platform.CurrentUser(r)
	// Four eyes: whoever set an override or substitutions does not approve
	// them.
	fourEyes := ""
	if g.Patching.Approval.NoSelfApproval {
		fourEyes = u.Username
	}
	tag, err := m.DB.Exec(r.Context(), `UPDATE vuln_plans SET status='reviewed',reviewed_by=$2,reviewed_at=now(),review_note=$3,included_by='' WHERE id::text=$1 AND status IN ('draft','rejected') AND archived_at IS NULL
 AND ($4='' OR amended_by<>$4 OR (override='' AND procedures='{}'::jsonb)) AND ($4='' OR included_by<>$4)`,
		r.PathValue("id"), u.Username, strings.TrimSpace(in.Note), fourEyes)
	if err != nil {
		platform.Error(w, 500, "Could not review the plan")
		return
	}
	if tag.RowsAffected() == 0 {
		if p, err := scanPlan(m.DB.QueryRow(r.Context(), `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id"))); err == nil && fourEyes != "" && (p.Status == "draft" || p.Status == "rejected") {
			if p.AmendedBy == u.Username && (p.Override != "" || len(p.Procedures) > 0) {
				platform.Error(w, 409, "You set this plan's override or Procedure substitutions; another administrator reviews them")
				return
			}
			if p.IncludedBy == u.Username {
				platform.Error(w, 409, "You added an excluded step back to this plan; another administrator reviews it")
				return
			}
		}
		platform.Error(w, 409, "The plan was reviewed already, archived or deleted")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.review", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// amendPlan sets a plan's Procedure substitutions and override reason.
// They are part of what is approved, so the plan returns to draft and is
// reviewed or approved again.
func (m *Module) amendPlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PlanAmendment
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	in.Override = strings.TrimSpace(in.Override)
	if len(in.Override) > 500 {
		platform.Error(w, 400, "Override reasons are limited to 500 characters")
		return
	}
	// Standalone editions run their own fixes only; clearing the
	// substitutions of a plan the full WeManageIt made is allowed.
	if len(in.Procedures) > 0 && !m.fullFixes() {
		platform.Error(w, 400, procedureNotIncluded())
		return
	}
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if !planActive(w, plan) {
		return
	}
	if plan.Status == "stale" || plan.Auto != "" {
		platform.Error(w, 409, "Make the plan again; stale and automatic plans are not changed")
		return
	}
	if in.Procedures == nil {
		in.Procedures = map[string]string{}
	}
	for step, procedure := range in.Procedures {
		var ok bool
		i, err := strconv.Atoi(step)
		if err != nil || i < 0 || i >= len(plan.Items) || strconv.Itoa(i) != step ||
			m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE id::text=$1)`, procedure).Scan(&ok) != nil || !ok {
			platform.Error(w, 400, "Procedures map the plan's step numbers (from 0) to existing Procedures")
			return
		}
	}
	procedures, _ := json.Marshal(in.Procedures)
	tag, err := m.DB.Exec(ctx, `UPDATE vuln_plans SET procedures=$2,override=$3,amended_by=$4,status='draft',approval_id=NULL,reviewed_by='',reviewed_at=NULL,review_note=''
 WHERE id::text=$1 AND status IN ('draft','pending','reviewed','rejected')`, plan.ID, procedures, in.Override, platform.CurrentUser(r).Username)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The plan changed; load it again")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.amend", plan.ID, "success")
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, plan.ID))
	if err != nil {
		platform.Error(w, 500, "Could not load the plan")
		return
	}
	platform.JSON(w, 200, p)
}

// pinPlaces records, on each step, the servers and containers in scope (one
// server, or every server when empty) that run its images now, and then
// what it was planned from.
func (m *Module) pinPlaces(ctx context.Context, items []PlanItem, scope string) error {
	for i := range items {
		places, err := m.currentPlaces(ctx, items[i], scope)
		if err != nil {
			return err
		}
		items[i].Places = places
		if items[i].Action == "rebuild-image" {
			if git := m.gitStacks(ctx, places); len(git) > 0 {
				items[i].Detail += fmt.Sprintf(". Redeploying %s writes the tracked files of its Git commit over the Git checkout on the Server: changes made there to those files are lost", strings.Join(git, ", "))
			}
		}
		items[i].Inputs = m.itemInputs(ctx, items[i])
	}
	return nil
}

// gitStacks names the saved Stacks among places' Compose projects that Git
// owns: their deploys rewrite the checkout's tracked files.
func (m *Module) gitStacks(ctx context.Context, places []PlanPlace) []string {
	out := []string{}
	if m.Stack == nil {
		return out
	}
	for _, p := range places {
		seen := []string{}
		for _, project := range p.projects {
			if project == "" || slices.Contains(seen, project) {
				continue
			}
			seen = append(seen, project)
			if sf, err := m.Stack(ctx, p.EnvironmentID, project); err == nil && sf.Owner != nil {
				out = append(out, project+" on "+p.Environment)
			}
		}
	}
	slices.Sort(out)
	return out
}

// currentPlaces lists the servers in scope that run a step's images now:
// for images, with the containers that use them.
func (m *Module) currentPlaces(ctx context.Context, item PlanItem, scope string) ([]PlanPlace, error) {
	artifacts := item.Artifacts
	if len(artifacts) == 0 {
		artifacts = []string{item.ArtifactID}
	}
	rows, err := m.DB.Query(ctx, `SELECT l.environment_id::text,e.name,l.kind,l.resource,COALESCE(l.project,'') FROM vuln_links l JOIN environments e ON e.id=l.environment_id
 WHERE l.artifact_id::text=ANY($1) AND ($2='' OR l.environment_id::text=$2) ORDER BY e.name,l.environment_id,l.resource`, artifacts, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanPlace{}
	for rows.Next() {
		var env, name, kind, resource, project string
		if err = rows.Scan(&env, &name, &kind, &resource, &project); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].EnvironmentID != env {
			out = append(out, PlanPlace{EnvironmentID: env, Environment: name, Containers: []string{}, projects: map[string]string{}})
		}
		p := &out[len(out)-1]
		if kind == "container" && !slices.Contains(p.Containers, resource) {
			p.Containers = append(p.Containers, resource)
			p.projects[resource] = project
		}
	}
	return out, rows.Err()
}

// composeService is a Compose container's service, from its name:
// <project>-<service>-<n> (Compose v2) or <project>_<service>_<n> (v1);
// "" when the name is not one of these.
func composeService(name, project string) string {
	rest, ok := strings.CutPrefix(name, project)
	if !ok || project == "" || len(rest) < 2 || (rest[0] != '-' && rest[0] != '_') {
		return ""
	}
	return composeIndex.ReplaceAllString(rest[1:], "")
}

// replaces says whether a container running a step's images now is the one
// Compose recreated, under another name, for a pinned container that no
// longer runs them: the same project and service.
func replaces(pinned, current PlanPlace, name string) bool {
	project := current.projects[name]
	service := composeService(name, project)
	if service == "" {
		return false
	}
	for _, p := range pinned.Containers {
		if !slices.Contains(current.Containers, p) && composeService(p, project) == service {
			return true
		}
	}
	return false
}

// within keeps what a step was approved for of where its images run now:
// the pinned servers, and on them the pinned containers, or those Compose
// recreated them as.
func within(pinned, current []PlanPlace) []PlanPlace {
	out := []PlanPlace{}
	for _, c := range current {
		i := slices.IndexFunc(pinned, func(p PlanPlace) bool { return p.EnvironmentID == c.EnvironmentID })
		if i < 0 {
			continue
		}
		p := PlanPlace{EnvironmentID: c.EnvironmentID, Environment: c.Environment, Containers: []string{}}
		for _, name := range c.Containers {
			if slices.Contains(pinned[i].Containers, name) || replaces(pinned[i], c, name) {
				p.Containers = append(p.Containers, name)
			}
		}
		out = append(out, p)
	}
	return out
}

// unplanned lists where a step's images run now that it was not approved
// for: other servers, or other containers on its servers.
func unplanned(pinned, current []PlanPlace) []string {
	out := []string{}
	for _, c := range current {
		i := slices.IndexFunc(pinned, func(p PlanPlace) bool { return p.EnvironmentID == c.EnvironmentID })
		if i < 0 {
			out = append(out, "the server "+c.Environment)
			continue
		}
		for _, name := range c.Containers {
			if !slices.Contains(pinned[i].Containers, name) && !replaces(pinned[i], c, name) {
				out = append(out, name+" on "+c.Environment)
			}
		}
	}
	return out
}

// placeNames describes pinned places for people: server (containers).
func placeNames(places []PlanPlace) string {
	out := []string{}
	for _, p := range places {
		s := p.Environment
		if len(p.Containers) > 0 {
			s += " (" + strings.Join(p.Containers, ", ") + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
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
