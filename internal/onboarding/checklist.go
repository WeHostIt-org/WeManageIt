package onboarding

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/sections"
)

// The states of a checklist item.
const (
	Open    = "open"
	Done    = "done"
	Skipped = "skipped"
)

// Item is one thing to set up. Its words are the web app's
// (web/src/modules/onboarding/items.ts).
type Item struct {
	Key   string `json:"key"`
	State string `json:"state"`
	// Detected says the instance itself shows it is done, whoever did it.
	Detected bool `json:"detected"`
}

// Checklist is the person's list. Finished counts done and skipped items.
type Checklist struct {
	Items     []Item `json:"items"`
	Finished  int    `json:"finished"`
	Total     int    `json:"total"`
	Dismissed bool   `json:"dismissed"`
}

var roles = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

// check is how an item is offered and found done. Nothing is stored when an
// item gets done: it is read from what the instance has, so the list is
// right whoever did it and however. $1 is the person.
type check struct {
	key string
	// section is that of the page the item leads to ("" for Settings).
	// Someone who does not have it is neither offered the item nor told
	// what the instance has.
	section string
	// min is the lowest role offered the item; max, when set, the highest.
	min, max string
	// table must exist: an edition without the module does not have it.
	table string
	sql   string
}

var checks = []check{
	{key: "server", section: "infrastructure/environments", min: "admin", table: "environments", sql: `EXISTS(SELECT 1 FROM environments WHERE tenant_id=1)`},
	{key: "monitor", section: "status/monitors", min: "operator", table: "uptime_monitors", sql: `EXISTS(SELECT 1 FROM uptime_monitors WHERE tenant_id=1)`},
	{key: "channel", section: "notifications/channels", min: "admin", table: "alerters", sql: `EXISTS(SELECT 1 FROM alerters WHERE tenant_id=1)`},
	{key: "notifications", section: "notifications/my-notifications", min: "viewer", max: "operator", table: "user_notification_settings", sql: `EXISTS(SELECT 1 FROM user_notification_settings WHERE user_id::text=$1)`},
	{key: "two-factor", section: "security-access/security", min: "viewer", table: "auth_totp", sql: `(EXISTS(SELECT 1 FROM auth_totp WHERE user_id::text=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id::text=$1))`},
	{key: "backup", section: "backup-recovery/backups", min: "admin", table: "backup_policies", sql: `EXISTS(SELECT 1 FROM backup_policies WHERE tenant_id=1 AND enabled)`},
	// People who only belong to other tenants are not teammates.
	{key: "invite", section: "security-access/identity-access", min: "admin", table: "auth_invitations", sql: `((SELECT count(*) FROM users u WHERE u.kind='person' AND NOT EXISTS(SELECT 1 FROM tenant_members t WHERE t.user_id=u.id AND t.tenant_id<>1 AND t.removed_at IS NULL))>1
 OR EXISTS(SELECT 1 FROM auth_invitations WHERE tenant_id=1 AND revoked_at IS NULL))`},
	{key: "git", section: "integrations/git-repositories", min: "admin", table: "git_repositories", sql: `(EXISTS(SELECT 1 FROM git_repositories WHERE tenant_id=1) OR EXISTS(SELECT 1 FROM git_accounts WHERE tenant_id=1))`},
	// What is set for everyone counts for the administrators who set it.
	{key: "sections", min: "viewer", table: "section_policies", sql: `(EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND section_prefs->'hidden' <> '[]'::jsonb)
 OR (EXISTS(SELECT 1 FROM users WHERE id::text=$1 AND role='admin') AND EXISTS(SELECT 1 FROM section_policies WHERE scope='instance' AND mode<>'choice' AND NOT (section IN ('advertising','business') AND updated_by='WeManageIt'))))`},
}

// ItemKeys names every checklist item.
func ItemKeys() []string {
	out := make([]string, len(checks))
	for i, c := range checks {
		out[i] = c.key
	}
	return out
}

func (c check) offered(role string, view sections.Effective) bool {
	return view.Visible(c.section) && roles[role] >= roles[c.min] && (c.max == "" || roles[role] <= roles[c.max])
}

// checklist reads the person's items: those their role can do, in modules
// this edition has, whose section they see, that an administrator did not
// hide. Nothing is asked of the database for the others.
func checklist(ctx context.Context, q Querier, p Person, marks map[string]string, hidden []string) ([]Item, error) {
	tables := []string{}
	for _, c := range checks {
		tables = append(tables, c.table)
	}
	rows, err := q.Query(ctx, `SELECT t FROM unnest($1::text[]) t WHERE to_regclass(quote_ident(t)) IS NOT NULL`, tables)
	if err != nil {
		return nil, err
	}
	have, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	view, err := sections.ForUser(ctx, q, p.ID)
	if err != nil {
		return nil, err
	}
	offered, ask := []check{}, []string{}
	for _, c := range checks {
		if c.offered(p.Role, view) && slices.Contains(have, c.table) && !slices.Contains(hidden, c.key) {
			offered, ask = append(offered, c), append(ask, c.sql)
		}
	}
	out := []Item{}
	if len(offered) == 0 {
		return out, nil
	}
	found := make([]bool, 0, len(offered))
	// $1 is always used, so an instance whose items are all instance-wide
	// still has a parameter to bind.
	if err := q.QueryRow(ctx, fmt.Sprintf(`SELECT ARRAY[%s] WHERE $1::text IS NOT NULL`, strings.Join(ask, ",")), p.ID).Scan(&found); err != nil {
		return nil, err
	}
	for i, c := range offered {
		item := Item{Key: c.key, State: Open, Detected: found[i]}
		if m := marks[c.key]; m == Done || m == Skipped {
			item.State = m
		}
		if item.Detected {
			item.State = Done
		}
		out = append(out, item)
	}
	return out, nil
}
