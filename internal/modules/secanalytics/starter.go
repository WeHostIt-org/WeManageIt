package secanalytics

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// starterRule is one rule of the starter pack. The pack is installed as
// drafts: nothing alerts until someone enables a rule. A rule already
// installed (by its key) is never changed again, so edits are kept.
type starterRule struct {
	key string
	in  RuleInput
}

func th(where string, min int) Threshold { return Threshold{Where: where, Min: min} }

// Starter is the starter pack.
var Starter = []starterRule{
	{"ssh-brute-force", RuleInput{Name: "SSH Brute Force", Severity: "medium",
		Description: "Ten or more failed SSH sign-ins from one address on a Server within 10 minutes. Reads the journal or auth log lines Observe collects.",
		Tags:        []string{"attack.credential_access", "attack.t1110"},
		Definition: Definition{Source: "logs", Kind: "threshold", Where: `body contains "sshd" and (body contains "Failed password" or body contains "Invalid user")`,
			GroupBy: []string{"bodyIp"}, WindowMinutes: 10, Thresholds: []Threshold{th("", 10)}}}},
	{"ssh-success-after-failures", RuleInput{Name: "SSH Sign-in After Failures", Severity: "high",
		Description: "An address signed in over SSH after five or more failures within 15 minutes on the same Server.",
		Tags:        []string{"attack.credential_access", "attack.t1110", "attack.initial_access", "attack.t1078"},
		Definition: Definition{Source: "logs", Kind: "threshold", Where: `body contains "sshd" and (body contains "Failed password" or body contains "Accepted ")`,
			GroupBy: []string{"bodyIp"}, WindowMinutes: 15, Thresholds: []Threshold{th(`body contains "Failed password"`, 5), th(`body contains "Accepted "`, 1)}}}},
	{"admin-new-country", RuleInput{Name: "Administrator Sign-in From a New Country or Network", Severity: "high",
		Description: "An administrator signed in to WeManageIt from a country and network not seen for them in 30 days. Needs GeoIP on in the firewall settings.",
		Tags:        []string{"attack.initial_access", "attack.t1078"},
		Definition: Definition{Source: "audit", Kind: "new_value", Where: `action = "auth.login" and outcome startswith "success" and actorRole = "admin"`,
			GroupBy: []string{"actor"}, NewFields: []string{"geo", "asn"}, BaselineDays: 30, WindowMinutes: 60}}},
	{"sudo-su-failures", RuleInput{Name: "Sudo or Su Failures", Severity: "medium",
		Description: "Three or more failed sudo or su attempts on a Server within 10 minutes.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1548.003"},
		Definition: Definition{Source: "logs", Kind: "threshold",
			Where:   `(body contains "sudo" and (body contains "incorrect password attempt" or body contains "authentication failure" or body contains "NOT in sudoers")) or body contains "FAILED su"`,
			GroupBy: []string{}, WindowMinutes: 10, Thresholds: []Threshold{th("", 3)}}}},
	{"privileged-container", RuleInput{Name: "Container Started with Privileged Flags", Severity: "high",
		Description: "A log line records a container started privileged or with the host's namespaces, such as an audited docker command line.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1611"},
		Definition: Definition{Source: "logs", Kind: "match",
			Where:   `body matches "(?i)(docker|podman|nerdctl).*(--privileged|--pid[ =]host|--net(work)?[ =]host|--cap-add[ =](all|sys_admin))"`,
			GroupBy: []string{}, WindowMinutes: 60}}},
	{"new-inbound-port", RuleInput{Name: "New Listening Port Receiving Traffic", Severity: "medium",
		Description: "A Server received connections on a port and protocol it had not served in 30 days. Needs traffic sampling on the Server.",
		Tags:        []string{"attack.command_and_control", "attack.t1571"},
		Definition:  Definition{Source: "flows", Kind: "new_value", Where: `direction = "in"`, GroupBy: []string{}, NewFields: []string{"port", "proto"}, BaselineDays: 30, WindowMinutes: 60}}},
	// Windows: the agent writes sign-ins and account changes of the Security
	// log as lines that read the same in every language (docs/WINDOWS.md).
	{"windows-brute-force", RuleInput{Name: "Windows Brute Force", Severity: "medium",
		Description: "Ten or more failed sign-ins from one address on a Windows server within 10 minutes, over Remote Desktop or the network.",
		Tags:        []string{"attack.credential_access", "attack.t1110"},
		Definition: Definition{Source: "logs", Kind: "threshold", Where: `body startswith "Windows sign-in failed from "`,
			GroupBy: []string{"bodyIp"}, WindowMinutes: 10, Thresholds: []Threshold{th("", 10)}}}},
	{"windows-success-after-failures", RuleInput{Name: "Windows Sign-in After Failures", Severity: "high",
		Description: "An address signed in to a Windows server after five or more failures within 15 minutes.",
		Tags:        []string{"attack.credential_access", "attack.t1110", "attack.initial_access", "attack.t1078"},
		Definition: Definition{Source: "logs", Kind: "threshold", Where: `body startswith "Windows sign-in "`,
			GroupBy: []string{"bodyIp"}, WindowMinutes: 15, Thresholds: []Threshold{th(`body startswith "Windows sign-in failed from "`, 5), th(`body startswith "Windows sign-in succeeded from "`, 1)}}}},
	{"windows-new-account", RuleInput{Name: "New Windows Account", Severity: "medium",
		Description: "Someone created an account on a Windows server or in its domain.",
		Tags:        []string{"attack.persistence", "attack.t1136"},
		Definition:  Definition{Source: "logs", Kind: "match", Where: `body startswith "Windows account created: "`, GroupBy: []string{}, WindowMinutes: 15}}},
	{"windows-new-administrator", RuleInput{Name: "New Windows Administrator", Severity: "high",
		Description: "Someone was added to a Windows group with power over the computer or domain, such as Administrators, Remote Desktop Users or Domain Admins.",
		Tags:        []string{"attack.persistence", "attack.privilege_escalation", "attack.t1098"},
		Definition:  Definition{Source: "logs", Kind: "match", Where: `body startswith "Windows powerful group "`, GroupBy: []string{}, WindowMinutes: 15}}},
	{"windows-log-cleared", RuleInput{Name: "Windows Security Log Cleared", Severity: "high",
		Description: "Someone cleared the Security log of a Windows server, which hides what happened before.",
		Tags:        []string{"attack.defense_evasion", "attack.t1070.001"},
		Definition:  Definition{Source: "logs", Kind: "match", Where: `body startswith "Windows Security log cleared"`, GroupBy: []string{}, WindowMinutes: 15}}},
	{"windows-new-service", RuleInput{Name: "New Windows Service", Severity: "low",
		Description: "A service was installed on a Windows server. Programs and updates do this too. Needs log collection set to everything for the server.",
		Tags:        []string{"attack.persistence", "attack.t1543.003"},
		Definition:  Definition{Source: "logs", Kind: "match", Where: `body startswith "Windows service installed: "`, GroupBy: []string{}, WindowMinutes: 60}}},
	{"docker-socket-access", RuleInput{Name: "Docker Socket Access", Severity: "medium",
		Description: "A log line shows something reaching the Docker socket, such as an audit rule watching /var/run/docker.sock.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1611"},
		Definition:  Definition{Source: "logs", Kind: "match", Where: `body contains "docker.sock"`, GroupBy: []string{}, WindowMinutes: 60}}},
	{"outbound-new-country", RuleInput{Name: "Outbound Traffic to a New Country", Severity: "low",
		Description: "A Server sent traffic to a country it had not talked to in 30 days. Needs traffic sampling and GeoIP.",
		Tags:        []string{"attack.exfiltration", "attack.t1041"},
		Definition:  Definition{Source: "flows", Kind: "new_value", Where: `direction = "out" and geo != ""`, GroupBy: []string{}, NewFields: []string{"geo"}, BaselineDays: 30, WindowMinutes: 60}}},
	{"audit-mass-delete", RuleInput{Name: "Mass Deletion in WeManageIt", Severity: "high",
		Description: "Twenty or more deletions by one person in WeManageIt within 10 minutes.",
		Tags:        []string{"attack.impact", "attack.t1485"},
		Definition: Definition{Source: "audit", Kind: "threshold", Where: `outcome startswith "success" and (action contains "delete" or action endswith ".remove")`,
			GroupBy: []string{"actor"}, WindowMinutes: 10, Thresholds: []Threshold{th("", 20)}}}},
	{"audit-new-api-key", RuleInput{Name: "New API Key", Severity: "low",
		Description: "Someone created an API key in WeManageIt.",
		Tags:        []string{"attack.persistence", "attack.t1098"},
		Definition:  Definition{Source: "audit", Kind: "match", Where: `action = "auth.api-key.create" and outcome startswith "success"`, GroupBy: []string{"actor"}, WindowMinutes: 15}}},
	{"audit-rights-change", RuleInput{Name: "Rights or Role Changed", Severity: "medium",
		Description: "Someone granted or revoked permissions, or changed a role or role template, in WeManageIt.",
		Tags:        []string{"attack.persistence", "attack.privilege_escalation", "attack.t1098"},
		Definition: Definition{Source: "audit", Kind: "match",
			Where:   `action in ("iam.permission.grant", "iam.permission.revoke", "iam.role.save", "iam.role.remove", "auth.role.set") and outcome startswith "success"`,
			GroupBy: []string{"actor"}, WindowMinutes: 15}}},
	{"audit-secret-reveal", RuleInput{Name: "Secret Revealed", Severity: "medium",
		Description: "Someone revealed a secret in WeManageIt, such as a backup key or a container's hidden values.",
		Tags:        []string{"attack.credential_access", "attack.t1552"},
		Definition:  Definition{Source: "audit", Kind: "match", Where: `action endswith ".reveal" and outcome startswith "success"`, GroupBy: []string{"actor"}, WindowMinutes: 15}}},
	{"pangolin-auth-failures", RuleInput{Name: "Pangolin Sign-in Failures", Severity: "medium",
		Description: "Twenty or more refused Pangolin sign-ins from one address within 10 minutes.",
		Tags:        []string{"attack.credential_access", "attack.t1110"},
		Definition: Definition{Source: "events", Kind: "threshold", Where: `source = "pangolin" and action = "auth_failed"`,
			GroupBy: []string{"srcIp"}, WindowMinutes: 10, Thresholds: []Threshold{th("", 20)}}}},
	{"cloudflare-waf-spike", RuleInput{Name: "Cloudflare WAF Spike", Severity: "medium",
		Description: "Two hundred or more requests blocked or challenged by Cloudflare for one host within 15 minutes.",
		Tags:        []string{"attack.initial_access", "attack.t1190"},
		Definition: Definition{Source: "events", Kind: "threshold", Where: `source = "cloudflare" and action in ("block", "challenge")`,
			GroupBy: []string{"host"}, WindowMinutes: 15, Thresholds: []Threshold{th("", 200)}}}},
	// File integrity monitoring (phase SA2): changes the agent finds on
	// Servers where it is turned on.
	{"fim-ssh-keys", RuleInput{Name: "SSH Authorized Keys Changed", Severity: "high",
		Description: "A user's authorized_keys file was added, changed or removed, so who may sign in over SSH changed.",
		Tags:        []string{"attack.persistence", "attack.t1098.004"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `category = "ssh_keys" and kind = "file"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-new-account", RuleInput{Name: "New User or Group", Severity: "medium",
		Description: "A user or group was added on a Server.",
		Tags:        []string{"attack.persistence", "attack.t1136.001"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `kind in ("user", "group") and change = "added"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-persistence", RuleInput{Name: "Cron or Systemd Unit Changed", Severity: "medium",
		Description: "A cron table or systemd unit changed outside a package update.",
		Tags:        []string{"attack.persistence", "attack.t1053.003", "attack.t1543.002"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `category in ("cron", "systemd") and kind = "file" and duringUpdate = "no"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-binary-changed", RuleInput{Name: "System Binary Changed Outside a Package Update", Severity: "high",
		Description: "A program in a system or local binary directory was added or changed while no package was installed or updated.",
		Tags:        []string{"attack.persistence", "attack.defense_evasion", "attack.t1554"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `category = "binary" and kind = "file" and change in ("added", "modified") and duringUpdate = "no"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-sudoers", RuleInput{Name: "Sudoers Changed", Severity: "high",
		Description: "The sudo configuration changed outside a package update.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1548.003"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `category = "sudo" and kind = "file" and duringUpdate = "no"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-kernel-module", RuleInput{Name: "New Kernel Module Loaded", Severity: "medium",
		Description: "A kernel module that was not loaded at the previous scan is loaded now.",
		Tags:        []string{"attack.persistence", "attack.t1547.006"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `kind = "module" and change = "added"`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
	{"fim-container-host-access", RuleInput{Name: "Container with Host Access", Severity: "high",
		Description: "A running container is privileged, shares the host's process or network namespace, or mounts the Docker socket or a sensitive host path.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1611"},
		Definition:  Definition{Source: "fim", Kind: "match", Where: `kind = "container" and change in ("added", "modified")`, GroupBy: []string{"path"}, WindowMinutes: 60}}},
}

// installStarter adds the starter rules a tenant is missing, as drafts.
// Each tenant has its own copy (unique per tenant and key).
func installStarter(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, tenantID tenant.ID) error {
	for _, s := range Starter {
		in := s.in
		in.Status, in.Origin, in.Alert = "draft", "starter", true
		in.normalize()
		tags, _ := json.Marshal(in.Tags)
		refs, _ := json.Marshal(in.References)
		def, _ := json.Marshal(in.Definition)
		id := platform.ID()
		tag, err := q.Exec(ctx, `INSERT INTO sec_rules(id,name,description,severity,status,tags,refs,definition,alert,origin,starter_key,created_by,updated_by,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,'starter',$9,'WeManageIt','WeManageIt',$10) ON CONFLICT (tenant_id, starter_key) DO NOTHING`,
			id, in.Name, in.Description, in.Severity, in.Status, tags, refs, def, s.key, int64(tenantID))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			if _, err = q.Exec(ctx, `INSERT INTO sec_rule_versions(rule_id,version,rule,saved_by,tenant_id) VALUES($1,1,$2,'WeManageIt',$3)`, id, ruleJSON(in), int64(tenantID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureStarter installs the starter rules for every tenant that lacks
// some: the platform tenant when Core starts, others as they appear.
func (m *Module) ensureStarter(ctx context.Context) error {
	ids := []int64{int64(tenant.Platform)}
	var exists bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('tenants') IS NOT NULL`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		rows, err := m.DB.Query(ctx, `SELECT t.id FROM tenants t WHERE t.status <> 'archived' AND t.id <> 1
 AND (SELECT count(*) FROM sec_rules r WHERE r.tenant_id=t.id AND r.starter_key IS NOT NULL) < $1`, len(Starter))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	for _, id := range ids {
		// Each tenant's rules are written as that tenant, so row security
		// admits them once it is enforced.
		if err := installStarter(tenant.With(ctx, tenant.ID(id)), m.DB, tenant.ID(id)); err != nil {
			return err
		}
	}
	return nil
}
