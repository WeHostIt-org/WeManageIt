package changes

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// None marks execution kinds that change nothing: reads, scans, checks,
// plans, dry runs, validations and backups.
const None = ""

// kinds classifies execution kinds. Kinds that end in "." cover every kind
// with that prefix; exact kinds win over prefixes.
var kinds = map[string]string{
	// Deploys
	"compose.":         Deploys, // create, deploy, start, stop, restart, down, pull (Pull Images)
	"compose.validate": None,
	"compose.test":     None,
	// Clears the directory a moved Stack left; nothing that runs changes.
	"compose.remove-old-directory": None,
	"swarm.stack.deploy":           Deploys,
	"git.deploy":                   Deploys,
	"gitops.apply":                 Deploys,
	"gitops.reconcile":             Deploys,
	"iac.apply":                    Deploys, // applies an approved infrastructure plan
	"appcatalog.install":           Deploys,
	"appcatalog.repair":            Deploys,
	"appcatalog.remove":            Deploys,
	"appcatalog.update":            Updates,
	"template.kubernetes":          Deploys,
	"container.create":             Deploys,
	"secret.rotate":                Deploys, // deploys what uses the secret again
	"container.replace":            Deploys,
	"app.build":                    Deploys,
	"workload.move":                Deploys,
	"import.apply":                 Deploys,
	"plugin.import.apply":          Deploys,
	// Updates
	"updates.apply":        Updates,
	"updatebot.apply":      Updates,
	"updatebot.rollback":   Updates,
	"host.packages":        Updates,
	"proxmox.update":       Updates,
	"proxmox.node-upgrade": Updates, // a node's packages, as an execution
	// Proxmox operations: start, stop, reboot, migrate, snapshot rollback
	"proxmox.operation": Other,
	// Proxmox provisioning: creating guests and templates, adopting guests.
	"proxmox.provisioning.": Other,
	// The executions they run: a new guest, a template build.
	"proxmox.provision": Other,
	"proxmox.template":  Other,
	// Proxmox guest management: configuration, clones, templates, deletion
	// and decommissioning, snapshot clean-up, planned node reboots, orphans.
	"proxmox.guest.":           Other,
	"proxmox.snapshot.":        Other,
	"proxmox.snapshot-cleanup": Other,
	"proxmox.node.":            Other,
	"proxmox.orphans.":         Other,
	// Proxmox storage, node networking and SDN, and the firewall, as
	// requested and as executions.
	"proxmox.storage.":         Other,
	"proxmox.storage-download": Other,
	"proxmox.network.":         Other,
	"proxmox.firewall.":        Other,
	"proxmox.firewall-change":  Other,
	// Proxmox access (users, groups, tokens, ACLs and rotation), cluster
	// options and backup jobs, as requested.
	"proxmox.access.":    Other,
	"proxmox.cluster.":   Other,
	"proxmox.backupjob.": Other,
	// Running a backup job, or capturing a node's own configuration, is a
	// backup.
	"proxmox.backupjob.run": None,
	"proxmox.backup-job":    None,
	"proxmox.host-backup":   None,
	// Proxmox Backup Server changes, built in and under the retired
	// plugin's kinds, are one class, so freezes and overrides written for
	// either hold both.
	"proxmox.pbs.":           Other,
	"plugin.wemanageit.pbs.": Other,
	"image.pull":             Updates,
	"image.prune":            Updates,
	"plugin.install":         Updates,
	// CrowdSec: plain hub upgrades are updates; plans that install, remove
	// or disable items or change configuration are other changes.
	"crowdsec.hub.upgrade": Updates,
	"crowdsec.hub.":        Other,
	"crowdsec.config.":     Other,
	// Docs public sites: routes a plugin makes for a site's host name.
	"docs.site.route": Other,
	// Remediation
	"vulnerability.remediate": Remediation,
	"compliance.remediate":    Remediation,
	// Restores
	"backup.restore":     Restores,
	"backup.recovery":    Restores,
	"proxmox.restore":    Restores,
	"kubernetes.restore": Restores,
	"crowdsec.restore":   Restores,
	// Automation
	"action.run":     Automation,
	"action.host":    Automation,
	"procedure.run":  Automation,
	"flow.run":       Automation,
	"pipeline.run":   Automation,
	"edge.job":       Automation,
	"container.exec": Automation,
	"plugin.job":     Automation,
	"checkout.":      Automation,
	// Not changes
	"action.lock":         None,
	"backup.run":          None,
	"proxmox.backup":      None,
	"proxmox.verify":      None,
	"kubernetes.snapshot": None,
	"kubernetes.drill":    None,
	"backup.maintenance":  None,
	"backup.restoretest":  None,
	"backup.recoverytest": None,
	"database.backup":     None,
	"build.run":           None,
	"compliance.":         None, // scan, evaluate, drift, dry run; remediate is above
	"vulnerability.":      None, // scan, refresh, intel, ai, candidates, dry run, rescan
	"git.refresh":         None,
	"git.stack-refresh":   None,
	"git.sync":            None,
	"gitops.plan":         None,
	"iac.plan":            None, // the plan run only reads; nothing is applied
	"updates.check":       None,
	"updatebot.scan":      None, // reads files and registries, opens proposals
	"uptime.import":       None,
	"plugin.import.scan":  None,
	// Test kinds of the jobs module's own tests.
	"test": None, "test.": None, "hang": None, "holder": None, "idle": None,
}

// Classify is the change class of an execution kind: None for kinds that
// change nothing, Other for kinds nobody classified (so new kinds are
// treated as changes until they are).
func Classify(kind string) string {
	class, _ := classify(kind)
	return class
}

// classify also reports whether the kind is listed.
func classify(kind string) (string, bool) {
	if c, ok := kinds[kind]; ok {
		return c, true
	}
	best, class := "", Other
	for k, c := range kinds {
		if strings.HasSuffix(k, ".") && strings.HasPrefix(kind, k) && len(k) > len(best) {
			best, class = k, c
		}
	}
	return class, best != ""
}

// Classified reports whether an execution kind is in the classification
// (directly or by prefix).
func Classified(kind string) bool {
	_, ok := classify(kind)
	return ok
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// targets finds the Servers and Stacks an execution touches from its
// resource key and payload: keys such as environmentId, serverId and
// stackId at any depth, objects named environment or server with an id,
// stack or environment target lists ({kind, id}), and nested prepared
// executions (a Procedure's stages). IDs are not checked against the
// database here.
func targets(resource string, payload []byte) (servers, stacks []string) {
	add := func(list *[]string, id string) {
		if uuidPattern.MatchString(id) && !slices.Contains(*list, strings.ToLower(id)) {
			*list = append(*list, strings.ToLower(id))
		}
	}
	if kind, id, ok := strings.Cut(resource, ":"); ok {
		switch kind {
		case "stack":
			add(&stacks, id)
		case "environment", "server", "host":
			add(&servers, id)
		}
	}
	var v any
	if json.Unmarshal(payload, &v) != nil {
		return
	}
	nodes := 0
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		nodes++
		if depth > 10 || nodes > 20000 {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e, depth+1)
			}
		case map[string]any:
			// A target such as {kind: "stack", id: …}.
			if k, ok := x["kind"].(string); ok {
				if id, ok := x["id"].(string); ok {
					switch k {
					case "stack":
						add(&stacks, id)
					case "environment", "server":
						add(&servers, id)
					}
				}
			}
			for key, val := range x {
				k := strings.ToLower(strings.ReplaceAll(key, "_", ""))
				switch k {
				case "stackid":
					if s, ok := val.(string); ok {
						add(&stacks, s)
					}
				case "environmentid", "serverid", "envid":
					if s, ok := val.(string); ok {
						add(&servers, s)
					}
				case "stackids", "environmentids", "serverids":
					if l, ok := val.([]any); ok {
						for _, e := range l {
							if s, ok := e.(string); ok {
								if k == "stackids" {
									add(&stacks, s)
								} else {
									add(&servers, s)
								}
							}
						}
					}
				case "environment", "server":
					if o, ok := val.(map[string]any); ok {
						if id, ok := o["id"].(string); ok {
							add(&servers, id)
						}
					}
				case "payload":
					// A prepared execution's payload may be a JSON string.
					if s, ok := val.(string); ok && len(s) > 1 && (s[0] == '{' || s[0] == '[') {
						var inner any
						if json.Unmarshal([]byte(s), &inner) == nil {
							walk(inner, depth+1)
						}
						continue
					}
				case "resource":
					if s, ok := val.(string); ok {
						a, b := targets(s, nil)
						for _, id := range a {
							add(&servers, id)
						}
						for _, id := range b {
							add(&stacks, id)
						}
					}
				}
				walk(val, depth+1)
			}
		}
	}
	walk(v, 0)
	return
}
