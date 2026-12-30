package advertising

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Levels are what someone may do with an ad account, each including the one
// before it. Only viewer and admin differ today: creating, budgets and
// publishing arrive with the parts of the workspace that need them.
var Levels = []string{"viewer", "creator", "buyer", "publisher", "admin"}

func rank(level string) int { return slices.Index(Levels, level) + 1 }

// Grant gives a person or a group a level on an account.
type Grant struct {
	Kind  string `json:"kind"`
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"`
}

// AccessInput replaces an account's grants.
type AccessInput struct {
	Grants []Grant `json:"grants"`
}

// Access is who may see or use an account.
type Access struct {
	Account string  `json:"account"`
	Grants  []Grant `json:"grants"`
}

const maxGrants = 200

func (m *Module) holds(r *http.Request, right string) bool {
	return m.HoldsRight != nil && m.HoldsRight(r, right)
}

func (m *Module) manages(r *http.Request) bool {
	return platform.CurrentUser(r).Role == "admin" || m.holds(r, ManageRight)
}

func (m *Module) mustManage(w http.ResponseWriter, r *http.Request) bool {
	if m.manages(r) {
		return true
	}
	platform.Error(w, 403, "Connecting ad networks needs the Manage advertising right")
	return false
}

// levels are the levels the request's person has, by account. Someone who
// manages Advertising has every account as admin, and someone who may read it
// has every account as viewer at least.
func (m *Module) levels(r *http.Request) (map[string]string, error) {
	base := ""
	switch {
	case m.manages(r):
		base = "admin"
	case m.holds(r, ReadRight):
		base = "viewer"
	}
	rows, err := m.DB.Query(r.Context(), `SELECT a.id::text, COALESCE(g.level,'') FROM advertising_accounts a
 LEFT JOIN advertising_grants g ON g.account_id=a.id AND ((g.kind='user' AND g.subject=$2)
 OR (g.kind='group' AND g.subject IN (SELECT group_id::text FROM iam_group_members WHERE user_id::text=$2)))
 WHERE a.tenant_id=$1`, owner(r.Context()), platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, level string
		if err = rows.Scan(&id, &level); err != nil {
			return nil, err
		}
		if rank(base) > rank(level) {
			level = base
		}
		if rank(level) > rank(out[id]) {
			out[id] = level
		}
	}
	return out, rows.Err()
}

func keysOf(levels map[string]string) []string {
	out := make([]string, 0, len(levels))
	for id := range levels {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// atLeast answers for an account the person may not use at a level. One
// they cannot see at all does not exist for them.
func (m *Module) atLeast(w http.ResponseWriter, r *http.Request, level string) (string, bool) {
	id := r.PathValue("id")
	levels, err := m.levels(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the ad account")
		return "", false
	}
	has, ok := levels[id]
	if !ok || !uuidText.MatchString(id) {
		platform.Error(w, 404, "Ad account not found")
		return "", false
	}
	if rank(has) < rank(level) {
		platform.Error(w, 403, "This needs "+level+" access to the ad account")
		return "", false
	}
	return id, true
}

func grantsOf(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, account string) ([]Grant, error) {
	rows, err := q.Query(ctx, `SELECT g.kind,g.subject,COALESCE(u.username,i.name,''),g.level FROM advertising_grants g
 LEFT JOIN users u ON g.kind='user' AND u.id::text=g.subject LEFT JOIN iam_groups i ON g.kind='group' AND i.id::text=g.subject
 WHERE g.account_id=$1 AND (u.id IS NOT NULL OR i.id IS NOT NULL) ORDER BY g.kind,3`, account)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Grant, error) {
		var g Grant
		return g, row.Scan(&g.Kind, &g.ID, &g.Name, &g.Level)
	})
	if out == nil {
		out = []Grant{}
	}
	return out, err
}

func (m *Module) readAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := m.atLeast(w, r, "admin")
	if !ok {
		return
	}
	list, err := grantsOf(r.Context(), m.DB, id)
	if err != nil {
		platform.Error(w, 500, "Could not load who may use the account")
		return
	}
	platform.JSON(w, 200, Access{id, list})
}

func (m *Module) saveAccess(w http.ResponseWriter, r *http.Request) {
	id, ok := m.atLeast(w, r, "admin")
	if !ok {
		return
	}
	var in AccessInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Grants) > maxGrants {
		platform.Error(w, 400, "Give access to at most 200 people and groups")
		return
	}
	ctx := r.Context()
	seen := map[string]bool{}
	for _, g := range in.Grants {
		if (g.Kind != "user" && g.Kind != "group") || !uuidText.MatchString(g.ID) || rank(g.Level) == 0 {
			platform.Error(w, 400, "Each entry names a user or a group, and a level: "+strings.Join(Levels, ", "))
			return
		}
		if seen[g.Kind+g.ID] {
			platform.Error(w, 400, "Name each person and group once")
			return
		}
		seen[g.Kind+g.ID] = true
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save who may use the account")
		return
	}
	defer tx.Rollback(ctx)
	// Two people saving at once take turns.
	if _, err = tx.Exec(ctx, `SELECT 1 FROM advertising_accounts WHERE id=$1 FOR UPDATE`, id); err != nil {
		platform.Error(w, 500, "Could not save who may use the account")
		return
	}
	before, err := grantsOf(ctx, tx, id)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM advertising_grants WHERE account_id=$1`, id)
	}
	for _, g := range in.Grants {
		if err != nil {
			break
		}
		var known bool
		q := `SELECT EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND kind='person')`
		if g.Kind == "group" {
			q = `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1)`
		}
		if err = tx.QueryRow(ctx, q, g.ID).Scan(&known); err == nil && !known {
			platform.Error(w, 400, "A person or group in the list no longer exists")
			return
		}
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO advertising_grants(account_id,kind,subject,level,granted_by,tenant_id) VALUES($1,$2,$3,$4,$5,$6)`,
				id, g.Kind, g.ID, g.Level, platform.CurrentUser(r).Username, owner(ctx))
		}
	}
	var after []Grant
	if err == nil {
		after, err = grantsOf(ctx, tx, id)
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "advertising.access.update", id, "success", before, after)
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save who may use the account")
		return
	}
	platform.JSON(w, 200, Access{id, after})
}

// Person is someone, or a group, access can be given to.
type Person struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

// findPeople searches the people and groups an account's admin may give
// access to.
func (m *Module) findPeople(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.atLeast(w, r, "admin"); !ok {
		return
	}
	term := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(term) > 100 {
		term = term[:100]
	}
	rows, err := m.DB.Query(r.Context(), `SELECT kind,id,name FROM (
 SELECT 'group' kind,id::text id,name FROM iam_groups UNION ALL
 SELECT 'user',id::text,username FROM users WHERE kind='person' AND status='active') p
 WHERE strpos(lower(name),lower($1))>0 ORDER BY kind,lower(name) LIMIT 100`, term)
	if err != nil {
		platform.Error(w, 500, "Could not search people")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Person, error) {
		var p Person
		return p, row.Scan(&p.Kind, &p.ID, &p.Name)
	})
	if err != nil {
		platform.Error(w, 500, "Could not search people")
		return
	}
	if out == nil {
		out = []Person{}
	}
	platform.JSON(w, 200, out)
}
