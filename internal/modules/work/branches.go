package work

// Create Branch (WMI-3945): someone who may edit an issue makes a branch
// for it at the Git server, in a repository an instance administrator chose
// for the project. The repository's own account makes it, so the choice is
// the grant; the name always holds the issue's key.

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// maxBranchRepos bounds the repositories one project may make branches in.
const maxBranchRepos = 20

// branchesPerMinute bounds the branches one person makes.
const branchesPerMinute = 10

// schemaV48 names the repositories a project's issues may get branches in.
const schemaV48 = `
ALTER TABLE work_projects ADD COLUMN branch_repos text[] NOT NULL DEFAULT '{}';
INSERT INTO module_migrations VALUES('work',48) ON CONFLICT DO NOTHING;`

// BranchRepository is a Git repository WeManageIt knows and may write to.
type BranchRepository struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Branch is the branch new ones start from.
	Branch string `json:"branch"`
}

// BranchRepositories are a project's choice. Available are those an
// instance administrator may choose from, empty for anyone else.
type BranchRepositories struct {
	Repositories []BranchRepository `json:"repositories"`
	Available    []BranchRepository `json:"available"`
}

// BranchRepositoriesInput chooses them.
type BranchRepositoriesInput struct {
	Repositories []string `json:"repositories"`
}

// BranchInput makes a branch for an issue.
type BranchInput struct {
	Repository string `json:"repository"`
	Name       string `json:"name"`
}

// Branch is the branch made.
type Branch struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// BranchServer lists the Git repositories that take a branch through their
// server's API, and makes one there, answering its page.
type BranchServer interface {
	Repositories(ctx context.Context) ([]BranchRepository, error)
	CreateBranch(ctx context.Context, repository, name string) (string, error)
}

// branchRepos are a project's chosen repositories that still exist, and all
// there are.
func (m *Module) branchRepos(ctx context.Context, projectID string) (chosen, all []BranchRepository, err error) {
	chosen = []BranchRepository{}
	if m.Branches == nil {
		return chosen, []BranchRepository{}, nil
	}
	var ids []string
	if err = m.DB.QueryRow(ctx, `SELECT branch_repos FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&ids); err != nil {
		return nil, nil, err
	}
	if all, err = m.Branches.Repositories(ctx); err != nil {
		return nil, nil, err
	}
	for _, r := range all {
		if slices.Contains(ids, r.ID) {
			chosen = append(chosen, r)
		}
	}
	return chosen, all, nil
}

func (m *Module) getBranchRepos(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	chosen, all, err := m.branchRepos(r.Context(), p.ID)
	if err != nil {
		fail(w, err, "Repositories")
		return
	}
	if platform.CurrentUser(r).Role != "admin" || all == nil {
		all = []BranchRepository{}
	}
	platform.JSON(w, 200, BranchRepositories{Repositories: chosen, Available: all})
}

func (m *Module) putBranchRepos(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	if platform.CurrentUser(r).Role != "admin" {
		platform.Error(w, 403, "Only instance administrators choose the repositories branches are made in")
		return
	}
	var in BranchRepositoriesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	was, all, err := m.branchRepos(ctx, p.ID)
	if err != nil {
		fail(w, err, "Repositories")
		return
	}
	ids, names := []string{}, []string{}
	for _, id := range in.Repositories {
		i := slices.IndexFunc(all, func(x BranchRepository) bool { return x.ID == id })
		if i < 0 {
			platform.Error(w, 400, "Choose repositories from the list")
			return
		}
		if !slices.Contains(ids, id) {
			ids, names = append(ids, id), append(names, all[i].Name)
		}
	}
	if len(ids) > maxBranchRepos {
		platform.Error(w, 400, "Choose at most 20 repositories")
		return
	}
	before := []string{}
	for _, x := range was {
		before = append(before, x.Name)
	}
	if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_projects SET branch_repos=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), p.ID, ids); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.branches.repositories", p.Key, "success", before, names)
	}); err != nil {
		fail(w, err, "Repositories")
		return
	}
	m.getBranchRepos(w, r)
}

// issueBranch lists where a branch for an issue may be made, and makes one.
func (m *Module) issueBranch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit issues in this project")
		return
	}
	chosen, _, err := m.branchRepos(ctx, p.ID)
	if err != nil {
		fail(w, err, "Repositories")
		return
	}
	if r.Method == "GET" {
		platform.JSON(w, 200, chosen)
		return
	}
	if err := writable(x, p); err != nil {
		fail(w, err, "Issue")
		return
	}
	var in BranchInput
	if !platform.Decode(w, r, &in) {
		return
	}
	i := slices.IndexFunc(chosen, func(c BranchRepository) bool { return c.ID == in.Repository })
	if i < 0 {
		platform.Error(w, 400, "Choose one of the project's repositories")
		return
	}
	// The key links the branch, and keeps this to the issue's own branches.
	if in.Name = strings.TrimSpace(in.Name); !namesIssue(in.Name, x.key) {
		platform.Error(w, 400, "The branch's name holds "+x.key)
		return
	}
	if err := m.allow(ctx, v.UserID, "branch", branchesPerMinute); err != nil {
		fail(w, err, "Branch")
		return
	}
	link, err := m.Branches.CreateBranch(ctx, in.Repository, in.Name)
	if err != nil {
		platform.Audit(m.DB, r, "work.branch.create", x.key+" "+in.Name, "failure")
		platform.Error(w, 409, Cut("The branch was not made: "+err.Error(), 300))
		return
	}
	// The same reference as the one a push of the branch would add.
	if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,url,created_by) VALUES($1,$2,'branch',$3,$3,$4,$5) ON CONFLICT(issue_id,kind,ref) DO UPDATE SET url=EXCLUDED.url,updated_at=now()`,
			tenantOf(ctx), x.id, in.Name, link, v.Name); err != nil {
			return err
		}
		if err := historyTx(ctx, tx, x.id, v, "branch", "", in.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.branch.create", x.key+" "+in.Name, "success", nil, map[string]any{"repository": chosen[i].Name})
	}); err != nil {
		fail(w, err, "Branch")
		return
	}
	platform.JSON(w, 201, Branch{Name: in.Name, URL: link})
}

// namesIssue says a branch's name holds an issue's key as a word of its own:
// OPS-1-fix does, OPS-12 does not.
// It is read as the Git webhooks read it, so the branch links itself again
// when it is pushed.
func namesIssue(name, key string) bool {
	return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(key) + `\b`).MatchString(name)
}
