package vulnerabilities

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// hostSchema is the ninth schema version: changes that wait for a server
// to restart.
const hostSchema = `ALTER TABLE vuln_changes ADD COLUMN kind text NOT NULL DEFAULT 'git' CHECK(kind IN ('git','restart'));`

// PackageChange is a package a step installs: from the installed version
// to the version the server's package manager offers, checked against the
// advisory's fix.
type PackageChange struct {
	Name       string `json:"name"`
	From       string `json:"from"`
	To         string `json:"to"`
	Fixed      string `json:"fixed"`
	Repository string `json:"repository,omitempty"`
	Security   bool   `json:"security,omitempty"`
	Compare    string `json:"compare,omitempty"`
	Evidence   string `json:"evidence,omitempty"`
}

// HostCandidate is what a server's package manager offers for its
// vulnerable packages.
type HostCandidate struct {
	Manager    string          `json:"manager"`
	MetadataAt *time.Time      `json:"metadataAt"`
	Refreshed  bool            `json:"refreshed"`
	Packages   []PackageChange `json:"packages"`
	Reboot     bool            `json:"reboot"`
	Notes      []string        `json:"notes"`
}

// rebootPackages are packages that take effect only after a restart: the
// kernel, microcode, and libraries PID 1 and everything else load.
var rebootPackages = regexp.MustCompile(`^(linux|linux-image.*|linux-modules.*|linux-lts|linux-zen|linux-hardened|kernel|kernel-core|kernel-modules.*|kernel-default|intel-microcode|amd64-microcode|amd-ucode|intel-ucode|microcode_ctl|ucode-.*|linux-firmware|glibc|libc6|libc-bin|musl|systemd|libsystemd0|systemd-libs|dbus|dbus-daemon|libdbus-1-3)$`)

// osvNote asks OSV (when the policy allows it) where an advisory is fixed
// for a package, to explain why a server has no fixed package.
func (m *Module) osvNote(ctx context.Context, advisory, pkg string) string {
	base := m.OSVURL
	if base == "" {
		base = "https://api.osv.dev"
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/v1/vulns/"+url.PathEscape(advisory), nil)
	if err != nil {
		return ""
	}
	client := m.OSVClient
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var v struct {
		Affected []struct {
			Package struct{ Ecosystem, Name string }
			Ranges  []struct {
				Events []map[string]string
			}
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&v) != nil {
		return ""
	}
	fixes := []string{}
	for _, a := range v.Affected {
		if a.Package.Name != pkg {
			continue
		}
		for _, r := range a.Ranges {
			for _, e := range r.Events {
				if e["fixed"] != "" {
					fixes = append(fixes, a.Package.Ecosystem+" "+e["fixed"])
				}
			}
		}
	}
	if len(fixes) == 0 {
		return ""
	}
	return fmt.Sprintf("OSV: %s is fixed in %s for %s", advisory, strings.Join(fixes, ", "), pkg)
}

// checkHost asks a server's package manager, through its agent, which
// versions it would install for packages with findings, and records a
// verdict per finding: clears when the version reaches the advisory's fix
// by the distribution's own comparison, still-affected when it does not,
// likely when it is newer but could not be compared.
func (m *Module) checkHost(ctx context.Context, env environments.Environment, artifact string, p PatchingPolicy, out io.Writer) error {
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok || m.OSCandidates == nil {
		return nil
	}
	var hostArtifact string
	err := m.DB.QueryRow(ctx, `SELECT a.id::text FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id WHERE l.environment_id::text=$1 AND l.kind='host' AND ($2='' OR a.id::text=$2) LIMIT 1`, env.ID, artifact).Scan(&hostArtifact)
	if err != nil {
		return nil
	}
	findings, err := m.artifactFindings(ctx, hostArtifact)
	if err != nil {
		return err
	}
	queries := []agentprotocol.CandidateQuery{}
	seen := map[string]bool{}
	for _, f := range findings {
		key := f.Package + "\x00" + f.Fixed
		if f.Fixed == "" || seen[key] || !agentprotocol.PackageName.MatchString(f.Package) || !agentprotocol.PackageVersion.MatchString(f.Fixed) {
			continue
		}
		seen[key] = true
		queries = append(queries, agentprotocol.CandidateQuery{Name: f.Package, Installed: f.Installed, Fixed: f.Fixed})
	}
	fmt.Fprintf(out, "Checking %s's own packages: %d with a fixed version.\n", env.Name, len(queries))
	detail := HostCandidate{Packages: []PackageChange{}, Notes: []string{}}
	verdicts := []Verdict{}
	state, problem := "checked", ""
	if len(queries) > 0 {
		res, err := m.OSCandidates(ctx, agent, agentprotocol.OSCandidatesRequest{Packages: queries[:min(len(queries), 500)], Refresh: p.Refresh})
		detail.Manager, detail.MetadataAt, detail.Refreshed = res.Manager, res.MetadataAt, res.Refreshed
		if err != nil {
			state, problem = "failed", err.Error()
			fmt.Fprintf(out, "  %s\n", problem)
		}
		offered := map[string]agentprotocol.PackageCandidate{}
		for _, c := range res.Candidates {
			offered[c.Name+"\x00"+c.Fixed] = c
			if c.Newer {
				detail.Packages = append(detail.Packages, PackageChange{Name: c.Name, From: c.Installed, To: c.Candidate, Fixed: c.Fixed, Repository: c.Repository, Security: c.Security, Compare: c.Compare, Evidence: c.Evidence})
				if rebootPackages.MatchString(c.Name) {
					detail.Reboot = true
				}
			}
		}
		for _, f := range findings {
			if f.Fixed == "" {
				continue
			}
			c, ok := offered[f.Package+"\x00"+f.Fixed]
			switch {
			case state == "failed":
				verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "unknown", Evidence: problem})
			case !ok || !c.Newer:
				// No newer package: no verdict, so the finding has no candidate.
				if p.OSV {
					if note := m.osvNote(ctx, f.Advisory, f.Package); note != "" && !slices.Contains(detail.Notes, note) {
						detail.Notes = append(detail.Notes, note)
					}
				}
			case c.Compare == "ge":
				verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "clears", Evidence: fmt.Sprintf("%s offers %s %s from %s, at or above the fix %s (%s)", res.Manager, c.Name, c.Candidate, firstNonEmpty(c.Repository, "its repositories"), c.Fixed, c.Evidence)})
			case c.Compare == "lt":
				verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "still-affected", Evidence: fmt.Sprintf("%s offers %s %s, below the fix %s (%s)", res.Manager, c.Name, c.Candidate, c.Fixed, c.Evidence)})
				if p.OSV {
					if note := m.osvNote(ctx, f.Advisory, f.Package); note != "" && !slices.Contains(detail.Notes, note) {
						detail.Notes = append(detail.Notes, note)
					}
				}
			default:
				verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "likely", Evidence: fmt.Sprintf("%s offers %s %s, newer than %s; it could not be compared with the fix %s", res.Manager, c.Name, c.Candidate, c.Installed, c.Fixed)})
			}
		}
	}
	sort.Slice(detail.Packages, func(i, j int) bool { return detail.Packages[i].Name < detail.Packages[j].Name })
	risk := "low"
	for _, c := range detail.Packages {
		if !c.Security {
			risk = "medium"
		}
	}
	if detail.Reboot {
		risk = "high"
	}
	raw, _ := json.Marshal(detail)
	var id string
	if err = m.DB.QueryRow(ctx, `INSERT INTO vuln_candidates(id,subject_kind,subject_key,environment_id,artifact_id,source,current,candidate,detail,state,error,risk,checked_at)
 VALUES($1,'host',$2,$9,$3,'os-package',$4,'packages',$5,$6,$7,$8,now())
 ON CONFLICT(subject_kind,subject_key,artifact_id,source,candidate) DO UPDATE SET detail=EXCLUDED.detail,state=EXCLUDED.state,error=EXCLUDED.error,risk=EXCLUDED.risk,checked_at=now() RETURNING id::text`,
		platform.ID(), env.ID, hostArtifact, env.Name, raw, state, problem, risk, env.ID).Scan(&id); err != nil {
		return err
	}
	if err = m.saveVerdicts(ctx, id, verdicts); err != nil {
		return err
	}
	clears := 0
	for _, v := range verdicts {
		if v.Verdict == "clears" {
			clears++
		}
	}
	fmt.Fprintf(out, "  %d newer packages; they clear %d findings.\n", len(detail.Packages), clears)
	if err = m.updateFixStates(ctx, []string{hostArtifact}, state != "failed", p.RecheckDays); err != nil {
		return err
	}
	if problem != "" {
		return errors.New(env.Name + "'s packages: " + problem)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// hostPlan is the plan item for a server's checked packages: install the
// versions that clear findings.
func (m *Module) hostPlan(ctx context.Context, a *planArtifact) (*PlanItem, []PlanFinding, error) {
	list, err := m.loadCandidates(ctx, `c.state='checked' AND c.subject_kind='host' AND c.artifact_id::text=$1`, a.id)
	if err != nil || len(list) == 0 {
		return nil, a.findings, err
	}
	c := list[0]
	var detail HostCandidate
	if err = m.DB.QueryRow(ctx, `SELECT detail FROM vuln_candidates WHERE id::text=$1`, c.ID).Scan(&detail); err != nil {
		return nil, a.findings, err
	}
	clears := map[string]bool{}
	for _, v := range c.Verdicts {
		if v.Verdict == "clears" {
			clears[v.FindingID] = true
		}
	}
	item := &PlanItem{ArtifactID: a.id, Kind: a.kind, Target: a.name, Action: "install-packages", CandidateID: c.ID, Risk: c.Risk, Findings: []PlanFinding{}, Packages: []PackageChange{}}
	rest := []PlanFinding{}
	wanted := map[string]bool{}
	for _, f := range a.findings {
		if clears[f.ID] {
			item.Findings = append(item.Findings, f)
			wanted[f.Package] = true
		} else {
			rest = append(rest, f)
		}
	}
	if len(item.Findings) == 0 {
		return nil, rest, nil
	}
	installs := []string{}
	for _, p := range detail.Packages {
		if wanted[p.Name] && !slices.ContainsFunc(item.Packages, func(x PackageChange) bool { return x.Name == p.Name }) {
			item.Packages = append(item.Packages, p)
			installs = append(installs, p.Name+" "+p.From+" â†’ "+p.To)
		}
	}
	reboot := ""
	for _, p := range item.Packages {
		if rebootPackages.MatchString(p.Name) {
			reboot = "; the server restarts afterwards, in a maintenance window"
		}
	}
	item.Detail = fmt.Sprintf("Install %d packages at the versions %s offers, checked to include the fixes: %s. Then restart the services still running old files%s", len(item.Packages), firstNonEmpty(detail.Manager, "the package manager"), strings.Join(installs, ", "), reboot)
	family := strings.ToLower(strings.Fields(a.os + " x")[0])
	names, versions := []string{}, map[string]string{}
	for _, p := range item.Packages {
		names, versions[p.Name] = append(names, p.Name), p.To
	}
	if commands, err := agentprotocol.InstallCommands(family, names, versions, false); err == nil {
		lines := []string{}
		for _, c := range commands {
			lines = append(lines, strings.Join(c, " "))
		}
		item.Command = strings.Join(lines, " && ")
	}
	return item, rest, nil
}

// HostSteps are what a host step did beyond installing: the units and
// containers restarted and the server restart.
type HostSteps struct {
	Restarted  []string   `json:"restarted"`
	Failed     []string   `json:"failed"`
	Containers []string   `json:"containers"`
	Other      []string   `json:"other"`
	Reboot     string     `json:"reboot"`
	BootBefore *time.Time `json:"bootBefore,omitempty"`
	BootAfter  *time.Time `json:"bootAfter,omitempty"`
	Pending    bool       `json:"pending"`
}

// packageVersions are a host step's packages before and after it, nil
// where the server's package manager could not say.
type packageVersions struct {
	before, after []agentprotocol.PackageCandidate
}

// installPackages installs a host step's packages at their checked
// versions, restarts the services and containers still running replaced
// files, and restarts the server when it needs it: at once inside a
// maintenance window, or flagged for the next one. When the install
// changed no package, nothing is restarted.
func (m *Module) installPackages(ctx context.Context, item PlanItem, env environments.Environment, e *containers.Engine, g Governance, out io.Writer) (HostSteps, packageVersions, error) {
	steps := HostSteps{Restarted: []string{}, Failed: []string{}, Containers: []string{}, Other: []string{}}
	var v packageVersions
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok || m.OSInstall == nil {
		return steps, v, errors.New("Package installs need the WeManageIt agent with -host-root and -os-updates")
	}
	var os string
	_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, item.ArtifactID).Scan(&os)
	family := strings.ToLower(strings.Fields(os + " unknown")[0])
	names, versions := []string{}, map[string]string{}
	for _, p := range item.Packages {
		names, versions[p.Name] = append(names, p.Name), p.To
	}
	queries := packageQueries(item)
	v.before = m.installedPackages(ctx, agent, queries)
	fmt.Fprintf(out, "  Installing %d packages at their checked versions.\n", len(names))
	if err := m.OSInstall(ctx, agent, agentprotocol.OSUpdate{Family: family, Packages: names, Versions: versions}, out); err != nil {
		return steps, v, fmt.Errorf("The install failed: %w", err)
	}
	if v.before != nil {
		v.after = m.installedPackages(ctx, agent, queries)
	}
	if packagesUnchanged(v.before, v.after) {
		steps.Reboot = "not needed"
		return steps, v, nil
	}
	reboot := false
	reasons := []string{}
	for _, n := range names {
		if rebootPackages.MatchString(n) {
			reboot = true
			reasons = append(reasons, n+" changed")
		}
	}
	if m.OSProcesses != nil {
		procs, err := m.OSProcesses(ctx, agent, names)
		switch {
		case err != nil:
			fmt.Fprintf(out, "  Could not tell which services run the old files: %v\n", err)
		default:
			if !procs.Visible {
				fmt.Fprintln(out, "  The agent does not see the server's processes (give its container pid: host); restart the services yourself or restart the server.")
			}
			units := []string{}
			for _, u := range procs.Units {
				units = append(units, u.Unit)
			}
			if len(units) > 0 && m.OSRestart != nil {
				res, err := m.OSRestart(ctx, agent, units)
				if err != nil {
					return steps, v, fmt.Errorf("Restarting %s failed: %w", strings.Join(units, ", "), err)
				}
				for _, u := range res.Units {
					fmt.Fprintf(out, "  Restarted %s: %s\n", u.Unit, firstNonEmpty(u.Error, u.Active))
					if u.Error != "" || u.Active != "active" {
						steps.Failed = append(steps.Failed, u.Unit+" is "+firstNonEmpty(u.Active, "unknown"))
					} else {
						steps.Restarted = append(steps.Restarted, u.Unit)
					}
				}
			}
			for _, c := range procs.Containers {
				if _, err := e.Call(ctx, "POST", "/containers/"+url.PathEscape(c.ID)+"/restart?t=10", nil); err != nil {
					steps.Failed = append(steps.Failed, "container "+short(c.ID)+": "+err.Error())
				} else {
					steps.Containers = append(steps.Containers, short(c.ID))
				}
			}
			for _, p := range procs.Other {
				steps.Other = append(steps.Other, fmt.Sprintf("%s (%d)", p.Command, p.PID))
			}
			if len(steps.Other) > 0 {
				fmt.Fprintf(out, "  Still running old files outside services: %s\n", strings.Join(steps.Other, ", "))
			}
			if procs.RebootRequired {
				reboot = true
				reasons = append(reasons, procs.RebootReasons...)
			}
		}
	}
	if len(steps.Failed) > 0 {
		return steps, v, errors.New("Not running after the restart: " + strings.Join(steps.Failed, ", "))
	}
	if !reboot {
		steps.Reboot = "not needed"
		return steps, v, nil
	}
	inside, next := window(g.Windows, m.now())
	switch {
	case g.Patching.Reboot == "never":
		steps.Reboot, steps.Pending = "needed ("+strings.Join(reasons, "; ")+"); the policy leaves restarts to you", true
	case g.Patching.Reboot == "window" && !inside:
		when := "no maintenance window is set"
		if next != nil {
			when = "the next window starts " + next.UTC().Format("2006-01-02 15:04 UTC")
		}
		steps.Reboot, steps.Pending = "needed ("+strings.Join(reasons, "; ")+"); not inside a maintenance window ("+when+"), so it waits", true
	case m.Restart == nil:
		steps.Reboot, steps.Pending = "needed, but restarts are unavailable", true
	default:
		fmt.Fprintf(out, "  The server needs a restart: %s.\n", strings.Join(reasons, "; "))
		before, after, err := m.Restart(ctx, agent, out)
		if err != nil {
			return steps, v, fmt.Errorf("The restart failed: %w", err)
		}
		steps.BootBefore, steps.BootAfter = &before, &after
		steps.Reboot = "restarted: " + strings.Join(reasons, "; ")
	}
	fmt.Fprintf(out, "  Restart: %s\n", steps.Reboot)
	return steps, v, nil
}

// verifyRestarts closes findings whose fix waited for a restart once the
// server has restarted since and a scan no longer reports them.
func (m *Module) verifyRestarts(ctx context.Context, env environments.Environment) error {
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok || m.HostBoot == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.finding_id::text,c.created_at FROM vuln_changes c JOIN vuln_findings f ON f.id=c.finding_id
 WHERE c.state='open' AND c.kind='restart' AND c.environment_id::text=$1 AND f.resolved_at IS NOT NULL`, env.ID)
	if err != nil {
		return err
	}
	type pending struct {
		id, finding string
		at          time.Time
	}
	list := []pending{}
	for rows.Next() {
		var p pending
		if err = rows.Scan(&p.id, &p.finding, &p.at); err != nil {
			rows.Close()
			return err
		}
		list = append(list, p)
	}
	rows.Close()
	if len(list) == 0 {
		return nil
	}
	boot, err := m.HostBoot(ctx, agent)
	if err != nil {
		return nil
	}
	for _, p := range list {
		if !boot.After(p.at) {
			continue
		}
		detail := "Verified: the server restarted at " + boot.UTC().Format(time.RFC3339) + " after the fixed package was installed, and it is no longer reported"
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_findings SET workflow='verified' WHERE id::text=$1`, p.finding); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail) VALUES($1,'verified',$2)`, p.finding, detail); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_changes SET state='verified',verified_at=$2 WHERE id::text=$1`, p.id, m.now()); err != nil {
			return err
		}
	}
	return nil
}

// noPackage is the plan item for a server's findings that have a fix the
// repositories do not offer: said plainly, with OSV's notes.
func (m *Module) noPackage(ctx context.Context, a *planArtifact) *PlanItem {
	list, err := m.loadCandidates(ctx, `c.state='checked' AND c.subject_kind='host' AND c.artifact_id::text=$1`, a.id)
	if err != nil || len(list) == 0 {
		return nil
	}
	verdicts := map[string]Verdict{}
	for _, v := range list[0].Verdicts {
		verdicts[v.FindingID] = v
	}
	var detail HostCandidate
	_ = m.DB.QueryRow(ctx, `SELECT detail FROM vuln_candidates WHERE id::text=$1`, list[0].ID).Scan(&detail)
	item := PlanItem{ArtifactID: a.id, Kind: a.kind, Target: a.name, Action: "no-candidate", Findings: []PlanFinding{}}
	rest, why := []PlanFinding{}, []string{}
	for _, f := range a.findings {
		v, ok := verdicts[f.ID]
		switch {
		case f.Fixed == "" || (ok && v.Verdict != "still-affected"):
			rest = append(rest, f)
		case ok:
			item.Findings = append(item.Findings, f)
			why = append(why, v.Evidence)
		default:
			item.Findings = append(item.Findings, f)
			why = append(why, f.Package+": no newer package than "+f.Installed+" (the fix is "+f.Fixed+")")
		}
	}
	a.findings = rest
	if len(item.Findings) == 0 {
		return nil
	}
	sort.Strings(why)
	why = slices.Compact(why)
	item.Detail = "The server's configured repositories have no package with the fix: " + strings.Join(why, "; ")
	if len(detail.Notes) > 0 {
		item.Detail += ". " + strings.Join(detail.Notes, "; ")
	}
	return &item
}

// packageQueries are the packages a host step changes, with the version a
// finding says fixes each: install-packages' checked packages, or the
// packages of upgrade-packages' findings.
func packageQueries(item PlanItem) []agentprotocol.CandidateQuery {
	out := []agentprotocol.CandidateQuery{}
	add := func(name, installed, fixed string) {
		if !agentprotocol.PackageName.MatchString(name) || (installed != "" && !agentprotocol.PackageVersion.MatchString(installed)) || (fixed != "" && !agentprotocol.PackageVersion.MatchString(fixed)) {
			return
		}
		q := agentprotocol.CandidateQuery{Name: name, Installed: installed, Fixed: fixed}
		if !slices.Contains(out, q) {
			out = append(out, q)
		}
	}
	if item.Action == "install-packages" {
		for _, p := range item.Packages {
			add(p.Name, p.From, p.Fixed)
		}
		return out
	}
	for _, f := range item.Findings {
		add(f.Package, f.Installed, f.Fixed)
	}
	return out
}

// installedPackages asks a server's package manager, through its agent and
// without changing anything, which version of each package is installed
// now, which it offers, and how that compares with the fix. It is nil when
// the agent cannot say for every package (agents without the check, and
// package managers other than apt, which do not report the installed
// version), so a step that cannot tell goes on as before.
func (m *Module) installedPackages(ctx context.Context, agent string, queries []agentprotocol.CandidateQuery) []agentprotocol.PackageCandidate {
	if m.OSCandidates == nil || len(queries) == 0 || len(queries) > 500 {
		return nil
	}
	res, err := m.OSCandidates(ctx, agent, agentprotocol.OSCandidatesRequest{Packages: queries})
	if err != nil || len(res.Candidates) != len(queries) {
		return nil
	}
	for _, c := range res.Candidates {
		if c.Current == "" {
			return nil
		}
	}
	return res.Candidates
}

// packagesUnchanged says whether a package step changed nothing: every
// package is installed at the version it was before, and none was at its
// fix already (installed outside the plan, which a rescan verifies). It is
// false when either side is unknown.
func packagesUnchanged(before, after []agentprotocol.PackageCandidate) bool {
	if before == nil || after == nil {
		return false
	}
	was := map[string]string{}
	for _, c := range before {
		was[c.Name] = c.Current
	}
	for _, c := range after {
		if v, ok := was[c.Name]; !ok || v != c.Current || fixedNow(c) {
			return false
		}
	}
	return true
}

// fixedNow says whether the installed version of a package is at or above
// its fix: nothing newer is offered, and the offered one reaches it.
func fixedNow(c agentprotocol.PackageCandidate) bool {
	return !c.Newer && c.Candidate != "" && c.Compare == "ge"
}

// versionedKernel matches kernel packages whose name carries the kernel's
// ABI version, as Debian's linux-headers-6.12.69+deb13-cloud-amd64 and
// linux-kbuild-6.12.69+deb13, or Ubuntu's linux-image-6.8.0-45-generic. A
// fixed kernel ships under a new name (the next ABI), which the kernel
// metapackages pull in, so upgrading the old names never installs it. The
// last group is the flavour, which names the metapackages.
var versionedKernel = regexp.MustCompile(`^linux-(?:image|headers|modules|modules-extra|kbuild|tools|cloud-tools|support)(?:-unsigned)?-\d+\.\d+[^-]*(?:-\d+)?(?:-(.+))?$`)

// stuckKernel lists the versioned kernel packages that a step left below
// their fix with nothing newer offered under the same name.
func stuckKernel(before, after []agentprotocol.PackageCandidate) []agentprotocol.PackageCandidate {
	was := map[string]string{}
	for _, c := range before {
		was[c.Name] = c.Current
	}
	out := []agentprotocol.PackageCandidate{}
	for _, c := range after {
		if versionedKernel.MatchString(c.Name) && c.Current != "" && was[c.Name] == c.Current && c.Fixed != "" && !c.Newer && c.Compare == "lt" {
			out = append(out, c)
		}
	}
	return out
}

// kernelNote is what to do by hand for kernel packages a step cannot
// upgrade: install the newer kernel through its metapackages, restart, and
// remove the old kernel.
func kernelNote(stuck []agentprotocol.PackageCandidate) string {
	names, metas := []string{}, []string{}
	headers := false
	for _, c := range stuck {
		names = append(names, c.Name+" "+c.Current+" (fixed in "+c.Fixed+")")
		headers = headers || strings.HasPrefix(c.Name, "linux-headers-")
	}
	for _, c := range stuck {
		flavour := versionedKernel.FindStringSubmatch(c.Name)[1]
		flavour = strings.TrimSuffix(strings.TrimSuffix(flavour, "-unsigned"), "-dbg")
		if flavour == "" || strings.HasPrefix(flavour, "common") {
			continue
		}
		for _, meta := range []string{"linux-image-" + flavour, "linux-headers-" + flavour} {
			if (headers || strings.HasPrefix(meta, "linux-image-")) && !slices.Contains(metas, meta) {
				metas = append(metas, meta)
			}
		}
	}
	how := "apt-get dist-upgrade, or apt-get install with the kernel metapackage of this server, such as linux-image-amd64"
	if len(metas) > 0 {
		how = "apt-get dist-upgrade, or apt-get install " + strings.Join(metas, " ")
	}
	return fmt.Sprintf("The fix ships as a newer kernel package under a new name, so upgrading %s cannot install it: upgrade the kernel metapackage (%s), restart the server, then remove the old kernel packages", strings.Join(names, ", "), how)
}

// unchangedPackages says what a package step that changed nothing leaves:
// manual for kernel packages whose fix ships under a new name and for
// newer versions the package manager offered but did not install, and
// unchanged otherwise.
func unchangedPackages(before, after []agentprotocol.PackageCandidate) (status, detail string) {
	still, held := []string{}, []string{}
	stuck := stuckKernel(before, after)
	for _, c := range after {
		switch {
		case slices.ContainsFunc(stuck, func(s agentprotocol.PackageCandidate) bool { return s.Name == c.Name }):
		case c.Newer:
			if h := c.Name + " " + c.Candidate; !slices.Contains(held, h) {
				held = append(held, h)
			}
		default:
			p := c.Name + " " + c.Current
			if c.Fixed != "" {
				p += " (fixed in " + c.Fixed + ")"
			}
			if !slices.Contains(still, p) {
				still = append(still, p)
			}
		}
	}
	parts := []string{"The package manager upgraded and installed nothing, so there was nothing to check the health of or roll back"}
	if len(stuck) > 0 {
		parts = append(parts, kernelNote(stuck))
	}
	if len(held) > 0 {
		parts = append(parts, "Offered but not installed (held back, as when an upgrade needs new packages): "+strings.Join(held, ", ")+"; upgrade them by hand")
	}
	if len(still) > 0 {
		parts = append(parts, "The server's repositories have no newer version of "+strings.Join(still, "; ")+"; the findings stay open until they offer the fix")
	}
	status = "unchanged"
	if len(stuck) > 0 || len(held) > 0 {
		status = "manual"
	}
	return status, strings.Join(parts, ". ")
}

// awaitRestart notes findings whose fix is installed but takes effect only
// after a restart: fix pending, verified by the first scan after the
// server restarts.
func (m *Module) awaitRestart(ctx context.Context, run Run, step int, envIDs []string, findings []PlanFinding) error {
	for _, env := range envIDs {
		for _, f := range findings {
			if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_changes(id,run_id,step,environment_id,finding_id,url,kind) VALUES($1,$2,$3,$4,$5,'restart','restart')`, platform.ID(), run.ID, step, env, f.ID); err != nil {
				return err
			}
			if _, err := m.DB.Exec(ctx, `UPDATE vuln_findings SET workflow='fix_pending' WHERE id::text=$1 AND workflow<>'verified'`, f.ID); err != nil {
				return err
			}
			detail := fmt.Sprintf("Installed by remediation run %s step %d; it takes effect after the server restarts, which waits for a maintenance window", run.ID[:8], step+1)
			if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,'remediation',$2,$3)`, f.ID, detail, run.RequestedBy); err != nil {
				return err
			}
		}
	}
	return nil
}
