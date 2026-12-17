package vulnerabilities

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// reviewSchema is the tenth schema version: plan summaries, dry runs,
// approvals through Approvals and automatic plans.
const reviewSchema = `ALTER TABLE vuln_plans ADD COLUMN version integer NOT NULL DEFAULT 1,ADD COLUMN summary jsonb NOT NULL DEFAULT '{}',
 ADD COLUMN dry_run jsonb,ADD COLUMN dry_run_at timestamptz,ADD COLUMN approval_id uuid,ADD COLUMN auto text NOT NULL DEFAULT '';
ALTER TABLE vuln_plans DROP CONSTRAINT vuln_plans_status_check;
ALTER TABLE vuln_plans ADD CONSTRAINT vuln_plans_status_check CHECK(status IN ('draft','pending','reviewed','rejected','stale'));`

// amendSchema is the eleventh schema version: Procedure substitutions and
// the override reason are approved with the plan.
const amendSchema = `ALTER TABLE vuln_plans ADD COLUMN procedures jsonb NOT NULL DEFAULT '{}',ADD COLUMN override text NOT NULL DEFAULT '',ADD COLUMN amended_by text NOT NULL DEFAULT '';`

// robustSchema is the thirteenth schema version: the Compose project of each
// container a scan saw (NULL when not recorded), excluded plan steps, and
// findings' source packages.
const robustSchema = `ALTER TABLE vuln_links ADD COLUMN project text;
ALTER TABLE vuln_plans ADD COLUMN exclusions jsonb NOT NULL DEFAULT '[]',ADD COLUMN included_by text NOT NULL DEFAULT '';
ALTER TABLE vuln_findings ADD COLUMN src_package text NOT NULL DEFAULT '';
ALTER TABLE vuln_scans ADD COLUMN advisories integer;`

// ApprovalPolicy is how plans are approved: review (an administrator marks
// them reviewed) or approvals (an entry in Approvals, in Workspace (the
// default workspace when empty), answered by an administrator who is a
// member, of Groups when set, and not the requester with NoSelfApproval).
// An approval waits ExpiresHours.
type ApprovalPolicy struct {
	Mode           string   `json:"mode"`
	Workspace      string   `json:"workspace"`
	Groups         []string `json:"groups"`
	NoSelfApproval bool     `json:"noSelfApproval"`
	ExpiresHours   int      `json:"expiresHours"`
}

// AutoRule approves and schedules plans without a person, for the next
// maintenance window: only steps whose updates come from Sources
// (image-digest, image-tag, app-release, plugin-version, os-package), for
// findings of Priorities, at most MaxRisk, never Git changes, and server
// restarts only with Reboot.
type AutoRule struct {
	Name       string   `json:"name"`
	Sources    []string `json:"sources"`
	Priorities []string `json:"priorities"`
	MaxRisk    string   `json:"maxRisk"`
	Reboot     bool     `json:"reboot"`
}

var candidateSources = []string{"image-digest", "image-tag", "app-release", "plugin-version", "os-package"}

func (a *ApprovalPolicy) defaults() {
	if a.Mode == "" {
		a.Mode = "review"
	}
	if a.Groups == nil {
		a.Groups = []string{}
	}
	if a.ExpiresHours == 0 {
		a.ExpiresHours = 168
	}
}

func (a ApprovalPolicy) validate() error {
	if a.Mode != "review" && a.Mode != "approvals" {
		return errors.New("Plans are approved by review or through Approvals")
	}
	if a.ExpiresHours < 1 || a.ExpiresHours > 720 || len(a.Groups) > 20 || len(a.Workspace) > 64 {
		return errors.New("Approvals wait 1–720 hours, with up to 20 groups")
	}
	return nil
}

func validateAuto(rules []AutoRule) error {
	if len(rules) > 20 {
		return errors.New("Up to 20 automatic rules")
	}
	for _, r := range rules {
		if strings.TrimSpace(r.Name) == "" || len(r.Name) > 80 || len(r.Sources) == 0 || riskRank[r.MaxRisk] == 0 && r.MaxRisk != "low" {
			return errors.New("Automatic rules need a name, sources and a maximum risk of low, medium or high")
		}
		for _, s := range r.Sources {
			if !slices.Contains(candidateSources, s) {
				return errors.New("Automatic rules take sources image-digest, image-tag, app-release, plugin-version or os-package")
			}
		}
		for _, p := range r.Priorities {
			if !slices.Contains(Buckets, p) {
				return errors.New("Automatic rules take priorities P1 to P4")
			}
		}
	}
	return nil
}

// SummaryFinding is a finding in a plan's summary: the step that clears it,
// or why it remains.
type SummaryFinding struct {
	ID       string `json:"id"`
	Advisory string `json:"advisory"`
	Package  string `json:"package"`
	Target   string `json:"target"`
	Bucket   string `json:"bucket"`
	KEV      bool   `json:"kev"`
	Step     int    `json:"step"`
	Reason   string `json:"reason,omitempty"`
}

// Downtime is an estimate of how long workloads are down, with its basis.
type Downtime struct {
	Seconds int    `json:"seconds"`
	Longest int    `json:"longest"`
	Basis   string `json:"basis"`
}

// PlanSummary says what a plan clears (checked updates), probably clears
// (steps without a checked update), and leaves, with why; its risk and
// downtime.
type PlanSummary struct {
	Clears   []SummaryFinding `json:"clears"`
	Likely   []SummaryFinding `json:"likely"`
	Remains  []SummaryFinding `json:"remains"`
	Risk     string           `json:"risk"`
	Downtime Downtime         `json:"downtime"`
	Steps    int              `json:"steps"`
}

// checkedActions are steps whose updates were checked against the
// findings; the other executable steps probably clear theirs.
var checkedActions = []string{"update-image", "install-packages", "use-fixed-image"}

// stepRisk is a step's risk: its candidate's, or by what it does.
func stepRisk(item PlanItem) string {
	risk := item.Risk
	if risk == "" {
		risk = map[string]string{"upgrade-packages": "medium", "rebuild": "medium", "rebuild-image": "medium", "use-fixed-image": "low"}[item.Action]
	}
	return risk
}

// stepDowntime estimates a step's downtime in seconds.
func stepDowntime(item PlanItem) int {
	switch item.Action {
	case "update-image":
		total := 0
		for _, c := range item.Changes {
			switch c.Kind {
			case "container":
				total += 30
			case "stack", "stack-pull":
				total += 30 * max(1, len(c.Services))
			case "app":
				total += 120
			case "plugin":
				total += 60
			}
		}
		if total == 0 && len(item.Changes) == 0 {
			total = 30
		}
		return total
	case "install-packages":
		for _, p := range item.Packages {
			if rebootPackages.MatchString(p.Name) {
				return 300
			}
		}
		return 30
	case "kernel-upgrade":
		return 300
	case "upgrade-packages", "use-fixed-image", "rebuild", "rebuild-image":
		return 30
	}
	return 0
}

// summarize says what a plan's steps clear and leave, with their risk and
// downtime.
func summarize(items []PlanItem) PlanSummary {
	s := PlanSummary{Clears: []SummaryFinding{}, Likely: []SummaryFinding{}, Remains: []SummaryFinding{}, Risk: "low"}
	for i, item := range items {
		executable := slices.Contains(executable, item.Action)
		for _, f := range item.Findings {
			sf := SummaryFinding{ID: f.ID, Advisory: f.Advisory, Package: f.Package, Target: item.Target, Bucket: f.Bucket, KEV: f.KEV, Step: i}
			switch {
			case executable && slices.Contains(checkedActions, item.Action):
				s.Clears = append(s.Clears, sf)
			case executable:
				s.Likely = append(s.Likely, sf)
			default:
				sf.Reason = map[string]string{"no-fix": "No fixed version exists", "no-candidate": "The server's repositories have no package with the fix",
					"mitigated": "Mitigated, not fixed", "manual-update": "A person has to apply the update", "waiting-upstream": "No fixed image is published yet"}[item.Action]
				if sf.Reason == "" {
					sf.Reason = item.Detail
				}
				s.Remains = append(s.Remains, sf)
			}
		}
		if !executable {
			continue
		}
		s.Steps++
		if r := stepRisk(item); riskRank[r] > riskRank[s.Risk] {
			s.Risk = r
		}
		d := stepDowntime(item)
		s.Downtime.Seconds += d
		s.Downtime.Longest = max(s.Downtime.Longest, d)
	}
	s.Downtime.Basis = "An estimate, not a measurement: 30 seconds per container or service recreated, 2 minutes per app update, 1 minute per plugin update, 5 minutes per server restart; merge requests take effect when merged"
	return s
}

// itemInputs is a digest of what a step was planned from: its findings
// (still open, at the same versions) and its candidate (as checked then).
func (m *Module) itemInputs(ctx context.Context, item PlanItem) string {
	parts := []string{}
	ids := []string{}
	for _, f := range item.Findings {
		ids = append(ids, f.ID)
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,installed,fixed,resolved_at IS NULL FROM vuln_findings WHERE id::text=ANY($1) ORDER BY id`, ids)
	if err == nil {
		for rows.Next() {
			var id, installed, fixed string
			var open bool
			if rows.Scan(&id, &installed, &fixed, &open) == nil {
				parts = append(parts, fmt.Sprintf("%s %s %s %v", id, installed, fixed, open))
			}
		}
		rows.Close()
	}
	if item.CandidateID != "" {
		var checked *time.Time
		var detail []byte
		if m.DB.QueryRow(ctx, `SELECT checked_at,detail FROM vuln_candidates WHERE id::text=$1`, item.CandidateID).Scan(&checked, &detail) == nil && checked != nil {
			parts = append(parts, checked.UTC().Format(time.RFC3339Nano), string(detail))
		} else {
			parts = append(parts, "candidate gone")
		}
	}
	// The servers and containers it was planned for.
	for _, p := range item.Places {
		parts = append(parts, "place "+p.EnvironmentID+" "+strings.Join(p.Containers, ","))
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// scopeReason says why a step's approval no longer covers where its images
// run in the plan's scope (one server, or all when empty): it was planned
// before plans recorded their servers, or they run somewhere else now.
func (m *Module) scopeReason(ctx context.Context, item PlanItem, scope string) string {
	if !slices.Contains(executable, item.Action) {
		return ""
	}
	if item.Places == nil {
		return "it was planned before plans recorded the servers they change"
	}
	current, err := m.currentPlaces(ctx, item, scope)
	if err != nil {
		return "its servers could not be read"
	}
	if extra := unplanned(item.Places, current); len(extra) > 0 {
		return "its images now also run on " + strings.Join(extra, ", ") + ", which its approval does not cover"
	}
	return ""
}

// staleReason says why a step no longer matches what it was planned from:
// where it runs, its findings or its update.
func (m *Module) staleReason(ctx context.Context, item PlanItem, scope string) string {
	if why := m.scopeReason(ctx, item, scope); why != "" {
		return why
	}
	if why := m.plannerReason(ctx, item); why != "" {
		return why
	}
	return m.inputsReason(ctx, item)
}

// plannerReason says why a step an older version planned is planned
// differently now, although its findings did not change: a package upgrade
// of versioned kernel packages, which installs nothing, is a kernel upgrade
// now (kernelStep). Running it would only leave the kernel to a person.
func (m *Module) plannerReason(ctx context.Context, item PlanItem) string {
	if item.Kind != "host" || item.Action != "upgrade-packages" {
		return ""
	}
	var os string
	_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, item.ArtifactID).Scan(&os)
	kernel, _ := kernelStep(PlanItem{}, os, item.Findings)
	if kernel == nil {
		return ""
	}
	names := []string{}
	for _, f := range kernel.Findings {
		if !slices.Contains(names, f.Package) {
			names = append(names, f.Package)
		}
	}
	return "an older version of " + product() + " planned the kernel packages " + strings.Join(names, ", ") +
		" as a package upgrade, which cannot install their fix; plans made now upgrade the kernel for them"
}

// outdatedSteps lists the steps of a plan that an older version planned
// differently (plannerReason), leaving out those a Procedure replaces.
func (m *Module) outdatedSteps(ctx context.Context, plan Plan) []string {
	out := []string{}
	for i, item := range plan.Items {
		if plan.Procedures[strconv.Itoa(i)] != "" {
			continue
		}
		if why := m.plannerReason(ctx, item); why != "" {
			out = append(out, fmt.Sprintf("step %d: %s", i+1, why))
		}
	}
	return out
}

// inputsReason says why a step's findings or update changed.
func (m *Module) inputsReason(ctx context.Context, item PlanItem) string {
	if item.Inputs == "" || m.itemInputs(ctx, item) == item.Inputs {
		return ""
	}
	if item.CandidateID != "" {
		var n int
		if m.DB.QueryRow(ctx, `SELECT count(*) FROM vuln_candidates WHERE id::text=$1`, item.CandidateID).Scan(&n); n == 0 {
			return "the update it was planned with is no longer offered"
		}
	}
	return "its findings or update changed since it was planned (a newer scan or check)"
}

// Suggestion is a way to reduce a finding's risk when no update fixes it.
type Suggestion struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

// suggestions are mitigations for a finding without a fix: reduce its
// exposure (Pangolin, published ports, unused images), read the
// advisory's guidance, or accept the risk until the recheck.
func (m *Module) suggestions(ctx context.Context, findingID string) []Suggestion {
	out := []Suggestion{}
	var ingress, url, artifact string
	var recheck *time.Time
	if m.DB.QueryRow(ctx, `SELECT ingress,url,artifact_id::text,recheck_at FROM vuln_findings WHERE id::text=$1`, findingID).Scan(&ingress, &url, &artifact, &recheck) != nil {
		return out
	}
	// Network-access mitigations go through plugins (Pangolin).
	if !m.serves("plugins") {
		ingress = ""
	}
	switch ingress {
	case "unauthenticated":
		out = append(out, Suggestion{"contain", "It is public through Pangolin without authentication: require Pangolin sign-in or block access with a network-access mitigation"})
	case "authenticated":
		out = append(out, Suggestion{"contain", "It is public behind Pangolin sign-in: limit it to the roles that need it, or block access, with a network-access mitigation"})
	}
	rows, err := m.DB.Query(ctx, `SELECT resource,running,ports FROM vuln_links WHERE artifact_id::text=$1 AND kind='container' ORDER BY resource`, artifact)
	if err == nil {
		running := false
		for rows.Next() {
			var name string
			var up bool
			var ports []string
			if rows.Scan(&name, &up, &ports) != nil {
				continue
			}
			running = running || up
			if len(ports) > 0 {
				out = append(out, Suggestion{"ports", fmt.Sprintf("%s publishes %s: stop publishing what does not need to be reachable", name, strings.Join(ports, ", "))})
			}
		}
		rows.Close()
		if !running {
			out = append(out, Suggestion{"remove", "No running container uses it: remove the image, or the stopped containers, if they are no longer needed"})
		}
	}
	if url != "" {
		out = append(out, Suggestion{"advisory", "The advisory may describe a workaround or configuration that avoids it: " + url})
	}
	accept := "Record what limits the risk as a mitigation, or accept the risk"
	if recheck != nil {
		accept += "; " + product() + " looks for a fix again on " + recheck.UTC().Format("2006-01-02")
	}
	out = append(out, Suggestion{"accept", accept})
	return out
}

// DryCheck is one check of a dry run.
type DryCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

// DryStep is what a step would do, and what would stop it.
type DryStep struct {
	Index       int        `json:"index"`
	Action      string     `json:"action"`
	Target      string     `json:"target"`
	Environment string     `json:"environment"`
	OK          bool       `json:"ok"`
	Checks      []DryCheck `json:"checks"`
	Changes     []string   `json:"changes"`
	Simulation  string     `json:"simulation,omitempty"`
	Restarts    []string   `json:"restarts"`
	Reboot      bool       `json:"reboot"`
}

// DryRun is a plan's dry run: every check a run makes, nothing changed.
type DryRun struct {
	At    time.Time `json:"at"`
	JobID string    `json:"jobId"`
	OK    bool      `json:"ok"`
	Steps []DryStep `json:"steps"`
}

func (m *Module) dryRun(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	ctx := r.Context()
	if plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, r.PathValue("id"))); err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	} else if !planActive(w, plan) {
		return
	}
	runner := platform.CurrentUser(r)
	if runner.Role != "admin" {
		var err error
		if runner, err = m.actor(ctx); err != nil {
			platform.Error(w, 409, "No active administrator to run the dry run")
			return
		}
	}
	j, err := m.Jobs.Enqueue(ctx, runner, "vulnerability.dryrun", "vulnerability-dryrun:"+r.PathValue("id"), "Dry run of a remediation plan", struct{ PlanID string }{r.PathValue("id")})
	if err == nil {
		platform.Audit(m.DB, r, "vulnerability.plan.dryrun", r.PathValue("id"), "success")
	}
	jobs.Accepted(w, j, err)
}

// limit keeps the first n bytes of what is written.
type limit struct {
	b strings.Builder
	n int
}

func (l *limit) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// executeDryRun checks every step of a plan without changing anything:
// whether it still matches what it was planned from, the maintenance
// window, the backup gate, the registry, the Compose and Git changes it
// would make, and for packages the package manager's simulation and the
// services that would restart.
func (m *Module) executeDryRun(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in struct{ PlanID string }
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid dry run")
	}
	plan, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, in.PlanID))
	if err != nil {
		return errors.New("The plan was deleted")
	}
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	result := DryRun{At: m.now(), JobID: jobs.Current(ctx), OK: true, Steps: []DryStep{}}
	inside, next := window(g.Windows, m.now())
	// Servers whose package metadata this dry run refreshed, with the
	// problem it found.
	refreshed := map[string]*DryCheck{}
	for i, item := range plan.Items {
		if !slices.Contains(executable, item.Action) {
			continue
		}
		// Only where it was approved for, as a run.
		current, err := m.currentPlaces(ctx, item, plan.Filter.Environment)
		if err != nil {
			return err
		}
		type place struct {
			id, name, endpoint string
			containers         []string
		}
		places := []place{}
		kept, excluded := splitPlaces(within(item.Places, current), stepExclusions(plan, i, plan.Procedures))
		for _, pp := range kept {
			p := place{id: pp.EnvironmentID, name: pp.Environment, containers: pp.Containers}
			_ = m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, p.id).Scan(&p.endpoint)
			places = append(places, p)
		}
		if len(places) == 0 && len(excluded) > 0 {
			s := DryStep{Index: i, Action: item.Action, Target: item.Target, OK: true, Checks: []DryCheck{{"Excluded", true, "Not run: " + strings.Join(excluded, "; ")}},
				Changes: []string{}, Restarts: []string{}}
			fmt.Fprintf(out, "Step %d: %s %s.\n  [ok] Excluded: %s\n", i+1, item.Action, item.Target, strings.Join(excluded, "; "))
			result.Steps = append(result.Steps, s)
			continue
		}
		if len(places) == 0 {
			s := DryStep{Index: i, Action: item.Action, Target: item.Target, OK: false, Checks: []DryCheck{}, Changes: []string{}, Restarts: []string{}}
			detail := "Not in use on any server it was planned for now"
			if why := m.staleReason(ctx, item, plan.Filter.Environment); why != "" {
				detail = "The plan is out of date: " + why + ". Make the plan again"
			}
			s.Checks = append(s.Checks, DryCheck{"Up to date", false, detail})
			fmt.Fprintf(out, "Step %d: %s %s.\n  [NO] Up to date: %s\n", i+1, item.Action, item.Target, detail)
			result.OK = false
			result.Steps = append(result.Steps, s)
			continue
		}
		for _, p := range places {
			s := DryStep{Index: i, Action: item.Action, Target: item.Target, Environment: p.name, OK: true, Checks: []DryCheck{}, Changes: []string{}, Restarts: []string{}}
			check := func(name string, ok bool, detail string) {
				s.Checks = append(s.Checks, DryCheck{name, ok, detail})
				s.OK = s.OK && ok
			}
			fmt.Fprintf(out, "Step %d on %s: %s %s.\n", i+1, p.name, item.Action, item.Target)
			if len(excluded) > 0 {
				check("Excluded", true, "Left to a person: "+strings.Join(excluded, "; "))
			}
			if why := m.staleReason(ctx, item, plan.Filter.Environment); why != "" {
				check("Up to date", false, "The plan is out of date: "+why+". Make the plan again")
			} else {
				check("Up to date", true, "Its findings and update are as they were when it was planned")
			}
			if why := m.fixNotIncluded(item, plan.Procedures[strconv.Itoa(i)]); why != "" {
				check("Included", false, why)
			}
			switch {
			case inside:
				check("Maintenance window", true, "A window is open now")
			case g.Remediation.RequireWindow && next != nil:
				check("Maintenance window", false, "Runs need a window; the next starts "+next.UTC().Format("2006-01-02 15:04 UTC"))
			case g.Remediation.RequireWindow:
				check("Maintenance window", false, "Runs need a window, and none is set")
			default:
				check("Maintenance window", true, "Runs are not limited to windows")
			}
			if g.Remediation.BackupMaxAgeHours > 0 && m.Backup == nil {
				if m.backupsIncluded() {
					check("Backup", false, "The backup gate is on but backups are unavailable")
				} else {
					check("Backup", false, backupNotIncluded())
				}
			}
			if m.BackupGate != nil {
				kind := "host"
				if item.Kind != "host" {
					kind = "container"
				}
				passed, blocked, message, err := m.BackupGate(ctx, p.id, kind, "")
				switch {
				case err != nil:
					check("Backup gate", false, err.Error())
				case blocked:
					check("Backup gate", false, message)
				case !passed:
					check("Backup gate", true, "Warns: "+message)
				default:
					check("Backup gate", true, firstNonEmpty(message, "Passes"))
				}
			}
			agent, isAgent := strings.CutPrefix(p.endpoint, "agent://")
			// What WeManageIt redeploys, asked of the server now: scans before
			// Compose projects were recorded leave it to here.
			if redeployed(item) && plan.Procedures[strconv.Itoa(i)] == "" && len(p.containers) > 0 {
				m.dryTargets(ctx, p.id, p.containers, check)
			}
			switch item.Action {
			case "update-image":
				m.dryImage(ctx, item, p.id, &s, check)
			case "install-packages", "upgrade-packages", "kernel-upgrade":
				if !isAgent || m.OSInstall == nil {
					check("Agent", false, "Package installs need the WeManageIt agent with -host-root and -os-updates")
					break
				}
				// A kernel upgrade planned without a fix check: the installed
				// metapackages the run would upgrade, read without changing them.
				if item.Action == "kernel-upgrade" && len(item.Packages) == 0 && plan.Procedures[strconv.Itoa(i)] == "" {
					env := environments.Environment{ID: p.id, Name: p.name, Endpoint: p.endpoint}
					packages, why, upstream := m.kernelMetapackages(ctx, env, item, io.Discard)
					switch {
					case upstream:
						check("Kernel", true, "Warns: "+why)
					case len(packages) == 0:
						check("Kernel", true, "Warns: left to you: "+why)
					default:
						names := []string{}
						for _, c := range packages {
							names = append(names, c.Name)
						}
						check("Kernel", true, "Would upgrade the installed kernel metapackages "+strings.Join(names, ", ")+", then needs a restart")
						item.Packages = packages
					}
					if len(packages) == 0 {
						break
					}
				}
				m.dryRepositories(ctx, agent, p.id, item, refreshed, check)
				var os string
				_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, item.ArtifactID).Scan(&os)
				family := strings.ToLower(strings.Fields(os + " unknown")[0])
				names, versions := []string{}, map[string]string{}
				for _, c := range item.Packages {
					names, versions[c.Name] = append(names, c.Name), c.To
					s.Changes = append(s.Changes, c.Name+" "+c.From+" → "+c.To)
					s.Reboot = s.Reboot || rebootPackages.MatchString(c.Name)
				}
				if len(names) == 0 {
					for _, f := range item.Findings {
						if !slices.Contains(names, f.Package) {
							names = append(names, f.Package)
						}
					}
				}
				sim := &limit{n: 16 << 10}
				if err := m.OSInstall(ctx, agent, agentprotocol.OSUpdate{Family: family, Packages: names, Versions: versions, Simulate: true}, sim); err != nil {
					check("Simulation", false, err.Error())
				} else {
					check("Simulation", true, "The package manager can install them")
				}
				s.Simulation = sim.b.String()
				if strings.Contains(s.Simulation, "\nRemv ") || strings.Contains(s.Simulation, "Removing:") || strings.Contains(s.Simulation, "will be REMOVED") {
					check("Removals", false, "The package manager would remove packages; see the simulation")
				}
				if m.OSProcesses != nil {
					if procs, err := m.OSProcessesUsing(ctx, agent, names); err == nil {
						for _, u := range procs.Units {
							s.Restarts = append(s.Restarts, u.Unit)
						}
						for _, c := range procs.Containers {
							s.Restarts = append(s.Restarts, "container "+short(c.ID))
						}
					} else {
						check("Services", true, "Could not tell which services would restart: "+err.Error())
					}
				}
			}
			if !s.OK {
				result.OK = false
			}
			for _, c := range s.Checks {
				mark := "ok"
				if !c.OK {
					mark = "NO"
				}
				fmt.Fprintf(out, "  [%s] %s: %s\n", mark, c.Name, c.Detail)
			}
			result.Steps = append(result.Steps, s)
		}
	}
	saved, _ := json.Marshal(result)
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE vuln_plans SET dry_run=$2,dry_run_at=$3 WHERE id::text=$1`, plan.ID, saved, result.At); err != nil {
		return err
	}
	if !result.OK {
		fmt.Fprintln(out, "Some steps would not run as planned.")
		return nil
	}
	fmt.Fprintln(out, "Every step would run as planned.")
	return nil
}

// OSProcessesUsing lists what uses packages' files now, to predict the
// restarts an install causes.
func (m *Module) OSProcessesUsing(ctx context.Context, agent string, packages []string) (agentprotocol.OSProcesses, error) {
	if m.OSProcessesNow == nil {
		return agentprotocol.OSProcesses{}, errors.New("unavailable")
	}
	return m.OSProcessesNow(ctx, agent, packages)
}

// dryImage checks an update-image step: the registry still serves the
// checked image, and the changes it would make.
func (m *Module) dryImage(ctx context.Context, item PlanItem, environmentID string, s *DryStep, check func(string, bool, string)) {
	var source string
	var raw []byte
	if m.DB.QueryRow(ctx, `SELECT source,detail FROM vuln_candidates WHERE id::text=$1`, item.CandidateID).Scan(&source, &raw) != nil {
		check("Update", false, "The update is no longer offered; make the plan again")
		return
	}
	var detail CandidateDetail
	_ = json.Unmarshal(raw, &detail)
	if m.RemoteDigest != nil && detail.Digest != "" {
		name, tag, _ := splitImage(detail.Reference)
		if d, err := m.RemoteDigest(ctx, environmentID, name+":"+firstNonEmpty(tag, "latest")); err != nil {
			check("Registry", false, "The registry did not answer: "+err.Error())
		} else if d != detail.Digest {
			check("Registry", false, "The tag moved since it was checked ("+short(detail.Digest)+" → "+short(d)+"); check for fixes again")
		} else {
			check("Registry", true, detail.Reference+" is still the checked image "+short(d))
		}
	}
	for _, c := range item.Changes {
		if c.EnvironmentID != environmentID {
			continue
		}
		switch c.Kind {
		case "manual":
			check("By hand", false, c.Detail)
		case "stack":
			sf, err := m.Stack(ctx, environmentID, c.Target)
			if err != nil {
				check("Stack", false, err.Error())
				continue
			}
			changed, problems := rewrite(sf.Definition, c.Images)
			if len(problems) > 0 {
				check("Stack", false, strings.Join(problems, "; "))
				continue
			}
			s.Changes = append(s.Changes, diffLines(c.Target, sf.Definition, changed)...)
			check("Stack", true, "The Compose file can be changed")
		case "git":
			if m.ReadGitFile == nil {
				check("Git", false, "Git is unavailable")
				continue
			}
			body, err := m.ReadGitFile(ctx, c.Repository, c.Path)
			if err != nil {
				check("Git", false, err.Error())
				continue
			}
			changed, problems := rewrite(string(body), c.Images)
			if len(problems) > 0 {
				check("Git", false, strings.Join(problems, "; "))
				continue
			}
			s.Changes = append(s.Changes, diffLines(c.RepositoryName+": "+c.Path, string(body), changed)...)
			check("Git", true, "A merge request would change "+c.Path+" in "+c.RepositoryName)
		default:
			s.Changes = append(s.Changes, c.Detail)
		}
	}
}

// diffLines lists the lines a change replaces, as - and + lines.
func diffLines(name, before, after string) []string {
	a, b := strings.Split(before, "\n"), strings.Split(after, "\n")
	out := []string{}
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			out = append(out, fmt.Sprintf("%s line %d: - %s", name, i+1, strings.TrimSpace(a[i])), fmt.Sprintf("%s line %d: + %s", name, i+1, strings.TrimSpace(b[i])))
		}
	}
	return out
}

// requestApproval opens a plan's approval in Approvals.
func (m *Module) requestApproval(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	ctx := r.Context()
	g, err := m.governance(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the policy")
		return
	}
	a := g.Patching.Approval
	if a.Mode != "approvals" || m.OpenApproval == nil {
		platform.Error(w, 409, "Plans are approved by review here; an administrator marks them reviewed")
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
	if plan.Status != "draft" && plan.Status != "rejected" {
		platform.Error(w, 409, "Only draft or rejected plans can be sent for approval")
		return
	}
	workspace := firstNonEmpty(a.Workspace, workspaces.DefaultID)
	u := platform.CurrentUser(r)
	approval, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspace, Kind: "remediation", RunID: plan.ID, Key: "plan-" + platform.ID()[:8], SourceID: plan.ID,
		SourceName: plan.Name, Title: "Approve the remediation plan " + plan.Name, Description: approvalText(plan), RequireAuth: true, DisallowSelf: a.NoSelfApproval,
		Groups: a.Groups, Roles: []string{"admin"}, Timeout: time.Duration(a.ExpiresHours) * time.Hour, StartedBy: u})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_plans SET status='pending',approval_id=$2 WHERE id::text=$1`, plan.ID, approval.ID); err != nil {
		platform.Error(w, 500, "Could not save the plan")
		return
	}
	platform.Audit(m.DB, r, "vulnerability.plan.approval", plan.ID, "success")
	platform.JSON(w, 200, approval)
}

// approvalText is the approval's description: what the plan clears and
// leaves, its risk, downtime and dry run.
func approvalText(p Plan) string {
	s := p.Summary
	lines := []string{fmt.Sprintf("**%d steps.** Clears %d findings, probably %d more; %d remain. Risk **%s**; downtime about %s (longest %s).",
		s.Steps, len(s.Clears), len(s.Likely), len(s.Remains), s.Risk, (time.Duration(s.Downtime.Seconds) * time.Second).String(), (time.Duration(s.Downtime.Longest) * time.Second).String())}
	for i, item := range p.Items {
		if slices.Contains(executable, item.Action) {
			where := "no server recorded; it will not run"
			if len(item.Places) > 0 {
				where = placeNames(item.Places)
			} else if item.Places != nil {
				where = "not in use on any server now"
			}
			line := fmt.Sprintf("%d. %s %s: %s\n   Changes only: %s", i+1, item.Action, item.Target, item.Detail, where)
			if id := p.Procedures[strconv.Itoa(i)]; id != "" {
				line += "\n   **Runs the Procedure " + id + " instead of this action.**"
			}
			lines = append(lines, line)
		}
	}
	lines = append(lines, exclusionLines(p)...)
	if p.Override != "" {
		lines = append(lines, "**May run outside the maintenance windows:** "+p.Override+" (set by "+p.AmendedBy+")")
	}
	switch {
	case p.DryRun == nil:
		lines = append(lines, "No dry run yet.")
	case !p.DryRun.OK:
		lines = append(lines, "The dry run of "+p.DryRun.At.UTC().Format("2006-01-02 15:04 UTC")+" found steps that would not run as planned.")
	default:
		lines = append(lines, "The dry run of "+p.DryRun.At.UTC().Format("2006-01-02 15:04 UTC")+" passed.")
	}
	text := strings.Join(lines, "\n\n")
	return text[:min(len(text), 9000)]
}

// ApprovalResolved records the answer to a plan's approval: approved plans
// are reviewed, rejected ones rejected.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.Kind != "remediation" {
		return
	}
	status := "rejected"
	if a.State == "approved" {
		status = "reviewed"
	}
	note := a.Message
	if note == "" {
		note = "Approved in Approvals"
		if status == "rejected" {
			note = "Rejected in Approvals"
		}
	}
	// Four eyes: whoever set an override or substitutions does not approve
	// them.
	if status == "reviewed" {
		if g, err := m.governance(ctx); err != nil {
			return
		} else if g.Patching.Approval.NoSelfApproval {
			if p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM vuln_plans WHERE id::text=$1`, a.RunID)); err != nil {
				return
			} else if (p.Override != "" || len(p.Procedures) > 0) && p.AmendedBy == a.Responder {
				status, note = "rejected", a.Responder+" set this plan's override or Procedure substitutions, so another administrator approves them"
			} else if p.IncludedBy == a.Responder {
				status, note = "rejected", a.Responder+" added an excluded step back to this plan, so another administrator approves it"
			}
		}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE vuln_plans SET status=$3,reviewed_by=$4,reviewed_at=now(),review_note=$5,included_by=CASE WHEN $3='reviewed' THEN '' ELSE included_by END
 WHERE id::text=$1 AND approval_id::text=$2 AND status='pending'`,
		a.RunID, a.ID, status, a.Responder, note)
}

// expireApprovals returns plans whose approval expired to draft.
func (m *Module) expireApprovals(ctx context.Context) error {
	if !m.hasTable(ctx, "approvals") {
		return nil
	}
	_, err := m.DB.Exec(ctx, `UPDATE vuln_plans p SET status='draft',approval_id=NULL FROM approvals a WHERE p.approval_id=a.id AND p.status='pending' AND a.state IN ('waiting','cancelled') AND (a.state='cancelled' OR a.expires_at<now())`)
	return err
}

// autoPlans makes and schedules plans the policy's automatic rules allow,
// for the servers just checked: one per server and rule, run in the next
// maintenance window.
func (m *Module) autoPlans(ctx context.Context, environments []string, out io.Writer) error {
	g, err := m.governance(ctx)
	if err != nil || len(g.Patching.Auto) == 0 {
		return err
	}
	if _, next := window(g.Windows, m.now()); next == nil {
		fmt.Fprintln(out, "Automatic plans need a maintenance window; none is set.")
		return nil
	}
	u, err := m.actor(ctx)
	if err != nil {
		return nil
	}
	for _, env := range environments {
		var failed bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM vuln_runs r JOIN vuln_plans p ON p.id=r.plan_id WHERE p.filter->>'environment'=$1 AND r.created_at>now()-interval '14 days'
 AND (r.status='failed' OR (r.status='partial' AND EXISTS(SELECT 1 FROM jsonb_array_elements(r.steps) s WHERE s->>'status' IN ('failed','rolled-back','rollback-failed','stale')))))`, env).Scan(&failed)
		if failed {
			fmt.Fprintln(out, "No automatic plan: a remediation run on this server failed in the last 14 days.")
			continue
		}
		for _, rule := range g.Patching.Auto {
			items, err := m.generatePlan(ctx, PlanFilter{Environment: env, Priority: rule.Priorities, Severity: []string{}})
			if err != nil {
				return err
			}
			// Pinned to this server, as a person's plan would be.
			if err = m.pinPlaces(ctx, items, env); err != nil {
				return err
			}
			kept := []PlanItem{}
			for _, item := range items {
				if m.autoAllows(ctx, rule, item, env) {
					kept = append(kept, item)
				}
			}
			if len(kept) == 0 {
				continue
			}
			// Nothing already planned for these findings.
			var planned bool
			_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM vuln_plans WHERE auto=$1 AND filter->>'environment'=$2 AND status='reviewed' AND created_at>now()-interval '1 day')`, rule.Name, env).Scan(&planned)
			if planned {
				continue
			}
			id := platform.ID()
			filter, _ := json.Marshal(PlanFilter{Environment: env, Priority: rule.Priorities, Severity: []string{}})
			raw, _ := json.Marshal(kept)
			summary, _ := json.Marshal(summarize(kept))
			excluded, _ := json.Marshal(m.autoExclusions(ctx, kept, "policy: "+rule.Name))
			if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_plans(id,name,status,filter,items,created_by,reviewed_by,reviewed_at,review_note,version,summary,auto,exclusions) VALUES($1,$2,'reviewed',$3,$4,$5,$6,now(),$7,2,$8,$9,$10)`,
				id, "Automatic: "+rule.Name, filter, raw, u.Username, "policy: "+rule.Name, "Approved by the automatic rule "+rule.Name+", saved in the policy", summary, rule.Name, excluded); err != nil {
				return err
			}
			_, next := window(g.Windows, m.now())
			run := platform.ID()
			if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_runs(id,plan_id,status,requested_by,requested_by_id,scheduled_for,procedures) VALUES($1,$2,'scheduled',$3,$4,$5,'{}')`, run, id, u.Username, u.ID, *next); err != nil {
				return err
			}
			_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'vulnerability.plan.auto',$2,'success')`, "policy: "+rule.Name, id)
			fmt.Fprintf(out, "Automatic plan %q: %d steps, scheduled for %s.\n", rule.Name, len(kept), next.UTC().Format("2006-01-02 15:04 UTC"))
		}
	}
	return nil
}

// autoAllows says whether an automatic rule may approve a step on a server:
// pinned to that server only, with no change elsewhere.
func (m *Module) autoAllows(ctx context.Context, rule AutoRule, item PlanItem, env string) bool {
	if item.CandidateID == "" || (item.Action != "update-image" && item.Action != "install-packages") || riskRank[stepRisk(item)] > riskRank[rule.MaxRisk] {
		return false
	}
	if !autoPinned(item, env) {
		return false
	}
	var source string
	if m.DB.QueryRow(ctx, `SELECT source FROM vuln_candidates WHERE id::text=$1`, item.CandidateID).Scan(&source) != nil || !slices.Contains(rule.Sources, source) {
		return false
	}
	for _, c := range item.Changes {
		if c.Kind == "git" || c.Kind == "manual" {
			return false
		}
	}
	for _, p := range item.Packages {
		if rebootPackages.MatchString(p.Name) && !rule.Reboot {
			return false
		}
	}
	for _, f := range item.Findings {
		if len(rule.Priorities) > 0 && !slices.Contains(rule.Priorities, f.Bucket) {
			return false
		}
	}
	return true
}

// autoPinned says whether a step is pinned to exactly one server, env, and
// changes nothing on another.
func autoPinned(item PlanItem, env string) bool {
	if len(item.Places) != 1 || item.Places[0].EnvironmentID != env {
		return false
	}
	for _, c := range item.Changes {
		if c.EnvironmentID != env {
			return false
		}
	}
	return true
}

// rechecks lists findings without a fix that are due to be checked again.
func (m *Module) rechecks(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + fmt.Sprint(len(args))
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+findingColumns+findingFrom+`WHERE `+openFilter+` AND f.recheck_at IS NOT NULL AND f.recheck_at<=now() AND `+sc.artifactClause("a.id", arg)+` ORDER BY f.recheck_at,f.priority DESC LIMIT 200`, args...)
	if err != nil {
		platform.Error(w, 500, "Could not load findings")
		return
	}
	defer rows.Close()
	out := []Finding{}
	for rows.Next() {
		var f Finding
		if err = scanFinding(rows, &f); err != nil {
			platform.Error(w, 500, "Could not load findings")
			return
		}
		out = append(out, f)
	}
	platform.JSON(w, 200, out)
}

// queueRechecks checks again, when the policy checks automatically, the
// servers of findings whose recheck date has come.
func (m *Module) queueRechecks(ctx context.Context) error {
	g, err := m.governance(ctx)
	if err != nil || !g.Patching.AutoCheck {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT l.environment_id::text FROM vuln_findings f JOIN vuln_links l ON l.artifact_id=f.artifact_id
 WHERE f.resolved_at IS NULL AND NOT f.disputed AND f.recheck_at IS NOT NULL AND f.recheck_at<=$1`, m.now())
	if err != nil {
		return err
	}
	envs := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			envs = append(envs, id)
		}
	}
	rows.Close()
	for _, env := range envs {
		m.queueCandidates(ctx, env)
	}
	return nil
}
