package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sort"
	"strings"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Storage: the cluster's storage classes and what each can do, the
// options a cluster administrator offers, claims with sizing and
// expansion, and attaching claims to workloads.

// StorageRule is what a cluster administrator allows for one class.
type StorageRule struct {
	// Disabled hides the class from people below cluster administrator.
	Disabled bool `json:"disabled"`
	// AccessModes the class supports; empty uses what WeManageIt knows of
	// its provisioner.
	AccessModes []string `json:"accessModes"`
	// MaxSize caps one claim's size for people below cluster administrator.
	MaxSize string `json:"maxSize"`
	// Capacity is the size of the storage behind the class, when known;
	// with an overcommit limit, claims past it are refused.
	Capacity string `json:"capacity"`
}

// StorageClass is a class with its capabilities and the rules for it.
type StorageClass struct {
	Name          string            `json:"name"`
	Provisioner   string            `json:"provisioner"`
	Default       bool              `json:"default"`
	Expansion     bool              `json:"expansion"`
	ReclaimPolicy string            `json:"reclaimPolicy"`
	BindingMode   string            `json:"bindingMode"`
	Parameters    map[string]string `json:"parameters"`
	AccessModes   []string          `json:"accessModes"`
	// ModesKnown is false when the access modes are a guess.
	ModesKnown bool   `json:"modesKnown"`
	Enabled    bool   `json:"enabled"`
	MaxSize    string `json:"maxSize,omitempty"`
	Capacity   string `json:"capacity,omitempty"`
	// Claimed adds up the requested size of every claim of the class.
	Claimed int64 `json:"claimed"`
}

var accessModes = []string{"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany", "ReadWriteOncePod"}

// provisionerModes are the access modes of well-known provisioners.
var provisionerModes = map[string][]string{
	"rancher.io/local-path":        {"ReadWriteOnce", "ReadWriteOncePod"},
	"kubernetes.io/no-provisioner": {"ReadWriteOnce", "ReadWriteOncePod"},
	"ebs.csi.aws.com":              {"ReadWriteOnce", "ReadWriteOncePod"},
	"kubernetes.io/aws-ebs":        {"ReadWriteOnce"},
	"pd.csi.storage.gke.io":        {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteOncePod"},
	"kubernetes.io/gce-pd":         {"ReadWriteOnce", "ReadOnlyMany"},
	"disk.csi.azure.com":           {"ReadWriteOnce", "ReadWriteOncePod"},
	"file.csi.azure.com":           {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany"},
	"efs.csi.aws.com":              {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany"},
	"filestore.csi.storage.gke.io": {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany"},
	"driver.longhorn.io":           {"ReadWriteOnce", "ReadWriteMany", "ReadWriteOncePod"},
	"nfs.csi.k8s.io":               {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany"},
	"cephfs.csi.ceph.com":          {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteMany"},
	"rbd.csi.ceph.com":             {"ReadWriteOnce", "ReadOnlyMany", "ReadWriteOncePod"},
	"csi.vsphere.vmware.com":       {"ReadWriteOnce", "ReadWriteMany"},
	"openebs.io/local":             {"ReadWriteOnce"},
	"topolvm.io":                   {"ReadWriteOnce", "ReadWriteOncePod"},
}

// readClasses lists storage classes with rules and claimed sizes.
func (m *Module) readClasses(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, s ClusterSettings) ([]StorageClass, error) {
	var list struct {
		Items []struct {
			Metadata             meta              `json:"metadata"`
			Provisioner          string            `json:"provisioner"`
			Parameters           map[string]string `json:"parameters"`
			ReclaimPolicy        string            `json:"reclaimPolicy"`
			VolumeBindingMode    string            `json:"volumeBindingMode"`
			AllowVolumeExpansion bool              `json:"allowVolumeExpansion"`
		} `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/storage.k8s.io/v1/storageclasses", &list); err != nil {
		return nil, err
	}
	claimed := map[string]int64{}
	var claims struct {
		Items []apiClaim `json:"items"`
	}
	def := ""
	out := []StorageClass{}
	for _, i := range list.Items {
		sc := StorageClass{Name: i.Metadata.Name, Provisioner: i.Provisioner, Default: i.Metadata.Annotations["storageclass.kubernetes.io/is-default-class"] == "true",
			Expansion: i.AllowVolumeExpansion, ReclaimPolicy: firstOf(i.ReclaimPolicy, "Delete"), BindingMode: firstOf(i.VolumeBindingMode, "Immediate"), Parameters: i.Parameters}
		if sc.Parameters == nil {
			sc.Parameters = map[string]string{}
		}
		if sc.Default {
			def = sc.Name
		}
		rule := s.StorageClasses[sc.Name]
		sc.Enabled, sc.MaxSize, sc.Capacity = !rule.Disabled, rule.MaxSize, rule.Capacity
		switch {
		case len(rule.AccessModes) > 0:
			sc.AccessModes, sc.ModesKnown = rule.AccessModes, true
		case i.Metadata.Annotations["wemanageit.io/access-modes"] != "":
			sc.AccessModes, sc.ModesKnown = strings.Split(i.Metadata.Annotations["wemanageit.io/access-modes"], ","), true
		case provisionerModes[i.Provisioner] != nil:
			sc.AccessModes, sc.ModesKnown = provisionerModes[i.Provisioner], true
		default:
			sc.AccessModes = []string{"ReadWriteOnce"}
		}
		out = append(out, sc)
	}
	if _, err := m.get(ctx, e, c, "/api/v1/persistentvolumeclaims", &claims); err == nil {
		for _, cl := range claims.Items {
			claimed[firstOf(cl.Spec.StorageClassName, def)] += bytes(cl.Spec.Resources.Requests["storage"])
		}
	}
	for i := range out {
		out[i].Claimed = claimed[out[i].Name]
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

type apiClaim struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		StorageClassName string   `json:"storageClassName"`
		AccessModes      []string `json:"accessModes"`
		Resources        struct {
			Requests map[string]string `json:"requests"`
		} `json:"resources"`
	} `json:"spec"`
}

func (m *Module) listStorageClasses(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	out, err := m.readClasses(r.Context(), e, c, a.Settings)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if !a.Can(VerbManage, "") {
		// Others see only the classes they may use.
		out = slices.DeleteFunc(out, func(sc StorageClass) bool { return !sc.Enabled })
	}
	platform.JSON(w, 200, out)
}

// claimSpecs finds the claims objects ask for: PVCs and StatefulSet
// volume claim templates.
func claimSpecs(o map[string]any) []map[string]any {
	_, kind, _, _ := identity(o)
	switch kind {
	case "PersistentVolumeClaim":
		return []map[string]any{o}
	case "StatefulSet":
		out := []map[string]any{}
		for _, t := range list(obj(o["spec"])["volumeClaimTemplates"]) {
			out = append(out, obj(t))
		}
		return out
	}
	return nil
}

// storageRules checks claims against the classes' capabilities and the
// cluster's storage rules.
func (m *Module) storageRules(ctx context.Context, env string, a Access, objects []map[string]any) error {
	var classes []StorageClass
	var e environments.Environment
	var c *environments.TLSCredentials
	load := func() error {
		if classes != nil {
			return nil
		}
		var err error
		if e, c, err = m.Environments.Get(ctx, env); err != nil {
			return err
		}
		classes, err = m.readClasses(ctx, e, c, a.Settings)
		return err
	}
	for _, o := range objects {
		ns := objectNamespace(o)
		admin := a.Can(VerbManage, ns)
		for _, claim := range claimSpecs(o) {
			name := str(obj(claim["metadata"])["name"])
			spec := obj(claim["spec"])
			if spec == nil {
				continue
			}
			if err := load(); err != nil {
				return fmt.Errorf("Could not read the storage classes: %w", err)
			}
			className, explicit := spec["storageClassName"].(string)
			if !explicit {
				for _, sc := range classes {
					if sc.Default {
						className = sc.Name
					}
				}
			}
			if className == "" {
				// Static binding to an existing volume.
				continue
			}
			idx := slices.IndexFunc(classes, func(sc StorageClass) bool { return sc.Name == className })
			if idx < 0 {
				return fmt.Errorf("Claim %s: the cluster has no storage class %s", name, className)
			}
			sc := classes[idx]
			if !sc.Enabled && !admin {
				return fmt.Errorf("Claim %s: storage class %s is not offered in this cluster", name, className)
			}
			for _, mode := range list(spec["accessModes"]) {
				if !slices.Contains(sc.AccessModes, str(mode)) {
					return fmt.Errorf("Claim %s: storage class %s does not support %s (it offers %s)", name, className, str(mode), strings.Join(sc.AccessModes, ", "))
				}
			}
			size := str(obj(obj(spec["resources"])["requests"])["storage"])
			if size != "" && !quantity.MatchString(size) {
				return fmt.Errorf("Claim %s: %q is not a size such as 10Gi", name, size)
			}
			if sc.MaxSize != "" && size != "" && !admin && bytes(size) > bytes(sc.MaxSize) {
				return fmt.Errorf("Claim %s: %s is larger than the %s allowed for one claim of %s", name, size, sc.MaxSize, className)
			}
			if _, kind, _, _ := identity(o); kind == "PersistentVolumeClaim" && size != "" {
				existing, _, err := m.readObject(ctx, e, c, "v1", "PersistentVolumeClaim", ns, name)
				before := int64(0)
				if err == nil {
					before = bytes(str(obj(obj(obj(existing["spec"])["resources"])["requests"])["storage"]))
					switch {
					case bytes(size) < before:
						return fmt.Errorf("Claim %s: volumes cannot shrink (it has %s)", name, human(before))
					case bytes(size) > before && !sc.Expansion:
						return fmt.Errorf("Claim %s: storage class %s does not allow volume expansion", name, className)
					}
				}
				if a.Settings.OvercommitLimit > 0 && sc.Capacity != "" {
					total := sc.Claimed - before + bytes(size)
					if limit := float64(bytes(sc.Capacity)) * a.Settings.OvercommitLimit; float64(total) > limit {
						return fmt.Errorf("Claim %s: claims of %s would add up to %s, past %s (%d%% of its %s capacity)", name, className, human(total), human(int64(limit)), int(math.Round(a.Settings.OvercommitLimit*100)), sc.Capacity)
					}
				}
			}
		}
	}
	return nil
}

// ClaimInput creates a persistent volume claim.
type ClaimInput struct {
	Name         string   `json:"name"`
	StorageClass string   `json:"storageClass"`
	Size         string   `json:"size"`
	AccessModes  []string `json:"accessModes"`
	VolumeMode   string   `json:"volumeMode"`
}

func (in ClaimInput) object(ns string) (map[string]any, error) {
	if !dnsName.MatchString(in.Name) {
		return nil, errors.New("A claim name is lower-case letters, digits, dashes and dots")
	}
	if !quantity.MatchString(in.Size) || bytes(in.Size) <= 0 {
		return nil, errors.New("Give a size such as 10Gi")
	}
	if len(in.AccessModes) == 0 {
		in.AccessModes = []string{"ReadWriteOnce"}
	}
	modes := []any{}
	for _, m := range in.AccessModes {
		if !slices.Contains(accessModes, m) {
			return nil, errors.New("Access modes are ReadWriteOnce, ReadOnlyMany, ReadWriteMany and ReadWriteOncePod")
		}
		modes = append(modes, m)
	}
	spec := map[string]any{"accessModes": modes, "resources": map[string]any{"requests": map[string]any{"storage": in.Size}}}
	if in.StorageClass != "" {
		if !dnsName.MatchString(in.StorageClass) {
			return nil, errors.New("Invalid storage class")
		}
		spec["storageClassName"] = in.StorageClass
	}
	switch in.VolumeMode {
	case "", "Filesystem":
	case "Block":
		spec["volumeMode"] = "Block"
	default:
		return nil, errors.New("volumeMode is Filesystem or Block")
	}
	return map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": map[string]any{"name": in.Name, "namespace": ns}, "spec": spec}, nil
}

func (m *Module) createClaim(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return
	}
	var in ClaimInput
	if !platform.Decode(w, r, &in) {
		return
	}
	o, err := in.object(ns)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	m.saveForm(w, r, e, c, a, o, true)
}

// resizeClaim grows a claim, when its class allows expansion.
func (m *Module) resizeClaim(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return
	}
	var in struct {
		Size string `json:"size"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	name := r.PathValue("name")
	existing, path, err := m.readObject(r.Context(), e, c, "v1", "PersistentVolumeClaim", ns, name)
	if err != nil {
		platform.Error(w, 404, "Claim not found")
		return
	}
	if !quantity.MatchString(in.Size) {
		platform.Error(w, 400, "Give a size such as 20Gi")
		return
	}
	o := clean(existing)
	spec := obj(o["spec"])
	if spec == nil {
		spec = map[string]any{}
		o["spec"] = spec
	}
	spec["resources"] = map[string]any{"requests": map[string]any{"storage": in.Size}}
	if err := m.checkObjects(r.Context(), e.ID, a, []map[string]any{o}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	patch := map[string]any{"spec": map[string]any{"resources": map[string]any{"requests": map[string]any{"storage": in.Size}}}}
	if err := m.request(r.Context(), e, c, "PATCH", path, "application/merge-patch+json", patch, nil); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.claim.resize", e.ID, map[string]string{"namespace": ns, "name": name, "size": in.Size})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// MountInput attaches a claim to a workload.
type MountInput struct {
	Claim     string `json:"claim"`
	MountPath string `json:"mountPath"`
	SubPath   string `json:"subPath"`
	ReadOnly  bool   `json:"readOnly"`
	Container string `json:"container"`
	Override  bool   `json:"override"`
}

// workloadObject reads a workload for a change, refusing controller-managed
// ones unless overridden.
func (m *Module) workloadObject(w http.ResponseWriter, r *http.Request, override bool) (environments.Environment, *environments.TLSCredentials, Access, map[string]any, string, bool) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return e, c, Access{}, nil, "", false
	}
	ns, kind, name := r.PathValue("ns"), r.PathValue("kind"), r.PathValue("name")
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(name) || !slices.ContainsFunc(podWorkloads, func(p struct{ kind, path string }) bool { return p.kind == kind }) {
		platform.Error(w, 400, "Unknown workload")
		return e, c, Access{}, nil, "", false
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, ns)
	if !ok {
		return e, c, a, nil, "", false
	}
	o, path, err := m.readObject(r.Context(), e, c, kindVersions[kind], kind, ns, name)
	if err != nil {
		platform.Error(w, 404, kind+" not found")
		return e, c, a, nil, "", false
	}
	if mgr := manager(metaOf(o)); mgr != "" && !override {
		platform.Error(w, 409, kind+" "+name+" is managed by "+mgr+"; change its manifest there, or confirm the override")
		return e, c, a, nil, "", false
	}
	return e, c, a, o, path, true
}

// putWorkload checks and stores a changed workload.
func (m *Module) putWorkload(w http.ResponseWriter, r *http.Request, e environments.Environment, c *environments.TLSCredentials, a Access, o map[string]any, path, action string, details any) {
	if err := m.checkObjects(r.Context(), e.ID, a, []map[string]any{clean(o)}); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if err := m.request(r.Context(), e, c, "PUT", path, "", o, nil); err != nil {
		var ae *apiError
		if errors.As(err, &ae) && ae.code == 409 {
			platform.Error(w, 409, "The workload changed meanwhile; try again")
			return
		}
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, action, e.ID, details)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) mountClaim(w http.ResponseWriter, r *http.Request) {
	var in MountInput
	if !platform.Decode(w, r, &in) {
		return
	}
	e, c, a, o, path, ok := m.workloadObject(w, r, in.Override)
	if !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsName.MatchString(in.Claim) || !mountPath.MatchString(in.MountPath) || strings.Contains(in.MountPath, "..") || strings.Contains(in.SubPath, "..") || strings.HasPrefix(in.SubPath, "/") {
		platform.Error(w, 400, "Name the claim, an absolute mount path and an optional relative sub-path")
		return
	}
	if _, _, err := m.readObject(r.Context(), e, c, "v1", "PersistentVolumeClaim", ns, in.Claim); err != nil {
		platform.Error(w, 400, "Claim "+in.Claim+" does not exist in "+ns)
		return
	}
	ps := templateOf(o)
	volume := "claim-" + in.Claim
	if len(volume) > 63 {
		volume = volume[:63]
	}
	exists := false
	for _, v := range list(ps["volumes"]) {
		if str(obj(obj(v)["persistentVolumeClaim"])["claimName"]) == in.Claim {
			volume, exists = str(obj(v)["name"]), true
		}
	}
	matched := false
	for _, ci := range list(ps["containers"]) {
		ct := obj(ci)
		if in.Container != "" && str(ct["name"]) != in.Container {
			continue
		}
		matched = true
		for _, vm := range list(ct["volumeMounts"]) {
			if str(obj(vm)["mountPath"]) == in.MountPath {
				platform.Error(w, 409, str(ct["name"])+" already mounts something at "+in.MountPath)
				return
			}
		}
		mount := map[string]any{"name": volume, "mountPath": in.MountPath}
		if in.SubPath != "" {
			mount["subPath"] = in.SubPath
		}
		if in.ReadOnly {
			mount["readOnly"] = true
		}
		ct["volumeMounts"] = append(list(ct["volumeMounts"]), mount)
	}
	if !matched {
		platform.Error(w, 400, "The workload has no container "+in.Container)
		return
	}
	if !exists {
		src := map[string]any{"claimName": in.Claim}
		if in.ReadOnly {
			src["readOnly"] = true
		}
		ps["volumes"] = append(list(ps["volumes"]), map[string]any{"name": volume, "persistentVolumeClaim": src})
	}
	m.putWorkload(w, r, e, c, a, o, path, "kubernetes.claim.attach", map[string]any{"namespace": ns, "workload": r.PathValue("kind") + "/" + r.PathValue("name"), "claim": in.Claim, "mountPath": in.MountPath})
}

// unmountClaim removes a claim's volume and its mounts from a workload;
// the claim and its data stay.
func (m *Module) unmountClaim(w http.ResponseWriter, r *http.Request) {
	override := r.URL.Query().Get("override") == "true"
	e, c, a, o, path, ok := m.workloadObject(w, r, override)
	if !ok {
		return
	}
	claim := r.PathValue("claim")
	ps := templateOf(o)
	removed := []string{}
	volumes := []any{}
	for _, v := range list(ps["volumes"]) {
		if str(obj(obj(v)["persistentVolumeClaim"])["claimName"]) == claim {
			removed = append(removed, str(obj(v)["name"]))
			continue
		}
		volumes = append(volumes, v)
	}
	if len(removed) == 0 {
		platform.Error(w, 404, "The workload does not use claim "+claim)
		return
	}
	ps["volumes"] = volumes
	for _, field := range []string{"containers", "initContainers"} {
		for _, ci := range list(ps[field]) {
			ct := obj(ci)
			mounts := []any{}
			for _, vm := range list(ct["volumeMounts"]) {
				if !slices.Contains(removed, str(obj(vm)["name"])) {
					mounts = append(mounts, vm)
				}
			}
			ct["volumeMounts"] = mounts
		}
	}
	m.putWorkload(w, r, e, c, a, o, path, "kubernetes.claim.detach", map[string]any{"namespace": r.PathValue("ns"), "workload": r.PathValue("kind") + "/" + r.PathValue("name"), "claim": claim})
}
