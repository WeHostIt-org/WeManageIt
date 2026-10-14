package kubernetes

import (
	buf "bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Talos clusters from Sidero Omni. WeManageIt keeps an Omni connection (its
// address and a service account key, sealed) and provisions clusters with
// omnictl cluster templates: a Cluster with Kubernetes and Talos versions,
// and control plane and worker machine classes with sizes. The background
// loop watches new clusters; once Omni reports them ready, WeManageIt asks
// Omni for a service account kubeconfig and connects the cluster as a
// Kubernetes environment.

const omniSchema = `CREATE TABLE IF NOT EXISTS kube_omni(id text PRIMARY KEY,endpoint text NOT NULL,key_secret text NOT NULL,updated_by text NOT NULL,updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS kube_omni_clusters(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,template text NOT NULL,state text NOT NULL DEFAULT 'provisioning',message text NOT NULL DEFAULT '',
 environment_id uuid REFERENCES environments(id) ON DELETE SET NULL,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),checked_at timestamptz);`

var (
	omniVersion = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)
	omniName    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,48}[a-z0-9])?$`)
)

// OmniCluster is a Talos cluster WeManageIt provisioned through Omni.
type OmniCluster struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Template      string     `json:"template"`
	State         string     `json:"state"`
	Message       string     `json:"message"`
	EnvironmentID *string    `json:"environmentId"`
	CreatedBy     string     `json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
	CheckedAt     *time.Time `json:"checkedAt"`
}

type OmniView struct {
	Connected      bool          `json:"connected"`
	Endpoint       string        `json:"endpoint"`
	UpdatedBy      string        `json:"updatedBy,omitempty"`
	UpdatedAt      *time.Time    `json:"updatedAt,omitempty"`
	MachineClasses []string      `json:"machineClasses"`
	Clusters       []OmniCluster `json:"clusters"`
	Problem        string        `json:"problem,omitempty"`
}

// OmniConnection connects Omni; the key is a service account key.
type OmniConnection struct {
	Endpoint string `json:"endpoint"`
	Key      string `json:"key"`
}

// OmniClusterInput describes a new Talos cluster.
type OmniClusterInput struct {
	Name              string `json:"name"`
	KubernetesVersion string `json:"kubernetesVersion"`
	TalosVersion      string `json:"talosVersion"`
	ControlPlanes     int    `json:"controlPlanes"`
	ControlPlaneClass string `json:"controlPlaneClass"`
	Workers           int    `json:"workers"`
	WorkerClass       string `json:"workerClass"`
}

func (in *OmniClusterInput) template() (string, error) {
	if !omniName.MatchString(in.Name) {
		return "", errors.New("Name the cluster with lowercase letters, digits and dashes, up to 50 characters")
	}
	if !omniVersion.MatchString(in.KubernetesVersion) || !omniVersion.MatchString(in.TalosVersion) {
		return "", errors.New("Give the Kubernetes and Talos versions, such as 1.33.2 and 1.10.5")
	}
	if in.ControlPlanes != 1 && in.ControlPlanes != 3 && in.ControlPlanes != 5 {
		return "", errors.New("A cluster has 1, 3 or 5 control plane machines")
	}
	if in.Workers < 0 || in.Workers > 200 {
		return "", errors.New("Up to 200 workers")
	}
	if !dnsName.MatchString(in.ControlPlaneClass) || in.Workers > 0 && !dnsName.MatchString(in.WorkerClass) {
		return "", errors.New("Choose machine classes for the control plane and workers")
	}
	v := func(s string) string { return "v" + strings.TrimPrefix(s, "v") }
	t := fmt.Sprintf("kind: Cluster\nname: %s\nkubernetes:\n  version: %s\ntalos:\n  version: %s\n---\nkind: ControlPlane\nmachineClass:\n  name: %s\n  size: %d\n",
		in.Name, v(in.KubernetesVersion), v(in.TalosVersion), in.ControlPlaneClass, in.ControlPlanes)
	if in.Workers > 0 {
		t += fmt.Sprintf("---\nkind: Workers\nmachineClass:\n  name: %s\n  size: %d\n", in.WorkerClass, in.Workers)
	}
	return t, nil
}

// omnictl runs omnictl against the saved connection, or conn when given.
func (m *Module) omnictl(ctx context.Context, conn *OmniConnection, args ...string) (string, error) {
	if conn == nil {
		var secret string
		conn = &OmniConnection{}
		if err := m.DB.QueryRow(ctx, `SELECT endpoint,key_secret FROM kube_omni WHERE id='omni'`).Scan(&conn.Endpoint, &secret); err != nil {
			return "", errors.New("Connect Sidero Omni first")
		}
		key, err := m.Vault.Open(secret)
		if err != nil {
			return "", errors.New("The Omni key cannot be opened")
		}
		conn.Key = key
	}
	w, err := newWorkdir()
	if err != nil {
		return "", err
	}
	defer w.close()
	bin := firstOf(m.OmnictlBin, "omnictl")
	env := []string{"HOME=" + w.dir, "PATH=" + os.Getenv("PATH"), "OMNI_ENDPOINT=" + conn.Endpoint, "OMNI_SERVICE_ACCOUNT_KEY=" + conn.Key}
	for _, k := range []string{"WMI_FAKE_OMNI", "WMI_FAKE_OMNI_STATE", "WMI_FAKE_OMNI_KUBE"} {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	// Files named in arguments as @name are written to the work folder.
	for i, a := range args {
		if strings.HasPrefix(a, "@file:") {
			name, data, _ := strings.Cut(strings.TrimPrefix(a, "@file:"), "\n")
			p, err := w.write(name, []byte(data))
			if err != nil {
				return "", err
			}
			args[i] = p
		} else if strings.HasPrefix(a, "@path:") {
			args[i] = w.path(strings.TrimPrefix(a, "@path:"))
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env, cmd.Dir = env, w.dir
	var stdout, stderr buf.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("The omnictl program is not installed on Core")
		}
		return "", fmt.Errorf("omnictl %s: %s", args[0], firstOf(strings.TrimSpace(stderr.String()), err.Error()))
	}
	// kubeconfig writes a file; return its contents.
	if args[0] == "kubeconfig" && len(args) > 1 {
		data, err := os.ReadFile(args[1])
		return string(data), err
	}
	return stdout.String(), nil
}

// machineClasses lists Omni's machine classes.
func (m *Module) machineClasses(ctx context.Context, conn *OmniConnection) ([]string, error) {
	out, err := m.omnictl(ctx, conn, "get", "machineclasses", "-o", "json")
	if err != nil {
		return nil, err
	}
	names := []string{}
	dec := json.NewDecoder(strings.NewReader(out))
	for {
		var r struct {
			Metadata struct{ ID string } `json:"metadata"`
		}
		if dec.Decode(&r) != nil {
			break
		}
		if r.Metadata.ID != "" {
			names = append(names, r.Metadata.ID)
		}
	}
	return names, nil
}

func (m *Module) omniClusters(ctx context.Context) []OmniCluster {
	out := []OmniCluster{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,template,state,message,environment_id::text,created_by,created_at,checked_at FROM kube_omni_clusters ORDER BY name`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c OmniCluster
		if rows.Scan(&c.ID, &c.Name, &c.Template, &c.State, &c.Message, &c.EnvironmentID, &c.CreatedBy, &c.CreatedAt, &c.CheckedAt) == nil {
			out = append(out, c)
		}
	}
	return out
}

func (m *Module) omni(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := OmniView{MachineClasses: []string{}, Clusters: m.omniClusters(r.Context())}
	var at time.Time
	if m.DB.QueryRow(r.Context(), `SELECT endpoint,updated_by,updated_at FROM kube_omni WHERE id='omni'`).Scan(&out.Endpoint, &out.UpdatedBy, &at) == nil {
		out.Connected, out.UpdatedAt = true, &at
		if classes, err := m.machineClasses(r.Context(), nil); err != nil {
			out.Problem = err.Error()
		} else {
			out.MachineClasses = classes
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) connectOmni(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in OmniConnection
	if !platform.Decode(w, r, &in) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(in.Endpoint))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" {
		platform.Error(w, 400, "Give Omni's https address, such as https://acme.omni.siderolabs.io")
		return
	}
	in.Endpoint, in.Key = u.String(), strings.TrimSpace(in.Key)
	if len(in.Key) < 20 || len(in.Key) > 16<<10 || strings.ContainsAny(in.Key, " \r\n") {
		platform.Error(w, 400, "Paste the Omni service account key (omnictl serviceaccount create prints it)")
		return
	}
	if _, err := m.machineClasses(r.Context(), &in); err != nil {
		platform.Error(w, 502, "Omni refused the key: "+err.Error())
		return
	}
	_, err = m.DB.Exec(r.Context(), `INSERT INTO kube_omni(id,endpoint,key_secret,updated_by) VALUES('omni',$1,$2,$3)
 ON CONFLICT(id) DO UPDATE SET endpoint=EXCLUDED.endpoint,key_secret=EXCLUDED.key_secret,updated_by=EXCLUDED.updated_by,updated_at=now()`, in.Endpoint, m.Vault.Seal(in.Key), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not save the Omni connection")
		return
	}
	m.auditDetails(r, "kubernetes.omni.connect", "omni", map[string]any{"endpoint": in.Endpoint})
	m.omni(w, r)
}

func (m *Module) disconnectOmni(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_omni WHERE id='omni'`)
	m.auditDetails(r, "kubernetes.omni.disconnect", "omni", nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) createOmniCluster(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in OmniClusterInput
	if !platform.Decode(w, r, &in) {
		return
	}
	t, err := in.template()
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if _, err := m.omnictl(ctx, nil, "cluster", "template", "validate", "-f", "@file:cluster.yaml\n"+t); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO kube_omni_clusters(id,name,template,created_by) VALUES($1,$2,$3,$4)`, id, in.Name, t, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 409, "A cluster named "+in.Name+" already exists")
		return
	}
	if _, err := m.omnictl(ctx, nil, "cluster", "template", "sync", "-f", "@file:cluster.yaml\n"+t); err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM kube_omni_clusters WHERE id=$1`, id)
		m.auditOutcome(r, "kubernetes.omni.create", in.Name, "failure", map[string]any{"error": err.Error()})
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.omni.create", in.Name, map[string]any{"kubernetes": in.KubernetesVersion, "talos": in.TalosVersion, "controlPlanes": in.ControlPlanes, "workers": in.Workers})
	_ = m.checkOmniCluster(ctx, id)
	m.omni(w, r)
}

func (m *Module) deleteOmniCluster(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	var name, t string
	var env *string
	if m.DB.QueryRow(ctx, `SELECT name,template,environment_id::text FROM kube_omni_clusters WHERE id::text=$1`, r.PathValue("cluster")).Scan(&name, &t, &env) != nil {
		platform.Error(w, 404, "Cluster not found")
		return
	}
	if _, err := m.omnictl(ctx, nil, "cluster", "template", "delete", "-f", "@file:cluster.yaml\n"+t); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM kube_omni_clusters WHERE id::text=$1`, r.PathValue("cluster"))
	if env != nil {
		_, _ = m.DB.Exec(ctx, `DELETE FROM environments WHERE id::text=$1`, *env)
	}
	m.auditDetails(r, "kubernetes.omni.delete", name, map[string]any{"environment": env})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// checkOmniCluster asks Omni whether a cluster is ready, and connects it
// when it is.
func (m *Module) checkOmniCluster(ctx context.Context, id string) error {
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM kube_omni_clusters WHERE id::text=$1 AND state='provisioning'`, id).Scan(&name) != nil {
		return nil
	}
	set := func(state, msg string, env *string) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_omni_clusters SET state=$2,message=$3,environment_id=COALESCE($4::uuid,environment_id),checked_at=now() WHERE id::text=$1`, id, state, msg, env)
	}
	out, err := m.omnictl(ctx, nil, "get", "clusterstatus", name, "-o", "json")
	if err != nil {
		set("provisioning", err.Error(), nil)
		return err
	}
	var st struct {
		Spec struct {
			Ready bool   `json:"ready"`
			Phase string `json:"phase"`
		} `json:"spec"`
	}
	_ = json.Unmarshal([]byte(out), &st)
	if !st.Spec.Ready {
		set("provisioning", "Omni: "+strings.ToLower(strings.ReplaceAll(firstOf(st.Spec.Phase, "provisioning"), "_", " ")), nil)
		return nil
	}
	raw, err := m.omnictl(ctx, nil, "kubeconfig", "@path:kubeconfig", "--cluster", name, "--service-account", "--user", "wemanageit", "--groups", "system:masters", "--force")
	if err != nil {
		set("provisioning", err.Error(), nil)
		return err
	}
	k, err := parse(raw)
	if err != nil {
		set("error", "Omni's kubeconfig cannot be read: "+err.Error(), nil)
		return err
	}
	_, server, creds, err := k.resolve(k.CurrentContext)
	if err != nil {
		set("error", err.Error(), nil)
		return err
	}
	e, err := m.Environments.Create(ctx, environments.Input{Name: name, Endpoint: server, Kind: "kubernetes", Tags: []string{"talos", "omni"}, TLS: creds})
	if err != nil {
		set("error", "Ready in Omni, but connecting it failed: "+err.Error(), nil)
		return err
	}
	set("ready", "Connected as a Kubernetes environment", &e.ID)
	m.systemAudit(ctx, "kubernetes.omni.connected", e.ID, "success", map[string]any{"cluster": name})
	return nil
}

// reconcileOmni checks clusters still being provisioned.
func (m *Module) reconcileOmni(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM kube_omni_clusters WHERE state='provisioning'
 AND (checked_at IS NULL OR checked_at < now() - make_interval(secs => $1)) LIMIT 10`, m.checkEvery().Seconds())
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		_ = m.checkOmniCluster(ctx, id)
	}
}

func (m *Module) checkOmniNow(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_ = m.checkOmniCluster(r.Context(), r.PathValue("cluster"))
	m.omni(w, r)
}
