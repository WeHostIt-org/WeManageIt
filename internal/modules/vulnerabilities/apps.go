package vulnerabilities

import (
	"context"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// changeSchema is the eighth schema version: changes proposed to Git for
// findings, verified once what replaced the vulnerable image runs.
const changeSchema = `CREATE TABLE vuln_changes(id uuid PRIMARY KEY,run_id uuid REFERENCES vuln_runs(id) ON DELETE SET NULL,step integer NOT NULL DEFAULT 0,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,finding_id uuid NOT NULL REFERENCES vuln_findings(id) ON DELETE CASCADE,
 url text NOT NULL,branch text NOT NULL DEFAULT '',commit text NOT NULL DEFAULT '',state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','verified')),
 created_at timestamptz NOT NULL DEFAULT now(),verified_at timestamptz);
CREATE INDEX vuln_changes_open ON vuln_changes(environment_id) WHERE state='open';`

// StackFile is a saved stack's Compose file, with the Git repository it
// comes from when Git owns it.
type StackFile struct {
	ID            string
	Name          string
	EnvironmentID string
	Definition    string
	Version       int
	// HostFiles says the stack's files are on the server, so WeManageIt
	// cannot change them.
	HostFiles bool
	Owner     *GitOwner
}

// GitOwner is where a stack's Compose file comes from: a Git repository
// deployment (kind repository, with the file's Path) or a Resource Sync
// (kind sync, whose own files name it).
type GitOwner struct {
	Kind         string
	ID           string
	Name         string
	RepositoryID string
	Repository   string
	URL          string
	Branch       string
	Path         string
}

// GitChange is a change proposed to a repository: its branch, commit and
// merge request (Request false: open one by hand at URL).
type GitChange struct {
	Branch  string `json:"branch"`
	Commit  string `json:"commit"`
	URL     string `json:"url"`
	Request bool   `json:"request"`
	Note    string `json:"note,omitempty"`
}

// AppSpec is an app a plugin manages (plugin API 5 apps).
type AppSpec struct {
	Plugin     string
	PluginName string
	Connection string
	ID         string
	Label      string
	Project    string
	Images     []string
	// Update says the plugin applies releases itself (a Procedure step).
	Update bool
}

// AppRelease is an app release and the image each service runs in it.
type AppRelease struct {
	Version  string
	Date     string
	Security bool
	URL      string
	Notes    string
	Images   map[string]string
}

// PluginImages are the images a plugin's deployment runs (service →
// reference), and those of its newest catalog version.
type PluginImages struct {
	Plugin  string
	Name    string
	Version string
	Images  map[string]string
	Offer   *PluginOffer
}

// PluginOffer is a catalog version of a plugin.
type PluginOffer struct {
	Version string
	Digest  string
	Source  string
	Images  map[string]string
}

// AppSource is what installed plugins say about the apps they manage and
// the images they run, and how releases and versions are applied.
type AppSource interface {
	Apps(ctx context.Context) ([]AppSpec, error)
	Releases(ctx context.Context, a AppSpec, environmentID, project string, services map[string]string) (string, []AppRelease, error)
	PrepareAppUpdate(ctx context.Context, a AppSpec, environmentID, project, version string) (jobs.Prepared, error)
	Images(ctx context.Context) ([]PluginImages, error)
	PrepareCatalogUpdate(ctx context.Context, plugin, source, version, digest, actor string) (jobs.Prepared, error)
}

// CandidateApp is the app release a candidate image belongs to.
type CandidateApp struct {
	Plugin     string            `json:"plugin"`
	PluginName string            `json:"pluginName"`
	Connection string            `json:"connection"`
	App        string            `json:"app"`
	Label      string            `json:"label"`
	Project    string            `json:"project"`
	Current    string            `json:"current"`
	Version    string            `json:"version"`
	Security   bool              `json:"security"`
	URL        string            `json:"url"`
	Update     bool              `json:"update"`
	Images     map[string]string `json:"images"`
}

// CandidatePlugin is the plugin version a candidate image belongs to.
type CandidatePlugin struct {
	Plugin  string `json:"plugin"`
	Name    string `json:"name"`
	Current string `json:"current"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
	Source  string `json:"source"`
	Service string `json:"service"`
}

// project is a Compose project on a server: its services' images, and
// the app that manages it.
type project struct {
	name     string
	services map[string]string
	app      *AppSpec
}

// matchApps finds the apps plugins manage among a server's Compose
// projects. A project two plugins claim belongs to neither.
func matchApps(apps []AppSpec, projects map[string]*project, out io.Writer) {
	for _, p := range projects {
		matches := []AppSpec{}
		for _, a := range apps {
			if a.Project != "" {
				if ok, _ := path.Match(a.Project, p.name); !ok {
					continue
				}
			}
			if len(a.Images) > 0 {
				found := false
				for _, ref := range p.services {
					name, _, _ := splitImage(ref)
					for _, pattern := range a.Images {
						if ok, _ := path.Match(pattern, name); ok {
							found = true
						}
					}
				}
				if !found {
					continue
				}
			}
			matches = append(matches, a)
		}
		switch {
		case len(matches) == 1:
			a := matches[0]
			p.app = &a
		case len(matches) > 1:
			names := []string{}
			for _, a := range matches {
				names = append(names, a.PluginName)
			}
			fmt.Fprintf(out, "  %s: %s each manage it, so neither does.\n", p.name, strings.Join(names, " and "))
		}
	}
}

// appCandidates are the newer releases' images for a vulnerable service
// of an app, newest first, at most limit releases.
func (m *Module) appCandidates(ctx context.Context, environmentID string, p *project, s *imageSubject, limit int, out io.Writer) ([]imageCandidate, []string) {
	current, releases, err := m.Apps.Releases(ctx, *p.app, environmentID, p.name, p.services)
	if err != nil {
		return nil, []string{p.app.Label + " did not say which releases exist: " + err.Error()}
	}
	newer := []AppRelease{}
	for _, r := range releases {
		if r.Version != "" && (current == "" || compareVersions(r.Version, current) > 0) {
			newer = append(newer, r)
		}
	}
	sort.SliceStable(newer, func(i, j int) bool { return compareVersions(newer[i].Version, newer[j].Version) > 0 })
	service := s.containers[0].Service
	found, problems, seen := []imageCandidate{}, []string{}, map[string]bool{}
	for _, r := range newer[:min(len(newer), limit)] {
		ref := r.Images[service]
		if ref == "" || ref == s.reference || seen[ref] {
			continue
		}
		seen[ref] = true
		name, tag, digest := splitImage(ref)
		if digest == "" {
			d, err := m.RemoteDigest(ctx, environmentID, name+":"+tag)
			if err != nil {
				problems = append(problems, ref+": "+err.Error())
				continue
			}
			digest = d
		}
		found = append(found, imageCandidate{source: "app-release", reference: ref, digest: digest, change: "app", app: &CandidateApp{
			Plugin: p.app.Plugin, PluginName: p.app.PluginName, Connection: p.app.Connection, App: p.app.ID, Label: p.app.Label, Project: p.name,
			Current: current, Version: r.Version, Security: r.Security, URL: r.URL, Update: p.app.Update, Images: r.Images}})
	}
	if len(newer) == 0 {
		fmt.Fprintf(out, "  %s: %s %s is the newest release %s knows.\n", s.reference, p.app.Label, current, p.app.PluginName)
	}
	return found, problems
}

// pluginCandidate is the image a newer catalog version of the plugin that
// runs a vulnerable image would run instead.
func (m *Module) pluginCandidate(ctx context.Context, environmentID string, plugins []PluginImages, s *imageSubject) (*imageCandidate, *PluginImages, string) {
	name, _, _ := splitImage(s.reference)
	for i := range plugins {
		p := &plugins[i]
		for service, ref := range p.Images {
			if n, _, _ := splitImage(ref); n != name {
				continue
			}
			if p.Offer == nil {
				return nil, p, ""
			}
			next := p.Offer.Images[service]
			if next == "" || next == s.reference {
				return nil, p, ""
			}
			n, tag, digest := splitImage(next)
			if digest == "" {
				d, err := m.RemoteDigest(ctx, environmentID, n+":"+tag)
				if err != nil {
					return nil, p, next + ": " + err.Error()
				}
				digest = d
			}
			return &imageCandidate{source: "plugin-version", reference: next, digest: digest, change: "plugin",
				plugin: &CandidatePlugin{Plugin: p.Plugin, Name: p.Name, Current: p.Version, Version: p.Offer.Version, Digest: p.Offer.Digest, Source: p.Offer.Source, Service: service}}, p, ""
		}
	}
	return nil, nil, ""
}

// verifyChanges closes findings whose proposed Git change has taken
// effect: the vulnerable image runs nowhere any more, and nothing on the
// server reports the advisory for the package.
func (m *Module) verifyChanges(ctx context.Context, environmentID string) error {
	// The finding may be resolved already, as no longer deployed, when a
	// scan of another server or the watcher saw its image go first.
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.finding_id::text,c.url,f.resolved_at IS NOT NULL FROM vuln_changes c JOIN vuln_findings f ON f.id=c.finding_id
 WHERE c.state='open' AND c.environment_id::text=$1
 AND NOT EXISTS(SELECT 1 FROM vuln_links WHERE artifact_id=f.artifact_id)
 AND NOT EXISTS(SELECT 1 FROM vuln_findings o JOIN vuln_links l ON l.artifact_id=o.artifact_id WHERE o.resolved_at IS NULL AND o.advisory=f.advisory AND o.package=f.package AND l.environment_id=c.environment_id)`, environmentID)
	if err != nil {
		return err
	}
	type done struct {
		id, finding, url string
		resolved         bool
	}
	list := []done{}
	for rows.Next() {
		var d done
		if err = rows.Scan(&d.id, &d.finding, &d.url, &d.resolved); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	for _, d := range list {
		detail := "No longer reported after the change " + d.url + " was applied; the image it replaced runs nowhere"
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_findings SET resolved_at=COALESCE(resolved_at,now()),workflow='verified' WHERE id::text=$1`, d.finding); err != nil {
			return err
		}
		if !d.resolved {
			if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail) VALUES($1,'resolved',$2)`, d.finding, detail); err != nil {
				return err
			}
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail) VALUES($1,'verified',$2)`, d.finding, detail); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_changes SET state='verified',verified_at=$2 WHERE id::text=$1`, d.id, m.now()); err != nil {
			return err
		}
	}
	return nil
}

// recordChange notes a step's proposed change on its findings: fix
// pending, with the request, until verifyChanges closes them.
func (m *Module) recordChange(ctx context.Context, run Run, step int, environmentID string, change GitChange, findings []PlanFinding) error {
	for _, f := range findings {
		if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_changes(id,run_id,step,environment_id,finding_id,url,branch,commit) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			platform.ID(), run.ID, step, environmentID, f.ID, change.URL, change.Branch, change.Commit); err != nil {
			return err
		}
		if _, err := m.DB.Exec(ctx, `UPDATE vuln_findings SET workflow='fix_pending' WHERE id::text=$1 AND workflow IN ('new','investigating')`, f.ID); err != nil {
			return err
		}
		detail := fmt.Sprintf("Fix pending: %s (remediation run %s step %d)", change.URL, run.ID[:8], step+1)
		if _, err := m.DB.Exec(ctx, `INSERT INTO vuln_events(finding_id,kind,detail,actor) VALUES($1,'remediation',$2,$3)`, f.ID, detail, run.RequestedBy); err != nil {
			return err
		}
	}
	return nil
}
