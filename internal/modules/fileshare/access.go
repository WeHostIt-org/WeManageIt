package fileshare

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/hostinfo"
)

// levelRank orders grant levels for display and for "at most" checks.
// Upload Only is not below Read in what it allows; capabilities (Caps)
// are what access checks use.
var levelRank = map[string]int{"": 0, "upload": 1, "read": 2, "write": 3, "manage": 4}

// principalMatch is SQL saying grant alias g covers the user whose id is
// the parameter user: directly, through a WeManageIt group (Everyone
// covers regular accounts only), or through a directory group their SSO
// or LDAP identity lists.
func principalMatch(g, user string) string {
	return `((` + g + `.principal='user' AND ` + g + `.user_id::text=` + user + `)
 OR (` + g + `.principal='group' AND (` + g + `.group_id IN (SELECT gm.group_id FROM iam_group_members gm WHERE gm.user_id::text=` + user + `)
  OR EXISTS(SELECT 1 FROM iam_groups eg JOIN users eu ON eu.id::text=` + user + ` WHERE eg.id=` + g + `.group_id AND eg.everyone AND eu.kind='person')))
 OR (` + g + `.principal='directory-group' AND EXISTS(SELECT 1 FROM auth_identities ai WHERE ai.user_id::text=` + user + ` AND ai.provider_id=` + g + `.provider_id AND ` + g + `.directory_group=ANY(ai.groups))))`
}

// Caller is who uses shares, from where and how.
type Caller struct {
	UserID   string
	Username string
	// Protocol is web, sftp, scp, webdav, ftps, smb, nfs, link or job.
	Protocol string
	// Addr is the client's address; grants with an address list refuse
	// a caller whose address is unknown.
	Addr netip.Addr
	// Session names the file session (protocol connection) in Activity.
	Session string
}

// Caps are what a caller may do in a share, the union of their grants,
// capped by the share (Read Only, the server's switches).
type Caps struct {
	List     bool `json:"list"`
	Download bool `json:"download"`
	Create   bool `json:"create"`
	Modify   bool `json:"modify"`
	Manage   bool `json:"manage"`
	// OwnOnly lists only what the caller uploaded (Upload Only).
	OwnOnly bool `json:"ownOnly"`
}

func capsOf(level string) Caps {
	switch level {
	case "upload":
		return Caps{List: true, Create: true, OwnOnly: true}
	case "read":
		return Caps{List: true, Download: true}
	case "write":
		return Caps{List: true, Download: true, Create: true, Modify: true}
	case "manage":
		return Caps{List: true, Download: true, Create: true, Modify: true, Manage: true}
	}
	return Caps{}
}

func (c Caps) union(o Caps) Caps {
	return Caps{List: c.List || o.List, Download: c.Download || o.Download, Create: c.Create || o.Create, Modify: c.Modify || o.Modify,
		Manage: c.Manage || o.Manage, OwnOnly: (c.OwnOnly || !c.Download) && (o.OwnOnly || !o.Download)}
}

// Access is one share as one caller may use it.
type Access struct {
	Share Share `json:"share"`
	// Level is the highest level among the caller's grants.
	Level string `json:"level"`
	Caps  Caps   `json:"caps"`
	// Expires is when the last of the grants giving this access ends.
	Expires *time.Time `json:"expires"`
	// Unavailable says why the share cannot be used now (its server's
	// Host Management is off, its mount changed).
	Unavailable string `json:"unavailable,omitempty"`
}

// grantRow is a grant as access checks read it.
type grantRow struct {
	ShareID   string
	Level     string
	Expires   *time.Time
	CIDRs     []netip.Prefix
	Protocols []string
}

func (m *Module) grantsOf(ctx context.Context, userID, shareID string) ([]grantRow, error) {
	rows, err := m.DB.Query(ctx, `SELECT g.share_id::text,g.level,g.expires_at,g.allow_cidrs::text[],g.protocols FROM file_share_grants g
 WHERE (g.expires_at IS NULL OR g.expires_at>now()) AND ($2='' OR g.share_id::text=$2) AND `+principalMatch("g", "$1"), userID, shareID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []grantRow
	for rows.Next() {
		var g grantRow
		var cidrs []string
		if err := rows.Scan(&g.ShareID, &g.Level, &g.Expires, &cidrs, &g.Protocols); err != nil {
			return nil, err
		}
		for _, c := range cidrs {
			if p, err := netip.ParsePrefix(c); err == nil {
				g.CIDRs = append(g.CIDRs, p)
			}
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// applies reports whether a grant admits the caller: their address in its
// list (when it has one) and the protocol among its own (when it names any).
func (g grantRow) applies(c Caller) bool {
	if len(g.CIDRs) > 0 {
		if !c.Addr.IsValid() {
			return false
		}
		addr := c.Addr.Unmap()
		if !slices.ContainsFunc(g.CIDRs, func(p netip.Prefix) bool { return p.Contains(addr) }) {
			return false
		}
	}
	// A link is a web page: a grant for the web makes links too.
	return len(g.Protocols) == 0 || slices.Contains(g.Protocols, c.Protocol) || (c.Protocol == "link" && slices.Contains(g.Protocols, "web"))
}

// errNoAccount refuses an account that is not active, has expired or is
// not a kind that uses shares.
var errNoAccount = &hostinfo.Error{Status: 403, Message: "This account cannot use shares"}

// accountActive checks the caller's account: active, not expired, and a
// person or Share User (never a service account).
func (m *Module) accountActive(ctx context.Context, userID string) error {
	var ok bool
	err := m.DB.QueryRow(ctx, `SELECT status='active' AND (expires_at IS NULL OR expires_at>now()) AND kind IN ('person','share') FROM users WHERE id::text=$1`, userID).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !ok) {
		return errNoAccount
	}
	return err
}

// Accessible lists the shares a caller may use over their protocol from
// their address, each with what they may do, by name. Archived shares,
// shares that do not allow the protocol and grants that do not admit the
// caller are left out; shares that cannot be used now are listed with
// Unavailable.
func (m *Module) Accessible(ctx context.Context, c Caller) ([]Access, error) {
	return m.access(ctx, c, "")
}

// AccessTo is one share (by slug) a caller may use, or 404: a share the
// caller has no access to is not told apart from one that does not exist.
func (m *Module) AccessTo(ctx context.Context, c Caller, slug string) (Access, error) {
	list, err := m.access(ctx, c, slug)
	if err != nil {
		return Access{}, err
	}
	if len(list) != 1 {
		return Access{}, errNoShare
	}
	return list[0], nil
}

func (m *Module) access(ctx context.Context, c Caller, slug string) ([]Access, error) {
	if err := m.accountActive(ctx, c.UserID); err != nil {
		return nil, err
	}
	grants, err := m.grantsOf(ctx, c.UserID, "")
	if err != nil {
		return nil, err
	}
	byShare := map[string][]grantRow{}
	for _, g := range grants {
		if g.applies(c) {
			byShare[g.ShareID] = append(byShare[g.ShareID], g)
		}
	}
	if len(byShare) == 0 {
		return []Access{}, nil
	}
	ids := make([]string, 0, len(byShare))
	for id := range byShare {
		ids = append(ids, id)
	}
	rows, err := m.DB.Query(ctx, `SELECT `+shareColumns+shareFrom+` WHERE s.id::text=ANY($1) AND s.state='active' AND ($2='' OR s.slug=$2) ORDER BY lower(s.name)`, ids, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Access{}
	for rows.Next() {
		s, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		proto := c.Protocol
		if proto == "link" {
			proto = "web"
		}
		if !slices.Contains(s.Protocols, proto) && c.Protocol != "job" {
			continue
		}
		a := Access{Share: s}
		var expires *time.Time
		never := false
		for i, g := range byShare[s.ID] {
			if levelRank[g.Level] > levelRank[a.Level] {
				a.Level = g.Level
			}
			if i == 0 {
				a.Caps = capsOf(g.Level)
			} else {
				a.Caps = a.Caps.union(capsOf(g.Level))
			}
			if g.Expires == nil {
				never = true
			} else if expires == nil || g.Expires.After(*expires) {
				expires = g.Expires
			}
		}
		if !never {
			a.Expires = expires
		}
		a.Caps.OwnOnly = a.Caps.OwnOnly && !a.Caps.Download
		if !s.Writable {
			a.Caps.Create, a.Caps.Modify = false, false
		}
		switch {
		case s.Source != "remote" && !s.HostManagement:
			a.Unavailable = "Host Management is off on the share's server"
		case s.MountChanged:
			a.Unavailable = "A different disk is mounted at the share's folder; an administrator must confirm it"
		}
		if a.Unavailable != "" {
			a.Caps = Caps{}
		}
		if !a.Caps.List && !a.Caps.Create && a.Unavailable == "" {
			continue
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Share.Name < out[j].Share.Name })
	return out, rows.Err()
}
