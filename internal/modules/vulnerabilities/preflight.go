package vulnerabilities

import (
	"context"
	"fmt"
	"strings"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/containers"
)

// dryTargets checks, on the server, that WeManageIt can redeploy a step's
// containers: standalone, or in Compose projects that are saved Stacks.
func (m *Module) dryTargets(ctx context.Context, environmentID string, names []string, check func(string, bool, string)) {
	if m.Environments == nil {
		return
	}
	env, credentials, err := m.Environments.Get(ctx, environmentID)
	if err != nil {
		check("Redeploy", false, "Server unavailable")
		return
	}
	e, err := containers.NewEngine(ctx, env, credentials, m.Environments.AgentTransport)
	if err != nil {
		check("Redeploy", false, err.Error())
		return
	}
	defer e.Close()
	_, unmanaged, err := m.targets(ctx, e, environmentID, names)
	switch {
	case err != nil:
		check("Redeploy", false, err.Error())
	case len(unmanaged) > 0:
		check("Redeploy", false, product()+" does not redeploy "+strings.Join(unmanaged, "; ")+". Exclude them from the plan, or the run leaves them to a person")
	case !m.stacksIncluded():
		check("Redeploy", true, "Its containers are standalone")
	default:
		check("Redeploy", true, "Its containers are standalone or in saved Stacks")
	}
}

// dryRepositories refreshes a server's package metadata once per dry run,
// as the run's upgrade does first, and reports the repositories that fail;
// then it checks that the step's planned versions are still what the
// package manager would install.
func (m *Module) dryRepositories(ctx context.Context, agent, environmentID string, item PlanItem, refreshed map[string]*DryCheck, check func(string, bool, string)) {
	if m.OSCandidates == nil {
		check("Repositories", false, "Package checks through the agent are unavailable")
		return
	}
	queries, planned := []agentprotocol.CandidateQuery{}, map[string]string{}
	seen := map[string]bool{}
	for _, c := range item.Packages {
		if !seen[c.Name] && agentprotocol.PackageName.MatchString(c.Name) {
			seen[c.Name], planned[c.Name] = true, c.To
			queries = append(queries, agentprotocol.CandidateQuery{Name: c.Name, Installed: versionOrEmpty(c.From), Fixed: versionOrEmpty(c.Fixed)})
		}
	}
	// A kernel upgrade's findings are on the old kernel's packages, which
	// nothing newer replaces under the same name: only its metapackages
	// count.
	for _, f := range item.Findings {
		if item.Action != "kernel-upgrade" && !seen[f.Package] && agentprotocol.PackageName.MatchString(f.Package) {
			seen[f.Package] = true
			queries = append(queries, agentprotocol.CandidateQuery{Name: f.Package, Installed: versionOrEmpty(f.Installed), Fixed: versionOrEmpty(f.Fixed)})
		}
	}
	if len(queries) == 0 {
		return
	}
	queries = queries[:min(len(queries), 500)]
	prior := refreshed[environmentID]
	if prior != nil && !prior.OK {
		check(prior.Name, prior.OK, prior.Detail)
		return
	}
	res, err := m.OSCandidates(ctx, agent, agentprotocol.OSCandidatesRequest{Packages: queries, Refresh: prior == nil})
	// What the agent answered is in res; err is then only its Error again.
	if err != nil && res.Error != "" && err.Error() == res.Error {
		err = nil
	}
	if prior == nil {
		c := DryCheck{Name: "Repositories", OK: true}
		failed, warned := []string{}, []string{}
		for _, r := range res.Repositories {
			line := strings.TrimSpace(r.Name + " (" + r.URL + "): " + r.Message)
			if r.URL == "" {
				line = firstNonEmpty(r.Name, "apt") + ": " + r.Message
			}
			if r.Error {
				failed = append(failed, line)
			} else {
				warned = append(warned, line)
			}
		}
		switch {
		case err != nil:
			c.OK, c.Detail = false, "Could not refresh the package metadata: "+err.Error()
		case !res.Refreshed && strings.Contains(res.Error, "-os-updates"):
			c.OK, c.Detail = false, "Refreshing package metadata needs the agent's -os-updates, which the upgrade needs too"
		case !res.Refreshed && len(failed) > 0:
			what := "1 repository"
			if len(failed) > 1 {
				what = fmt.Sprintf("%d repositories", len(failed))
			}
			c.OK, c.Detail = false, fmt.Sprintf("%s failed the refresh, so the upgrade would fail too: %s. Fix or disable them, then dry-run again", what, strings.TrimSuffix(strings.Join(failed, "; "), "."))
		case !res.Refreshed && res.Error != "":
			c.OK, c.Detail = false, res.Error
		case len(warned) > 0:
			c.Detail = "Refreshed; warns: " + strings.Join(warned, "; ")
		case res.Refreshed:
			c.Detail = "Refreshed the package metadata; every repository answered"
		default:
			c.Detail = "Nothing to refresh for " + firstNonEmpty(res.Manager, "this package manager")
		}
		refreshed[environmentID] = &c
		check(c.Name, c.OK, c.Detail)
		if !c.OK {
			return
		}
	}
	if err != nil || res.Error != "" {
		check("Versions", false, "Could not read the candidate versions: "+firstNonEmpty(errString(err), res.Error))
		return
	}
	problems, warnings := []string{}, []string{}
	for _, c := range res.Candidates {
		current := firstNonEmpty(c.Current, c.Installed)
		switch {
		case c.Candidate == "":
			problems = append(problems, c.Name+": the repositories no longer have it")
		case !c.Newer:
			warnings = append(warnings, fmt.Sprintf("%s %s is already the newest version, installed outside the plan; rescan the server to update the plan", c.Name, firstNonEmpty(current, c.Candidate)))
		case c.Compare == "lt":
			problems = append(problems, fmt.Sprintf("%s: the repositories offer %s, below the fix %s", c.Name, c.Candidate, c.Fixed))
		case planned[c.Name] != "" && planned[c.Name] != c.Candidate:
			warnings = append(warnings, fmt.Sprintf("%s: planned %s, the repositories now offer %s", c.Name, planned[c.Name], c.Candidate))
		}
	}
	switch {
	case len(problems) > 0:
		check("Versions", false, strings.Join(append(problems, warnings...), "; "))
	case len(warnings) > 0:
		check("Versions", true, "Warns: "+strings.Join(warnings, "; "))
	default:
		check("Versions", true, "The planned versions are still what the package manager would install")
	}
}

// versionOrEmpty drops what the agent would refuse as a version.
func versionOrEmpty(v string) string {
	if agentprotocol.PackageVersion.MatchString(v) {
		return v
	}
	return ""
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
