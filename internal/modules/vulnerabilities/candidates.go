package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/vulnscan"
)

// candidateSchema is the seventh schema version: fix candidates (updates
// that could fix a finding) with a verdict for each finding, and each
// finding's fix state. See docs/design/vulnerability-remediation.md.
const candidateSchema = `CREATE TABLE vuln_candidates(id uuid PRIMARY KEY,subject_kind text NOT NULL,subject_key text NOT NULL,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,artifact_id uuid NOT NULL REFERENCES vuln_artifacts(id) ON DELETE CASCADE,
 source text NOT NULL,current text NOT NULL,candidate text NOT NULL,detail jsonb NOT NULL DEFAULT '{}',
 candidate_artifact_id uuid REFERENCES vuln_artifacts(id) ON DELETE SET NULL,
 state text NOT NULL CHECK(state IN ('found','checking','checked','failed')),error text NOT NULL DEFAULT '',
 risk text NOT NULL DEFAULT 'medium' CHECK(risk IN ('low','medium','high')),found_at timestamptz NOT NULL DEFAULT now(),checked_at timestamptz,
 UNIQUE(subject_kind,subject_key,artifact_id,source,candidate));
CREATE INDEX vuln_candidates_artifact ON vuln_candidates(artifact_id);
CREATE TABLE vuln_candidate_findings(candidate_id uuid NOT NULL REFERENCES vuln_candidates(id) ON DELETE CASCADE,
 finding_id uuid NOT NULL REFERENCES vuln_findings(id) ON DELETE CASCADE,
 verdict text NOT NULL CHECK(verdict IN ('clears','likely','still-affected','unknown')),evidence text NOT NULL DEFAULT '',PRIMARY KEY(candidate_id,finding_id));
CREATE INDEX vuln_candidate_findings_finding ON vuln_candidate_findings(finding_id);
ALTER TABLE vuln_findings ADD COLUMN fix_state text NOT NULL DEFAULT 'unchecked',ADD COLUMN fix_checked_at timestamptz,ADD COLUMN recheck_at timestamptz;
ALTER TABLE vuln_artifacts ADD COLUMN candidate boolean NOT NULL DEFAULT false;`

// FixStates say whether an update would fix a finding: available (a
// checked candidate no longer has it), likely (a candidate probably fixes
// it but was not checked), update-insufficient (every checked update still
// has it), no-fix (the advisory has no fixed version), no-candidate (there
// is a fix, but no update WeManageIt can apply provides it) or unchecked.
var FixStates = []string{"available", "likely", "update-insufficient", "no-fix", "no-candidate", "unchecked"}

// PatchingPolicy is how fixes are looked for. AutoCheck checks a server's
// findings for fixes after each scan, which pulls candidate images onto it;
// otherwise people check on request. Tags is how far a versioned tag may
// move: patch, minor (default) or major. MaxPerImage limits the tags
// checked per image. KeepPulled keeps candidate images on the server after
// checking them. RecheckDays is when findings without a fix are checked
// again.
type PatchingPolicy struct {
	AutoCheck   bool   `json:"autoCheck"`
	Tags        string `json:"tags"`
	MaxPerImage int    `json:"maxPerImage"`
	KeepPulled  bool   `json:"keepPulled"`
	RecheckDays int    `json:"recheckDays"`
	// Approval is how plans are approved, and Auto the rules that approve
	// and schedule some without a person.
	Approval ApprovalPolicy `json:"approval"`
	Auto     []AutoRule     `json:"auto"`
	// Refresh updates servers' package metadata before checking their
	// packages (agents with -os-updates). Reboot is when a server whose
	// fix needs a restart restarts: window (inside a maintenance window,
	// the default), always (when the run runs) or never. OSV asks OSV
	// where a server's missing fixes are, as notes.
	Refresh bool   `json:"refresh"`
	Reboot  string `json:"reboot"`
	OSV     bool   `json:"osv"`
}

func (p *PatchingPolicy) defaults() {
	if p.Tags == "" {
		p.Tags = "minor"
	}
	if p.MaxPerImage == 0 {
		p.MaxPerImage = 3
	}
	if p.RecheckDays == 0 {
		p.RecheckDays = 7
	}
	if p.Reboot == "" {
		p.Reboot = "window"
	}
	p.Approval.defaults()
	if p.Auto == nil {
		p.Auto = []AutoRule{}
	}
}

func (p PatchingPolicy) validate() error {
	if !slices.Contains([]string{"patch", "minor", "major"}, p.Tags) || p.MaxPerImage < 1 || p.MaxPerImage > 5 || p.RecheckDays < 1 || p.RecheckDays > 365 {
		return errors.New("Patching needs tags patch, minor or major, 1–5 tags per image and a recheck of 1–365 days")
	}
	if p.Reboot != "window" && p.Reboot != "always" && p.Reboot != "never" {
		return errors.New("Restarts are window, always or never")
	}
	if err := p.Approval.validate(); err != nil {
		return err
	}
	if err := validateAuto(p.Auto); err != nil {
		return err
	}
	return nil
}

// CandidateContainer is a container running the vulnerable image, with
// its Compose project and service when it has one.
type CandidateContainer struct {
	Name    string `json:"name"`
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
}

// Introduced is a finding a candidate has that the image it replaces does
// not.
type Introduced struct {
	Advisory string `json:"advisory"`
	Package  string `json:"package"`
	Severity string `json:"severity"`
	KEV      bool   `json:"kev"`
}

// CandidateDetail is what a candidate image is and how it was checked.
// Reference is what a plan deploys; Digest is the registry digest that was
// checked and ImageID the image it pulled; Change is digest (same tag),
// patch, minor or major.
type CandidateDetail struct {
	Reference  string               `json:"reference"`
	Digest     string               `json:"digest"`
	ImageID    string               `json:"imageId"`
	Platform   string               `json:"platform"`
	Change     string               `json:"change"`
	Scan       string               `json:"scan"`
	Stale      bool                 `json:"stale"`
	Containers []CandidateContainer `json:"containers"`
	Introduces []Introduced         `json:"introduces"`
	Removed    bool                 `json:"removed"`
	// App and Plugin say which app release or plugin version runs it.
	App    *CandidateApp    `json:"app,omitempty"`
	Plugin *CandidatePlugin `json:"plugin,omitempty"`
}

// Verdict is what a candidate does for one finding: clears,
// still-affected, likely or unknown, with the evidence.
type Verdict struct {
	FindingID string `json:"findingId"`
	Advisory  string `json:"advisory"`
	Package   string `json:"package"`
	Verdict   string `json:"verdict"`
	Evidence  string `json:"evidence"`
}

// Candidate is an update that could fix findings of an SBOM on a server:
// the same tag at a new digest (image-digest) or a newer tag (image-tag).
type Candidate struct {
	ID                  string          `json:"id"`
	SubjectKind         string          `json:"subjectKind"`
	SubjectKey          string          `json:"subjectKey"`
	EnvironmentID       string          `json:"environmentId"`
	Environment         string          `json:"environment"`
	ArtifactID          string          `json:"artifactId"`
	Source              string          `json:"source"`
	Current             string          `json:"current"`
	Candidate           string          `json:"candidate"`
	Detail              CandidateDetail `json:"detail"`
	CandidateArtifactID string          `json:"candidateArtifactId"`
	State               string          `json:"state"`
	Error               string          `json:"error"`
	Risk                string          `json:"risk"`
	FoundAt             time.Time       `json:"foundAt"`
	CheckedAt           *time.Time      `json:"checkedAt"`
	Clears              int             `json:"clears"`
	StillAffected       int             `json:"stillAffected"`
	Verdicts            []Verdict       `json:"verdicts"`
}

// FixInfo is whether updates would fix a finding, with every candidate's
// verdict for it, and ways to reduce the risk when none does.
type FixInfo struct {
	Suggestions []Suggestion `json:"suggestions"`
	FindingID   string       `json:"findingId"`
	State       string       `json:"state"`
	Fixed       string       `json:"fixed"`
	CheckedAt   *time.Time   `json:"checkedAt"`
	RecheckAt   *time.Time   `json:"recheckAt"`
	Candidates  []Candidate  `json:"candidates"`
}

// CandidateCheck asks for fixes: of a finding (on every server using it),
// of an SBOM, or of a server's findings (environmentId alone).
type CandidateCheck struct {
	EnvironmentID string `json:"environmentId"`
	ArtifactID    string `json:"artifactId"`
	FindingID     string `json:"findingId"`
}

type candidateJob struct {
	Environments []string
	Artifact     string
}

var riskOf = map[string]string{"digest": "low", "patch": "low", "minor": "medium", "major": "high", "app": "medium", "plugin": "medium"}

const candidateColumns = `c.id::text,c.subject_kind,c.subject_key,COALESCE(c.environment_id::text,''),COALESCE(e.name,''),c.artifact_id::text,c.source,c.current,c.candidate,
 c.detail,COALESCE(c.candidate_artifact_id::text,''),c.state,c.error,c.risk,c.found_at,c.checked_at,
 (SELECT count(*) FROM vuln_candidate_findings v WHERE v.candidate_id=c.id AND v.verdict='clears'),
 (SELECT count(*) FROM vuln_candidate_findings v WHERE v.candidate_id=c.id AND v.verdict='still-affected')
 FROM vuln_candidates c LEFT JOIN environments e ON e.id=c.environment_id`

func scanCandidate(row pgx.Row) (Candidate, error) {
	var c Candidate
	var detail []byte
	err := row.Scan(&c.ID, &c.SubjectKind, &c.SubjectKey, &c.EnvironmentID, &c.Environment, &c.ArtifactID, &c.Source, &c.Current, &c.Candidate,
		&detail, &c.CandidateArtifactID, &c.State, &c.Error, &c.Risk, &c.FoundAt, &c.CheckedAt, &c.Clears, &c.StillAffected)
	_ = json.Unmarshal(detail, &c.Detail)
	if c.Detail.Containers == nil {
		c.Detail.Containers = []CandidateContainer{}
	}
	if c.Detail.Introduces == nil {
		c.Detail.Introduces = []Introduced{}
	}
	c.Verdicts = []Verdict{}
	return c, err
}

// loadCandidates reads candidates matching a condition, with their verdicts.
func (m *Module) loadCandidates(ctx context.Context, where string, args ...any) ([]Candidate, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+candidateColumns+` WHERE `+where+` ORDER BY c.artifact_id,CASE c.risk WHEN 'low' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END,c.candidate`, args...)
	if err != nil {
		return nil, err
	}
	out := []Candidate{}
	index := map[string]int{}
	for rows.Next() {
		c, err := scanCandidate(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		index[c.ID] = len(out)
		out = append(out, c)
	}
	rows.Close()
	if err = rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, 0, len(out))
	for _, c := range out {
		ids = append(ids, c.ID)
	}
	vrows, err := m.DB.Query(ctx, `SELECT v.candidate_id::text,v.finding_id::text,f.advisory,f.package,v.verdict,v.evidence FROM vuln_candidate_findings v JOIN vuln_findings f ON f.id=v.finding_id
 WHERE v.candidate_id::text=ANY($1) ORDER BY f.priority DESC,f.advisory`, ids)
	if err != nil {
		return nil, err
	}
	defer vrows.Close()
	for vrows.Next() {
		var candidate string
		var v Verdict
		if err = vrows.Scan(&candidate, &v.FindingID, &v.Advisory, &v.Package, &v.Verdict, &v.Evidence); err != nil {
			return nil, err
		}
		out[index[candidate]].Verdicts = append(out[index[candidate]].Verdicts, v)
	}
	return out, vrows.Err()
}

// fixes answers whether updates would fix a finding.
func (m *Module) fixes(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := FixInfo{FindingID: r.PathValue("id"), Candidates: []Candidate{}}
	var artifact string
	if err := m.DB.QueryRow(ctx, `SELECT artifact_id::text,fix_state,fixed,fix_checked_at,recheck_at FROM vuln_findings WHERE id::text=$1`, out.FindingID).
		Scan(&artifact, &out.State, &out.Fixed, &out.CheckedAt, &out.RecheckAt); err != nil || !m.artifactVisible(ctx, sc, artifact) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	list, err := m.loadCandidates(ctx, `EXISTS(SELECT 1 FROM vuln_candidate_findings v WHERE v.candidate_id=c.id AND v.finding_id::text=$1)`, out.FindingID)
	if err != nil {
		platform.Error(w, 500, "Could not load fix candidates")
		return
	}
	for _, c := range list {
		if sc.environment(c.EnvironmentID) {
			out.Candidates = append(out.Candidates, c)
		}
	}
	out.Suggestions = []Suggestion{}
	if out.State != "available" {
		out.Suggestions = m.suggestions(ctx, out.FindingID)
	}
	platform.JSON(w, 200, out)
}

// candidates lists fix candidates, by server or SBOM.
func (m *Module) candidates(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	list, err := m.loadCandidates(r.Context(), `($1='' OR c.environment_id::text=$1) AND ($2='' OR c.artifact_id::text=$2) AND ($3 OR c.environment_id::text=ANY($4))`,
		q.Get("environment"), q.Get("artifact"), sc.all, sc.envs)
	if err != nil {
		platform.Error(w, 500, "Could not load fix candidates")
		return
	}
	platform.JSON(w, 200, list)
}

// checkCandidates queues a check for fixes.
func (m *Module) checkCandidates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in CandidateCheck
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	sc, ok := m.requestScope(w, r)
	if !ok {
		return
	}
	if in.FindingID != "" {
		if err := m.DB.QueryRow(ctx, `SELECT artifact_id::text FROM vuln_findings WHERE id::text=$1`, in.FindingID).Scan(&in.ArtifactID); err != nil {
			platform.Error(w, 404, "Finding not found")
			return
		}
	}
	envs := []string{}
	switch {
	case in.EnvironmentID != "":
		envs = append(envs, in.EnvironmentID)
	case in.ArtifactID != "":
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT environment_id::text FROM vuln_links WHERE artifact_id::text=$1 AND kind='container' ORDER BY 1`, in.ArtifactID)
		if err != nil {
			platform.Error(w, 500, "Could not load where it is used")
			return
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil && sc.environment(id) {
				envs = append(envs, id)
			}
		}
		rows.Close()
		if len(envs) == 0 {
			platform.Error(w, 400, "No container uses it on a server you may see, so there is nothing to update")
			return
		}
	default:
		platform.Error(w, 400, "Name a finding, an SBOM or a server")
		return
	}
	for _, id := range envs {
		if !sc.environment(id) {
			platform.Error(w, 403, "Choose one of the servers you may see")
			return
		}
		if _, _, err := m.Environments.Get(ctx, id); err != nil {
			platform.Error(w, 404, "Server not found")
			return
		}
	}
	u := platform.CurrentUser(r)
	runner := u
	if u.Role != "admin" {
		var err error
		if runner, err = m.actor(ctx); err != nil {
			platform.Error(w, 409, "No active administrator to run the check")
			return
		}
	}
	j, err := m.Jobs.Enqueue(ctx, runner, "vulnerability.candidates", "vulnerability-candidates:"+strings.Join(envs, ","), "Check for fixes", candidateJob{envs, in.ArtifactID})
	if err == nil {
		platform.Audit(m.DB, r, "vulnerability.candidates.check", strings.Join(envs, ","), "success")
	}
	jobs.Accepted(w, j, err)
}

// queueCandidates checks a server for fixes after a scan, when the policy
// says so.
func (m *Module) queueCandidates(ctx context.Context, environmentID string) {
	g, err := m.governance(ctx)
	if err != nil || !g.Patching.AutoCheck || m.RemoteDigest == nil {
		return
	}
	u, err := m.actor(ctx)
	if err != nil {
		return
	}
	_, _ = m.Jobs.Enqueue(ctx, u, "vulnerability.candidates", "vulnerability-candidates:"+environmentID, "Check for fixes", candidateJob{[]string{environmentID}, ""})
}

// executeCandidates checks servers for fixes.
func (m *Module) executeCandidates(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in candidateJob
	if json.Unmarshal(raw, &in) != nil || len(in.Environments) == 0 {
		return errors.New("Invalid fix check")
	}
	if m.Scanner == nil {
		return errors.New("No vulnerability scanner is configured")
	}
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	failures := []string{}
	for _, id := range in.Environments {
		if err := m.checkEnvironment(ctx, id, in.Artifact, g.Patching, out); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failures = append(failures, err.Error())
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	if err := m.autoPlans(ctx, in.Environments, out); err != nil {
		return err
	}
	fmt.Fprintln(out, "Check complete.")
	return nil
}

// imageSubject is a vulnerable image reference on a server and the
// containers running it.
type imageSubject struct {
	artifact, reference, platform string
	digests                       []string
	containers                    []CandidateContainer
}

type imageCandidate struct {
	source, reference, digest, change string
	app                               *CandidateApp
	plugin                            *CandidatePlugin
}

// checkEnvironment finds and checks candidates for the vulnerable images
// containers run on a server: the same tag at a newer digest, and newer
// tags on the same track.
func (m *Module) checkEnvironment(ctx context.Context, environmentID, artifact string, p PatchingPolicy, out io.Writer) error {
	env, credentials, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		return errors.New("The server was deleted")
	}
	if env.Kind == "kubernetes" {
		return errors.New(env.Name + " is a Kubernetes cluster; fixes are checked for Docker servers")
	}
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,l.reference,a.platform,a.digests,l.resource FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id
 WHERE l.environment_id::text=$1 AND l.kind='container' AND a.kind='image' AND ($2='' OR a.id::text=$2)
 AND EXISTS(SELECT 1 FROM vuln_findings f WHERE f.artifact_id=a.id AND f.resolved_at IS NULL AND NOT f.disputed) ORDER BY l.reference,l.resource`, environmentID, artifact)
	if err != nil {
		return err
	}
	subjects := []*imageSubject{}
	byKey := map[string]*imageSubject{}
	for rows.Next() {
		var s imageSubject
		var digests []byte
		var container string
		if err = rows.Scan(&s.artifact, &s.reference, &s.platform, &digests, &container); err != nil {
			rows.Close()
			return err
		}
		key := s.artifact + " " + s.reference
		if byKey[key] == nil {
			_ = json.Unmarshal(digests, &s.digests)
			byKey[key] = &s
			subjects = append(subjects, &s)
		}
		byKey[key].containers = append(byKey[key].containers, CandidateContainer{Name: container})
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	fmt.Fprintf(out, "Checking %s for fixes: %d vulnerable images in use.\n", env.Name, len(subjects))
	// The server's own packages, through its agent.
	hostErr := m.checkHost(ctx, env, artifact, p, out)
	if len(subjects) == 0 {
		return hostErr
	}
	e, err := containers.NewEngine(ctx, env, credentials, m.Environments.AgentTransport)
	if err != nil {
		return err
	}
	defer e.Close()
	e.HTTP.Timeout = 0
	// Compose projects and services, for how a plan would update them, and
	// the apps and plugins that manage what runs.
	projects := map[string]*project{}
	if b, err := e.Call(ctx, "GET", "/containers/json?all=true", nil); err == nil {
		var list []struct {
			Names  []string
			Image  string
			Labels map[string]string
		}
		_ = json.Unmarshal(b, &list)
		labels := map[string]map[string]string{}
		for _, c := range list {
			if len(c.Names) > 0 {
				labels[strings.TrimPrefix(c.Names[0], "/")] = c.Labels
			}
			if name, service := c.Labels["com.docker.compose.project"], c.Labels["com.docker.compose.service"]; name != "" && service != "" {
				if projects[name] == nil {
					projects[name] = &project{name: name, services: map[string]string{}}
				}
				projects[name].services[service] = c.Image
			}
		}
		for _, s := range subjects {
			for i, c := range s.containers {
				s.containers[i].Project, s.containers[i].Service = labels[c.Name]["com.docker.compose.project"], labels[c.Name]["com.docker.compose.service"]
			}
		}
	}
	var plugins []PluginImages
	if m.Apps != nil {
		apps, err := m.Apps.Apps(ctx)
		if err != nil {
			fmt.Fprintf(out, "  Apps that plugins manage could not be read: %v\n", err)
		}
		matchApps(apps, projects, out)
		if plugins, err = m.Apps.Images(ctx); err != nil {
			fmt.Fprintf(out, "  Plugin images could not be read: %v\n", err)
		}
	}
	failures := []string{}
	touched := []string{}
	complete := map[string]bool{}
	for _, s := range subjects {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !slices.Contains(touched, s.artifact) {
			touched = append(touched, s.artifact)
			complete[s.artifact] = true
		}
		// An app's or plugin's images follow its releases, not their own
		// tags: only a rebuilt tag is looked for besides them.
		var found []imageCandidate
		var problems []string
		app := (*project)(nil)
		if c := s.containers[0]; c.Project != "" && projects[c.Project] != nil && projects[c.Project].app != nil {
			app = projects[c.Project]
		}
		plugin, owner, problem := m.pluginCandidate(ctx, env.ID, plugins, s)
		switch {
		case app != nil:
			found, problems = m.findImageCandidates(ctx, env.ID, s, p, false)
			more, why := m.appCandidates(ctx, env.ID, app, s, p.MaxPerImage, out)
			found, problems = append(found, more...), append(problems, why...)
		case owner != nil:
			found, problems = m.findImageCandidates(ctx, env.ID, s, p, false)
			if plugin != nil {
				found = append(found, *plugin)
			} else if problem != "" {
				problems = append(problems, problem)
			} else {
				fmt.Fprintf(out, "  %s: the %s plugin runs it, and no newer version of the plugin runs another image.\n", s.reference, owner.Name)
			}
		default:
			found, problems = m.findImageCandidates(ctx, env.ID, s, p, true)
		}
		for _, problem := range problems {
			fmt.Fprintf(out, "  %s: %s\n", s.reference, problem)
			complete[s.artifact] = false
		}
		if len(found) == 0 && len(problems) == 0 && app == nil && owner == nil {
			fmt.Fprintf(out, "  %s: no newer image on its track.\n", s.reference)
		}
		kept := []string{}
		for _, c := range found {
			id, err := m.checkImageCandidate(ctx, e, env, s, c, p, out)
			if id != "" {
				kept = append(kept, id)
			}
			if err != nil {
				complete[s.artifact] = false
				failures = append(failures, s.reference+" → "+c.reference+": "+err.Error())
			}
		}
		// Candidates no longer offered (a newer digest or tag replaced them).
		if _, err = m.DB.Exec(ctx, `DELETE FROM vuln_candidates WHERE subject_kind='image' AND subject_key=$1 AND artifact_id::text=$2 AND NOT (id::text=ANY($3))`,
			env.ID+" "+s.reference, s.artifact, kept); err != nil {
			return err
		}
	}
	for _, a := range touched {
		if err = m.updateFixStates(ctx, []string{a}, complete[a], p.RecheckDays); err != nil {
			return err
		}
	}
	if hostErr != nil {
		failures = append(failures, hostErr.Error())
	}
	if len(failures) > 0 {
		return fmt.Errorf("Some fixes of %s could not be checked: %s", env.Name, strings.Join(failures, "; "))
	}
	return nil
}

// containsDigest reports whether an image's repository digests include a
// registry digest.
func containsDigest(digests []string, digest string) bool {
	for _, d := range digests {
		if strings.HasSuffix(d, "@"+digest) {
			return true
		}
	}
	return false
}

// findImageCandidates asks the registry for the reference's current digest
// and its newer tags.
func (m *Module) findImageCandidates(ctx context.Context, environmentID string, s *imageSubject, p PatchingPolicy, withTags bool) ([]imageCandidate, []string) {
	out, problems := []imageCandidate{}, []string{}
	name, tag, digest := splitImage(s.reference)
	if strings.HasPrefix(s.reference, "sha256:") || (tag == "" && digest != "") {
		return out, []string{"it runs by image ID or digest alone, so there is no tag to update"}
	}
	if tag == "" {
		tag = "latest"
	}
	pinned := digest != ""
	if m.RemoteDigest == nil {
		return out, []string{"registries are unavailable"}
	}
	remote := func(t string) (string, error) {
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return m.RemoteDigest(callCtx, environmentID, name+":"+t)
	}
	d, err := remote(tag)
	switch {
	case err != nil:
		problems = append(problems, "the registry did not say what "+tag+" is now: "+err.Error())
	case !containsDigest(s.digests, d) && d != digest:
		ref := name + ":" + tag
		if pinned {
			ref += "@" + d
		}
		out = append(out, imageCandidate{source: "image-digest", reference: ref, digest: d, change: "digest"})
	}
	if m.RemoteTags == nil || !withTags {
		return out, problems
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Minute)
	tags, err := m.RemoteTags(callCtx, environmentID, name+":"+tag)
	cancel()
	if err != nil {
		return out, append(problems, "the registry did not list tags: "+err.Error())
	}
	for _, t := range newerTags(tag, tags, p.Tags, p.MaxPerImage) {
		d, err := remote(t.Tag)
		if err != nil {
			problems = append(problems, t.Tag+": "+err.Error())
			continue
		}
		ref := name + ":" + t.Tag
		if pinned {
			ref += "@" + d
		}
		out = append(out, imageCandidate{source: "image-tag", reference: ref, digest: d, change: t.Change})
	}
	return out, problems
}

// inspectImage reads an image's ID and platform, or "" when the server
// does not have it.
func inspectImage(ctx context.Context, e *containers.Engine, ref string) (id, platformName string) {
	b, err := e.Call(ctx, "GET", "/images/"+url.PathEscape(ref)+"/json", nil)
	if err != nil {
		return "", ""
	}
	var image struct {
		ID                        string `json:"Id"`
		Os, Architecture, Variant string
	}
	if json.Unmarshal(b, &image) != nil {
		return "", ""
	}
	platformName = image.Os + "/" + image.Architecture
	if image.Variant != "" {
		platformName += "/" + image.Variant
	}
	return image.ID, platformName
}

// matchArtifact matches an SBOM against the advisory database without
// recording anything, as candidates are compared.
func (m *Module) matchArtifact(ctx context.Context, id string) (vulnscan.Report, bool, error) {
	var stored []byte
	if err := m.DB.QueryRow(ctx, `SELECT sbom FROM vuln_artifacts WHERE id::text=$1`, id).Scan(&stored); err != nil {
		return vulnscan.Report{}, false, errors.New("The SBOM was deleted")
	}
	sbom, err := decompress(stored)
	if err != nil {
		return vulnscan.Report{}, false, err
	}
	dir, err := m.workdir()
	if err != nil {
		return vulnscan.Report{}, false, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "sbom.json")
	if err = os.WriteFile(file, sbom, 0600); err != nil {
		return vulnscan.Report{}, false, err
	}
	report, err := m.matchSBOM(ctx, sbom, file)
	if err != nil {
		return report, false, err
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return report, false, err
	}
	return report, m.stale(&report.DB, settings), nil
}

// checkImageCandidate pulls a candidate image by its digest (so the tag the
// server runs does not move), makes its SBOM, matches it and records a
// verdict for each open finding of the image it would replace. A candidate
// pulled only for the check is removed again unless the policy keeps it.
func (m *Module) checkImageCandidate(ctx context.Context, e *containers.Engine, env environments.Environment, s *imageSubject, c imageCandidate, p PatchingPolicy, out io.Writer) (string, error) {
	detail := CandidateDetail{Reference: c.reference, Digest: c.digest, Change: c.change, Containers: s.containers, Introduces: []Introduced{}, App: c.app, Plugin: c.plugin}
	var id string
	raw, _ := json.Marshal(detail)
	if err := m.DB.QueryRow(ctx, `INSERT INTO vuln_candidates(id,subject_kind,subject_key,environment_id,artifact_id,source,current,candidate,detail,state,risk)
 VALUES($1,'image',$2,$3,$4,$5,$6,$7,$8,'checking',$9)
 ON CONFLICT(subject_kind,subject_key,artifact_id,source,candidate) DO UPDATE SET detail=EXCLUDED.detail,state='checking',error='',risk=EXCLUDED.risk RETURNING id::text`,
		platform.ID(), env.ID+" "+s.reference, env.ID, s.artifact, c.source, s.reference, c.reference, raw, riskOf[c.change]).Scan(&id); err != nil {
		return "", err
	}
	verdicts := []Verdict{}
	findings, err := m.artifactFindings(ctx, s.artifact)
	if err != nil {
		return id, err
	}
	fail := func(reason string) (string, error) {
		for _, f := range findings {
			verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "unknown", Evidence: reason})
		}
		raw, _ := json.Marshal(detail)
		if err := m.saveVerdicts(ctx, id, verdicts); err != nil {
			return id, err
		}
		_, err := m.DB.Exec(ctx, `UPDATE vuln_candidates SET state='failed',error=$2,detail=$3,checked_at=now() WHERE id=$1`, id, reason, raw)
		fmt.Fprintf(out, "  %s: %s\n", c.reference, reason)
		if err != nil {
			return id, err
		}
		return id, errors.New(reason)
	}
	name, _, _ := splitImage(c.reference)
	pullRef := name + "@" + c.digest
	existing, _ := inspectImage(ctx, e, pullRef)
	if existing == "" {
		if m.Pull == nil {
			return fail("Pulls are unavailable")
		}
		fmt.Fprintf(out, "  Pulling %s to check it.\n", pullRef)
		if err = m.Pull(ctx, env.ID, pullRef, out); err != nil {
			return fail("Could not pull it: " + err.Error())
		}
	}
	imageID, platformName := inspectImage(ctx, e, pullRef)
	if imageID == "" {
		return fail("The pulled image is not on the server")
	}
	detail.ImageID, detail.Platform = imageID, platformName
	if s.platform != "" && platformName != s.platform {
		return fail(fmt.Sprintf("It is a %s image; the container runs %s", platformName, s.platform))
	}
	artifactID, created, err := m.imageArtifact(ctx, e, imageID, true, out)
	if err != nil {
		return fail("No SBOM: " + err.Error())
	}
	if created {
		// An image that only a check pulled is not in use; its findings are
		// not recorded until a scan finds it running.
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_artifacts SET candidate=true WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM vuln_links WHERE artifact_id=$1)`, artifactID); err != nil {
			return id, err
		}
	}
	report, stale, err := m.matchArtifact(ctx, artifactID)
	if err != nil {
		return fail("Could not match it: " + err.Error())
	}
	if report.Coverage == "unsupported" {
		return fail("The scanner supports nothing in it: " + strings.Join(report.Notes, "; "))
	}
	detail.Stale = stale
	detail.Scan = report.Scanner + " " + report.Version + " with " + describeDB(&report.DB)
	open := map[string]vulnscan.Finding{}
	for _, f := range report.Findings {
		open[f.Advisory+"\x00"+f.Package] = f
	}
	had := map[string]bool{}
	for _, f := range findings {
		had[f.Advisory+"\x00"+f.Package] = true
		v := Verdict{FindingID: f.ID, Verdict: "clears", Evidence: fmt.Sprintf("Not reported in %s (%s) by %s", c.reference, short(imageID), detail.Scan)}
		if n, ok := open[f.Advisory+"\x00"+f.Package]; ok {
			v.Verdict, v.Evidence = "still-affected", fmt.Sprintf("Still reported in %s: %s %s", c.reference, n.Package, n.Installed)
		}
		if stale {
			v.Evidence += " (the advisory database is stale)"
		}
		verdicts = append(verdicts, v)
	}
	// What the candidate brings that the current image does not have.
	keys := make([]string, 0, len(open))
	for k := range open {
		if !had[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := open[k]
		var kev bool
		_ = m.DB.QueryRow(ctx, `SELECT kev FROM vuln_intel WHERE cve=$1`, f.Advisory).Scan(&kev)
		detail.Introduces = append(detail.Introduces, Introduced{f.Advisory, f.Package, f.Severity, kev})
	}
	sort.SliceStable(detail.Introduces, func(i, j int) bool {
		a, b := detail.Introduces[i], detail.Introduces[j]
		if a.KEV != b.KEV {
			return a.KEV
		}
		return slices.Index(vulnscan.Severities, a.Severity) < slices.Index(vulnscan.Severities, b.Severity)
	})
	detail.Introduces = detail.Introduces[:min(len(detail.Introduces), 50)]
	// Remove what the check pulled, unless something runs it.
	if existing == "" && !p.KeepPulled {
		if images, err := inventory(ctx, e, "containers"); err == nil && images[imageID] == nil {
			if _, err := e.Call(ctx, "DELETE", "/images/"+url.PathEscape(imageID)+"?force=false", nil); err == nil {
				detail.Removed = true
				fmt.Fprintf(out, "  Removed %s again after checking it.\n", short(imageID))
			} else {
				fmt.Fprintf(out, "  %s stays on the server: %v\n", short(imageID), err)
			}
		}
	}
	risk := riskOf[c.change]
	for _, n := range detail.Introduces {
		if n.KEV || n.Severity == "CRITICAL" {
			risk = "high"
		}
	}
	if err = m.saveVerdicts(ctx, id, verdicts); err != nil {
		return id, err
	}
	raw, _ = json.Marshal(detail)
	if _, err = m.DB.Exec(ctx, `UPDATE vuln_candidates SET state='checked',detail=$2,candidate_artifact_id=$3,risk=$4,checked_at=now() WHERE id=$1`, id, raw, artifactID, risk); err != nil {
		return id, err
	}
	clears := 0
	for _, v := range verdicts {
		if v.Verdict == "clears" {
			clears++
		}
	}
	fmt.Fprintf(out, "  %s → %s: clears %d of %d findings", s.reference, c.reference, clears, len(verdicts))
	if len(detail.Introduces) > 0 {
		fmt.Fprintf(out, ", adds %d", len(detail.Introduces))
	}
	fmt.Fprintln(out, ".")
	return id, nil
}

func (m *Module) saveVerdicts(ctx context.Context, candidate string, verdicts []Verdict) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM vuln_candidate_findings WHERE candidate_id=$1`, candidate); err != nil {
		return err
	}
	for _, v := range verdicts {
		if _, err = tx.Exec(ctx, `INSERT INTO vuln_candidate_findings(candidate_id,finding_id,verdict,evidence) VALUES($1,$2,$3,$4)`, candidate, v.FindingID, v.Verdict, v.Evidence); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// artifactFindings lists an SBOM's unresolved, undisputed findings.
func (m *Module) artifactFindings(ctx context.Context, artifact string) ([]PlanFinding, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,advisory,package,installed,fixed,status,bucket,kev FROM vuln_findings WHERE artifact_id::text=$1 AND resolved_at IS NULL AND NOT disputed ORDER BY priority DESC,advisory`, artifact)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PlanFinding{}
	for rows.Next() {
		var f PlanFinding
		if err = rows.Scan(&f.ID, &f.Advisory, &f.Package, &f.Installed, &f.Fixed, &f.Status, &f.Bucket, &f.KEV); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// updateFixStates sets the fix state of SBOMs' open findings from their
// candidates' verdicts. complete says every candidate source answered, so
// a finding with none has no candidate (rather than not being checked).
// Findings without a fix get a recheck date.
func (m *Module) updateFixStates(ctx context.Context, artifacts []string, complete bool, recheckDays int) error {
	_, err := m.DB.Exec(ctx, `WITH v AS (SELECT f.id,f.fixed,
   bool_or(cf.verdict='clears') AS clears,bool_or(cf.verdict='likely') AS likely,bool_or(cf.verdict='still-affected') AS still,bool_or(cf.verdict='unknown') AS unknown
  FROM vuln_findings f LEFT JOIN vuln_candidate_findings cf ON cf.finding_id=f.id
  WHERE f.artifact_id::text=ANY($1) AND f.resolved_at IS NULL GROUP BY f.id,f.fixed),
 s AS (SELECT id,CASE WHEN clears THEN 'available' WHEN likely THEN 'likely' WHEN fixed='' THEN 'no-fix'
   WHEN unknown OR NOT $2 THEN 'unchecked' WHEN still THEN 'update-insufficient' ELSE 'no-candidate' END AS state FROM v)
 UPDATE vuln_findings f SET fix_state=s.state,fix_checked_at=$3::timestamptz,
  recheck_at=CASE WHEN s.state IN ('no-fix','no-candidate','update-insufficient') THEN $3::timestamptz+make_interval(days => $4::int) END
 FROM s WHERE s.id=f.id`, artifacts, complete, m.now(), recheckDays)
	return err
}
