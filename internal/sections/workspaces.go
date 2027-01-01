package sections

import (
	"fmt"
	"slices"
	"strings"
)

// Match finds the names (kinds of execution, types of alert) that belong to
// one workspace, in Go and in SQL alike.
type Match struct {
	// Exact names, and Prefixes of names less those another workspace has.
	Exact, Prefixes          []string
	Except, ExceptedPrefixes []string
}

// Has says whether the workspace has the name.
func (m Match) Has(name string) bool {
	begins := func(p string) bool { return strings.HasPrefix(name, p) }
	return slices.Contains(m.Exact, name) || slices.ContainsFunc(m.Prefixes, begins) &&
		!slices.Contains(m.Except, name) && !slices.ContainsFunc(m.ExceptedPrefixes, begins)
}

// SQL is the condition that column holds one of the names, its four
// parameters (Args) numbered from first.
func (m Match) SQL(column string, first int) string {
	return fmt.Sprintf(`(%[1]s=ANY($%[2]d::text[]) OR (%[1]s ^@ ANY($%[3]d::text[]) AND %[1]s<>ALL($%[4]d::text[]) AND NOT %[1]s ^@ ANY($%[5]d::text[])))`,
		column, first, first+1, first+2, first+3)
}

// Args are SQL's parameters.
func (m Match) Args() []any {
	return []any{m.Exact, m.Prefixes, m.Except, m.ExceptedPrefixes}
}

type prefixed struct{ prefix, section string }

func workspaceOf(section string) string {
	ws, _, _ := strings.Cut(section, "/")
	return ws
}

// matchOf is what workspace has of names mapped one by one and by prefix
// (the first that fits), those with trim before their name without it.
func matchOf(workspace string, exact map[string]string, prefixes []prefixed, trim string) Match {
	m := Match{Exact: []string{}, Prefixes: []string{}, Except: []string{}, ExceptedPrefixes: []string{}}
	add := func(in, out *[]string, name, section string) {
		name, ok := strings.CutPrefix(name, trim)
		switch {
		case !ok:
		case workspaceOf(section) == workspace:
			*in = append(*in, name)
		default:
			*out = append(*out, name)
		}
	}
	for name, section := range exact {
		add(&m.Exact, &m.Except, name, section)
	}
	others := []string{}
	for _, p := range prefixes {
		add(&m.Prefixes, &others, p.prefix, p.section)
	}
	// Only another workspace's narrower prefix takes names away.
	for _, o := range others {
		if slices.ContainsFunc(m.Prefixes, func(p string) bool { return strings.HasPrefix(o, p) }) {
			m.ExceptedPrefixes = append(m.ExceptedPrefixes, o)
		}
	}
	slices.Sort(m.Exact)
	slices.Sort(m.Except)
	return m
}

// AlertsIn are the types of alert (without alert.) that belong to a
// workspace.
func AlertsIn(workspace string) Match {
	return matchOf(workspace, eventSections, eventPrefixes, "alert.")
}

// jobSections map the kinds of execution whose family (jobPrefixes) belongs
// to another workspace.
var jobSections = map[string]string{
	"database.backup":     "backup-recovery/backups",
	"proxmox.backup":      "backup-recovery/backups",
	"proxmox.backup-job":  "backup-recovery/backups",
	"proxmox.host-backup": "backup-recovery/backups",
	"proxmox.restore":     "backup-recovery/backups",
	"proxmox.verify":      "backup-recovery/backups",
	"kubernetes.snapshot": "backup-recovery/backups",
	"kubernetes.drill":    "backup-recovery/backups",
	"kubernetes.restore":  "backup-recovery/backups",
	"git.deploy":          "infrastructure/compose-stacks",
	"git.stack-refresh":   "infrastructure/compose-stacks",
}

// jobPrefixes map each family of executions to the section it is about.
var jobPrefixes = []prefixed{
	{"compose.", "infrastructure/compose-stacks"},
	{"container.", "infrastructure/containers"},
	{"image.", "infrastructure/containers"},
	{"swarm.", "infrastructure/docker-swarm"},
	{"kubernetes.", "infrastructure/kubernetes"},
	{"template.", "infrastructure"},
	{"appcatalog.", "infrastructure"},
	{"proxmox.", "infrastructure/proxmox"},
	{"host.", "infrastructure/environments"},
	{"edge.", "infrastructure"},
	{"workload.", "infrastructure"},
	{"import.", "infrastructure"},
	{"updates.", "infrastructure/image-updates"},
	{"updatebot.", "infrastructure/update-proposals"},
	{"backup.", "backup-recovery/backups"},
	{"compliance.", "security-access/compliance"},
	{"vulnerability.", "security-access/vulnerabilities"},
	{"secret.", "security-access/secrets"},
	{"action.", "automation/actions"},
	{"flow.", "automation/flows"},
	{"procedure.", "automation/procedures"},
	{"pipeline.", "automation/pipelines"},
	{"build.", "automation/image-builds"},
	{"app.", "automation/apps"},
	{"checkout.", "automation/checkouts"},
	{"gitops.", "automation/gitops-automation"},
	{"git.", "integrations/git-repositories"},
	{"plugin.", "integrations"},
	{"uptime.", "status/monitors"},
	{"iac.", "iac"},
}

// ForJob is the section a kind of execution is about, or "" for one no
// mapping names.
func ForJob(kind string) string {
	if s, ok := jobSections[kind]; ok {
		return s
	}
	for _, p := range jobPrefixes {
		if strings.HasPrefix(kind, p.prefix) {
			return p.section
		}
	}
	return ""
}

// JobsIn are the kinds of execution that belong to a workspace.
func JobsIn(workspace string) Match { return matchOf(workspace, jobSections, jobPrefixes, "") }

// WorkspaceOfJob is the id of the workspace a kind of execution belongs to,
// such as infrastructure, or "".
func WorkspaceOfJob(kind string) string { return workspaceOf(ForJob(kind)) }

// WorkspaceOfAlert is the id of the workspace a type of alert belongs to.
func WorkspaceOfAlert(alertType string) string { return workspaceOf(ForEvent("alert." + alertType)) }

// resourceSections map the kinds of resource and inventory asset that
// incidents, Runbooks and issues name and no search result has. An asset
// that is only a name (service aside, external) belongs to none.
var resourceSections = map[string]string{
	"uptime-monitor":      "status/monitors",
	"firewall":            "security-access/firewall",
	"certificate":         "websites/sites",
	"domain":              "websites/sites",
	"crowdsec-bouncer":    "security-access/crowdsec",
	"crowdsec-machine":    "security-access/crowdsec",
	"backup-repository":   "backup-recovery/backups",
	"iac-environment":     "iac",
	"iac-resource":        "iac",
	"connection-resource": "automation/connections",
	"workspace_item":      "automation",
	"http-route":          "automation/http-routes",
	"network":             "infrastructure",
	"volume":              "infrastructure",
	"image":               "infrastructure",
	"host":                "infrastructure",
	"hardware":            "infrastructure",
	"fleet":               "infrastructure",
	"cluster":             "infrastructure",
	"k8s-node":            "infrastructure",
	"k8s-namespace":       "infrastructure",
	"k8s-object":          "infrastructure",
	"kubernetes":          "infrastructure",
	"proxmox-cluster":     "infrastructure",
	"proxmox-node":        "infrastructure",
	"proxmox-guest":       "infrastructure",
	"proxmox-storage":     "infrastructure",
	"cloud-server":        "infrastructure",
	"object-storage":      "infrastructure",
	"stack-service":       "infrastructure",
	"swarm-stack":         "infrastructure",
	"swarm-service":       "infrastructure",
	"database":            "infrastructure",
	"core-database":       "infrastructure",
}

// WorkspaceOfResource is the id of the workspace a kind of resource belongs
// to, or "".
func WorkspaceOfResource(kind string) string {
	if s, ok := resourceSections[kind]; ok {
		return workspaceOf(s)
	}
	return workspaceOf(ForSearchType(kind))
}

// ResourcesIn are the kinds of resource that belong to a workspace.
func ResourcesIn(workspace string) []string {
	out := []string{}
	for _, m := range []map[string]string{searchSections, resourceSections} {
		for kind := range m {
			if WorkspaceOfResource(kind) == workspace && !slices.Contains(out, kind) {
				out = append(out, kind)
			}
		}
	}
	slices.Sort(out)
	return out
}

// incidentSources are the sources of incident (besides an alert) that
// belong to a workspace, whatever they are about.
var incidentSources = map[string]string{"vulnerability": "security-access", "compliance": "security-access", "execution": "automation"}

// WorkspaceOfSource is the id of the workspace an incident's source belongs
// to, or "" when only what it is about says.
func WorkspaceOfSource(source string) string { return incidentSources[source] }

// SourcesIn are the sources of incident that belong to a workspace.
func SourcesIn(workspace string) []string {
	out := []string{}
	for source, ws := range incidentSources {
		if ws == workspace {
			out = append(out, source)
		}
	}
	slices.Sort(out)
	return out
}
