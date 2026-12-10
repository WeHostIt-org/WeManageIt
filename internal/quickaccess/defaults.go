package quickaccess

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
)

// Default favourites: entries an administrator gives everyone, a group or
// one person (the same Applies To as Sections). Each person receives each
// default once, the first time their Quick Access is read after it applies
// to them; quick_access_seeded remembers that, so a default they remove is
// never added again. Removing a default stops it reaching anyone new and
// leaves the entries people already have.

// MaxDefaults is the most defaults one target (the instance, a group or a
// person) may have.
const MaxDefaults = 50

// Default is one administrator-chosen favourite.
type Default struct {
	ID string `json:"id"`
	// Scope is instance, group or user; ScopeID names the group or person.
	Scope     string `json:"scope"`
	ScopeID   string `json:"scopeId"`
	ScopeName string `json:"scopeName,omitempty"`
	Kind      string `json:"kind"`
	PageKey   string `json:"pageKey"`
	Href      string `json:"href,omitempty"`
	Label     string `json:"label,omitempty"`
	// Position orders one target's defaults, from 0.
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
}

// Defaults is every default that still applies to someone.
type Defaults struct {
	Defaults []Default `json:"defaults"`
}

// DefaultInput adds a default for one target.
type DefaultInput struct {
	Scope   string `json:"scope"`
	ScopeID string `json:"scopeId"`
	Kind    string `json:"kind"`
	PageKey string `json:"pageKey"`
	Href    string `json:"href,omitempty"`
	Label   string `json:"label,omitempty"`
}

// Errors for defaults; the API answers 400, 404 or 409.
var (
	ErrScope           = errors.New("scope must be instance, group or user")
	ErrDefaultMissing  = errors.New("Default favourite not found")
	ErrDefaultExists   = errors.New("That is already a default for them")
	ErrTooManyDefaults = errors.New("Add at most 50 default favourites for one target")
)

const defaultColumns = `SELECT d.id::text,d.scope,d.scope_id,COALESCE(g.name,u.username,''),d.kind,d.page_key,d.href,d.label,d.position,d.created_at
 FROM quick_access_defaults d LEFT JOIN iam_groups g ON d.scope='group' AND g.id::text=d.scope_id LEFT JOIN users u ON d.scope='user' AND u.id::text=d.scope_id `

func scanDefaults(rows pgx.Rows) ([]Default, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Default, error) {
		var d Default
		return d, row.Scan(&d.ID, &d.Scope, &d.ScopeID, &d.ScopeName, &d.Kind, &d.PageKey, &d.Href, &d.Label, &d.Position, &d.CreatedAt)
	})
}

// ListDefaults reads the defaults for the instance and for groups and
// people that still exist, target by target in their order.
func ListDefaults(ctx context.Context, q Querier) ([]Default, error) {
	rows, err := q.Query(ctx, defaultColumns+`WHERE d.scope='instance' OR g.id IS NOT NULL OR u.id IS NOT NULL
 ORDER BY CASE d.scope WHEN 'instance' THEN 0 WHEN 'group' THEN 1 ELSE 2 END,d.scope_id,d.position,d.created_at`)
	if err != nil {
		return nil, err
	}
	return scanDefaults(rows)
}

// AddDefault adds a default at the end of its target's list. The caller
// has checked that the group or person exists.
func AddDefault(ctx context.Context, tx pgx.Tx, in DefaultInput, by string) (Default, error) {
	switch in.Scope {
	case "instance":
		in.ScopeID = ""
	case "group", "user":
		if in.ScopeID == "" {
			return Default{}, ErrScope
		}
	default:
		return Default{}, ErrScope
	}
	c, err := Input{Kind: in.Kind, PageKey: in.PageKey, Href: in.Href, Label: in.Label}.Check()
	if err != nil {
		return Default{}, err
	}
	var count, next int
	if err = tx.QueryRow(ctx, `SELECT count(*),COALESCE(max(position),-1)+1 FROM quick_access_defaults WHERE scope=$1 AND scope_id=$2`, in.Scope, in.ScopeID).Scan(&count, &next); err != nil {
		return Default{}, err
	}
	if count >= MaxDefaults {
		return Default{}, ErrTooManyDefaults
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO quick_access_defaults(scope,scope_id,kind,page_key,href,label,position,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text`,
		in.Scope, in.ScopeID, c.Kind, c.PageKey, c.Href, c.Label, next, by).Scan(&id)
	if uniqueViolation(err) {
		return Default{}, ErrDefaultExists
	}
	if err != nil {
		return Default{}, err
	}
	rows, err := tx.Query(ctx, defaultColumns+`WHERE d.id::text=$1`, id)
	if err != nil {
		return Default{}, err
	}
	list, err := scanDefaults(rows)
	if err != nil || len(list) == 0 {
		return Default{}, errors.Join(err, ErrDefaultMissing)
	}
	return list[0], nil
}

// RemoveDefault takes a default away, returning what it was. Entries
// people already received stay theirs.
func RemoveDefault(ctx context.Context, tx pgx.Tx, id string) (Default, error) {
	rows, err := tx.Query(ctx, defaultColumns+`WHERE d.id::text=$1`, id)
	if err != nil {
		return Default{}, err
	}
	list, err := scanDefaults(rows)
	if err != nil {
		return Default{}, err
	}
	if len(list) == 0 {
		return Default{}, ErrDefaultMissing
	}
	d := list[0]
	if _, err = tx.Exec(ctx, `DELETE FROM quick_access_defaults WHERE id::text=$1`, id); err != nil {
		return Default{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE quick_access_defaults q SET position=o.n FROM (SELECT id,row_number() OVER (ORDER BY position,created_at,id)-1 AS n
 FROM quick_access_defaults WHERE scope=$1 AND scope_id=$2) o WHERE q.id=o.id AND q.position<>o.n`, d.Scope, d.ScopeID)
	return d, err
}

// applies selects the defaults that apply to person $1: the instance's,
// their groups' and their own.
const applies = `(d.scope='instance' OR (d.scope='user' AND d.scope_id=$1)
 OR (d.scope='group' AND d.scope_id IN (SELECT group_id::text FROM iam_group_members WHERE user_id::text=$1)))
 AND NOT EXISTS(SELECT 1 FROM quick_access_seeded s WHERE s.user_id::text=$1 AND s.default_id=d.id)`

// Beginner starts transactions and reads; a pool is one.
type Beginner interface {
	Begin(context.Context) (pgx.Tx, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Seed gives the person the defaults that apply to them and that they
// have not received yet, each at the end of its workspace. A default whose
// page or view they already have is only marked received. When they are at
// their limit the rest wait, unmarked, until they make room. It costs one
// small read when there is nothing new.
func Seed(ctx context.Context, db Beginner, userID string, limit int) error {
	var pending bool
	if err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM quick_access_defaults d WHERE `+applies+`)`, userID).Scan(&pending); err != nil || !pending {
		return err
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT 1 FROM users WHERE id::text=$1 FOR UPDATE`, userID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT d.id::text,d.kind,d.page_key,d.href,d.label FROM quick_access_defaults d WHERE `+applies+`
 ORDER BY CASE d.scope WHEN 'instance' THEN 0 WHEN 'group' THEN 1 ELSE 2 END,d.position,d.created_at`, userID)
	if err != nil {
		return err
	}
	type pend struct{ id, kind, key, href, label string }
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (pend, error) {
		var p pend
		return p, row.Scan(&p.id, &p.kind, &p.key, &p.href, &p.label)
	})
	if err != nil {
		return err
	}
	var count int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM quick_access WHERE user_id::text=$1`, userID).Scan(&count); err != nil {
		return err
	}
	for _, p := range list {
		var have bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM quick_access WHERE user_id::text=$1 AND kind=$2 AND
 ((kind='page' AND page_key=$3) OR (kind='view' AND href=$4)))`, userID, p.kind, p.key, p.href).Scan(&have); err != nil {
			return err
		}
		if !have {
			if count >= limit {
				continue
			}
			if _, err = tx.Exec(ctx, `INSERT INTO quick_access(user_id,kind,page_key,href,label,position)
 SELECT $1::uuid,$2,$3,$4,$5,COALESCE(max(position)+1,0) FROM quick_access WHERE user_id=$1::uuid AND split_part(page_key,'/',1)=split_part($3,'/',1)`,
				userID, p.kind, p.key, p.href, p.label); err != nil {
				return err
			}
			count++
		}
		if _, err = tx.Exec(ctx, `INSERT INTO quick_access_seeded(user_id,default_id) VALUES($1::uuid,$2::uuid) ON CONFLICT DO NOTHING`, userID, p.id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SeedQuietly seeds and logs a failure: a person's Quick Access still
// loads when their defaults cannot be added this time.
func SeedQuietly(ctx context.Context, db Beginner, userID string, limit int) {
	if err := Seed(ctx, db, userID, limit); err != nil {
		slog.WarnContext(ctx, "Quick Access: could not add default favourites", "error", err)
	}
}
