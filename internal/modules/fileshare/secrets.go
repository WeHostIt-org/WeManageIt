package fileshare

import (
	"context"
	"crypto/rsa"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/platform"
)

// File access secrets (design §5.3, §9.5) are what file programs sign in
// with when the web password cannot be used: one file access password per
// account and any number of SSH keys. Regular users always use one of
// these on protocols (never their web password); SSO Share Users too. Each
// can expire and is revoked, never deleted.

// Secret is a file access password or SSH key, never its value.
type Secret struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Name        string     `json:"name"`
	KeyType     string     `json:"keyType"`
	Fingerprint string     `json:"fingerprint"`
	ExpiresAt   *time.Time `json:"expiresAt"`
	LastUsed    *time.Time `json:"lastUsed"`
	LastIP      string     `json:"lastIp"`
	LastVia     string     `json:"lastVia"`
	CreatedAt   time.Time  `json:"createdAt"`
	CreatedBy   string     `json:"createdBy"`
	State       string     `json:"state"`
}

// SecretInput adds a file access password (kind password: generate, or a
// chosen password) or an SSH key (kind ssh-key: publicKey).
type SecretInput struct {
	Kind      string     `json:"kind"`
	Name      string     `json:"name"`
	Generate  bool       `json:"generate"`
	Password  string     `json:"password"`
	PublicKey string     `json:"publicKey"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

// SecretCreated is a new secret; Password is shown this once.
type SecretCreated struct {
	Secret   Secret `json:"secret"`
	Password string `json:"password,omitempty"`
}

func (m *Module) listSecrets(ctx context.Context, userID string) ([]Secret, error) {
	rows, err := m.DB.Query(ctx, `SELECT f.id::text,f.kind,f.name,split_part(f.public_key,' ',1),f.fingerprint,f.expires_at,f.last_used,coalesce(host(f.last_ip),''),f.last_via,f.created_at,coalesce(c.username,''),
 CASE WHEN f.revoked_at IS NOT NULL THEN 'revoked' WHEN f.expires_at IS NOT NULL AND f.expires_at<=now() THEN 'expired' ELSE 'active' END
 FROM file_access_secrets f LEFT JOIN users c ON c.id=f.created_by WHERE f.user_id::text=$1 AND (f.revoked_at IS NULL OR f.revoked_at>now()-interval '30 days')
 ORDER BY f.revoked_at IS NOT NULL,f.kind DESC,f.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Secret, error) {
		var s Secret
		err := row.Scan(&s.ID, &s.Kind, &s.Name, &s.KeyType, &s.Fingerprint, &s.ExpiresAt, &s.LastUsed, &s.LastIP, &s.LastVia, &s.CreatedAt, &s.CreatedBy, &s.State)
		return s, err
	})
	if list == nil {
		list = []Secret{}
	}
	return list, err
}

type parsedKey struct {
	authorized  string
	fingerprint string
	name        string
	expires     *time.Time
}

// parseKey checks a public key: ed25519, ECDSA, or RSA of 3072 bits or
// more, in authorized_keys form. The comment becomes the name if none is
// given; it is not stored with the key.
func parseKey(in KeyInput) (parsedKey, error) {
	text := strings.TrimSpace(in.PublicKey)
	if strings.Contains(text, "PRIVATE KEY") {
		return parsedKey{}, badRequest("That is a private key: paste the public key (the .pub file) and keep the private key secret")
	}
	if len(text) > 16<<10 {
		return parsedKey{}, badRequest("That key is too long")
	}
	pub, comment, options, rest, err := ssh.ParseAuthorizedKey([]byte(text))
	if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
		return parsedKey{}, badRequest("Paste one public key, such as the contents of ~/.ssh/id_ed25519.pub")
	}
	switch pub.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoSKED25519:
	case ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521, ssh.KeyAlgoSKECDSA256:
	case ssh.KeyAlgoRSA:
		ck, ok := pub.(ssh.CryptoPublicKey)
		if !ok {
			return parsedKey{}, badRequest("Unreadable RSA key")
		}
		rk, ok := ck.CryptoPublicKey().(*rsa.PublicKey)
		if !ok || rk.N.BitLen() < 3072 {
			return parsedKey{}, badRequest("RSA keys need 3072 bits or more; ed25519 is better")
		}
	default:
		return parsedKey{}, badRequest("Use an ed25519, ECDSA, or RSA key of 3072 bits or more")
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
		return parsedKey{}, badRequest("Choose a key expiry in the future")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = strings.TrimSpace(comment)
	}
	if len([]rune(name)) > 80 {
		name = string([]rune(name)[:80])
	}
	return parsedKey{authorized: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), fingerprint: ssh.FingerprintSHA256(pub), name: name, expires: in.ExpiresAt}, nil
}

func (m *Module) insertKey(ctx context.Context, tx pgx.Tx, userID, by string, k parsedKey) error {
	var held bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM file_access_secrets WHERE fingerprint=$1 AND kind='ssh-key' AND revoked_at IS NULL)`, k.fingerprint).Scan(&held); err != nil {
		return err
	}
	if held {
		return &httpError{409, "This key is already in use; each person needs their own key"}
	}
	var creator any
	if by != "" {
		creator = by
	}
	_, err := tx.Exec(ctx, `INSERT INTO file_access_secrets(id,user_id,kind,name,public_key,fingerprint,expires_at,created_by) VALUES($1,$2,'ssh-key',$3,$4,$5,$6,$7)`,
		platform.ID(), userID, k.name, k.authorized, k.fingerprint, k.expires, creator)
	return err
}

// addSecret adds a secret for userID; by is who adds it.
func (m *Module) addSecret(ctx context.Context, userID, by string, in SecretInput, r *http.Request) (SecretCreated, error) {
	var out SecretCreated
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var id string
		switch in.Kind {
		case "ssh-key":
			k, err := parseKey(KeyInput{PublicKey: in.PublicKey, Name: in.Name, ExpiresAt: in.ExpiresAt})
			if err != nil {
				return err
			}
			var n int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM file_access_secrets WHERE user_id::text=$1 AND kind='ssh-key' AND revoked_at IS NULL`, userID).Scan(&n); err != nil {
				return err
			}
			if n >= 50 {
				return badRequest("At most 50 SSH keys per account; revoke one first")
			}
			if err = m.insertKey(ctx, tx, userID, by, k); err != nil {
				return err
			}
			if err = tx.QueryRow(ctx, `SELECT id::text FROM file_access_secrets WHERE fingerprint=$1 AND revoked_at IS NULL`, k.fingerprint).Scan(&id); err != nil {
				return err
			}
		case "password":
			password := in.Password
			if in.Generate {
				password = GeneratePassword()
				out.Password = password
			} else if p := auth.ValidSharePassword(password); p != "" {
				return badRequest(p)
			}
			if in.ExpiresAt != nil && !in.ExpiresAt.After(time.Now()) {
				return badRequest("Choose an expiry in the future")
			}
			hash, err := bcrypt.GenerateFromPassword([]byte(password), auth.PasswordCost)
			if err != nil {
				return err
			}
			// One file access password per account: a new one replaces it.
			if _, err = tx.Exec(ctx, `UPDATE file_access_secrets SET revoked_at=now() WHERE user_id::text=$1 AND kind='password' AND revoked_at IS NULL`, userID); err != nil {
				return err
			}
			var creator any
			if by != "" {
				creator = by
			}
			id = platform.ID()
			if _, err = tx.Exec(ctx, `INSERT INTO file_access_secrets(id,user_id,kind,name,password_hash,expires_at,created_by) VALUES($1,$2,'password',$3,$4,$5,$6)`,
				id, userID, strings.TrimSpace(in.Name), string(hash), in.ExpiresAt, creator); err != nil {
				return err
			}
		default:
			return badRequest("kind must be password or ssh-key")
		}
		actor := platform.CurrentUser(r)
		if err := platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "fileshare.secret.create", Resource: userID,
			Outcome: "success: " + in.Kind, Address: platform.ClientIP(r), Category: "identity"}); err != nil {
			return err
		}
		list, err := m.listSecretsTx(ctx, tx, id)
		out.Secret = list
		return err
	})
	return out, err
}

func (m *Module) listSecretsTx(ctx context.Context, tx pgx.Tx, id string) (Secret, error) {
	var s Secret
	err := tx.QueryRow(ctx, `SELECT id::text,kind,name,split_part(public_key,' ',1),fingerprint,expires_at,created_at FROM file_access_secrets WHERE id::text=$1`, id).
		Scan(&s.ID, &s.Kind, &s.Name, &s.KeyType, &s.Fingerprint, &s.ExpiresAt, &s.CreatedAt)
	s.State = "active"
	return s, err
}

func (m *Module) revokeSecret(ctx context.Context, userID, secret string, r *http.Request) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE file_access_secrets SET revoked_at=now() WHERE id::text=$1 AND user_id::text=$2 AND revoked_at IS NULL`, secret, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return notFound("Secret not found")
		}
		actor := platform.CurrentUser(r)
		return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "fileshare.secret.revoke", Resource: userID,
			Outcome: "success: " + secret, Address: platform.ClientIP(r), Category: "identity"})
	})
}

// Administrators' routes: /api/share-users/{id}/secrets.

func (m *Module) userSecrets(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	u, err := m.GetShareUser(r.Context(), r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	list, err := m.listSecrets(r.Context(), u.ID)
	if err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addUserSecret(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	var in SecretInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u, err := m.GetShareUser(r.Context(), r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	out, err := m.addSecret(r.Context(), u.ID, platform.CurrentUser(r).ID, in, r)
	if err != nil {
		failUser(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 201, out)
}

func (m *Module) revokeUserSecret(w http.ResponseWriter, r *http.Request) {
	if !m.requireManager(w, r) {
		return
	}
	u, err := m.GetShareUser(r.Context(), r.PathValue("id"))
	if err != nil {
		failUser(w, err)
		return
	}
	if err = m.revokeSecret(r.Context(), u.ID, r.PathValue("secret"), r); err != nil {
		failUser(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Self-service routes: /api/me/file-access and /files-api/access.

// MyAccess is what My Access shows.
type MyAccess struct {
	Secrets []Secret `json:"secrets"`
	// SelfService is false when an administrator manages this Share User's
	// secrets; AccountPassword says protocols accept the account password
	// (local Share Users without two-factor).
	SelfService     bool   `json:"selfService"`
	AccountPassword bool   `json:"accountPassword"`
	SignIn          string `json:"signIn"`
	Provider        string `json:"provider"`
}

// selfServe checks the caller may manage their own file access: a Share
// User with self-service, or a regular person holding a grant.
func (m *Module) selfServe(r *http.Request) (MyAccess, error) {
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var kind string
	var out MyAccess
	out.SelfService = true
	if err := m.DB.QueryRow(ctx, `SELECT kind FROM users WHERE id::text=$1`, u.ID).Scan(&kind); err != nil {
		return out, err
	}
	switch kind {
	case "share":
		su, err := m.GetShareUser(ctx, u.ID)
		if err != nil {
			return out, err
		}
		out.SelfService, out.SignIn, out.Provider = su.SelfService, su.Source, su.Provider
		out.AccountPassword = su.Source == "local" && su.HasPassword && !su.TwoFactor
		if su.Source == "ldap" {
			out.AccountPassword = true
		}
	case "person":
		out.SignIn = "account"
		list, err := m.Accessible(ctx, Caller{UserID: u.ID, Username: u.Username, Protocol: "web", Addr: clientAddr(r)})
		if err != nil {
			return out, err
		}
		if len(list) == 0 && !m.manager(r) {
			return out, &httpError{403, "You hold no file share grants"}
		}
	default:
		return out, &httpError{403, "This account cannot use file sharing"}
	}
	return out, nil
}

func clientAddr(r *http.Request) netip.Addr {
	a, _ := netip.ParseAddr(platform.ClientIP(r))
	return a
}

func (m *Module) myAccess(w http.ResponseWriter, r *http.Request) {
	out, err := m.selfServe(r)
	if err != nil {
		failUser(w, err)
		return
	}
	if out.Secrets, err = m.listSecrets(r.Context(), platform.CurrentUser(r).ID); err != nil {
		fail(w, err)
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addMyAccess(w http.ResponseWriter, r *http.Request) {
	me, err := m.selfServe(r)
	if err != nil {
		failUser(w, err)
		return
	}
	if !me.SelfService {
		platform.Error(w, 403, "Your administrator manages your file access; ask them")
		return
	}
	var in SecretInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// A fresh sign-in (or step-up) is needed: the secret outlives the
	// session and works where two-factor cannot be asked.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	out, err := m.addSecret(r.Context(), platform.CurrentUser(r).ID, platform.CurrentUser(r).ID, in, r)
	if err != nil {
		failUser(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 201, out)
}

func (m *Module) revokeMyAccess(w http.ResponseWriter, r *http.Request) {
	if _, err := m.selfServe(r); err != nil {
		failUser(w, err)
		return
	}
	// Revoking is always allowed: it only takes access away.
	if err := m.revokeSecret(r.Context(), platform.CurrentUser(r).ID, r.PathValue("secret"), r); err != nil {
		failUser(w, err)
		return
	}
	m.grantsChanged()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Checking secrets (the protocol servers, phase F4).

// dummySecret keeps a check for an unknown account as slow as a real one.
var dummySecret = sync.OnceValue(func() []byte {
	h, _ := bcrypt.GenerateFromPassword([]byte(GeneratePassword()), auth.PasswordCost)
	return h
})

// CheckFileAccessPassword reports whether password is userID's active file
// access password, and records its use. It always does one bcrypt compare.
func (m *Module) CheckFileAccessPassword(ctx context.Context, userID, password, via string, addr netip.Addr) bool {
	_, ok := m.fileAccessPassword(ctx, userID, password, via, addr)
	return ok
}

// fileAccessPassword is CheckFileAccessPassword with the secret's id, so
// a file session ends when that password is revoked or replaced.
func (m *Module) fileAccessPassword(ctx context.Context, userID, password, via string, addr netip.Addr) (string, bool) {
	var id, hash string
	err := m.DB.QueryRow(ctx, `SELECT id::text,password_hash FROM file_access_secrets WHERE user_id::text=$1 AND kind='password' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())`, userID).Scan(&id, &hash)
	if err != nil || len(password) > 72 {
		_ = bcrypt.CompareHashAndPassword(dummySecret(), []byte(password))
		return "", false
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", false
	}
	m.secretUsed(ctx, id, via, addr)
	return id, true
}

// KeyOwner finds the account an SSH key belongs to: active, not expired,
// not revoked. Fingerprints are unique among active keys.
func (m *Module) KeyOwner(ctx context.Context, key ssh.PublicKey) (userID, secret string, err error) {
	fp := ssh.FingerprintSHA256(key)
	var stored string
	err = m.DB.QueryRow(ctx, `SELECT user_id::text,id::text,public_key FROM file_access_secrets WHERE fingerprint=$1 AND kind='ssh-key' AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>now())`, fp).Scan(&userID, &secret, &stored)
	if err != nil {
		return "", "", errors.New("unknown key")
	}
	want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if subtle.ConstantTimeCompare([]byte(want), []byte(stored)) != 1 {
		return "", "", errors.New("unknown key")
	}
	return userID, secret, nil
}

func (m *Module) secretUsed(ctx context.Context, id, via string, addr netip.Addr) {
	var ip any
	if addr.IsValid() {
		ip = addr.String()
	}
	_, _ = m.DB.Exec(ctx, `UPDATE file_access_secrets SET last_used=now(),last_ip=$2,last_via=$3 WHERE id::text=$1 AND (last_used IS NULL OR last_used<now()-interval '1 minute' OR last_via<>$3)`, id, ip, via)
}
