package secanalytics

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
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
	{"privileged-container", RuleInput{Name: "Container Started With Privileged Flags", Severity: "high",
		Description: "A log line records a container started privileged or with the host's namespaces, such as an audited docker command line.",
		Tags:        []string{"attack.privilege_escalation", "attack.t1611"},
		Definition: Definition{Source: "logs", Kind: "match",
			Where:   `body matches "(?i)(docker|podman|nerdctl).*(--privileged|--pid[ =]host|--net(work)?[ =]host|--cap-add[ =](all|sys_admin))"`,
			GroupBy: []string{}, WindowMinutes: 60}}},
	{"new-inbound-port", RuleInput{Name: "New Listening Port Receiving Traffic", Severity: "medium",
		Description: "A Server received connections on a port and protocol it had not served in 30 days. Needs traffic sampling on the Server.",
		Tags:        []string{"attack.command_and_control", "attack.t1571"},
		Definition:  Definition{Source: "flows", Kind: "new_value", Where: `direction = "in"`, GroupBy: []string{}, NewFields: []string{"port", "proto"}, BaselineDays: 30, WindowMinutes: 60}}},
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
}

// installStarter adds starter rules that are missing, as drafts.
func installStarter(ctx context.Context, tx pgx.Tx) error {
	for _, s := range Starter {
		in := s.in
		in.Status, in.Origin, in.Alert = "draft", "starter", true
		in.normalize()
		tags, _ := json.Marshal(in.Tags)
		refs, _ := json.Marshal(in.References)
		def, _ := json.Marshal(in.Definition)
		id := platform.ID()
		tag, err := tx.Exec(ctx, `INSERT INTO sec_rules(id,name,description,severity,status,tags,refs,definition,alert,origin,starter_key,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,'starter',$9,'WeManageIt','WeManageIt') ON CONFLICT (starter_key) DO NOTHING`,
			id, in.Name, in.Description, in.Severity, in.Status, tags, refs, def, s.key)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			if _, err = tx.Exec(ctx, `INSERT INTO sec_rule_versions(rule_id,version,rule,saved_by) VALUES($1,1,$2,'WeManageIt')`, id, ruleJSON(in)); err != nil {
				return err
			}
		}
	}
	return nil
}
