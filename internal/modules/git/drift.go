package git

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Config drift of Git Stacks (docs/design/git-stack-drift.md): Core reads
// the commit's tree and asks the Server, read-only, for the Git blob hash
// of each tracked file in the Stack's directory (its working directory,
// such as Komodo's /etc/komodo/repos/…, or the projects directory) and for
// its env files' values as HMACs. Contents and values stay on the Server;
// only which files and keys differ comes back. Compliance records the
// items (the git-stack detector).

// ErrDeploying skips a check while the Stack is being deployed.
var ErrDeploying = errors.New("A deploy of this Stack is running")

// maxFileItems bounds the per-file drift items of one Stack.
const maxFileItems = 100

// DriftItem is one difference between a Git Stack and its repository.
type DriftItem struct{ Key, Kind, Desired, Actual, Diff string }

// StackDrift is a Git Stack's drift check.
type StackDrift struct {
	Items []DriftItem
	// Head is the branch's head or the pin; Deployed what WeManageIt last
	// deployed; Compared the commit the Server's files were compared with;
	// DiskCommit what the directory holds (DiskSource manifest or git).
	Head, Deployed, Pinned, Compared, DiskCommit, DiskSource, Directory string
	Behind                                                              int
	BehindUnknown                                                       bool
	FilesChecked                                                        int
	Note                                                                string
}

// GitStacks lists the Git Stacks.
func (m *Module) GitStacks(ctx context.Context) ([]stacks.Stack, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM stacks WHERE repository_id IS NOT NULL ORDER BY name`)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	out := []stacks.Stack{}
	for _, id := range ids {
		s, err := m.Stacks.WebhookTarget(ctx, id)
		if err == nil && s.Configuration.Source == "git" && s.Configuration.Git != nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// deployResource is the job resource deploys of a Stack hold.
func (m *Module) deployResource(ctx context.Context, s stacks.Stack) string {
	var endpoint string
	if m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, s.EnvironmentID).Scan(&endpoint) != nil {
		return ""
	}
	return "compose:" + strings.TrimRight(endpoint, "/") + ":" + s.Name
}

func (m *Module) deploying(ctx context.Context, s stacks.Stack) bool {
	resource := m.deployResource(ctx, s)
	if resource == "" {
		return false
	}
	var busy bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM jobs WHERE resource=$1 AND state IN ('pending','running'))`, resource).Scan(&busy)
	return busy
}

// treeBlob is a tracked file at a commit.
type treeBlob struct{ sha string }

// blobs lists a commit's files and symbolic links with their blob hashes;
// submodules are left out.
func (t *Tree) blobs() (map[string]treeBlob, error) {
	listing, err := t.run(16<<20, "ls-tree", "-r", "-z", "--full-tree", t.commit)
	if err != nil {
		return nil, err
	}
	out := map[string]treeBlob{}
	for _, entry := range strings.Split(listing, "\x00") {
		meta, name, found := strings.Cut(entry, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 || fields[1] != "blob" || !fullSHA.MatchString(fields[2]) {
			continue
		}
		if fields[0] != "100644" && fields[0] != "100755" && fields[0] != "120000" {
			continue
		}
		out[name] = treeBlob{sha: fields[2]}
	}
	return out, nil
}

type behindKey struct{ url, branch, from, head string }
type behindValue struct {
	n       int
	unknown bool
}

// behindCache keeps commit counts: they never change for a pair of commits.
var behindCache sync.Map

func (m *Module) countBehind(ctx context.Context, r Repo, c Credential, from, head string) (int, bool) {
	key := behindKey{r.URL, r.Branch, from, head}
	if v, ok := behindCache.Load(key); ok {
		b := v.(behindValue)
		return b.n, b.unknown
	}
	n, unknown, err := behind(ctx, r, c, from)
	if err != nil {
		return 0, true
	}
	behindCache.Store(key, behindValue{n, unknown})
	return n, unknown
}

// stackEnvFiles are a Git Stack's env files as repository paths, the one
// WeManageIt writes its environment to first.
func stackEnvFiles(c stacks.Configuration) []string {
	run := c.Git.RunDirectory
	out := []string{path.Join(run, c.EnvPath())}
	for _, f := range c.AdditionalEnvFiles {
		out = append(out, path.Join(run, f.Path))
	}
	return out
}

func short12(sha string) string { return sha[:min(12, len(sha))] }

// CheckStackDrift compares a Git Stack with its repository: how far
// behind the branch it is, the commit its directory holds, its tracked
// files and its env files.
func (m *Module) CheckStackDrift(ctx context.Context, id string) (StackDrift, error) {
	s, err := m.Stacks.WebhookTarget(ctx, id)
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil {
		return StackDrift{}, errors.New("Git Stack not found")
	}
	if m.deploying(ctx, s) {
		return StackDrift{}, ErrDeploying
	}
	g := *s.Configuration.Git
	repo, err := m.getRepo(ctx, g.RepositoryID)
	if err != nil {
		return StackDrift{}, errors.New("The Stack's Git repository was deleted")
	}
	repo.Branch, repo.Commit = branchOf(g, repo), ""
	c, err := m.credential(ctx, repo)
	if err != nil {
		return StackDrift{}, err
	}
	out := StackDrift{Items: []DriftItem{}, Deployed: s.GitCommit, Pinned: strings.ToLower(g.Commit)}
	if out.Head, err = m.StackHead(ctx, g); err != nil {
		return out, err
	}
	compared := s.GitCommit
	if compared == "" {
		compared = out.Head
	}
	// The Server's files. A Stack WeManageIt has not deployed (adopted
	// from Komodo) is compared with the commit its checkout holds.
	for attempt := 0; attempt < 2; attempt++ {
		out.Compared = compared
		items, res, perr := m.compareServer(ctx, s, repo, c, compared)
		if perr != nil {
			out.Items = append(out.Items, DriftItem{Key: "unchecked", Kind: "unknown", Desired: "files checked on the Server", Actual: perr.Error()})
			out.Note = "Files on the Server were not checked: " + perr.Error()
			break
		}
		out.Directory, out.DiskCommit, out.DiskSource, out.FilesChecked = res.Directory, res.Commit, res.Source, len(res.Files)
		if attempt == 0 && s.GitCommit == "" && res.Commit != "" && res.Commit != compared {
			if t, err := OpenTree(ctx, repo, c, res.Commit); err == nil {
				t.Close()
				compared = res.Commit
				continue
			}
		}
		out.Items = append(out.Items, items...)
		break
	}
	if s.GitCommit == "" && out.DiskCommit != "" {
		out.Note = strings.TrimSpace(out.Note + " Not yet deployed by WeManageIt; its directory is at " + short12(out.DiskCommit) + " (from " + map[string]string{"git": ".git", "manifest": "the project manifest"}[out.DiskSource] + ").")
	}
	if s.GitCommit != "" && out.DiskCommit != "" && out.DiskCommit != s.GitCommit {
		out.Items = append(out.Items, DriftItem{Key: "commit", Kind: "changed", Desired: s.GitCommit, Actual: out.DiskCommit,
			Diff: "Deployed " + short12(s.GitCommit) + "; the directory holds " + short12(out.DiskCommit) + " (" + out.DiskSource + ")"})
	}
	// Behind the branch, or away from the pin.
	base := s.GitCommit
	if base == "" {
		base = out.DiskCommit
	}
	switch {
	case g.Commit != "":
		if s.GitCommit != "" && s.GitCommit != out.Pinned && !slices.ContainsFunc(out.Items, func(i DriftItem) bool { return i.Key == "commit" }) {
			out.Items = append(out.Items, DriftItem{Key: "commit", Kind: "changed", Desired: out.Pinned, Actual: s.GitCommit, Diff: "Pinned to " + short12(out.Pinned) + "; " + short12(s.GitCommit) + " is deployed"})
		}
	case base != "" && out.Head != "" && base != out.Head:
		out.Behind, out.BehindUnknown = m.countBehind(ctx, repo, c, base, out.Head)
		actual := fmt.Sprintf("%d commit%s behind", out.Behind, map[bool]string{true: "", false: "s"}[out.Behind == 1])
		if out.BehindUnknown {
			actual = fmt.Sprintf("more than %d commits behind, or not on the branch", HistoryLimit)
		}
		out.Items = append(out.Items, DriftItem{Key: "behind", Kind: "behind", Desired: repo.Branch + " at " + short12(out.Head), Actual: actual,
			Diff: "Running " + short12(base) + "; origin/" + repo.Branch + " is at " + short12(out.Head)})
	}
	return out, nil
}

// compareServer compares the Server's directory with commit.
func (m *Module) compareServer(ctx context.Context, s stacks.Stack, repo Repo, c Credential, commit string) ([]DriftItem, agentprotocol.StackDriftResult, error) {
	var res agentprotocol.StackDriftResult
	if m.Probe == nil {
		return nil, res, errors.New("this Core cannot read Servers' files")
	}
	t, err := OpenTree(ctx, repo, c, commit)
	if err != nil {
		return nil, res, fmt.Errorf("could not fetch commit %s: %w", short12(commit), err)
	}
	defer t.Close()
	tracked, err := t.blobs()
	if err != nil {
		return nil, res, err
	}
	cfg := s.Configuration
	envFiles := stackEnvFiles(cfg)
	paths := []string{}
	for p := range tracked {
		if !slices.Contains(envFiles, p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	nonce := make([]byte, 32)
	_, _ = rand.Read(nonce)
	res, err = m.Probe(ctx, s.EnvironmentID, agentprotocol.StackDriftRequest{Project: s.Name, EnvironmentID: s.EnvironmentID, WorkingDirectory: stacks.RepositoryRoot(cfg),
		Paths: paths, EnvFiles: envFiles, Nonce: hex.EncodeToString(nonce)})
	if err != nil {
		return nil, res, err
	}
	items := []DriftItem{}
	more := 0
	add := func(it DriftItem) {
		if len(items) >= maxFileItems {
			more++
			return
		}
		items = append(items, it)
	}
	for _, p := range paths {
		want, got := tracked[p].sha, res.Files[p]
		switch {
		case got == want, got == agentprotocol.DriftTooLarge, got == "":
		case got == agentprotocol.DriftMissing:
			add(DriftItem{Key: "file " + p, Kind: "missing", Desired: "in Git at " + short12(commit), Actual: "not on the Server"})
		case got == agentprotocol.DriftDir:
			add(DriftItem{Key: "file " + p, Kind: "changed", Desired: "a file in Git", Actual: "a directory on the Server"})
		case strings.HasPrefix(got, "error: "):
			add(DriftItem{Key: "file " + p, Kind: "unknown", Desired: "readable", Actual: "could not be read: " + strings.TrimPrefix(got, "error: ")})
		default:
			add(DriftItem{Key: "file " + p, Kind: "changed", Desired: "blob " + short12(want) + " in Git", Actual: "modified on the Server (blob " + short12(got) + ")"})
		}
	}
	if more > 0 {
		items = append(items, DriftItem{Key: "file (more)", Kind: "changed", Desired: "as in Git", Actual: fmt.Sprintf("%d more files differ", more)})
	}
	items = append(items, compareEnv(cfg, t, tracked, envFiles, nonce, res.Env)...)
	return items, res, nil
}

// compareEnv compares env files key by key: values by HMAC only.
func compareEnv(cfg stacks.Configuration, t *Tree, tracked map[string]treeBlob, envFiles []string, nonce []byte, got map[string]map[string]string) []DriftItem {
	items := []DriftItem{}
	for i, p := range envFiles {
		var want map[string]string
		source := "Git"
		switch {
		case i == 0 && cfg.EnvFile != "":
			want, source = stacks.EnvValues(cfg.EnvFile), "the Stack's environment"
		case tracked[p].sha != "":
			text, err := t.Read(p)
			if err != nil {
				continue
			}
			want = stacks.EnvValues(text)
		default:
			continue
		}
		actual, ok := got[p]
		if !ok {
			items = append(items, DriftItem{Key: "env " + p, Kind: "missing", Desired: fmt.Sprintf("%d keys from %s", len(want), source), Actual: "not on the Server"})
			continue
		}
		keys := []string{}
		for k := range want {
			keys = append(keys, k)
		}
		for k := range actual {
			if _, ok := want[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			w, inWant := want[k]
			a, inActual := actual[k]
			key := "env " + p + ": " + k
			switch {
			case inWant && !inActual:
				items = append(items, DriftItem{Key: key, Kind: "missing", Desired: "set in " + source, Actual: "not set on the Server"})
			case !inWant && inActual:
				items = append(items, DriftItem{Key: key, Kind: "extra", Desired: "not set in " + source, Actual: "set on the Server"})
			case stacks.EnvHMAC(nonce, w) != a:
				items = append(items, DriftItem{Key: key, Kind: "changed", Desired: "value from " + source, Actual: "value differs on the Server"})
			}
		}
	}
	return items
}

// StackDriftFile is GET /api/stacks/{id}/drift/file: one file in Git and
// on the Server, for a diff. Env files are masked on both sides.
type StackDriftFile struct {
	Path        string  `json:"path"`
	Commit      string  `json:"commit"`
	GitLabel    string  `json:"gitLabel"`
	Git         *string `json:"git"`
	GitError    string  `json:"gitError,omitempty"`
	Server      *string `json:"server"`
	ServerError string  `json:"serverError,omitempty"`
	Env         bool    `json:"env"`
}

func (m *Module) stackDriftFile(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	file := r.URL.Query().Get("path")
	if !ValidPath(file) {
		platform.Error(w, 400, "Use a repository path")
		return
	}
	s, err := m.Stacks.WebhookTarget(r.Context(), r.PathValue("id"))
	if err != nil || s.Configuration.Source != "git" || s.Configuration.Git == nil {
		platform.Error(w, 404, "Git Stack not found")
		return
	}
	g := *s.Configuration.Git
	repo, err := m.getRepo(r.Context(), g.RepositoryID)
	if err != nil {
		platform.Error(w, 404, "The Stack's Git repository was deleted")
		return
	}
	repo.Branch, repo.Commit = branchOf(g, repo), ""
	c, err := m.credential(r.Context(), repo)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	commit, label := s.GitCommit, "Deployed commit"
	if r.URL.Query().Get("against") == "head" || commit == "" {
		commit, label = g.Commit, "Branch head"
		if commit != "" {
			label = "Pinned commit"
		}
	}
	t, err := OpenTree(r.Context(), repo, c, commit)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	defer t.Close()
	envFiles := stackEnvFiles(s.Configuration)
	env := slices.Contains(envFiles, file)
	tracked, err := t.blobs()
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	// Only files the repository tracks, or the Stack's env files, are read.
	if _, ok := tracked[file]; !ok && !env {
		platform.Error(w, 404, "The repository does not track this file")
		return
	}
	out := StackDriftFile{Path: file, Commit: t.Commit(), GitLabel: label + " " + short12(t.Commit()), Env: env}
	switch {
	case env && file == envFiles[0] && s.Configuration.EnvFile != "":
		masked := stacks.MaskEnv(s.Configuration.EnvFile)
		out.Git, out.GitLabel = &masked, "The Stack's environment"
	case tracked[file].sha != "":
		if text, err := t.Read(file); err != nil {
			out.GitError = err.Error()
		} else {
			if env {
				text = stacks.MaskEnv(text)
			}
			out.Git = &text
		}
	default:
		out.GitError = "Not in the repository at this commit"
	}
	if m.Probe == nil {
		out.ServerError = "This Core cannot read Servers' files"
	} else if res, err := m.Probe(r.Context(), s.EnvironmentID, agentprotocol.StackDriftRequest{Project: s.Name, EnvironmentID: s.EnvironmentID,
		WorkingDirectory: stacks.RepositoryRoot(s.Configuration), Read: file, ReadEnv: env}); err != nil {
		out.ServerError = err.Error()
	} else {
		out.Server = res.Content
	}
	platform.Audit(m.DB, r, "stack.drift.file", s.ID, file)
	platform.JSON(w, 200, out)
}
