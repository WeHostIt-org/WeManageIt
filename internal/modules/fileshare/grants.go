package fileshare

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
)

// Grant gives one principal a level on one share.
type Grant struct {
	ID             string     `json:"id"`
	ShareID        string     `json:"shareId"`
	Principal      string     `json:"principal"`
	UserID         string     `json:"userId,omitempty"`
	GroupID        string     `json:"groupId,omitempty"`
	ProviderID     string     `json:"providerId,omitempty"`
	DirectoryGroup string     `json:"directoryGroup,omitempty"`
	Level          string     `json:"level"`
	ExpiresAt      *time.Time `json:"expiresAt"`
	AllowCIDRs     []string   `json:"allowCidrs"`
	Protocols      []string   `json:"protocols"`
	Note           string     `json:"note"`
	CreatedBy      string     `json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
	// Name, Detail and Kind describe the principal: a user's display name
	// and username and account kind (person, share), a group's name and
	// member count, a directory group's name and provider.
	Name    string `json:"name"`
	Detail  string `json:"detail"`
	Kind    string `json:"kind"`
	Members int    `json:"members"`
}

// GrantInput creates or changes a grant. The principal cannot change.
type GrantInput struct {
	Principal      string     `json:"principal"`
	UserID         string     `json:"userId"`
	GroupID        string     `json:"groupId"`
	ProviderID     string     `json:"providerId"`
	DirectoryGroup string     `json:"directoryGroup"`
	Level          string     `json:"level"`
	ExpiresAt      *time.Time `json:"expiresAt"`
	AllowCIDRs     []string   `json:"allowCidrs"`
	Protocols      []string   `json:"protocols"`
	Note           string     `json:"note"`
}

const grantColumns = `g.id,g.share_id,g.principal,coalesce(g.user_id::text,''),coalesce(g.group_id::text,''),coalesce(g.provider_id::text,''),g.directory_group,
 g.level,g.expires_at,g.allow_cidrs::text[],g.protocols,g.note,coalesce(cu.username,''),g.created_at,
 CASE g.principal WHEN 'user' THEN coalesce(nullif(u.display_name,''),u.username) WHEN 'group' THEN coalesce(gr.name,'') ELSE g.directory_group END,
 CASE g.principal WHEN 'user' THEN coalesce(u.username,'') WHEN 'group' THEN 'WeManageIt group' ELSE 'Directory group · '||coalesce(p.name,'') END,
 CASE g.principal WHEN 'user' THEN coalesce(u.kind,'') ELSE g.principal END,
 CASE g.principal WHEN 'group' THEN CASE WHEN gr.everyone THEN (SELECT count(*) FROM users WHERE kind='person' AND status='active') ELSE (SELECT count(*) FROM iam_group_members WHERE group_id=g.group_id) END
  WHEN 'directory-group' THEN (SELECT count(*) FROM auth_identities ai WHERE ai.provider_id=g.provider_id AND g.directory_group=ANY(ai.groups)) ELSE 1 END
 FROM file_share_grants g LEFT JOIN users u ON u.id=g.user_id LEFT JOIN iam_groups gr ON gr.id=g.group_id LEFT JOIN auth_providers p ON p.id=g.provider_id
 LEFT JOIN users cu ON cu.id=g.created_by`

func scanGrant(row pgx.Row) (Grant, error) {
	var g Grant
	err := row.Scan(&g.ID, &g.ShareID, &g.Principal, &g.UserID, &g.GroupID, &g.ProviderID, &g.DirectoryGroup, &g.Level, &g.ExpiresAt, &g.AllowCIDRs,
		&g.Protocols, &g.Note, &g.CreatedBy, &g.CreatedAt, &g.Name, &g.Detail, &g.Kind, &g.Members)
	if g.AllowCIDRs == nil {
		g.AllowCIDRs = []string{}
	}
	return g, err
}

func (m *Module) listGrants(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+grantColumns+` WHERE g.share_id=$1 ORDER BY g.level='manage' DESC, g.created_at`, s.ID)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []Grant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			fail(w, err)
			return
		}
		out = append(out, g)
	}
	platform.JSON(w, 200, out)
}

// checkGrant validates a grant's level, expiry, addresses and protocols
// for a share, as the caller may give it: a Manage holder grants at most
// Read and Write; levels above Read need the share writable.
func (m *Module) checkGrant(r *http.Request, s Share, in *GrantInput) error {
	if _, ok := levelRank[in.Level]; !ok || in.Level == "" {
		return badRequest("level must be read, upload, write or manage")
	}
	if !m.manager(r) && levelRank[in.Level] > levelRank["write"] {
		return badRequest("A Manage grant can give at most Read and Write")
	}
	if in.Level != "read" && !s.Writable {
		return badRequest("Only Read can be granted on this share now: " + s.WritesUnavailable)
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return badRequest("Expiry must be in the future")
	}
	cidrs, err := cleanCIDRs(in.AllowCIDRs)
	if err != nil {
		return err
	}
	in.AllowCIDRs = cidrs
	protocols := []string{}
	for _, p := range in.Protocols {
		if !slices.Contains(shareProtocols, p) {
			return badRequest("Unknown protocol " + p)
		}
		if !slices.Contains(protocols, p) {
			protocols = append(protocols, p)
		}
	}
	in.Protocols = protocols
	if len(in.Note) > 500 {
		return badRequest("Note is at most 500 characters")
	}
	return nil
}

// cleanCIDRs checks allowed addresses: networks or single addresses, at
// most 64, in their canonical form.
func cleanCIDRs(in []string) ([]string, error) {
	cidrs := []string{}
	for _, c := range in {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		p, err := netip.ParsePrefix(c)
		if err != nil {
			a, aerr := netip.ParseAddr(c)
			if aerr != nil {
				return nil, badRequest(c + " is not an address or network (such as 10.0.0.0/8)")
			}
			p = netip.PrefixFrom(a, a.BitLen())
		}
		cidrs = append(cidrs, p.Masked().String())
	}
	if len(cidrs) > 64 {
		return nil, badRequest("At most 64 allowed addresses")
	}
	return cidrs, nil
}

func (m *Module) createGrant(w http.ResponseWriter, r *http.Request) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return
	}
	if s.State != "active" {
		platform.Error(w, 400, "The share is archived; restore it first")
		return
	}
	var in GrantInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := m.checkGrant(r, s, &in); err != nil {
		fail(w, err)
		return
	}
	ctx := r.Context()
	var userID, groupID, providerID any
	switch in.Principal {
	case "user":
		var kind string
		if !uuidPattern.MatchString(in.UserID) || m.DB.QueryRow(ctx, `SELECT kind FROM users WHERE id=$1`, in.UserID).Scan(&kind) != nil {
			platform.Error(w, 400, "User not found")
			return
		}
		if kind != "person" && kind != "share" {
			platform.Error(w, 400, "Shares are granted to people and Share Users, not "+kind+" accounts")
			return
		}
		userID = in.UserID
	case "group":
		if !uuidPattern.MatchString(in.GroupID) || m.DB.QueryRow(ctx, `SELECT 1 FROM iam_groups WHERE id=$1`, in.GroupID).Scan(new(int)) != nil {
			platform.Error(w, 400, "Group not found")
			return
		}
		groupID = in.GroupID
	case "directory-group":
		in.DirectoryGroup = strings.TrimSpace(in.DirectoryGroup)
		if in.DirectoryGroup == "" || len(in.DirectoryGroup) > 256 {
			platform.Error(w, 400, "Directory group name is required")
			return
		}
		if !uuidPattern.MatchString(in.ProviderID) || m.DB.QueryRow(ctx, `SELECT 1 FROM auth_providers WHERE id=$1`, in.ProviderID).Scan(new(int)) != nil {
			platform.Error(w, 400, "Sign-in provider not found")
			return
		}
		providerID = in.ProviderID
	default:
		platform.Error(w, 400, "principal must be user, group or directory-group")
		return
	}
	if in.Principal != "directory-group" {
		in.DirectoryGroup = ""
	}
	id := platform.ID()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO file_share_grants(id,share_id,principal,user_id,group_id,provider_id,directory_group,level,expires_at,allow_cidrs,protocols,note,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::cidr[],$11,$12,$13)`, id, s.ID, in.Principal, userID, groupID, providerID, in.DirectoryGroup, in.Level, in.ExpiresAt,
		in.AllowCIDRs, in.Protocols, in.Note, nullable(platform.CurrentUser(r).ID))
	if err != nil {
		if unique(err) {
			platform.Error(w, 409, "This principal already has a grant on the share; change it instead")
			return
		}
		fail(w, err)
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "fileshare.grant.create",
		Resource: s.ID + ":" + id, Outcome: "success", Category: "authorization", Address: platform.ClientIP(r),
		Details: map[string]any{"principal": in.Principal, "user": userID, "group": groupID, "provider": providerID, "directoryGroup": in.DirectoryGroup, "level": in.Level,
			"expiresAt": in.ExpiresAt, "allowCidrs": in.AllowCIDRs, "protocols": in.Protocols}}); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	g, err := scanGrant(m.DB.QueryRow(ctx, `SELECT `+grantColumns+` WHERE g.id=$1`, id))
	if err != nil {
		fail(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 201, g)
}

// grantFor loads a grant of the share the caller manages. A Manage holder
// cannot change or revoke a Manage grant.
func (m *Module) grantFor(w http.ResponseWriter, r *http.Request) (Share, Grant, bool) {
	s, ok := m.shareFor(w, r, true)
	if !ok {
		return s, Grant{}, false
	}
	id := r.PathValue("grant")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Grant not found")
		return s, Grant{}, false
	}
	g, err := scanGrant(m.DB.QueryRow(r.Context(), `SELECT `+grantColumns+` WHERE g.id=$1 AND g.share_id=$2`, id, s.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Grant not found")
		return s, g, false
	}
	if err != nil {
		fail(w, err)
		return s, g, false
	}
	if g.Level == "manage" && !m.manager(r) {
		platform.Error(w, 403, "Only File sharing management changes Manage grants")
		return s, g, false
	}
	return s, g, true
}

func (m *Module) updateGrant(w http.ResponseWriter, r *http.Request) {
	s, g, ok := m.grantFor(w, r)
	if !ok {
		return
	}
	var in GrantInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Principal != "" && in.Principal != g.Principal {
		platform.Error(w, 400, "The principal of a grant cannot change; revoke it and grant again")
		return
	}
	if err := m.checkGrant(r, s, &in); err != nil {
		fail(w, err)
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE file_share_grants SET level=$2,expires_at=$3,allow_cidrs=$4::cidr[],protocols=$5,note=$6 WHERE id=$1`,
		g.ID, in.Level, in.ExpiresAt, in.AllowCIDRs, in.Protocols, in.Note); err != nil {
		fail(w, err)
		return
	}
	u := platform.CurrentUser(r)
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "fileshare.grant.update", Resource: s.ID + ":" + g.ID,
		Outcome: "success", Category: "authorization", Address: platform.ClientIP(r),
		Details: map[string]any{"before": map[string]any{"level": g.Level, "expiresAt": g.ExpiresAt, "allowCidrs": g.AllowCIDRs, "protocols": g.Protocols},
			"after": map[string]any{"level": in.Level, "expiresAt": in.ExpiresAt, "allowCidrs": in.AllowCIDRs, "protocols": in.Protocols}}}); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	out, err := scanGrant(m.DB.QueryRow(ctx, `SELECT `+grantColumns+` WHERE g.id=$1`, g.ID))
	if err != nil {
		fail(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 200, out)
}

// revokeGrant removes a grant: a permission record, not user data. Open
// file sessions lose that access within a minute.
func (m *Module) revokeGrant(w http.ResponseWriter, r *http.Request) {
	s, g, ok := m.grantFor(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM file_share_grants WHERE id=$1`, g.ID); err != nil {
		fail(w, err)
		return
	}
	u := platform.CurrentUser(r)
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "fileshare.grant.revoke", Resource: s.ID + ":" + g.ID,
		Outcome: "success", Category: "authorization", Address: platform.ClientIP(r),
		Details: map[string]any{"principal": g.Principal, "name": g.Name, "level": g.Level}}); err != nil {
		fail(w, err)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		fail(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// grantsChanged tells open file sessions to re-check their access now
// rather than at their next minute.
func (m *Module) grantsChanged() {
	m.mu.Lock()
	m.epoch++
	m.mu.Unlock()
}

// Principals are the accounts and groups a grant can name, for the Grant
// Access picker.
type Principal struct {
	Principal string `json:"principal"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	Detail    string `json:"detail"`
	Kind      string `json:"kind"`
}

func (m *Module) principals(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.shareFor(w, r, true); !ok {
		return
	}
	q := "%" + strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))) + "%"
	rows, err := m.DB.Query(r.Context(), `(SELECT 'user',id::text,coalesce(nullif(display_name,''),username),username,kind FROM users
  WHERE kind IN ('person','share') AND status='active' AND (lower(username) LIKE $1 OR lower(display_name) LIKE $1 OR lower(email) LIKE $1) ORDER BY lower(username) LIMIT 30)
 UNION ALL (SELECT 'group',id::text,name,CASE WHEN everyone THEN 'Every regular account' ELSE description END,'group' FROM iam_groups WHERE lower(name) LIKE $1 ORDER BY lower(name) LIMIT 20)
 UNION ALL (SELECT 'directory-group',id::text,name,kind,'provider' FROM auth_providers WHERE enabled ORDER BY lower(name) LIMIT 20)`, q)
	if err != nil {
		fail(w, err)
		return
	}
	defer rows.Close()
	out := []Principal{}
	for rows.Next() {
		var p Principal
		if err := rows.Scan(&p.Principal, &p.ID, &p.Name, &p.Detail, &p.Kind); err != nil {
			fail(w, err)
			return
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

func badRequest(msg string) error { return &hostinfo.Error{Status: 400, Message: msg} }

// revokeLinks revokes a share's links (phase F5 adds links).
func (m *Module) revokeLinks(ctx context.Context, tx pgx.Tx, share, by string) error {
	return m.revokeShareLinks(ctx, tx, share, by)
}
