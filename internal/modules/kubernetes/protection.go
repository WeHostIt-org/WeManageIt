package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

const protectionSchema = `CREATE TABLE IF NOT EXISTS kube_protection_plans(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 name text NOT NULL,namespace text NOT NULL,pvcs text[] NOT NULL,mode text NOT NULL CHECK(mode IN ('crash','quiesce')),workloads text[] NOT NULL DEFAULT '{}',
 snapshot_class text NOT NULL DEFAULT '',keep integer NOT NULL DEFAULT 7,verify jsonb,version integer NOT NULL DEFAULT 1,created_by text NOT NULL,created_at timestamptz NOT NULL,
 UNIQUE(environment_id,name));
CREATE TABLE IF NOT EXISTS kube_protection_runs(id uuid PRIMARY KEY,plan_id uuid NOT NULL REFERENCES kube_protection_plans(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('snapshot','drill','restore')),status text NOT NULL,job_id uuid,requested_by text NOT NULL,consistency text NOT NULL DEFAULT '',
 snapshots jsonb NOT NULL DEFAULT '[]',source_run uuid,target_namespace text NOT NULL DEFAULT '',evidence text NOT NULL DEFAULT '',created_at timestamptz NOT NULL,finished_at timestamptz);`

// ProtectionPlan protects a namespace's persistent volume claims with CSI
// volume snapshots. Mode crash snapshots them while their workloads run
// (crash-consistent: not a verified application backup); quiesce scales
// the Workloads (deployment/NAME or statefulset/NAME) to zero first and
// back afterwards, so nothing writes while they are taken. Keep bounds the
// snapshot sets kept. Verify is the check a restore drill runs.
type ProtectionPlan struct {
	ID            string       `json:"id"`
	EnvironmentID string       `json:"environmentId"`
	Name          string       `json:"name"`
	Namespace     string       `json:"namespace"`
	PVCs          []string     `json:"pvcs"`
	Mode          string       `json:"mode"`
	Workloads     []string     `json:"workloads"`
	SnapshotClass string       `json:"snapshotClass"`
	Keep          int          `json:"keep"`
	Verify        *VerifySpec  `json:"verify"`
	Version       int          `json:"version"`
	CreatedBy     string       `json:"createdBy"`
	CreatedAt     time.Time    `json:"createdAt"`
	Runs          []ProtectRun `json:"runs"`
	// Verified says the latest snapshot set passed a restore drill.
	Verified bool `json:"verified"`
}

// VerifySpec is a restore drill's check: a container from Image runs
// Command with every restored claim mounted at /restore/<claim>, and must
// succeed within TimeoutSeconds, such as a database starting on its
// restored files and answering a query.
type VerifySpec struct {
	Image          string   `json:"image"`
	Command        []string `json:"command"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
}

// SnapshotRef is one claim's snapshot in a set.
type SnapshotRef struct {
	PVC          string `json:"pvc"`
	Snapshot     string `json:"snapshot"`
	Ready        bool   `json:"ready"`
	RestoreSize  string `json:"restoreSize"`
	StorageClass string `json:"storageClass"`
}

// ProtectRun is a snapshot set, a restore drill or a restore, with its
// consistency and evidence.
type ProtectRun struct {
	ID              string        `json:"id"`
	Kind            string        `json:"kind"`
	Status          string        `json:"status"`
	JobID           string        `json:"jobId"`
	RequestedBy     string        `json:"requestedBy"`
	Consistency     string        `json:"consistency"`
	Snapshots       []SnapshotRef `json:"snapshots"`
	SourceRun       string        `json:"sourceRun"`
	TargetNamespace string        `json:"targetNamespace"`
	Evidence        string        `json:"evidence"`
	CreatedAt       time.Time     `json:"createdAt"`
	FinishedAt      *time.Time    `json:"finishedAt"`
}

// RestoreRequest restores a snapshot set (SourceRun, or the latest) into
// TargetNamespace of the same cluster, as new claims of the same names.
type RestoreRequest struct {
	SourceRun       string `json:"sourceRun"`
	TargetNamespace string `json:"targetNamespace"`
}

var (
	dnsLabel  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
	dnsName   = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
	workloadK = regexp.MustCompile(`^(deployment|statefulset)/[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
)

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// request sends one API request to a directly connected cluster.
// Clusters reached through an agent are read-only.
func (m *Module) request(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, method, path, contentType string, body any, out any) error {
	if strings.HasPrefix(e.Endpoint, "agent://") {
		return errors.New("Clusters connected through an agent are read-only; connect this cluster with credentials to protect its volumes")
	}
	cfg, err := TLSConfig(c)
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = strings.NewReader(string(b))
	}
	client := &http.Client{Timeout: 30 * time.Second, Transport: netguard.Transport(&http.Transport{TLSClientConfig: cfg}), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(e.Endpoint, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	if c != nil && c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot reach the Kubernetes API: %w", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode >= 300 {
		var status struct{ Message string }
		_ = json.Unmarshal(raw, &status)
		if status.Message == "" {
			status.Message = http.StatusText(res.StatusCode)
		}
		if res.StatusCode == 403 {
			return fmt.Errorf("Kubernetes denied %s %s: %s", method, path, status.Message)
		}
		return &apiError{code: res.StatusCode, message: "Kubernetes: " + status.Message}
	}
	if out == nil {
		return nil
	}
	if s, ok := out.(*string); ok {
		*s = string(raw)
		return nil
	}
	return json.Unmarshal(raw, out)
}

type apiError struct {
	code    int
	message string
}

func (e *apiError) Error() string { return e.message }

func notFound(err error) bool {
	var a *apiError
	return errors.As(err, &a) && a.code == 404
}

const planColumns = `p.id::text,p.environment_id::text,p.name,p.namespace,p.pvcs,p.mode,p.workloads,p.snapshot_class,p.keep,p.verify,p.version,p.created_by,p.created_at`

func scanPlan(row pgx.Row) (ProtectionPlan, error) {
	var p ProtectionPlan
	err := row.Scan(&p.ID, &p.EnvironmentID, &p.Name, &p.Namespace, &p.PVCs, &p.Mode, &p.Workloads, &p.SnapshotClass, &p.Keep, &p.Verify, &p.Version, &p.CreatedBy, &p.CreatedAt)
	p.Runs = []ProtectRun{}
	return p, err
}

func validatePlan(p *ProtectionPlan) error {
	p.Name = strings.TrimSpace(p.Name)
	switch {
	case p.Name == "" || len(p.Name) > 80:
		return errors.New("Name the plan")
	case !dnsLabel.MatchString(p.Namespace):
		return errors.New("Choose a namespace")
	case len(p.PVCs) == 0 || len(p.PVCs) > 50:
		return errors.New("Choose 1–50 persistent volume claims")
	case p.Mode != "crash" && p.Mode != "quiesce":
		return errors.New("mode must be crash or quiesce")
	case p.Mode == "quiesce" && len(p.Workloads) == 0:
		return errors.New("Quiesce mode needs the deployments or stateful sets that write to the claims")
	case p.Keep < 1 || p.Keep > 100:
		return errors.New("Keep 1–100 snapshot sets")
	case p.SnapshotClass != "" && !dnsName.MatchString(p.SnapshotClass):
		return errors.New("Invalid snapshot class")
	}
	for _, c := range p.PVCs {
		if !dnsName.MatchString(c) {
			return fmt.Errorf("%q is not a claim name", c)
		}
	}
	for _, w := range p.Workloads {
		if !workloadK.MatchString(w) {
			return fmt.Errorf("%q is not deployment/NAME or statefulset/NAME", w)
		}
	}
	if p.Verify != nil {
		if p.Verify.Image == "" || len(p.Verify.Image) > 512 || strings.ContainsAny(p.Verify.Image, " \n") {
			return errors.New("The drill's check needs an image")
		}
		if len(p.Verify.Command) == 0 || len(p.Verify.Command) > 50 {
			return errors.New("The drill's check needs a command")
		}
		if p.Verify.TimeoutSeconds == 0 {
			p.Verify.TimeoutSeconds = 600
		}
		if p.Verify.TimeoutSeconds < 10 || p.Verify.TimeoutSeconds > 21600 {
			return errors.New("The drill's check may take 10 seconds to 6 hours")
		}
	}
	return nil
}

func (m *Module) protection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+planColumns+` FROM kube_protection_plans p WHERE p.environment_id::text=$1 ORDER BY p.name`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load protection plans")
		return
	}
	plans := []ProtectionPlan{}
	for rows.Next() {
		if p, err := scanPlan(rows); err == nil {
			plans = append(plans, p)
		}
	}
	rows.Close()
	for i := range plans {
		plans[i].Runs = m.runs(ctx, plans[i].ID, 20)
		for _, run := range plans[i].Runs {
			if run.Kind == "snapshot" && run.Status == "succeeded" {
				for _, d := range plans[i].Runs {
					if d.Kind == "drill" && d.Status == "succeeded" && d.SourceRun == run.ID {
						plans[i].Verified = true
					}
				}
				break
			}
		}
	}
	platform.JSON(w, 200, plans)
}

func (m *Module) runs(ctx context.Context, plan string, limit int) []ProtectRun {
	out := []ProtectRun{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,status,COALESCE(job_id::text,''),requested_by,consistency,snapshots,COALESCE(source_run::text,''),target_namespace,evidence,created_at,finished_at
 FROM kube_protection_runs WHERE plan_id::text=$1 ORDER BY created_at DESC LIMIT $2`, plan, limit)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r ProtectRun
		if rows.Scan(&r.ID, &r.Kind, &r.Status, &r.JobID, &r.RequestedBy, &r.Consistency, &r.Snapshots, &r.SourceRun, &r.TargetNamespace, &r.Evidence, &r.CreatedAt, &r.FinishedAt) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (m *Module) savePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var p ProtectionPlan
	if !platform.Decode(w, r, &p) {
		return
	}
	if p.Workloads == nil {
		p.Workloads = []string{}
	}
	if err := validatePlan(&p); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	if id := r.PathValue("plan"); id != "" {
		tag, err := m.DB.Exec(ctx, `UPDATE kube_protection_plans SET name=$2,namespace=$3,pvcs=$4,mode=$5,workloads=$6,snapshot_class=$7,keep=$8,verify=$9,version=version+1 WHERE id::text=$1 AND version=$10`,
			id, p.Name, p.Namespace, p.PVCs, p.Mode, p.Workloads, p.SnapshotClass, p.Keep, p.Verify, p.Version)
		if err != nil || tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The plan changed or is gone; reload it")
			return
		}
		platform.Audit(m.DB, r, "kubernetes.protection.update", id, "success")
		platform.JSON(w, 200, map[string]string{"id": id})
		return
	}
	e, _, err := m.Environments.Get(ctx, r.PathValue("id"))
	if err != nil || e.Kind != "kubernetes" {
		platform.Error(w, 404, "Kubernetes cluster not found")
		return
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only; connect this cluster with credentials to protect its volumes")
		return
	}
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO kube_protection_plans(id,environment_id,name,namespace,pvcs,mode,workloads,snapshot_class,keep,verify,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		id, e.ID, p.Name, p.Namespace, p.PVCs, p.Mode, p.Workloads, p.SnapshotClass, p.Keep, p.Verify, platform.CurrentUser(r).Username, m.now()); err != nil {
		platform.Error(w, 409, "A plan with that name exists")
		return
	}
	platform.Audit(m.DB, r, "kubernetes.protection.create", id, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) deletePlan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM kube_protection_plans WHERE id::text=$1`, r.PathValue("plan"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Plan not found")
		return
	}
	platform.Audit(m.DB, r, "kubernetes.protection.delete", r.PathValue("plan"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

type protectJob struct {
	Run string `json:"run"`
}

// start records a run and queues it.
func (m *Module) start(w http.ResponseWriter, r *http.Request, kind string, source, target string) {
	ctx := r.Context()
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM kube_protection_plans p WHERE p.id::text=$1`, r.PathValue("plan")))
	if err != nil {
		platform.Error(w, 404, "Plan not found")
		return
	}
	if kind != "snapshot" {
		if source == "" {
			_ = m.DB.QueryRow(ctx, `SELECT id::text FROM kube_protection_runs WHERE plan_id::text=$1 AND kind='snapshot' AND status='succeeded' ORDER BY created_at DESC LIMIT 1`, p.ID).Scan(&source)
		}
		var ok bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM kube_protection_runs WHERE id::text=$1 AND plan_id::text=$2 AND kind='snapshot' AND status='succeeded')`, source, p.ID).Scan(&ok)
		if !ok {
			platform.Error(w, 409, "Take a snapshot set first")
			return
		}
	}
	u := platform.CurrentUser(r)
	id := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO kube_protection_runs(id,plan_id,kind,status,requested_by,source_run,target_namespace,created_at) VALUES($1,$2,$3,'queued',$4,NULLIF($5,'')::uuid,$6,$7)`,
		id, p.ID, kind, u.Username, source, target, m.now()); err != nil {
		platform.Error(w, 500, "Could not start the run")
		return
	}
	labels := map[string]string{"snapshot": "Snapshot " + p.Name, "drill": "Restore drill of " + p.Name, "restore": "Restore " + p.Name + " into " + target}
	j, err := m.Jobs.Enqueue(ctx, u, "kubernetes."+kind, "kubernetes:"+p.EnvironmentID+":"+p.Namespace, labels[kind], protectJob{Run: id})
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE kube_protection_runs SET job_id=$2 WHERE id::text=$1`, id, j.ID)
	}
	platform.Audit(m.DB, r, "kubernetes.protection."+kind, id, map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

func (m *Module) snapshotNow(w http.ResponseWriter, r *http.Request) {
	if platform.RequireRole(w, r, "admin") {
		m.start(w, r, "snapshot", "", "")
	}
}

func (m *Module) drill(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestoreRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	m.start(w, r, "drill", in.SourceRun, "")
}

func (m *Module) restore(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RestoreRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	if !dnsLabel.MatchString(in.TargetNamespace) {
		platform.Error(w, 400, "Choose the namespace to restore into")
		return
	}
	m.start(w, r, "restore", in.SourceRun, in.TargetNamespace)
}

// runProtection runs a snapshot set, a restore drill or a restore.
func (m *Module) runProtection(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var j protectJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid protection run")
	}
	var planID, kind, source, target string
	if err = m.DB.QueryRow(ctx, `SELECT plan_id::text,kind,COALESCE(source_run::text,''),target_namespace FROM kube_protection_runs WHERE id::text=$1`, j.Run).Scan(&planID, &kind, &source, &target); err != nil {
		return errors.New("Run not found")
	}
	p, err := scanPlan(m.DB.QueryRow(ctx, `SELECT `+planColumns+` FROM kube_protection_plans p WHERE p.id::text=$1`, planID))
	if err != nil {
		return errors.New("Plan not found")
	}
	e, c, err := m.Environments.Get(ctx, p.EnvironmentID)
	if err != nil {
		return errors.New("Cluster unavailable")
	}
	evidence := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		evidence = append(evidence, line)
		fmt.Fprintln(out, line)
	}
	snaps := []SnapshotRef{}
	consistency := ""
	_, _ = m.DB.Exec(ctx, `UPDATE kube_protection_runs SET status='running' WHERE id::text=$1`, j.Run)
	defer func() {
		status := "succeeded"
		if err != nil {
			status = "failed"
			evidence = append(evidence, err.Error())
		}
		text := strings.Join(evidence, "\n")
		if len(text) > 16000 {
			text = text[len(text)-16000:]
		}
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_protection_runs SET status=$2,consistency=$3,snapshots=$4,evidence=$5,finished_at=$6 WHERE id::text=$1`,
			j.Run, status, consistency, snaps, text, m.now())
	}()
	k := &kube{m: m, e: e, c: c, poll: m.poll()}
	switch kind {
	case "snapshot":
		snaps, consistency, err = k.snapshot(ctx, p, j.Run, note)
	case "drill", "restore":
		if err = m.DB.QueryRow(ctx, `SELECT snapshots FROM kube_protection_runs WHERE id::text=$1`, source).Scan(&snaps); err != nil {
			return errors.New("The snapshot set is gone")
		}
		if kind == "drill" {
			consistency, err = k.drill(ctx, p, j.Run, snaps, note)
		} else {
			err = k.restore(ctx, p, j.Run, snaps, target, note)
			consistency = "restored into " + target
		}
	}
	return err
}

func (m *Module) poll() time.Duration {
	if m.Poll > 0 {
		return m.Poll
	}
	return 2 * time.Second
}

// kube acts on one cluster.
type kube struct {
	m    *Module
	e    environments.Environment
	c    *environments.TLSCredentials
	poll time.Duration
}

func (k *kube) do(ctx context.Context, method, path string, body, out any) error {
	ct := ""
	if method == "PATCH" {
		ct = "application/merge-patch+json"
	}
	return k.m.request(ctx, k.e, k.c, method, path, ct, body, out)
}

// wait polls until done reports true or the time runs out.
func (k *kube) wait(ctx context.Context, limit time.Duration, what string, done func() (bool, error)) error {
	deadline := time.Now().Add(limit)
	for {
		ok, err := done()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New(what + " did not happen in time")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(k.poll):
		}
	}
}

func workloadPath(ns, w string) string {
	kind, name, _ := strings.Cut(w, "/")
	return "/apis/apps/v1/namespaces/" + ns + "/" + kind + "s/" + url.PathEscape(name)
}

// snapshot takes a snapshot set, quiescing the workloads first in quiesce
// mode, and keeps the plan's newest sets.
func (k *kube) snapshot(ctx context.Context, p ProtectionPlan, run string, note func(string, ...any)) ([]SnapshotRef, string, error) {
	ns := p.Namespace
	snaps := []SnapshotRef{}
	// The claims and their storage classes, for restores.
	for _, pvc := range p.PVCs {
		var claim struct {
			Spec struct {
				StorageClassName string `json:"storageClassName"`
			} `json:"spec"`
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/persistentvolumeclaims/"+pvc, nil, &claim); err != nil {
			return snaps, "", fmt.Errorf("Claim %s: %v", pvc, err)
		}
		if claim.Status.Phase != "Bound" {
			return snaps, "", fmt.Errorf("Claim %s is %s, not bound", pvc, claim.Status.Phase)
		}
		snaps = append(snaps, SnapshotRef{PVC: pvc, StorageClass: claim.Spec.StorageClassName})
	}
	consistency := "crash-consistent: taken while the workloads ran; not a verified application backup until a restore drill passes"
	if p.Mode == "quiesce" {
		replicas := map[string]int{}
		// Scale back whatever happens.
		defer func() {
			for _, w := range p.Workloads {
				if n, ok := replicas[w]; ok {
					if err := k.do(context.WithoutCancel(ctx), "PATCH", workloadPath(ns, w)+"/scale", map[string]any{"spec": map[string]int{"replicas": n}}, nil); err != nil {
						note("Scaling %s back to %d failed: %v. Scale it back by hand.", w, n, err)
					} else {
						note("Scaled %s back to %d.", w, n)
					}
				}
			}
		}()
		for _, w := range p.Workloads {
			var scale struct {
				Spec struct {
					Replicas int `json:"replicas"`
				} `json:"spec"`
			}
			if err := k.do(ctx, "GET", workloadPath(ns, w)+"/scale", nil, &scale); err != nil {
				return snaps, "", fmt.Errorf("%s: %v", w, err)
			}
			replicas[w] = scale.Spec.Replicas
			if err := k.do(ctx, "PATCH", workloadPath(ns, w)+"/scale", map[string]any{"spec": map[string]int{"replicas": 0}}, nil); err != nil {
				return snaps, "", fmt.Errorf("Scaling %s to 0: %v", w, err)
			}
			note("Scaled %s from %d to 0 so nothing writes to the claims.", w, scale.Spec.Replicas)
		}
		for _, w := range p.Workloads {
			if err := k.wait(ctx, 10*time.Minute, w+" stopping", func() (bool, error) {
				var obj struct {
					Status struct {
						Replicas int `json:"replicas"`
					} `json:"status"`
				}
				err := k.do(ctx, "GET", workloadPath(ns, w), nil, &obj)
				return err == nil && obj.Status.Replicas == 0, err
			}); err != nil {
				return snaps, "", err
			}
		}
		consistency = "consistent: the workloads writing to the claims were stopped while the snapshots were taken"
	}
	stamp := k.m.now().UTC().Format("20060102-150405")
	for i := range snaps {
		name := snaps[i].PVC + "-wmi-" + stamp
		if len(name) > 253 {
			name = name[len(name)-253:]
		}
		spec := map[string]any{"source": map[string]string{"persistentVolumeClaimName": snaps[i].PVC}}
		if p.SnapshotClass != "" {
			spec["volumeSnapshotClassName"] = p.SnapshotClass
		}
		vs := map[string]any{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot",
			"metadata": map[string]any{"name": name, "namespace": ns, "labels": map[string]string{"wemanageit.io/plan": p.ID, "wemanageit.io/run": run}}, "spec": spec}
		if err := k.do(ctx, "POST", "/apis/snapshot.storage.k8s.io/v1/namespaces/"+ns+"/volumesnapshots", vs, nil); err != nil {
			return snaps, "", fmt.Errorf("Snapshot of %s: %v", snaps[i].PVC, err)
		}
		snaps[i].Snapshot = name
		note("Requested snapshot %s of %s.", name, snaps[i].PVC)
	}
	for i := range snaps {
		if err := k.wait(ctx, 30*time.Minute, "snapshot "+snaps[i].Snapshot+" becoming ready", func() (bool, error) {
			var vs struct {
				Status struct {
					ReadyToUse  bool   `json:"readyToUse"`
					RestoreSize string `json:"restoreSize"`
					Error       *struct {
						Message string `json:"message"`
					} `json:"error"`
				} `json:"status"`
			}
			if err := k.do(ctx, "GET", "/apis/snapshot.storage.k8s.io/v1/namespaces/"+ns+"/volumesnapshots/"+snaps[i].Snapshot, nil, &vs); err != nil {
				return false, err
			}
			if vs.Status.Error != nil && vs.Status.Error.Message != "" {
				return false, errors.New("Snapshot " + snaps[i].Snapshot + ": " + vs.Status.Error.Message)
			}
			snaps[i].Ready, snaps[i].RestoreSize = vs.Status.ReadyToUse, vs.Status.RestoreSize
			return vs.Status.ReadyToUse, nil
		}); err != nil {
			return snaps, "", err
		}
		note("Snapshot %s of %s is ready (%s).", snaps[i].Snapshot, snaps[i].PVC, snaps[i].RestoreSize)
	}
	k.prune(ctx, p, note)
	return snaps, consistency, nil
}

// prune deletes the plan's snapshot sets beyond Keep.
func (k *kube) prune(ctx context.Context, p ProtectionPlan, note func(string, ...any)) {
	rows, err := k.m.DB.Query(ctx, `SELECT id::text,snapshots FROM kube_protection_runs WHERE plan_id::text=$1 AND kind='snapshot' AND status='succeeded' ORDER BY created_at DESC OFFSET $2`, p.ID, p.Keep-1)
	if err != nil {
		return
	}
	type old struct {
		id    string
		snaps []SnapshotRef
	}
	list := []old{}
	for rows.Next() {
		var o old
		if rows.Scan(&o.id, &o.snaps) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	for _, o := range list {
		for _, s := range o.snaps {
			if err := k.do(ctx, "DELETE", "/apis/snapshot.storage.k8s.io/v1/namespaces/"+p.Namespace+"/volumesnapshots/"+s.Snapshot, nil, nil); err != nil && !notFound(err) {
				note("Removing old snapshot %s failed: %v", s.Snapshot, err)
			}
		}
		_, _ = k.m.DB.Exec(ctx, `UPDATE kube_protection_runs SET status='pruned' WHERE id::text=$1`, o.id)
		note("Removed the snapshot set of %s (keeping %d).", o.id[:8], p.Keep)
	}
}

// copySnapshots makes the set's snapshots available in another namespace
// of the same cluster: a retained content object for each snapshot's
// handle, and a snapshot bound to it.
func (k *kube) copySnapshots(ctx context.Context, p ProtectionPlan, run string, snaps []SnapshotRef, ns string, note func(string, ...any)) ([]string, error) {
	contents := []string{}
	for _, s := range snaps {
		var vs struct {
			Status struct {
				BoundVolumeSnapshotContentName string `json:"boundVolumeSnapshotContentName"`
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/apis/snapshot.storage.k8s.io/v1/namespaces/"+p.Namespace+"/volumesnapshots/"+s.Snapshot, nil, &vs); err != nil {
			return contents, fmt.Errorf("Snapshot %s: %v", s.Snapshot, err)
		}
		var content struct {
			Spec struct {
				Driver                  string `json:"driver"`
				VolumeSnapshotClassName string `json:"volumeSnapshotClassName"`
			} `json:"spec"`
			Status struct {
				SnapshotHandle string `json:"snapshotHandle"`
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/apis/snapshot.storage.k8s.io/v1/volumesnapshotcontents/"+vs.Status.BoundVolumeSnapshotContentName, nil, &content); err != nil {
			return contents, fmt.Errorf("Snapshot content of %s: %v", s.Snapshot, err)
		}
		name := "wmi-" + run[:8] + "-" + s.PVC
		if len(name) > 253 {
			name = name[:253]
		}
		vsc := map[string]any{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshotContent",
			"metadata": map[string]any{"name": name, "labels": map[string]string{"wemanageit.io/run": run}},
			"spec": map[string]any{"deletionPolicy": "Retain", "driver": content.Spec.Driver, "volumeSnapshotClassName": content.Spec.VolumeSnapshotClassName,
				"source":            map[string]string{"snapshotHandle": content.Status.SnapshotHandle},
				"volumeSnapshotRef": map[string]string{"name": s.Snapshot, "namespace": ns}}}
		if err := k.do(ctx, "POST", "/apis/snapshot.storage.k8s.io/v1/volumesnapshotcontents", vsc, nil); err != nil {
			return contents, fmt.Errorf("Copying %s: %v", s.Snapshot, err)
		}
		contents = append(contents, name)
		bound := map[string]any{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot",
			"metadata": map[string]any{"name": s.Snapshot, "namespace": ns, "labels": map[string]string{"wemanageit.io/run": run}},
			"spec":     map[string]any{"source": map[string]string{"volumeSnapshotContentName": name}}}
		if err := k.do(ctx, "POST", "/apis/snapshot.storage.k8s.io/v1/namespaces/"+ns+"/volumesnapshots", bound, nil); err != nil {
			return contents, fmt.Errorf("Copying %s: %v", s.Snapshot, err)
		}
	}
	note("Made %d snapshot(s) available in %s.", len(snaps), ns)
	return contents, nil
}

// claims creates a claim from each snapshot in a namespace.
func (k *kube) claims(ctx context.Context, snaps []SnapshotRef, ns, run string, note func(string, ...any)) error {
	for _, s := range snaps {
		spec := map[string]any{"accessModes": []string{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]string{"storage": s.RestoreSize}},
			"dataSource": map[string]string{"apiGroup": "snapshot.storage.k8s.io", "kind": "VolumeSnapshot", "name": s.Snapshot}}
		if s.StorageClass != "" {
			spec["storageClassName"] = s.StorageClass
		}
		claim := map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim",
			"metadata": map[string]any{"name": s.PVC, "namespace": ns, "labels": map[string]string{"wemanageit.io/run": run}}, "spec": spec}
		if err := k.do(ctx, "POST", "/api/v1/namespaces/"+ns+"/persistentvolumeclaims", claim, nil); err != nil {
			return fmt.Errorf("Claim %s in %s: %v", s.PVC, ns, err)
		}
		note("Created claim %s in %s from %s.", s.PVC, ns, s.Snapshot)
	}
	return nil
}

// drill restores a set into a temporary namespace, runs the plan's check
// against the restored claims, and removes everything it made.
func (k *kube) drill(ctx context.Context, p ProtectionPlan, run string, snaps []SnapshotRef, note func(string, ...any)) (string, error) {
	ns := "wmi-drill-" + run[:8]
	verify := p.Verify
	if verify == nil {
		verify = &VerifySpec{Image: "busybox:1.36", Command: []string{"sh", "-c", "ls -la /restore/*"}, TimeoutSeconds: 600}
		note("No check is set: the drill only proves the claims restore and mount, not that the application can use them.")
	}
	if err := k.do(ctx, "POST", "/api/v1/namespaces", map[string]any{"apiVersion": "v1", "kind": "Namespace",
		"metadata": map[string]any{"name": ns, "labels": map[string]string{"wemanageit.io/drill": run}}}, nil); err != nil {
		return "", fmt.Errorf("Creating the drill namespace: %v", err)
	}
	note("Created the isolated namespace %s.", ns)
	contents := []string{}
	defer func() {
		cctx := context.WithoutCancel(ctx)
		if err := k.do(cctx, "DELETE", "/api/v1/namespaces/"+ns, nil, nil); err != nil && !notFound(err) {
			note("Removing %s failed: %v. Remove it by hand.", ns, err)
		} else {
			note("Removed the drill namespace %s.", ns)
		}
		for _, c := range contents {
			if err := k.do(cctx, "DELETE", "/apis/snapshot.storage.k8s.io/v1/volumesnapshotcontents/"+c, nil, nil); err != nil && !notFound(err) {
				note("Removing %s failed: %v", c, err)
			}
		}
	}()
	contents, err := k.copySnapshots(ctx, p, run, snaps, ns, note)
	if err != nil {
		return "", err
	}
	if err = k.claims(ctx, snaps, ns, run, note); err != nil {
		return "", err
	}
	volumes, mounts := []any{}, []any{}
	for i, s := range snaps {
		volumes = append(volumes, map[string]any{"name": fmt.Sprintf("v%d", i), "persistentVolumeClaim": map[string]string{"claimName": s.PVC}})
		mounts = append(mounts, map[string]any{"name": fmt.Sprintf("v%d", i), "mountPath": "/restore/" + s.PVC})
	}
	job := map[string]any{"apiVersion": "batch/v1", "kind": "Job", "metadata": map[string]any{"name": "wmi-check", "namespace": ns},
		"spec": map[string]any{"backoffLimit": 0, "activeDeadlineSeconds": verify.TimeoutSeconds,
			"template": map[string]any{"spec": map[string]any{"restartPolicy": "Never", "automountServiceAccountToken": false, "volumes": volumes,
				"containers": []any{map[string]any{"name": "check", "image": verify.Image, "command": verify.Command, "volumeMounts": mounts}}}}}}
	if err = k.do(ctx, "POST", "/apis/batch/v1/namespaces/"+ns+"/jobs", job, nil); err != nil {
		return "", fmt.Errorf("Starting the check: %v", err)
	}
	note("Running the check %s %s.", verify.Image, strings.Join(verify.Command, " "))
	succeeded := false
	err = k.wait(ctx, time.Duration(verify.TimeoutSeconds+120)*time.Second, "the check finishing", func() (bool, error) {
		var j struct {
			Status struct {
				Succeeded int `json:"succeeded"`
				Failed    int `json:"failed"`
			} `json:"status"`
		}
		if err := k.do(ctx, "GET", "/apis/batch/v1/namespaces/"+ns+"/jobs/wmi-check", nil, &j); err != nil {
			return false, err
		}
		succeeded = j.Status.Succeeded > 0
		return j.Status.Succeeded > 0 || j.Status.Failed > 0, nil
	})
	var pods struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
		} `json:"items"`
	}
	if k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods?labelSelector="+url.QueryEscape("job-name=wmi-check"), nil, &pods) == nil {
		for _, pod := range pods.Items {
			var logs string
			if k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/pods/"+pod.Metadata.Name+"/log?tailLines=100", nil, &logs) == nil && logs != "" {
				note("Check output:\n%s", strings.TrimSpace(logs))
			}
		}
	}
	if err != nil {
		return "", err
	}
	if !succeeded {
		return "", errors.New("The check failed: the restored data is not usable as the check expects")
	}
	if p.Verify == nil {
		return "restored and mounted (no application check set)", nil
	}
	return "verified: restored into an isolated namespace and the application check passed", nil
}

// restore restores a set into a namespace of the same cluster, as claims
// of the same names, refusing claims that exist.
func (k *kube) restore(ctx context.Context, p ProtectionPlan, run string, snaps []SnapshotRef, ns string, note func(string, ...any)) error {
	if err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns, nil, &map[string]any{}); err != nil {
		if !notFound(err) {
			return err
		}
		if err = k.do(ctx, "POST", "/api/v1/namespaces", map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}, nil); err != nil {
			return fmt.Errorf("Creating %s: %v", ns, err)
		}
		note("Created the namespace %s.", ns)
	}
	for _, s := range snaps {
		err := k.do(ctx, "GET", "/api/v1/namespaces/"+ns+"/persistentvolumeclaims/"+s.PVC, nil, &map[string]any{})
		if err == nil {
			return fmt.Errorf("%s already has a claim %s; restore into another namespace or remove it first", ns, s.PVC)
		}
		if !notFound(err) {
			return err
		}
	}
	if ns != p.Namespace {
		if _, err := k.copySnapshots(ctx, p, run, snaps, ns, note); err != nil {
			return err
		}
	}
	if err := k.claims(ctx, snaps, ns, run, note); err != nil {
		return err
	}
	names := make([]string, len(snaps))
	for i, s := range snaps {
		names[i] = s.PVC
	}
	slices.Sort(names)
	note("Restored %s into %s. Point the workloads at them (or apply the application's manifests in %s) and check the application.", strings.Join(names, ", "), ns, ns)
	return nil
}
