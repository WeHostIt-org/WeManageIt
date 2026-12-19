package proxmox

// Cluster administration: HA groups and resources, replication jobs,
// pools, resource mappings, datacenter options and join information.

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

func (m *Module) registerClusterAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/cluster-admin", m.clusterAdmin)
	mux.HandleFunc("POST /api/proxmox/{id}/cluster-admin/{kind}", m.clusterAdd)
	mux.HandleFunc("DELETE /api/proxmox/{id}/cluster-admin/{kind}/{name}", m.clusterRemove)
	mux.HandleFunc("PUT /api/proxmox/{id}/cluster-admin/options", m.clusterOptions)
}

// ClusterAdmin is the cluster's HA, replication, pools, mappings,
// datacenter options and join information.
type ClusterAdmin struct {
	HAGroups    []map[string]any `json:"haGroups"`
	HAResources []map[string]any `json:"haResources"`
	Replication []map[string]any `json:"replication"`
	Pools       []map[string]any `json:"pools"`
	Mappings    []map[string]any `json:"mappings"`
	Options     map[string]any   `json:"options"`
	Join        map[string]any   `json:"join"`
}

var (
	haSID       = regexp.MustCompile(`^(vm|ct):[1-9][0-9]{2,8}$`)
	haGroupName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
	replID      = regexp.MustCompile(`^[1-9][0-9]{2,8}-[0-9]{1,3}$`)
	rateLimit   = regexp.MustCompile(`^[0-9]{1,5}(\.[0-9]{1,2})?$`)
	// clusterOptionKeys may be changed here; the rest stay in Proxmox.
	clusterOptionKeys = []string{"keyboard", "language", "console", "email_from", "http_proxy", "mac_prefix", "max_workers", "migration", "ha", "tag-style", "next-id", "description"}
)

func (m *Module) clusterAdmin(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	out := ClusterAdmin{Options: map[string]any{}, Join: map[string]any{}}
	var groups, res, repl, pools, pci, usb []map[string]any
	_ = c.Get(ctx, "/cluster/ha/groups", &groups)
	_ = c.Get(ctx, "/cluster/ha/resources", &res)
	_ = c.Get(ctx, "/cluster/replication", &repl)
	_ = c.Get(ctx, "/pools", &pools)
	_ = c.Get(ctx, "/cluster/mapping/pci", &pci)
	_ = c.Get(ctx, "/cluster/mapping/usb", &usb)
	out.HAGroups = pickKeys(groups, "group", "nodes", "restricted", "nofailback", "comment")
	out.HAResources = pickKeys(res, "sid", "group", "state", "max_restart", "max_relocate", "comment")
	out.Replication = pickKeys(repl, "id", "guest", "target", "schedule", "rate", "disable", "comment")
	out.Pools = pickKeys(pools, "poolid", "comment")
	for _, x := range pickKeys(pci, "id", "description") {
		x["kind"] = "pci"
		out.Mappings = append(out.Mappings, x)
	}
	for _, x := range pickKeys(usb, "id", "description") {
		x["kind"] = "usb"
		out.Mappings = append(out.Mappings, x)
	}
	if out.Mappings == nil {
		out.Mappings = []map[string]any{}
	}
	var opts map[string]any
	if c.Get(ctx, "/cluster/options", &opts) == nil {
		for _, k := range clusterOptionKeys {
			if v, ok := opts[k]; ok && v != nil {
				out.Options[k] = shownOption(k, v)
			}
		}
	}
	// Join information names the nodes and their addresses and
	// fingerprints; there is no secret in it.
	var join struct {
		Nodelist []map[string]any `json:"nodelist"`
		Totem    map[string]any   `json:"totem"`
	}
	if c.Get(ctx, "/cluster/config/join", &join) == nil {
		out.Join["nodes"] = pickKeys(join.Nodelist, "name", "pve_addr", "pve_fp", "ring0_addr", "quorum_votes")
		if join.Totem != nil {
			out.Join["clusterName"] = clean(fmt.Sprint(join.Totem["cluster_name"]), 100)
		}
	}
	platform.JSON(w, 200, out)
}

// ClusterItem adds an HA group or resource, a replication job or a pool.
type ClusterItem struct {
	Name     string   `json:"name"`
	Nodes    []string `json:"nodes"`
	Group    string   `json:"group"`
	State    string   `json:"state"`
	Target   string   `json:"target"`
	Schedule string   `json:"schedule"`
	Rate     string   `json:"rate"`
	Comment  string   `json:"comment"`
}

func (m *Module) clusterAdd(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in ClusterItem
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster, kind := r.Context(), r.PathValue("id"), r.PathValue("kind")
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		platform.Error(w, 409, "Discover the cluster first")
		return
	}
	if strings.ContainsAny(in.Comment, "\r\n\x00") || len(in.Comment) > 200 {
		platform.Error(w, 400, "Keep the comment to one line")
		return
	}
	isNode := func(n string) bool { return slices.ContainsFunc(inv.Nodes, func(x Node) bool { return x.Name == n }) }
	f := url.Values{}
	if in.Comment != "" {
		f.Set("comment", in.Comment)
	}
	var path string
	switch kind {
	case "ha-group":
		if !haGroupName.MatchString(in.Name) || len(in.Nodes) == 0 {
			platform.Error(w, 400, "Name the group and choose its nodes")
			return
		}
		for _, n := range in.Nodes {
			name, _, _ := strings.Cut(n, ":") // node:priority
			if !isNode(name) {
				platform.Error(w, 400, n+" is not a node of the cluster")
				return
			}
		}
		path = "/cluster/ha/groups"
		f.Set("group", in.Name)
		f.Set("nodes", strings.Join(in.Nodes, ","))
	case "ha-resource":
		if !haSID.MatchString(in.Name) {
			platform.Error(w, 400, "Give the guest as vm:100 or ct:101")
			return
		}
		id, _ := strconv.Atoi(strings.SplitN(in.Name, ":", 2)[1])
		if !slices.ContainsFunc(inv.Guests, func(g Guest) bool { return g.VMID == id }) {
			platform.Error(w, 400, "That guest is not in the cluster")
			return
		}
		if in.Group != "" && !haGroupName.MatchString(in.Group) || in.State != "" && !slices.Contains([]string{"started", "stopped", "ignored", "disabled"}, in.State) {
			platform.Error(w, 400, "Choose a group and a state (started, stopped, ignored or disabled)")
			return
		}
		path = "/cluster/ha/resources"
		f.Set("sid", in.Name)
		if in.Group != "" {
			f.Set("group", in.Group)
		}
		if in.State != "" {
			f.Set("state", in.State)
		}
	case "replication":
		if !replID.MatchString(in.Name) || !isNode(in.Target) {
			platform.Error(w, 400, "Name the job as <guest>-<number> (100-0) and choose the target node")
			return
		}
		if in.Schedule != "" && !calendarSpec.MatchString(in.Schedule) || in.Rate != "" && !rateLimit.MatchString(in.Rate) {
			platform.Error(w, 400, "Give the schedule in Proxmox's calendar form and the rate in MB/s")
			return
		}
		path = "/cluster/replication"
		f.Set("id", in.Name)
		f.Set("type", "local")
		f.Set("target", in.Target)
		if in.Schedule != "" {
			f.Set("schedule", in.Schedule)
		}
		if in.Rate != "" {
			f.Set("rate", in.Rate)
		}
	case "pool":
		if !poolName.MatchString(in.Name) {
			platform.Error(w, 400, "Name the pool with letters, digits, -, _ and .")
			return
		}
		path = "/pools"
		f.Set("poolid", in.Name)
	default:
		platform.Error(w, 404, "Not found")
		return
	}
	if !m.guarded(w, r, "proxmox.cluster."+kind, "Add "+kind+" "+in.Name, "", "", false) {
		return
	}
	err = c.Post(ctx, path, f, nil)
	m.answer(w, r, "proxmox.cluster."+kind+".add", cluster+"/"+in.Name, err, nil, nil)
}

func (m *Module) clusterRemove(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	kind, name := r.PathValue("kind"), r.PathValue("name")
	var path string
	switch {
	case kind == "ha-group" && haGroupName.MatchString(name):
		path = "/cluster/ha/groups/" + url.PathEscape(name)
	case kind == "ha-resource" && haSID.MatchString(name):
		path = "/cluster/ha/resources/" + url.PathEscape(name)
	case kind == "replication" && replID.MatchString(name):
		path = "/cluster/replication/" + url.PathEscape(name)
	case kind == "pool" && poolName.MatchString(name):
		path = "/pools/" + url.PathEscape(name)
	default:
		platform.Error(w, 404, "Not found")
		return
	}
	if !m.guarded(w, r, "proxmox.cluster."+kind, "Remove "+kind+" "+name, name, in.Confirm, true) {
		return
	}
	err := c.Delete(r.Context(), path, nil)
	m.answer(w, r, "proxmox.cluster."+kind+".remove", r.PathValue("id")+"/"+name, err, nil, nil)
}

// clusterOptionChecks validate each datacenter option the form changes.
var clusterOptionChecks = map[string]*regexp.Regexp{
	"keyboard":    regexp.MustCompile(`^[a-z]{2}(-[a-z]{2,3})?$`),
	"language":    regexp.MustCompile(`^[a-z]{2}(_[A-Za-z]{2,4})?$`),
	"console":     regexp.MustCompile(`^(applet|vv|html5|xtermjs)$`),
	"email_from":  regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}$`),
	"http_proxy":  regexp.MustCompile(`^https?://[A-Za-z0-9.-]{1,190}(:[0-9]{1,5})?/?$`),
	"mac_prefix":  regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){0,2}$`),
	"max_workers": regexp.MustCompile(`^([1-9]|[1-5][0-9]|6[0-4])$`),
	"migration":   regexp.MustCompile(`^type=(secure|insecure)(,network=[0-9a-fA-F.:]{2,45}/[0-9]{1,3})?$`),
	"ha":          regexp.MustCompile(`^shutdown_policy=(freeze|failover|conditional|migrate)$`),
	"tag-style":   regexp.MustCompile(`^[A-Za-z0-9=,;:_.#-]{0,300}$`),
	"next-id":     regexp.MustCompile(`^lower=[1-9][0-9]{2,8}(,upper=[1-9][0-9]{2,9})?$`),
	"description": regexp.MustCompile(`^[^\x00-\x1f\x7f]{0,300}$`),
}

// shownOption is a datacenter option as answered: credentials in the
// proxy address never leave Core.
func shownOption(k string, v any) string {
	s := clean(fmt.Sprint(v), 300)
	if k == "http_proxy" {
		if u, err := url.Parse(s); err == nil && u.User != nil {
			u.User = nil
			return u.String()
		}
	}
	return s
}

func (m *Module) clusterOptions(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in map[string]string
	if !platform.Decode(w, r, &in) {
		return
	}
	confirm := in["confirm"]
	delete(in, "confirm")
	f, del := url.Values{}, []string{}
	for k, v := range in {
		check, known := clusterOptionChecks[k]
		if !known || !slices.Contains(clusterOptionKeys, k) {
			platform.Error(w, 400, k+" cannot be changed here")
			return
		}
		v = strings.TrimSpace(v)
		if v == "" {
			del = append(del, k)
			continue
		}
		if !check.MatchString(v) {
			platform.Error(w, 400, k+" is not a valid value: see the Proxmox datacenter options")
			return
		}
		f.Set(k, v)
	}
	if len(f) == 0 && len(del) == 0 {
		platform.Error(w, 400, "Change at least one option")
		return
	}
	if len(del) > 0 {
		slices.Sort(del)
		f.Set("delete", strings.Join(del, ","))
	}
	// Unencrypted migration sends guest memory in the clear: it needs the
	// cluster's name typed.
	want := ""
	if strings.HasPrefix(f.Get("migration"), "type=insecure") {
		_ = m.DB.QueryRow(r.Context(), `SELECT name FROM proxmox_integrations WHERE id::text=$1`, r.PathValue("id")).Scan(&want)
		want = firstNonEmpty(want, r.PathValue("id"))
	}
	if !m.guarded(w, r, "proxmox.cluster.options", "Change datacenter options", want, confirm, true) {
		return
	}
	err := c.Put(r.Context(), "/cluster/options", f, nil)
	m.answer(w, r, "proxmox.cluster.options", r.PathValue("id"), err, map[string]any{"keys": keysOf(f), "removed": del}, nil)
}
