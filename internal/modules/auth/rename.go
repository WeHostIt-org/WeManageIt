package auth

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
)

// An administrator can change any account's username. A deleted account
// keeps its name (deleteUser), so a person whose account was recreated
// through single sign-on is called kyle-2 until an administrator gives
// them kyle back; the deleted account then becomes kyle-deleted.
//
// Accounts are identified by ID, but many records also name a person by
// username, and some of those names decide something: the last editor of
// an Action caps what it may do, a plugin acts as whoever installed it. A
// rename carries them all over (carryUsername), so nothing stops working
// for the person and nothing passes to whoever takes the old name.

// UsernameChange is the answer to a rename.
type UsernameChange struct {
	Username string `json:"username"`
	Previous string `json:"previous"`
	// Released is the new name of the deleted account that held Username.
	Released string `json:"released,omitempty"`
}

// usernameColumns are the columns that name a person by username.
var usernameColumns = regexp.MustCompile(`^(.+_by|.+_by_name|by_user|actor|actor_name|run_as|owner|owner_name|schedule_owner|webhook_owner|author|author_name|assignee|assignee_name|requester|requester_name|requested_name|responder|approver|approver_name|principal_name|user_name|username|who|person|change_actor|bypass_users)$`)

// usernameTablesSkipped are the audit trail, which keeps names as they
// were, the accounts themselves, and logins at other systems.
var usernameTablesSkipped = []string{"audit", "users", "auth_mail", "database_instances", "git_accounts", "kube_helm_repos", "registries", "teleport_requests", "teleport_sessions", "uptime_proxies"}

// coreActors are how Core names itself where a username would stand. No
// account is renamed to one, and records with one are not a person's.
var coreActors = []string{"system", "wemanageit", "sso", "audit", "retention", "fileshare"}

// carryUsername changes from to to wherever a record names the account by
// username. Core's own schema only; every tenant's rows are included.
func carryUsername(ctx context.Context, tx pgx.Tx, from, to string) error {
	if from == to || from == "" || slices.Contains(coreActors, strings.ToLower(from)) {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT c.relname::text,a.attname::text,a.atttypid='text[]'::regtype,
 COALESCE((SELECT k.attname::text FROM pg_attribute k WHERE k.attrelid=c.oid AND k.attname IN ('principal_kind','kind') AND k.attnum>0 AND NOT k.attisdropped ORDER BY k.attname DESC LIMIT 1),'')
 FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p') AND NOT c.relispartition AND a.attnum>0 AND NOT a.attisdropped
 AND a.attgenerated='' AND a.atttypid IN ('text'::regtype,'varchar'::regtype,'text[]'::regtype) AND NOT c.relname=ANY($1) ORDER BY 1,2`, usernameTablesSkipped)
	if err != nil {
		return err
	}
	type column struct {
		table, name string
		list        bool
		kind        string
	}
	columns, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c column, err error) {
		err = r.Scan(&c.table, &c.name, &c.list, &c.kind)
		return
	})
	if err != nil {
		return err
	}
	for _, c := range columns {
		if !usernameColumns.MatchString(c.name) {
			continue
		}
		table, name := pgx.Identifier{c.table}.Sanitize(), pgx.Identifier{c.name}.Sanitize()
		sql := `UPDATE ` + table + ` SET ` + name + `=$2::text WHERE ` + name + `=$1::text`
		if c.list {
			sql = `UPDATE ` + table + ` SET ` + name + `=array_replace(` + name + `,$1::text,$2::text) WHERE $1::text=ANY(` + name + `)`
		}
		// A principal may be a group that shares the person's name.
		if c.name == "principal_name" && c.kind != "" {
			sql += ` AND ` + pgx.Identifier{c.kind}.Sanitize() + `='user'`
		}
		// Each statement is used once, so none is prepared and cached.
		if _, err = tx.Exec(ctx, sql, pgx.QueryExecModeExec, from, to); err != nil {
			return err
		}
	}
	return nil
}

// renameError is a refused rename and its HTTP status.
type renameError struct {
	status int
	text   string
}

func (e renameError) Error() string { return e.text }

// setUsername lets an administrator change anyone's username.
func (m *Module) setUsername(w http.ResponseWriter, r *http.Request) {
	// Kept pages show usernames.
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	id := r.PathValue("id")
	if !m.guardAdministrators(w, r, id, false) {
		return
	}
	var in struct {
		Username        string `json:"username"`
		TakeFromDeleted bool   `json:"takeFromDeleted"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Username)
	if len(name) < 3 || len(name) > 64 {
		platform.Error(w, 400, "Use a username of 3–64 characters")
		return
	}
	if problem := usernameProblem(name); problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	if slices.Contains(coreActors, strings.ToLower(name)) {
		platform.Error(w, 400, "WeManageIt uses that name for itself. Choose another")
		return
	}
	// The deleted account whose name is taken is guarded like the target.
	if in.TakeFromDeleted {
		var holder string
		_ = m.DB.QueryRow(r.Context(), `SELECT id::text FROM users WHERE lower(username)=lower($1) AND status='deleted' AND id::text<>$2`, name, id).Scan(&holder)
		if holder != "" && !m.guardAdministrators(w, r, holder, false) {
			return
		}
	}
	out, err := m.rename(r, id, name, in.TakeFromDeleted)
	var refused renameError
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &refused):
		platform.Error(w, refused.status, refused.text)
		return
	case errors.As(err, &pg) && pg.Code == "23505":
		platform.Error(w, 409, "Another account uses this username")
		return
	case errors.As(err, &pg) && (pg.Code == "55P03" || pg.Code == "40P01"):
		platform.Error(w, 503, "Records of this account are being changed right now. Nothing was renamed; try again in a minute")
		return
	case err != nil:
		platform.Error(w, 500, "Could not change the username; nothing was renamed")
		return
	}
	// Live terminals are listed and ended by username.
	if m.Terminals != nil && out.Previous != out.Username {
		m.Terminals(out.Previous, true)
	}
	platform.JSON(w, 200, out)
}

// rename changes the username of account id in one transaction.
func (m *Module) rename(r *http.Request, id, name string, takeFromDeleted bool) (UsernameChange, error) {
	ctx := r.Context()
	out := UsernameChange{Username: name}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.auth.users'))`); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='10s'`); err != nil {
		return out, err
	}
	var managed bool
	err = tx.QueryRow(ctx, `SELECT username,EXISTS(SELECT 1 FROM auth_scim_users WHERE user_id=users.id) FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&out.Previous, &managed)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, renameError{404, "User not found"}
	}
	if err != nil {
		return out, err
	}
	if managed {
		return out, renameError{409, "A SCIM connector names this account; change the username at its identity provider"}
	}
	if out.Previous == name {
		return out, nil
	}
	move := func(id, from, to string) error {
		if _, err := tx.Exec(ctx, `UPDATE users SET username=$2 WHERE id::text=$1`, id, to); err != nil {
			return err
		}
		if err := carryUsername(ctx, tx, from, to); err != nil {
			return err
		}
		return platform.WriteAudit(ctx, tx, platform.Entry(r, "user.rename", id, "renamed "+from+" to "+to, map[string]string{"from": from, "to": to}))
	}
	var holder, held, status string
	err = tx.QueryRow(ctx, `SELECT id::text,username,status FROM users WHERE lower(username)=lower($1) AND id::text<>$2 ORDER BY username=$1 DESC LIMIT 1 FOR UPDATE`, name, id).Scan(&holder, &held, &status)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return out, err
	case status != "deleted":
		return out, renameError{409, "Another account uses this username"}
	case !takeFromDeleted:
		return out, renameError{409, "The deleted account " + held + " still holds this username. Confirm that it gives the name up (takeFromDeleted)"}
	default:
		if out.Released, err = uniqueUsername(ctx, tx, cleanName(held, 64-len("-deleted"))+"-deleted", nil); err != nil {
			return out, err
		}
		if err = move(holder, held, out.Released); err != nil {
			return out, err
		}
	}
	if err = move(id, out.Previous, name); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}
