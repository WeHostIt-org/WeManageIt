package proxmox

// Access administration: users, groups, roles, permissions, realms, API
// tokens, two-factor status, token hygiene, and the rotation of
// WeManageIt's own token.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

func (m *Module) registerAccess(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox/{id}/access", m.access)
	mux.HandleFunc("POST /api/proxmox/{id}/access/users", m.saveUser)
	mux.HandleFunc("PUT /api/proxmox/{id}/access/users/{user}", m.saveUser)
	mux.HandleFunc("DELETE /api/proxmox/{id}/access/users/{user}", m.removeUser)
	mux.HandleFunc("POST /api/proxmox/{id}/access/groups", m.addGroup)
	mux.HandleFunc("DELETE /api/proxmox/{id}/access/groups/{group}", m.removeGroup)
	mux.HandleFunc("POST /api/proxmox/{id}/access/acl", m.changeACL)
	mux.HandleFunc("POST /api/proxmox/{id}/access/users/{user}/tokens", m.createToken)
	mux.HandleFunc("DELETE /api/proxmox/{id}/access/users/{user}/tokens/{token}", m.revokeToken)
	mux.HandleFunc("POST /api/proxmox/{id}/rotate-token", m.rotateToken)
}

var (
	userID     = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}@[A-Za-z0-9._-]{1,32}$`)
	groupID    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)
	tokenName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{1,63}$`)
	roleID     = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	pveACLPath = regexp.MustCompile(`^/([A-Za-z0-9_.:/-]{0,200})$`)
	// wideRoles can change anything below their path.
	wideRoles = []string{"Administrator", "PVEAdmin", "PVESysAdmin"}
)

// Access is the cluster's users, groups, roles, permissions, realms,
// tokens and two-factor status, with token hygiene flags.
type Access struct {
	Users  []AccessUser  `json:"users"`
	Groups []AccessGroup `json:"groups"`
	Roles  []AccessRole  `json:"roles"`
	ACL    []ACLEntry    `json:"acl"`
	Realms []AccessRealm `json:"realms"`
	Tokens []AccessToken `json:"tokens"`
	// Own is WeManageIt's own token and when it was last rotated.
	Own        string `json:"own"`
	RotatedAt  string `json:"rotatedAt,omitempty"`
	RotateDays int    `json:"rotateDays"`
}

// AccessUser is a Proxmox user.
type AccessUser struct {
	ID      string   `json:"id"`
	Enabled bool     `json:"enabled"`
	Expire  int64    `json:"expire"`
	Email   string   `json:"email"`
	Comment string   `json:"comment"`
	Groups  []string `json:"groups"`
	Realm   string   `json:"realm"`
	TFA     []string `json:"tfa"`
}

// AccessGroup is a Proxmox group.
type AccessGroup struct {
	ID      string   `json:"id"`
	Comment string   `json:"comment"`
	Users   []string `json:"users"`
}

// AccessRole is a role and its privileges.
type AccessRole struct {
	ID         string   `json:"id"`
	Builtin    bool     `json:"builtin"`
	Privileges []string `json:"privileges"`
}

// ACLEntry grants a role on a path to a user, group or token.
type ACLEntry struct {
	Path      string `json:"path"`
	Type      string `json:"type"`
	UGID      string `json:"ugid"`
	Role      string `json:"role"`
	Propagate bool   `json:"propagate"`
}

// AccessRealm is a sign-in realm.
type AccessRealm struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
	TFA     string `json:"tfa"`
}

// AccessToken is an API token and its hygiene flags. Proxmox does not
// report when a token was last used.
type AccessToken struct {
	ID      string   `json:"id"`
	User    string   `json:"user"`
	Name    string   `json:"name"`
	Expire  int64    `json:"expire"`
	Privsep bool     `json:"privsep"`
	Comment string   `json:"comment"`
	Flags   []string `json:"flags"`
	Own     bool     `json:"own"`
}

func (m *Module) readAccess(ctx context.Context, c *Client) (Access, error) {
	a := Access{Users: []AccessUser{}, Groups: []AccessGroup{}, Roles: []AccessRole{}, ACL: []ACLEntry{}, Realms: []AccessRealm{}, Tokens: []AccessToken{}}
	var users []map[string]any
	if err := c.Get(ctx, "/access/users?full=1", &users); err != nil {
		return a, err
	}
	var acl []map[string]any
	_ = c.Get(ctx, "/access/acl", &acl)
	for _, v := range acl {
		e := ACLEntry{Path: clean(field(v, "path"), 200), Type: clean(field(v, "type"), 10), UGID: clean(field(v, "ugid"), 140), Role: clean(field(v, "roleid"), 64), Propagate: fmt.Sprint(v["propagate"]) == "1"}
		if pveACLPath.MatchString(e.Path) && len(a.ACL) < 5000 {
			a.ACL = append(a.ACL, e)
		}
	}
	tfa := map[string][]string{}
	var tf []map[string]any
	if c.Get(ctx, "/access/tfa", &tf) == nil {
		for _, v := range tf {
			entries, _ := v["entries"].([]any)
			for _, e := range entries {
				if em, ok := e.(map[string]any); ok {
					tfa[field(v, "userid")] = append(tfa[field(v, "userid")], clean(field(em, "type"), 20))
				}
			}
		}
	}
	now := m.now().Unix()
	for _, v := range users {
		u := AccessUser{ID: clean(field(v, "userid"), 100), Enabled: fmt.Sprint(v["enable"]) != "0", Email: clean(field(v, "email"), 200),
			Comment: clean(field(v, "comment"), 200), Groups: []string{}, TFA: tfa[field(v, "userid")]}
		if !userID.MatchString(u.ID) {
			continue
		}
		_, u.Realm, _ = strings.Cut(u.ID, "@")
		if n, ok := v["expire"].(float64); ok {
			u.Expire = int64(n)
		}
		for _, g := range strings.Split(fmt.Sprint(v["groups"]), ",") {
			if groupID.MatchString(g) {
				u.Groups = append(u.Groups, g)
			}
		}
		if u.TFA == nil {
			u.TFA = []string{}
		}
		a.Users = append(a.Users, u)
		toks, _ := v["tokens"].([]any)
		for _, t := range toks {
			tm, ok := t.(map[string]any)
			if !ok {
				continue
			}
			name := field(tm, "tokenid")
			if !tokenName.MatchString(name) {
				continue
			}
			tok := AccessToken{ID: u.ID + "!" + name, User: u.ID, Name: name, Privsep: fmt.Sprint(tm["privsep"]) != "0", Comment: clean(field(tm, "comment"), 200), Flags: []string{}}
			if n, ok := tm["expire"].(float64); ok {
				tok.Expire = int64(n)
			}
			tok.Flags = tokenFlags(tok, u, a.ACL, now)
			a.Tokens = append(a.Tokens, tok)
		}
	}
	var groups []map[string]any
	_ = c.Get(ctx, "/access/groups", &groups)
	for _, v := range groups {
		g := AccessGroup{ID: clean(field(v, "groupid"), 64), Comment: clean(field(v, "comment"), 200), Users: []string{}}
		for _, u := range strings.Split(field(v, "users"), ",") {
			if userID.MatchString(u) {
				g.Users = append(g.Users, u)
			}
		}
		if groupID.MatchString(g.ID) {
			a.Groups = append(a.Groups, g)
		}
	}
	var roles []map[string]any
	_ = c.Get(ctx, "/access/roles", &roles)
	for _, v := range roles {
		r := AccessRole{ID: clean(field(v, "roleid"), 64), Builtin: fmt.Sprint(v["special"]) == "1", Privileges: []string{}}
		for _, p := range strings.Split(field(v, "privs"), ",") {
			if p != "" && len(r.Privileges) < 200 {
				r.Privileges = append(r.Privileges, clean(p, 64))
			}
		}
		if roleID.MatchString(r.ID) {
			a.Roles = append(a.Roles, r)
		}
	}
	var realms []map[string]any
	_ = c.Get(ctx, "/access/domains", &realms)
	for _, v := range realms {
		a.Realms = append(a.Realms, AccessRealm{clean(field(v, "realm"), 32), clean(field(v, "type"), 20), clean(field(v, "comment"), 200), clean(field(v, "tfa"), 60)})
	}
	return a, nil
}

func field(v map[string]any, k string) string {
	switch x := v[k].(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// tokenFlags names a token's hygiene problems.
func tokenFlags(t AccessToken, u AccessUser, acl []ACLEntry, now int64) []string {
	flags := []string{}
	switch {
	case t.Expire == 0:
		flags = append(flags, "no-expiry")
	case t.Expire < now:
		flags = append(flags, "expired")
	}
	if strings.HasPrefix(t.User, "root@") {
		flags = append(flags, "root")
	}
	if !t.Privsep {
		flags = append(flags, "full-user-rights")
	}
	// The token's own permissions, or its user's (and groups') without
	// privilege separation.
	for _, e := range acl {
		mine := e.Type == "token" && e.UGID == t.ID ||
			!t.Privsep && (e.Type == "user" && e.UGID == t.User || e.Type == "group" && slices.Contains(u.Groups, e.UGID))
		if mine && slices.Contains(wideRoles, e.Role) && e.Path == "/" {
			flags = append(flags, "wide-role")
			break
		}
	}
	return flags
}

func (m *Module) access(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	a, err := m.readAccess(r.Context(), c)
	if err != nil {
		platform.Error(w, 502, "Could not read access: "+err.Error())
		return
	}
	var own string
	var rotated *time.Time
	_ = m.DB.QueryRow(r.Context(), `SELECT token_id,token_rotated_at FROM proxmox_integrations WHERE id::text=$1`, r.PathValue("id")).Scan(&own, &rotated)
	a.Own = own
	if rotated != nil {
		a.RotatedAt = rotated.UTC().Format(time.RFC3339)
	}
	a.RotateDays = m.adminSettings(r.Context(), r.PathValue("id")).RotateDays
	for i := range a.Tokens {
		a.Tokens[i].Own = a.Tokens[i].ID == own
	}
	platform.JSON(w, 200, a)
}

// UserInput creates or changes a user. Passwords are set in Proxmox or by
// the realm; WeManageIt never handles them.
type UserInput struct {
	ID      string   `json:"id"`
	Enabled bool     `json:"enabled"`
	Expire  int64    `json:"expire"`
	Email   string   `json:"email"`
	Comment string   `json:"comment"`
	Groups  []string `json:"groups"`
	// Confirm is the user's name, typed, when the change adds it to a group
	// that holds a wide role.
	Confirm string `json:"confirm"`
}

func (m *Module) saveUser(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in UserInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("user")
	create := id == ""
	if create {
		id = in.ID
	}
	if !userID.MatchString(id) || !plainLine(in.Email, 200) || !plainLine(in.Comment, 200) || in.Expire < 0 {
		platform.Error(w, 400, "Give the user as name@realm, and keep the email and comment to one line")
		return
	}
	for _, g := range in.Groups {
		if !groupID.MatchString(g) {
			platform.Error(w, 400, g+" is not a group")
			return
		}
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	facts, err := m.readAccessFacts(ctx, c, cluster)
	if err != nil {
		platform.Error(w, 502, "Could not check the change: "+clean(err.Error(), 300))
		return
	}
	slices.Sort(in.Groups)
	in.Groups = slices.Compact(in.Groups)
	if id == facts.ownUser && (!in.Enabled || in.Expire != 0 || !slices.Equal(in.Groups, facts.ownGroups)) {
		platform.Error(w, 409, "This is the user WeManageIt signs in as: disabling it, giving it an expiry or changing its groups would cut WeManageIt off")
		return
	}
	// Joining a group that holds a wide role is a wide grant.
	wide := false
	var before []string
	if !create {
		var u map[string]any
		if err := c.Get(ctx, "/access/users/"+url.PathEscape(id), &u); err == nil {
			before = splitGroups(u["groups"])
		}
	}
	for _, g := range in.Groups {
		if !slices.Contains(before, g) && facts.wideGroup(g) {
			wide = true
		}
	}
	want := ""
	if wide {
		want = id
	}
	// Disabling a user is a change to sign-in, so it needs a recent sign-in.
	if !m.guarded(w, r, "proxmox.access.user", "Save user "+id, want, in.Confirm, !in.Enabled || wide) {
		return
	}
	f := url.Values{"enable": {map[bool]string{true: "1", false: "0"}[in.Enabled]}, "expire": {strconv.FormatInt(in.Expire, 10)}, "groups": {strings.Join(in.Groups, ",")}}
	if in.Email != "" {
		f.Set("email", in.Email)
	}
	if in.Comment != "" {
		f.Set("comment", in.Comment)
	}
	if create {
		f.Set("userid", id)
		err = c.Post(r.Context(), "/access/users", f, nil)
	} else {
		err = c.Put(r.Context(), "/access/users/"+url.PathEscape(id), f, nil)
	}
	m.answer(w, r, "proxmox.access.user_save", r.PathValue("id")+"/"+id, err, map[string]any{"create": create, "enabled": in.Enabled, "groups": in.Groups, "wide": wide}, nil)
}

func (m *Module) removeUser(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("user")
	if !userID.MatchString(id) {
		platform.Error(w, 404, "User not found")
		return
	}
	if m.ownUser(r.Context(), r.PathValue("id")) == id {
		platform.Error(w, 409, "This is the user WeManageIt signs in as; removing it would cut WeManageIt off")
		return
	}
	if !m.guarded(w, r, "proxmox.access.user", "Remove user "+id, id, in.Confirm, true) {
		return
	}
	err := c.Delete(r.Context(), "/access/users/"+url.PathEscape(id), nil)
	m.answer(w, r, "proxmox.access.user_remove", r.PathValue("id")+"/"+id, err, nil, nil)
}

func (m *Module) ownUser(ctx context.Context, cluster string) string {
	var tok string
	_ = m.DB.QueryRow(ctx, `SELECT token_id FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&tok)
	u, _, _ := strings.Cut(tok, "!")
	return u
}

func (m *Module) addGroup(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		ID      string `json:"id"`
		Comment string `json:"comment"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if !groupID.MatchString(in.ID) || !plainLine(in.Comment, 200) {
		platform.Error(w, 400, "Name the group with letters, digits, -, _ and .")
		return
	}
	if !m.guarded(w, r, "proxmox.access.group", "Add group "+in.ID, "", "", false) {
		return
	}
	f := url.Values{"groupid": {in.ID}}
	if in.Comment != "" {
		f.Set("comment", in.Comment)
	}
	err := c.Post(r.Context(), "/access/groups", f, nil)
	m.answer(w, r, "proxmox.access.group_add", r.PathValue("id")+"/"+in.ID, err, nil, nil)
}

func (m *Module) removeGroup(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("group")
	if !groupID.MatchString(id) {
		platform.Error(w, 404, "Group not found")
		return
	}
	facts, err := m.readAccessFacts(r.Context(), c, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, "Could not check the change: "+clean(err.Error(), 300))
		return
	}
	if slices.Contains(facts.ownGroups, id) {
		platform.Error(w, 409, "WeManageIt's own user is in this group; removing it could cut WeManageIt off")
		return
	}
	if !m.guarded(w, r, "proxmox.access.group", "Remove group "+id, id, in.Confirm, true) {
		return
	}
	err = c.Delete(r.Context(), "/access/groups/"+url.PathEscape(id), nil)
	m.answer(w, r, "proxmox.access.group_remove", r.PathValue("id")+"/"+id, err, nil, nil)
}

// ACLChange grants or removes a role on a path.
type ACLChange struct {
	Path      string `json:"path"`
	Type      string `json:"type"`
	UGID      string `json:"ugid"`
	Role      string `json:"role"`
	Propagate bool   `json:"propagate"`
	Remove    bool   `json:"remove"`
	Confirm   string `json:"confirm"`
}

func (m *Module) changeACL(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in ACLChange
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Path = canonicalACLPath(in.Path)
	if in.Path == "" || !roleID.MatchString(in.Role) {
		platform.Error(w, 400, "Choose a path such as /vms/100 and a role")
		return
	}
	key := map[string]string{"user": "users", "group": "groups", "token": "tokens"}[in.Type]
	valid := in.Type == "user" && userID.MatchString(in.UGID) || in.Type == "group" && groupID.MatchString(in.UGID) ||
		in.Type == "token" && tokenPattern.MatchString(in.UGID)
	if key == "" || !valid {
		platform.Error(w, 400, "Choose a user, group or token")
		return
	}
	facts, err := m.readAccessFacts(r.Context(), c, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 502, "Could not check the change: "+clean(err.Error(), 300))
		return
	}
	// Wide grants and every removal need the typed name and a recent
	// sign-in: both can lock people out or open everything.
	wide := !in.Remove && facts.wideGrant(in.Role, in.Path)
	want := ""
	if wide || in.Remove {
		want = in.UGID
	}
	if in.Remove && facts.ownACL(in.Type, in.UGID) {
		platform.Error(w, 409, "WeManageIt's own access rests on these permissions; removing them would cut it off")
		return
	}
	if !m.guarded(w, r, "proxmox.access.acl", "Change permissions of "+in.UGID, want, in.Confirm, want != "") {
		return
	}
	f := url.Values{"path": {in.Path}, "roles": {in.Role}, key: {in.UGID}, "propagate": {map[bool]string{true: "1", false: "0"}[in.Propagate]}}
	if in.Remove {
		f.Set("delete", "1")
	}
	err = c.Put(r.Context(), "/access/acl", f, nil)
	m.answer(w, r, "proxmox.access.acl", r.PathValue("id")+in.Path, err, map[string]any{"type": in.Type, "ugid": in.UGID, "role": in.Role, "remove": in.Remove, "wide": wide}, nil)
}

func (m *Module) ownToken(ctx context.Context, cluster string) string {
	var tok string
	_ = m.DB.QueryRow(ctx, `SELECT token_id FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&tok)
	return tok
}

// TokenInput creates an API token. Its secret is shown once, in the
// answer, and is never kept or logged.
type TokenInput struct {
	Name       string `json:"name"`
	Comment    string `json:"comment"`
	ExpireDays int    `json:"expireDays"`
	Privsep    bool   `json:"privsep"`
}

func (m *Module) createToken(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in TokenInput
	if !platform.Decode(w, r, &in) {
		return
	}
	user := r.PathValue("user")
	if !userID.MatchString(user) || !tokenName.MatchString(in.Name) || !plainLine(in.Comment, 200) || in.ExpireDays < 0 || in.ExpireDays > 3650 {
		platform.Error(w, 400, "Name the token with letters, digits, -, _ and ., and expire it in 0 to 3650 days")
		return
	}
	if !m.guarded(w, r, "proxmox.access.token", "Create token "+user+"!"+in.Name, "", "", true) {
		return
	}
	f := url.Values{"privsep": {map[bool]string{true: "1", false: "0"}[in.Privsep]}}
	if in.ExpireDays > 0 {
		f.Set("expire", strconv.FormatInt(m.now().AddDate(0, 0, in.ExpireDays).Unix(), 10))
	}
	if in.Comment != "" {
		f.Set("comment", in.Comment)
	}
	var out struct {
		FullID string `json:"full-tokenid"`
		Value  string `json:"value"`
	}
	err := c.Post(r.Context(), "/access/users/"+url.PathEscape(user)+"/token/"+url.PathEscape(in.Name), f, &out)
	// The secret goes to the administrator once; the audit names the token only.
	m.answer(w, r, "proxmox.access.token_create", r.PathValue("id")+"/"+user+"!"+in.Name, err, map[string]any{"privsep": in.Privsep, "expireDays": in.ExpireDays},
		map[string]string{"id": clean(out.FullID, 140), "secret": out.Value})
}

func (m *Module) revokeToken(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	user, name := r.PathValue("user"), r.PathValue("token")
	if !userID.MatchString(user) || !tokenName.MatchString(name) {
		platform.Error(w, 404, "Token not found")
		return
	}
	full := user + "!" + name
	if full == m.ownToken(r.Context(), r.PathValue("id")) {
		platform.Error(w, 409, "This is WeManageIt's own token; use Rotate Token instead")
		return
	}
	if !m.guarded(w, r, "proxmox.access.token", "Revoke token "+full, full, in.Confirm, true) {
		return
	}
	err := c.Delete(r.Context(), "/access/users/"+url.PathEscape(user)+"/token/"+url.PathEscape(name), nil)
	m.answer(w, r, "proxmox.access.token_revoke", r.PathValue("id")+"/"+full, err, nil, nil)
}

// RotateResult says how a rotation of WeManageIt's own token went.
type RotateResult struct {
	Token   string   `json:"token"`
	Steps   []string `json:"steps"`
	Warning string   `json:"warning,omitempty"`
}

// rotateToken replaces WeManageIt's own token: it creates a new one for
// the same user, copies the old token's permissions, tests it, swaps the
// sealed secret and removes the old token. Nothing is swapped unless the
// test passes; a failure removes the new token again.
func (m *Module) rotateToken(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.adminClient(w, r)
	if !ok {
		return
	}
	var in struct {
		Confirm    string `json:"confirm"`
		ExpireDays int    `json:"expireDays"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	old := m.ownToken(ctx, cluster)
	user, oldName, found := strings.Cut(old, "!")
	if !found || !userID.MatchString(user) || !tokenName.MatchString(oldName) || in.ExpireDays < 0 || in.ExpireDays > 3650 {
		platform.Error(w, 409, "WeManageIt's token is not one it can rotate")
		return
	}
	if !m.guarded(w, r, "proxmox.access.rotate", "Rotate WeManageIt's token on "+cluster, old, in.Confirm, true) {
		return
	}
	res, err := m.rotate(ctx, c, cluster, user, oldName, in.ExpireDays)
	m.networkAudit(r, "proxmox.access.token_rotate", cluster, err, map[string]any{"old": old, "new": res.Token, "warning": res.Warning})
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, res)
}

func (m *Module) rotate(ctx context.Context, c *Client, cluster, user, oldName string, expireDays int) (res RotateResult, err error) {
	res = RotateResult{Steps: []string{}}
	old := user + "!" + oldName
	// One rotation at a time per cluster.
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return res, errors.New("Could not start the rotation")
	}
	defer conn.Release()
	const lockKey = `hashtext(current_schema() || ':wmi.proxmox.rotate:' || $1)`
	var locked bool
	if conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(`+lockKey+`)`, cluster).Scan(&locked) != nil || !locked {
		return res, errors.New("Another rotation of this token is running")
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(`+lockKey+`)`, cluster)
	}()
	m.cleanOrphanTokens(ctx, c, cluster, user, oldName, &res)
	var info struct {
		Privsep number `json:"privsep"`
		Expire  number `json:"expire"`
	}
	if err := c.Get(ctx, "/access/users/"+url.PathEscape(user)+"/token/"+url.PathEscape(oldName), &info); err != nil {
		return res, errors.New("Could not read the current token: " + err.Error())
	}
	name := "wmi-" + m.now().UTC().Format("20060102-150405")
	f := url.Values{"privsep": {strconv.Itoa(int(info.Privsep))}, "comment": {"WeManageIt, rotated from " + oldName}}
	// The new token keeps the old one's expiry unless a new one is given.
	if expireDays > 0 {
		f.Set("expire", strconv.FormatInt(m.now().AddDate(0, 0, expireDays).Unix(), 10))
	} else if info.Expire > 0 {
		f.Set("expire", strconv.FormatInt(int64(info.Expire), 10))
	}
	var created struct {
		Value string `json:"value"`
	}
	tokPath := "/access/users/" + url.PathEscape(user) + "/token/"
	if err := c.Post(ctx, tokPath+url.PathEscape(name), f, &created); err != nil || created.Value == "" {
		return res, errors.New("Proxmox refused the new token: " + errString(err))
	}
	newID := user + "!" + name
	res.Steps = append(res.Steps, "Created "+newID)
	undo := func(why string) (RotateResult, error) {
		_ = c.Delete(context.WithoutCancel(ctx), tokPath+url.PathEscape(name), nil)
		return res, errors.New(why + "; the new token was removed and the old one still works")
	}
	if info.Privsep != 0 {
		var acl []map[string]any
		if err := c.Get(ctx, "/access/acl", &acl); err != nil {
			return undo("Could not read the permissions")
		}
		copied := 0
		for _, e := range acl {
			if field(e, "type") != "token" || field(e, "ugid") != old {
				continue
			}
			p, role := canonicalACLPath(field(e, "path")), field(e, "roleid")
			if p == "" || !roleID.MatchString(role) {
				return undo("A permission of the old token could not be read, so it could not be copied")
			}
			if err := c.Put(ctx, "/access/acl", url.Values{"path": {p}, "roles": {role}, "tokens": {newID}, "propagate": {firstNonEmpty(field(e, "propagate"), "1")}}, nil); err != nil {
				return undo("Could not copy the permission on " + p)
			}
			copied++
		}
		res.Steps = append(res.Steps, fmt.Sprintf("Copied %d permissions", copied))
	}
	test := &Client{base: c.base, token: "PVEAPIToken=" + newID + "=" + created.Value, http: c.http}
	var nodes []map[string]any
	if err := test.Get(ctx, "/cluster/resources?type=node", &nodes); err != nil || len(nodes) == 0 {
		return undo("The new token could not read the cluster")
	}
	res.Steps = append(res.Steps, "Tested the new token")
	// Swapped only if the token is still the one this rotation started from.
	tag, err := m.DB.Exec(ctx, `UPDATE proxmox_integrations SET token_id=$2,token_secret=$3,token_rotated_at=now(),version=version+1 WHERE id::text=$1 AND token_id=$4`,
		cluster, newID, m.Vault.Seal(created.Value), old)
	if err != nil || tag.RowsAffected() == 0 {
		return undo("Could not keep the new token: it changed while this rotation ran")
	}
	res.Token = newID
	res.Steps = append(res.Steps, "Switched WeManageIt to the new token")
	if err := test.Delete(ctx, tokPath+url.PathEscape(oldName), nil); err != nil {
		res.Warning = "Remove the old token " + old + " in Proxmox: " + clean(err.Error(), 200)
	} else {
		res.Steps = append(res.Steps, "Removed "+old)
	}
	m.alert(ctx, "proxmox-rotate:"+cluster, cluster, "", "warning", "", "", false)
	return res, nil
}

// cleanOrphanTokens removes tokens an earlier rotation made and never
// switched to (it stopped half way): named wmi-<time>, commented as
// rotated by WeManageIt, and used by no WeManageIt cluster.
func (m *Module) cleanOrphanTokens(ctx context.Context, c *Client, cluster, user, current string, res *RotateResult) {
	var toks []map[string]any
	if c.Get(ctx, "/access/users/"+url.PathEscape(user)+"/token", &toks) != nil {
		return
	}
	for _, t := range toks {
		name := field(t, "tokenid")
		if name == current || !rotatedName.MatchString(name) || !strings.HasPrefix(field(t, "comment"), "WeManageIt, rotated from ") {
			continue
		}
		var used bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_integrations WHERE token_id=$1)`, user+"!"+name).Scan(&used)
		if used {
			continue
		}
		if c.Delete(ctx, "/access/users/"+url.PathEscape(user)+"/token/"+url.PathEscape(name), nil) == nil {
			res.Steps = append(res.Steps, "Removed "+user+"!"+name+", left by a rotation that did not finish")
		}
	}
}

var rotatedName = regexp.MustCompile(`^wmi-\d{8}-\d{6}$`)

// rotationReminder raises an alert when WeManageIt's token is older than
// the cluster's rotation period.
func (m *Module) rotationReminder(ctx context.Context, cluster, name string, s AdminSettings) {
	if s.RotateDays <= 0 {
		return
	}
	var rotated, created time.Time
	var at *time.Time
	if m.DB.QueryRow(ctx, `SELECT token_rotated_at,created_at FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&at, &created) != nil {
		return
	}
	rotated = created
	if at != nil {
		rotated = *at
	}
	due := m.now().Sub(rotated) > time.Duration(s.RotateDays)*24*time.Hour
	m.alert(ctx, "proxmox-rotate:"+cluster, cluster, name, "warning", "Rotate the Proxmox token of "+name,
		fmt.Sprintf("WeManageIt's token on %s was last rotated %s; the cluster asks for a rotation every %d days. Use Rotate Token under Access.", name, rotated.UTC().Format("2006-01-02"), s.RotateDays), due)
}
