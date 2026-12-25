// Package supplytest simulates a Git server with GitLab's merge request API
// and a container registry, both on this machine, for tests of update
// proposals. Only tests import it.
package supplytest

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Token and Username sign in to the simulated Git server.
const (
	Token    = "glpat-simulated-secret"
	Username = "oauth2"
)

func certificate(s *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.TLS.Certificates[0].Certificate[0]}))
}

// MergeRequest is one the server holds.
type MergeRequest struct {
	Number                           int
	Branch, Base, Title, Description string
	State, Merged                    string
	Labels                           string
	Reviewers                        []int64
}

// Git is a server with one project, team/infra, whose branch is main.
type Git struct {
	*httptest.Server
	CA  string
	URL string

	t    *testing.T
	exe  string
	root string

	mu sync.Mutex
	// Requests are the merge requests, by number from 1.
	Requests []*MergeRequest
	// Asked counts the requests to the API; Limit, when set, answers every
	// one with that many seconds to wait.
	Asked int
	Limit int
	// Pipeline is every branch's pipeline status; empty for none.
	Pipeline string
	// Bodies are what the API was sent.
	Bodies []string
}

// NewGit starts the server with files on main.
func NewGit(t *testing.T, files map[string]string) *Git {
	t.Helper()
	exe, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required")
	}
	g := &Git{t: t, exe: exe, root: t.TempDir()}
	g.git("", "init", "--bare", "-b", "main", g.bare())
	g.git(g.bare(), "config", "http.receivepack", "true")
	g.Commit("main", files)
	backend := &cgi.Handler{Path: exe, Args: []string{"http-backend"}, Dir: g.root, Env: append(g.env(), "GIT_PROJECT_ROOT="+g.root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=bot")}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v4/") {
			g.api(w, r)
			return
		}
		if u, p, ok := r.BasicAuth(); !ok || u != Username || p != Token {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(401)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(g.Close)
	g.CA, g.URL = certificate(g.Server), g.Server.URL+"/team/infra.git"
	return g
}

func (g *Git) bare() string { return filepath.Join(g.root, "team", "infra.git") }
func (g *Git) env() []string {
	return []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + filepath.Join(g.root, "none"), "GIT_AUTHOR_NAME=Dev", "GIT_AUTHOR_EMAIL=dev@example.com", "GIT_COMMITTER_NAME=Dev", "GIT_COMMITTER_EMAIL=dev@example.com"}
}

func (g *Git) git(dir string, args ...string) string {
	g.t.Helper()
	out, err := g.try(dir, args...)
	if err != nil {
		g.t.Fatalf("git %v: %v %s", args, err, out)
	}
	return out
}

func (g *Git) try(dir string, args ...string) (string, error) {
	cmd := exec.Command(g.exe, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), g.env()...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Commit commits files to a branch, as a person would.
func (g *Git) Commit(branch string, files map[string]string) string {
	g.t.Helper()
	work := g.t.TempDir()
	g.git("", "clone", "-q", g.bare(), work)
	if _, err := g.try(work, "checkout", "-q", branch); err != nil {
		g.git(work, "checkout", "-q", "-b", branch)
	}
	for name, body := range files {
		p := filepath.Join(work, filepath.FromSlash(name))
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			g.t.Fatal(err)
		}
	}
	g.git(work, "-c", "core.autocrlf=false", "add", ".")
	g.git(work, "commit", "-q", "-m", "change")
	g.git(work, "push", "-q", "origin", "HEAD:refs/heads/"+branch)
	return g.git(work, "rev-parse", "HEAD")
}

// File reads a file of a branch, or "" when either is missing.
func (g *Git) File(branch, name string) string {
	out, err := g.try(g.bare(), "show", "refs/heads/"+branch+":"+name)
	if err != nil {
		return ""
	}
	return out
}

// Head is a branch's commit, or "".
func (g *Git) Head(branch string) string {
	out, err := g.try(g.bare(), "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	if err != nil {
		return ""
	}
	return out
}

// Log is a branch's commit messages.
func (g *Git) Log(branch string) string {
	return g.git(g.bare(), "log", "--format=%an <%ae>%n%B", "refs/heads/"+branch)
}

// Set changes the server's state under its lock.
func (g *Git) Set(f func()) { g.mu.Lock(); defer g.mu.Unlock(); f() }

func (g *Git) api(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("PRIVATE-TOKEN") != Token {
		w.WriteHeader(401)
		return
	}
	g.Asked++
	if g.Limit > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(g.Limit))
		w.WriteHeader(429)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	g.Bodies = append(g.Bodies, r.Method+" "+r.URL.EscapedPath()+" "+string(raw))
	var in struct {
		Source      string  `json:"source_branch"`
		Target      string  `json:"target_branch"`
		Title       string  `json:"title"`
		Description string  `json:"description"`
		Labels      string  `json:"add_labels"`
		Reviewers   []int64 `json:"reviewer_ids"`
		Event       string  `json:"state_event"`
		SHA         string  `json:"sha"`
	}
	_ = json.Unmarshal(raw, &in)
	if r.URL.Path == "/api/v4/users" {
		fmt.Fprintf(w, `[{"id":42,"username":%q}]`, r.URL.Query().Get("username"))
		return
	}
	if r.URL.EscapedPath() == "/api/v4/projects/team%2Finfra" && r.Method == "GET" {
		fmt.Fprint(w, `{"id":7}`)
		return
	}
	rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/v4/projects/team%2Finfra/merge_requests")
	if !ok {
		w.WriteHeader(404)
		return
	}
	if rest == "" && r.Method == "POST" {
		for _, m := range g.Requests {
			if m.Branch == in.Source && m.State == "opened" {
				w.WriteHeader(409)
				return
			}
		}
		g.Requests = append(g.Requests, &MergeRequest{Number: len(g.Requests) + 1, Branch: in.Source, Base: in.Target, Title: in.Title, Description: in.Description, State: "opened"})
		rest = "/" + strconv.Itoa(len(g.Requests))
	}
	number, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	n, _ := strconv.Atoi(number)
	if n < 1 || n > len(g.Requests) {
		w.WriteHeader(404)
		return
	}
	m := g.Requests[n-1]
	head := g.Head(m.Branch)
	if r.Method == "PUT" && action == "merge" {
		if in.SHA != head || m.State != "opened" || g.merge(m, head) != nil {
			w.WriteHeader(409)
			return
		}
	} else if r.Method == "PUT" {
		if in.Title != "" {
			m.Title, m.Description = in.Title, in.Description
		}
		if in.Labels != "" {
			m.Labels = in.Labels
		}
		if in.Reviewers != nil {
			m.Reviewers = in.Reviewers
		}
		if in.Event == "close" {
			m.State = "closed"
		}
	}
	out := map[string]any{"iid": m.Number, "state": m.State, "sha": head, "web_url": "https://git.example.com/team/infra/-/merge_requests/" + strconv.Itoa(m.Number), "merge_commit_sha": m.Merged,
		"source_branch": m.Branch, "target_branch": m.Base, "project_id": 7, "source_project_id": 7, "target_project_id": 7}
	if g.Pipeline != "" {
		out["head_pipeline"] = map[string]string{"status": g.Pipeline, "sha": head}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// merge puts a request's commit on its base, by rebasing nothing: the base
// must not have moved in a conflicting way.
func (g *Git) merge(m *MergeRequest, head string) error {
	work, err := os.MkdirTemp(g.root, "merge")
	if err != nil {
		return err
	}
	var commit string
	for _, args := range [][]string{{"clone", "-q", "-b", m.Base, g.bare(), "."}, {"merge", "-q", "--no-ff", "-m", "Merge " + m.Title, head}, {"push", "-q", "origin", "HEAD:refs/heads/" + m.Base}, {"rev-parse", "HEAD"}} {
		if commit, err = g.try(work, args...); err != nil {
			return errors.New(commit)
		}
	}
	m.State, m.Merged = "merged", commit
	_, _ = g.try(g.bare(), "update-ref", "-d", "refs/heads/"+m.Branch)
	return nil
}

// MergeByHand merges a request as a person would.
func (g *Git) MergeByHand(number int) {
	g.t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	m := g.Requests[number-1]
	if err := g.merge(m, g.Head(m.Branch)); err != nil {
		g.t.Fatal(err)
	}
}

// Registry is a private registry that takes one robot account.
type Registry struct {
	*httptest.Server
	CA   string
	Host string

	mu   sync.Mutex
	tags map[string]map[string]string
	// Sources are images' source annotations.
	sources map[string]string
	// content are manifests by repository and tag or digest, and blobs by
	// digest.
	content map[string][]byte
	broken  bool
	// Paths are what was asked, in order.
	Paths []string
}

// RegistryUser and RegistrySecret sign in to it.
const (
	RegistryUser   = "robot"
	RegistrySecret = "registry-simulated-secret"
)

// Digest makes a digest out of one character.
func Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }

// NewRegistry starts the registry empty.
func NewRegistry(t *testing.T) *Registry {
	g := &Registry{tags: map[string]map[string]string{}, sources: map[string]string{}, content: map[string][]byte{}}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	g.CA, g.Host = certificate(g.Server), strings.TrimPrefix(g.URL, "https://")
	return g
}

// Push adds a tag of a repository.
func (g *Registry) Push(repo, tag, digest string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tags[repo] == nil {
		g.tags[repo] = map[string]string{}
	}
	g.tags[repo][tag] = digest
}

// Break makes the registry answer nothing but errors, or work again.
func (g *Registry) Break(broken bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.broken = broken
}

// Attach stores a signature or statement of an image as release pipelines
// do: a layer of the manifest under a tag named after the image's digest,
// with kind sig or att.
func (g *Registry) Attach(repo, digest, kind string, layer []byte, annotations map[string]string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	sum := func(b []byte) string { h := sha256.Sum256(b); return "sha256:" + hex.EncodeToString(h[:]) }
	key := repo + "/manifests/" + strings.Replace(digest, ":", "-", 1) + "." + kind
	var m struct {
		SchemaVersion int              `json:"schemaVersion"`
		Layers        []map[string]any `json:"layers"`
	}
	_ = json.Unmarshal(g.content[key], &m)
	m.SchemaVersion = 2
	m.Layers = append(m.Layers, map[string]any{"digest": sum(layer), "size": len(layer), "annotations": annotations})
	g.content[repo+"/blobs/"+sum(layer)] = layer
	g.content[key], _ = json.Marshal(m)
}

// Source sets the source address a repository's images are annotated with.
func (g *Registry) Source(repo, address string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sources[repo] = address
}

func (g *Registry) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if u, p, ok := r.BasicAuth(); !ok || u != RegistryUser || p != RegistrySecret {
		w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
		w.WriteHeader(401)
		return
	}
	g.Paths = append(g.Paths, r.Method+" "+r.URL.Path)
	path := strings.TrimPrefix(r.URL.Path, "/v2/")
	if g.broken {
		w.WriteHeader(500)
		return
	}
	if b, ok := g.content[path]; ok {
		_, _ = w.Write(b)
		return
	}
	if repo, ok := strings.CutSuffix(path, "/tags/list"); ok && g.tags[repo] != nil {
		tags := []string{}
		for t := range g.tags[repo] {
			tags = append(tags, t)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": tags})
		return
	}
	if repo, tag, ok := strings.Cut(path, "/manifests/"); ok {
		for t, digest := range g.tags[repo] {
			if t == tag || digest == tag {
				w.Header().Set("Docker-Content-Digest", digest)
				w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
				if r.Method == "GET" {
					_ = json.NewEncoder(w).Encode(map[string]any{"schemaVersion": 2, "manifests": []any{}, "annotations": map[string]string{"org.opencontainers.image.source": g.sources[repo]}})
				}
				return
			}
		}
	}
	w.WriteHeader(404)
}
