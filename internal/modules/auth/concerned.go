package auth

import (
	"context"
	"slices"
	"strings"
)

// Concerned lists the active people given a permission on one resource,
// directly or through a group: Notifications' resource audiences reach
// them. Grants on every resource of the kind (*) and grants to Everyone do
// not count, since they concern nobody in particular.
func (m *Module) Concerned(ctx context.Context, kind, id string) ([]string, error) {
	if _, ok := kindOf(kind); !ok {
		return []string{}, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT principal,target FROM iam_permissions WHERE kind=$1 AND target<>'*' AND (expires_at IS NULL OR expires_at>now())`, kind)
	if err != nil {
		return nil, err
	}
	var principals []string
	name := ""
	named := false
	for rows.Next() {
		var p, target string
		if err := rows.Scan(&p, &target); err != nil {
			rows.Close()
			return nil, err
		}
		principals = append(principals, p+"\x00"+target)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	users, groups := []string{}, []string{}
	for _, pt := range principals {
		p, target, _ := strings.Cut(pt, "\x00")
		if strings.HasPrefix(target, "re:") && !named {
			name, named = m.resourceName(ctx, kind, id), true
		}
		if !(Grant{Target: target}).covers(id, name) {
			continue
		}
		switch {
		case strings.HasPrefix(p, "user:"):
			users = append(users, strings.TrimPrefix(p, "user:"))
		case strings.HasPrefix(p, "group:") && p != "group:"+EveryoneID:
			groups = append(groups, strings.TrimPrefix(p, "group:"))
		}
	}
	rows, err = m.DB.Query(ctx, `SELECT id::text FROM users WHERE status='active' AND (id::text=ANY($1) OR id IN (SELECT user_id FROM iam_group_members WHERE group_id::text=ANY($2))) ORDER BY username`, users, groups)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}
