package proxmox

// Node administration: package updates (with reboot-required), services,
// the system log, disks with SMART, ZFS and LVM, certificates (upload and
// ACME), DNS, time, and a guarded shutdown or reboot.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

func (m *Module) registerNodeAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/apt", m.nodeUpdates)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/apt/refresh", m.nodeAptRefresh)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/apt/upgrade", m.nodeUpgrade)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/services", m.nodeServices)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/services/{service}/{action}", m.nodeService)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/syslog", m.nodeSyslog)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/disks", m.nodeDisks)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/disks/smart", m.nodeSmart)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/certificates", m.nodeCertificates)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/certificates/custom", m.nodeCertUpload)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/certificates/acme", m.nodeCertACME)
	mux.HandleFunc("GET /api/proxmox/{id}/nodes/{node}/system", m.nodeSystem)
	mux.HandleFunc("PUT /api/proxmox/{id}/nodes/{node}/system", m.putNodeSystem)
	mux.HandleFunc("POST /api/proxmox/{id}/nodes/{node}/power", m.nodePower)
	m.Jobs.Handle("proxmox.node-upgrade", m.runNodeUpgrade)
}

func nodePath(r *http.Request) string { return "/nodes/" + url.PathEscape(r.PathValue("node")) }

// nodeClient checks the administrator and the node, and connects.
func (m *Module) nodeClient(w http.ResponseWriter, r *http.Request) (*Client, Inventory, bool) {
	inv, ok := m.storageFor(w, r, false)
	if !ok {
		return nil, inv, false
	}
	c, _, err := m.Connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return nil, inv, false
	}
	return c, inv, true
}

// NodeUpdates are a node's pending package updates.
type NodeUpdates struct {
	Packages       []NodePackage `json:"packages"`
	RebootRequired *bool         `json:"rebootRequired"`
	RebootPackages []string      `json:"rebootPackages"`
}

// NodePackage is one pending update.
type NodePackage struct {
	Package string `json:"package"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Origin  string `json:"origin"`
}

func (m *Module) nodeUpdates(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var raw []struct {
		Package    string `json:"Package"`
		OldVersion string `json:"OldVersion"`
		Version    string `json:"Version"`
		Origin     string `json:"Origin"`
	}
	if err := c.Get(r.Context(), nodePath(r)+"/apt/update", &raw); err != nil {
		platform.Error(w, 502, "Could not read the updates: "+err.Error())
		return
	}
	out := NodeUpdates{Packages: []NodePackage{}, RebootPackages: []string{}}
	for _, p := range raw {
		if len(out.Packages) < 2000 {
			out.Packages = append(out.Packages, NodePackage{clean(p.Package, 100), clean(p.OldVersion, 80), clean(p.Version, 80), clean(p.Origin, 80)})
		}
	}
	// Whether the node waits for a restart is only known through its agent.
	if set, _ := m.provisionSettings(r.Context()); m.HostRun != nil && m.nodeServer(set, r.PathValue("id"), r.PathValue("node")) != "" {
		exit, text, err := m.nodeRun(r.Context(), m.nodeServer(set, r.PathValue("id"), r.PathValue("node")), rebootRequiredScript, 30)
		if err == nil && exit == 0 {
			need := strings.Contains(text, "reboot=yes")
			out.RebootRequired = &need
			for _, l := range strings.Split(text, "\n") {
				if p, ok := strings.CutPrefix(strings.TrimSpace(l), "pkg="); ok && len(out.RebootPackages) < 100 {
					out.RebootPackages = append(out.RebootPackages, clean(p, 100))
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

const rebootRequiredScript = `if [ -f /run/reboot-required ]; then echo reboot=yes; else echo reboot=no; fi
[ -f /run/reboot-required.pkgs ] && sed 's/^/pkg=/' /run/reboot-required.pkgs | head -n 100
running=$(uname -r)
newest=$(ls -1 /boot/vmlinuz-* 2>/dev/null | sed 's|/boot/vmlinuz-||' | sort -V | tail -n 1)
if [ -n "$newest" ] && [ "$newest" != "$running" ]; then echo reboot=yes; echo "pkg=kernel $newest"; fi
`

func (m *Module) nodeAptRefresh(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var upid string
	err := c.Post(r.Context(), nodePath(r)+"/apt/update", url.Values{}, &upid)
	m.answer(w, r, "proxmox.node.apt_refresh", r.PathValue("id")+"/"+r.PathValue("node"), err, nil, map[string]string{"task": upid})
}

// (node upgrades are in upgrade.go)

// NodeService is a node service and its state.
type NodeService struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	State       string `json:"state"`
	Active      string `json:"active"`
	UnitState   string `json:"unitState"`
}

var nodeServiceName = regexp.MustCompile(`^[a-z][a-z0-9_.@-]{0,63}$`)

// criticalServices cut WeManageIt or the cluster off when stopped.
var criticalServices = []string{"pveproxy", "pvedaemon", "pve-cluster", "corosync", "sshd", "ssh", "networking", "pve-firewall", "proxmox-firewall", "pve-ha-lrm", "pve-ha-crm"}

func (m *Module) nodeServices(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var raw []struct {
		Service   string `json:"service"`
		Name      string `json:"name"`
		Desc      string `json:"desc"`
		State     string `json:"state"`
		Active    string `json:"active-state"`
		UnitState string `json:"unit-state"`
	}
	if err := c.Get(r.Context(), nodePath(r)+"/services", &raw); err != nil {
		platform.Error(w, 502, "Could not read the services: "+err.Error())
		return
	}
	out := []NodeService{}
	for _, s := range raw {
		name := firstNonEmpty(s.Service, s.Name)
		if nodeServiceName.MatchString(name) {
			out = append(out, NodeService{name, clean(s.Desc, 200), clean(s.State, 40), clean(s.Active, 40), clean(s.UnitState, 40)})
		}
	}
	slices.SortFunc(out, func(a, b NodeService) int { return strings.Compare(a.Name, b.Name) })
	platform.JSON(w, 200, out)
}

func (m *Module) nodeService(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	svc, action, node := r.PathValue("service"), r.PathValue("action"), r.PathValue("node")
	if !nodeServiceName.MatchString(svc) || !slices.Contains([]string{"start", "stop", "restart", "reload"}, action) {
		platform.Error(w, 400, "Choose a service and start, stop, restart or reload")
		return
	}
	// The service must be one Proxmox lists.
	var list []map[string]any
	if c.Get(r.Context(), nodePath(r)+"/services", &list) != nil || !slices.ContainsFunc(list, func(v map[string]any) bool { return v["service"] == svc || v["name"] == svc }) {
		platform.Error(w, 404, "No service "+svc+" on "+node)
		return
	}
	want := ""
	if slices.Contains(criticalServices, svc) && action != "reload" {
		want = node // stopping or restarting these can cut the node off
	}
	if !m.guarded(w, r, "proxmox.node.service", fmt.Sprintf("%s %s on %s", action, svc, node), want, in.Confirm, want != "") {
		return
	}
	var upid string
	err := c.Post(r.Context(), nodePath(r)+"/services/"+url.PathEscape(svc)+"/"+action, url.Values{}, &upid)
	m.answer(w, r, "proxmox.node.service", r.PathValue("id")+"/"+node+"/"+svc, err, map[string]any{"action": action}, map[string]string{"task": upid})
}

// SyslogLine is a line of a node's system log.
type SyslogLine struct {
	N int    `json:"n"`
	T string `json:"t"`
}

func (m *Module) nodeSyslog(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	q := url.Values{"limit": {"500"}}
	if s := r.URL.Query().Get("start"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			q.Set("start", strconv.Itoa(n))
		}
	}
	if s := r.URL.Query().Get("service"); s != "" {
		if !nodeServiceName.MatchString(s) {
			platform.Error(w, 400, "Choose a service")
			return
		}
		q.Set("service", s)
	}
	if s := r.URL.Query().Get("since"); s != "" {
		if _, err := time.Parse("2006-01-02 15:04:05", s); err != nil {
			platform.Error(w, 400, "Give since as 2026-01-31 08:00:00")
			return
		}
		q.Set("since", s)
	}
	var raw []struct {
		N number `json:"n"`
		T string `json:"t"`
	}
	if err := c.Get(r.Context(), nodePath(r)+"/syslog?"+q.Encode(), &raw); err != nil {
		platform.Error(w, 502, "Could not read the log: "+err.Error())
		return
	}
	out := []SyslogLine{}
	for _, l := range raw {
		out = append(out, SyslogLine{int(l.N), clean(l.T, 2000)})
	}
	platform.JSON(w, 200, out)
}

// NodeDisks are a node's disks, ZFS pools and LVM volume groups.
type NodeDisks struct {
	Disks   []NodeDisk       `json:"disks"`
	ZFS     []map[string]any `json:"zfs"`
	LVM     []map[string]any `json:"lvm"`
	LVMThin []map[string]any `json:"lvmThin"`
}

// NodeDisk is one disk with its health.
type NodeDisk struct {
	Path   string `json:"path"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Size   int64  `json:"size"`
	Type   string `json:"type"`
	Health string `json:"health"`
	Wear   string `json:"wear"`
	Used   string `json:"used"`
}

var devPath = regexp.MustCompile(`^/dev/[a-z0-9/_-]{1,60}$`)

// pickKeys keeps the listed keys of each object, as plain values.
func pickKeys(raw []map[string]any, keys ...string) []map[string]any {
	out := []map[string]any{}
	for _, v := range raw {
		p := map[string]any{}
		for _, k := range keys {
			switch x := v[k].(type) {
			case string:
				p[k] = clean(x, 200)
			case float64, bool:
				p[k] = x
			}
		}
		out = append(out, p)
	}
	return out
}

func (m *Module) nodeDisks(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	ctx, base := r.Context(), nodePath(r)+"/disks"
	var raw []map[string]any
	if err := c.Get(ctx, base+"/list", &raw); err != nil {
		platform.Error(w, 502, "Could not read the disks: "+err.Error())
		return
	}
	out := NodeDisks{Disks: []NodeDisk{}}
	for _, v := range raw {
		s := func(k string) string { x, _ := v[k].(string); return clean(x, 120) }
		size, _ := v["size"].(float64)
		d := NodeDisk{Path: s("devpath"), Model: s("model"), Serial: s("serial"), Size: int64(size), Type: s("type"), Health: s("health"), Used: s("used")}
		if wear, ok := v["wearout"]; ok {
			d.Wear = clean(fmt.Sprint(wear), 20)
		}
		if devPath.MatchString(d.Path) {
			out.Disks = append(out.Disks, d)
		}
	}
	var zfs, lvm, thin []map[string]any
	_ = c.Get(ctx, base+"/zfs", &zfs)
	out.ZFS = pickKeys(zfs, "name", "health", "size", "alloc", "free", "frag", "dedup")
	var vg struct {
		Children []map[string]any `json:"children"`
	}
	if c.Get(ctx, base+"/lvm", &vg) == nil {
		lvm = vg.Children
	}
	out.LVM = pickKeys(lvm, "name", "size", "free")
	_ = c.Get(ctx, base+"/lvmthin", &thin)
	out.LVMThin = pickKeys(thin, "lv", "vg", "lv_size", "used", "metadata_size", "metadata_used")
	platform.JSON(w, 200, out)
}

func (m *Module) nodeSmart(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	disk := r.URL.Query().Get("disk")
	if !devPath.MatchString(disk) {
		platform.Error(w, 400, "Choose a disk")
		return
	}
	var raw struct {
		Health     string           `json:"health"`
		Type       string           `json:"type"`
		Text       string           `json:"text"`
		Attributes []map[string]any `json:"attributes"`
	}
	if err := c.Get(r.Context(), nodePath(r)+"/disks/smart?disk="+url.QueryEscape(disk), &raw); err != nil {
		platform.Error(w, 502, "Could not read SMART: "+err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"health": clean(raw.Health, 40), "type": clean(raw.Type, 20), "text": clean(raw.Text, 20000),
		"attributes": pickKeys(raw.Attributes, "id", "name", "value", "worst", "threshold", "raw", "fail")})
}

// NodeCertificate is a certificate the node serves; no key is ever read.
type NodeCertificate struct {
	File        string   `json:"file"`
	Subject     string   `json:"subject"`
	Issuer      string   `json:"issuer"`
	NotAfter    int64    `json:"notAfter"`
	Fingerprint string   `json:"fingerprint"`
	Names       []string `json:"names"`
}

func (m *Module) nodeCertificates(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var raw []struct {
		Filename    string   `json:"filename"`
		Subject     string   `json:"subject"`
		Issuer      string   `json:"issuer"`
		NotAfter    number   `json:"notafter"`
		Fingerprint string   `json:"fingerprint"`
		SAN         []string `json:"san"`
	}
	if err := c.Get(r.Context(), nodePath(r)+"/certificates/info", &raw); err != nil {
		platform.Error(w, 502, "Could not read the certificates: "+err.Error())
		return
	}
	out := []NodeCertificate{}
	for _, x := range raw {
		names := []string{}
		for _, s := range x.SAN {
			if len(names) < 50 {
				names = append(names, clean(s, 200))
			}
		}
		out = append(out, NodeCertificate{clean(x.Filename, 100), clean(x.Subject, 300), clean(x.Issuer, 300), int64(x.NotAfter), clean(x.Fingerprint, 120), names})
	}
	platform.JSON(w, 200, out)
}

// CertificateUpload is a certificate chain and key in PEM. The key goes to
// Proxmox only and is never kept or logged.
type CertificateUpload struct {
	Certificates string `json:"certificates"`
	Key          string `json:"key"`
	Confirm      string `json:"confirm"`
}

func (m *Module) nodeCertUpload(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var in CertificateUpload
	if !platform.Decode(w, r, &in) {
		return
	}
	node := r.PathValue("node")
	if !strings.Contains(in.Certificates, "-----BEGIN CERTIFICATE-----") || len(in.Certificates) > 64<<10 {
		platform.Error(w, 400, "Paste the certificate chain in PEM")
		return
	}
	if in.Key != "" && (!strings.Contains(in.Key, "PRIVATE KEY-----") || len(in.Key) > 16<<10) {
		platform.Error(w, 400, "Paste the private key in PEM")
		return
	}
	if !m.guarded(w, r, "proxmox.node.certificate", "Replace the certificate of "+node, node, in.Confirm, true) {
		return
	}
	f := url.Values{"certificates": {in.Certificates}, "force": {"1"}, "restart": {"1"}}
	if in.Key != "" {
		f.Set("key", in.Key)
	}
	err := c.Post(r.Context(), nodePath(r)+"/certificates/custom", f, nil)
	m.answer(w, r, "proxmox.node.certificate", r.PathValue("id")+"/"+node, err, map[string]any{"withKey": in.Key != ""}, nil)
}

func (m *Module) nodeCertACME(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	node := r.PathValue("node")
	if !m.guarded(w, r, "proxmox.node.certificate", "Order an ACME certificate for "+node, "", "", true) {
		return
	}
	var upid string
	err := c.Post(r.Context(), nodePath(r)+"/certificates/acme/certificate", url.Values{"force": {"1"}}, &upid)
	m.answer(w, r, "proxmox.node.acme", r.PathValue("id")+"/"+node, err, nil, map[string]string{"task": upid})
}

// NodeSystem is a node's DNS and time settings.
type NodeSystem struct {
	Search   string   `json:"search"`
	DNS      []string `json:"dns"`
	Timezone string   `json:"timezone"`
	Time     int64    `json:"time"`
}

var (
	dnsSearch    = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}$`)
	timezoneName = regexp.MustCompile(`^[A-Za-z_]+(/[A-Za-z0-9_+-]+){0,2}$|^UTC$`)
)

func (m *Module) nodeSystem(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var dns map[string]any
	var tm map[string]any
	if err := c.Get(r.Context(), nodePath(r)+"/dns", &dns); err != nil {
		platform.Error(w, 502, "Could not read DNS: "+err.Error())
		return
	}
	_ = c.Get(r.Context(), nodePath(r)+"/time", &tm)
	out := NodeSystem{DNS: []string{}}
	out.Search, _ = dns["search"].(string)
	for _, k := range []string{"dns1", "dns2", "dns3"} {
		if s, ok := dns[k].(string); ok && s != "" {
			out.DNS = append(out.DNS, clean(s, 64))
		}
	}
	out.Timezone, _ = tm["timezone"].(string)
	if n, ok := tm["localtime"].(float64); ok {
		out.Time = int64(n)
	}
	out.Search, out.Timezone = clean(out.Search, 253), clean(out.Timezone, 64)
	platform.JSON(w, 200, out)
}

func (m *Module) putNodeSystem(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var in NodeSystem
	if !platform.Decode(w, r, &in) {
		return
	}
	if !dnsSearch.MatchString(in.Search) || len(in.DNS) == 0 || len(in.DNS) > 3 {
		platform.Error(w, 400, "Give a search domain and one to three DNS servers")
		return
	}
	f := url.Values{"search": {in.Search}}
	for i, d := range in.DNS {
		if _, err := netip.ParseAddr(d); err != nil {
			platform.Error(w, 400, d+" is not an address")
			return
		}
		f.Set(fmt.Sprintf("dns%d", i+1), d)
	}
	if in.Timezone != "" && !timezoneName.MatchString(in.Timezone) {
		platform.Error(w, 400, "Choose a time zone such as Europe/Amsterdam")
		return
	}
	node := r.PathValue("node")
	if !m.guarded(w, r, "proxmox.node.system", "Change DNS and time of "+node, "", "", false) {
		return
	}
	err := c.Put(r.Context(), nodePath(r)+"/dns", f, nil)
	if err == nil && in.Timezone != "" {
		err = c.Put(r.Context(), nodePath(r)+"/time", url.Values{"timezone": {in.Timezone}}, nil)
	}
	m.answer(w, r, "proxmox.node.system", r.PathValue("id")+"/"+node, err, map[string]any{"search": in.Search, "dns": in.DNS, "timezone": in.Timezone}, nil)
}

// NodePowerInput shuts a node down or reboots it. Running guests are refused
// unless Force is set with a reason; planned reboots go through the start
// order (POST …/reboot), which shuts guests down in order.
type NodePowerInput struct {
	Action  string `json:"action"`
	Confirm string `json:"confirm"`
	Force   bool   `json:"force"`
	Reason  string `json:"reason"`
}

func (m *Module) nodePower(w http.ResponseWriter, r *http.Request) {
	c, inv, ok := m.nodeClient(w, r)
	if !ok {
		return
	}
	var in NodePowerInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, node := r.Context(), r.PathValue("id"), r.PathValue("node")
	if in.Action != "shutdown" && in.Action != "reboot" {
		platform.Error(w, 400, "Choose shutdown or reboot")
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if strings.TrimSpace(in.Confirm) != node {
		platform.Error(w, 400, "Type "+node+" to confirm")
		return
	}
	// The guests running now come from Proxmox, not the last poll.
	running, ha, err := liveNodeGuests(ctx, c, node)
	if err != nil {
		platform.Error(w, 502, "Could not read the guests on "+node+": "+clean(err.Error(), 300))
		return
	}
	if len(running) > 0 && !in.Force {
		platform.Error(w, 409, fmt.Sprintf("%d guests run on %s; plan a reboot under Start Order, which stops and starts them in order, or force it with a reason", len(running), node))
		return
	}
	if in.Force && len(in.Reason) < 10 {
		platform.Error(w, 400, "Write why (10 characters or more)")
		return
	}
	// The planned reboot's guards apply even when forced: the other nodes
	// online and out of maintenance, no other reboot or power change
	// queued or running, and the cluster quorate.
	if err := m.clusterGuards(ctx, c, cluster, node, inv); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if busy := m.nodeBusy(ctx, cluster, node); busy != "" {
		platform.Error(w, 409, busy)
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	if err := m.rebootGate(ctx, u, node, in.Reason); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	// Recorded as an operation, so other reboots and power changes see it.
	id := platform.ID()
	options := map[string]any{"reason": clean(in.Reason, 500), "running": running, "ha": ha, "force": in.Force}
	if _, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,options,status,requested_by,requested_by_id,created_at)
 SELECT $1,$2::uuid,$3::text,0,'node',$3::text,'node-power',$3::text,$4,'running',$5,$7,$6
 WHERE NOT EXISTS (SELECT 1 FROM proxmox_operations WHERE integration_id=$2::uuid AND action IN ('node-reboot','node-power') AND status IN ('approval','queued','running'))`,
		id, cluster, node, options, u.Username, m.now(), u.ID); err != nil {
		platform.Error(w, 500, "Could not record the change")
		return
	}
	var mine bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_operations WHERE id::text=$1)`, id).Scan(&mine)
	if !mine {
		platform.Error(w, 409, "A reboot or power change is already waiting or running in this cluster")
		return
	}
	err = c.Post(ctx, nodePath(r)+"/status", url.Values{"command": {in.Action}}, nil)
	status, evidence := "succeeded", in.Action+" sent to "+node
	if err != nil {
		status, evidence = "failed", clean(err.Error(), 500)
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_operations SET status=$2,evidence=$3,finished_at=$4 WHERE id::text=$1`, id, status, evidence, m.now())
	m.answer(w, r, "proxmox.node."+in.Action, cluster+"/"+node, err, map[string]any{"operation": id, "running": running, "ha": ha, "force": in.Force, "reason": clean(in.Reason, 500)}, nil)
}

// nodeBusy refuses a power change while this node's own reboot is waiting
// or running, or a power change in the cluster finished in the last 15
// minutes (the node may still be coming back).
func (m *Module) nodeBusy(ctx context.Context, cluster, node string) string {
	var target string
	_ = m.DB.QueryRow(ctx, `SELECT target FROM proxmox_operations WHERE integration_id::text=$1 AND (action IN ('node-reboot','node-power') AND status IN ('approval','queued','running')
 OR action='node-power' AND status='succeeded' AND finished_at>$2) LIMIT 1`, cluster, m.now().Add(-15*time.Minute)).Scan(&target)
	if target != "" {
		return "A reboot or power change of " + target + " is waiting, running or just finished: change one node at a time"
	}
	return ""
}

// liveNodeGuests reads the guests running on a node now, and which of them
// High Availability manages.
func liveNodeGuests(ctx context.Context, c *Client, node string) (running, ha []int, err error) {
	running, ha = []int{}, []int{}
	managed := map[int]bool{}
	var resources []struct {
		SID string `json:"sid"`
	}
	if err := c.Get(ctx, "/cluster/ha/resources", &resources); err != nil {
		return nil, nil, errors.New("could not read High Availability: " + err.Error())
	}
	for _, res := range resources {
		if kind, id, ok := strings.Cut(res.SID, ":"); ok && (kind == "vm" || kind == "ct") {
			if n, err := strconv.Atoi(id); err == nil {
				managed[n] = true
			}
		}
	}
	for _, kind := range []string{"qemu", "lxc"} {
		var list []struct {
			VMID   number `json:"vmid"`
			Status string `json:"status"`
		}
		if err := c.Get(ctx, "/nodes/"+url.PathEscape(node)+"/"+kind, &list); err != nil {
			return nil, nil, err
		}
		for _, g := range list {
			if g.Status == "running" {
				running = append(running, int(g.VMID))
				if managed[int(g.VMID)] {
					ha = append(ha, int(g.VMID))
				}
			}
		}
	}
	slices.Sort(running)
	slices.Sort(ha)
	return running, ha, nil
}
