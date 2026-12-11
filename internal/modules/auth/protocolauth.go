package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"wemanageit/internal/platform"
)

// Protocol sign-in (File Sharing F4, design §9.4): file programs (SFTP,
// SCP, WebDAV, FTPS) sign in with a username and a password or key. The
// address limiter is the web sign-in's own, so attempts over every
// protocol and the web count together for one address. Account failures
// use their own factor, files, so guessing over SFTP locks protocol
// sign-in for that name but never the person's web sign-in; failures with
// a local Share User's account password also count for the web password.

const factorFiles = "files"

// ErrProtocolLimited and ErrProtocolLocked say why a protocol sign-in was
// refused without checking the password.
var (
	ErrProtocolLimited = errors.New("too many attempts from this address")
	ErrProtocolLocked  = errors.New("too many failed attempts for this account")
	ErrProtocolFailed  = errors.New("invalid username or password")
)

// ProtocolAccount is who signed in over a file protocol, and with what.
type ProtocolAccount struct {
	UserID   string
	Username string
	Kind     string
	// Method is file-access-password, account-password or
	// directory-password.
	Method string
}

// directoryCache remembers a directory password that worked for 60
// seconds, keyed on a hash of the provider, name and password, so a client
// opening many connections binds once.
var directoryCache = struct {
	sync.Mutex
	ok map[string]time.Time
}{ok: map[string]time.Time{}}

func directoryCacheKey(provider, name, password string) string {
	h := sha256.Sum256([]byte(provider + "\x00" + strings.ToLower(name) + "\x00" + password))
	return hex.EncodeToString(h[:])
}

func protocolSubjects(username, bucket string) (string, string) {
	all := "files:" + passwordSubject(username)
	return all, all + "@" + bucket
}

// ProtocolLimited reports whether an address has used up its sign-in
// attempts (the web sign-in's limiter: ten a minute).
func (m *Module) ProtocolLimited(ip string) bool {
	return m.limited(platform.AddressBucket(ip))
}

// LinkLimited counts a public link password tried from an address: more
// than 20 in a minute is refused.
func (m *Module) LinkLimited(ip string) bool {
	return m.limitedFor("links:"+platform.AddressBucket(ip), 20, time.Minute)
}

// ProtocolKeyLimited counts an SSH key offered from an address: more than
// 20 in a minute is refused.
func (m *Module) ProtocolKeyLimited(ip string) bool {
	return m.limitedFor("files-keys:"+platform.AddressBucket(ip), 20, time.Minute)
}

// ProtocolPassword checks a file program's username and password.
// fileAccess checks the account's file access password (File Sharing's).
// Which passwords count: a file access password for everyone; a local
// Share User's account password while they have no second factor; an LDAP
// Share User's directory password, checked live. Regular users never use
// their web password here. Unknown names cost the same as known ones.
func (m *Module) ProtocolPassword(ctx context.Context, username, password, ip, protocol string, fileAccess func(ctx context.Context, userID, password string) bool) (ProtocolAccount, error) {
	bucket := platform.AddressBucket(ip)
	if m.limited(bucket) {
		return ProtocolAccount{}, ErrProtocolLimited
	}
	username = strings.TrimSpace(username)
	subject, local := protocolSubjects(username, bucket)
	if max(m.accountLocked(ctx, subject, factorFiles), m.accountLocked(ctx, local, factorFiles)) > 0 {
		m.protocolAudit(ctx, "fileshare.signin.locked", "", username, ip, protocol, "refused: account locked")
		return ProtocolAccount{}, ErrProtocolLocked
	}
	var a ProtocolAccount
	var hash, provider, directoryName string
	var factors bool
	err := m.DB.QueryRow(ctx, `SELECT u.id::text,u.username,u.kind,u.password_hash,COALESCE(d.provider_id::text,''),COALESCE(d.directory_name,''),
 EXISTS(SELECT 1 FROM auth_totp t WHERE t.user_id=u.id) OR EXISTS(SELECT 1 FROM auth_passkeys k WHERE k.user_id=u.id)
 FROM users u LEFT JOIN auth_directory_users d ON d.user_id=u.id
 WHERE lower(u.username)=lower($1) AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now()) AND u.kind IN ('person','share')
 ORDER BY u.username=$1 DESC LIMIT 1`, username).Scan(&a.UserID, &a.Username, &a.Kind, &hash, &provider, &directoryName, &factors)
	found := err == nil && len(password) <= 72 && password != ""
	ok := false
	if found && fileAccess != nil && fileAccess(ctx, a.UserID, password) {
		ok, a.Method = true, "file-access-password"
	}
	accountPassword := false
	if found && !ok && a.Kind == "share" {
		switch {
		case provider != "":
			ok = m.directoryPassword(ctx, provider, directoryName, a.UserID, password)
			a.Method = "directory-password"
		case hash != "" && !factors:
			accountPassword = true
			ok = bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
			a.Method = "account-password"
		}
	}
	if !found {
		// The file access password check costs one bcrypt compare (a dummy
		// one when there is none); an unknown name costs the same.
		_ = bcrypt.CompareHashAndPassword([]byte(dummyHash()), []byte(password))
	}
	// These sign-ins never pass the tenant gate, and File Sharing serves
	// the platform's shares: a tenant's member is refused like a wrong
	// password (docs/TENANCY.md).
	if ok && !m.platformPerson(ctx, a.UserID) {
		m.protocolAudit(ctx, "fileshare.signin.failed", a.UserID, username, ip, protocol, "refused: tenant member")
		return ProtocolAccount{}, ErrProtocolFailed
	}
	if !ok {
		label := "File protocol sign-in for " + truncate(username, 64)
		m.accountFailed(ctx, local, factorFiles, a.UserID, label+" from "+bucket)
		m.accountFailedAt(ctx, subject, factorFiles, a.UserID, label, lockAccountAfter)
		if accountPassword {
			// The account password also guards the web: count it there.
			web := "Password sign-in for " + truncate(username, 64)
			m.accountFailed(ctx, networkSubject(username, bucket), factorPassword, a.UserID, web+" from "+bucket)
			m.accountFailedAt(ctx, passwordSubject(username), factorPassword, a.UserID, web, lockAccountAfter)
		}
		m.protocolAudit(ctx, "fileshare.signin.failed", a.UserID, username, ip, protocol, "failed")
		return ProtocolAccount{}, ErrProtocolFailed
	}
	m.accountSucceeded(ctx, subject, factorFiles)
	m.accountSucceeded(ctx, local, factorFiles)
	m.protocolAudit(ctx, "fileshare.signin", a.UserID, a.Username, ip, protocol, "success: "+a.Method)
	return a, nil
}

// ProtocolKey records a sign-in with an SSH key File Sharing matched to an
// account, and refuses accounts that may not sign in now.
func (m *Module) ProtocolKey(ctx context.Context, userID, ip, protocol string) (ProtocolAccount, error) {
	var a ProtocolAccount
	err := m.DB.QueryRow(ctx, `SELECT id::text,username,kind FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now()) AND kind IN ('person','share')`, userID).
		Scan(&a.UserID, &a.Username, &a.Kind)
	if err != nil {
		return a, ErrProtocolFailed
	}
	if !m.platformPerson(ctx, a.UserID) {
		m.protocolAudit(ctx, "fileshare.signin.failed", a.UserID, a.Username, ip, protocol, "refused: tenant member")
		return ProtocolAccount{}, ErrProtocolFailed
	}
	a.Method = "ssh-key"
	m.protocolAudit(ctx, "fileshare.signin", a.UserID, a.Username, ip, protocol, "success: ssh-key")
	return a, nil
}

// directoryPassword binds to the directory as the person (with a 60-second
// positive cache) and checks the entry is still the one they are linked to.
func (m *Module) directoryPassword(ctx context.Context, providerID, name, userID, password string) bool {
	if name == "" {
		return false
	}
	key := directoryCacheKey(providerID, name, password)
	directoryCache.Lock()
	at, hit := directoryCache.ok[key]
	if hit && time.Since(at) > time.Minute {
		delete(directoryCache.ok, key)
		hit = false
	}
	directoryCache.Unlock()
	if hit {
		return true
	}
	p, s, err := m.provider(ctx, providerID)
	if err != nil || !p.Enabled || (p.Kind != "ldap" && p.Kind != "ad") {
		return false
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	entries, err := directorySearch(c, p, s, name, password)
	if err != nil || len(entries) != 1 {
		return false
	}
	var linked bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_directory_users WHERE user_id::text=$1 AND provider_id::text=$2 AND subject=$3)`, userID, providerID, entries[0].Subject).Scan(&linked); !linked {
		return false
	}
	// Groups refresh on each live bind, for directory-group grants.
	_, _ = m.DB.Exec(ctx, `UPDATE auth_identities SET groups=$3,groups_at=now(),groups_state='complete' WHERE user_id::text=$1 AND provider_id::text=$2`, userID, providerID, entries[0].Groups)
	directoryCache.Lock()
	if len(directoryCache.ok) > 10000 {
		directoryCache.ok = map[string]time.Time{}
	}
	directoryCache.ok[key] = time.Now()
	directoryCache.Unlock()
	return true
}

func (m *Module) protocolAudit(ctx context.Context, action, userID, username, ip, protocol, outcome string) {
	_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: truncate(username, 64), ActorID: userID, Action: action,
		Resource: protocol, Outcome: outcome, Address: ip, Category: "authentication"})
}

// ProtocolLockedFor is how long protocol sign-in stays locked for a name
// from an address, for messages; zero when it is not.
func (m *Module) ProtocolLockedFor(ctx context.Context, username, ip string) time.Duration {
	subject, local := protocolSubjects(username, platform.AddressBucket(ip))
	return max(m.accountLocked(ctx, subject, factorFiles), m.accountLocked(ctx, local, factorFiles))
}

// MailUser sends an account a plain-text message at its email address
// through the instance's mail server, for File Sharing's link
// notifications. It does nothing without a mail server or an address.
func (m *Module) MailUser(ctx context.Context, userID, subject, body string) error {
	mailer, err := m.mailServer(ctx)
	if err != nil || !mailer.Configured || m.SendMail == nil {
		return errors.New("email is not set up")
	}
	var email string
	if err = m.DB.QueryRow(ctx, `SELECT email FROM users WHERE id::text=$1 AND status='active'`, userID).Scan(&email); err != nil || email == "" {
		return errors.New("the account has no email address")
	}
	return m.send(ctx, mailer, email, subject, body)
}
