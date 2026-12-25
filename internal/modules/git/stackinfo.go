package git

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// A Git Stack's Info: the commit deployed and the branch's latest, how far
// behind the Stack is, and its Compose and env files at both commits. Core
// fetches them with the repository's account; credentials never reach the
// browser.

// HistoryLimit bounds the commits read to count how far behind a Stack is.
const HistoryLimit = 500

// infoTTL is how long a Stack's Info is reused before fetching again.
const infoTTL = time.Minute

// CommitInfo describes one commit.
type CommitInfo struct {
	SHA     string    `json:"sha"`
	Message string    `json:"message"`
	Author  string    `json:"author"`
	Time    time.Time `json:"time"`
	// URL opens the commit on the Git host, when its address pattern is known.
	URL string `json:"url,omitempty"`
}

// StackFile is a Compose or env file of a Git Stack at the deployed and
// the latest commit. Env files hold keys with masked values unless they
// were revealed. A missing file has no content and Missing set.
type StackFile struct {
	Path            string  `json:"path"`
	Kind            string  `json:"kind"` // compose or env
	Deployed        *string `json:"deployed"`
	Latest          *string `json:"latest"`
	DeployedError   string  `json:"deployedError,omitempty"`
	LatestError     string  `json:"latestError,omitempty"`
	MissingAtLatest bool    `json:"missingAtLatest,omitempty"`
}

// StackInfo is GET /api/stacks/{id}/git.
type StackInfo struct {
	RepositoryID string `json:"repositoryId"`
	Repository   string `json:"repository"`
	URL          string `json:"url"`
	Branch       string `json:"branch"`
	// Pinned is the commit the Stack is pinned to, if any.
	Pinned       string      `json:"pinned,omitempty"`
	RunDirectory string      `json:"runDirectory"`
	Deployed     *CommitInfo `json:"deployed"`
	Latest       *CommitInfo `json:"latest"`
	// Behind counts the branch's commits after the deployed one; Unknown
	// says the deployed commit is not within the last HistoryLimit commits
	// of the branch (further behind, or not on it).
	Behind  int  `json:"behind"`
	Unknown bool `json:"unknown"`
	// DeployedBy and DeployedAt are from the last successful deploy.
	DeployedBy string     `json:"deployedBy,omitempty"`
	DeployedAt *time.Time `json:"deployedAt,omitempty"`
	// Deployments are the Stack's last deploys, newest first; the newest
	// carries its files, env keys and the configuration rendered for it.
	Deployments []stacks.DeployRecord `json:"deployments"`
	Files       []StackFile           `json:"files"`
	// Revealed says env values are shown.
	Revealed  bool      `json:"revealed"`
	FetchedAt time.Time `json:"fetchedAt"`
}

type infoEntry struct {
	key  string
	at   time.Time
	info StackInfo
}

var infoCache sync.Map // stack ID → infoEntry

// stackInfo answers GET /api/stacks/{id}/git; ?fresh=true fetches again
// and records the branch's latest commit, ?reveal=true shows env values
// to administrators when Settings allow.
func (m *Module) stackInfo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	reveal := r.URL.Query().Get("reveal") == "true"
	if reveal {
		g, err := settings.Load(r.Context(), m.DB)
		if err != nil || g.MaskEnvironment || platform.CurrentUser(r).Role != "admin" || delegated(r) {
			platform.Error(w, 403, "Only administrators may reveal environment values, and only when Settings allow it")
			return
		}
	}
	s, err := m.Stacks.WebhookTarget(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	if s.Configuration.Source != "git" || s.Configuration.Git == nil {
		platform.Error(w, 400, "This Stack does not deploy from Git")
		return
	}
	key := strings.Join([]string{strconv.Itoa(s.Version), s.GitCommit, strconv.FormatBool(reveal)}, ":")
	if e, ok := infoCache.Load(s.ID); ok && r.URL.Query().Get("fresh") != "true" {
		if e := e.(infoEntry); e.key == key && time.Since(e.at) < infoTTL {
			platform.JSON(w, 200, e.info)
			return
		}
	}
	info, err := m.StackInfo(r.Context(), s, reveal)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if info.Latest != nil {
		m.Stacks.RecordLatest(r.Context(), s.ID, info.Latest.SHA)
	}
	if reveal {
		platform.Audit(m.DB, r, "stack.git.reveal", s.ID, "success")
	}
	infoCache.Store(s.ID, infoEntry{key: key, at: time.Now(), info: info})
	platform.JSON(w, 200, info)
}

// StackInfo fetches a Git Stack's deployed and latest commits and files.
func (m *Module) StackInfo(ctx context.Context, s stacks.Stack, reveal bool) (StackInfo, error) {
	g := *s.Configuration.Git
	repo, err := m.getRepo(ctx, g.RepositoryID)
	if err != nil {
		return StackInfo{}, errors.New("The Stack's Git repository was deleted")
	}
	repo.Branch, repo.Commit = branchOf(g, repo), ""
	c, err := m.credential(ctx, repo)
	if err != nil {
		return StackInfo{}, err
	}
	info := StackInfo{RepositoryID: repo.ID, Repository: repo.Name, URL: repo.URL, Branch: repo.Branch, Pinned: g.Commit, RunDirectory: g.RunDirectory, Files: []StackFile{}, Revealed: reveal, FetchedAt: time.Now().UTC()}
	// The branch's head, or the pin, is the latest commit to deploy.
	latest, err := OpenTree(ctx, repo, c, g.Commit)
	if err != nil {
		return info, err
	}
	defer latest.Close()
	if info.Latest, err = latest.describe(repo); err != nil {
		return info, err
	}
	var deployed *Tree
	if s.GitCommit != "" {
		if s.GitCommit == latest.Commit() {
			deployed, info.Deployed = latest, info.Latest
		} else if t, err := OpenTree(ctx, repo, c, s.GitCommit); err == nil {
			defer t.Close()
			deployed = t
			info.Deployed, _ = t.describe(repo)
		}
	}
	if s.GitCommit != "" && s.GitCommit != latest.Commit() && g.Commit == "" {
		info.Behind, info.Unknown, err = behind(ctx, repo, c, s.GitCommit)
		if err != nil {
			info.Unknown = true
		}
	}
	// Deploys of the Stack hold its project lock on its Server.
	var endpoint string
	if m.DB.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, s.EnvironmentID).Scan(&endpoint) == nil {
		_ = m.DB.QueryRow(ctx, `SELECT actor,finished_at FROM jobs WHERE kind='compose.deploy' AND state='succeeded' AND resource=$1 ORDER BY finished_at DESC LIMIT 1`, "compose:"+strings.TrimRight(endpoint, "/")+":"+s.Name).Scan(&info.DeployedBy, &info.DeployedAt)
	}
	read := func(t *Tree, file string, env bool) (*string, string, bool) {
		if t == nil {
			return nil, "", false
		}
		mode, err := t.run(1024, "ls-tree", t.commit, "--", file)
		if err != nil {
			return nil, err.Error(), false
		}
		if strings.TrimSpace(mode) == "" {
			return nil, "Not in the repository at this commit", true
		}
		body, err := t.Read(file)
		if err != nil {
			return nil, err.Error(), false
		}
		if env && !reveal {
			body = stacks.MaskEnv(body)
		}
		return &body, "", false
	}
	add := func(file, kind string) {
		f := StackFile{Path: file, Kind: kind}
		var missing bool
		f.Deployed, f.DeployedError, _ = read(deployed, file, kind == "env")
		f.Latest, f.LatestError, missing = read(latest, file, kind == "env")
		f.MissingAtLatest = missing
		// An env file path the repository does not have is written by
		// WeManageIt from the Stack's environment, not read from Git.
		if kind == "env" && f.Deployed == nil && f.Latest == nil && missing {
			return
		}
		info.Files = append(info.Files, f)
	}
	for _, file := range g.Files() {
		add(file, "compose")
	}
	for _, f := range s.Configuration.AdditionalEnvFiles {
		add(path.Join(g.RunDirectory, f.Path), "env")
	}
	envPath := s.Configuration.EnvFilePath
	if envPath == "" {
		envPath = ".env"
	}
	add(path.Join(g.RunDirectory, envPath), "env")
	// The deploy records say who deployed what, and the configuration it ran.
	if d, err := m.Stacks.Deployments(ctx, s.ID); err == nil {
		info.Deployments = d
		if len(d) > 0 && d[0].Commit == s.GitCommit {
			info.DeployedBy, info.DeployedAt = d[0].Actor, &d[0].DeployedAt
		}
	}
	if info.Deployments == nil {
		info.Deployments = []stacks.DeployRecord{}
	}
	info.FetchedAt = time.Now().UTC()
	return info, nil
}

// CommitTime is when a Git Stack's commit was made, and its page on the Git
// host. It fetches the commit, so callers ask once and keep the answer.
func (m *Module) CommitTime(ctx context.Context, stackID, sha string) (time.Time, string, error) {
	s, err := m.Stacks.WebhookTarget(ctx, stackID)
	if err != nil {
		return time.Time{}, "", err
	}
	if s.Configuration.Git == nil {
		return time.Time{}, "", errors.New("This Stack does not deploy from Git")
	}
	repo, err := m.getRepo(ctx, s.Configuration.Git.RepositoryID)
	if err != nil {
		return time.Time{}, "", errors.New("The Stack's Git repository was deleted")
	}
	c, err := m.credential(ctx, repo)
	if err != nil {
		return time.Time{}, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	t, err := OpenTree(ctx, repo, c, sha)
	if err != nil {
		return time.Time{}, "", err
	}
	defer t.Close()
	info, err := t.describe(repo)
	if err != nil {
		return time.Time{}, "", err
	}
	return info.Time, info.URL, nil
}

// describe reads the fetched commit's subject, author and time.
func (t *Tree) describe(r Repo) (*CommitInfo, error) {
	out, err := t.run(16384, "log", "-1", "--format=%H%x00%s%x00%an%x00%aI", t.commit)
	if err != nil {
		return nil, err
	}
	parts := strings.SplitN(strings.TrimSpace(out), "\x00", 4)
	if len(parts) != 4 {
		return nil, errors.New("Could not read the commit")
	}
	at, _ := time.Parse(time.RFC3339, parts[3])
	return &CommitInfo{SHA: parts[0], Message: parts[1], Author: parts[2], Time: at.UTC(), URL: CommitURL(r, parts[0])}, nil
}

// CommitURL links a commit on its Git host, for providers whose address
// pattern is known.
func CommitURL(r Repo, sha string) string {
	base := strings.TrimSuffix(strings.TrimSuffix(r.URL, "/"), ".git")
	switch r.Provider {
	case "github", "gitea", "forgejo":
		return base + "/commit/" + sha
	case "gitlab":
		return base + "/-/commit/" + sha
	case "bitbucket":
		return base + "/commits/" + sha
	}
	return ""
}

// behind counts the branch's commits after deployed, reading only commits
// (no trees or files) and at most HistoryLimit of them. unknown says the
// deployed commit is not among them.
func behind(ctx context.Context, r Repo, c Credential, deployed string) (int, bool, error) {
	// A server without partial fetches may stall on one; the count is
	// then unknown rather than holding up the rest of the Info.
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	t, err := newTree(ctx, c)
	if err != nil {
		return 0, true, err
	}
	defer t.Close()
	if _, err = t.run(4096, "init", "--bare", "."); err != nil {
		return 0, true, err
	}
	if _, err = t.run(4096, "fetch", "--no-tags", "--filter=tree:0", "--depth="+strconv.Itoa(HistoryLimit), "--", r.URL, "refs/heads/"+r.Branch); err != nil {
		return 0, true, err
	}
	if !fullSHA.MatchString(deployed) {
		return 0, true, nil
	}
	if _, err = t.run(128, "cat-file", "-e", deployed+"^{commit}"); err != nil {
		return 0, true, nil
	}
	if _, err = t.run(128, "merge-base", "--is-ancestor", deployed, "FETCH_HEAD"); err != nil {
		return 0, true, nil
	}
	out, err := t.run(128, "rev-list", "--count", deployed+"..FETCH_HEAD")
	if err != nil {
		return 0, true, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	return n, err != nil, err
}

// delegated reports a request served through a permission or right rather
// than by an administrator: it may read env keys, never their values.
func delegated(r *http.Request) bool {
	_, ok := platform.DelegationFrom(r.Context())
	return ok || platform.RaisedWithoutGrant(r.Context())
}
