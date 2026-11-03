package git

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
)

// Usage is one item that references a repository or account, so deleting
// it is blocked until the item goes.
type Usage struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Detail tells same-named items apart, such as a Stack's Server.
	Detail string `json:"detail,omitempty"`
	// Route is the web UI's location of the item (a #hash).
	Route string `json:"route"`
}

// Usages lists what uses a repository or account. Hidden counts the items
// the viewer may not open: they are counted, never named.
type Usages struct {
	Items  []Usage `json:"items"`
	Hidden int     `json:"hidden"`
}

// Blocked reports whether anything uses the target.
func (u Usages) Blocked() bool { return len(u.Items)+u.Hidden > 0 }

// Summary says what uses the target, such as "42 Stacks and 6 Checkouts".
func (u Usages) Summary() string {
	counts := map[string]int{}
	for _, it := range u.Items {
		counts[it.Kind]++
	}
	var parts []string
	for _, k := range usageKinds {
		if n := counts[k.kind]; n > 0 {
			parts = append(parts, plural(n, k.label))
		}
	}
	if u.Hidden > 0 {
		parts = append(parts, plural(u.Hidden, "item")+" you can't view")
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}

func plural(n int, label string) string {
	if n == 1 {
		return "1 " + label
	}
	return fmt.Sprintf("%d %ss", n, label)
}

// usageSource is one table whose rows reference a repository or account.
type usageSource struct {
	table, column string
	kind          string
	// perm is the permission kind that decides who may view an item; ""
	// leaves it to the endpoint's role check.
	perm string
	// detail is an SQL expression over t naming the item's context.
	detail string
	// route is the item's UI location; {id} is its ID.
	route string
}

// repositoryUsers are the tables whose rows keep a repository from being
// deleted. TestRepositoryUsagesCoverEveryForeignKey fails when a table
// referencing git_repositories is missing here.
var repositoryUsers = []usageSource{
	{"stacks", "repository_id", "stack", "stack", "(SELECT e.name FROM environments e WHERE e.id=t.environment_id)", "#stack/{id}/overview"},
	{"checkouts", "repository_id", "checkout", "checkout", "(SELECT e.name FROM environments e WHERE e.id=t.environment_id)", "#Checkouts"},
	{"builds", "repository_id", "build", "build", "", "#Image%20builds"},
	{"fleet_deployments", "repository_id", "fleet-deployment", "", "", "#Fleets"},
	{"gitops_syncs", "repository_id", "resource-sync", "", "", "#Resource%20syncs"},
	{"webhook_triggers", "repository_id", "webhook", "", "", "#Git%20webhooks"},
	{"website_sites", "repository_id", "website", "", "", "#Sites"},
}

// accountUsers are the tables whose rows keep an account from being deleted.
var accountUsers = []usageSource{
	{"git_repositories", "account_id", "repository", "repository", "", "#Git%20repositories"},
}

// usageKinds name each kind in messages, in the order they are listed.
var usageKinds = []struct{ kind, label string }{
	{"stack", "Stack"}, {"checkout", "Checkout"}, {"build", "Build"}, {"fleet-deployment", "Fleet Deployment"},
	{"resource-sync", "Resource Sync"}, {"webhook", "Git Webhook"}, {"website", "Website"}, {"repository", "Repository"},
}

// UsageColumns lists the "table.column" references the usages queries
// cover, for the test that compares them with the database's foreign keys.
func UsageColumns() (repository, account []string) {
	for _, s := range repositoryUsers {
		repository = append(repository, s.table+"."+s.column)
	}
	for _, s := range accountUsers {
		account = append(account, s.table+"."+s.column)
	}
	return repository, account
}

// RepositoryUsages lists what uses a repository, as reach allows.
func (m *Module) RepositoryUsages(ctx context.Context, id string, reach platform.Reach) (Usages, error) {
	return m.usages(ctx, repositoryUsers, id, reach)
}

// AccountUsages lists the repositories that use an account, as reach allows.
func (m *Module) AccountUsages(ctx context.Context, id string, reach platform.Reach) (Usages, error) {
	return m.usages(ctx, accountUsers, id, reach)
}

// usages is the one query behind both: every source table that exists
// (a module may be absent, as in tests) contributes its referencing rows.
func (m *Module) usages(ctx context.Context, sources []usageSource, id string, reach platform.Reach) (Usages, error) {
	out := Usages{Items: []Usage{}}
	names := make([]string, len(sources))
	for i, s := range sources {
		names[i] = s.table
	}
	rows, err := m.DB.Query(ctx, `SELECT t FROM unnest($1::text[]) t WHERE to_regclass(t) IS NOT NULL`, names)
	if err != nil {
		return out, err
	}
	present, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return out, err
	}
	exists := map[string]bool{}
	for _, t := range present {
		exists[t] = true
	}
	var parts []string
	index := map[string]usageSource{}
	for i, s := range sources {
		if !exists[s.table] {
			continue
		}
		detail := s.detail
		if detail == "" {
			detail = "''"
		}
		index[s.kind] = s
		parts = append(parts, fmt.Sprintf(`SELECT %d,'%s',t.id::text,t.name,COALESCE(%s,'') FROM %s t WHERE t.%s=$1::uuid`, i, s.kind, detail, s.table, s.column))
	}
	if len(parts) == 0 {
		return out, nil
	}
	rows, err = m.DB.Query(ctx, strings.Join(parts, " UNION ALL ")+` ORDER BY 1,4,5`, id)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var order int
		var u Usage
		if err = rows.Scan(&order, &u.Kind, &u.ID, &u.Name, &u.Detail); err != nil {
			return out, err
		}
		s := index[u.Kind]
		if s.perm != "" && !reach(s.perm, u.ID) {
			out.Hidden++
			continue
		}
		u.Route = strings.ReplaceAll(s.route, "{id}", u.ID)
		out.Items = append(out.Items, u)
	}
	return out, rows.Err()
}

// foreignKeyViolation reports a delete Postgres refused because rows still
// reference the target: 23503 for NO ACTION references, 23001 for the
// ON DELETE RESTRICT ones most tables declare.
func foreignKeyViolation(err error) (*pgconn.PgError, bool) {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "23001") {
		return pg, true
	}
	return nil, false
}

// blockedError answers a delete that something still uses: 409 with the
// usages, so the UI can list them. A referencing table usages does not
// know is named from the error itself rather than left unexplained.
func blockedError(w http.ResponseWriter, what string, u Usages, pg *pgconn.PgError) {
	msg := what + " is used by " + u.Summary() + ". Remove or reassign them first."
	if !u.Blocked() {
		msg = what + " is still referenced by " + pg.TableName + ". Remove those rows first."
	}
	platform.JSON(w, 409, map[string]any{"error": msg, "usages": u})
}

func (m *Module) repositoryUsages(w http.ResponseWriter, r *http.Request) {
	m.serveUsages(w, r, "git_repositories", repositoryUsers, "Repository not found")
}

func (m *Module) accountUsages(w http.ResponseWriter, r *http.Request) {
	m.serveUsages(w, r, "git_accounts", accountUsers, "Account not found")
}

func (m *Module) serveUsages(w http.ResponseWriter, r *http.Request, table string, sources []usageSource, missing string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	var found bool
	if err := m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM `+table+` WHERE id::text=$1)`, id).Scan(&found); err != nil || !found {
		platform.Error(w, 404, missing)
		return
	}
	u, err := m.usages(r.Context(), sources, id, platform.Reaching(r, "read"))
	if err != nil {
		platform.Error(w, 500, "Could not list what uses it")
		return
	}
	platform.JSON(w, 200, u)
}
