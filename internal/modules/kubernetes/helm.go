package kubernetes

import (
	buf "bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Helm releases installed and upgraded by WeManageIt. Charts come from a
// repository (classic or OCI, downloaded here and handed to helm as a
// local archive, so credentials never reach helm's command line) or from
// a folder of a Git repository. The source and values are kept, so a
// release can follow new chart versions or commits, and be checked
// against its source.

const helmSourceSchema = `CREATE TABLE IF NOT EXISTS kube_helm_sources(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 namespace text NOT NULL,release text NOT NULL,source jsonb NOT NULL,vals text NOT NULL DEFAULT '',owner_id uuid REFERENCES users(id) ON DELETE SET NULL,
 hook_secret text NOT NULL DEFAULT '',deployed_version text NOT NULL DEFAULT '',deployed_commit text NOT NULL DEFAULT '',last_check timestamptz,
 last_result text NOT NULL DEFAULT '',updated_at timestamptz NOT NULL DEFAULT now(),UNIQUE(environment_id,namespace,release));
ALTER TABLE kube_helm_sources ADD COLUMN IF NOT EXISTS hook_at timestamptz;`

// GitChart is a chart in a folder of a saved Git repository.
type GitChart struct {
	Repository string `json:"repository"`
	Path       string `json:"path"`
	// Commit pins a commit; empty follows the repository's branch.
	Commit string `json:"commit"`
}

// HelmSource is where a release's chart comes from.
type HelmSource struct {
	ID         string `json:"id,omitempty"`
	Repository string `json:"repository"`
	Chart      string `json:"chart"`
	// Version pins a chart version; empty takes the latest.
	Version string    `json:"version"`
	Git     *GitChart `json:"git"`
	// Follow upgrades the release when a newer chart version (with no
	// pinned version) or a new commit appears.
	Follow bool `json:"follow"`
	// Enforce upgrades the release again when it drifts from its source.
	Enforce bool `json:"enforce"`
	// Status, kept by WeManageIt.
	DeployedVersion string     `json:"deployedVersion,omitempty"`
	DeployedCommit  string     `json:"deployedCommit,omitempty"`
	LastCheck       *time.Time `json:"lastCheck,omitempty"`
	LastResult      string     `json:"lastResult,omitempty"`
	Owner           string     `json:"owner,omitempty"`
	HookPath        string     `json:"hookPath,omitempty"`
}

// ReleaseInput installs or upgrades a release.
type ReleaseInput struct {
	Name   string     `json:"name"`
	Source HelmSource `json:"source"`
	// Values override the chart's defaults, as YAML.
	Values string `json:"values"`
	// ReuseValues keeps the values the release was last deployed with by
	// WeManageIt, for people who may not read them.
	ReuseValues bool `json:"reuseValues"`
}

// ReleaseResult is a preview or an install.
type ReleaseResult struct {
	Manifest string      `json:"manifest"`
	Objects  []AppObject `json:"objects"`
	Version  string      `json:"version"`
	Commit   string      `json:"commit,omitempty"`
	Output   string      `json:"output,omitempty"`
}

func (s *HelmSource) validate() error {
	if s.Git != nil {
		if !dnsName.MatchString(s.Git.Repository) && !uuidLike.MatchString(s.Git.Repository) {
			return errors.New("Name the Git repository")
		}
		p := strings.Trim(s.Git.Path, "/")
		if p == "" || strings.Contains(p, "..") || len(p) > 512 {
			return errors.New("Name the chart's folder in the repository")
		}
		s.Git.Path = p
		if s.Git.Commit != "" && !commitSHA.MatchString(s.Git.Commit) {
			return errors.New("A pinned commit is a full SHA")
		}
		s.Repository, s.Chart, s.Version = "", "", ""
		return nil
	}
	if s.Repository == "" || !chartName.MatchString(s.Chart) {
		return errors.New("Choose a repository and chart, or a Git folder")
	}
	if len(s.Version) > 128 {
		return errors.New("Invalid chart version")
	}
	return nil
}

func (in *ReleaseInput) validate() error {
	if !dnsLabel.MatchString(in.Name) || len(in.Name) > 53 {
		return errors.New("A release name is lower-case letters, digits and dashes, up to 53 characters")
	}
	if len(in.Values) > 1<<20 {
		return errors.New("Values are at most 1 MiB")
	}
	var v any
	if err := yaml.Unmarshal([]byte(in.Values), &v); err != nil {
		return fmt.Errorf("The values are not valid YAML: %v", err)
	}
	if v != nil {
		if _, ok := v.(map[string]any); !ok {
			return errors.New("The values are a YAML map")
		}
	}
	return in.Source.validate()
}

// workdir is a private folder for one helm run, removed afterwards.
type workdir struct{ dir string }

func newWorkdir() (*workdir, error) {
	dir, err := os.MkdirTemp("", "wmi-helm-")
	if err != nil {
		return nil, err
	}
	return &workdir{dir}, nil
}

func (w *workdir) path(name string) string { return filepath.Join(w.dir, name) }
func (w *workdir) write(name string, data []byte) (string, error) {
	p := w.path(name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, data, 0o600)
}
func (w *workdir) close() { _ = os.RemoveAll(w.dir) }

// helmKubeconfig writes a kubeconfig for a directly connected cluster.
func helmKubeconfig(e environments.Environment, c *environments.TLSCredentials) ([]byte, error) {
	if strings.HasPrefix(e.Endpoint, "agent://") {
		return nil, errors.New("Clusters connected through an agent are read-only; connect this cluster with credentials to install charts")
	}
	cluster := map[string]any{"server": strings.TrimRight(e.Endpoint, "/")}
	user := map[string]any{}
	if c != nil {
		if c.CA != "" {
			cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString([]byte(c.CA))
		}
		if c.Token != "" {
			user["token"] = c.Token
		}
		if c.Certificate != "" {
			user["client-certificate-data"] = base64.StdEncoding.EncodeToString([]byte(c.Certificate))
			user["client-key-data"] = base64.StdEncoding.EncodeToString([]byte(c.Key))
		}
	}
	cfg := map[string]any{"apiVersion": "v1", "kind": "Config", "current-context": "wmi",
		"clusters": []any{map[string]any{"name": "wmi", "cluster": cluster}}, "users": []any{map[string]any{"name": "wmi", "user": user}},
		"contexts": []any{map[string]any{"name": "wmi", "context": map[string]any{"cluster": "wmi", "user": "wmi"}}}}
	return yaml.Marshal(cfg)
}

// helm runs the helm binary in a work folder with the cluster's kubeconfig.
func (m *Module) helm(ctx context.Context, w *workdir, e environments.Environment, c *environments.TLSCredentials, args ...string) (string, error) {
	bin := m.HelmBin
	if bin == "" {
		bin = "helm"
	}
	env := []string{"HOME=" + w.dir, "HELM_CACHE_HOME=" + w.path("cache"), "HELM_CONFIG_HOME=" + w.path("config"), "HELM_DATA_HOME=" + w.path("data"),
		"PATH=" + os.Getenv("PATH"), "HELM_NO_PLUGINS=1"}
	if k := os.Getenv("WMI_FAKE_HELM"); k != "" {
		env = append(env, "WMI_FAKE_HELM="+k)
	}
	if e.Endpoint != "" {
		cfg, err := helmKubeconfig(e, c)
		if err != nil {
			return "", err
		}
		p, err := w.write("kubeconfig", cfg)
		if err != nil {
			return "", err
		}
		env = append(env, "KUBECONFIG="+p)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env, cmd.Dir = env, w.dir
	var stdout, stderr buf.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("The helm program is not installed on Core")
		}
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 4000 {
			msg = msg[len(msg)-4000:]
		}
		return stdout.String(), fmt.Errorf("helm %s failed: %s", args[0], firstOf(msg, err.Error()))
	}
	return stdout.String(), nil
}

// fetchChart puts a source's chart in the work folder and returns its
// path, version and commit.
func (m *Module) fetchChart(ctx context.Context, w *workdir, s HelmSource) (string, string, string, error) {
	if s.Git != nil {
		if m.GitFiles == nil {
			return "", "", "", errors.New("Git repositories are unavailable")
		}
		commit, files, err := m.GitFiles(ctx, s.Git.Repository, s.Git.Commit, s.Git.Path)
		if err != nil {
			return "", "", "", err
		}
		if _, ok := files["Chart.yaml"]; !ok {
			return "", "", "", errors.New(s.Git.Path + " has no Chart.yaml")
		}
		for name, data := range files {
			if strings.Contains(name, "..") {
				continue
			}
			if _, err := w.write(filepath.Join("chart", filepath.FromSlash(name)), data); err != nil {
				return "", "", "", err
			}
		}
		var meta struct{ Version string }
		_ = yaml.Unmarshal(files["Chart.yaml"], &meta)
		return w.path("chart"), meta.Version, commit, nil
	}
	repo, err := m.helmRepo(ctx, s.Repository)
	if err != nil {
		return "", "", "", err
	}
	ver := s.Version
	if ver == "" {
		ver, err = m.latest(ctx, repo, s.Chart)
		if err != nil {
			return "", "", "", err
		}
	}
	archive, err := m.chartArchive(ctx, repo, s.Chart, ver)
	if err != nil {
		return "", "", "", err
	}
	p, err := w.write("chart.tgz", archive)
	return p, ver, "", err
}

// latest is a chart's newest version that is not a pre-release.
func (m *Module) latest(ctx context.Context, repo HelmRepo, chart string) (string, error) {
	var versions []ChartVersion
	var err error
	if repo.OCI {
		versions, err = m.ociVersions(ctx, repo, chart)
	} else {
		var idx map[string][]ChartVersion
		if idx, err = m.index(ctx, repo); err == nil {
			versions = idx[chart]
		}
	}
	if err != nil {
		return "", err
	}
	for _, v := range versions {
		if !strings.Contains(v.Version, "-") && !v.Deprecated {
			return v.Version, nil
		}
	}
	if len(versions) > 0 {
		return versions[0].Version, nil
	}
	return "", fmt.Errorf("The repository has no chart %s", chart)
}

// render runs helm template for a release.
func (m *Module) render(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns string, in ReleaseInput) (ReleaseResult, error) {
	w, err := newWorkdir()
	if err != nil {
		return ReleaseResult{}, err
	}
	defer w.close()
	chart, ver, commit, err := m.fetchChart(ctx, w, in.Source)
	if err != nil {
		return ReleaseResult{}, err
	}
	values, err := w.write("values.yaml", []byte(in.Values))
	if err != nil {
		return ReleaseResult{}, err
	}
	out, err := m.helm(ctx, w, environments.Environment{}, nil, "template", in.Name, chart, "--namespace", ns, "--values", values, "--include-crds")
	if err != nil {
		return ReleaseResult{}, err
	}
	return ReleaseResult{Manifest: out, Objects: manifestObjects(out), Version: ver, Commit: commit}, nil
}

// gitAllowed reports whether a person may use a saved Git repository:
// administrators, and people with read on it.
func (m *Module) gitAllowed(ctx context.Context, a Access, repository string) bool {
	if a.userRole == "admin" {
		return true
	}
	if m.GitID == nil || m.IAMLevel == nil {
		return false
	}
	id, err := m.GitID(ctx, repository)
	if err != nil {
		return false
	}
	level, _ := m.IAMLevel(ctx, a.userID, "repository", id)
	return level != ""
}

// checkRelease renders a release and checks its objects for a person.
func (m *Module) checkRelease(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access, ns string, in ReleaseInput) (ReleaseResult, int, error) {
	if in.Source.Git != nil && !m.gitAllowed(ctx, a, in.Source.Git.Repository) {
		return ReleaseResult{}, 403, errors.New("You may not read Git repository " + in.Source.Git.Repository)
	}
	res, err := m.render(ctx, e, c, ns, in)
	if err != nil {
		return res, 502, err
	}
	objects, err := ParseManifests(res.Manifest, ns)
	if err != nil {
		return res, 409, fmt.Errorf("The chart rendered an unreadable manifest: %w", err)
	}
	if err := authorizeObjects(a, objects); err != nil {
		return res, 403, err
	}
	if err := m.checkObjects(ctx, e.ID, a, objects); err != nil {
		return res, 409, err
	}
	return res, 0, nil
}

func (m *Module) releaseScope(w http.ResponseWriter, r *http.Request) (environments.Environment, *environments.TLSCredentials, string, Access, ReleaseInput, bool) {
	var in ReleaseInput
	e, c, ns, a, ok := m.formScope(w, r)
	if !ok {
		return e, c, ns, a, in, false
	}
	if !platform.Decode(w, r, &in) {
		return e, c, ns, a, in, false
	}
	if name := r.PathValue("name"); name != "" {
		in.Name = name
	}
	if in.ReuseValues {
		var sealed string
		if err := m.DB.QueryRow(r.Context(), `SELECT vals FROM kube_helm_sources WHERE environment_id=$1 AND namespace=$2 AND release=$3`, e.ID, ns, in.Name).Scan(&sealed); err != nil {
			platform.Error(w, 400, "WeManageIt has no values recorded for this release")
			return e, c, ns, a, in, false
		}
		in.Values = m.storedValues(sealed)
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return e, c, ns, a, in, false
	}
	return e, c, ns, a, in, true
}

func (m *Module) previewRelease(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, in, ok := m.releaseScope(w, r)
	if !ok {
		return
	}
	res, code, err := m.checkRelease(r.Context(), e, c, a, ns, in)
	if err != nil {
		platform.Error(w, code, err.Error())
		return
	}
	if !a.Can(VerbSecrets, ns) {
		res.Manifest = maskManifest(res.Manifest)
	}
	platform.JSON(w, 200, res)
}

// deploy installs or upgrades a release with helm from the chart fetch
// names, for person a, and records in.Source as the release's source. The
// chart is fetched once (a Git chart at one commit), rendered and checked,
// and that checked manifest is what gets installed: a post-renderer hands
// Helm the checked objects in place of its own render, so lookups and
// .Capabilities at install time change nothing. Helm runs as the person
// (impersonated) where the cluster keeps role bindings, so hooks and
// lookups are the cluster's to authorize; without bindings, people who are
// not cluster administrators install without hooks. It returns an HTTP
// status for errors.
func (m *Module) deploy(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access, ns string, in ReleaseInput, fetch HelmSource, owner platform.User) (ReleaseResult, int, error) {
	if in.Source.Git != nil && !m.gitAllowed(ctx, a, in.Source.Git.Repository) {
		return ReleaseResult{}, 403, errors.New("You may not read Git repository " + in.Source.Git.Repository)
	}
	w, err := newWorkdir()
	if err != nil {
		return ReleaseResult{}, 500, err
	}
	defer w.close()
	chart, ver, commit, err := m.fetchChart(ctx, w, fetch)
	if err != nil {
		return ReleaseResult{}, 502, err
	}
	values, err := w.write("values.yaml", []byte(in.Values))
	if err != nil {
		return ReleaseResult{}, 500, err
	}
	manifest, err := m.helm(ctx, w, environments.Environment{}, nil, "template", in.Name, chart, "--namespace", ns, "--values", values, "--include-crds")
	if err != nil {
		return ReleaseResult{}, 502, err
	}
	objects, err := ParseManifests(manifest, ns)
	if err != nil {
		return ReleaseResult{}, 409, fmt.Errorf("The chart rendered an unreadable manifest: %w", err)
	}
	if err := authorizeObjects(a, objects); err != nil {
		return ReleaseResult{}, 403, err
	}
	if err := m.checkWrite(platform.WithUser(ctx, owner), e.ID, a, objects); err != nil {
		return ReleaseResult{}, 409, err
	}
	if err := m.admitImages(ctx, e.ID, objects); err != nil {
		return ReleaseResult{}, 409, err
	}
	installed, hooks := installedManifest(manifest)
	checked, err := w.write("checked.yaml", []byte(installed))
	if err != nil {
		return ReleaseResult{}, 500, err
	}
	renderer := m.PostRenderer
	if renderer == "" {
		if renderer, err = os.Executable(); err != nil {
			return ReleaseResult{}, 500, err
		}
	}
	args := []string{"upgrade", "--install", in.Name, chart, "--namespace", ns, "--values", values, "--history-max", "10",
		"--post-renderer", renderer, "--post-renderer-args", PostRenderCommand, "--post-renderer-args", checked}
	header, err := m.impersonation(ctx, e, c, a)
	if err != nil {
		return ReleaseResult{}, 502, err
	}
	if user := header.Get("Impersonate-User"); user != "" {
		args = append(args, "--kube-as-user", user)
		for _, g := range header.Values("Impersonate-Group") {
			args = append(args, "--kube-as-group", g)
		}
	} else if !a.Admin {
		// Hooks are rendered again at install and would run with the
		// connection's credentials.
		if hooks {
			return ReleaseResult{}, 409, errors.New("This chart has hooks, which this cluster could only run with WeManageIt's own credentials. Turn on role bindings for the cluster, or ask a cluster administrator to install it")
		}
		args = append(args, "--no-hooks")
	}
	out, err := m.helm(ctx, w, e, c, args...)
	res := ReleaseResult{Version: ver, Commit: commit, Output: strings.TrimSpace(out)}
	if err != nil {
		return res, 502, err
	}
	src := in.Source
	src.ID, src.DeployedVersion, src.DeployedCommit, src.LastCheck, src.LastResult, src.Owner, src.HookPath = "", "", "", nil, "", "", ""
	raw, _ := json.Marshal(src)
	sealed := ""
	if in.Values != "" && m.Vault != nil {
		sealed = m.Vault.Seal(in.Values)
	}
	_, err = m.DB.Exec(ctx, `INSERT INTO kube_helm_sources(id,environment_id,namespace,release,source,vals,owner_id,hook_secret,deployed_version,deployed_commit,last_check,last_result)
 VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8,$9,$10,now(),'Deployed')
 ON CONFLICT(environment_id,namespace,release) DO UPDATE SET source=EXCLUDED.source,vals=EXCLUDED.vals,owner_id=EXCLUDED.owner_id,deployed_version=EXCLUDED.deployed_version,
 deployed_commit=EXCLUDED.deployed_commit,last_check=now(),last_result='Deployed',updated_at=now()`,
		platform.ID(), e.ID, ns, in.Name, raw, sealed, owner.ID, m.sealHook(), ver, commit)
	if err != nil {
		return res, 500, err
	}
	return res, 0, nil
}

// PostRenderCommand is the argument that makes Core's binary Helm's
// post-renderer (PostRender).
const PostRenderCommand = "helm-post-render"

// PostRender is Helm's post-renderer for deploy: it discards Helm's render
// on stdin and writes the checked manifest in the file args[0] instead. It
// returns the exit code.
func PostRender(args []string, stdin io.Reader, stdout io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: helm-post-render <checked manifest>")
		return 2
	}
	_, _ = io.Copy(io.Discard, stdin)
	b, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(os.Stderr, "The checked manifest could not be read:", err)
		return 1
	}
	if _, err := stdout.Write(b); err != nil {
		return 1
	}
	return 0
}

// installedManifest is the part of a `helm template --include-crds` render
// that Helm installs as the release's resources (and post-renders): the
// render without hooks and without the CRDs from a chart's crds directory,
// which Helm installs on its own. hooks reports whether the render has any.
func installedManifest(manifest string) (string, bool) {
	var out strings.Builder
	hooks := false
	for _, doc := range splitDocuments(manifest) {
		source := ""
		for _, line := range strings.Split(doc, "\n") {
			if s, ok := strings.CutPrefix(strings.TrimSpace(line), "# Source: "); ok {
				source = s
				break
			}
		}
		if strings.Contains(source, "/crds/") && !strings.Contains(source, "/templates/") {
			continue
		}
		var meta struct {
			Metadata struct {
				Annotations map[string]any `yaml:"annotations"`
			} `yaml:"metadata"`
		}
		_ = yaml.Unmarshal([]byte(doc), &meta)
		if h, _ := meta.Metadata.Annotations["helm.sh/hook"].(string); strings.TrimSpace(h) != "" {
			hooks = true
			continue
		}
		if strings.TrimSpace(doc) == "" {
			continue
		}
		out.WriteString("---\n")
		out.WriteString(strings.TrimRight(doc, "\n"))
		out.WriteString("\n")
	}
	return out.String(), hooks
}

// splitDocuments splits a YAML stream at its "---" separator lines.
func splitDocuments(manifest string) []string {
	docs, cur := []string{}, []string{}
	for _, line := range strings.Split(strings.ReplaceAll(manifest, "\r\n", "\n"), "\n") {
		if strings.TrimRight(line, " \t") == "---" {
			docs = append(docs, strings.Join(cur, "\n"))
			cur = cur[:0]
			continue
		}
		cur = append(cur, line)
	}
	return append(docs, strings.Join(cur, "\n"))
}

func (m *Module) sealHook() string {
	if m.Vault == nil {
		return ""
	}
	return m.Vault.Seal(strings.ReplaceAll(platform.ID(), "-", ""))
}

// installRelease installs a new release (409 when it exists) or upgrades
// one (PUT).
func (m *Module) installRelease(w http.ResponseWriter, r *http.Request) {
	e, c, ns, a, in, ok := m.releaseScope(w, r)
	if !ok {
		return
	}
	if in.Source.Git == nil {
		if err := a.gitOnly("helm", ns); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	ctx := r.Context()
	existing, _ := m.helmRecords(ctx, e, c, ns, in.Name)
	if r.Method == "POST" && len(existing) > 0 {
		platform.Error(w, 409, "Release "+in.Name+" already exists in "+ns)
		return
	}
	if r.Method == "PUT" && len(existing) == 0 {
		platform.Error(w, 404, "Release not found")
		return
	}
	res, code, err := m.deploy(ctx, e, c, a, ns, in, in.Source, platform.CurrentUser(r))
	if err != nil && code != 502 && code != 500 {
		platform.Error(w, code, err.Error())
		return
	}
	action := map[bool]string{true: "install", false: "upgrade"}[r.Method == "POST"]
	src := in.Source.Repository + "/" + in.Source.Chart
	if in.Source.Git != nil {
		src = "git " + in.Source.Git.Repository + ":" + in.Source.Git.Path
	}
	details := map[string]any{"namespace": ns, "release": in.Name, "source": src, "version": res.Version, "commit": res.Commit}
	if err != nil {
		entry := platform.Entry(r, "kubernetes.helm."+action, e.ID, "failure", details)
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, entry)
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.helm."+action, e.ID, details)
	platform.JSON(w, 200, res)
}

func (m *Module) uninstallRelease(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	_ = a
	records, err := m.helmRecords(r.Context(), e, c, ns, name)
	if err != nil || len(records) == 0 {
		platform.Error(w, 404, "Release not found")
		return
	}
	wd, err := newWorkdir()
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	defer wd.close()
	if _, err := m.helm(r.Context(), wd, e, c, "uninstall", name, "--namespace", ns); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM kube_helm_sources WHERE environment_id=$1 AND namespace=$2 AND release=$3`, e.ID, ns, name)
	m.auditDetails(r, "kubernetes.helm.uninstall", e.ID, map[string]string{"namespace": ns, "release": name})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// helmSource finds how WeManageIt installed a release, if it did.
func (m *Module) helmSource(ctx context.Context, env, ns, name string) *HelmSource {
	var raw []byte
	var id, version, commit, result, owner string
	var last *time.Time
	err := m.DB.QueryRow(ctx, `SELECT s.id::text,s.source,s.deployed_version,s.deployed_commit,s.last_check,s.last_result,coalesce(u.username,'') FROM kube_helm_sources s
 LEFT JOIN users u ON u.id=s.owner_id WHERE s.environment_id::text=$1 AND s.namespace=$2 AND s.release=$3`, env, ns, name).Scan(&id, &raw, &version, &commit, &last, &result, &owner)
	if err != nil {
		return nil
	}
	var s HelmSource
	_ = json.Unmarshal(raw, &s)
	s.ID, s.DeployedVersion, s.DeployedCommit, s.LastCheck, s.LastResult, s.Owner = id, version, commit, last, result, owner
	s.HookPath = "/hooks/kubernetes-helm/" + id
	return &s
}

// storedValues opens a release's recorded values.
func (m *Module) storedValues(sealed string) string {
	if sealed == "" || m.Vault == nil {
		return ""
	}
	v, err := m.Vault.Open(sealed)
	if err != nil {
		return ""
	}
	return v
}

// Drift is how a release differs from its source and the cluster.
type Drift struct {
	// Source lists objects whose rendering from the source differs from
	// the deployed release (a new chart version, commit or values).
	Source []DriftItem `json:"source"`
	// Cluster lists objects changed or removed in the cluster since the
	// release was deployed.
	Cluster []DriftItem `json:"cluster"`
	// Newer is a newer chart version or commit than the deployed one.
	Newer   string    `json:"newer,omitempty"`
	InSync  bool      `json:"inSync"`
	Checked time.Time `json:"checked"`
}

type DriftItem struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// docs splits a manifest into its objects by kind and name.
func docs(manifest string) map[string]map[string]any {
	out := map[string]map[string]any{}
	dec := yaml.NewDecoder(strings.NewReader(manifest))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		if doc == nil {
			continue
		}
		doc = normalize(doc).(map[string]any)
		_, kind, _, name := identity(doc)
		if kind != "" {
			out[kind+"/"+name] = clean(doc)
		}
	}
	return out
}

// contains reports whether every field of want is set to the same value
// in have (lists compared element by element).
func contains(have, want any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range w {
			if !contains(h[k], v) {
				return false
			}
		}
		return true
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) < len(w) {
			return false
		}
		for i := range w {
			if !contains(h[i], w[i]) {
				return false
			}
		}
		return true
	case float64:
		hv, ok := have.(float64)
		return ok && hv == w
	case int:
		hv, ok := have.(float64)
		return ok && hv == float64(w)
	case nil:
		return true
	default:
		return fmt.Sprint(have) == fmt.Sprint(want)
	}
}

// drift compares a release with its source and with the cluster.
func (m *Module) drift(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, ns, name string) (Drift, *HelmSource, string, error) {
	d := Drift{Source: []DriftItem{}, Cluster: []DriftItem{}, Checked: m.now().UTC()}
	records, err := m.helmRecords(ctx, e, c, ns, name)
	if err != nil {
		return d, nil, "", err
	}
	if len(records) == 0 {
		return d, nil, "", errors.New("Release not found")
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Version > records[j].Version })
	deployed := docs(records[0].Manifest)
	src := m.helmSource(ctx, e.ID, ns, name)
	if src == nil {
		return d, nil, "", errors.New("WeManageIt did not install this release, so it has no source to compare with")
	}
	var sealed string
	_ = m.DB.QueryRow(ctx, `SELECT vals FROM kube_helm_sources WHERE id::text=$1`, src.ID).Scan(&sealed)
	values := m.storedValues(sealed)
	// The source is compared at the deployed version or commit; a newer
	// one is reported separately.
	at := pinned(*src)
	res, err := m.render(ctx, e, c, ns, ReleaseInput{Name: name, Source: at, Values: values})
	if err != nil {
		return d, src, values, err
	}
	d.Newer = m.newer(ctx, *src)
	rendered := docs(res.Manifest)
	for key, want := range rendered {
		kind, n, _ := strings.Cut(key, "/")
		have, ok := deployed[key]
		switch {
		case !ok:
			d.Source = append(d.Source, DriftItem{kind, n, "added in the source"})
		case toYAML(have) != toYAML(want):
			d.Source = append(d.Source, DriftItem{kind, n, "changed in the source"})
		}
	}
	for key := range deployed {
		if _, ok := rendered[key]; !ok {
			kind, n, _ := strings.Cut(key, "/")
			d.Source = append(d.Source, DriftItem{kind, n, "removed from the source"})
		}
	}
	cache := map[string]map[string]resourceInfo{}
	for _, key := range sortedKeys(deployed) {
		obj := deployed[key]
		apiVersion, kind, objNS, n := identity(obj)
		info, base, err := m.discover(ctx, e, c, apiVersion, kind, cache)
		if err != nil {
			continue
		}
		if info.namespaced && objNS == "" {
			objNS = ns
		}
		var live map[string]any
		if _, err := m.get(ctx, e, c, objectPath(base, info, objNS, n), &live); err != nil {
			if notFound(err) || strings.Contains(err.Error(), "Not Found") {
				d.Cluster = append(d.Cluster, DriftItem{kind, n, "missing from the cluster"})
			}
			continue
		}
		for _, field := range []string{"spec", "data", "stringData", "rules", "subjects", "roleRef"} {
			if want, ok := obj[field]; ok && !contains(live[field], want) {
				d.Cluster = append(d.Cluster, DriftItem{kind, n, field + " changed in the cluster"})
				break
			}
		}
	}
	sort.Slice(d.Source, func(i, j int) bool { return d.Source[i].Kind+d.Source[i].Name < d.Source[j].Kind+d.Source[j].Name })
	d.InSync = len(d.Source) == 0 && len(d.Cluster) == 0 && d.Newer == ""
	return d, src, values, nil
}

func (m *Module) releaseDrift(w http.ResponseWriter, r *http.Request) {
	e, c, ns, name, _, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	d, src, _, err := m.drift(r.Context(), e, c, ns, name)
	if err != nil {
		platform.Error(w, map[bool]int{true: 404, false: 502}[src == nil], err.Error())
		return
	}
	result := "In step with its source"
	if !d.InSync {
		result = fmt.Sprintf("%d source and %d cluster differences", len(d.Source), len(d.Cluster))
		if d.Newer != "" {
			result += ", " + d.Newer + " available"
		}
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE kube_helm_sources SET last_check=now(),last_result=$2 WHERE id::text=$1`, src.ID, result)
	platform.JSON(w, 200, d)
}

// pinned is a source fixed at its deployed version or commit.
func pinned(s HelmSource) HelmSource {
	if s.Git != nil {
		g := *s.Git
		if g.Commit == "" {
			g.Commit = s.DeployedCommit
		}
		s.Git = &g
	} else if s.Version == "" {
		s.Version = s.DeployedVersion
	}
	return s
}

// newer is a newer chart version or commit than the deployed one, for
// sources that are not pinned.
func (m *Module) newer(ctx context.Context, s HelmSource) string {
	if s.Git != nil {
		if s.Git.Commit != "" || m.GitHead == nil {
			return ""
		}
		if head, err := m.GitHead(ctx, s.Git.Repository); err == nil && head != s.DeployedCommit {
			return head
		}
		return ""
	}
	if s.Version != "" {
		return ""
	}
	repo, err := m.helmRepo(ctx, s.Repository)
	if err != nil {
		return ""
	}
	if v, err := m.latest(ctx, repo, s.Chart); err == nil && v != s.DeployedVersion && newer(v, s.DeployedVersion) {
		return v
	}
	return ""
}

// SourceUpdate changes how a release follows its source.
type SourceUpdate struct {
	Follow  bool `json:"follow"`
	Enforce bool `json:"enforce"`
}

func (m *Module) saveReleaseSource(w http.ResponseWriter, r *http.Request) {
	e, _, ns, name, _, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	var in SourceUpdate
	if !platform.Decode(w, r, &in) {
		return
	}
	src := m.helmSource(r.Context(), e.ID, ns, name)
	if src == nil {
		platform.Error(w, 404, "WeManageIt did not install this release")
		return
	}
	src.Follow, src.Enforce = in.Follow, in.Enforce
	raw, _ := json.Marshal(HelmSource{Repository: src.Repository, Chart: src.Chart, Version: src.Version, Git: src.Git, Follow: in.Follow, Enforce: in.Enforce})
	_, _ = m.DB.Exec(r.Context(), `UPDATE kube_helm_sources SET source=$2,owner_id=NULLIF($3,'')::uuid,updated_at=now() WHERE id::text=$1`, src.ID, raw, platform.CurrentUser(r).ID)
	m.auditDetails(r, "kubernetes.helm.source", e.ID, map[string]any{"namespace": ns, "release": name, "follow": in.Follow, "enforce": in.Enforce})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// reconcileRelease checks one followed or enforced release and upgrades
// it when needed, as its owner.
func (m *Module) reconcileRelease(ctx context.Context, id string) (string, error) {
	var env, ns, name, owner string
	if err := m.DB.QueryRow(ctx, `SELECT environment_id::text,namespace,release,coalesce(owner_id::text,'') FROM kube_helm_sources WHERE id::text=$1`, id).Scan(&env, &ns, &name, &owner); err != nil {
		return "", errors.New("Release source not found")
	}
	result, err := func() (string, error) {
		u, err := m.activeUser(ctx, owner)
		if err != nil {
			return "", err
		}
		a := m.AccessFor(ctx, u, env)
		if !a.Can(VerbDeploy, ns) {
			return "", errors.New("Its owner may no longer deploy in " + ns)
		}
		e, c, err := m.Environments.Get(ctx, env)
		if err != nil {
			return "", errors.New("The cluster is no longer connected")
		}
		d, src, values, err := m.drift(ctx, e, c, ns, name)
		if err != nil {
			return "", err
		}
		follow := src.Follow && d.Newer != ""
		if !follow && !(src.Enforce && (len(d.Cluster) > 0 || len(d.Source) > 0)) {
			if d.Newer != "" {
				return d.Newer + " is available", nil
			}
			return "In step with its source", nil
		}
		in := ReleaseInput{Name: name, Source: *src, Values: values}
		fetch := *src
		if !follow {
			// Re-apply what was deployed, not something newer.
			fetch = pinned(*src)
		}
		res, _, err := m.deploy(ctx, e, c, a, ns, in, fetch, u)
		if err != nil {
			return "", err
		}
		what := "Upgraded to " + firstOf(res.Commit, res.Version)
		if !follow {
			what = "Re-applied after drift"
		}
		m.systemAudit(ctx, "kubernetes.helm.reconcile", env, "success", map[string]any{"namespace": ns, "release": name, "version": res.Version, "commit": res.Commit, "owner": u.Username})
		return what, nil
	}()
	text := result
	if err != nil {
		text = err.Error()
		m.systemAudit(ctx, "kubernetes.helm.reconcile", env, "failure", map[string]any{"namespace": ns, "release": name, "error": text})
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE kube_helm_sources SET last_check=now(),last_result=$2 WHERE id::text=$1`, id, text)
	return result, err
}

func (m *Module) activeUser(ctx context.Context, id string) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, id).Scan(&u.ID, &u.Username, &u.Role)
	if err != nil {
		return u, errors.New("Its owner can no longer act")
	}
	return u, nil
}

// systemAudit records work WeManageIt did on its own.
func (m *Module) systemAudit(ctx context.Context, action, resource, outcome string, details any) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "system", Action: action, Resource: resource, Outcome: outcome, Category: "change", Details: details})
}

// checkHook verifies a delivery: a token equal to the secret (see
// hookToken: Authorization: Bearer, X-WMI-Token or X-Gitlab-Token, and
// ?token= only when no token header is sent), or X-Hub-Signature-256
// (GitHub, Gitea, Forgejo) over the body.
func checkHook(secret string, body []byte, h http.Header, query string) bool {
	if secret == "" {
		return false
	}
	if t := hookToken(h, query, true); t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(secret)) == 1 {
		return true
	}
	sig := firstOf(strings.TrimPrefix(h.Get("X-Hub-Signature-256"), "sha256="), h.Get("X-Gitea-Signature"), h.Get("X-Forgejo-Signature"))
	if sig == "" {
		return false
	}
	want, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(want, mac.Sum(nil))
}

// releaseHook shows a release's webhook secret to people who may deploy
// there.
func (m *Module) releaseHook(w http.ResponseWriter, r *http.Request) {
	e, _, ns, name, a, ok := m.objectRef(w, r)
	if !ok {
		return
	}
	if !a.Can(VerbDeploy, ns) {
		platform.Error(w, 403, "Your role does not allow deploying in namespace "+ns)
		return
	}
	var id, sealed string
	if err := m.DB.QueryRow(r.Context(), `SELECT id::text,hook_secret FROM kube_helm_sources WHERE environment_id=$1 AND namespace=$2 AND release=$3`, e.ID, ns, name).Scan(&id, &sealed); err != nil {
		platform.Error(w, 404, "WeManageIt did not install this release")
		return
	}
	m.auditDetails(r, "kubernetes.helm.hook.read", e.ID, map[string]string{"namespace": ns, "release": name})
	platform.JSON(w, 200, map[string]string{"path": "/hooks/kubernetes-helm/" + id, "secret": m.storedValues(sealed)})
}

// deliverRelease checks a release when its repository or CI calls.
func (m *Module) deliverRelease(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	var sealed string
	if err := m.DB.QueryRow(r.Context(), `SELECT hook_secret FROM kube_helm_sources WHERE id::text=$1`, r.PathValue("id")).Scan(&sealed); err != nil ||
		!checkHook(m.storedValues(sealed), body, r.Header, r.URL.Query().Get("token")) {
		platform.Error(w, 404, "Webhook not found")
		return
	}
	if claimed, err := m.claimHook(r.Context(), "kube_helm_sources", r.PathValue("id")); err != nil {
		platform.Error(w, 503, "Webhook storage unavailable")
		return
	} else if !claimed {
		platform.Error(w, 429, "Webhook called less than 5 seconds ago")
		return
	}
	result, err := m.reconcileRelease(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, map[string]string{"result": result})
}

// installedSources lists the releases WeManageIt installed in a cluster.
func (m *Module) installedSources(ctx context.Context, env string) map[string]HelmSource {
	out := map[string]HelmSource{}
	rows, err := m.DB.Query(ctx, `SELECT namespace,release FROM kube_helm_sources WHERE environment_id::text=$1`, env)
	if err != nil {
		return out
	}
	keys := [][2]string{}
	for rows.Next() {
		var ns, name string
		if rows.Scan(&ns, &name) == nil {
			keys = append(keys, [2]string{ns, name})
		}
	}
	rows.Close()
	for _, k := range keys {
		if s := m.helmSource(ctx, env, k[0], k[1]); s != nil {
			out[k[0]+"/"+k[1]] = *s
		}
	}
	return out
}

var uuidLike = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
