package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"net/http"
	"net/url"
	"strings"
	"time"
	"wemanageit/internal/edition"
	"wemanageit/internal/platform"
)

type passkeyUser struct {
	platform.User
	Credentials []wa.Credential
}

func (u passkeyUser) WebAuthnID() []byte                   { return []byte(u.ID) }
func (u passkeyUser) WebAuthnName() string                 { return u.Username }
func (u passkeyUser) WebAuthnDisplayName() string          { return u.Username }
func (u passkeyUser) WebAuthnCredentials() []wa.Credential { return u.Credentials }
func (m *Module) webAuthn(ctx context.Context) (*wa.WebAuthn, error) {
	s, err := m.settings(ctx)
	if err != nil {
		return nil, err
	}
	if !validOrigin(s.PublicURL) {
		return nil, fmt.Errorf("Configure the public origin before using passkeys")
	}
	u, _ := url.Parse(s.PublicURL)
	return wa.New(&wa.Config{RPID: u.Hostname(), RPDisplayName: edition.Product(), RPOrigins: []string{s.PublicURL}, AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired}, AttestationPreference: protocol.PreferNoAttestation})
}
func (m *Module) passkeyUser(ctx context.Context, id, rp string) (u passkeyUser, err error) {
	u.User, err = m.currentUser(ctx, id)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT credential FROM auth_passkeys WHERE user_id=$1 AND rp_id=$2`, id, rp)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var c wa.Credential
		if err = rows.Scan(&raw); err != nil {
			return
		}
		if err = json.Unmarshal(raw, &c); err != nil {
			return
		}
		u.Credentials = append(u.Credentials, c)
	}
	err = rows.Err()
	return
}
func totpCode(secret string, step int64) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		return ""
	}
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 15
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", value%1000000)
}
func totpStep(secret, code string, last int64) int64 {
	if len(code) != 6 {
		return -1
	}
	step := time.Now().Unix() / 30
	for _, s := range []int64{step, step - 1, step + 1} {
		if s > last && subtle.ConstantTimeCompare([]byte(totpCode(secret, s)), []byte(code)) == 1 {
			return s
		}
	}
	return -1
}
func (m *Module) securityInfo(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	totp, passkey, err := m.factors(r.Context(), u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load security")
		return
	}
	var local bool
	var recovery int
	if err = m.DB.QueryRow(r.Context(), `SELECT password_hash<>'' FROM users WHERE id=$1`, u.ID).Scan(&local); err != nil {
		platform.Error(w, 500, "Could not load security")
		return
	}
	if err = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM auth_recovery WHERE user_id=$1`, u.ID).Scan(&recovery); err != nil {
		platform.Error(w, 500, "Could not load security")
		return
	}
	keys := []map[string]string{}
	rows, err := m.DB.Query(r.Context(), `SELECT id,name FROM auth_passkeys WHERE user_id=$1 ORDER BY created_at`, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load passkeys")
		return
	}
	for rows.Next() {
		var id, name string
		if err = rows.Scan(&id, &name); err != nil {
			break
		}
		keys = append(keys, map[string]string{"id": id, "name": name})
	}
	rowErr := rows.Err()
	rows.Close()
	if err != nil || rowErr != nil {
		platform.Error(w, 500, "Could not load passkeys")
		return
	}
	identities := []map[string]string{}
	rows, err = m.DB.Query(r.Context(), `SELECT i.id,p.name,p.kind FROM auth_identities i JOIN auth_providers p ON p.id=i.provider_id WHERE i.user_id=$1`, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not load identities")
		return
	}
	for rows.Next() {
		var id, name, kind string
		if err = rows.Scan(&id, &name, &kind); err != nil {
			break
		}
		identities = append(identities, map[string]string{"id": id, "name": name, "kind": kind})
	}
	rowErr = rows.Err()
	rows.Close()
	if err != nil || rowErr != nil {
		platform.Error(w, 500, "Could not load identities")
		return
	}
	// Linking needs no sign-up, so the mode does not matter here.
	providers, err := m.publicProviders(r.Context(), "none")
	if err != nil {
		platform.Error(w, 500, "Could not load providers")
		return
	}
	platform.JSON(w, 200, map[string]any{"localPassword": local, "totp": totp, "passkey": passkey, "recoveryRemaining": recovery, "passkeys": keys, "identities": identities, "providers": providers})
}
func (m *Module) challengeStatus(w http.ResponseWriter, r *http.Request) {
	id, err := m.readChallenge(r.Context(), cookieValue(r, "wmi_challenge"), "login", nil, false)
	if err != nil {
		platform.Error(w, 401, "Sign in again; the verification expired")
		return
	}
	if _, err = m.currentUser(r.Context(), id); err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	a, b, err := m.factors(r.Context(), id)
	if err != nil {
		platform.Error(w, 500, "Could not load factors")
		return
	}
	platform.JSON(w, 200, map[string]bool{"mfaRequired": true, "totp": a, "passkey": b})
}
func (m *Module) beginTOTP(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	secret := make([]byte, 20)
	if _, err := rand.Read(secret); err != nil {
		platform.Error(w, 500, "Could not generate secret")
		return
	}
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	u := platform.CurrentUser(r)
	token, err := m.challenge(r.Context(), u.ID, "totp-setup", encoded)
	if err != nil {
		platform.Error(w, 500, "Could not start setup")
		return
	}
	// Authenticator apps list the account under the app's own name.
	issuer := edition.Product()
	uri := "otpauth://totp/" + url.PathEscape(issuer+":"+u.Username) + "?secret=" + encoded + "&issuer=" + url.QueryEscape(issuer) + "&algorithm=SHA1&digits=6&period=30"
	platform.JSON(w, 200, map[string]string{"challenge": token, "secret": encoded, "uri": uri})
}
func recoveryCodes(ctx context.Context, tx pgx.Tx, id string) ([]string, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM auth_recovery WHERE user_id=$1`, id); err != nil {
		return nil, err
	}
	out := []string{}
	for i := 0; i < 8; i++ {
		code := randomToken()[:20]
		if _, err := tx.Exec(ctx, `INSERT INTO auth_recovery VALUES($1,$2)`, id, digest(code)); err != nil {
			return nil, err
		}
		out = append(out, code)
	}
	return out, nil
}
func (m *Module) factorTx(r *http.Request) (pgx.Tx, error) {
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		return nil, err
	}
	var id string
	err = tx.QueryRow(r.Context(), `SELECT id FROM users WHERE id=$1 AND status='active' FOR UPDATE`, platform.CurrentUser(r).ID).Scan(&id)
	if err != nil {
		tx.Rollback(r.Context())
		return nil, err
	}
	var valid bool
	if err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=$1 AND user_id=$2 AND expires_at>now() AND (authenticated_at>now()-interval '5 minutes' OR step_up_at>now()-interval '5 minutes'))`, digest(cookieValue(r, "wmi_session")), id).Scan(&valid); err != nil || !valid {
		tx.Rollback(r.Context())
		return nil, fmt.Errorf("security session is no longer valid")
	}
	return tx, nil
}
func invalidateFactors(ctx context.Context, tx pgx.Tx, id, session string) error {
	if _, err := tx.Exec(ctx, `UPDATE users SET auth_epoch=auth_epoch+1 WHERE id=$1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1 AND token_hash<>$2`, id, session)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM auth_challenges WHERE user_id=$1 AND purpose IN ('login','passkey-login')`, id)
	}
	return err
}
func (m *Module) finishTOTP(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in struct{ Challenge, Code string }
	if !platform.Decode(w, r, &in) {
		return
	}
	var secret string
	id, err := m.readChallenge(r.Context(), in.Challenge, "totp-setup", &secret, true)
	if err != nil || id != platform.CurrentUser(r).ID {
		platform.Error(w, 400, "Start authenticator setup again")
		return
	}
	step := totpStep(secret, in.Code, -1)
	if step < 0 {
		platform.Error(w, 400, "Invalid code; start setup again")
		return
	}
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not enable authenticator")
		return
	}
	defer tx.Rollback(r.Context())
	if _, err = tx.Exec(r.Context(), `INSERT INTO auth_totp VALUES($1,$2,$3)`, id, m.Vault.Seal(secret), step); err != nil {
		platform.Error(w, 409, "Authenticator is already enabled; remove it before replacing")
		return
	}
	codes, err := recoveryCodes(r.Context(), tx, id)
	if err == nil {
		err = invalidateFactors(r.Context(), tx, id, digest(cookieValue(r, "wmi_session")))
	}
	if err != nil {
		platform.Error(w, 500, "Could not enable authenticator")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not enable authenticator")
		return
	}
	platform.Audit(m.DB, r, "auth.totp.enable", id, "success")
	m.notifyUser(r.Context(), id, "warning", "Authenticator app added for {user}", "An authenticator app was set up for the account. If it was not you, remove it and change your credentials.")
	platform.JSON(w, 200, map[string]any{"recoveryCodes": codes})
}
func (m *Module) loginTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !platform.Decode(w, r, &in) {
		return
	}
	var proof loginProof
	id, err := m.readChallenge(r.Context(), cookieValue(r, "wmi_challenge"), "login", &proof, true)
	if err != nil {
		platform.Error(w, 401, "Sign in again; verification expired or was already used")
		return
	}
	// Second-factor failures count per account, across every address.
	if left := m.accountLocked(r.Context(), userSubject(id), factorSecond); left > 0 {
		lockedError(w, left)
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Verification unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var secret string
	var last int64
	valid := false
	if len(in.Code) == 6 {
		if err = tx.QueryRow(r.Context(), `SELECT secret,last_step FROM auth_totp WHERE user_id=$1 FOR UPDATE`, id).Scan(&secret, &last); err == nil {
			plain, e := m.Vault.Open(secret)
			step := totpStep(plain, in.Code, last)
			if e == nil && step >= 0 {
				_, err = tx.Exec(r.Context(), `UPDATE auth_totp SET last_step=$2 WHERE user_id=$1`, id, step)
				valid = err == nil
			}
		}
	} else if len(in.Code) == 20 {
		tag, e := tx.Exec(r.Context(), `DELETE FROM auth_recovery WHERE user_id=$1 AND digest=$2`, id, digest(strings.TrimSpace(in.Code)))
		valid = e == nil && tag.RowsAffected() == 1
	}
	if !valid {
		m.accountFailed(r.Context(), userSubject(id), factorSecond, id, "Second-factor sign-in")
		platform.Audit(m.DB, r, "auth.factor", id, "failed")
		platform.Error(w, 401, "Invalid or already-used code; sign in again")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Verification unavailable")
		return
	}
	m.accountSucceeded(r.Context(), userSubject(id), factorSecond)
	u, err := m.currentUser(r.Context(), id)
	if err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	method := "otp"
	if len(in.Code) == 20 {
		method = "rec"
	}
	m.complete(w, r.WithContext(proof.resume(r.Context(), method)), u, false)
}

type factorProof struct{}

func (m *Module) removeTOTP(w http.ResponseWriter, r *http.Request)    { m.removeFactor(w, r, true) }
func (m *Module) removePasskey(w http.ResponseWriter, r *http.Request) { m.removeFactor(w, r, false) }
func (m *Module) removeFactor(w http.ResponseWriter, r *http.Request, totp bool) {
	if !m.recent(w, r) {
		return
	}
	id := platform.CurrentUser(r).ID
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not remove factor")
		return
	}
	defer tx.Rollback(r.Context())
	if totp {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_totp WHERE user_id=$1`, id)
	} else {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_passkeys WHERE user_id=$1 AND id=$2`, id, r.PathValue("id"))
	}
	if err == nil {
		err = invalidateFactors(r.Context(), tx, id, digest(cookieValue(r, "wmi_session")))
	}
	if err == nil {
		_, err = tx.Exec(r.Context(), `DELETE FROM auth_recovery WHERE user_id=$1 AND NOT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1) AND NOT EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1)`, id)
	}
	if err != nil {
		platform.Error(w, 500, "Could not remove factor")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not remove factor")
		return
	}
	platform.Audit(m.DB, r, "auth.factor.remove", id, "success")
	m.notifyUser(r.Context(), id, "warning", "Second factor removed for {user}", "A second factor was removed from the account.")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) resetRecovery(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	id := platform.CurrentUser(r).ID
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not generate codes")
		return
	}
	defer tx.Rollback(r.Context())
	var enabled bool
	if err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM auth_totp WHERE user_id=$1) OR EXISTS(SELECT 1 FROM auth_passkeys WHERE user_id=$1)`, id).Scan(&enabled); err != nil || !enabled {
		platform.Error(w, 400, "Enable a second factor first")
		return
	}
	codes, err := recoveryCodes(r.Context(), tx, id)
	if err != nil {
		platform.Error(w, 500, "Could not generate codes")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not generate codes")
		return
	}
	platform.Audit(m.DB, r, "auth.recovery.rotate", id, "success")
	m.notifyUser(r.Context(), id, "info", "New recovery codes for {user}", "New recovery codes were generated; the previous ones no longer work.")
	platform.JSON(w, 200, map[string]any{"recoveryCodes": codes})
}

type ceremony struct {
	Session              wa.SessionData
	Name, LoginToken, RP string
	Passwordless         bool `json:",omitempty"`
}

func (m *Module) beginPasskey(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var in struct {
		Name         string
		Passwordless bool
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(strings.TrimSpace(in.Name)) < 1 || len(in.Name) > 80 {
		platform.Error(w, 400, "Give this passkey a name")
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u, err := m.passkeyUser(r.Context(), platform.CurrentUser(r).ID, web.Config.RPID)
	if err != nil {
		platform.Error(w, 500, "Could not load account")
		return
	}
	if len(u.Credentials) >= 10 {
		platform.Error(w, 400, "Maximum ten passkeys per account")
		return
	}
	opts := []wa.RegistrationOption{}
	if in.Passwordless {
		// Passwordless sign-in needs a discoverable credential with user
		// verification.
		opts = append(opts, wa.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), wa.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}))
	}
	options, session, err := web.BeginRegistration(u, opts...)
	if err != nil {
		platform.Error(w, 500, "Could not start passkey registration")
		return
	}
	token, err := m.challenge(r.Context(), u.ID, "passkey-register", ceremony{Session: *session, Name: in.Name, RP: web.Config.RPID, Passwordless: in.Passwordless})
	if err != nil {
		platform.Error(w, 500, "Could not start passkey registration")
		return
	}
	platform.JSON(w, 200, map[string]any{"challenge": token, "options": options})
}
func (m *Module) finishPasskey(w http.ResponseWriter, r *http.Request) {
	if !m.recent(w, r) {
		return
	}
	var data ceremony
	id, err := m.readChallenge(r.Context(), r.Header.Get("X-WMI-Challenge"), "passkey-register", &data, true)
	if err != nil || id != platform.CurrentUser(r).ID {
		platform.Error(w, 400, "Passkey registration expired; start again")
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil || web.Config.RPID != data.RP {
		platform.Error(w, 400, "Passkey configuration changed")
		return
	}
	u, err := m.passkeyUser(r.Context(), id, data.RP)
	if err != nil {
		platform.Error(w, 500, "Could not load account")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	cred, err := web.FinishRegistration(u, data.Session, r)
	if err != nil {
		platform.Error(w, 400, "Passkey verification failed")
		return
	}
	raw, _ := json.Marshal(cred)
	tx, err := m.factorTx(r)
	if err != nil {
		platform.Error(w, 500, "Could not save passkey")
		return
	}
	defer tx.Rollback(r.Context())
	var origin string
	if err = tx.QueryRow(r.Context(), `SELECT public_url FROM auth_settings FOR SHARE`).Scan(&origin); err != nil || origin != web.Config.RPOrigins[0] {
		platform.Error(w, 409, "Passkey origin changed; start registration again")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO auth_passkeys(id,user_id,name,rp_id,credential,passwordless) VALUES($1,$2,$3,$4,$5,$6)`, base64.RawURLEncoding.EncodeToString(cred.ID), id, data.Name, data.RP, raw, data.Passwordless); err != nil {
		platform.Error(w, 409, "Passkey is already registered")
		return
	}
	codes, err := recoveryCodes(r.Context(), tx, id)
	if err == nil {
		err = invalidateFactors(r.Context(), tx, id, digest(cookieValue(r, "wmi_session")))
	}
	if err != nil {
		platform.Error(w, 500, "Could not save passkey")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Could not save passkey")
		return
	}
	platform.Audit(m.DB, r, "auth.passkey.add", id, "success")
	m.notifyUser(r.Context(), id, "warning", "Passkey added for {user}", "A passkey named “"+data.Name+"” was added. If it was not you, remove it and change your credentials.")
	platform.JSON(w, 200, map[string]any{"recoveryCodes": codes})
}
func (m *Module) beginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	loginToken := cookieValue(r, "wmi_challenge")
	id, err := m.readChallenge(r.Context(), loginToken, "login", nil, false)
	if err != nil {
		platform.Error(w, 401, "Sign in again")
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil {
		platform.Error(w, 400, "Passkeys are unavailable")
		return
	}
	u, err := m.passkeyUser(r.Context(), id, web.Config.RPID)
	if err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	options, session, err := web.BeginLogin(u, wa.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		platform.Error(w, 400, "No usable passkey")
		return
	}
	token, err := m.challenge(r.Context(), id, "passkey-login", ceremony{Session: *session, LoginToken: loginToken, RP: web.Config.RPID})
	if err != nil {
		platform.Error(w, 500, "Could not start passkey verification")
		return
	}
	platform.JSON(w, 200, map[string]any{"challenge": token, "options": options})
}
func (m *Module) finishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	var data ceremony
	id, err := m.readChallenge(r.Context(), r.Header.Get("X-WMI-Challenge"), "passkey-login", &data, true)
	if err != nil || data.LoginToken != cookieValue(r, "wmi_challenge") {
		platform.Error(w, 401, "Passkey verification expired")
		return
	}
	var proof loginProof
	loginID, err := m.readChallenge(r.Context(), data.LoginToken, "login", &proof, true)
	if err != nil || loginID != id {
		platform.Error(w, 401, "Sign in again")
		return
	}
	if left := m.accountLocked(r.Context(), userSubject(id), factorSecond); left > 0 {
		lockedError(w, left)
		return
	}
	web, err := m.webAuthn(r.Context())
	if err != nil || web.Config.RPID != data.RP {
		platform.Error(w, 400, "Passkey configuration changed")
		return
	}
	u, err := m.passkeyUser(r.Context(), id, data.RP)
	if err != nil {
		platform.Error(w, 401, "Account unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	previous := map[string][]byte{}
	for _, c := range u.Credentials {
		raw, _ := json.Marshal(c)
		previous[base64.RawURLEncoding.EncodeToString(c.ID)] = raw
	}
	cred, err := web.FinishLogin(u, data.Session, r)
	if err != nil || cred.Authenticator.CloneWarning {
		m.accountFailed(r.Context(), userSubject(id), factorSecond, id, "Second-factor sign-in")
		platform.Error(w, 401, "Passkey verification failed; sign in again")
		return
	}
	m.accountSucceeded(r.Context(), userSubject(id), factorSecond)
	raw, _ := json.Marshal(cred)
	tag, err := m.DB.Exec(r.Context(), `UPDATE auth_passkeys SET credential=$3 WHERE user_id=$1 AND id=$2 AND credential=$4::jsonb`, id, base64.RawURLEncoding.EncodeToString(cred.ID), raw, previous[base64.RawURLEncoding.EncodeToString(cred.ID)])
	if err != nil || tag.RowsAffected() != 1 {
		platform.Error(w, 401, "Passkey was removed")
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE auth_passkeys SET last_used=now() WHERE user_id=$1 AND id=$2`, id, base64.RawURLEncoding.EncodeToString(cred.ID))
	m.complete(w, r.WithContext(proof.resume(r.Context(), "hwk")), u.User, false)
}
