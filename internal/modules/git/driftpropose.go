package git

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/platform"
)

// Keeping a change made on the Server (POST /api/stacks/{id}/drift/propose):
// the Server's versions of tracked files a Git Stack's drift found changed
// are committed on a new branch and proposed to the Stack's branch as a
// merge or pull request, through the repository's own account. Nothing is
// committed to the Stack's branch itself, and env files are never proposed:
// their values are secrets. Once the request is merged, Deploy From Git
// deploys it without changing those files on the Server.

// maxProposeFiles bounds the files of one proposal.
const maxProposeFiles = 50

// ProposeInput names the files to keep.
type ProposeInput struct {
	Paths []string `json:"paths"`
}

var branchUnsafe = regexp.MustCompile(`[^a-z0-9-]+`)

// proposeBranch is the new branch a proposal is committed on.
func proposeBranch(stack string, at time.Time) string {
	name := strings.Trim(branchUnsafe.ReplaceAllString(strings.ToLower(stack), "-"), "-")
	if name == "" {
		name = "stack"
	}
	return fmt.Sprintf("wemanageit/%s-server-changes-%d", name[:min(len(name), 60)], at.Unix())
}

// checkProposePaths refuses a proposal of nothing, too much, paths outside
// the repository, the Stack's env files, or files the commit does not track.
func checkProposePaths(paths, envFiles []string, tracked map[string]treeBlob) error {
	if len(paths) == 0 {
		return errors.New("Choose at least one file to keep")
	}
	if len(paths) > maxProposeFiles {
		return fmt.Errorf("Choose at most %d files", maxProposeFiles)
	}
	seen := map[string]bool{}
	for _, p := range paths {
		switch {
		case !ValidPath(p):
			return fmt.Errorf("%s is not a repository path", p)
		case seen[p]:
			return fmt.Errorf("%s is listed twice", p)
		case slices.Contains(envFiles, p):
			return fmt.Errorf("%s is an env file; its values are secrets, so it is not proposed to the repository", p)
		case tracked[p].sha == "":
			return fmt.Errorf("The repository does not track %s, so there is no change to keep", p)
		}
		seen[p] = true
	}
	return nil
}

func (m *Module) stackDriftPropose(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProposeInput
	if !platform.Decode(w, r, &in) {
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
	if c.Token == "" {
		platform.Error(w, 400, "The repository's account has no token, so WeManageIt cannot push a branch to it. Add a token to its Git account, or copy the change into the repository yourself")
		return
	}
	commit := s.GitCommit
	if commit == "" {
		commit = g.Commit
	}
	t, err := OpenTree(r.Context(), repo, c, commit)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	tracked, err := t.blobs()
	t.Close()
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if err := checkProposePaths(in.Paths, stackEnvFiles(s.Configuration), tracked); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Probe == nil {
		platform.Error(w, 502, "This Core cannot read Servers' files")
		return
	}
	files := map[string][]byte{}
	for _, p := range in.Paths {
		res, err := m.Probe(r.Context(), s.EnvironmentID, agentprotocol.StackDriftRequest{Project: s.Name, EnvironmentID: s.EnvironmentID,
			WorkingDirectory: stacks.RepositoryRoot(s.Configuration), Read: p})
		if err != nil {
			platform.Error(w, 502, "Could not read "+p+" on the Server: "+err.Error())
			return
		}
		if res.Content == nil {
			platform.Error(w, 400, p+" is not on the Server, so there is no change to keep")
			return
		}
		files[p] = []byte(*res.Content)
	}
	branch := proposeBranch(s.Name, time.Now())
	title := "Keep changes made on the Server to " + s.Name
	description := "WeManageIt found these files changed on the Server, compared with the commit deployed, and proposes the Server's versions:\n\n- " + strings.Join(in.Paths, "\n- ")
	sha, err := CommitBranch(r.Context(), repo, c, branch, files, title+"\n\n"+description, "WeManageIt", "")
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	out := Change{Branch: branch, Commit: sha}
	if link, err := OpenRequest(r.Context(), repo, c, branch, title, description); err != nil {
		out.URL, out.Note = compareURL(repo, branch), "The branch was pushed, but no request was opened: "+err.Error()
	} else {
		out.URL, out.Request = link, true
	}
	platform.Audit(m.DB, r, "stack.drift.propose", s.ID, strings.Join(in.Paths, ","))
	platform.JSON(w, 200, out)
}
