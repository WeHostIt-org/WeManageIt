package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// GitOps deployments: the manifests in a folder of a saved Git repository,
// applied to a cluster and kept in step with the branch. Every object is
// labelled wemanageit.io/gitops=<id>, so objects removed from Git can be
// pruned, and checked like any manifest, acting with the role of the
// person who last saved the deployment.

const gitopsSchema = `CREATE TABLE IF NOT EXISTS kube_git_syncs(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 name text NOT NULL,repository text NOT NULL,path text NOT NULL,commit_pin text NOT NULL DEFAULT '',namespace text NOT NULL,prune boolean NOT NULL DEFAULT false,
 auto boolean NOT NULL DEFAULT true,heal boolean NOT NULL DEFAULT false,owner_id uuid REFERENCES users(id) ON DELETE SET NULL,hook_secret text NOT NULL DEFAULT '',
 last_commit text NOT NULL DEFAULT '',last_check timestamptz,last_result text NOT NULL DEFAULT '',last_log text NOT NULL DEFAULT '',objects jsonb NOT NULL DEFAULT '[]',
 created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(environment_id,name));
ALTER TABLE kube_git_syncs ADD COLUMN IF NOT EXISTS hook_at timestamptz;`

const gitopsLabel = "wemanageit.io/gitops"

// GitSync is a GitOps deployment.
type GitSync struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Repository string     `json:"repository"`
	Path       string     `json:"path"`
	Commit     string     `json:"commit"`
	Namespace  string     `json:"namespace"`
	Prune      bool       `json:"prune"`
	Auto       bool       `json:"auto"`
	Heal       bool       `json:"heal"`
	Owner      string     `json:"owner"`
	LastCommit string     `json:"lastCommit"`
	LastCheck  *time.Time `json:"lastCheck"`
	LastResult string     `json:"lastResult"`
	LastLog    string     `json:"lastLog"`
	Objects    []GitObj   `json:"objects"`
	HookPath   string     `json:"hookPath"`
}

// GitObj is an object a GitOps deployment applied.
type GitObj struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
	Namespace  string `json:"namespace,omitempty"`
	Name       string `json:"name"`
}

// GitSyncInput creates or changes a GitOps deployment.
type GitSyncInput struct {
	Name       string `json:"name"`
	Repository string `json:"repository"`
	Path       string `json:"path"`
	Commit     string `json:"commit"`
	Namespace  string `json:"namespace"`
	Prune      bool   `json:"prune"`
	Auto       bool   `json:"auto"`
	Heal       bool   `json:"heal"`
}

func (in *GitSyncInput) validate() error {
	in.Path = strings.Trim(path.Clean("/"+in.Path), "/")
	switch {
	case !dnsLabel.MatchString(in.Name):
		return errors.New("A name is lower-case letters, digits and dashes")
	case in.Repository == "" || len(in.Repository) > 200:
		return errors.New("Name the Git repository")
	case strings.Contains(in.Path, "..") || len(in.Path) > 512:
		return errors.New("Invalid folder")
	case in.Commit != "" && !commitSHA.MatchString(in.Commit):
		return errors.New("A pinned commit is a full SHA")
	case !dnsLabel.MatchString(in.Namespace):
		return errors.New("Choose the namespace for objects without one")
	}
	return nil
}

const syncColumns = `s.id::text,s.name,s.repository,s.path,s.commit_pin,s.namespace,s.prune,s.auto,s.heal,coalesce(u.username,''),s.last_commit,s.last_check,s.last_result,s.last_log,s.objects`

func scanSync(row interface{ Scan(...any) error }) (GitSync, error) {
	var s GitSync
	var objects []byte
	err := row.Scan(&s.ID, &s.Name, &s.Repository, &s.Path, &s.Commit, &s.Namespace, &s.Prune, &s.Auto, &s.Heal, &s.Owner, &s.LastCommit, &s.LastCheck, &s.LastResult, &s.LastLog, &objects)
	s.Objects = []GitObj{}
	_ = json.Unmarshal(objects, &s.Objects)
	s.HookPath = "/hooks/kubernetes-git/" + s.ID
	return s, err
}

func (m *Module) gitSync(ctx context.Context, env, id string) (GitSync, error) {
	return scanSync(m.DB.QueryRow(ctx, `SELECT `+syncColumns+` FROM kube_git_syncs s LEFT JOIN users u ON u.id=s.owner_id WHERE s.environment_id::text=$1 AND s.id::text=$2`, env, id))
}

// readManifests reads every YAML and JSON manifest in a Git folder.
func (m *Module) readManifests(ctx context.Context, repository, commit, dir, ns, id string) (string, []map[string]any, error) {
	if m.GitFiles == nil {
		return "", nil, errors.New("Git repositories are unavailable")
	}
	sha, files, err := m.GitFiles(ctx, repository, commit, dir)
	if err != nil {
		return "", nil, err
	}
	if _, ok := files["kustomization.yaml"]; ok {
		return sha, nil, errors.New("The folder is a Kustomize overlay; commit the rendered manifests (kubectl kustomize) or deploy them as a Helm chart")
	}
	names := []string{}
	for name := range files {
		ext := strings.ToLower(path.Ext(name))
		if ext == ".yaml" || ext == ".yml" || ext == ".json" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return sha, nil, errors.New("The folder has no .yaml, .yml or .json manifests")
	}
	objects := []map[string]any{}
	for _, name := range names {
		docs, err := ParseManifests(string(files[name]), ns)
		if err != nil {
			if strings.Contains(err.Error(), "has no objects") {
				continue
			}
			return sha, nil, fmt.Errorf("%s: %v", name, err)
		}
		for _, o := range docs {
			md := obj(o["metadata"])
			labels := obj(md["labels"])
			if labels == nil {
				labels = map[string]any{}
			}
			labels[gitopsLabel] = id
			md["labels"] = labels
			objects = append(objects, o)
		}
	}
	if len(objects) > 500 {
		return sha, nil, errors.New("At most 500 objects in one deployment")
	}
	return sha, objects, nil
}

func objRef(o map[string]any) GitObj {
	api, kind, _, name := identity(o)
	return GitObj{APIVersion: api, Kind: kind, Namespace: objectNamespace(o), Name: name}
}

// GitSyncResult is what one sync applied and pruned.
type GitSyncResult struct {
	Commit  string   `json:"commit"`
	Changes []Change `json:"changes"`
	Pruned  []GitObj `json:"pruned"`
	DryRun  bool     `json:"dryRun"`
}

// runSync applies a deployment's manifests as a person; with dryRun it
// only previews.
func (m *Module) runSync(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access, s GitSync, dryRun bool) (GitSyncResult, error) {
	res := GitSyncResult{Changes: []Change{}, Pruned: []GitObj{}, DryRun: dryRun}
	if !m.gitAllowed(ctx, a, s.Repository) {
		return res, errors.New("You may not read Git repository " + s.Repository)
	}
	sha, objects, err := m.readManifests(ctx, s.Repository, s.Commit, s.Path, s.Namespace, s.ID)
	res.Commit = sha
	if err != nil {
		return res, err
	}
	if err := authorizeObjects(a, objects); err != nil {
		return res, err
	}
	if err := m.checkObjects(ctx, e.ID, a, objects); err != nil {
		return res, err
	}
	reveal := true
	for _, o := range objects {
		if ns := objectNamespace(o); ns != "" && !a.Can(VerbSecrets, ns) {
			reveal = false
		}
	}
	if res.Changes, err = m.ApplyObjects(ctx, e.ID, objects, ApplyOptions{DryRun: dryRun, Show: true, Reveal: reveal}, nil); err != nil {
		return res, err
	}
	if s.Prune {
		want := map[GitObj]bool{}
		for _, o := range objects {
			want[objRef(o)] = true
		}
		cache := map[string]map[string]resourceInfo{}
		for _, old := range s.Objects {
			if want[old] {
				continue
			}
			info, base, err := m.discover(ctx, e, c, old.APIVersion, old.Kind, cache)
			if err != nil {
				continue
			}
			p := objectPath(base, info, old.Namespace, old.Name)
			var live map[string]any
			if err := m.request(ctx, e, c, "GET", p, "", nil, &live); err != nil {
				continue
			}
			// Only objects this deployment made are pruned.
			if metaOf(live).Labels[gitopsLabel] != s.ID {
				continue
			}
			if !dryRun {
				if err := m.request(ctx, e, c, "DELETE", p+"?propagationPolicy=Background", "", nil, nil); err != nil && !notFound(err) {
					return res, fmt.Errorf("pruning %s %s: %w", old.Kind, old.Name, err)
				}
			}
			res.Pruned = append(res.Pruned, old)
		}
	}
	return res, nil
}

// syncAs runs a deployment as its owner and records the result.
func (m *Module) syncAs(ctx context.Context, env, id string, force bool) (GitSyncResult, error) {
	var owner string
	if err := m.DB.QueryRow(ctx, `SELECT coalesce(owner_id::text,'') FROM kube_git_syncs WHERE id::text=$1 AND environment_id::text=$2`, id, env).Scan(&owner); err != nil {
		return GitSyncResult{}, errors.New("GitOps deployment not found")
	}
	s, err := m.gitSync(ctx, env, id)
	if err != nil {
		return GitSyncResult{}, errors.New("GitOps deployment not found")
	}
	res, err := func() (GitSyncResult, error) {
		u, err := m.activeUser(ctx, owner)
		if err != nil {
			return GitSyncResult{}, err
		}
		if !force && !s.Heal && s.Commit == "" && m.GitHead != nil {
			if head, err := m.GitHead(ctx, s.Repository); err == nil && head == s.LastCommit {
				return GitSyncResult{Commit: head, Changes: []Change{}, Pruned: []GitObj{}}, errUnchanged
			}
		}
		e, c, err := m.Environments.Get(ctx, env)
		if err != nil {
			return GitSyncResult{}, errors.New("The cluster is no longer connected")
		}
		return m.runSync(platform.WithUser(ctx, u), e, c, m.AccessFor(ctx, u, env), s, false)
	}()
	if errors.Is(err, errUnchanged) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_git_syncs SET last_check=now() WHERE id::text=$1`, id)
		return res, nil
	}
	result, log := "", []string{}
	if err != nil {
		result = err.Error()
	} else {
		changed := 0
		for _, ch := range res.Changes {
			if ch.Action != "unchanged" {
				changed++
				log = append(log, ch.Action+" "+ch.Kind+" "+strings.Trim(ch.Namespace+"/"+ch.Name, "/"))
			}
		}
		for _, p := range res.Pruned {
			log = append(log, "prune "+p.Kind+" "+strings.Trim(p.Namespace+"/"+p.Name, "/"))
		}
		result = fmt.Sprintf("Applied %s: %d changed, %d unchanged, %d pruned", shortSHA(res.Commit), changed, len(res.Changes)-changed, len(res.Pruned))
	}
	objects := []GitObj{}
	for _, ch := range res.Changes {
		objects = append(objects, GitObj{Kind: ch.Kind, Namespace: ch.Namespace, Name: ch.Name})
	}
	if err == nil {
		// Keep apiVersions for pruning: read them from the manifests.
		_, current, _ := m.readManifests(ctx, s.Repository, res.Commit, s.Path, s.Namespace, s.ID)
		objects = objects[:0]
		for _, o := range current {
			objects = append(objects, objRef(o))
		}
		raw, _ := json.Marshal(objects)
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_git_syncs SET last_check=now(),last_commit=$2,last_result=$3,last_log=$4,objects=$5 WHERE id::text=$1`, id, res.Commit, result, strings.Join(log, "\n"), raw)
	} else {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_git_syncs SET last_check=now(),last_result=$2 WHERE id::text=$1`, id, result)
	}
	outcome := map[bool]string{true: "success", false: "failure"}[err == nil]
	m.systemAudit(ctx, "kubernetes.gitops.sync", env, outcome, map[string]any{"deployment": s.Name, "commit": res.Commit, "result": result, "owner": owner})
	return res, err
}

var errUnchanged = errors.New("unchanged")

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func (m *Module) listGitSyncs(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	a := m.AccessFor(r.Context(), platform.CurrentUser(r), e.ID)
	if !a.Any() {
		platform.Error(w, 403, "You have no access to this cluster")
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+syncColumns+` FROM kube_git_syncs s LEFT JOIN users u ON u.id=s.owner_id WHERE s.environment_id=$1 ORDER BY s.name`, e.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read GitOps deployments")
		return
	}
	defer rows.Close()
	out := []GitSync{}
	for rows.Next() {
		if s, err := scanSync(rows); err == nil && a.Can(VerbRead, s.Namespace) {
			out = append(out, s)
		}
	}
	rows.Close()
	// Helm releases WeManageIt installed are the other GitOps source.
	releases := []GitRelease{}
	for key, src := range m.installedSources(r.Context(), e.ID) {
		ns, name, _ := strings.Cut(key, "/")
		if a.Can(VerbRead, ns) {
			releases = append(releases, GitRelease{Namespace: ns, Release: name, Source: src})
		}
	}
	sort.Slice(releases, func(i, j int) bool {
		return releases[i].Namespace+"/"+releases[i].Release < releases[j].Namespace+"/"+releases[j].Release
	})
	platform.JSON(w, 200, GitOps{Deployments: out, Releases: releases})
}

// GitOps lists a cluster's GitOps deployments and the Helm releases
// WeManageIt installed with their sources.
type GitOps struct {
	Deployments []GitSync    `json:"deployments"`
	Releases    []GitRelease `json:"releases"`
}

type GitRelease struct {
	Namespace string     `json:"namespace"`
	Release   string     `json:"release"`
	Source    HelmSource `json:"source"`
}

func (m *Module) syncInput(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, Access, GitSyncInput, bool) {
	var in GitSyncInput
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return e, c, Access{}, in, false
	}
	if !platform.Decode(w, r, &in) {
		return e, c, Access{}, in, false
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return e, c, Access{}, in, false
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, in.Namespace)
	if ok && !m.gitAllowed(r.Context(), a, in.Repository) {
		platform.Error(w, 403, "You may not read Git repository "+in.Repository)
		return e, c, a, in, false
	}
	return e, c, a, in, ok
}

func (in GitSyncInput) sync(id string) GitSync {
	return GitSync{ID: id, Name: in.Name, Repository: in.Repository, Path: in.Path, Commit: in.Commit, Namespace: in.Namespace, Prune: in.Prune, Auto: in.Auto, Heal: in.Heal, Objects: []GitObj{}}
}

// previewGitSync shows what a deployment would apply, without saving it.
func (m *Module) previewGitSync(w http.ResponseWriter, r *http.Request) {
	e, c, a, in, ok := m.syncInput(w, r)
	if !ok {
		return
	}
	s := in.sync("preview")
	if id := r.URL.Query().Get("sync"); id != "" {
		if old, err := m.gitSync(r.Context(), e.ID, id); err == nil {
			s.ID, s.Objects = old.ID, old.Objects
		}
	}
	res, err := m.runSync(r.Context(), e, c, a, s, true)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

func (m *Module) saveGitSync(w http.ResponseWriter, r *http.Request) {
	e, _, a, in, ok := m.syncInput(w, r)
	if !ok {
		return
	}
	_ = a
	ctx := r.Context()
	id := r.PathValue("sync")
	u := platform.CurrentUser(r)
	if id == "" {
		id = platform.ID()
		if _, err := m.DB.Exec(ctx, `INSERT INTO kube_git_syncs(id,environment_id,name,repository,path,commit_pin,namespace,prune,auto,heal,owner_id,hook_secret) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,$12)`,
			id, e.ID, in.Name, in.Repository, in.Path, in.Commit, in.Namespace, in.Prune, in.Auto, in.Heal, u.ID, m.sealHook()); err != nil {
			platform.Error(w, 409, "A GitOps deployment named "+in.Name+" exists")
			return
		}
	} else {
		old, err := m.gitSync(ctx, e.ID, id)
		if err != nil {
			platform.Error(w, 404, "GitOps deployment not found")
			return
		}
		// Changing it needs deploy where it deploys now, too.
		if _, ok := m.allow(w, r, e.ID, VerbDeploy, old.Namespace); !ok {
			return
		}
		if _, err := m.DB.Exec(ctx, `UPDATE kube_git_syncs SET name=$3,repository=$4,path=$5,commit_pin=$6,namespace=$7,prune=$8,auto=$9,heal=$10,owner_id=NULLIF($11,'')::uuid WHERE id::text=$1 AND environment_id=$2`,
			id, e.ID, in.Name, in.Repository, in.Path, in.Commit, in.Namespace, in.Prune, in.Auto, in.Heal, u.ID); err != nil {
			platform.Error(w, 409, "A GitOps deployment named "+in.Name+" exists")
			return
		}
	}
	m.auditDetails(r, "kubernetes.gitops.save", e.ID, in)
	res, err := m.syncAs(ctx, e.ID, id, true)
	out := map[string]any{"id": id, "result": res}
	if err != nil {
		out["problem"] = err.Error()
	}
	platform.JSON(w, 200, out)
}

func (m *Module) syncNow(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	s, err := m.gitSync(r.Context(), e.ID, r.PathValue("sync"))
	if err != nil {
		platform.Error(w, 404, "GitOps deployment not found")
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbOperate, s.Namespace); !ok {
		return
	}
	res, err := m.syncAs(r.Context(), e.ID, s.ID, true)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

// deleteGitSync removes a deployment; with prune=true its objects too.
func (m *Module) deleteGitSync(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	s, err := m.gitSync(r.Context(), e.ID, r.PathValue("sync"))
	if err != nil {
		platform.Error(w, 404, "GitOps deployment not found")
		return
	}
	a, ok := m.allow(w, r, e.ID, VerbDeploy, s.Namespace)
	if !ok {
		return
	}
	removed := []GitObj{}
	if r.URL.Query().Get("prune") == "true" {
		cache := map[string]map[string]resourceInfo{}
		for _, o := range s.Objects {
			verb := VerbDeploy
			if o.Namespace == "" || adminKinds[o.Kind] {
				verb = VerbManage
			}
			if !a.Can(verb, o.Namespace) {
				platform.Error(w, 403, "Your role does not allow removing "+o.Kind+" "+o.Name)
				return
			}
			info, base, err := m.discover(r.Context(), e, c, o.APIVersion, o.Kind, cache)
			if err != nil {
				continue
			}
			p := objectPath(base, info, o.Namespace, o.Name)
			var live map[string]any
			if m.request(r.Context(), e, c, "GET", p, "", nil, &live) == nil && metaOf(live).Labels[gitopsLabel] == s.ID {
				if err := m.request(r.Context(), e, c, "DELETE", p+"?propagationPolicy=Background", "", nil, nil); err == nil {
					removed = append(removed, o)
				}
			}
		}
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_git_syncs WHERE id::text=$1`, s.ID)
	m.auditDetails(r, "kubernetes.gitops.delete", e.ID, map[string]any{"deployment": s.Name, "removed": removed})
	platform.JSON(w, 200, map[string]any{"removed": removed})
}

func (m *Module) gitSyncHook(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	s, err := m.gitSync(r.Context(), e.ID, r.PathValue("sync"))
	if err != nil {
		platform.Error(w, 404, "GitOps deployment not found")
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbDeploy, s.Namespace); !ok {
		return
	}
	var sealed string
	_ = m.DB.QueryRow(r.Context(), `SELECT hook_secret FROM kube_git_syncs WHERE id::text=$1`, s.ID).Scan(&sealed)
	m.auditDetails(r, "kubernetes.gitops.hook.read", e.ID, map[string]string{"deployment": s.Name})
	platform.JSON(w, 200, map[string]string{"path": s.HookPath, "secret": m.storedValues(sealed)})
}

// deliverGitSync syncs a deployment when its repository or CI calls.
func (m *Module) deliverGitSync(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var env, sealed string
	if err := m.DB.QueryRow(r.Context(), `SELECT environment_id::text,hook_secret FROM kube_git_syncs WHERE id::text=$1`, r.PathValue("id")).Scan(&env, &sealed); err != nil ||
		!checkHook(m.storedValues(sealed), body, r.Header, r.URL.Query().Get("token")) {
		platform.Error(w, 404, "Webhook not found")
		return
	}
	if claimed, err := m.claimHook(r.Context(), "kube_git_syncs", r.PathValue("id")); err != nil {
		platform.Error(w, 503, "Webhook storage unavailable")
		return
	} else if !claimed {
		platform.Error(w, 429, "Webhook called less than 5 seconds ago")
		return
	}
	res, err := m.syncAs(r.Context(), env, r.PathValue("id"), true)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]any{"commit": res.Commit, "changes": len(res.Changes), "pruned": len(res.Pruned)})
}

// reconcileSyncs syncs automatic deployments that are due.
func (m *Module) reconcileSyncs(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id::text FROM kube_git_syncs WHERE auto AND (last_check IS NULL OR last_check < now() - make_interval(secs => $1))
 ORDER BY last_check NULLS FIRST LIMIT 20`, m.checkEvery().Seconds())
	if err != nil {
		return
	}
	due := [][2]string{}
	for rows.Next() {
		var id, env string
		if rows.Scan(&id, &env) == nil {
			due = append(due, [2]string{id, env})
		}
	}
	rows.Close()
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		_, _ = m.syncAs(ctx, d[1], d[0], false)
	}
}

// GitSyncRef names a GitOps deployment of a cluster.
type GitSyncRef struct {
	ID, Name, Environment string
	Heal                  bool
}

// GitSyncRefs lists every cluster's GitOps deployments (for compliance
// drift).
func (m *Module) GitSyncRefs(ctx context.Context) ([]GitSyncRef, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,environment_id::text,heal FROM kube_git_syncs ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GitSyncRef{}
	for rows.Next() {
		var s GitSyncRef
		if err = rows.Scan(&s.ID, &s.Name, &s.Environment, &s.Heal); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// GitSyncDiff dry-runs a deployment as its owner: what syncing it now
// would create or change in the cluster. Nothing is applied.
func (m *Module) GitSyncDiff(ctx context.Context, env, id string) ([]Change, error) {
	var owner string
	if err := m.DB.QueryRow(ctx, `SELECT coalesce(owner_id::text,'') FROM kube_git_syncs WHERE id::text=$1 AND environment_id::text=$2`, id, env).Scan(&owner); err != nil {
		return nil, errors.New("GitOps deployment not found")
	}
	s, err := m.gitSync(ctx, env, id)
	if err != nil {
		return nil, errors.New("GitOps deployment not found")
	}
	u, err := m.activeUser(ctx, owner)
	if err != nil {
		return nil, err
	}
	e, c, err := m.Environments.Get(ctx, env)
	if err != nil {
		return nil, errors.New("The cluster is no longer connected")
	}
	res, err := m.runSync(ctx, e, c, m.AccessFor(ctx, u, env), s, true)
	return res.Changes, err
}

// SyncGitNow syncs a GitOps deployment now, as its owner (a compliance
// remediation of drift).
func (m *Module) SyncGitNow(ctx context.Context, env, id string) error {
	_, err := m.syncAs(ctx, env, id, true)
	return err
}
