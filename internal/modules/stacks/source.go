package stacks

import (
	"context"
	"net/http"
	"time"

	"wemanageit/internal/platform"
)

// Ownership says where a saved stack's definition comes from when Git owns
// it: a Resource Sync or a Git repository deployment. Drift reports a
// definition changed in WeManageIt since the sync last applied it.
type Ownership struct {
	Kind          string     `json:"kind"` // "sync" or "repository"
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Repository    string     `json:"repository"`
	URL           string     `json:"url"`
	Branch        string     `json:"branch"`
	Path          string     `json:"path"`
	AppliedCommit string     `json:"appliedCommit,omitempty"`
	AppliedAt     *time.Time `json:"appliedAt,omitempty"`
	GitOnly       bool       `json:"gitOnly"`
	Drift         bool       `json:"drift"`
}

// Source describes a saved stack's definition: its mode ("editor": edited
// in WeManageIt, "host": files on the server), its version, and the Git
// owner when one manages it.
type Source struct {
	Mode      string     `json:"mode"`
	Version   int        `json:"version"`
	Updated   string     `json:"updated"`
	Files     []string   `json:"files"`
	HostFiles []string   `json:"hostFiles"`
	Owner     *Ownership `json:"owner,omitempty"`
	Git       *GitState  `json:"git,omitempty"`
}

// GitState is a Git Stack's repository and commits.
type GitState struct {
	RepositoryID string `json:"repositoryId"`
	Repository   string `json:"repository"`
	URL          string `json:"url"`
	Branch       string `json:"branch"`
	Pinned       string `json:"pinned,omitempty"`
	RunDirectory string `json:"runDirectory"`
	Deployed     string `json:"deployed,omitempty"`
	Latest       string `json:"latest,omitempty"`
}

func (m *Module) source(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	out := Source{Mode: s.Configuration.Source, Version: s.Version, Updated: s.Updated, Files: []string{"compose.yaml"}, HostFiles: s.Configuration.HostFiles}
	if out.Mode == "" {
		out.Mode = "editor"
	}
	for _, f := range s.Configuration.Files {
		out.Files = append(out.Files, f.Name)
	}
	if out.HostFiles == nil {
		out.HostFiles = []string{}
	}
	if g := s.Configuration.Git; out.Mode == "git" && g != nil {
		out.Files = g.FilePaths
		state := GitState{RepositoryID: g.RepositoryID, Branch: g.Branch, Pinned: g.Commit, RunDirectory: g.RunDirectory, Deployed: s.GitCommit, Latest: s.GitLatest}
		var branch string
		if m.DB.QueryRow(r.Context(), `SELECT name,url,branch FROM git_repositories WHERE id::text=$1`, g.RepositoryID).Scan(&state.Repository, &state.URL, &branch) == nil && state.Branch == "" {
			state.Branch = branch
		}
		out.Git = &state
	}
	if m.Owner != nil {
		if out.Owner, err = m.Owner(r.Context(), s.EnvironmentID, s.Name, s.Definition); err != nil {
			platform.Error(w, 503, "Could not check the stack's Git ownership")
			return
		}
	}
	platform.JSON(w, 200, out)
}

// OwnerLookup finds the Git owner of a stack; definition is its saved
// Compose file, compared with what the owner last applied.
type OwnerLookup func(ctx context.Context, environmentID, project, definition string) (*Ownership, error)
