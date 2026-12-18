package iac

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Ansible runs a project's playbook against an inventory Core builds from
// WeManageIt's Servers: a check (--check --diff) first, then, through the
// same Approvals and Change Calendar as an apply, the playbook itself.
// Runs reach the hosts over SSH with a short-lived certificate step-ca
// signs for the person the run acts as, for the environment's login, on
// Servers where that person may log in as it and run things.

// SSHHost is where a Server's SSH daemon answers.
type SSHHost struct {
	Address string
	Port    int
}

// SSHAccess is a run's SSH access: the hosts it may reach (by Server ID),
// the Servers left out and why, and a key with its certificate and the
// host CA to trust. The key is a secret: it reaches the run's container
// only and is masked in its output.
type SSHAccess struct {
	Hosts       map[string]SSHHost
	Skipped     map[string]string
	PrivateKey  string
	Certificate string
	KnownHosts  string
}

// maxInventory bounds the Servers one inventory holds.
const maxInventory = 500

// inventoryHost is one host of a run's inventory.
type inventoryHost struct {
	ID, Name string
	Groups   []string
	SSHHost
}

// inventoryRun is a run's inventory: the hosts in Ansible's JSON inventory
// format, its digest (which seals it into the check and its apply) and the
// Servers left out.
type inventoryRun struct {
	JSON    []byte
	Digest  string
	Hosts   int
	Skipped []string
	Access  SSHAccess
}

var groupUnsafe = regexp.MustCompile(`[^A-Za-z0-9_]+`)
var hostUnsafe = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// groupName makes an Ansible group name: letters, digits and _.
func groupName(prefix, s string) string {
	s = strings.Trim(groupUnsafe.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if s == "" {
		return ""
	}
	return prefix + "_" + clip(s, 60)
}

// checkHosts checks an environment's hosts: an Ansible project names Servers
// or tags and a login, others none. The person saving it must be allowed to
// run things on each Server named.
func (m *Module) checkHosts(ctx context.Context, p Project, in EnvironmentInput) error {
	if p.Tool != "ansible" {
		if len(in.ServerTags) > 0 || len(in.Servers) > 0 || in.SSHLogin != "" || in.CheckLogin != "" || in.AutoHostChecks || in.ShowDiff {
			return errors.New("Only an Ansible project's environment names Servers and a login")
		}
		return nil
	}
	if len(in.ServerTags) == 0 && len(in.Servers) == 0 {
		return errors.New("Choose the Servers the playbook runs on, or Server tags")
	}
	if in.SSHLogin == "" {
		return errors.New("Give the SSH login the playbook connects as, such as deploy")
	}
	u := caller(ctx)
	for _, id := range in.Servers {
		var name string
		if m.DB.QueryRow(ctx, `SELECT name FROM environments x WHERE x.id::text=$1`+m.ownedBy(ctx, "environments", "x", 2), id, tenantArg(ctx)).Scan(&name) != nil {
			return errors.New("Choose Servers from the list")
		}
		if u.Role != "admin" && (m.CanExecute == nil || !m.CanExecute(ctx, u.ID, "server", id)) {
			return fmt.Errorf("You may not run things on the Server %s", name)
		}
	}
	// Tags reach Servers too: the person saving them must be allowed to run
	// things on each Server they reach today.
	if u.Role != "admin" && len(in.ServerTags) > 0 {
		rows, err := m.DB.Query(ctx, `SELECT x.id::text,x.name FROM environments x WHERE x.tags && $1::text[]`+m.ownedBy(ctx, "environments", "x", 2)+
			` ORDER BY lower(x.name) LIMIT `+itoa(maxInventory+1), in.ServerTags, tenantArg(ctx))
		if err != nil {
			return err
		}
		type server struct{ id, name string }
		var tagged []server
		for rows.Next() {
			var s server
			if rows.Scan(&s.id, &s.name) == nil {
				tagged = append(tagged, s)
			}
		}
		rows.Close()
		if len(tagged) > maxInventory {
			return fmt.Errorf("The tags reach more than %d Servers; narrow them", maxInventory)
		}
		for _, s := range tagged {
			if m.CanExecute == nil || !m.CanExecute(ctx, u.ID, "server", s.id) {
				return fmt.Errorf("The tags reach the Server %s, where you may not run things", s.name)
			}
		}
	}
	return nil
}

// certMargin is how much longer than a run's time limit its SSH
// certificate lasts: the container starts after the certificate is signed.
const certMargin = 5 * time.Minute

// certLifetime is how long a run's SSH certificate lasts: its time limit
// and a margin, refused when that is longer than a certificate may last.
func (m *Module) certLifetime(e Environment) (time.Duration, error) {
	most := m.SSHCertMax
	if most <= 0 {
		most = time.Hour
	}
	need := time.Duration(e.TimeoutMinutes)*time.Minute + certMargin
	if need > most {
		return 0, fmt.Errorf("The environment's time limit (%d minutes) is longer than an SSH certificate for a run may last: lower it to %d minutes or less",
			e.TimeoutMinutes, int((most-certMargin)/time.Minute))
	}
	return need, nil
}

// hostAccess decides how an Ansible run reaches its hosts, and as which
// login: a playbook run (an apply) and an approved Check On Hosts with the
// environment's login; a check with the Check Login when there is one and
// a person started it, or an administrator allowed automatic checks on
// hosts; otherwise none (syntax and the inventory only).
func hostAccess(l loaded, apply bool) (string, string) {
	e := l.Environment
	switch {
	case l.Run.Untrusted:
		return "none", ""
	case apply:
		return "login", e.SSHLogin
	case l.Run.HostAccess == "login" && len(l.Run.Approvers) > 0:
		return "login", e.SSHLogin
	case l.Run.HostAccess == "check_login" && e.CheckLogin != "" && (l.Run.Trigger == "manual" || e.AutoHostChecks):
		return "check_login", e.CheckLogin
	}
	return "none", ""
}

// inventory builds a run's inventory as actor: the Servers the environment
// names or tags, those actor may run things on and log in to as login,
// grouped by tag, kind and the Stacks they run. With sign, it carries a
// short-lived SSH certificate for those Servers; without, it only lists them.
func (m *Module) inventory(ctx context.Context, l loaded, actor platform.User, keyID, login string, sign bool) (inventoryRun, error) {
	var inv inventoryRun
	e := l.Environment
	if login == "" {
		login = e.SSHLogin
	}
	if login == "" || (len(e.Servers) == 0 && len(e.ServerTags) == 0) {
		return inv, errors.New("The environment names no Servers or no SSH login")
	}
	if m.RunnerSSH == nil {
		return inv, errors.New("SSH certificates are unavailable: set up step-ca for SSH (Core Add-ons)")
	}
	var lifetime time.Duration
	if sign {
		var err error
		if lifetime, err = m.certLifetime(e); err != nil {
			return inv, err
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT x.id::text,x.name,x.tags,x.kind FROM environments x WHERE (x.id::text=ANY($1) OR x.tags && $2::text[])`+
		m.ownedBy(ctx, "environments", "x", 3)+` ORDER BY lower(x.name) LIMIT `+itoa(maxInventory+1), e.Servers, e.ServerTags, tenantArg(ctx))
	if err != nil {
		return inv, err
	}
	var hosts []inventoryHost
	tags := map[string][]string{}
	for rows.Next() {
		var h inventoryHost
		var t []string
		var kind string
		if err = rows.Scan(&h.ID, &h.Name, &t, &kind); err != nil {
			rows.Close()
			return inv, err
		}
		tags[h.ID] = t
		h.Groups = []string{groupName("kind", kind)}
		for _, tag := range t {
			if g := groupName("tag", tag); g != "" {
				h.Groups = append(h.Groups, g)
			}
		}
		hosts = append(hosts, h)
	}
	rows.Close()
	if len(hosts) > maxInventory {
		return inv, fmt.Errorf("The environment chooses more than %d Servers; narrow its tags", maxInventory)
	}
	ids := make([]string, 0, len(hosts))
	allowed := hosts[:0]
	for _, h := range hosts {
		if actor.Role != "admin" && (m.CanExecute == nil || !m.CanExecute(ctx, actor.ID, "server", h.ID)) {
			inv.Skipped = append(inv.Skipped, h.Name+": "+actor.Username+" may not run things on it")
			continue
		}
		allowed = append(allowed, h)
		ids = append(ids, h.ID)
	}
	hosts = allowed
	if len(ids) > 0 {
		// The Stacks a Server runs are its services.
		srows, err := m.DB.Query(ctx, `SELECT environment_id::text,name FROM stacks WHERE environment_id::text=ANY($1) ORDER BY name LIMIT 5000`, ids)
		if err == nil {
			stacks := map[string][]string{}
			for srows.Next() {
				var id, name string
				if srows.Scan(&id, &name) == nil {
					stacks[id] = append(stacks[id], name)
				}
			}
			srows.Close()
			for i := range hosts {
				for _, s := range stacks[hosts[i].ID] {
					if g := groupName("stack", s); g != "" && !contains(hosts[i].Groups, g) {
						hosts[i].Groups = append(hosts[i].Groups, g)
					}
				}
			}
		}
	}
	if len(ids) > 0 {
		if inv.Access, err = m.RunnerSSH(ctx, actor, ids, login, keyID, lifetime); err != nil {
			return inv, fmt.Errorf("SSH certificates: %w", err)
		}
	}
	reachable := hosts[:0]
	for _, h := range hosts {
		addr, ok := inv.Access.Hosts[h.ID]
		if !ok {
			why := inv.Access.Skipped[h.ID]
			if why == "" {
				why = "no SSH certificate setup"
			}
			inv.Skipped = append(inv.Skipped, h.Name+": "+why)
			continue
		}
		if !validAddress(addr.Address) {
			inv.Skipped = append(inv.Skipped, h.Name+": its address is not a valid host name or IP address")
			continue
		}
		h.SSHHost = addr
		reachable = append(reachable, h)
	}
	if len(reachable) == 0 {
		msg := "No Server of this environment can be reached over SSH as " + login
		if len(inv.Skipped) > 0 {
			msg += " (" + strings.Join(inv.Skipped[:min(5, len(inv.Skipped))], "; ") + ")"
		}
		return inv, errors.New(msg)
	}
	if !sign {
		inv.Access.PrivateKey, inv.Access.Certificate = "", ""
	}
	if sign && inv.Access.PrivateKey == "" {
		return inv, errors.New("SSH certificates: no certificate was signed")
	}
	// The digest seals the hosts and their addresses, whatever the login:
	// a check as the Check Login seals the hosts its playbook run reaches.
	sum := sha256.Sum256(inventoryJSON(reachable, ""))
	inv.Digest = hex.EncodeToString(sum[:])
	inv.JSON, inv.Hosts = inventoryJSON(reachable, login), len(reachable)
	return inv, nil
}

var addressPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,251}[A-Za-z0-9])?$`)

// validAddress checks an address a run connects to: letters, digits, dots,
// hyphens and colons (IPv6), never starting with "-".
func validAddress(s string) bool { return addressPattern.MatchString(s) }

// connectionVars are the connection settings a run forces as extra
// variables, which win over anything the repository sets (inventory
// variables, group_vars, host_vars, play keywords or set_fact): SSH only,
// as the run's login, with its key and certificate, checking host keys
// against the run's own known hosts and nothing else.
func connectionVars(login string) []byte {
	b, _ := json.Marshal(map[string]any{
		"ansible_connection":           "ssh",
		"ansible_user":                 login,
		"ansible_ssh_executable":       "ssh",
		"ansible_ssh_private_key_file": "/work/.wmi-in/ssh/id",
		"ansible_ssh_args":             "-o ControlMaster=auto -o ControlPersist=60s",
		"ansible_ssh_common_args": "-o CertificateFile=/work/.wmi-in/ssh/id-cert.pub -o UserKnownHostsFile=/work/.wmi-in/ssh/known_hosts " +
			"-o GlobalKnownHostsFile=/dev/null -o StrictHostKeyChecking=yes -o IdentitiesOnly=yes -o ProxyCommand=none -o ProxyJump=none",
		"ansible_ssh_extra_args":        "",
		"ansible_host_key_checking":     true,
		"ansible_ssh_host_key_checking": true,
	})
	return b
}

// inventoryJSON writes hosts in Ansible's YAML inventory format (as JSON),
// in a stable order so the same hosts give the same digest. Host names are
// the Servers' names made safe; a clash gets a suffix.
func inventoryJSON(hosts []inventoryHost, login string) []byte {
	sort.Slice(hosts, func(i, j int) bool {
		return hosts[i].Name < hosts[j].Name || (hosts[i].Name == hosts[j].Name && hosts[i].ID < hosts[j].ID)
	})
	type hostVars struct {
		Host     string `json:"ansible_host"`
		Port     int    `json:"ansible_port"`
		ServerID string `json:"wmi_server_id"`
	}
	all := map[string]hostVars{}
	children := map[string]map[string]map[string]any{}
	used := map[string]bool{}
	for _, h := range hosts {
		name := strings.Trim(hostUnsafe.ReplaceAllString(h.Name, "_"), "._-")
		if name == "" {
			name = "server"
		}
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s_%d", strings.TrimRight(name, "_0123456789"), i)
		}
		used[name] = true
		all[name] = hostVars{Host: h.Address, Port: h.Port, ServerID: h.ID}
		for _, g := range h.Groups {
			if g == "" {
				continue
			}
			if children[g] == nil {
				children[g] = map[string]map[string]any{"hosts": {}}
			}
			children[g]["hosts"][name] = map[string]any{}
		}
	}
	doc := map[string]any{"all": map[string]any{
		"hosts":    all,
		"children": children,
		"vars": map[string]any{
			"ansible_user": login,
		},
	}}
	b, _ := json.Marshal(doc) // map keys are sorted
	return b
}

// emptyInventory is an untrusted run's: no hosts, so only the syntax is
// checked.
const emptyInventory = `{"all":{"hosts":{}}}`

// callbacks are a run's Ansible callback names: new for each run, so a
// repository's own callback_plugins folder cannot stand in for them.
type callbacks struct{ Results, Output string }

func newCallbacks() callbacks {
	id := strings.ReplaceAll(platform.ID(), "-", "")
	return callbacks{Results: "wmi_r" + id, Output: "wmi_o" + id}
}

// ansibleConfig is Core's Ansible configuration: the repository's own
// ansible.cfg is never read. Output goes through Core's minimal callback
// (a line per result, no diffs and no result data), or Ansible's default
// one when the environment shows diffs.
func ansibleConfig(cb callbacks, diff bool) string {
	out := cb.Output
	if diff {
		out = "default"
	}
	return "[defaults]\nhost_key_checking = True\nretry_files_enabled = False\ninterpreter_python = auto_silent\nnocolor = True\n" +
		"stdout_callback = " + out + "\ncallbacks_enabled = " + cb.Results + "\n[ssh_connection]\npipelining = True\n"
}

// outputCallback is Core's minimal output callback: one line per task
// result with its status, host and task, and a failure's short message.
func outputCallback(name string) string {
	return `# WeManageIt output callback, written by Core.
from ansible.plugins.callback import CallbackBase


class CallbackModule(CallbackBase):
    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = 'stdout'
    CALLBACK_NAME = '` + name + `'

    def _line(self, status, result, message=False):
        data = result._result if isinstance(result._result, dict) else {}
        text = '%s: %s | %s' % (status, result._host.get_name(), result._task.get_name())
        if message and not (data.get('_ansible_no_log') or result._task.no_log):
            msg = data.get('msg', '')
            if isinstance(msg, str) and msg:
                text += ' | ' + msg.replace('\n', ' ')[:300]
        self._display.display(text)

    def v2_playbook_on_play_start(self, play):
        self._display.display('PLAY %s' % play.get_name())

    def v2_runner_on_ok(self, result):
        self._line('changed' if result._result.get('changed') else 'ok', result)

    def v2_runner_on_failed(self, result, ignore_errors=False):
        self._line('ignored' if ignore_errors else 'failed', result, True)

    def v2_runner_on_skipped(self, result):
        self._line('skipped', result)

    def v2_runner_on_unreachable(self, result):
        self._line('unreachable', result, True)

    def v2_playbook_on_stats(self, stats):
        for h in sorted(stats.processed.keys()):
            s = stats.summarize(h)
            self._display.display('%s: ok=%d changed=%d unreachable=%d failed=%d skipped=%d' % (
                h, s['ok'], s['changed'], s['unreachable'], s['failures'], s['skipped']))
`
}

// resultsCallback is Core's Ansible callback: one JSON line per task result
// with the host, task, status and a short message, never a result's data.
// Results of tasks marked no_log keep no message. The results are the
// playbook's own report: a playbook can write to the same file, so they
// are advisory.
func resultsCallback(name string) string {
	return `# WeManageIt results callback, written by Core.
import json
import os

from ansible.plugins.callback import CallbackBase


class CallbackModule(CallbackBase):
    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = 'aggregate'
    CALLBACK_NAME = '` + name + `'
    CALLBACK_NEEDS_ENABLED = True

    def __init__(self):
        super(CallbackModule, self).__init__()
        self._out = open(os.environ['WMI_RESULTS'], 'a')
        self._count = 0

    def _write(self, status, result):
        if self._count >= 20000:
            return
        self._count += 1
        data = result._result if isinstance(result._result, dict) else {}
        msg = data.get('msg', '')
        if not isinstance(msg, str):
            msg = json.dumps(msg, default=str)
        if data.get('_ansible_no_log') or result._task.no_log:
            msg = ''
        line = {'host': result._host.get_name(), 'task': result._task.get_name(), 'status': status,
                'changed': bool(data.get('changed')), 'msg': msg[:500]}
        self._out.write(json.dumps(line) + '\n')
        self._out.flush()

    def v2_runner_on_ok(self, result):
        self._write('ok', result)

    def v2_runner_on_failed(self, result, ignore_errors=False):
        self._write('ignored' if ignore_errors else 'failed', result)

    def v2_runner_on_skipped(self, result):
        self._write('skipped', result)

    def v2_runner_on_unreachable(self, result):
        self._write('unreachable', result)
`
}

// ansibleEnv is Core's Ansible settings for a run; they win over any
// variable (and names starting ANSIBLE_ are refused for variables).
func ansibleEnv(env map[string]string, l loaded, cb callbacks) {
	env["WMI_DIFF"] = ""
	if l.Environment.ShowDiff {
		env["WMI_DIFF"] = "1"
	}
	env["ANSIBLE_STDOUT_CALLBACK"] = cb.Output
	if l.Environment.ShowDiff {
		env["ANSIBLE_STDOUT_CALLBACK"] = "default"
	}
	env["WMI_PLAYBOOK"] = l.Project.Playbook
	env["WMI_LIMIT"] = l.Run.Limit
	env["WMI_TAGS"] = l.Run.Tags
	env["WMI_RESULTS"] = "/work/.wmi-out/plan.json"
	env["ANSIBLE_CONFIG"] = "/wmi/ansible.cfg"
	env["ANSIBLE_CALLBACK_PLUGINS"] = "/wmi/callbacks"
	env["ANSIBLE_CALLBACKS_ENABLED"] = cb.Results
	env["ANSIBLE_LOCAL_TEMP"] = "/tmp/.ansible-local"
	env["ANSIBLE_REMOTE_TEMP"] = "~/.ansible/tmp"
	env["ANSIBLE_NOCOLOR"] = "1"
	env["ANSIBLE_RETRY_FILES_ENABLED"] = "False"
	env["ANSIBLE_HOST_KEY_CHECKING"] = "True"
}

// ansibleFiles splits a run's Ansible extra variables and vault passwords
// out of its values (kept apart as ansible:<name> and vault:<id>) into
// Core's files: one extra-variables file and one file per vault ID.
func ansibleFiles(env map[string]string) ([]extraFile, error) {
	extra := map[string]string{}
	var files []extraFile
	for k, v := range env {
		switch {
		case strings.HasPrefix(k, "ansible:"):
			extra[strings.TrimPrefix(k, "ansible:")] = v
			delete(env, k)
		case strings.HasPrefix(k, "vault:"):
			files = append(files, extraFile{Name: "work/.wmi-in/vault/" + strings.TrimPrefix(k, "vault:"), Mode: 0o400, Body: []byte(v)})
			delete(env, k)
		}
	}
	if len(extra) > 0 {
		b, err := json.Marshal(extra)
		if err != nil {
			return nil, err
		}
		files = append(files, extraFile{Name: "work/.wmi-in/extra.json", Mode: 0o400, Body: b})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	return files, nil
}

// HostResult counts one host's task results.
type HostResult struct {
	Host        string `json:"host"`
	Ok          int    `json:"ok"`
	Changed     int    `json:"changed"`
	Failed      int    `json:"failed"`
	Skipped     int    `json:"skipped"`
	Unreachable int    `json:"unreachable"`
	Ignored     int    `json:"ignored"`
}

// TaskGroup is the results of one task with one status and message,
// across hosts: failures grouped by what failed, and changes by task.
type TaskGroup struct {
	Task    string   `json:"task"`
	Status  string   `json:"status"`
	Message string   `json:"message"`
	Hosts   []string `json:"hosts"`
	More    int      `json:"more"`
}

// Bounds of what is kept of a run's results.
const (
	maxResultLines = 20000
	maxResultHosts = 1000
	maxTaskGroups  = 200
	maxGroupHosts  = 50
)

// parseAnsibleResults reads the callback's lines: counts per host, and
// failed, unreachable and changed results grouped by task and message.
// Messages are masked and clipped; hosts and tasks past the bounds are
// left out (Truncated says so).
func parseAnsibleResults(r io.Reader, secrets []string) (Diff, error) {
	d := Diff{Changes: []ResourceChange{}, Outputs: []OutputChange{}, Hosts: []HostResult{}, Tasks: []TaskGroup{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	hosts := map[string]*HostResult{}
	groups := map[string]*TaskGroup{}
	var order []string
	for lines := 0; sc.Scan(); lines++ {
		if lines >= maxResultLines {
			d.Truncated = true
			break
		}
		var line struct {
			Host, Task, Status, Msg string
			Changed                 bool
		}
		if json.Unmarshal(sc.Bytes(), &line) != nil || line.Host == "" {
			continue
		}
		host := clip(maskText(line.Host, secrets), 200)
		h, ok := hosts[host]
		if !ok {
			if len(hosts) >= maxResultHosts {
				d.Truncated = true
				continue
			}
			h = &HostResult{Host: host}
			hosts[host] = h
		}
		status := line.Status
		switch status {
		case "ok":
			if line.Changed {
				h.Changed++
				status = "changed"
			} else {
				h.Ok++
			}
		case "failed":
			h.Failed++
		case "unreachable":
			h.Unreachable++
		case "skipped":
			h.Skipped++
		case "ignored":
			h.Ignored++
		default:
			continue
		}
		if status != "changed" && status != "failed" && status != "unreachable" {
			continue
		}
		task := clip(maskText(line.Task, secrets), 200)
		msg := ""
		if status != "changed" {
			msg = clip(maskText(line.Msg, secrets), 500)
		}
		key := status + "\x00" + task + "\x00" + msg
		g, ok := groups[key]
		if !ok {
			if len(groups) >= maxTaskGroups {
				d.Truncated = true
				continue
			}
			g = &TaskGroup{Task: task, Status: status, Message: msg, Hosts: []string{}}
			groups[key] = g
			order = append(order, key)
		}
		if len(g.Hosts) < maxGroupHosts {
			if !contains(g.Hosts, host) {
				g.Hosts = append(g.Hosts, host)
			}
		} else {
			g.More++
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, bufio.ErrTooLong) {
		return d, fmt.Errorf("Could not read the playbook's results: %w", err)
	}
	for _, h := range hosts {
		d.Hosts = append(d.Hosts, *h)
		d.Summary.Change += h.Changed
	}
	sort.Slice(d.Hosts, func(i, j int) bool { return d.Hosts[i].Host < d.Hosts[j].Host })
	// Failures first, then what changed, each in the order they happened.
	for _, want := range []string{"failed", "unreachable", "changed"} {
		for _, k := range order {
			if g := groups[k]; g.Status == want {
				d.Tasks = append(d.Tasks, *g)
			}
		}
	}
	return d, nil
}

// failedHosts counts hosts with a failed or unreachable result.
func (d Diff) failedHosts() (failed, unreachable int) {
	for _, h := range d.Hosts {
		if h.Failed > 0 {
			failed++
		}
		if h.Unreachable > 0 {
			unreachable++
		}
	}
	return failed, unreachable
}

// runBundle is what a check seals for its apply: the inventory, limit,
// tags and playbook it ran with. The apply builds its inventory again and
// runs only when it is the same.
type runBundle struct {
	Inventory json.RawMessage `json:"inventory"`
	Digest    string          `json:"digest"`
	Playbook  string          `json:"playbook"`
	Limit     string          `json:"limit"`
	Tags      string          `json:"tags"`
}

// recordCheck keeps a check's masked results with the run, and, when no
// host failed, its sealed bundle for its apply.
func (m *Module) recordCheck(ctx context.Context, l loaded, s Settings, d Diff, bundle []byte, out io.Writer) error {
	failed, unreachable := d.failedHosts()
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	id := l.Run.ID
	state, msg := "no_changes", ""
	// A check that connected to no host found nothing either way: it may
	// still be run, through its Approval, which says so.
	if d.Summary.Change > 0 || (l.Run.HostAccess == "none" && !l.Run.Untrusted) {
		state = "planned"
	}
	if failed+unreachable > 0 {
		state = "failed"
		msg = fmt.Sprintf("The check failed on %d hosts and could not reach %d: see the results", failed, unreachable)
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE iac_runs SET state=$2,changes=$3,diff=$4,error=$5,finished_at=now() WHERE id=$1`,
		id, state, d.Summary.Change, m.Vault.SealFor("iac.diff", id, string(b)), msg); err != nil {
		return err
	}
	if state == "planned" && !l.Run.Untrusted {
		if _, err = tx.Exec(ctx, `INSERT INTO iac_plan_files(run_id,plan,bytes,expires_at,tenant_id) SELECT $1,$2,$3,now()+make_interval(hours=>$4),tenant_id FROM iac_runs WHERE id=$1
 ON CONFLICT (run_id) DO NOTHING`, id, m.Vault.SealFor("iac.plan", id, b64(bundle)), len(bundle), s.PlanFileHours); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(out, "Check: %d changes on %d hosts; %d failed, %d unreachable.\n", d.Summary.Change, len(d.Hosts), failed, unreachable)
	return nil
}

// finishPlaybook records the results of a playbook run (an apply).
func (m *Module) finishPlaybook(ctx context.Context, l loaded, res containerResult, secrets []string, out io.Writer) (Diff, bool) {
	raw, ok := res.Files["/work/.wmi-out/plan.json"]
	if !ok {
		return Diff{}, false
	}
	d, err := parseAnsibleResults(strings.NewReader(string(raw)), secrets)
	if err != nil {
		return d, false
	}
	b, _ := json.Marshal(d)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE iac_runs SET diff=$2 WHERE id=$1`, l.Run.ID, m.Vault.SealFor("iac.diff", l.Run.ID, string(b)))
	failed, unreachable := d.failedHosts()
	fmt.Fprintf(out, "Playbook: %d changes on %d hosts; %d failed, %d unreachable.\n", d.Summary.Change, len(d.Hosts), failed, unreachable)
	return d, true
}

// nonEmpty is b, or fallback when b is empty.
func nonEmpty(b []byte, fallback string) []byte {
	if len(b) == 0 {
		return []byte(fallback)
	}
	return b
}

// b64 encodes a sealed file's bytes.
func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// scheduleNow is the clock schedules use.
func (m *Module) scheduleNow() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}
