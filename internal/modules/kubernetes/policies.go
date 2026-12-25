package kubernetes

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Admission and security policies:
//
//   - Pod Security Standards: the namespace labels Kubernetes' Pod Security
//     admission reads, a level for namespaces WeManageIt creates, and which
//     running pods each level would refuse.
//   - Admission rules: what WeManageIt refuses in its own writes (forms,
//     manifests, Helm, GitOps, the API proxy): pod templates that break
//     their namespace's enforced Pod Security level, containers without
//     limits, images from other registries or without a pinned tag.
//   - Gatekeeper: installing a pinned OPA Gatekeeper release, its state,
//     removing it.
//   - Policy definitions: admission policies WeManageIt keeps in the
//     cluster, as Kubernetes ValidatingAdmissionPolicies or Gatekeeper
//     constraints, reconciled by the background loop: applied again when
//     changed in the cluster, removed when deleted or switched off.

const policySchema = `CREATE TABLE IF NOT EXISTS kube_policies(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 name text NOT NULL,template text NOT NULL,engine text NOT NULL,params jsonb NOT NULL DEFAULT '{}',action text NOT NULL DEFAULT 'deny',namespaces text[] NOT NULL DEFAULT '{}',
 custom text NOT NULL DEFAULT '',enabled boolean NOT NULL DEFAULT true,state text NOT NULL DEFAULT 'pending',message text NOT NULL DEFAULT '',violations integer,
 applied_at timestamptz,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(environment_id,name));
CREATE TABLE IF NOT EXISTS kube_gatekeeper(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,version text NOT NULL,
 objects jsonb NOT NULL,installed_by text NOT NULL,installed_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS kube_policy_runs(environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,checked_at timestamptz NOT NULL);`

const (
	purposePolicy     = "policy"
	purposeGatekeeper = "gatekeeper"
	policyLabel       = "wemanageit.io/policy"
	policyTemplLabel  = "wemanageit.io/policy-template"
	// GatekeeperVersion is the Gatekeeper release WeManageIt installs,
	// checked against the SHA-256 of its manifest.
	GatekeeperVersion = "v3.22.2"
	gatekeeperURL     = "https://raw.githubusercontent.com/open-policy-agent/gatekeeper/" + GatekeeperVersion + "/deploy/gatekeeper.yaml"
	gatekeeperSHA256  = "72683f57fdfa4c34d4a892e5e6f457a5a7e533eba0293d781d53d08dd6614a5a"
	gatekeeperNS      = "gatekeeper-system"
)

var registryPrefix = regexp.MustCompile(`^[a-z0-9]([a-z0-9.:_-]*[a-z0-9])?(/[a-z0-9._-]+)*/?$`)

// ---- Pod Security ----

// NamespaceSecurity is one namespace's Pod Security labels and how its
// running pods fare at each level.
type NamespaceSecurity struct {
	Name    string `json:"name"`
	Enforce string `json:"enforce"`
	Audit   string `json:"audit"`
	Warn    string `json:"warn"`
	Pods    int    `json:"pods"`
	// Baseline and Restricted count the running pods each level refuses.
	Baseline   int           `json:"baseline"`
	Restricted int           `json:"restricted"`
	Findings   []PodFindings `json:"findings"`
	Manage     bool          `json:"manage"`
}

// PodFindings are what keeps one pod from a level.
type PodFindings struct {
	Pod    string   `json:"pod"`
	Level  string   `json:"level"`
	Issues []string `json:"issues"`
}

type PodSecurityView struct {
	Namespaces []NamespaceSecurity `json:"namespaces"`
	Default    string              `json:"default"`
}

func (m *Module) podSecurity(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	var nsList struct {
		Items []struct {
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if _, err := m.get(r.Context(), e, c, "/api/v1/namespaces", &nsList); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var pods struct {
		Items []map[string]any `json:"items"`
	}
	if _, err := m.get(r.Context(), e, c, "/api/v1/pods", &pods); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	byNS := map[string][]map[string]any{}
	for _, p := range pods.Items {
		ns := str(obj(p["metadata"])["namespace"])
		if phase := str(obj(p["status"])["phase"]); phase == "Succeeded" || phase == "Failed" {
			continue
		}
		byNS[ns] = append(byNS[ns], p)
	}
	out := PodSecurityView{Namespaces: []NamespaceSecurity{}, Default: a.Settings.PodSecurity}
	for _, n := range nsList.Items {
		name := n.Metadata.Name
		if !a.Can(VerbRead, name) {
			continue
		}
		l := n.Metadata.Labels
		s := NamespaceSecurity{Name: name, Enforce: l[pssPrefix+"enforce"], Audit: l[pssPrefix+"audit"], Warn: l[pssPrefix+"warn"],
			Pods: len(byNS[name]), Findings: []PodFindings{}, Manage: a.Can(VerbManage, name)}
		for _, p := range byNS[name] {
			pod := str(obj(p["metadata"])["name"])
			ps := obj(p["spec"])
			if issues := podSecurityIssues(ps, "baseline"); len(issues) > 0 {
				s.Baseline++
				s.Restricted++
				s.Findings = append(s.Findings, PodFindings{Pod: pod, Level: "baseline", Issues: issues})
			} else if issues := podSecurityIssues(ps, "restricted"); len(issues) > 0 {
				s.Restricted++
				s.Findings = append(s.Findings, PodFindings{Pod: pod, Level: "restricted", Issues: issues})
			}
		}
		if len(s.Findings) > 50 {
			s.Findings = s.Findings[:50]
		}
		out.Namespaces = append(out.Namespaces, s)
	}
	sort.Slice(out.Namespaces, func(i, j int) bool { return out.Namespaces[i].Name < out.Namespaces[j].Name })
	platform.JSON(w, 200, out)
}

// PodSecurityInput sets a namespace's levels; "" removes a label.
type PodSecurityInput struct {
	Enforce string `json:"enforce"`
	Audit   string `json:"audit"`
	Warn    string `json:"warn"`
}

func (m *Module) setPodSecurity(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	var in PodSecurityInput
	if !platform.Decode(w, r, &in) {
		return
	}
	for _, l := range []string{in.Enforce, in.Audit, in.Warn} {
		if !validLevel(l) {
			platform.Error(w, 400, "Pod Security levels are privileged, baseline and restricted")
			return
		}
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ns); !ok {
		return
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only")
		return
	}
	labels := map[string]any{}
	for mode, level := range map[string]string{"enforce": in.Enforce, "audit": in.Audit, "warn": in.Warn} {
		if level == "" {
			labels[pssPrefix+mode], labels[pssPrefix+mode+"-version"] = nil, nil
		} else {
			labels[pssPrefix+mode], labels[pssPrefix+mode+"-version"] = level, "latest"
		}
	}
	patch := map[string]any{"metadata": map[string]any{"labels": labels}}
	if err := m.request(r.Context(), e, c, "PATCH", "/api/v1/namespaces/"+ns, "application/merge-patch+json", patch, nil); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.podsecurity", e.ID, map[string]any{"namespace": ns, "enforce": in.Enforce, "audit": in.Audit, "warn": in.Warn})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ---- Admission rules for WeManageIt's own writes ----

// unpinned reports whether an image floats: no digest, and no tag or the
// latest tag.
func unpinned(image string) bool {
	if strings.Contains(image, "@") {
		return false
	}
	last := image[strings.LastIndex(image, "/")+1:]
	_, tag, ok := strings.Cut(last, ":")
	return !ok || tag == "latest"
}

// imageRegistry spells an image in full: docker.io/library/nginx for nginx.
func fullImage(image string) string {
	first, rest, ok := strings.Cut(image, "/")
	if !ok {
		return "docker.io/library/" + image
	}
	if !strings.ContainsAny(first, ".:") && first != "localhost" {
		return "docker.io/" + first + "/" + rest
	}
	return image
}

func fromRegistry(image string, registries []string) bool {
	full := fullImage(image)
	for _, r := range registries {
		p := strings.TrimSuffix(r, "/") + "/"
		if strings.HasPrefix(full, p) || strings.HasPrefix(image, p) {
			return true
		}
	}
	return false
}

// admissionRules checks pod templates against the cluster's admission
// rules and their namespace's enforced Pod Security level.
func (m *Module) admissionRules(ctx context.Context, env string, a Access, objects []map[string]any) error {
	s := a.Settings
	levels := map[string]string{}
	for _, o := range objects {
		if str(o["kind"]) == "Namespace" {
			levels[str(obj(o["metadata"])["name"])] = str(obj(obj(o["metadata"])["labels"])[pssPrefix+"enforce"])
		}
	}
	var e environments.Environment
	var c *environments.TLSCredentials
	loaded := false
	for _, o := range objects {
		ps := podSpecOf(o)
		if ps == nil || len(list(ps["containers"])) == 0 {
			continue
		}
		_, kind, _, name := identity(o)
		for _, ct := range allContainers(ps) {
			image := str(ct["image"])
			if s.BlockLatest && unpinned(image) {
				return fmt.Errorf("%s %s: image %s needs a version tag other than latest, or a digest", kind, name, image)
			}
			if len(s.Registries) > 0 && !fromRegistry(image, s.Registries) {
				return fmt.Errorf("%s %s: image %s is not from an allowed registry (%s)", kind, name, image, strings.Join(s.Registries, ", "))
			}
			if s.RequireLimits {
				lim := obj(obj(ct["resources"])["limits"])
				if lim["cpu"] == nil || lim["memory"] == nil {
					return fmt.Errorf("%s %s: container %s needs CPU and memory limits", kind, name, str(ct["name"]))
				}
			}
		}
		ns := objectNamespace(o)
		if ns == "" {
			continue
		}
		level, known := levels[ns]
		if !known {
			if !loaded {
				var err error
				if e, c, err = m.Environments.Get(ctx, env); err != nil {
					return errors.New("Environment unavailable")
				}
				loaded = true
			}
			var n struct {
				Metadata struct {
					Labels map[string]string `json:"labels"`
				} `json:"metadata"`
			}
			if _, err := m.get(ctx, e, c, "/api/v1/namespaces/"+ns, &n); err == nil {
				level = n.Metadata.Labels[pssPrefix+"enforce"]
			}
			levels[ns] = level
		}
		if issues := podSecurityIssues(ps, level); len(issues) > 0 {
			if len(issues) > 3 {
				issues = append(issues[:3], fmt.Sprintf("and %d more", len(issues)-3))
			}
			return fmt.Errorf("%s %s breaks the %s Pod Security level of namespace %s: %s", kind, name, level, ns, strings.Join(issues, "; "))
		}
	}
	return nil
}

func validateAdmission(s *ClusterSettings) error {
	if !validLevel(s.PodSecurity) {
		return errors.New("Pod Security levels are privileged, baseline and restricted")
	}
	if len(s.Registries) > 50 {
		return errors.New("At most 50 registries")
	}
	for _, r := range s.Registries {
		if !registryPrefix.MatchString(r) {
			return errors.New(r + " is not a registry such as registry.example.com or ghcr.io/team")
		}
	}
	return nil
}

// ---- Gatekeeper ----

// GatekeeperState is whether Gatekeeper runs in the cluster.
type GatekeeperState struct {
	Installed   bool       `json:"installed"`
	Managed     bool       `json:"managed"`
	Version     string     `json:"version"`
	Available   string     `json:"available"`
	Controller  string     `json:"controller"`
	Audit       string     `json:"audit"`
	Ready       bool       `json:"ready"`
	Templates   int        `json:"templates"`
	InstalledBy string     `json:"installedBy,omitempty"`
	InstalledAt *time.Time `json:"installedAt,omitempty"`
	Problem     string     `json:"problem,omitempty"`
}

func (m *Module) gatekeeperState(ctx context.Context, e environments.Environment, c *environments.TLSCredentials) GatekeeperState {
	s := GatekeeperState{Available: GatekeeperVersion}
	var templates struct {
		Items []any `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/apis/templates.gatekeeper.sh/v1/constrainttemplates", &templates); err == nil {
		s.Installed, s.Templates = true, len(templates.Items)
	}
	ready := 0
	for _, d := range []struct {
		name string
		to   *string
	}{{"gatekeeper-controller-manager", &s.Controller}, {"gatekeeper-audit", &s.Audit}} {
		var dep struct {
			Spec struct {
				Replicas int `json:"replicas"`
				Template struct {
					Spec struct {
						Containers []struct{ Image string } `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
			Status struct {
				ReadyReplicas int `json:"readyReplicas"`
			} `json:"status"`
		}
		if _, err := m.get(ctx, e, c, "/apis/apps/v1/namespaces/"+gatekeeperNS+"/deployments/"+d.name, &dep); err != nil {
			continue
		}
		*d.to = fmt.Sprintf("%d of %d ready", dep.Status.ReadyReplicas, dep.Spec.Replicas)
		if dep.Status.ReadyReplicas > 0 {
			ready++
		}
		if len(dep.Spec.Template.Spec.Containers) > 0 {
			if _, tag, ok := strings.Cut(dep.Spec.Template.Spec.Containers[0].Image, ":"); ok {
				s.Version = tag
			}
		}
	}
	s.Ready = s.Installed && ready == 2
	var at time.Time
	if m.DB.QueryRow(ctx, `SELECT installed_by,installed_at FROM kube_gatekeeper WHERE environment_id::text=$1`, e.ID).Scan(&s.InstalledBy, &at) == nil {
		s.Managed, s.InstalledAt = true, &at
	}
	return s
}

func (m *Module) gatekeeper(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbRead, ""); !ok {
		return
	}
	platform.JSON(w, 200, m.gatekeeperState(r.Context(), e, c))
}

// installGatekeeper installs or upgrades Gatekeeper from its pinned
// release manifest.
func (m *Module) installGatekeeper(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only")
		return
	}
	url, sum := firstOf(m.GatekeeperURL, gatekeeperURL), firstOf(m.GatekeeperSHA256, gatekeeperSHA256)
	client := m.HTTP
	if client == nil {
		client = &http.Client{Timeout: time.Minute}
	}
	req, _ := http.NewRequestWithContext(r.Context(), "GET", url, nil)
	res, err := client.Do(req)
	if err != nil {
		platform.Error(w, 502, "Could not download Gatekeeper "+GatekeeperVersion+": "+err.Error())
		return
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	res.Body.Close()
	if err != nil || res.StatusCode != 200 {
		platform.Error(w, 502, "Could not download Gatekeeper "+GatekeeperVersion+": "+res.Status)
		return
	}
	got := sha256.Sum256(body)
	if hex.EncodeToString(got[:]) != sum {
		platform.Error(w, 502, "The Gatekeeper manifest does not match its checksum; nothing was installed")
		return
	}
	objects, err := ParseManifests(string(body), gatekeeperNS)
	if err != nil {
		platform.Error(w, 502, "The Gatekeeper manifest could not be read: "+err.Error())
		return
	}
	refs := []map[string]any{}
	for _, o := range objects {
		md := obj(o["metadata"])
		l := obj(md["labels"])
		if l == nil {
			l = map[string]any{}
			md["labels"] = l
		}
		l[managedLabel], l[purposeLabel] = managedValue, purposeGatekeeper
		api, kind, ns, name := identity(o)
		refs = append(refs, map[string]any{"apiVersion": api, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}})
	}
	if _, err := m.ApplyObjects(r.Context(), e.ID, objects, ApplyOptions{}, nil); err != nil {
		m.auditOutcome(r, "kubernetes.gatekeeper.install", e.ID, "failure", map[string]any{"version": GatekeeperVersion, "error": err.Error()})
		platform.Error(w, writeStatus(err), "Installing Gatekeeper failed: "+err.Error())
		return
	}
	raw, _ := json.Marshal(refs)
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO kube_gatekeeper(environment_id,version,objects,installed_by) VALUES($1,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET version=EXCLUDED.version,objects=EXCLUDED.objects,installed_by=EXCLUDED.installed_by,installed_at=now()`,
		e.ID, GatekeeperVersion, raw, platform.CurrentUser(r).Username)
	m.auditDetails(r, "kubernetes.gatekeeper.install", e.ID, map[string]any{"version": GatekeeperVersion, "objects": len(objects)})
	platform.JSON(w, 200, m.gatekeeperState(r.Context(), e, c))
}

func (m *Module) removeGatekeeper(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	var n int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM kube_policies WHERE environment_id::text=$1 AND engine='gatekeeper'`, e.ID).Scan(&n)
	if n > 0 {
		platform.Error(w, 409, fmt.Sprintf("%d policies use Gatekeeper; remove them or move them to Kubernetes admission policies first", n))
		return
	}
	var raw []byte
	if err := m.DB.QueryRow(r.Context(), `SELECT objects FROM kube_gatekeeper WHERE environment_id::text=$1`, e.ID).Scan(&raw); err != nil {
		platform.Error(w, 409, "WeManageIt did not install Gatekeeper in this cluster; remove it the way it was installed")
		return
	}
	var refs []map[string]any
	_ = json.Unmarshal(raw, &refs)
	if err := m.Delete(r.Context(), e.ID, refs, io.Discard); err != nil {
		platform.Error(w, 502, "Removing Gatekeeper failed: "+err.Error())
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_gatekeeper WHERE environment_id::text=$1`, e.ID)
	m.auditDetails(r, "kubernetes.gatekeeper.remove", e.ID, map[string]any{"objects": len(refs)})
	platform.JSON(w, 200, m.gatekeeperState(r.Context(), e, c))
}
