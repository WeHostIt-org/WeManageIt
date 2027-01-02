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
	// Kernel are the kernel metapackages (linux-image-<flavour>, and
	// linux-headers-<flavour> where installed) that apt offers newer for
	// findings on versioned kernel packages, which a kernel-upgrade step
	// installs. Empty on other package managers and older agents.
	Kernel []PackageChange `json:"kernel,omitempty"`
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
	if m.onWindows(ctx, env.Endpoint) {
		return m.checkWindowsHost(ctx, env.ID, env.Name, hostArtifact, findings, p)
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
	// Versioned kernel packages are fixed by the next kernel, which their
	// flavour's metapackages install: ask about those too.
	var hostOS string
	_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, hostArtifact).Scan(&hostOS)
	metas := kernelQueries(hostOS, findings)
	fmt.Fprintf(out, "Checking %s's own packages: %d with a fixed version.\n", env.Name, len(queries))
	queries = append(queries, metas...)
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
		kernel := map[string]agentprotocol.PackageCandidate{}
		for _, c := range res.Candidates {
			if slices.ContainsFunc(metas, func(q agentprotocol.CandidateQuery) bool { return q.Name == c.Name && q.Fixed == c.Fixed }) {
				if kernelOffered(res.Manager, c) {
					kernel[c.Name+"\x00"+c.Fixed] = c
				}
				continue
			}
			offered[c.Name+"\x00"+c.Fixed] = c
			if c.Newer {
				detail.Packages = append(detail.Packages, PackageChange{Name: c.Name, From: c.Installed, To: c.Candidate, Fixed: c.Fixed, Repository: c.Repository, Security: c.Security, Compare: c.Compare, Evidence: c.Evidence})
				if rebootPackages.MatchString(c.Name) {
					detail.Reboot = true
				}
			}
		}
		flavours := kernelFlavours(findings)
		for _, f := range findings {
			if f.Fixed == "" {
				continue
			}
			c, ok := offered[f.Package+"\x00"+f.Fixed]
			// A versioned kernel package whose flavour's metapackage apt offers
			// newer: the next kernel probably has the fix, and the scan after
			// the server runs it and the old kernel is removed verifies it.
			if state != "failed" && (!ok || !c.Newer) {
				if meta, found := kernelOffer(f, flavours, kernel); found {
					verdicts = append(verdicts, Verdict{FindingID: f.ID, Verdict: "likely", Evidence: fmt.Sprintf("%s offers %s %s (installed %s), which installs the next kernel under a new package name; %s is fixed once the server runs it and the old kernel packages are removed (%s)", res.Manager, meta.Name, meta.Candidate, meta.Current, f.Package, meta.Evidence)})
					for _, p := range kernelChanges(meta, flavours, kernel) {
						if !slices.ContainsFunc(detail.Kernel, func(x PackageChange) bool { return x.Name == p.Name }) {
							detail.Kernel = append(detail.Kernel, p)
						}
					}
					continue
				}
			}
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
			installs = append(installs, p.Name+" "+p.From+" → "+p.To)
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

// kernelPlan is the plan item for a server's findings on versioned kernel
// packages (apt only) whose flavour's metapackages the fix check found
// newer: install those, which brings the next kernel, then restart.
func (m *Module) kernelPlan(ctx context.Context, a *planArtifact) (*PlanItem, []PlanFinding, error) {
	if !aptFamily(a.os) {
		return nil, a.findings, nil
	}
	list, err := m.loadCandidates(ctx, `c.state='checked' AND c.subject_kind='host' AND c.artifact_id::text=$1`, a.id)
	if err != nil || len(list) == 0 {
		return nil, a.findings, err
	}
	c := list[0]
	var detail HostCandidate
	if err = m.DB.QueryRow(ctx, `SELECT detail FROM vuln_candidates WHERE id::text=$1`, c.ID).Scan(&detail); err != nil || len(detail.Kernel) == 0 {
		return nil, a.findings, err
	}
	likely := map[string]bool{}
	for _, v := range c.Verdicts {
		if v.Verdict == "likely" {
			likely[v.FindingID] = true
		}
	}
	item := &PlanItem{ArtifactID: a.id, Kind: a.kind, Target: a.name, Action: "kernel-upgrade", CandidateID: c.ID, Risk: "high", Findings: []PlanFinding{}, Packages: detail.Kernel}
	rest := []PlanFinding{}
	for _, f := range a.findings {
		if v, _ := kernelVersion(f.Package); v != "" && likely[f.ID] {
			item.Findings = append(item.Findings, f)
		} else {
			rest = append(rest, f)
		}
	}
	if len(item.Findings) == 0 {
		return nil, a.findings, nil
	}
	installs, names, versions := []string{}, []string{}, map[string]string{}
	for _, p := range item.Packages {
		installs = append(installs, p.Name+" "+p.From+" → "+p.To)
		names, versions[p.Name] = append(names, p.Name), p.To
	}
	item.Detail = fmt.Sprintf("Upgrade the kernel: install its metapackages at the versions apt offers (%s), which install the next kernel under a new package name. The server needs a restart to run it, which follows the restart policy (in a maintenance window by default; otherwise it is left to you). The old kernel packages are removed by hand once the server runs the new kernel (apt-get autoremove --purge), and the scan after that verifies the findings", strings.Join(installs, ", "))
	if commands, err := agentprotocol.InstallCommands("debian", names, versions, false); err == nil {
		lines := []string{}
		for _, c := range commands {
			lines = append(lines, strings.Join(c, " "))
		}
		item.Command = strings.Join(lines, " && ")
	}
	return item, rest, nil
}

// HostSteps are what a host step did beyond installing: the units and
// containers restarted and the server restart. Kernel and KernelAfter are
// the kernel release a kernel upgrade's server ran before it and after its
// restart, where the agent says.
type HostSteps struct {
	Restarted   []string   `json:"restarted"`
	Failed      []string   `json:"failed"`
	Containers  []string   `json:"containers"`
	Other       []string   `json:"other"`
	Reboot      string     `json:"reboot"`
	BootBefore  *time.Time `json:"bootBefore,omitempty"`
	BootAfter   *time.Time `json:"bootAfter,omitempty"`
	Pending     bool       `json:"pending"`
	Kernel      string     `json:"kernel"`
	KernelAfter string     `json:"kernelAfter"`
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
	// A kernel whose metapackages apt no longer offers newer: nothing to
	// install, and asking for the planned versions would fail.
	if item.Action == "kernel-upgrade" && v.before != nil && !slices.ContainsFunc(v.before, func(c agentprotocol.PackageCandidate) bool { return c.Newer }) {
		fmt.Fprintln(out, "  apt offers no newer kernel metapackage now, so there is nothing to install.")
		v.after = v.before
		steps.Reboot = "not needed"
		return steps, v, nil
	}
	fmt.Fprintf(out, "  Installing %d packages at their checked versions.\n", len(names))
	if err := m.OSInstall(ctx, agent, agentprotocol.OSUpdate{Family: family, Packages: names, Versions: versions}, out); err != nil {
		return steps, v, fmt.Errorf("The install failed: %w", err)
	}
	if v.before != nil {
		v.after = m.installedPackages(ctx, agent, queries)
	}
	if unchangedStep(item, v) {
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
			if item.Action == "kernel-upgrade" {
				steps.Kernel = procs.Kernel
			}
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
		// Which kernel it booted, read without changing anything.
		if item.Action == "kernel-upgrade" && m.OSProcesses != nil {
			if procs, err := m.OSProcesses(ctx, agent, nil); err == nil {
				steps.KernelAfter = procs.Kernel
			} else {
				fmt.Fprintf(out, "  Could not tell which kernel the server runs now: %v\n", err)
			}
		}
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
	if item.Action == "install-packages" || item.Action == "kernel-upgrade" {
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

// unchangedStep says whether a host step changed no package. A kernel
// upgrade goes by its metapackages' versions alone: Ubuntu's (6.8.0.47.47)
// do not compare with the kernel's fix (6.8.0-47.47), and the findings'
// packages stay installed until the old kernel is removed.
func unchangedStep(item PlanItem, v packageVersions) bool {
	if item.Action != "kernel-upgrade" {
		return packagesUnchanged(v.before, v.after)
	}
	if v.before == nil || v.after == nil {
		return false
	}
	was := map[string]string{}
	for _, c := range v.before {
		was[c.Name] = c.Current
	}
	for _, c := range v.after {
		if w, ok := was[c.Name]; !ok || w != c.Current {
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
// groups are the kernel's version (6.12.69+deb13, 6.8.0-45) and its
// flavour, which names the metapackages.
var versionedKernel = regexp.MustCompile(`^linux-(?:image|headers|modules|modules-extra|kbuild|tools|cloud-tools|support)(?:-unsigned)?-(\d+\.\d+[^-]*(?:-\d+)?)(?:-(.+))?$`)

// kernelVersion is a versioned kernel package's kernel version and flavour
// (cloud-amd64, generic), without -unsigned or -dbg. The flavour is empty
// for packages every flavour shares (linux-kbuild-6.12.69+deb13,
// linux-headers-6.12.69+deb13-common) and the version for other packages.
func kernelVersion(name string) (version, flavour string) {
	m := versionedKernel.FindStringSubmatch(name)
	if m == nil {
		return "", ""
	}
	flavour = strings.TrimSuffix(strings.TrimSuffix(m[2], "-unsigned"), "-dbg")
	if strings.HasPrefix(flavour, "common") {
		flavour = ""
	}
	return m[1], flavour
}

// aptFamily says whether an SBOM's operating system uses apt.
func aptFamily(os string) bool {
	family := strings.ToLower(strings.Fields(os + " x")[0])
	return family == "debian" || family == "ubuntu"
}

// kernelFlavours are the flavours of a server's versioned kernel findings,
// by kernel version.
func kernelFlavours(findings []PlanFinding) map[string][]string {
	out := map[string][]string{}
	for _, f := range findings {
		if version, flavour := kernelVersion(f.Package); flavour != "" && !slices.Contains(out[version], flavour) {
			out[version] = append(out[version], flavour)
		}
	}
	return out
}

// kernelQueries are the fix check's questions about the kernel
// metapackages of a server's versioned kernel findings, on apt only: for
// each flavour, linux-image-<flavour> and linux-headers-<flavour> at each
// fixed version. Only metapackages apt says are installed count, so no
// name is guessed.
func kernelQueries(os string, findings []PlanFinding) []agentprotocol.CandidateQuery {
	out := []agentprotocol.CandidateQuery{}
	if !aptFamily(os) {
		return out
	}
	fixes := []string{}
	for _, f := range findings {
		if v, _ := kernelVersion(f.Package); v != "" && f.Fixed != "" && agentprotocol.PackageVersion.MatchString(f.Fixed) && !slices.Contains(fixes, f.Fixed) {
			fixes = append(fixes, f.Fixed)
		}
	}
	for _, list := range kernelFlavours(findings) {
		for _, flavour := range list {
			for _, meta := range []string{"linux-image-" + flavour, "linux-headers-" + flavour} {
				if !agentprotocol.PackageName.MatchString(meta) || slices.ContainsFunc(findings, func(f PlanFinding) bool { return f.Package == meta }) {
					continue
				}
				for _, fixed := range fixes {
					if q := (agentprotocol.CandidateQuery{Name: meta, Fixed: fixed}); !slices.Contains(out, q) {
						out = append(out, q)
					}
				}
			}
		}
	}
	slices.SortFunc(out, func(a, b agentprotocol.CandidateQuery) int {
		return strings.Compare(a.Name+"\x00"+a.Fixed, b.Name+"\x00"+b.Fixed)
	})
	return out
}

// kernelOffered says whether a kernel metapackage can be upgraded: apt says
// it is installed (agents before the installed version say nothing, so
// they keep the manual instruction), offers a newer version, and that is
// not below the fix.
func kernelOffered(manager string, c agentprotocol.PackageCandidate) bool {
	return manager == "apt" && c.Current != "" && c.Newer && c.Compare != "lt"
}

// kernelOffer is the installed image metapackage that apt offers newer for
// a versioned kernel finding: its own flavour's, or for packages every
// flavour shares, that of a flavour of the same kernel version.
func kernelOffer(f PlanFinding, flavours map[string][]string, offered map[string]agentprotocol.PackageCandidate) (agentprotocol.PackageCandidate, bool) {
	version, flavour := kernelVersion(f.Package)
	if version == "" {
		return agentprotocol.PackageCandidate{}, false
	}
	list := flavours[version]
	if flavour != "" {
		list = []string{flavour}
	}
	for _, fl := range list {
		if c, ok := offered["linux-image-"+fl+"\x00"+f.Fixed]; ok {
			return c, true
		}
	}
	return agentprotocol.PackageCandidate{}, false
}

// kernelChanges are what a kernel upgrade installs for an image
// metapackage: it, and its flavour's headers metapackage where installed.
func kernelChanges(image agentprotocol.PackageCandidate, flavours map[string][]string, offered map[string]agentprotocol.PackageCandidate) []PackageChange {
	change := func(c agentprotocol.PackageCandidate) PackageChange {
		return PackageChange{Name: c.Name, From: c.Current, To: c.Candidate, Fixed: c.Fixed, Repository: c.Repository, Security: c.Security, Compare: c.Compare, Evidence: c.Evidence}
	}
	out := []PackageChange{change(image)}
	if h, ok := offered["linux-headers-"+strings.TrimPrefix(image.Name, "linux-image-")+"\x00"+image.Fixed]; ok {
		out = append(out, change(h))
	}
	return out
}

// kernelReleases are the kernel releases (uname -r) of an item's versioned
// kernel findings, such as 6.12.69+deb13-cloud-amd64: what the server runs
// until it boots the new kernel.
func kernelReleases(item PlanItem) []string {
	out := []string{}
	for _, f := range item.Findings {
		if version, flavour := kernelVersion(f.Package); flavour != "" && !slices.Contains(out, version+"-"+flavour) {
			out = append(out, version+"-"+flavour)
		}
	}
	return out
}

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
// remove the old kernel. The packages are listed by name: they arrive in
// no fixed order, and the same step should read the same every time.
func kernelNote(stuck []agentprotocol.PackageCandidate) string {
	// Each package once, with the highest fix it needs.
	findings := []PlanFinding{}
	for _, c := range stuck {
		findings = append(findings, PlanFinding{Package: c.Name, Installed: c.Current, Fixed: c.Fixed})
	}
	names := sortedFixList(findings)
	stuck = slices.Clone(stuck)
	sort.Slice(stuck, func(i, j int) bool { return stuck[i].Name < stuck[j].Name })
	metas := []string{}
	headers := false
	for _, c := range stuck {
		headers = headers || strings.HasPrefix(c.Name, "linux-headers-")
	}
	for _, c := range stuck {
		_, flavour := kernelVersion(c.Name)
		if flavour == "" {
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
	held := []string{}
	latest := []PlanFinding{}
	stuck := stuckKernel(before, after)
	for _, c := range after {
		switch {
		case slices.ContainsFunc(stuck, func(s agentprotocol.PackageCandidate) bool { return s.Name == c.Name }):
		case c.Newer:
			if h := c.Name + " " + c.Candidate; !slices.Contains(held, h) {
				held = append(held, h)
			}
		default:
			latest = append(latest, PlanFinding{Package: c.Name, Installed: c.Current, Fixed: c.Fixed})
		}
	}
	// Each package once, with the highest fix it needs.
	still := fixList(latest)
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
	switch {
	case len(stuck) > 0 || len(held) > 0:
		status = "manual"
	case len(still) > 0:
		status = "waiting-upstream"
	}
	return status, strings.Join(parts, ". ")
}

// awaitRestart notes findings whose fix is installed but takes effect only
// after a restart: fix pending, verified by the first scan after the
// server restarts.
func (m *Module) awaitRestart(ctx context.Context, run Run, step int, envIDs []string, findings []PlanFinding) error {
	return m.awaitBoot(ctx, run, step, envIDs, findings, nil, fmt.Sprintf("Installed by remediation run %s step %d; it takes effect after the server restarts, which waits for a maintenance window", run.ID[:8], step+1))
}

// awaitKernel notes findings on an old kernel that a kernel upgrade
// replaced: fix pending until the server has restarted since the install
// (at) and a scan no longer reports them, once the old kernel packages are
// removed.
func (m *Module) awaitKernel(ctx context.Context, run Run, step int, envIDs []string, findings []PlanFinding, at time.Time) error {
	return m.awaitBoot(ctx, run, step, envIDs, findings, &at, fmt.Sprintf("The next kernel was installed by remediation run %s step %d; the finding is verified by the first scan after the server runs it and the old kernel packages are removed", run.ID[:8], step+1))
}

// awaitBoot records findings that wait for a restart after at (now when
// nil).
func (m *Module) awaitBoot(ctx context.Context, run Run, step int, envIDs []string, findings []PlanFinding, at *time.Time, detail string) error {
	for _, env := range envIDs {
		for _, f := range findings {
			if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_changes(id,run_id,step,environment_id,finding_id,url,kind,created_at) VALUES($1,$2,$3,$4,$5,'restart','restart',COALESCE($6::timestamptz,now()))`, platform.ID(), run.ID, step, env, f.ID, at); err != nil {
				return err
			}
			if _, err := m.DB.Exec(ctx, `UPDATE vuln_findings SET workflow='fix_pending' WHERE id::text=$1 AND workflow<>'verified'`, f.ID); err != nil {
				return err
			}
			if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,'remediation',$2,$3)`, f.ID, detail, run.RequestedBy); err != nil {
				return err
			}
		}
	}
	return nil
}

// kernelUnchanged says what a kernel upgrade that installed nothing leaves:
// unchanged when apt offers no newer metapackage now, so the findings stay
// open until it does; manual when one was offered but not installed, or is
// already at the planned version (installed outside the plan), which only
// a restart and the old kernel's removal are left for.
func kernelUnchanged(item PlanItem, after []agentprotocol.PackageCandidate) (status, detail string) {
	planned := map[string]string{}
	for _, p := range item.Packages {
		planned[p.Name] = p.To
	}
	old := strings.Join(kernelReleases(item), " or ")
	if old == "" {
		old = "the old kernel"
	}
	none, held, outside := []string{}, []string{}, []string{}
	for _, c := range after {
		switch {
		case planned[c.Name] != "" && c.Current == planned[c.Name]:
			outside = append(outside, c.Name+" "+c.Current)
		case c.Newer:
			held = append(held, c.Name+" "+c.Candidate)
		default:
			none = append(none, fmt.Sprintf("%s %s (the plan expected %s)", c.Name, c.Current, firstNonEmpty(planned[c.Name], "a newer one")))
		}
	}
	parts := []string{"No newer kernel was installed, so there was nothing to restart, check the health of or roll back"}
	if len(outside) > 0 {
		parts = append(parts, fmt.Sprintf("Already installed outside this plan: %s; restart the server if uname -r still shows %s, then remove the old kernel packages (%s)", strings.Join(outside, ", "), old, removeOldKernel))
	}
	if len(held) > 0 {
		parts = append(parts, "Offered but not installed: "+strings.Join(held, ", ")+"; install them by hand")
	}
	if len(none) > 0 {
		parts = append(parts, "apt offers no newer version of "+strings.Join(none, "; ")+" now; the findings stay open until the repositories offer the fix")
	}
	status = "unchanged"
	switch {
	case len(outside) > 0 || len(held) > 0:
		status = "manual"
	case len(none) > 0:
		status = "waiting-upstream"
	}
	return status, strings.Join(parts, ". ")
}

// kernelHost is what a kernel upgrade did on one server.
type kernelHost struct {
	name  string
	steps HostSteps
}

// oldKernel says why a server that restarted after a kernel upgrade does
// not run the new kernel: it still runs the one with the findings, or the
// one it ran before. Empty when it runs another, or the agent cannot say.
func oldKernel(item PlanItem, hs HostSteps) string {
	switch {
	case hs.BootAfter == nil || hs.KernelAfter == "":
		return ""
	case slices.Contains(kernelReleases(item), hs.KernelAfter), hs.Kernel != "" && hs.KernelAfter == hs.Kernel:
		return hs.KernelAfter
	}
	return ""
}

// removeOldKernel is the hand step that removes the old kernel packages.
// apt's autoremove keeps the running kernel (and the newest), so it runs
// only once the server runs the new one.
const removeOldKernel = "apt-get autoremove --purge"

// kernelOutcome finishes a kernel upgrade that installed the next kernel:
// findings the rescan no longer reports are verified; the others wait,
// fix pending, until the server runs the new kernel and the old kernel
// packages are removed by hand, never by WeManageIt. The step is manual
// and says what is left on each server: the restart where the policy did
// not allow it, and the removal.
func (m *Module) kernelOutcome(ctx context.Context, run Run, item PlanItem, res *StepResult, envIDs []string, hosts []kernelHost, out io.Writer) error {
	ids := []string{}
	for _, f := range item.Findings {
		ids = append(ids, f.ID)
	}
	if err := m.verify(ctx, run, item, res, ids, envIDs); err != nil {
		return err
	}
	if len(res.Remaining) == 0 {
		res.Status, res.Detail = "succeeded", fmt.Sprintf("Healthy, and all %d findings are no longer reported; verified", len(ids))
		fmt.Fprintf(out, "  %s\n", res.Detail)
		return nil
	}
	remaining := []PlanFinding{}
	for _, f := range item.Findings {
		if slices.Contains(res.Remaining, f.ID) {
			remaining = append(remaining, f)
		}
	}
	at := m.now()
	if res.StartedAt != nil {
		at = *res.StartedAt
	}
	if err := m.awaitKernel(ctx, run, res.Index, envIDs, remaining, at); err != nil {
		return err
	}
	old := strings.Join(kernelReleases(item), " or ")
	if old == "" {
		old = "the kernel it ran before"
	}
	installed := []string{}
	for _, p := range item.Packages {
		installed = append(installed, p.Name+" "+p.To)
	}
	notes := []string{}
	restart := false
	for _, h := range hosts {
		switch {
		case h.steps.BootAfter != nil && h.steps.KernelAfter != "":
			notes = append(notes, fmt.Sprintf("%s restarted and runs the kernel %s now; remove the old kernel packages: %s (it keeps the running kernel)", h.name, h.steps.KernelAfter, removeOldKernel))
		case h.steps.BootAfter != nil:
			notes = append(notes, fmt.Sprintf("%s restarted, but the agent did not say which kernel it runs: check that uname -r no longer shows %s, then remove the old kernel packages: %s", h.name, old, removeOldKernel))
		default:
			restart = true
			notes = append(notes, fmt.Sprintf("%s needs a restart to run the new kernel (%s): restart it, check that uname -r no longer shows %s, then remove the old kernel packages: %s", h.name, h.steps.Reboot, old, removeOldKernel))
		}
	}
	res.Manual = append(res.Manual, notes...)
	if restart {
		// The server runs the old kernel until it restarts, which the
		// restart policy left for later or to a person.
		for _, f := range remaining {
			res.Pending = append(res.Pending, f.ID)
		}
		res.Status = "restart-needed"
		res.Detail = fmt.Sprintf("Restart Needed: installed the next kernel (%s). %d of %d findings stay open until the Server runs it and a rescan verifies them. %s", strings.Join(installed, ", "), len(remaining), len(ids), strings.Join(notes, "; "))
	} else {
		res.Status = "manual"
		res.Detail = fmt.Sprintf("Installed the next kernel (%s). %d of %d findings stay fix pending until the old kernel packages are removed; the scan after that verifies them. To do by hand: %s", strings.Join(installed, ", "), len(remaining), len(ids), strings.Join(notes, "; "))
	}
	fmt.Fprintf(out, "  %s\n", res.Detail)
	return nil
}

// kernelStep is the plan step for a server's findings on versioned kernel
// packages that no fix check covered (apt only): their fix ships as a newer
// kernel under a new package name, so upgrading them installs nothing. The
// step upgrades the kernel metapackages of their flavours that apt says are
// installed when it runs (kernelMetapackages), and is left to a person when
// none is. Packages every flavour shares need a flavour beside them to name
// a metapackage. Rest are the other findings.
func kernelStep(base PlanItem, os string, findings []PlanFinding) (*PlanItem, []PlanFinding) {
	if !aptFamily(os) {
		return nil, findings
	}
	kernel, rest := []PlanFinding{}, []PlanFinding{}
	for _, f := range findings {
		if v, _ := kernelVersion(f.Package); v != "" {
			kernel = append(kernel, f)
		} else {
			rest = append(rest, f)
		}
	}
	metas := []string{}
	for _, q := range kernelQueries(os, kernel) {
		if !slices.Contains(metas, q.Name) {
			metas = append(metas, q.Name)
		}
	}
	if len(metas) == 0 {
		return nil, findings
	}
	// The image metapackage first, as apt installs them.
	sort.SliceStable(metas, func(i, j int) bool {
		return strings.HasPrefix(metas[i], "linux-image-") && !strings.HasPrefix(metas[j], "linux-image-")
	})
	item := base
	item.Action, item.Findings, item.Risk = "kernel-upgrade", kernel, "high"
	item.Detail = fmt.Sprintf("Upgrade the kernel: the fix ships as a newer kernel under a new package name, so upgrading %s installs nothing. The step upgrades the kernel metapackages installed on the Server (of %s, only those apt says are installed), which install the next kernel. The Server needs a restart to run it, which follows the restart policy (in a maintenance window by default; otherwise it is left to you), and the findings stay open until it runs the new kernel and a rescan verifies them. The old kernel packages are removed by hand once the Server runs the new kernel (%s). With no kernel metapackage installed, the step is left to you",
		strings.Join(upgradeList(kernel), ", "), strings.Join(metas, ", "), removeOldKernel)
	item.Command = "apt-get update && apt-get install --only-upgrade " + strings.Join(metas, " ")
	return &item, rest
}

// kernelMetapackages finds what a kernel-upgrade step planned without a fix
// check installs on a server: the kernel metapackages of its findings'
// flavours (kernelQueries) that apt, asked through the agent, says are
// installed and offers newer, not below a fix. Their names come from the
// findings' package names but are used only when apt says they are
// installed, so no name is invented. With none, why says what is left to a
// person.
func (m *Module) kernelMetapackages(ctx context.Context, env environments.Environment, item PlanItem, out io.Writer) (packages []PackageChange, why string, upstream bool) {
	stuck := []agentprotocol.PackageCandidate{}
	for _, f := range item.Findings {
		stuck = append(stuck, agentprotocol.PackageCandidate{Name: f.Package, Current: f.Installed, Fixed: f.Fixed})
	}
	byHand := kernelNote(stuck)
	agent, ok := strings.CutPrefix(env.Endpoint, "agent://")
	if !ok || m.OSCandidates == nil {
		return nil, "Package installs need the WeManageIt agent with -host-root and -os-updates. " + byHand, false
	}
	var hostOS string
	_ = m.DB.QueryRow(ctx, `SELECT os FROM vuln_artifacts WHERE id::text=$1`, item.ArtifactID).Scan(&hostOS)
	queries := kernelQueries(hostOS, item.Findings)
	if len(queries) == 0 {
		return nil, byHand, false
	}
	fmt.Fprintf(out, "  Asking apt which kernel metapackages are installed: %s.\n", queryNames(queries))
	res, err := m.OSCandidates(ctx, agent, agentprotocol.OSCandidatesRequest{Packages: queries[:min(len(queries), 500)], Refresh: true})
	if err != nil {
		return nil, "Could not ask apt about the kernel metapackages (" + err.Error() + "). " + byHand, false
	}
	found := []PackageChange{}
	already := []string{}
	for _, c := range res.Candidates {
		if res.Manager != "apt" || c.Current == "" || !slices.ContainsFunc(queries, func(q agentprotocol.CandidateQuery) bool { return q.Name == c.Name }) {
			continue
		}
		if !c.Newer {
			if c.Compare == "ge" && !slices.Contains(already, c.Name+" "+c.Current) {
				already = append(already, c.Name+" "+c.Current)
			}
			continue
		}
		if c.Compare == "lt" {
			continue
		}
		p := PackageChange{Name: c.Name, From: c.Current, To: c.Candidate, Fixed: c.Fixed, Repository: c.Repository, Security: c.Security, Compare: c.Compare, Evidence: c.Evidence}
		if i := slices.IndexFunc(found, func(x PackageChange) bool { return x.Name == c.Name }); i < 0 {
			found = append(found, p)
		} else if versionCompare(c.Fixed, found[i].Fixed) > 0 {
			found[i] = p
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		return strings.HasPrefix(found[i].Name, "linux-image-") && !strings.HasPrefix(found[j].Name, "linux-image-")
	})
	if len(found) > 0 {
		names := []string{}
		for _, p := range found {
			names = append(names, p.Name+" "+p.From+" → "+p.To)
		}
		fmt.Fprintf(out, "  Upgrading the installed kernel metapackages: %s.\n", strings.Join(names, ", "))
		return found, "", false
	}
	old := strings.Join(kernelReleases(item), " or ")
	if old == "" {
		old = "the old kernel"
	}
	switch {
	case len(already) > 0:
		sort.Strings(already)
		return nil, fmt.Sprintf("The newer kernel is already installed (%s): restart the Server if uname -r still shows %s, then remove the old kernel packages (%s)", strings.Join(already, ", "), old, removeOldKernel), false
	case slices.ContainsFunc(res.Candidates, func(c agentprotocol.PackageCandidate) bool { return c.Current != "" }):
		return nil, "apt offers no newer kernel metapackage with the fix yet, so there is nothing to install; the findings stay open until it does", true
	}
	return nil, "No kernel metapackage of this kernel is installed (" + queryNames(queries) + "), so " + product() + " does not choose one. " + byHand, false
}

// queryNames lists the package names of candidate queries once each.
func queryNames(queries []agentprotocol.CandidateQuery) string {
	names := []string{}
	for _, q := range queries {
		if !slices.Contains(names, q.Name) {
			names = append(names, q.Name)
		}
	}
	return strings.Join(names, ", ")
}
