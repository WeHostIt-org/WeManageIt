package auth

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/go-ldap/ldap/v3"
	"github.com/jackc/pgx/v5"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"wemanageit/internal/edition"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

type DirectoryConfig struct {
	BindDN        string `json:"bindDN"`
	BaseDN        string `json:"baseDN"`
	UserAttribute string `json:"userAttribute"`
	IDAttribute   string `json:"idAttribute"`
	Filter        string `json:"filter"`
	Provision     bool   `json:"provision"`
	SyncMinutes   int    `json:"syncMinutes"`
	// Groups is the OIDC claim or directory attribute that lists a user's
	// groups, for role mappings; empty reads no groups.
	Groups string `json:"groups"`
	// NestedGroups (Active Directory) expands groups transitively with the
	// in-chain matching rule, so membership through nested groups counts.
	NestedGroups bool `json:"nestedGroups"`
}
type directoryEntry struct {
	Subject, Name string
	Disabled      bool
	Groups        []string
	// Incomplete is set when the group list could not be read in full.
	Incomplete bool
}

var attributeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)

func validateDirectory(address string, c DirectoryConfig) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("Use an LDAPS hostname and port, without credentials or a path")
	}
	if !attributeName.MatchString(c.UserAttribute) || !attributeName.MatchString(c.IDAttribute) {
		return errors.New("Configure valid username and immutable ID attributes")
	}
	if len(c.BindDN) > 2048 || len(c.BaseDN) > 2048 || c.BindDN == "" || c.BaseDN == "" {
		return errors.New("Configure a search bind DN and base DN")
	}
	if _, err = ldap.ParseDN(c.BindDN); err != nil {
		return errors.New("Invalid bind DN")
	}
	if _, err = ldap.ParseDN(c.BaseDN); err != nil {
		return errors.New("Invalid base DN")
	}
	if len(c.Filter) > 2048 {
		return errors.New("Directory filter is too long")
	}
	if _, err = ldap.CompileFilter(c.Filter); err != nil {
		return errors.New("Invalid directory search filter")
	}
	if c.SyncMinutes != 0 && (c.SyncMinutes < 15 || c.SyncMinutes > 1440) {
		return errors.New("Sync interval must be 0 (off) or 15–1440 minutes")
	}
	return nil
}
func directoryConn(ctx context.Context, p Provider, s providerSecret) (*ldap.Conn, func(), error) {
	roots, err := tlsRoots(s.CA)
	if err != nil {
		return nil, nil, err
	}
	conn, err := ldap.DialURL(p.Issuer, ldap.DialWithDialer(netguard.Guard(&net.Dialer{Timeout: 10 * time.Second})), ldap.DialWithTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}))
	if err != nil {
		return nil, nil, err
	}
	conn.SetTimeout(15 * time.Second)
	closed := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			conn.Close()
		case <-closed:
		}
	}()
	closeConn := func() { close(closed); conn.Close() }
	if s.BindPassword == "" {
		closeConn()
		return nil, nil, errors.New("Search bind password required")
	}
	if err = conn.Bind(p.Directory.BindDN, s.BindPassword); err != nil {
		closeConn()
		return nil, nil, err
	}
	return conn, closeConn, nil
}
func directoryAttributes(p Provider) []string {
	out := []string{p.Directory.IDAttribute, p.Directory.UserAttribute, "userAccountControl"}
	if p.Directory.Groups != "" {
		out = append(out, p.Directory.Groups)
	}
	return out
}
func parseDirectoryEntry(p Provider, e *ldap.Entry) (directoryEntry, error) {
	raw := e.GetRawAttributeValue(p.Directory.IDAttribute)
	name := e.GetAttributeValue(p.Directory.UserAttribute)
	if len(raw) == 0 || len(raw) > 512 || name == "" || len(name) > 256 {
		return directoryEntry{}, errors.New("Directory entry lacks its immutable ID or username")
	}
	disabled := false
	if p.Kind == "ad" {
		flags, err := strconv.Atoi(e.GetAttributeValue("userAccountControl"))
		if err != nil {
			return directoryEntry{}, errors.New("Active Directory entry lacks userAccountControl")
		}
		disabled = flags&2 != 0
	}
	groups := []string{}
	if p.Directory.Groups != "" {
		groups = e.GetAttributeValues(p.Directory.Groups)
	}
	return directoryEntry{Subject: base64.RawURLEncoding.EncodeToString(raw), Name: name, Disabled: disabled, Groups: groups}, nil
}
func directorySearch(ctx context.Context, p Provider, s providerSecret, username, password string) ([]directoryEntry, error) {
	conn, closeConn, err := directoryConn(ctx, p, s)
	if err != nil {
		return nil, err
	}
	defer closeConn()
	filter := p.Directory.Filter
	if username != "" {
		if password == "" || len(password) > 1024 || len(username) > 256 {
			return nil, errors.New("Invalid directory credentials")
		}
		filter = "(&" + filter + "(" + p.Directory.UserAttribute + "=" + ldap.EscapeFilter(username) + "))"
		request := ldap.NewSearchRequest(p.Directory.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 15, false, filter, directoryAttributes(p), nil)
		result, err := conn.Search(request)
		if err != nil || len(result.Entries) != 1 {
			return nil, errors.New("Directory user not found or ambiguous")
		}
		entry, err := parseDirectoryEntry(p, result.Entries[0])
		if err != nil || entry.Disabled {
			return nil, errors.New("Directory account is disabled or unavailable")
		}
		expandGroups(conn, p, result.Entries[0].DN, &entry)
		if err = conn.Bind(result.Entries[0].DN, password); err != nil {
			return nil, errors.New("Invalid directory credentials")
		}
		return []directoryEntry{entry}, nil
	}
	out := []directoryEntry{}
	seen := map[string]bool{}
	paging := ldap.NewControlPaging(500)
	for ctx.Err() == nil {
		request := ldap.NewSearchRequest(p.Directory.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 0, 15, false, filter, directoryAttributes(p), []ldap.Control{paging})
		result, err := conn.Search(request)
		if err != nil {
			return nil, err
		}
		if len(result.Referrals) > 0 {
			return nil, errors.New("Directory referrals require a narrower base DN; scan is incomplete")
		}
		for _, e := range result.Entries {
			entry, err := parseDirectoryEntry(p, e)
			if err != nil {
				return nil, err
			}
			if seen[entry.Subject] {
				return nil, errors.New("Duplicate directory identity")
			}
			seen[entry.Subject] = true
			expandGroups(conn, p, e.DN, &entry)
			out = append(out, entry)
			if len(out) > 5000 {
				return nil, errors.New("Directory scan exceeds 5000 accounts; narrow the filter")
			}
		}
		control := ldap.FindControl(result.Controls, ldap.ControlTypePaging)
		if control == nil {
			return out, nil
		}
		next, ok := control.(*ldap.ControlPaging)
		if !ok {
			return nil, errors.New("Invalid directory page")
		}
		if len(next.Cookie) == 0 {
			return out, nil
		}
		paging.SetCookie(next.Cookie)
	}
	return nil, ctx.Err()
}
func (m *Module) resolveDirectory(ctx context.Context, tx pgx.Tx, p Provider, e directoryEntry, signIn bool) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `SELECT user_id FROM auth_identities WHERE provider_id=$1 AND subject=$2`, p.ID, e.Subject).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	// A Share Users directory provisions Share Users at their own sign-in
	// only, never by sync.
	share := p.Policy.ShareUsers && signIn
	if !p.Directory.Provision && !share {
		return "", errors.New("Directory provisioning is disabled")
	}
	var approval bool
	if err = tx.QueryRow(ctx, `SELECT approval FROM auth_settings FOR SHARE`).Scan(&approval); err != nil {
		return "", err
	}
	id = platform.ID()
	status := "active"
	if approval {
		status = "pending"
	}
	if e.Disabled {
		status = "disabled"
	}
	name := e.Name
	if len(name) > 40 {
		name = name[:40]
	}
	name += "-" + id[:8]
	kind := "person"
	if share {
		kind, status = "share", "active"
		if e.Disabled {
			status = "disabled"
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,kind) VALUES($1,$2,'','viewer',$3,'default',$4)`, id, name, status, kind); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_identities VALUES($1,$2,$3,$4)`, platform.ID(), id, p.ID, e.Subject); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO auth_directory_users(user_id,provider_id,subject,directory_name) VALUES($1,$2,$3,$4)`, id, p.ID, e.Subject, e.Name)
	return id, err
}
func (m *Module) directoryLogin(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if m.limited(m.limitKey(r)) {
		platform.Error(w, 429, "Too many attempts; try later")
		return
	}
	var in credentials
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Username == "" || in.Password == "" {
		platform.Error(w, 401, "Invalid directory credentials")
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil || !p.Enabled || (p.Kind != "ldap" && p.Kind != "ad") {
		platform.Error(w, 404, "Directory provider unavailable")
		return
	}
	// Directory passwords lock like local ones: per name from one network,
	// and per name everywhere after many failures (audit 2026-11 M-6).
	subject, local := directorySubjects(p.ID, in.Username, m.limitKey(r))
	if left := max(m.accountLocked(r.Context(), subject, factorPassword), m.accountLocked(r.Context(), local, factorPassword)); left > 0 {
		platform.Audit(m.DB, r, "auth.directory", p.ID, "refused: account locked")
		lockedError(w, left)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	entries, err := directorySearch(ctx, p, s, in.Username, in.Password)
	if err != nil {
		m.directoryFailed(r, p, in.Username, subject, local)
		platform.Audit(m.DB, r, "auth.directory", p.ID, "failed")
		platform.Error(w, 401, "Directory sign-in failed")
		return
	}
	m.accountSucceeded(r.Context(), subject, factorPassword)
	m.accountSucceeded(r.Context(), local, factorPassword)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Sign-in unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM auth_providers WHERE id=$1 AND enabled FOR UPDATE`, p.ID).Scan(&version); err != nil || version != p.Version {
		platform.Error(w, 409, "Directory configuration changed; try again")
		return
	}
	id, err := m.resolveDirectory(ctx, tx, p, entries[0], true)
	if err != nil {
		platform.Error(w, 403, "Account is not provisioned; contact an administrator")
		return
	}
	d, err := m.applyMappings(ctx, tx, id, p.ID, Subject{Groups: entries[0].Groups, Complete: !entries[0].Incomplete}, p.Directory.Groups != "")
	if err != nil {
		platform.Error(w, 500, "Sign-in unavailable")
		return
	}
	if d.Denied || d.NoAccess {
		if tx.Commit(ctx) == nil {
			platform.Audit(m.DB, r, "auth.directory", p.ID, "refused: "+d.Reason)
		}
		platform.Error(w, 403, "Your directory groups do not grant access to "+edition.Product())
		return
	}
	if _, err = tx.Exec(ctx, `UPDATE auth_identities SET last_login=now() WHERE user_id=$1 AND provider_id=$2`, id, p.ID); err != nil {
		platform.Error(w, 500, "Sign-in unavailable")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Sign-in unavailable")
		return
	}
	m.recordHealth(ctx, p.ID, true, "")
	if msg, err := m.enforced(ctx, id, p.ID); err != nil || msg != "" {
		platform.Audit(m.DB, r, "auth.directory", p.ID, "refused: SSO enforcement")
		platform.Error(w, 403, msg)
		return
	}
	u, err := m.currentUser(ctx, id)
	if err != nil {
		platform.Error(w, 403, "Account is awaiting approval or disabled")
		return
	}
	m.primary(w, r.WithContext(withAMR(context.WithValue(r.Context(), viaProvider{}, p.ID), "pwd")), u, false)
}

func (m *Module) linkDirectory(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in credentials
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Username == "" || in.Password == "" {
		platform.Error(w, 400, "Directory credentials are required")
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil || !p.Enabled || (p.Kind != "ldap" && p.Kind != "ad") {
		platform.Error(w, 404, "Directory unavailable")
		return
	}
	// Linking checks a directory password too, so it is limited and locked
	// like directory sign-in, and a wrong password and an identity already
	// linked elsewhere get the same answer (audit 2026-11 M-6).
	if m.limitedFor("link:"+platform.CurrentUser(r).ID, 10, time.Hour) {
		platform.Error(w, 429, "Too many attempts; try later")
		return
	}
	subject, local := directorySubjects(p.ID, in.Username, m.limitKey(r))
	if left := max(m.accountLocked(r.Context(), subject, factorPassword), m.accountLocked(r.Context(), local, factorPassword)); left > 0 {
		lockedError(w, left)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	entries, err := directorySearch(ctx, p, s, in.Username, in.Password)
	if err != nil {
		m.directoryFailed(r, p, in.Username, subject, local)
		platform.Error(w, 403, errLinkRefused)
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not link directory account")
		return
	}
	defer tx.Rollback(ctx)
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM auth_providers WHERE id=$1 AND enabled FOR SHARE`, p.ID).Scan(&version); err != nil || version != p.Version {
		platform.Error(w, 409, "Directory configuration changed; try again")
		return
	}
	var valid bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sessions s JOIN users u ON u.id=s.user_id WHERE s.token_hash=$1 AND s.user_id=$2 AND s.expires_at>now() AND u.status='active')`, digest(cookieValue(r, "wmi_session")), platform.CurrentUser(r).ID).Scan(&valid); err != nil || !valid {
		platform.Error(w, 401, "Sign in again")
		return
	}
	if _, err = tx.Exec(ctx, `INSERT INTO auth_identities VALUES($1,$2,$3,$4)`, platform.ID(), platform.CurrentUser(r).ID, p.ID, entries[0].Subject); err != nil {
		platform.Error(w, 403, errLinkRefused)
		return
	}
	if err = tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not link directory account")
		return
	}
	platform.Audit(m.DB, r, "auth.identity.link", p.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// errLinkRefused answers a failed directory link, whatever the reason.
const errLinkRefused = "Directory verification failed, or that directory identity is already linked to an account"

// directorySubjects are the lock subjects for a directory name: across
// every network, and from one address bucket.
func directorySubjects(provider, username, bucket string) (string, string) {
	all := "directory:" + provider + ":" + strings.ToLower(strings.TrimSpace(username))
	return all, all + "@" + bucket
}

// directoryFailed counts a failed directory password.
func (m *Module) directoryFailed(r *http.Request, p Provider, username, subject, local string) {
	label := "Directory sign-in for " + truncate(strings.TrimSpace(username), 64) + " (" + p.Name + ")"
	m.accountFailed(r.Context(), local, factorPassword, "", label+" from "+m.limitKey(r))
	m.accountFailedAt(r.Context(), subject, factorPassword, "", label, lockAccountAfter)
}

func (m *Module) syncDirectory(ctx context.Context, p Provider, s providerSecret) (int, error) {
	if !p.Enabled || (p.Kind != "ldap" && p.Kind != "ad") {
		return 0, errors.New("Directory provider is not enabled")
	}
	entries, err := directorySearch(ctx, p, s, "", "")
	if err != nil {
		return 0, err
	}
	return m.applyDirectorySnapshot(ctx, p, entries)
}
func (m *Module) applyDirectorySnapshot(ctx context.Context, p Provider, entries []directoryEntry) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var version int
	if err = tx.QueryRow(ctx, `SELECT version FROM auth_providers WHERE id=$1 AND enabled FOR UPDATE`, p.ID).Scan(&version); err != nil || version != p.Version {
		return 0, errors.New("Directory configuration changed")
	}
	subjects := []string{}
	disabled := []string{}
	for _, entry := range entries {
		subjects = append(subjects, entry.Subject)
		if entry.Disabled {
			disabled = append(disabled, entry.Subject)
		}
		var id string
		if p.Directory.Provision {
			id, err = m.resolveDirectory(ctx, tx, p, entry, false)
			if err != nil {
				return 0, err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE auth_directory_users SET directory_name=$3,last_seen=now() WHERE provider_id=$1 AND subject=$2`, p.ID, entry.Subject, entry.Name); err != nil {
			return 0, err
		}
		// Synchronization re-evaluates role mappings for linked accounts.
		if id == "" {
			_ = tx.QueryRow(ctx, `SELECT user_id FROM auth_identities WHERE provider_id=$1 AND subject=$2`, p.ID, entry.Subject).Scan(&id)
		}
		if id != "" && p.Directory.Groups != "" && !entry.Disabled {
			if _, err = m.applyMappings(ctx, tx, id, p.ID, Subject{Groups: entry.Groups, Complete: !entry.Incomplete}, true); err != nil {
				return 0, err
			}
		}
	}
	// Only owned directory accounts are disabled; manually linked local accounts
	// retain their local login. Never reactivate a disabled account automatically.
	rows, err := tx.Query(ctx, `UPDATE users SET status='disabled',auth_epoch=auth_epoch+1 WHERE id IN (SELECT user_id FROM auth_directory_users WHERE provider_id=$1 AND (NOT(subject=ANY($2::text[])) OR subject=ANY($3::text[]))) RETURNING id`, p.ID, subjects, disabled)
	if err != nil {
		return 0, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	if rowErr != nil {
		return 0, rowErr
	}
	var adminRemains bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active')`).Scan(&adminRemains); err != nil {
		return 0, err
	}
	if !adminRemains {
		return 0, errors.New("Directory snapshot would disable the last administrator; retain a local administrator")
	}
	for _, id := range ids {
		for _, table := range []string{"sessions", "auth_api_keys", "auth_app_grants", "auth_challenges"} {
			if _, err = tx.Exec(ctx, "DELETE FROM "+table+" WHERE user_id=$1", id); err != nil {
				return 0, err
			}
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE auth_providers SET last_sync=now(),sync_error='' WHERE id=$1`, p.ID); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('directory-sync','auth.directory.sync',$1,$2)`, p.ID, fmt.Sprintf("success: %d directory entries; %d accounts disabled", len(entries), len(ids))); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	// A scheduled sync runs outside any request: the people it changed
	// lose their kept permissions here.
	m.accessChanged(ctx)
	return len(entries), nil
}
func (m *Module) syncDirectoryHTTP(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardProvider(w, r, r.PathValue("id")) {
		return
	}
	p, s, err := m.provider(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Provider not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	count, err := m.syncDirectory(ctx, p, s)
	if err != nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE auth_providers SET last_sync=now(),sync_error='Directory scan failed; check TLS, bind credentials, filter and server availability' WHERE id=$1`, p.ID)
		platform.Error(w, 502, "Directory sync failed; no partial account changes were applied")
		return
	}
	platform.JSON(w, 200, map[string]int{"accounts": count})
}
func (m *Module) RunDirectorySync(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		m.maintain(ctx)
		rows, err := m.DB.Query(ctx, `SELECT id FROM auth_providers WHERE enabled AND kind IN ('ldap','ad') AND (directory->>'syncMinutes')::integer>0 AND (last_sync IS NULL OR last_sync<now()-make_interval(mins=>(directory->>'syncMinutes')::integer))`)
		if err != nil {
			continue
		}
		ids := []string{}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if ctx.Err() != nil {
				return
			}
			p, s, err := m.provider(ctx, id)
			if err != nil {
				continue
			}
			run, stop := context.WithTimeout(ctx, 60*time.Second)
			_, err = m.syncDirectory(run, p, s)
			stop()
			if err != nil {
				_, _ = m.DB.Exec(ctx, `UPDATE auth_providers SET last_sync=now(),sync_error='Directory scan failed; no partial changes applied' WHERE id=$1`, id)
			}
		}
	}
}

// expandGroups replaces an Active Directory user's direct groups with every
// group they belong to through nesting. On failure the list is marked
// incomplete, so it is never mistaken for "no groups".
func expandGroups(conn *ldap.Conn, p Provider, dn string, e *directoryEntry) {
	if p.Kind != "ad" || !p.Directory.NestedGroups || p.Directory.Groups == "" {
		return
	}
	filter := "(member:1.2.840.113556.1.4.1941:=" + ldap.EscapeFilter(dn) + ")"
	result, err := conn.Search(ldap.NewSearchRequest(p.Directory.BaseDN, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1000, 15, false, filter, []string{"distinguishedName"}, nil))
	if err != nil {
		e.Incomplete = true
		return
	}
	groups := []string{}
	for _, g := range result.Entries {
		groups = append(groups, g.DN)
	}
	e.Groups = groups
}
