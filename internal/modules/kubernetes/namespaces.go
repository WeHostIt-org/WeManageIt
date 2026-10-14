package kubernetes

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Namespaces: creating and deleting them, who may use them, and their
// resource quotas and default container limits. WeManageIt keeps one
// ResourceQuota (wemanageit-quota) and one LimitRange (wemanageit-limits)
// per namespace; quotas set by other means are shown and counted too.

const (
	quotaName  = "wemanageit-quota"
	limitsName = "wemanageit-limits"
)

// systemNamespaces cannot be deleted from WeManageIt.
var systemNamespaces = []string{"default", "kube-system", "kube-public", "kube-node-lease"}

var quantity = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(m|k|Ki|M|Mi|G|Gi|T|Ti|P|Pi|E|Ei)?$`)

// Quota limits what a namespace may use in total. Empty fields are not
// limited.
type Quota struct {
	CPU          string `json:"cpu"`
	Memory       string `json:"memory"`
	LimitsCPU    string `json:"limitsCpu"`
	LimitsMemory string `json:"limitsMemory"`
	Storage      string `json:"storage"`
	Pods         int    `json:"pods"`
	Services     int    `json:"services"`
	Claims       int    `json:"claims"`
}

// Defaults are the requests and limits containers get when their
// manifest names none, and the most one container may ask for.
type Defaults struct {
	RequestCPU    string `json:"requestCpu"`
	RequestMemory string `json:"requestMemory"`
	LimitCPU      string `json:"limitCpu"`
	LimitMemory   string `json:"limitMemory"`
	MaxCPU        string `json:"maxCpu"`
	MaxMemory     string `json:"maxMemory"`
}

func (q Quota) empty() bool    { return q == Quota{} }
func (d Defaults) empty() bool { return d == Defaults{} }

// QuotaUse is one quota's hard limits and current use, by resource name.
type QuotaUse struct {
	Name string            `json:"name"`
	Hard map[string]string `json:"hard"`
	Used map[string]string `json:"used"`
}

type NamespaceAccess struct {
	Entry string `json:"entry"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	Group bool   `json:"group"`
}

// NamespaceRow is a namespace with its quota, limits and who may use it.
type NamespaceRow struct {
	Name     string            `json:"name"`
	Phase    string            `json:"phase"`
	Labels   map[string]string `json:"labels"`
	Created  time.Time         `json:"created"`
	System   bool              `json:"system"`
	Quota    *Quota            `json:"quota"`
	Defaults *Defaults         `json:"defaults"`
	Quotas   []QuotaUse        `json:"quotas"`
	Access   []NamespaceAccess `json:"access"`
	// Verbs are what the reader may do here.
	Verbs []string `json:"verbs"`
}

// Capacity compares what quotas promise with what the nodes offer.
type Capacity struct {
	CPU         float64 `json:"cpu"`
	Memory      int64   `json:"memory"`
	QuotaCPU    float64 `json:"quotaCpu"`
	QuotaMemory int64   `json:"quotaMemory"`
	// Unbounded counts namespaces without a CPU or memory quota.
	Unbounded int `json:"unbounded"`
	// Limit is the allowed ratio of quotas to capacity; 0 is no limit.
	Limit float64 `json:"limit"`
}

type NamespaceList struct {
	Namespaces []NamespaceRow `json:"namespaces"`
	Capacity   *Capacity      `json:"capacity"`
	ReadAt     time.Time      `json:"readAt"`
}

func quotaObject(ns string, q Quota) map[string]any {
	hard := map[string]any{}
	set := func(k, v string) {
		if v != "" {
			hard[k] = v
		}
	}
	set("requests.cpu", q.CPU)
	set("requests.memory", q.Memory)
	set("limits.cpu", q.LimitsCPU)
	set("limits.memory", q.LimitsMemory)
	set("requests.storage", q.Storage)
	for k, v := range map[string]int{"pods": q.Pods, "services": q.Services, "persistentvolumeclaims": q.Claims} {
		if v > 0 {
			hard[k] = strconv.Itoa(v)
		}
	}
	return map[string]any{"apiVersion": "v1", "kind": "ResourceQuota", "metadata": map[string]any{"name": quotaName, "namespace": ns, "labels": map[string]any{managedLabel: managedValue}},
		"spec": map[string]any{"hard": hard}}
}

func limitsObject(ns string, d Defaults) map[string]any {
	limit := map[string]any{"type": "Container"}
	group := func(key string, pairs ...string) {
		m := map[string]any{}
		for i := 0; i < len(pairs); i += 2 {
			if pairs[i+1] != "" {
				m[pairs[i]] = pairs[i+1]
			}
		}
		if len(m) > 0 {
			limit[key] = m
		}
	}
	group("defaultRequest", "cpu", d.RequestCPU, "memory", d.RequestMemory)
	group("default", "cpu", d.LimitCPU, "memory", d.LimitMemory)
	group("max", "cpu", d.MaxCPU, "memory", d.MaxMemory)
	return map[string]any{"apiVersion": "v1", "kind": "LimitRange", "metadata": map[string]any{"name": limitsName, "namespace": ns, "labels": map[string]any{managedLabel: managedValue}},
		"spec": map[string]any{"limits": []any{limit}}}
}

func validQuantities(values map[string]string) error {
	for k, v := range values {
		if v != "" && !quantity.MatchString(v) {
			return fmt.Errorf("%s %q is not a Kubernetes quantity such as 500m, 2 or 4Gi", k, v)
		}
	}
	return nil
}

func (q Quota) validate() error {
	if q.Pods < 0 || q.Services < 0 || q.Claims < 0 || q.Pods > 100000 || q.Services > 100000 || q.Claims > 100000 {
		return fmt.Errorf("Counts are between 0 and 100000")
	}
	return validQuantities(map[string]string{"CPU": q.CPU, "Memory": q.Memory, "CPU limit": q.LimitsCPU, "Memory limit": q.LimitsMemory, "Storage": q.Storage})
}

func (d Defaults) validate() error {
	if err := validQuantities(map[string]string{"Default CPU request": d.RequestCPU, "Default memory request": d.RequestMemory, "Default CPU limit": d.LimitCPU,
		"Default memory limit": d.LimitMemory, "Largest CPU": d.MaxCPU, "Largest memory": d.MaxMemory}); err != nil {
		return err
	}
	for _, p := range [][3]string{{d.RequestCPU, d.LimitCPU, "CPU"}, {d.LimitCPU, d.MaxCPU, "CPU"}, {d.RequestMemory, d.LimitMemory, "memory"}, {d.LimitMemory, d.MaxMemory, "memory"}} {
		if p[0] != "" && p[1] != "" && amount(p[0]) > amount(p[1]) {
			return fmt.Errorf("The default %s request must not exceed its limit, nor the limit the largest", p[2])
		}
	}
	return nil
}

// amount compares quantities: CPU in cores, everything else in bytes.
func amount(q string) float64 {
	if strings.HasSuffix(q, "m") {
		return cpu(q)
	}
	return float64(bytes(q))
}

// fromHard reads a quota written by WeManageIt back into the form.
func fromHard(hard map[string]string) Quota {
	n := func(k string) int { v, _ := strconv.Atoi(hard[k]); return v }
	return Quota{CPU: firstOf(hard["requests.cpu"], hard["cpu"]), Memory: firstOf(hard["requests.memory"], hard["memory"]), LimitsCPU: hard["limits.cpu"],
		LimitsMemory: hard["limits.memory"], Storage: hard["requests.storage"], Pods: n("pods"), Services: n("services"), Claims: n("persistentvolumeclaims")}
}

type apiQuota struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		Hard map[string]string `json:"hard"`
	} `json:"spec"`
	Status struct {
		Hard map[string]string `json:"hard"`
		Used map[string]string `json:"used"`
	} `json:"status"`
}

type apiLimitRange struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		Limits []struct {
			Type           string            `json:"type"`
			Default        map[string]string `json:"default"`
			DefaultRequest map[string]string `json:"defaultRequest"`
			Max            map[string]string `json:"max"`
		} `json:"limits"`
	} `json:"spec"`
}

// ReadNamespaces lists namespaces with quotas, limits and access.
func (m *Module) ReadNamespaces(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access) (NamespaceList, error) {
	out := NamespaceList{Namespaces: []NamespaceRow{}, ReadAt: time.Now().UTC()}
	var list struct {
		Items []struct {
			Metadata meta `json:"metadata"`
			Status   struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/namespaces", &list); err != nil {
		return out, err
	}
	quotas := map[string][]apiQuota{}
	var ql struct {
		Items []apiQuota `json:"items"`
	}
	quotasRead := true
	if _, err := m.get(ctx, e, c, "/api/v1/resourcequotas", &ql); err != nil {
		quotasRead = false
	}
	for _, q := range ql.Items {
		quotas[q.Metadata.Namespace] = append(quotas[q.Metadata.Namespace], q)
	}
	limits := map[string]apiLimitRange{}
	var ll struct {
		Items []apiLimitRange `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/limitranges", &ll); err == nil {
		for _, l := range ll.Items {
			if l.Metadata.Name == limitsName {
				limits[l.Metadata.Namespace] = l
			}
		}
	}
	access := map[string][]NamespaceAccess{}
	for _, en := range m.entries(ctx, e.ID) {
		for _, ns := range en.Namespaces {
			access[ns] = append(access[ns], NamespaceAccess{Entry: en.ID, Name: en.Name, Role: en.Role, Group: strings.HasPrefix(en.Principal, "group:")})
		}
	}
	for _, n := range list.Items {
		if !a.Can(VerbRead, n.Metadata.Name) {
			continue
		}
		row := NamespaceRow{Name: n.Metadata.Name, Phase: n.Status.Phase, Labels: n.Metadata.Labels, Created: n.Metadata.CreationTimestamp,
			System: slices.Contains(systemNamespaces, n.Metadata.Name), Quotas: []QuotaUse{}, Access: access[n.Metadata.Name], Verbs: []string{}}
		if row.Labels == nil {
			row.Labels = map[string]string{}
		}
		if row.Access == nil {
			row.Access = []NamespaceAccess{}
		}
		for _, v := range []string{VerbRead, VerbLogs, VerbExec, VerbOperate, VerbDeploy, VerbSecrets, VerbManage} {
			if a.Can(v, row.Name) {
				row.Verbs = append(row.Verbs, v)
			}
		}
		for _, q := range quotas[row.Name] {
			use := QuotaUse{Name: q.Metadata.Name, Hard: q.Status.Hard, Used: q.Status.Used}
			if use.Hard == nil {
				use.Hard = q.Spec.Hard
			}
			if use.Used == nil {
				use.Used = map[string]string{}
			}
			row.Quotas = append(row.Quotas, use)
			if q.Metadata.Name == quotaName {
				qq := fromHard(q.Spec.Hard)
				row.Quota = &qq
			}
		}
		if l, ok := limits[row.Name]; ok {
			d := Defaults{}
			for _, lim := range l.Spec.Limits {
				if lim.Type == "Container" {
					d = Defaults{RequestCPU: lim.DefaultRequest["cpu"], RequestMemory: lim.DefaultRequest["memory"], LimitCPU: lim.Default["cpu"],
						LimitMemory: lim.Default["memory"], MaxCPU: lim.Max["cpu"], MaxMemory: lim.Max["memory"]}
				}
			}
			row.Defaults = &d
		}
		out.Namespaces = append(out.Namespaces, row)
	}
	sort.Slice(out.Namespaces, func(i, j int) bool { return out.Namespaces[i].Name < out.Namespaces[j].Name })
	if quotasRead && a.Can(VerbRead, "") {
		if capacity, err := m.capacity(ctx, e, c, ql.Items, "", nil); err == nil {
			capacity.Limit = a.Settings.OvercommitLimit
			out.Capacity = &capacity
		}
	}
	return out, nil
}

// capacity adds up node allocatable resources and the CPU and memory
// requests every quota allows; replace swaps one namespace's
// WeManageIt quota for a proposed one.
func (m *Module) capacity(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, quotas []apiQuota, ns string, replace *Quota) (Capacity, error) {
	out := Capacity{}
	var nodes struct {
		Items []struct {
			Status struct {
				Capacity    map[string]string `json:"capacity"`
				Allocatable map[string]string `json:"allocatable"`
			} `json:"status"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/nodes", &nodes); err != nil {
		return out, err
	}
	for _, n := range nodes.Items {
		alloc := n.Status.Allocatable
		if len(alloc) == 0 {
			alloc = n.Status.Capacity
		}
		out.CPU += cpu(alloc["cpu"])
		out.Memory += bytes(alloc["memory"])
	}
	var namespaces struct {
		Items []struct {
			Metadata struct{ Name string } `json:"metadata"`
		} `json:"items"`
	}
	_, _ = m.get(ctx, e, c, "/api/v1/namespaces", &namespaces)
	bounded := map[string]bool{}
	for _, q := range quotas {
		hard := q.Spec.Hard
		if q.Metadata.Namespace == ns && q.Metadata.Name == quotaName && replace != nil {
			continue
		}
		cp, mem := firstOf(hard["requests.cpu"], hard["cpu"]), firstOf(hard["requests.memory"], hard["memory"])
		out.QuotaCPU += cpu(cp)
		out.QuotaMemory += bytes(mem)
		if cp != "" && mem != "" {
			bounded[q.Metadata.Namespace] = true
		}
	}
	if replace != nil {
		out.QuotaCPU += cpu(replace.CPU)
		out.QuotaMemory += bytes(replace.Memory)
		if replace.CPU != "" && replace.Memory != "" {
			bounded[ns] = true
		}
	}
	for _, n := range namespaces.Items {
		if !bounded[n.Metadata.Name] && !slices.Contains(systemNamespaces, n.Metadata.Name) {
			out.Unbounded++
		}
	}
	out.QuotaCPU = math.Round(out.QuotaCPU*1000) / 1000
	return out, nil
}

// checkOvercommit refuses a quota that would take the cluster's quotas
// past its overcommit limit.
func (m *Module) checkOvercommit(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, s ClusterSettings, ns string, q Quota) error {
	if s.OvercommitLimit <= 0 || (q.CPU == "" && q.Memory == "") {
		return nil
	}
	var ql struct {
		Items []apiQuota `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/resourcequotas", &ql); err != nil {
		return fmt.Errorf("Could not read the cluster's quotas to check the overcommit limit: %w", err)
	}
	capacity, err := m.capacity(ctx, e, c, ql.Items, ns, &q)
	if err != nil {
		return err
	}
	pct := func(v float64) string { return strconv.Itoa(int(math.Round(v*100))) + "%" }
	if capacity.CPU > 0 && capacity.QuotaCPU > capacity.CPU*s.OvercommitLimit {
		return fmt.Errorf("Quotas would promise %.2f CPUs, %s of the %.2f the nodes offer; the overcommit limit is %s", capacity.QuotaCPU, pct(capacity.QuotaCPU/capacity.CPU), capacity.CPU, pct(s.OvercommitLimit))
	}
	if capacity.Memory > 0 && float64(capacity.QuotaMemory) > float64(capacity.Memory)*s.OvercommitLimit {
		return fmt.Errorf("Quotas would promise %s of memory, %s of the %s the nodes offer; the overcommit limit is %s", human(capacity.QuotaMemory), pct(float64(capacity.QuotaMemory)/float64(capacity.Memory)), human(capacity.Memory), pct(s.OvercommitLimit))
	}
	return nil
}

func human(n int64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " " + units[i]
}

func (m *Module) listNamespaces(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	out, err := m.ReadNamespaces(r.Context(), e, c, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// NamespaceInput creates a namespace with its quota, defaults and access.
type NamespaceInput struct {
	Name     string            `json:"name"`
	Labels   map[string]string `json:"labels"`
	Quota    Quota             `json:"quota"`
	Defaults Defaults          `json:"defaults"`
	Access   []struct {
		Principal string `json:"principal"`
		Role      string `json:"role"`
	} `json:"access"`
}

var labelKey = regexp.MustCompile(`^([a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?/)?[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)
var labelValue = regexp.MustCompile(`^([A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?)?$`)

func validLabels(labels map[string]string) error {
	if len(labels) > 50 {
		return fmt.Errorf("At most 50 labels")
	}
	for k, v := range labels {
		if !labelKey.MatchString(k) || !labelValue.MatchString(v) {
			return fmt.Errorf("Label %s=%s is not a valid Kubernetes label", k, v)
		}
	}
	return nil
}

func (m *Module) createNamespace(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbManage, "")
	if !ok {
		return
	}
	var in NamespaceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !dnsLabel.MatchString(in.Name) {
		platform.Error(w, 400, "A namespace name is lower-case letters, digits and dashes, up to 63 characters")
		return
	}
	if err := validLabels(in.Labels); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := in.Quota.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := in.Defaults.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, acc := range in.Access {
		if roleRank(acc.Role) == 0 || acc.Role == "admin" || !m.principalExists(r.Context(), acc.Principal) {
			platform.Error(w, 400, "Access names an existing person or group and a helpdesk, operator or user role")
			return
		}
	}
	if err := m.checkOvercommit(r.Context(), e, c, a.Settings, in.Name, in.Quota); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err := m.checkGovernance(r.Context(), a.Settings, in.Name, in.Labels); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	labels := map[string]any{managedLabel: managedValue}
	if level := a.Settings.PodSecurity; level != "" {
		labels[pssPrefix+"enforce"], labels[pssPrefix+"enforce-version"] = level, "latest"
	}
	for k, v := range in.Labels {
		labels[k] = v
	}
	k := &kube{m: m, e: e, c: c}
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": in.Name, "labels": labels}}
	var existing map[string]any
	if err := k.do(r.Context(), "GET", "/api/v1/namespaces/"+in.Name, nil, &existing); err == nil {
		platform.Error(w, 409, "Namespace "+in.Name+" already exists")
		return
	}
	if err := k.do(r.Context(), "POST", "/api/v1/namespaces", ns, nil); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	objects := []map[string]any{}
	if !in.Quota.empty() {
		objects = append(objects, quotaObject(in.Name, in.Quota))
	}
	if !in.Defaults.empty() {
		objects = append(objects, limitsObject(in.Name, in.Defaults))
	}
	if len(objects) > 0 {
		if err := m.Apply(r.Context(), e.ID, objects, io.Discard); err != nil {
			platform.Error(w, 502, "Created the namespace, but its quota or limits failed: "+err.Error())
			return
		}
	}
	for _, acc := range in.Access {
		_, _ = m.DB.Exec(r.Context(), `INSERT INTO kube_access(id,environment_id,principal,role,namespaces,created_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
			platform.ID(), e.ID, acc.Principal, acc.Role, []string{in.Name}, platform.CurrentUser(r).Username)
	}
	m.auditDetails(r, "kubernetes.namespace.create", e.ID, in)
	platform.JSON(w, 200, map[string]string{"name": in.Name, "problem": m.syncAfterChange(r, e.ID)})
}

func (m *Module) principalExists(ctx context.Context, principal string) bool {
	kind, id, _ := strings.Cut(principal, ":")
	var exists bool
	switch kind {
	case "user":
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1)`, id).Scan(&exists)
	case "group":
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1)`, id).Scan(&exists)
	}
	return exists
}

// auditDetails records an operation with its input.
func (m *Module) auditDetails(r *http.Request, action, resource string, details any) {
	entry := platform.Entry(r, action, resource, "success", details)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, entry)
}

// deleteNamespace deletes a namespace and everything in it, after the
// person types its name. System namespaces are refused.
func (m *Module) deleteNamespace(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	if slices.Contains(systemNamespaces, ns) {
		platform.Error(w, 400, ns+" is a system namespace and cannot be deleted here")
		return
	}
	if r.URL.Query().Get("confirm") != ns {
		platform.Error(w, 400, "Confirm by passing the namespace name as confirm")
		return
	}
	k := &kube{m: m, e: e, c: c}
	if err := k.do(r.Context(), "DELETE", "/api/v1/namespaces/"+ns, nil, nil); err != nil {
		if notFound(err) {
			platform.Error(w, 404, "Namespace not found")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	// Access entries lose the namespace; entries left with none go.
	held := []Entry{}
	for _, en := range m.entries(r.Context(), e.ID) {
		if slices.Contains(en.Namespaces, ns) {
			held = append(held, en)
		}
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE kube_access SET namespaces=array_remove(namespaces,$2) WHERE environment_id=$1 AND $2=ANY(namespaces)`, e.ID, ns)
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_access WHERE environment_id=$1 AND cardinality(namespaces)=0 AND id::text=ANY($2)`, e.ID, entryIDs(held))
	m.auditDetails(r, "kubernetes.namespace.delete", e.ID, map[string]string{"namespace": ns})
	platform.JSON(w, 200, map[string]any{"ok": true, "problem": m.syncAfterChange(r, e.ID)})
}

// LimitsInput replaces a namespace's quota and container defaults; empty
// ones are removed.
type LimitsInput struct {
	Quota    Quota    `json:"quota"`
	Defaults Defaults `json:"defaults"`
}

func (m *Module) saveLimits(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbManage, "")
	if !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	var in LimitsInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.Quota.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := in.Defaults.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if err := m.checkOvercommit(r.Context(), e, c, a.Settings, ns, in.Quota); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	k := &kube{m: m, e: e, c: c}
	if err := k.do(r.Context(), "GET", "/api/v1/namespaces/"+ns, nil, nil); err != nil {
		platform.Error(w, 404, "Namespace not found")
		return
	}
	apply := []map[string]any{}
	remove := []string{}
	if in.Quota.empty() {
		remove = append(remove, "/api/v1/namespaces/"+ns+"/resourcequotas/"+quotaName)
	} else {
		apply = append(apply, quotaObject(ns, in.Quota))
	}
	if in.Defaults.empty() {
		remove = append(remove, "/api/v1/namespaces/"+ns+"/limitranges/"+limitsName)
	} else {
		apply = append(apply, limitsObject(ns, in.Defaults))
	}
	if len(apply) > 0 {
		if err := m.Apply(r.Context(), e.ID, apply, io.Discard); err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
	}
	for _, p := range remove {
		if err := k.do(r.Context(), "DELETE", p, nil, nil); err != nil && !notFound(err) {
			platform.Error(w, 502, err.Error())
			return
		}
	}
	m.auditDetails(r, "kubernetes.namespace.limits", e.ID, map[string]any{"namespace": ns, "quota": in.Quota, "defaults": in.Defaults})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// AccessInput replaces who may use one namespace (cluster
// administrators and cluster-wide entries are not affected).
type AccessInput struct {
	Access []struct {
		Principal string `json:"principal"`
		Role      string `json:"role"`
	} `json:"access"`
}

// saveNamespaceAccess sets the namespace-limited entries naming ns.
func (m *Module) saveNamespaceAccess(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	var in AccessInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for _, acc := range in.Access {
		if roleRank(acc.Role) == 0 || acc.Role == "admin" || !m.principalExists(r.Context(), acc.Principal) {
			platform.Error(w, 400, "Access names an existing person or group and a helpdesk, operator or user role")
			return
		}
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save access")
		return
	}
	defer tx.Rollback(ctx)
	before := []Entry{}
	for _, en := range m.entries(ctx, e.ID) {
		if slices.Contains(en.Namespaces, ns) {
			before = append(before, en)
		}
	}
	// Take the namespace out of every limited entry, drop entries left
	// empty, then add one single-namespace entry per person or group.
	if _, err = tx.Exec(ctx, `UPDATE kube_access SET namespaces=array_remove(namespaces,$2) WHERE environment_id=$1 AND $2=ANY(namespaces)`, e.ID, ns); err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM kube_access WHERE environment_id=$1 AND cardinality(namespaces)=0 AND id::text=ANY($2)`, e.ID, entryIDs(before))
	}
	for _, acc := range in.Access {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO kube_access(id,environment_id,principal,role,namespaces,created_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING`,
				platform.ID(), e.ID, acc.Principal, acc.Role, []string{ns}, platform.CurrentUser(r).Username)
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "kubernetes.namespace.access", e.ID, "success", map[string]any{"namespace": ns, "entries": before}, in)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save access")
		return
	}
	platform.JSON(w, 200, map[string]any{"ok": true, "problem": m.syncAfterChange(r, e.ID)})
}

func entryIDs(entries []Entry) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}
