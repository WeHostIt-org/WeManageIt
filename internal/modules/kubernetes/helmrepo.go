package kubernetes

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
)

// Helm repositories: classic chart repositories (an index.yaml over
// HTTPS) and OCI registries (oci://registry/path), browsed without the
// helm binary. Credentials are sealed and never returned.

const helmRepoSchema = `CREATE TABLE IF NOT EXISTS kube_helm_repos(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,url text NOT NULL,username text NOT NULL DEFAULT '',
 password text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());`

// HelmRepo is a chart repository.
type HelmRepo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	OCI         bool   `json:"oci"`
	Username    string `json:"username"`
	HasPassword bool   `json:"hasPassword"`
	Version     int    `json:"version"`
	password    string
}

// HelmRepoInput adds or changes a repository; an empty password keeps the
// stored one.
type HelmRepoInput struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
	Version  int    `json:"version"`
}

// ChartVersion is one version of a chart in a repository.
type ChartVersion struct {
	Repository  string    `json:"repository"`
	Name        string    `json:"name"`
	Version     string    `json:"version"`
	AppVersion  string    `json:"appVersion"`
	Description string    `json:"description"`
	Icon        string    `json:"icon,omitempty"`
	Created     time.Time `json:"created"`
	Deprecated  bool      `json:"deprecated"`
	urls        []string
}

var repoName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)
var chartName = regexp.MustCompile(`^[a-zA-Z0-9][-a-zA-Z0-9_.]{0,127}$`)

func validRepoURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("A repository address is https://host/path or oci://registry/path")
	}
	switch u.Scheme {
	case "https", "oci":
	case "http":
		// Plain HTTP only for loopback test and in-cluster repositories.
		if host := u.Hostname(); host != "localhost" && net.ParseIP(host) == nil {
			return nil, errors.New("Use https:// for chart repositories")
		}
	default:
		return nil, errors.New("A repository address is https://host/path or oci://registry/path")
	}
	return u, nil
}

func (m *Module) helmRepos(ctx context.Context) ([]HelmRepo, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,url,username,password,version FROM kube_helm_repos ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HelmRepo{}
	for rows.Next() {
		var r HelmRepo
		if err := rows.Scan(&r.ID, &r.Name, &r.URL, &r.Username, &r.password, &r.Version); err == nil {
			r.OCI, r.HasPassword = strings.HasPrefix(r.URL, "oci://"), r.password != ""
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

func (m *Module) helmRepo(ctx context.Context, id string) (HelmRepo, error) {
	repos, err := m.helmRepos(ctx)
	if err != nil {
		return HelmRepo{}, err
	}
	for _, r := range repos {
		if r.ID == id || r.Name == id {
			return r, nil
		}
	}
	return HelmRepo{}, errors.New("Repository not found")
}

// secret opens a repository's password.
func (m *Module) secret(r HelmRepo) string {
	if r.password == "" || m.Vault == nil {
		return ""
	}
	s, err := m.Vault.Open(r.password)
	if err != nil {
		return ""
	}
	return s
}

func (m *Module) listHelmRepos(w http.ResponseWriter, r *http.Request) {
	out, err := m.helmRepos(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read repositories")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveHelmRepo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in HelmRepoInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if !repoName.MatchString(in.Name) {
		platform.Error(w, 400, "A repository name is lower-case letters, digits and dashes")
		return
	}
	if _, err := validRepoURL(in.URL); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if len(in.Username) > 200 || len(in.Password) > 4000 {
		platform.Error(w, 400, "The credentials are too long")
		return
	}
	sealed := ""
	if in.Password != "" {
		sealed = m.Vault.Seal(in.Password)
	}
	ctx := r.Context()
	id := r.PathValue("repo")
	var err error
	if id == "" {
		id = platform.ID()
		_, err = m.DB.Exec(ctx, `INSERT INTO kube_helm_repos(id,name,url,username,password,created_by) VALUES($1,$2,$3,$4,$5,$6)`, id, in.Name, in.URL, in.Username, sealed, platform.CurrentUser(r).Username)
	} else {
		tag, e := m.DB.Exec(ctx, `UPDATE kube_helm_repos SET name=$2,url=$3,username=$4,password=CASE WHEN $5='' THEN password ELSE $5 END,version=version+1 WHERE id::text=$1 AND version=$6`,
			id, in.Name, in.URL, in.Username, sealed, in.Version)
		err = e
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The repository changed or no longer exists; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "A repository with that name exists")
		return
	}
	m.indexCache.Delete(id)
	m.auditDetails(r, "kubernetes.helm.repository.save", id, map[string]string{"name": in.Name, "url": in.URL, "username": in.Username})
	platform.JSON(w, 200, map[string]string{"id": id})
}

func (m *Module) deleteHelmRepo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM kube_helm_repos WHERE id::text=$1`, r.PathValue("repo"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found")
		return
	}
	m.indexCache.Delete(r.PathValue("repo"))
	platform.Audit(m.DB, r, "kubernetes.helm.repository.delete", r.PathValue("repo"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// httpGet fetches a repository URL with its credentials.
func (m *Module) httpGet(ctx context.Context, repo HelmRepo, target string, limit int64, header http.Header) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", target, nil)
	if err != nil {
		return nil, nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	base, _ := url.Parse(strings.Replace(repo.URL, "oci://", "https://", 1))
	if t, _ := url.Parse(target); t != nil && base != nil && t.Host == base.Host && repo.Username != "" && req.Header.Get("Authorization") == "" {
		req.SetBasicAuth(repo.Username, m.secret(repo))
	}
	client := m.HTTP
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("Could not reach %s: %v", req.URL.Host, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(body)) > limit {
		return nil, nil, fmt.Errorf("%s is larger than %d MiB", path.Base(req.URL.Path), limit>>20)
	}
	if res.StatusCode == 401 {
		return body, res.Header, errUnauthorized
	}
	if res.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	return body, res.Header, nil
}

var errUnauthorized = errors.New("The repository refused the credentials")

type cachedIndex struct {
	at      time.Time
	entries map[string][]ChartVersion
}

// index reads a classic repository's index.yaml, cached for ten minutes.
func (m *Module) index(ctx context.Context, repo HelmRepo) (map[string][]ChartVersion, error) {
	if v, ok := m.indexCache.Load(repo.ID); ok && time.Since(v.(cachedIndex).at) < 10*time.Minute {
		return v.(cachedIndex).entries, nil
	}
	body, _, err := m.httpGet(ctx, repo, repo.URL+"/index.yaml", 64<<20, nil)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Entries map[string][]struct {
			Name        string    `yaml:"name"`
			Version     string    `yaml:"version"`
			AppVersion  string    `yaml:"appVersion"`
			Description string    `yaml:"description"`
			Icon        string    `yaml:"icon"`
			Created     time.Time `yaml:"created"`
			Deprecated  bool      `yaml:"deprecated"`
			URLs        []string  `yaml:"urls"`
		} `yaml:"entries"`
	}
	if err := yaml.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("The repository's index.yaml could not be read")
	}
	out := map[string][]ChartVersion{}
	for name, versions := range raw.Entries {
		for _, v := range versions {
			out[name] = append(out[name], ChartVersion{Repository: repo.Name, Name: name, Version: v.Version, AppVersion: v.AppVersion, Description: v.Description,
				Icon: v.Icon, Created: v.Created, Deprecated: v.Deprecated, urls: v.URLs})
		}
		sort.SliceStable(out[name], func(i, j int) bool { return newer(out[name][i].Version, out[name][j].Version) })
	}
	m.indexCache.Store(repo.ID, cachedIndex{at: time.Now(), entries: out})
	return out, nil
}

// newer compares semantic versions (with an optional v prefix);
// pre-releases sort below their release.
func newer(a, b string) bool {
	pa, pb := semver(a), semver(b)
	for i := 0; i < 3; i++ {
		if pa.n[i] != pb.n[i] {
			return pa.n[i] > pb.n[i]
		}
	}
	if (pa.pre == "") != (pb.pre == "") {
		return pa.pre == ""
	}
	return pa.pre > pb.pre
}

type version struct {
	n   [3]int
	pre string
}

func semver(s string) version {
	s = strings.TrimPrefix(s, "v")
	if i := strings.Index(s, "+"); i >= 0 {
		s = s[:i]
	}
	var v version
	if i := strings.Index(s, "-"); i >= 0 {
		v.pre, s = s[i+1:], s[:i]
	}
	for i, p := range strings.SplitN(s, ".", 3) {
		fmt.Sscanf(p, "%d", &v.n[i])
	}
	return v
}

// ociBase splits oci://registry/path into the registry and repository path.
func ociBase(repo HelmRepo) (registry, prefix string) {
	rest := strings.TrimPrefix(repo.URL, "oci://")
	registry, prefix, _ = strings.Cut(rest, "/")
	return registry, prefix
}

// ociGet fetches a registry path, answering a bearer challenge with the
// repository's credentials (or anonymously).
func (m *Module) ociGet(ctx context.Context, repo HelmRepo, p string, accept string, limit int64) ([]byte, error) {
	registry, _ := ociBase(repo)
	scheme := "https://"
	if host, _, _ := net.SplitHostPort(registry); host == "127.0.0.1" || host == "localhost" {
		scheme = "http://"
	}
	target := scheme + registry + p
	h := http.Header{}
	if accept != "" {
		h.Set("Accept", accept)
	}
	body, header, err := m.httpGet(ctx, repo, target, limit, h)
	if !errors.Is(err, errUnauthorized) {
		return body, err
	}
	challenge := header.Get("Www-Authenticate")
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return nil, err
	}
	params := map[string]string{}
	for _, part := range regexp.MustCompile(`(\w+)="([^"]*)"`).FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(part[1])] = part[2]
	}
	realm, _ := url.Parse(params["realm"])
	if realm == nil || realm.Scheme != "https" && realm.Hostname() != "127.0.0.1" {
		return nil, errors.New("The registry asked for an unusable token service")
	}
	q := realm.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	if params["scope"] != "" {
		q.Set("scope", params["scope"])
	}
	realm.RawQuery = q.Encode()
	tokBody, _, err := m.httpGet(ctx, HelmRepo{URL: "https://" + realm.Host, Username: repo.Username, password: repo.password, ID: repo.ID}, realm.String(), 1<<20, nil)
	if err != nil {
		return nil, err
	}
	var tok struct{ Token, AccessToken string }
	_ = json.Unmarshal(tokBody, &tok)
	t := firstOf(tok.Token, tok.AccessToken)
	if t == "" {
		return nil, errors.New("The registry gave no token")
	}
	h.Set("Authorization", "Bearer "+t)
	body, _, err = m.httpGet(ctx, repo, target, limit, h)
	return body, err
}

// ociVersions lists a chart's tags in an OCI registry.
func (m *Module) ociVersions(ctx context.Context, repo HelmRepo, chart string) ([]ChartVersion, error) {
	_, prefix := ociBase(repo)
	name := strings.Trim(prefix+"/"+chart, "/")
	body, err := m.ociGet(ctx, repo, "/v2/"+name+"/tags/list", "", 4<<20)
	if err != nil {
		return nil, err
	}
	var tags struct {
		Tags []string `json:"tags"`
	}
	if json.Unmarshal(body, &tags) != nil {
		return nil, errors.New("Unexpected registry answer")
	}
	out := []ChartVersion{}
	for _, t := range tags.Tags {
		// Helm stores + in versions as _ in tags.
		out = append(out, ChartVersion{Repository: repo.Name, Name: chart, Version: strings.ReplaceAll(t, "_", "+")})
	}
	sort.SliceStable(out, func(i, j int) bool { return newer(out[i].Version, out[j].Version) })
	return out, nil
}

// ChartResult is a chart found by a search, at its latest version.
type ChartResult = ChartVersion

func (m *Module) searchCharts(w http.ResponseWriter, r *http.Request) {
	repos, err := m.helmRepos(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read repositories")
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	only := r.URL.Query().Get("repository")
	out := []ChartResult{}
	problems := []string{}
	for _, repo := range repos {
		if only != "" && repo.ID != only && repo.Name != only {
			continue
		}
		if repo.OCI {
			continue
		}
		idx, err := m.index(r.Context(), repo)
		if err != nil {
			problems = append(problems, repo.Name+": "+err.Error())
			continue
		}
		for name, versions := range idx {
			if len(versions) == 0 {
				continue
			}
			v := versions[0]
			if q == "" || strings.Contains(strings.ToLower(name), q) || strings.Contains(strings.ToLower(v.Description), q) {
				out = append(out, v)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Repository+"/"+out[i].Name < out[j].Repository+"/"+out[j].Name })
	if len(out) > 500 {
		out = out[:500]
	}
	platform.JSON(w, 200, map[string]any{"charts": out, "problems": problems})
}

func (m *Module) chartVersions(w http.ResponseWriter, r *http.Request) {
	repo, err := m.helmRepo(r.Context(), r.PathValue("repo"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	chart := r.PathValue("chart")
	if !chartName.MatchString(chart) {
		platform.Error(w, 400, "Invalid chart name")
		return
	}
	var out []ChartVersion
	if repo.OCI {
		out, err = m.ociVersions(r.Context(), repo, chart)
	} else {
		var idx map[string][]ChartVersion
		if idx, err = m.index(r.Context(), repo); err == nil {
			out = idx[chart]
			if out == nil {
				platform.Error(w, 404, "The repository has no chart "+chart)
				return
			}
		}
	}
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

// chartArchive downloads a chart version's .tgz.
func (m *Module) chartArchive(ctx context.Context, repo HelmRepo, chart, ver string) ([]byte, error) {
	if repo.OCI {
		_, prefix := ociBase(repo)
		name := strings.Trim(prefix+"/"+chart, "/")
		manifest, err := m.ociGet(ctx, repo, "/v2/"+name+"/manifests/"+strings.ReplaceAll(ver, "+", "_"), "application/vnd.oci.image.manifest.v1+json", 4<<20)
		if err != nil {
			return nil, err
		}
		var mf struct {
			Layers []struct{ MediaType, Digest string } `json:"layers"`
		}
		_ = json.Unmarshal(manifest, &mf)
		for _, l := range mf.Layers {
			if l.MediaType == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" {
				return m.ociGet(ctx, repo, "/v2/"+name+"/blobs/"+l.Digest, "", 32<<20)
			}
		}
		return nil, errors.New("The registry entry is not a Helm chart")
	}
	idx, err := m.index(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, v := range idx[chart] {
		if v.Version == ver && len(v.urls) > 0 {
			u, err := url.Parse(v.urls[0])
			if err != nil {
				return nil, errors.New("Invalid chart address")
			}
			if !u.IsAbs() {
				base, _ := url.Parse(repo.URL + "/")
				u = base.ResolveReference(u)
			}
			body, _, err := m.httpGet(ctx, repo, u.String(), 32<<20, nil)
			return body, err
		}
	}
	return nil, fmt.Errorf("The repository has no %s %s", chart, ver)
}

// chartFiles reads named files from a chart archive (paths below the
// chart's top folder).
func chartFiles(archive []byte, names ...string) (map[string]string, error) {
	zr, err := gzip.NewReader(strings.NewReader(string(archive)))
	if err != nil {
		return nil, errors.New("The chart archive is not gzip")
	}
	tr := tar.NewReader(zr)
	out := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("The chart archive is damaged")
		}
		_, rel, _ := strings.Cut(h.Name, "/")
		for _, n := range names {
			if rel == n && h.Typeflag == tar.TypeReg {
				b, _ := io.ReadAll(io.LimitReader(tr, 2<<20))
				out[n] = string(b)
			}
		}
	}
	return out, nil
}

// ChartInfo is a chart version's default values and readme.
type ChartInfo struct {
	Values string `json:"values"`
	Readme string `json:"readme"`
}

func (m *Module) chartValues(w http.ResponseWriter, r *http.Request) {
	repo, err := m.helmRepo(r.Context(), r.PathValue("repo"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	chart, ver := r.PathValue("chart"), r.URL.Query().Get("version")
	if !chartName.MatchString(chart) || ver == "" || len(ver) > 128 {
		platform.Error(w, 400, "Name the chart and version")
		return
	}
	archive, err := m.chartArchive(r.Context(), repo, chart, ver)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	files, err := chartFiles(archive, "values.yaml", "README.md")
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, ChartInfo{Values: files["values.yaml"], Readme: files["README.md"]})
}
