package proxmox

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Layer 2: the template builder and the create wizard. Both run as
// executions that follow each Proxmox task with its log.
const createSchema = `
CREATE TABLE IF NOT EXISTS proxmox_provisions (
 id uuid PRIMARY KEY,
 integration_id uuid NOT NULL,
 kind text NOT NULL,
 request jsonb NOT NULL DEFAULT '{}',
 node text NOT NULL DEFAULT '',
 vmid integer NOT NULL DEFAULT 0,
 name text NOT NULL DEFAULT '',
 address_id uuid,
 token_id uuid,
 status text NOT NULL DEFAULT 'queued',
 evidence text NOT NULL DEFAULT '',
 job_id uuid,
 requested_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL DEFAULT now(),
 finished_at timestamptz
);
CREATE INDEX IF NOT EXISTS proxmox_provisions_cluster ON proxmox_provisions(integration_id, created_at DESC);
ALTER TABLE proxmox_provisions ADD COLUMN IF NOT EXISTS snapshot jsonb,ADD COLUMN IF NOT EXISTS profile_version integer NOT NULL DEFAULT 0,
 ADD COLUMN IF NOT EXISTS snippet text NOT NULL DEFAULT '',ADD COLUMN IF NOT EXISTS snippet_server text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS proxmox_templates (
 id uuid PRIMARY KEY,
 integration_id uuid NOT NULL,
 node text NOT NULL,
 vmid integer NOT NULL,
 name text NOT NULL,
 image_url text NOT NULL,
 checksum text NOT NULL DEFAULT '',
 storage text NOT NULL DEFAULT '',
 status text NOT NULL DEFAULT 'queued',
 job_id uuid,
 built_by text NOT NULL DEFAULT '',
 built_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(integration_id, vmid)
);
`

func (m *Module) registerCreate(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/proxmox/{id}/provision", m.provision)
	mux.HandleFunc("POST /api/proxmox/{id}/provision/plan", m.planProvision)
	mux.HandleFunc("GET /api/proxmox/{id}/provisions", m.listProvisions)
	mux.HandleFunc("GET /api/proxmox/{id}/templates", m.listTemplates)
	mux.HandleFunc("POST /api/proxmox/{id}/templates", m.buildTemplate)
	if m.Jobs != nil {
		m.Jobs.Handle("proxmox.provision", m.runProvision)
		m.Jobs.Handle("proxmox.template", m.runTemplate)
	}
}

// CreateInput is the create wizard's request. Kind is qemu (cloned from
// Template, a VM template's ID) or lxc (from OSTemplate, a volume such as
// local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst). IP is static
// (Address with Network or CIDR), dhcp, or pool (the next free address of
// Network). DryRun answers the plan without creating anything.
type CreateInput struct {
	Kind       string     `json:"kind"`
	Profile    string     `json:"profile"`
	Template   int        `json:"template"`
	OSTemplate string     `json:"osTemplate"`
	Node       string     `json:"node"`
	Storage    string     `json:"storage"`
	Bridge     string     `json:"bridge"`
	VLAN       int        `json:"vlan"`
	Cores      int        `json:"cores"`
	MemoryMiB  int        `json:"memoryMiB"`
	DiskGiB    int        `json:"diskGiB"`
	Tags       []string   `json:"tags"`
	Name       string     `json:"name"`
	IPMode     string     `json:"ipMode"`
	Network    string     `json:"network"`
	Address    string     `json:"address"`
	CIDR       string     `json:"cidr"`
	Gateway    string     `json:"gateway"`
	SSHKeys    []string   `json:"sshKeys"`
	CloudInit  string     `json:"cloudInit"`
	Overrides  []Variable `json:"overrides"`
	Start      bool       `json:"start"`
	// ConsoleLogin gives the guest a random password for its console, kept
	// as its break-glass password (consolelogin.go).
	ConsoleLogin bool `json:"consoleLogin,omitempty"`
	// InstallAgent installs the WeManageIt agent in a guest from a Windows
	// template (windowsguest.go); a Linux gets it from its profile.
	InstallAgent bool `json:"installAgent,omitempty"`
	DryRun       bool `json:"dryRun"`
	// Confirm repeats the guest's name, as the plan gives it.
	Confirm string `json:"confirm"`
	// Expose publishes an app of the new guest through a proxy plugin once
	// it exists (expose.go). Without it the guest is internal only.
	Expose *ExposeInput `json:"expose,omitempty"`
	// BackupJob is a Proxmox backup job (Backups tab) the new guest is
	// added to once it exists; empty adds it to none.
	BackupJob string `json:"backupJob,omitempty"`
}

// CreatePlan is what the wizard will do, shown before anything is made.
type CreatePlan struct {
	Name     string       `json:"name"`
	Kind     string       `json:"kind"`
	Node     string       `json:"node"`
	Address  string       `json:"address"`
	Gateway  string       `json:"gateway"`
	Actions  []string     `json:"actions"`
	Script   string       `json:"script"`
	Steps    []DryRunStep `json:"steps"`
	Missing  []string     `json:"missing"`
	Warnings []string     `json:"warnings"`
	// NameTaken: another guest already has the name.
	NameTaken bool `json:"nameTaken,omitempty"`
	// Summary is the request as it will run, one setting a line, and
	// Fingerprint a digest of it and Actions: what a Flow's Approval shows
	// and binds (sealPlan).
	Summary     []string `json:"summary"`
	Fingerprint string   `json:"fingerprint"`
}

// sealPlan writes the normalised request into the plan's Summary and
// fingerprints it with the actions, once both are final: an Approval of a
// Flow's creation covers exactly that, and the creation re-plans and
// compares (provision).
func sealPlan(in CreateInput, p *CreatePlan) {
	yes := map[bool]string{true: "yes", false: "no"}
	none := func(s string) string {
		if strings.TrimSpace(s) == "" {
			return "none"
		}
		return s
	}
	source := fmt.Sprintf("Template: %d", in.Template)
	if in.Kind == "lxc" {
		source = "Container template: " + none(in.OSTemplate)
	}
	vlan := "none"
	if in.VLAN > 0 {
		vlan = strconv.Itoa(in.VLAN)
	}
	disk := "the template's"
	if in.DiskGiB > 0 {
		disk = fmt.Sprintf("%d GiB", in.DiskGiB)
	}
	cloudInit := "none"
	if strings.TrimSpace(in.CloudInit) != "" {
		sum := sha256.Sum256([]byte(in.CloudInit))
		cloudInit = "sha256 " + hex.EncodeToString(sum[:8])
	}
	tags := slices.Clone(in.Tags)
	slices.Sort(tags)
	p.Summary = []string{
		"Name: " + p.Name, "Kind: " + in.Kind, source, "Profile: " + none(in.Profile), "Node: " + in.Node, "Storage: " + in.Storage,
		"Bridge: " + in.Bridge + ", VLAN " + vlan, fmt.Sprintf("Size: %d cores, %d MiB memory, disk %s", in.Cores, in.MemoryMiB, disk),
		"Tags: " + none(strings.Join(tags, ", ")), "Start: " + yes[in.Start || in.Profile != ""], "Address: " + none(p.Address) + " (" + in.IPMode + ")",
		"Gateway: " + none(p.Gateway), fmt.Sprintf("SSH keys: %d, overrides: %d, extra cloud-init: %s", len(in.SSHKeys), len(in.Overrides), cloudInit),
		"Backup job: " + none(in.BackupJob), "Console login: " + yes[in.ConsoleLogin],
	}
	if in.InstallAgent {
		p.Summary = append(p.Summary, "WeManageIt agent: yes")
	}
	h := sha256.New()
	for _, l := range append(slices.Clone(p.Summary), p.Actions...) {
		h.Write([]byte(l))
		h.Write([]byte{0})
	}
	p.Fingerprint = hex.EncodeToString(h.Sum(nil))
}

var (
	tagPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9_.+-]{0,39}$`)
	sshKeyPattern  = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) [A-Za-z0-9+/=]+( [^\r\n]{0,200})?$`)
	osTemplatePath = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.-]*:vztmpl/[a-zA-Z0-9_.+-]+$`)
)

// plan checks a request and works out the guest's name, address and the
// actions that will run.
func (m *Module) plan(ctx context.Context, cluster string, in *CreateInput) (CreatePlan, GuestNetwork, error) {
	bad := func(msg string) (CreatePlan, GuestNetwork, error) {
		return CreatePlan{}, GuestNetwork{}, &provisionError{400, msg}
	}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return CreatePlan{}, GuestNetwork{}, &provisionError{404, "The cluster has not been read yet"}
	}
	node := -1
	for i, n := range inv.Nodes {
		if n.Name == in.Node {
			node = i
		}
	}
	switch {
	case in.Kind != "qemu" && in.Kind != "lxc":
		return bad("Create a virtual machine (qemu) or a container (lxc)")
	case node < 0:
		return bad("Choose a node of the cluster")
	case inv.Nodes[node].Status != "online":
		return bad(in.Node + " is not online")
	case !storageName.MatchString(in.Storage):
		return bad("Choose the storage for the guest's disk")
	case in.Bridge != "" && !nodeName.MatchString(in.Bridge):
		return bad("Name the bridge as Proxmox does, such as vmbr0")
	case in.VLAN < 0 || in.VLAN > 4094:
		return bad("A VLAN tag is 1 to 4094, or 0 for none")
	case in.Cores < 1 || in.Cores > 128:
		return bad("Give 1 to 128 cores")
	case in.MemoryMiB < 128 || in.MemoryMiB > 1<<21:
		return bad("Give at least 128 MiB of memory")
	case in.DiskGiB < 0 || in.DiskGiB > 1<<16:
		return bad("Give the disk size in GiB")
	case len(in.Tags) > 20 || len(in.SSHKeys) > 20 || len(in.CloudInit) > 32<<10:
		return bad("Keep to 20 tags and 20 SSH keys, and cloud-init under 32 KiB")
	case in.Kind == "lxc" && !osTemplatePath.MatchString(in.OSTemplate):
		return bad("Choose the container template, such as local:vztmpl/debian-12-standard_12.7-1_amd64.tar.zst")
	}
	for _, t := range in.Tags {
		if !tagPattern.MatchString(t) {
			return bad("Tags are lower-case letters, digits and . _ + -")
		}
	}
	for _, k := range in.SSHKeys {
		if !sshKeyPattern.MatchString(strings.TrimSpace(k)) {
			return bad("Each SSH key is one public key line, such as ssh-ed25519 AAAA… user@example.org")
		}
	}
	if in.Bridge == "" {
		in.Bridge = "vmbr0"
	}
	windows := false
	p := CreatePlan{Kind: in.Kind, Node: in.Node, Actions: []string{}, Warnings: []string{}, Steps: []DryRunStep{}, Missing: []string{}}
	if in.Kind == "qemu" {
		tmpl := -1
		for i, g := range inv.Guests {
			if g.VMID == in.Template && g.Type == "qemu" {
				tmpl = i
			}
		}
		if tmpl < 0 || !inv.Guests[tmpl].Template {
			return bad("Choose a virtual machine template")
		}
		windows = m.windowsTemplate(ctx, cluster, inv.Guests[tmpl].Node, in.Template)
		p.Actions = append(p.Actions, fmt.Sprintf("Clone template %s (%d) on %s to a full copy on %s", inv.Guests[tmpl].Name, in.Template, inv.Guests[tmpl].Node, in.Storage))
	} else {
		p.Actions = append(p.Actions, "Create a container from "+in.OSTemplate+" on "+in.Node)
	}
	var net GuestNetwork
	switch in.IPMode {
	case "", "dhcp":
		in.IPMode = "dhcp"
		p.Address = "dhcp"
	case "pool", "static":
		if in.Network != "" {
			if net, err = m.network(ctx, in.Network); err != nil {
				return bad("There is no network " + in.Network + " in the address registry")
			}
			if in.Bridge == "vmbr0" && net.Bridge != "" {
				in.Bridge = net.Bridge
			}
			if in.VLAN == 0 {
				in.VLAN = net.VLAN
			}
			in.CIDR, in.Gateway = net.CIDR, firstNonEmpty(in.Gateway, net.Gateway)
		}
		if in.IPMode == "pool" {
			if net.ID == "" {
				return bad("Choose the network whose pool gives the address")
			}
			next, err := m.nextFree(ctx, net)
			if err != nil {
				return bad(err.Error())
			}
			in.Address = next
		}
		if ip := parseIP(in.Address); ip == nil || prefixLen(in.CIDR) == 0 {
			return bad("Give the guest's address and its network, such as 10.0.0.20 in 10.0.0.0/24")
		}
		if net.ID != "" {
			if list, err := m.addresses(ctx, net.ID); err == nil {
				for _, a := range list {
					if a.Address == in.Address && in.IPMode == "static" {
						return CreatePlan{}, GuestNetwork{}, &provisionError{409, in.Address + " is already recorded for " + firstNonEmpty(a.Guest, "another guest")}
					}
				}
			}
		}
		if in.Gateway != "" {
			_, cidr, err := net0(in.CIDR)
			if gw := parseIP(in.Gateway); err != nil || gw == nil || !cidr.Contains(gw) || gw.Equal(parseIP(in.Address)) {
				return bad("The gateway must be an address inside " + in.CIDR + ", other than the guest's")
			}
		}
		p.Address, p.Gateway = fmt.Sprintf("%s/%d", in.Address, prefixLen(in.CIDR)), in.Gateway
	default:
		return bad("The address is static, dhcp or from a pool")
	}
	name, err := m.guestNameFor(ctx, in.Name, GuestVars{Node: in.Node, Role: in.Kind, Cluster: cluster}, "")
	if err != nil {
		return bad(err.Error())
	}
	if !hostnamePattern.MatchString(name) {
		return bad("Name the guest as a host name: lower-case letters, digits and -")
	}
	for _, g := range inv.Guests {
		if g.Name == name {
			p.Warnings = append(p.Warnings, "Another guest is already named "+name)
			p.NameTaken = true
		}
	}
	p.Name = name
	p.Actions = append(p.Actions, fmt.Sprintf("Set %d cores, %d MiB memory, network %s%s, address %s", in.Cores, in.MemoryMiB, in.Bridge, map[bool]string{true: fmt.Sprintf(" VLAN %d", in.VLAN), false: ""}[in.VLAN > 0], p.Address))
	if in.DiskGiB > 0 {
		p.Actions = append(p.Actions, fmt.Sprintf("Grow the disk to %d GiB", in.DiskGiB))
	}
	if in.InstallAgent && !windows {
		return bad("Only a Windows template takes the agent like this. For Linux, choose a profile with the WeManageIt agent step")
	}
	if windows {
		if msg := m.checkWindows(*in, name, &p); msg != "" {
			return bad(msg)
		}
	}
	if in.Profile != "" {
		vars := GuestVars{Name: name, IP: in.Address, Node: in.Node, Role: in.Kind, Cluster: cluster}
		d, err := m.dryRun(ctx, in.Profile, vars, in.Overrides)
		if err != nil {
			return bad(err.Error())
		}
		p.Script, p.Steps, p.Missing = d.Script, d.Steps, d.Missing
		if len(d.Missing) > 0 {
			p.Warnings = append(p.Warnings, "Steps without values are skipped: "+strings.Join(d.Missing, ", "))
		}
		settings, _ := m.provisionSettings(ctx)
		server := m.nodeServer(settings, cluster, in.Node)
		switch {
		case in.Kind == "qemu" && settings.SnippetStorage != "" && server != "":
			p.Actions = append(p.Actions, "Write the cloud-init user-data through the agent on "+in.Node+"; it runs the bootstrap on first boot")
		case in.Kind == "qemu":
			p.Actions = append(p.Actions, "Run the bootstrap through the QEMU guest agent once the guest is up")
			if settings.SnippetStorage == "" || server == "" {
				p.Warnings = append(p.Warnings, "No snippet storage or agent on "+in.Node+": the template needs the QEMU guest agent")
			}
		case server != "":
			p.Actions = append(p.Actions, "Run the bootstrap with pct exec through the agent on "+in.Node)
		default:
			p.Warnings = append(p.Warnings, "No agent on "+in.Node+": run the bootstrap in the container by hand")
		}
	}
	if in.ConsoleLogin {
		p.Actions = append(p.Actions, "Set a random password for the guest's console and keep it as its break-glass password")
	}
	if in.Start || in.Profile != "" {
		p.Actions = append(p.Actions, "Start the guest")
	}
	if in.BackupJob != "" {
		sel, err := m.backupSelection(ctx, cluster, in.BackupJob)
		if err != nil {
			return bad(err.Error())
		}
		switch {
		case sel.All:
			p.Actions = append(p.Actions, "Backup job "+in.BackupJob+" backs up every guest, so it covers this one")
		case sel.Pool != "":
			p.Warnings = append(p.Warnings, "Backup job "+in.BackupJob+" backs up pool "+sel.Pool+": add the guest to that pool in Proxmox")
		default:
			p.Actions = append(p.Actions, "Add the guest to backup job "+in.BackupJob)
		}
	}
	return p, net, nil
}

// backupSelection is which guests a cluster's backup job backs up.
type backupSelection struct {
	All   bool
	Pool  string
	VMIDs []int
	// Digest is the job file's digest, when Proxmox gives one: a change
	// passes it, so one made in between is refused.
	Digest string
}

// backupSelection reads a backup job's guest selection.
func (m *Module) backupSelection(ctx context.Context, cluster, job string) (backupSelection, error) {
	if !backupJobID.MatchString(job) {
		return backupSelection{}, errors.New("Choose a backup job of the cluster")
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return backupSelection{}, err
	}
	var v map[string]any
	if err := c.Get(ctx, "/cluster/backup/"+url.PathEscape(job), &v); err != nil || v == nil {
		return backupSelection{}, errors.New("Backup job " + job + " was not found on the cluster")
	}
	pool, _ := v["pool"].(string)
	digest, _ := v["digest"].(string)
	if !pveDigest.MatchString(digest) {
		digest = ""
	}
	return backupSelection{All: fmt.Sprint(v["all"]) == "1", Pool: clean(pool, 128), VMIDs: intList(fmt.Sprint(v["vmid"])), Digest: digest}, nil
}

// pveDigest is what a Proxmox configuration digest looks like.
var pveDigest = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

// addToBackupJob adds a new guest to a backup job that lists its guests;
// a job for every guest or a pool is left as it is. The change is audited
// as proxmox.backupjob.save in the name of whoever asked for the guest;
// the provision passed the Change Calendar for it before it queued.
func (m *Module) addToBackupJob(ctx context.Context, c *Client, cluster, job string, vmid int, by string) (string, error) {
	sel, err := m.backupSelection(ctx, cluster, job)
	switch {
	case err != nil:
		return "", err
	case sel.All:
		return "Backup job " + job + " backs up every guest, so it covers this one.", nil
	case sel.Pool != "":
		return "Backup job " + job + " backs up pool " + sel.Pool + ": add the guest to that pool in Proxmox.", nil
	case slices.Contains(sel.VMIDs, vmid):
		return "The guest is already in backup job " + job + ".", nil
	}
	f := url.Values{}
	after := append(slices.Clone(sel.VMIDs), vmid)
	f.Set("vmid", joinInts(after))
	if sel.Digest != "" {
		f.Set("digest", sel.Digest)
	}
	err = c.Put(ctx, "/cluster/backup/"+url.PathEscape(job), f, nil)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, Action: "proxmox.backupjob.save", Resource: cluster + "/" + job,
		Outcome: map[bool]string{true: "success", false: "failure"}[err == nil],
		Details: map[string]any{"before": map[string]any{"vmids": sel.VMIDs}, "after": map[string]any{"vmids": after}, "reason": fmt.Sprintf("guest %d created", vmid)}})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Added the guest (%d) to backup job %s.", vmid, job), nil
}

func parseIP(s string) net.IP { return net.ParseIP(strings.TrimSpace(s)) }

// net0 parses a CIDR.
func net0(s string) (net.IP, *net.IPNet, error) { return net.ParseCIDR(strings.TrimSpace(s)) }

// provisionJob is a create wizard execution.
type provisionJob struct {
	Provision string `json:"provision"`
}

// planProvision answers what the create wizard would do, and creates
// nothing: the dry run on a route of its own, which MCP's read tool
// wmi_proxmox_plan_guest calls. An Expose request is checked as when it is
// made, without asking for a recent sign-in.
func (m *Module) planProvision(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	p, _, err := m.plan(ctx, cluster, &in)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not plan the guest")
		}
		return
	}
	expose := ExposeInput{Mode: "internal"}
	if in.Expose != nil {
		expose = *in.Expose
	}
	if msg := cleanExpose(&expose); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if expose.Mode != "internal" {
		if status, msg := m.checkRequest(ctx, u, expose, "", ""); status != 0 {
			platform.Error(w, status, msg)
			return
		}
		p.Actions = append(p.Actions, fmt.Sprintf("Publish %s to port %d through %s (%s), then record the intent in Network Paths", expose.Hostname, expose.Port, expose.Plugin, expose.Mode))
	} else {
		p.Actions = append(p.Actions, "Record the guest as internal only in Network Paths")
	}
	sealPlan(in, &p)
	platform.JSON(w, 200, p)
}

func (m *Module) provision(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	// A Flow's Create Proxmox Guest step runs once someone approved that
	// very creation, which stands in for the recent sign-in a run cannot
	// give. It creates guests internal only: publishing one is a person's.
	step, fromStep := platform.ApprovedStep(ctx)
	if fromStep && in.Expose != nil && in.Expose.Mode != "" && in.Expose.Mode != "internal" {
		platform.Error(w, 403, "A Flow creates guests internal only; expose one from its page")
		return
	}
	p, network, err := m.plan(ctx, cluster, &in)
	if err != nil {
		var pe *provisionError
		if errors.As(err, &pe) {
			platform.Error(w, pe.status, pe.msg)
		} else {
			platform.Error(w, 500, "Could not plan the guest")
		}
		return
	}
	expose := ExposeInput{Mode: "internal"}
	if in.Expose != nil {
		expose = *in.Expose
	}
	if msg := cleanExpose(&expose); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if in.Expose != nil {
		if !m.exposeGate(w, r, expose) {
			return
		}
		if status, msg := m.checkRequest(ctx, u, expose, "", ""); status != 0 {
			platform.Error(w, status, msg)
			return
		}
	}
	if expose.Mode == "internal" {
		p.Actions = append(p.Actions, "Record the guest as internal only in Network Paths")
	} else {
		p.Actions = append(p.Actions, fmt.Sprintf("Publish %s to port %d through %s (%s), then record the intent in Network Paths", expose.Hostname, expose.Port, expose.Plugin, expose.Mode))
	}
	in.Expose = &expose
	sealPlan(in, &p)
	if in.DryRun {
		platform.JSON(w, 200, p)
		return
	}
	if strings.TrimSpace(in.Confirm) != p.Name {
		platform.Error(w, 400, "Type "+p.Name+" to confirm")
		return
	}
	if fromStep {
		// The Approval covers exactly the plan it showed: re-planned now,
		// any difference (the address included) refuses. Its approver must
		// still be an active administrator who is not the run's person.
		if step.Fingerprint != p.Fingerprint {
			platform.Error(w, 409, "The guest's plan changed since it was approved; run the Flow again")
			return
		}
		if p.NameTaken {
			platform.Error(w, 409, "Another guest is already named "+p.Name)
			return
		}
		approver, ok := platform.User{}, false
		if m.ActiveUser != nil {
			approver, ok = m.ActiveUser(ctx, step.ByID)
		}
		if !ok || approver.Role != "admin" || approver.ID == u.ID {
			platform.Error(w, 403, "Whoever approved this creation may no longer create guests")
			return
		}
	} else if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.Jobs == nil {
		platform.Error(w, 503, "Executions are not available")
		return
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.provisioning.create", "Create "+p.Name+" on "+in.Node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		// Adding it to a backup job changes that job, as its own form does.
		if in.BackupJob != "" {
			if err := m.ChangeGate(ctx, u, "proxmox.backupjob.save", "Add "+p.Name+" to backup job "+in.BackupJob); err != nil {
				platform.Error(w, 409, err.Error())
				return
			}
		}
	}
	id := platform.ID()
	var addressID any
	if network.ID != "" && in.IPMode != "dhcp" {
		a, err := m.reserve(ctx, network, AddressInput{Address: in.Address, Integration: cluster, Guest: p.Name, Note: "Create wizard"}, u.Username, "allocated")
		if err != nil {
			var pe *provisionError
			if errors.As(err, &pe) {
				platform.Error(w, pe.status, pe.msg)
			} else {
				platform.Error(w, 500, "Could not reserve the address")
			}
			return
		}
		addressID = a.ID
	}
	in.Name = p.Name
	in.DryRun = false
	// Overrides' secrets are sealed before the request is stored.
	if in.Overrides, err = m.sealVars(in.Overrides, nil, "Overrides"); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The profile is saved as it is now: the job renders what was planned,
	// whatever is edited before it runs.
	var snapshot any
	version := 0
	if in.Profile != "" {
		snap, err := m.snapshotProfile(ctx, in.Profile)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		snapshot, version = snap, snap.Profiles[snap.Root].Version
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not record the request")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO proxmox_provisions(id,integration_id,kind,request,node,name,address_id,status,requested_by,created_at,snapshot,profile_version) VALUES($1,$2,$3,$4,$5,$6,$7,'queued',$8,$9,$10,$11)`,
		id, cluster, in.Kind, in, in.Node, p.Name, addressID, u.Username, m.now(), snapshot, version); err != nil {
		platform.Error(w, 500, "Could not record the request")
		return
	}
	// The Expose request is part of the provision: both are recorded or
	// neither. It is applied once the guest exists (ExposeDue).
	if _, err = m.recordExposure(ctx, tx, cluster, 0, p.Name, id, expose, u, nil); err != nil {
		if addressID != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM proxmox_addresses WHERE id=$1`, addressID)
		}
		if errors.Is(err, errHostnameUsed) {
			platform.Error(w, 409, expose.Hostname+" is already exposed")
		} else {
			platform.Error(w, 500, "Could not record the request")
		}
		return
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, u, "proxmox.provision", "proxmox-provision:"+cluster, "Create "+p.Name+" on "+in.Node, provisionJob{Provision: id})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE proxmox_provisions SET job_id=$2 WHERE id=$1`, id, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil && addressID != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM proxmox_addresses WHERE id=$1`, addressID)
	}
	details := map[string]any{"name": p.Name, "node": in.Node, "address": p.Address, "fingerprint": p.Fingerprint, "consoleLogin": in.ConsoleLogin}
	if fromStep {
		// A Flow's creation names who approved it.
		details["approvedBy"], details["approvedById"] = step.By, step.ByID
	}
	_ = platform.AuditTx(context.WithoutCancel(ctx), m.DB, r, "proxmox.provisioning.create", cluster+"/"+p.Name, map[bool]string{true: "success", false: "failed"}[err == nil], nil, details)
	jobs.Accepted(w, j, err)
}

// Provision is a create wizard request and how it went.
type Provision struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Node        string     `json:"node"`
	VMID        int        `json:"vmid"`
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Evidence    string     `json:"evidence"`
	JobID       string     `json:"jobId"`
	RequestedBy string     `json:"requestedBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	// Bootstrap is how far the guest's script got, once the guest is made
	// with a profile.
	Bootstrap *BootstrapProgress `json:"bootstrap,omitempty"`
}

func (m *Module) listProvisions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT p.id::text,p.kind,p.node,p.vmid,p.name,
 CASE WHEN p.status IN ('queued','running') AND j.state IN ('failed','cancelled') THEN 'failed' ELSE p.status END,
 p.evidence,COALESCE(p.job_id::text,''),p.requested_by,p.created_at,p.finished_at,
 t.id IS NOT NULL,COALESCE(t.fetch_error,''),t.fetched_at,t.finished_at
 FROM proxmox_provisions p LEFT JOIN jobs j ON j.id=p.job_id LEFT JOIN proxmox_bootstrap_tokens t ON t.id=p.token_id WHERE p.integration_id::text=$1 ORDER BY p.created_at DESC LIMIT 50`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the requests")
		return
	}
	defer rows.Close()
	out := []Provision{}
	for rows.Next() {
		var p Provision
		var scripted bool
		var fetchError string
		var fetched, finished *time.Time
		if rows.Scan(&p.ID, &p.Kind, &p.Node, &p.VMID, &p.Name, &p.Status, &p.Evidence, &p.JobID, &p.RequestedBy, &p.CreatedAt, &p.FinishedAt,
			&scripted, &fetchError, &fetched, &finished) == nil {
			if scripted && p.Status == "succeeded" && p.FinishedAt != nil {
				p.Bootstrap = bootstrapProgress(m.now(), *p.FinishedAt, fetchError, fetched, finished)
			}
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

// runProvision creates the guest, sets its configuration and cloud-init,
// starts it and runs the profile's bootstrap.
func (m *Module) runProvision(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j provisionJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid provisioning request")
	}
	var cluster, requestedBy string
	var in CreateInput
	var addressID *string
	var snap *ProfileSnapshot
	if err = m.DB.QueryRow(ctx, `SELECT integration_id::text,request,requested_by,address_id::text,snapshot FROM proxmox_provisions WHERE id::text=$1`, j.Provision).Scan(&cluster, &in, &requestedBy, &addressID, &snap); err != nil {
		return errors.New("Provisioning request not found")
	}
	evidence := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		evidence = append(evidence, line)
		fmt.Fprintln(out, line)
	}
	vmid := 0
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_provisions SET status='running' WHERE id::text=$1`, j.Provision)
	defer func() {
		status := "succeeded"
		if err != nil {
			status = "failed"
			evidence = append(evidence, err.Error())
		}
		done := context.WithoutCancel(ctx)
		_, _ = m.DB.Exec(done, `UPDATE proxmox_provisions SET status=$2,evidence=$3,finished_at=$4,vmid=$5 WHERE id::text=$1`, j.Provision, status, tail(strings.Join(evidence, "\n")), m.now(), vmid)
		if err != nil && vmid == 0 && addressID != nil {
			// Nothing was made: the address goes back to the pool.
			_, _ = m.DB.Exec(done, `DELETE FROM proxmox_addresses WHERE id::text=$1`, *addressID)
		}
		pctx, cancel := context.WithTimeout(done, time.Minute)
		_, _ = m.PollCluster(pctx, cluster, false)
		cancel()
		m.publishProvisioning(done)
	}()
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	// Guest IDs are taken one at a time per cluster (restores, clones,
	// creates and drills).
	release, err := m.vmidLock(ctx, cluster)
	if err != nil {
		return err
	}
	defer release()
	var next any
	if err = c.Get(ctx, "/cluster/nextid", &next); err != nil {
		return errors.New("Could not get a free guest ID: " + err.Error())
	}
	vmid, _ = strconv.Atoi(strings.Trim(fmt.Sprint(next), `"`))
	if vmid <= 0 {
		return errors.New("Proxmox gave no free guest ID")
	}
	note("Guest ID %d.", vmid)
	settings, _ := m.provisionSettings(ctx)
	guest := GuestVars{Name: in.Name, IP: in.Address, VMID: vmid, Node: in.Node, Role: in.Kind, Cluster: cluster}
	if in.Profile != "" && snap == nil {
		s, err := m.snapshotProfile(ctx, in.Profile)
		if err != nil {
			return errors.New("Could not read the profile: " + err.Error())
		}
		snap = &s
	}
	// Everything the guest will run is rendered before anything is made, so
	// a profile that cannot render fails here, with nothing to clean up.
	fetch, tokenID, userData := "", "", ""
	console, err := newConsoleLogin(in.ConsoleLogin)
	if err != nil {
		return err
	}
	var bindProfile func()
	server := m.nodeServer(settings, cluster, in.Node)
	if in.Profile != "" {
		res, err := m.resolveSnapshot(ctx, *snap, guest, in.Overrides)
		if err != nil {
			return errors.New("Could not render the profile: " + err.Error())
		}
		b, err := m.newBootstrap(ctx, platform.User{Username: requestedBy, Role: "admin"}, BootstrapInput{Profile: snap.Root, Integration: cluster,
			Guest: guest, Overrides: in.Overrides, sealed: true, source: "create", provision: j.Provision, snapshot: snap})
		if err != nil {
			return errors.New("Could not make the bootstrap script: " + err.Error())
		}
		fetch, tokenID = b.Command, b.ID
		if in.Kind == "qemu" && settings.SnippetStorage != "" && server != "" && m.HostRun != nil {
			base := map[string]any{"hostname": in.Name}
			if keys := trimAll(in.SSHKeys); len(keys) > 0 {
				list := []any{}
				for _, k := range keys {
					list = append(list, k)
				}
				base["ssh_authorized_keys"] = list
			}
			if err = console.userData(base); err != nil {
				return err
			}
			if userData, _, err = m.cloudInit(res, fetch, in.CloudInit, base); err != nil {
				return errors.New("Could not render the cloud-init user-data: " + err.Error())
			}
		}
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_provisions SET token_id=$2 WHERE id::text=$1`, j.Provision, b.ID)
		root := snap.Profiles[snap.Root]
		bindProfile = func() {
			_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_guest_profiles(id,integration_id,vmid,guest,profile_id,profile_version,token_id,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (integration_id,vmid) DO UPDATE SET profile_id=EXCLUDED.profile_id,profile_version=EXCLUDED.profile_version,token_id=EXCLUDED.token_id,guest=EXCLUDED.guest,adopted=false,checks='[]',checked_at=NULL`,
				platform.ID(), cluster, vmid, in.Name, root.ID, root.Version, tokenID, m.now())
		}
	}
	// Once Proxmox made the guest, it is recorded: its address and profile.
	made := func() {
		if addressID != nil {
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_addresses SET vmid=$2 WHERE id::text=$1`, *addressID, vmid)
		}
		if bindProfile != nil {
			bindProfile()
		}
	}
	// Made first, so that an agent that cannot be installed leaves no guest.
	install := ""
	if in.InstallAgent {
		if m.WindowsInstall == nil {
			return errors.New("Agents are not available")
		}
		if install, err = m.WindowsInstall(ctx, platform.User{Username: requestedBy, Role: "admin"}, in.Name); err != nil {
			return errors.New("Could not make the agent's install command: " + err.Error())
		}
	}
	created := vmid
	vmid = 0
	// Kept before the guest has it, so it can never be on a guest and lost.
	if err = m.keepConsoleLogin(ctx, console, cluster, created, in.Name); err != nil {
		return err
	}
	// A guest can be made and still refuse the configuration that holds the
	// password; then there is none to reveal.
	consoleSet := false
	defer func() {
		if !consoleSet && err != nil {
			m.dropConsoleLogin(context.WithoutCancel(ctx), console, cluster, created)
		}
	}()
	defer func() {
		if vmid == 0 && err != nil && tokenID != "" {
			// Nothing was made: the token can never be used.
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_bootstrap_tokens SET expires_at=$2 WHERE id::text=$1`, tokenID, m.now())
		}
	}()
	consoleAccount := "root"
	ipconfig := "ip=dhcp"
	if in.IPMode != "dhcp" {
		ipconfig = fmt.Sprintf("ip=%s/%d", in.Address, prefixLen(in.CIDR))
		if in.Gateway != "" {
			ipconfig += ",gw=" + in.Gateway
		}
	}
	netdev := "bridge=" + in.Bridge
	if in.VLAN > 0 {
		netdev += ",tag=" + strconv.Itoa(in.VLAN)
	}
	keys := strings.Join(trimAll(in.SSHKeys), "\n")
	var dns []string
	var search string
	if in.Network != "" {
		if n, err := m.network(ctx, in.Network); err == nil {
			dns, search = n.DNS, n.SearchDomain
		}
	}
	var windows *windowsGuest
	if in.Kind == "qemu" {
		var tmplNode string
		inv, _ := m.Inventory(ctx, cluster)
		for _, g := range inv.Guests {
			if g.VMID == in.Template {
				tmplNode = g.Node
			}
		}
		form := url.Values{"newid": {strconv.Itoa(created)}, "name": {in.Name}, "full": {"1"}, "storage": {in.Storage}}
		if tmplNode != in.Node {
			form.Set("target", in.Node)
		}
		var upid string
		if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/clone", url.PathEscape(tmplNode), in.Template), form, &upid); err != nil {
			return errors.New("Proxmox refused the clone: " + err.Error())
		}
		if err = m.follow(ctx, c, tmplNode, upid, 2*time.Hour, poll, note, out); err != nil {
			return err
		}
		vmid = created
		made()
		config := url.Values{"cores": {strconv.Itoa(in.Cores)}, "memory": {strconv.Itoa(in.MemoryMiB)}, "net0": {"virtio," + netdev}, "ipconfig0": {ipconfig}, "agent": {"1"}, "serial0": {"socket"}}
		disk := "scsi0"
		if g, err := c.guestConfig(ctx, in.Node, vmid); err == nil && g.windows() {
			// Windows has its template's hardware, and no cloud-init.
			if msg := m.checkWindows(in, in.Name, &CreatePlan{}); msg != "" {
				return errors.New(msg)
			}
			disk = g.disk()
			config = url.Values{"cores": {strconv.Itoa(in.Cores)}, "memory": {strconv.Itoa(in.MemoryMiB)}, "net0": {g.card() + "," + netdev}, "agent": {"1"}}
			windows = &windowsGuest{Name: in.Name, DNS: dns, Search: search}
			if in.IPMode != "dhcp" {
				windows.Address, windows.Prefix, windows.Gateway, windows.Family = in.Address, prefixLen(in.CIDR), in.Gateway, "IPv4"
				if strings.Contains(in.Address, ":") {
					windows.Family = "IPv6"
				}
			}
			if console != nil {
				windows.Password, consoleAccount = console.password, "Administrator"
				if err = m.setConsoleAccount(ctx, console, cluster, vmid, consoleAccount); err != nil {
					return err
				}
			}
		}
		if keys != "" {
			// Proxmox expects the keys URL-encoded inside the form value.
			config.Set("sshkeys", strings.ReplaceAll(url.QueryEscape(keys), "+", "%20"))
		}
		if len(in.Tags) > 0 {
			config.Set("tags", strings.Join(in.Tags, ";"))
		}
		if len(dns) > 0 && windows == nil {
			config.Set("nameserver", strings.Join(dns, " "))
		}
		if search != "" && windows == nil {
			config.Set("searchdomain", search)
		}
		if userData != "" {
			dir := firstNonEmpty(settings.SnippetDir, "/var/lib/vz/snippets")
			file := fmt.Sprintf("wmi-%d-user.yaml", vmid)
			script := writeFileScript(dir, file, userData)
			if exit, output, err := m.nodeRun(ctx, server, script, 60); err != nil {
				return fmt.Errorf("The agent on %s did not finish writing the cloud-init snippet: %w", in.Node, err)
			} else if exit != 0 {
				return fmt.Errorf("The agent on %s could not write the cloud-init snippet: %s", in.Node, tail(output))
			}
			config.Set("cicustom", "user="+settings.SnippetStorage+":snippets/"+file)
			// Removed once the guest's bootstrap reports it finished.
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_provisions SET snippet=$2,snippet_server=$3 WHERE id::text=$1`, j.Provision, dir+"/"+file, server)
			note("Cloud-init user-data written to %s:snippets/%s; it runs the bootstrap on first boot.", settings.SnippetStorage, file)
			fetch = ""
		} else if console != nil && windows == nil {
			// Without user-data of its own, Proxmox's cloud-init sets the
			// password for the template's user.
			var current struct {
				User string `json:"ciuser"`
			}
			if err = c.Get(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(in.Node), vmid), &current); err != nil {
				return errors.New("Could not read the guest's configuration: " + err.Error())
			}
			config.Set("cipassword", console.password)
			consoleAccount = clean(current.User, 64)
			if err = m.setConsoleAccount(ctx, console, cluster, vmid, consoleAccount); err != nil {
				return err
			}
		}
		var cfgUpid string
		if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/config", url.PathEscape(in.Node), vmid), config, &cfgUpid); err != nil {
			return errors.New("Proxmox refused the configuration: " + err.Error())
		}
		if cfgUpid != "" {
			if err = m.follow(ctx, c, in.Node, cfgUpid, 10*time.Minute, poll, note, out); err != nil {
				return err
			}
		}
		consoleSet = true
		note("Configured %d cores, %d MiB, %s, %s.", in.Cores, in.MemoryMiB, netdev, ipconfig)
		if in.DiskGiB > 0 {
			if err = c.change(ctx, "PUT", fmt.Sprintf("/nodes/%s/qemu/%d/resize", url.PathEscape(in.Node), vmid), url.Values{"disk": {disk}, "size": {strconv.Itoa(in.DiskGiB) + "G"}}, nil); err != nil {
				note("Could not grow the disk: %v (it keeps the template's size).", err)
			} else {
				note("Disk grown to %d GiB.", in.DiskGiB)
			}
		}
	} else {
		netcfg := "name=eth0," + netdev + "," + ipconfig
		form := url.Values{"vmid": {strconv.Itoa(created)}, "ostemplate": {in.OSTemplate}, "hostname": {in.Name}, "cores": {strconv.Itoa(in.Cores)}, "memory": {strconv.Itoa(in.MemoryMiB)},
			"rootfs": {fmt.Sprintf("%s:%d", in.Storage, max(in.DiskGiB, 4))}, "net0": {netcfg}, "unprivileged": {"1"}, "features": {"nesting=1"}}
		if keys != "" {
			form.Set("ssh-public-keys", keys)
		}
		if console != nil {
			form.Set("password", console.password)
		}
		if len(in.Tags) > 0 {
			form.Set("tags", strings.Join(in.Tags, ";"))
		}
		if len(dns) > 0 {
			form.Set("nameserver", strings.Join(dns, " "))
		}
		if search != "" {
			form.Set("searchdomain", search)
		}
		var upid string
		if err = c.Post(ctx, "/nodes/"+url.PathEscape(in.Node)+"/lxc", form, &upid); err != nil {
			return errors.New("Proxmox refused the container: " + err.Error())
		}
		if err = m.follow(ctx, c, in.Node, upid, time.Hour, poll, note, out); err != nil {
			return err
		}
		vmid = created
		made()
		consoleSet = true
	}
	if console != nil && windows == nil {
		note("Console login set for %s; reveal its password on the guest's Onboarding tab.", firstNonEmpty(consoleAccount, "the image's own user"))
	}
	if in.Start || in.Profile != "" {
		var upid string
		if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/%s/%d/status/start", url.PathEscape(in.Node), in.Kind, vmid), url.Values{}, &upid); err != nil {
			return errors.New("Proxmox refused to start the guest: " + err.Error())
		}
		if err = m.follow(ctx, c, in.Node, upid, 10*time.Minute, poll, note, out); err != nil {
			return err
		}
		note("%s started.", in.Name)
	}
	if in.BackupJob != "" {
		// The guest exists either way: a job that cannot take it is reported,
		// and the creation still succeeds.
		if msg, err := m.addToBackupJob(ctx, c, cluster, in.BackupJob, vmid, requestedBy); err != nil {
			note("Could not add the guest to backup job %s: %s. Add it on the Backups tab.", in.BackupJob, err.Error())
		} else {
			note("%s", msg)
		}
	}
	if windows != nil {
		if !in.Start {
			return nil
		}
		windows.Install = install
		noPassword, err := m.setUpWindows(ctx, c, in.Node, vmid, *windows, poll, note)
		if console != nil && noPassword {
			m.dropConsoleLogin(context.WithoutCancel(ctx), console, cluster, created)
		} else if console != nil {
			note("Console login set for %s; reveal its password on the guest's Onboarding tab.", consoleAccount)
		}
		if err == nil && !noPassword && in.InstallAgent {
			note("Once its agent connects, approve the guest in Servers.")
		}
		return err
	}
	if fetch == "" {
		if in.Profile != "" {
			note("The bootstrap runs from cloud-init on first boot; its steps report to the guest's onboarding checklist.")
		}
		return nil
	}
	// The bootstrap: pct exec for a container, the QEMU guest agent for a
	// virtual machine.
	if in.Kind == "lxc" {
		if server == "" || m.HostRun == nil {
			note("No agent on %s: run this in the container to bootstrap it: %s", in.Node, fetch)
			return nil
		}
		script := fmt.Sprintf("pct exec %d -- sh -c %s", vmid, shellQuote(fetch))
		exit, output, err := m.nodeRun(ctx, server, script, 1800)
		fmt.Fprintln(out, tail(output))
		if err != nil {
			// A lost agent task keeps agentprotocol.ErrOutcomeUnknown.
			return fmt.Errorf("The bootstrap in the container did not finish: %w", err)
		}
		if exit != 0 {
			return fmt.Errorf("The bootstrap failed in the container (exit %d)", exit)
		}
		note("Bootstrap finished.")
		return nil
	}
	return m.guestAgentBootstrap(ctx, c, in.Node, vmid, fetch, poll, note)
}

// writeFileScript writes content to dir/file with mode 0600. The content
// travels base64-encoded, so nothing in it is read by the shell.
func writeFileScript(dir, file, content string) string {
	return "set -eu\nmkdir -p " + shellQuote(dir) + "\numask 077\nprintf '%s' " + shellQuote(base64.StdEncoding.EncodeToString([]byte(content))) +
		" | base64 -d > " + shellQuote(dir+"/"+file) + "\n"
}

// guestAgentBootstrap waits for the QEMU guest agent and runs the
// bootstrap through it.
func (m *Module) guestAgentBootstrap(ctx context.Context, c *Client, node string, vmid int, fetch string, poll time.Duration, note func(string, ...any)) error {
	base := fmt.Sprintf("/nodes/%s/qemu/%d/agent", url.PathEscape(node), vmid)
	deadline := m.now().Add(10 * time.Minute)
	for {
		if err := c.Post(ctx, base+"/ping", url.Values{}, nil); err == nil {
			break
		}
		if m.now().After(deadline) {
			note("The QEMU guest agent did not answer in 10 minutes: run this in the guest to bootstrap it: %s", fetch)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poll):
		}
	}
	var started struct {
		PID int `json:"pid"`
	}
	form := url.Values{"command": {"sh"}}
	form.Add("command", "-c")
	form.Add("command", fetch)
	if err := c.Post(ctx, base+"/exec", form, &started); err != nil {
		return errors.New("The QEMU guest agent refused the bootstrap: " + err.Error())
	}
	note("Bootstrap started through the QEMU guest agent (process %d); its steps report to the onboarding checklist.", started.PID)
	return nil
}

func trimAll(list []string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// --- templates ----------------------------------------------------------------

// TemplateInput builds a VM template from a cloud image: Proxmox
// downloads ImageURL to ImageStorage (an import-capable storage, with the
// checksum), a VM imports it as its disk on Storage with a cloud-init
// drive and a serial console, and becomes a template.
type TemplateInput struct {
	Node              string `json:"node"`
	Name              string `json:"name"`
	VMID              int    `json:"vmid"`
	ImageURL          string `json:"imageUrl"`
	Checksum          string `json:"checksum"`
	ChecksumAlgorithm string `json:"checksumAlgorithm"`
	ImageStorage      string `json:"imageStorage"`
	Storage           string `json:"storage"`
	Bridge            string `json:"bridge"`
	MemoryMiB         int    `json:"memoryMiB"`
}

// Template is a template the builder made.
type Template struct {
	ID       string    `json:"id"`
	Node     string    `json:"node"`
	VMID     int       `json:"vmid"`
	Name     string    `json:"name"`
	ImageURL string    `json:"imageUrl"`
	Checksum string    `json:"checksum"`
	Storage  string    `json:"storage"`
	Status   string    `json:"status"`
	JobID    string    `json:"jobId"`
	BuiltBy  string    `json:"builtBy"`
	BuiltAt  time.Time `json:"builtAt"`
	// AgeDays is how old the template is; old ones should be rebuilt.
	AgeDays int `json:"ageDays"`
}

var imageName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,node,vmid,name,image_url,checksum,storage,status,COALESCE(job_id::text,''),built_by,built_at FROM proxmox_templates WHERE integration_id::text=$1 ORDER BY built_at DESC`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load the templates")
		return
	}
	defer rows.Close()
	out := []Template{}
	for rows.Next() {
		var t Template
		if rows.Scan(&t.ID, &t.Node, &t.VMID, &t.Name, &t.ImageURL, &t.Checksum, &t.Storage, &t.Status, &t.JobID, &t.BuiltBy, &t.BuiltAt) == nil {
			t.AgeDays = int(m.now().Sub(t.BuiltAt).Hours() / 24)
			out = append(out, t)
		}
	}
	platform.JSON(w, 200, out)
}

type templateJob struct {
	Template string        `json:"template"`
	Input    TemplateInput `json:"input"`
}

func (m *Module) buildTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in TemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u, err := url.Parse(in.ImageURL)
	if in.ChecksumAlgorithm == "" {
		in.ChecksumAlgorithm = "sha256"
	}
	if in.Bridge == "" {
		in.Bridge = "vmbr0"
	}
	if in.MemoryMiB == 0 {
		in.MemoryMiB = 1024
	}
	switch {
	case err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil:
		platform.Error(w, 400, "Give the cloud image's https address")
		return
	case !containsString([]string{"sha256", "sha512"}, in.ChecksumAlgorithm) || !regexp.MustCompile(`^[0-9a-fA-F]{64,128}$`).MatchString(in.Checksum):
		platform.Error(w, 400, "Give the image's SHA-256 or SHA-512 checksum, as its publisher lists it")
		return
	case !hostnamePattern.MatchString(in.Name):
		platform.Error(w, 400, "Name the template as a host name, such as debian-13-cloud")
		return
	case !nodeName.MatchString(in.Node) || !storageName.MatchString(in.Storage) || !storageName.MatchString(in.ImageStorage) || !nodeName.MatchString(in.Bridge):
		platform.Error(w, 400, "Choose the node, the storage for the image and the template's disk, and the bridge")
		return
	case in.VMID != 0 && (in.VMID < 100 || in.VMID > 999999999):
		platform.Error(w, 400, "A guest ID is 100 or more")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if m.Jobs == nil {
		platform.Error(w, 503, "Executions are not available")
		return
	}
	ctx, cluster, user := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	if inv, err := m.Inventory(ctx, cluster); err == nil {
		if err := inventoryLacks(inv, in.Node, templateNeeds(in)); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, user, "proxmox.provisioning.template", "Build template "+in.Name+" on "+in.Node); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not record the template")
		return
	}
	defer tx.Rollback(ctx)
	// The ID is known once the job asks Proxmox; until then it is negative
	// and unique.
	placeholderID := -int(time.Now().UnixNano() % 1_000_000_000)
	if in.VMID != 0 {
		placeholderID = in.VMID
	}
	if _, err = tx.Exec(ctx, `INSERT INTO proxmox_templates(id,integration_id,node,vmid,name,image_url,checksum,storage,status,built_by,built_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'queued',$9,$10)`,
		id, cluster, in.Node, placeholderID, in.Name, in.ImageURL, in.Checksum, in.Storage, user.Username, m.now()); err != nil {
		platform.Error(w, 409, "That guest ID already has a template record")
		return
	}
	j, err := m.Jobs.EnqueueTx(ctx, tx, user, "proxmox.template", "proxmox-provision:"+cluster, "Build template "+in.Name+" on "+in.Node, templateJob{Template: id, Input: in})
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE proxmox_templates SET job_id=$2 WHERE id=$1`, id, j.ID)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	platform.Audit(m.DB, r, "proxmox.provisioning.template", cluster+"/"+in.Name, map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

// removeImport deletes storage's import/file on node when it exists: only
// that exact volume.
func removeImport(ctx context.Context, c *Client, node, storage, file string, poll time.Duration, note func(string, ...any), m *Module, out io.Writer) error {
	base := fmt.Sprintf("/nodes/%s/storage/%s/content", url.PathEscape(node), url.PathEscape(storage))
	var content []struct {
		VolID string `json:"volid"`
	}
	if err := c.Get(ctx, base+"?content=import", &content); err != nil {
		return nil
	}
	volid := storage + ":import/" + file
	if !slices.ContainsFunc(content, func(v struct {
		VolID string `json:"volid"`
	}) bool {
		return v.VolID == volid
	}) {
		return nil
	}
	var upid string
	if err := c.Delete(ctx, base+"/"+url.PathEscape(volid), &upid); err != nil {
		return errors.New("Could not remove the image an earlier build left, " + volid + ": " + err.Error())
	}
	note("Removed %s, left by an earlier build, so the image is downloaded and checked again.", volid)
	if pveUPID.MatchString(upid) {
		return m.follow(ctx, c, node, upid, 10*time.Minute, poll, note, out)
	}
	return nil
}

// templateNeeds are the content kinds a template build needs: the cloud
// image is downloaded as Import content, and the template's disk and its
// cloud-init drive are disk images.
func templateNeeds(in TemplateInput) []contentNeed {
	return []contentNeed{{in.ImageStorage, "import"}, {in.Storage, "images"}}
}

func (m *Module) runTemplate(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j templateJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid template request")
	}
	in := j.Input
	var cluster string
	if err = m.DB.QueryRow(ctx, `SELECT integration_id::text FROM proxmox_templates WHERE id::text=$1`, j.Template).Scan(&cluster); err != nil {
		return errors.New("Template request not found")
	}
	note := func(format string, args ...any) { fmt.Fprintln(out, fmt.Sprintf(format, args...)) }
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_templates SET status='running' WHERE id::text=$1`, j.Template)
	defer func() {
		status := "built"
		if err != nil {
			status = "failed"
		}
		done := context.WithoutCancel(ctx)
		_, _ = m.DB.Exec(done, `UPDATE proxmox_templates SET status=$2 WHERE id::text=$1`, j.Template, status)
		pctx, cancel := context.WithTimeout(done, time.Minute)
		_, _ = m.PollCluster(pctx, cluster, false)
		cancel()
		m.publishProvisioning(done)
	}()
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return err
	}
	poll := m.Poll
	if poll == 0 {
		poll = 2 * time.Second
	}
	release, err := m.vmidLock(ctx, cluster)
	if err != nil {
		return err
	}
	defer release()
	if err = storageLacks(ctx, c, in.Node, templateNeeds(in)); err != nil {
		return err
	}
	vmid := in.VMID
	if vmid != 0 {
		if err = vmidFree(ctx, c, vmid); err != nil {
			return err
		}
	}
	if vmid == 0 {
		var next any
		if err = c.Get(ctx, "/cluster/nextid", &next); err != nil {
			return errors.New("Could not get a free guest ID: " + err.Error())
		}
		vmid, _ = strconv.Atoi(strings.Trim(fmt.Sprint(next), `"`))
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_templates SET vmid=$2 WHERE id::text=$1`, j.Template, vmid)
	file := imageName.ReplaceAllString(in.Name, "-") + ".qcow2"
	// Proxmox does not download over a file: an earlier build of this name
	// (a rebuild, or one that failed after its download) left its image, so
	// that one file is removed first and the new download is checked again.
	if err = removeImport(ctx, c, in.Node, in.ImageStorage, file, poll, note, m, out); err != nil {
		return err
	}
	var upid string
	if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/storage/%s/download-url", url.PathEscape(in.Node), url.PathEscape(in.ImageStorage)),
		url.Values{"content": {"import"}, "filename": {file}, "url": {in.ImageURL}, "checksum": {strings.ToLower(in.Checksum)}, "checksum-algorithm": {in.ChecksumAlgorithm}, "verify-certificates": {"1"}}, &upid); err != nil {
		return errors.New("Proxmox refused the download: " + err.Error())
	}
	note("Downloading %s to %s:import/%s, checked against its %s checksum.", in.ImageURL, in.ImageStorage, file, in.ChecksumAlgorithm)
	if err = m.follow(ctx, c, in.Node, upid, 2*time.Hour, poll, note, out); err != nil {
		return err
	}
	form := url.Values{"vmid": {strconv.Itoa(vmid)}, "name": {in.Name}, "memory": {strconv.Itoa(in.MemoryMiB)}, "cores": {"1"}, "net0": {"virtio,bridge=" + in.Bridge},
		"scsihw": {"virtio-scsi-single"}, "scsi0": {in.Storage + ":0,import-from=" + in.ImageStorage + ":import/" + file}, "ide2": {in.Storage + ":cloudinit"},
		"boot": {"order=scsi0"}, "serial0": {"socket"}, "vga": {"serial0"}, "agent": {"1"}, "ostype": {"l26"}}
	if err = c.Post(ctx, "/nodes/"+url.PathEscape(in.Node)+"/qemu", form, &upid); err != nil {
		return errors.New("Proxmox refused the virtual machine: " + err.Error())
	}
	if err = m.follow(ctx, c, in.Node, upid, time.Hour, poll, note, out); err != nil {
		return err
	}
	upid = ""
	if err = c.Post(ctx, fmt.Sprintf("/nodes/%s/qemu/%d/template", url.PathEscape(in.Node), vmid), url.Values{}, &upid); err != nil {
		return errors.New("Proxmox refused to make it a template: " + err.Error())
	}
	if upid != "" {
		if err = m.follow(ctx, c, in.Node, upid, 30*time.Minute, poll, note, out); err != nil {
			return err
		}
	}
	note("Template %s (%d) is ready on %s.", in.Name, vmid, in.Node)
	return nil
}
