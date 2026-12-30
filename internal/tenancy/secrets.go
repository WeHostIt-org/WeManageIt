package tenancy

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy/workload"
)

// A tenant's secrets (docs/TENANTS.md "Secrets"). A tenant keeps its own,
// apart from the platform's (internal/modules/secrets): every query names
// the tenant, each value is sealed for its own row, and there is no way to
// name, borrow or see one of the platform's or another tenant's.
//
// Members use a secret by name in their Stacks (${secret:NAME} in a
// service's environment). The Stack keeps the reference; Core puts the
// value in only for a deployment. A value is shown to a Tenant Admin with a
// recent sign-in and a reason, and, when the tenant chose so, after another
// of its Admins agreed.

// secretsTables is created when missing, like the later tables of this
// module (schema.go). A request without a secret asks to turn the second
// approver off.
const secretsTables = `
CREATE TABLE IF NOT EXISTS tenant_secrets(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 name text NOT NULL CHECK(name ~ '^[A-Za-z_][A-Za-z0-9_]{0,127}$'), value text NOT NULL,
 purpose text NOT NULL DEFAULT '' CHECK(length(purpose)<=500),
 version integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), changed_at timestamptz NOT NULL DEFAULT now(),
 changed_by text NOT NULL DEFAULT '', used_at timestamptz, UNIQUE(tenant_id,name));
CREATE TABLE IF NOT EXISTS tenant_secret_requests(
 id uuid PRIMARY KEY, tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 secret_id uuid REFERENCES tenant_secrets(id) ON DELETE CASCADE,
 user_id text NOT NULL, username text NOT NULL, reason text NOT NULL,
 state text NOT NULL CHECK(state IN ('waiting','approved','done','rejected')),
 approver text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), open_until timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS tenant_secret_requests_recent ON tenant_secret_requests(tenant_id,created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_secret_requests_settings ON tenant_secret_requests(tenant_id) WHERE secret_id IS NULL AND state='waiting';
CREATE TABLE IF NOT EXISTS tenant_secret_settings(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 second_approver boolean NOT NULL DEFAULT false);`

const (
	maxTenantSecrets   = 200
	maxTenantSecret    = 32 << 10
	tenantSecretSeal   = "tenancy.secret"
	secretRequestWait  = 24 * time.Hour
	secretRequestOpen  = 15 * time.Minute
	tenantSecretHidden = 30
)

// TenantSecret is one of a tenant's secrets: never its value.
type TenantSecret struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Purpose   string     `json:"purpose"`
	Version   int        `json:"version"`
	ChangedAt time.Time  `json:"changedAt"`
	ChangedBy string     `json:"changedBy"`
	UsedAt    *time.Time `json:"usedAt"`
	// Stacks are the names of the tenant's Stacks that use it.
	Stacks []string `json:"stacks"`
}

// TenantSecretRequest is an Admin asking to see a value, or to stop
// requiring a second Admin.
type TenantSecretRequest struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // reveal or settings
	SecretID   string    `json:"secretId"`
	SecretName string    `json:"secretName"`
	Username   string    `json:"username"`
	Reason     string    `json:"reason"`
	State      string    `json:"state"`
	Approver   string    `json:"approver"`
	CreatedAt  time.Time `json:"createdAt"`
	// Mine: the caller asked, so another Admin has to answer.
	Mine bool `json:"mine"`
}

// TenantSecrets is a tenant's Secrets page.
type TenantSecrets struct {
	Items          []TenantSecret `json:"items"`
	SecondApprover bool           `json:"secondApprover"`
	// Requests are open or recent; only Admins get them.
	Requests []TenantSecretRequest `json:"requests"`
}

// SecretInput creates or changes a secret. On a change without a value and
// without Generate the value stays.
type SecretInput struct {
	Name     string `json:"name"`
	Value    string `json:"value"`
	Generate bool   `json:"generate"`
	Purpose  string `json:"purpose"`
	Version  int    `json:"version"`
}

// SecretSettings are a tenant's choices about its secrets. Waiting: turning
// the second approver off was asked for, and another Admin has to agree.
type SecretSettings struct {
	SecondApprover bool `json:"secondApprover"`
	Waiting        bool `json:"waiting"`
}

// SecretSettingsInput saves them; turning the second approver off needs a
// reason.
type SecretSettingsInput struct {
	SecondApprover bool   `json:"secondApprover"`
	Reason         string `json:"reason"`
}

// SecretReveal answers a reveal: the value, or that another Admin has to
// agree first.
type SecretReveal struct {
	State       string `json:"state"` // revealed or waiting
	Value       string `json:"value,omitempty"`
	HideSeconds int    `json:"hideSeconds"`
}

var (
	_ = platform.AuditSecrets("POST /api/tenant/secrets", "value")
	_ = platform.AuditSecrets("PUT /api/tenant/secrets/{id}", "value")
)

var errSecretNotFound = errors.New("Secret not found")

// secretAdmin is writer for what only the tenant's Owners and Admins do
// with a secret, from a browser session: the least a value needs.
func (m *Module) secretAdmin(w http.ResponseWriter, r *http.Request) (Access, bool) {
	a, ok := writer(w, r)
	if ok && roleRank(a.Role) < roleRank("admin") {
		platform.Error(w, 403, "Your role in this tenant does not allow this")
		return a, false
	}
	if _, ai := platform.AIPrincipalFrom(r.Context()); ok && ai {
		platform.Error(w, 403, "AI clients may not change or read secrets")
		return a, false
	}
	return a, ok
}

func (m *Module) stepUpSecret(w http.ResponseWriter, r *http.Request) bool {
	if m.Recent == nil {
		platform.Error(w, 503, "Sign-in confirmation is unavailable")
		return false
	}
	return m.Recent(w, r)
}

// secretUses maps each secret's name to the tenant's Stacks that name it.
func (m *Module) secretUses(ctx context.Context, t tenant.ID) (map[string][]string, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT `+stackColumns+stackFrom+stackWhere+` ORDER BY s.name,s.id`, int64(t), workload.Prefix(int64(t)))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		s, err := m.scanStack(rows, t, true)
		if err != nil {
			return nil, err
		}
		for _, name := range workload.SecretRefs(s.Definition) {
			out[name] = append(out[name], s.Name)
		}
	}
	return out, rows.Err()
}

// OwnSecrets lists the tenant's secrets without values, for every member.
func (m *Module) OwnSecrets(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	out := TenantSecrets{Items: []TenantSecret{}, Requests: []TenantSecretRequest{}}
	fail := func() { platform.Error(w, 500, "Could not load your secrets") }
	uses, err := m.secretUses(ctx, a.Tenant)
	if err != nil {
		fail()
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,purpose,version,changed_at,changed_by,used_at FROM tenant_secrets WHERE tenant_id=$1 ORDER BY lower(name),name`, int64(a.Tenant))
	if err != nil {
		fail()
		return
	}
	out.Items, err = pgx.AppendRows(out.Items, rows, func(row pgx.CollectableRow) (TenantSecret, error) {
		var s TenantSecret
		err := row.Scan(&s.ID, &s.Name, &s.Purpose, &s.Version, &s.ChangedAt, &s.ChangedBy, &s.UsedAt)
		if s.Stacks = uses[s.Name]; s.Stacks == nil {
			s.Stacks = []string{}
		}
		return s, err
	})
	if err == nil {
		out.SecondApprover, err = m.secretApprover(ctx, a.Tenant)
	}
	if err == nil && a.Support == nil && roleRank(a.Role) >= roleRank("admin") {
		rows, err = m.DB.Query(ctx, `SELECT q.id::text,CASE WHEN q.secret_id IS NULL THEN 'settings' ELSE 'reveal' END,COALESCE(q.secret_id::text,''),COALESCE(s.name,''),q.username,q.reason,CASE WHEN q.state IN ('waiting','approved') AND q.open_until<=now() THEN 'expired' ELSE q.state END,q.approver,q.created_at,q.user_id=$2
 FROM tenant_secret_requests q LEFT JOIN tenant_secrets s ON s.id=q.secret_id AND s.tenant_id=q.tenant_id WHERE q.tenant_id=$1 ORDER BY q.created_at DESC,q.id LIMIT 30`, int64(a.Tenant), platform.CurrentUser(r).ID)
		if err == nil {
			out.Requests, err = pgx.AppendRows(out.Requests, rows, func(row pgx.CollectableRow) (TenantSecretRequest, error) {
				var q TenantSecretRequest
				err := row.Scan(&q.ID, &q.Kind, &q.SecretID, &q.SecretName, &q.Username, &q.Reason, &q.State, &q.Approver, &q.CreatedAt, &q.Mine)
				return q, err
			})
		}
	}
	if err != nil {
		fail()
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) secretApprover(ctx context.Context, t tenant.ID) (on bool, err error) {
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT COALESCE((SELECT second_approver FROM tenant_secret_settings WHERE tenant_id=$1),false)`, int64(t)).Scan(&on)
	return on, err
}

// secretAlphabet needs no escaping in a shell, a URL or YAML.
const secretAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

func newSecret() string {
	b := make([]byte, 32)
	for i := range b {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(secretAlphabet))))
		if err != nil {
			panic(err)
		}
		b[i] = secretAlphabet[n.Int64()]
	}
	return string(b)
}

func (in *SecretInput) check() error {
	in.Purpose = strings.TrimSpace(in.Purpose)
	if in.Generate {
		in.Value = newSecret()
	}
	switch {
	case !workload.SecretName.MatchString(in.Name):
		return errors.New("A name starts with a letter or an underscore and has letters, digits and underscores, up to 128 characters")
	case len(in.Purpose) > 500:
		return errors.New("A purpose is at most 500 characters")
	case len(in.Value) > maxTenantSecret || !utf8.ValidString(in.Value) || strings.ContainsRune(in.Value, 0):
		return errors.New("A value is text of at most 32 KB")
	}
	return nil
}

// CreateSecret saves a new secret. A generated value is not shown.
func (m *Module) CreateSecret(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	var in SecretInput
	if !platform.Decode(w, r, &in) {
		return
	}
	err := in.check()
	if err == nil && in.Value == "" {
		err = errors.New("Give a value, or have one generated")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.SealFor == nil {
		platform.Error(w, 503, "Secrets are unavailable")
		return
	}
	id := platform.ID()
	ctx := tenant.AsPlatform(r.Context())
	sealed, err := m.SealFor(ctx, a.Tenant, tenantSecretSeal, id, in.Value)
	if err != nil {
		platform.Error(w, 500, "Could not save the secret")
		return
	}
	var full, taken bool
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// One at a time per tenant, so that the limit holds.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM tenants WHERE id=$1 FOR UPDATE`, int64(a.Tenant)); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*)>=$2 FROM tenant_secrets WHERE tenant_id=$1`, int64(a.Tenant), maxTenantSecrets).Scan(&full); err != nil || full {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO tenant_secrets(id,tenant_id,name,value,purpose,changed_by) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(tenant_id,name) DO NOTHING`,
			id, int64(a.Tenant), in.Name, sealed, in.Purpose, platform.CurrentUser(r).Username)
		taken = err == nil && tag.RowsAffected() == 0
		return err
	})
	switch {
	case err != nil:
		platform.Error(w, 500, "Could not save the secret")
		return
	case full:
		platform.Error(w, 409, "A tenant keeps at most 200 secrets")
		return
	case taken:
		platform.Error(w, 409, "A secret with this name exists")
		return
	}
	m.audit(r, a.Tenant, "tenancy.secret.create", "secret/"+in.Name, nil, nil)
	platform.JSON(w, 201, map[string]string{"id": id})
}

// ownSecret reads the name of one of tenant t's secrets.
func (m *Module) ownSecret(ctx context.Context, t tenant.ID, id string) (name, sealed string, err error) {
	err = m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT name,value FROM tenant_secrets WHERE id::text=$1 AND tenant_id=$2`, id, int64(t)).Scan(&name, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errSecretNotFound
	}
	return name, sealed, err
}

func secretError(w http.ResponseWriter, err error) {
	if errors.Is(err, errSecretNotFound) {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.Error(w, 500, "Could not load the secret")
}

// UpdateSecret changes a secret's purpose or value. Its name stays, because
// Stacks refer to it.
func (m *Module) UpdateSecret(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	var in SecretInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	name, _, err := m.ownSecret(r.Context(), a.Tenant, id)
	if err != nil {
		secretError(w, err)
		return
	}
	in.Name = name
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	sealed := ""
	if in.Value != "" {
		if m.SealFor == nil {
			platform.Error(w, 503, "Secrets are unavailable")
			return
		}
		var err error
		if sealed, err = m.SealFor(r.Context(), a.Tenant, tenantSecretSeal, id, in.Value); err != nil {
			platform.Error(w, 500, "Could not save the secret")
			return
		}
	}
	tag, err := m.DB.Exec(tenant.AsPlatform(r.Context()), `UPDATE tenant_secrets SET purpose=$3,value=CASE WHEN $4='' THEN value ELSE $4 END,
 changed_at=CASE WHEN $4='' THEN changed_at ELSE now() END,changed_by=$5,version=version+1 WHERE id::text=$1 AND tenant_id=$2 AND version=$6`, id, int64(a.Tenant), in.Purpose, sealed, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the secret")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This secret changed since you opened it. Reload it and try again.")
		return
	}
	m.audit(r, a.Tenant, "tenancy.secret.update", "secret/"+name, nil, map[string]any{"valueChanged": sealed != ""})
	platform.JSON(w, 200, map[string]string{"id": id})
}

// DeleteSecret deletes a secret no Stack uses, with its name typed.
func (m *Module) DeleteSecret(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	in, ok := decodeRemove(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	name, _, err := m.ownSecret(r.Context(), a.Tenant, id)
	if err != nil {
		secretError(w, err)
		return
	}
	if in.Confirm != name {
		platform.Error(w, 400, "Type the secret's name to confirm")
		return
	}
	uses, err := m.secretUses(r.Context(), a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not check what uses the secret")
		return
	}
	if list := uses[name]; len(list) > 0 {
		platform.Error(w, 409, "Still used by the Stack "+strings.Join(list[:min(len(list), 5)], ", ")+". Remove it there first.")
		return
	}
	if _, err = m.DB.Exec(tenant.AsPlatform(r.Context()), `DELETE FROM tenant_secrets WHERE id::text=$1 AND tenant_id=$2`, id, int64(a.Tenant)); err != nil {
		platform.Error(w, 500, "Could not delete the secret")
		return
	}
	m.audit(r, a.Tenant, "tenancy.secret.delete", "secret/"+name, nil, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// RevealSecret shows a value to a Tenant Admin with a recent sign-in and a
// reason. The audit entry is written before the value is opened. With the
// second approver on it only records the question.
func (m *Module) RevealSecret(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	u := platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("tenant-secret-reveal:"+u.ID) {
		platform.Error(w, 429, "Too many reveals. Try again in a minute.")
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, ok := secretReason(w, in.Reason)
	if !ok {
		return
	}
	id := r.PathValue("id")
	name, sealed, err := m.ownSecret(r.Context(), a.Tenant, id)
	if err != nil {
		secretError(w, err)
		return
	}
	if !m.stepUpSecret(w, r) {
		return
	}
	second, err := m.secretApprover(r.Context(), a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	if second {
		if _, err := m.DB.Exec(tenant.AsPlatform(r.Context()), `INSERT INTO tenant_secret_requests(id,tenant_id,secret_id,user_id,username,reason,state,open_until) VALUES($1,$2,$3::uuid,$4,$5,$6,'waiting',$7)`,
			platform.ID(), int64(a.Tenant), id, u.ID, u.Username, reason, time.Now().Add(secretRequestWait)); err != nil {
			platform.Error(w, 500, "Could not ask for approval")
			return
		}
		m.audit(r, a.Tenant, "tenancy.secret.reveal.request", "secret/"+name, nil, map[string]any{"reason": reason})
		platform.JSON(w, 202, SecretReveal{State: "waiting", HideSeconds: tenantSecretHidden})
		return
	}
	m.showSecret(w, r, a.Tenant, id, name, sealed, map[string]any{"reason": reason})
}

func (m *Module) showSecret(w http.ResponseWriter, r *http.Request, t tenant.ID, id, name, sealed string, details map[string]any) {
	e := platform.Entry(r, "tenancy.secret.reveal", "secret/"+name, "success", details)
	e.Category = "change"
	if err := both(tenant.AsPlatform(r.Context()), m.DB, t, e); err != nil {
		platform.Error(w, 500, "Could not record the reveal")
		return
	}
	value, err := m.openSecret(r.Context(), t, id, sealed)
	if err != nil {
		platform.Error(w, 500, "Could not read the secret")
		return
	}
	platform.JSON(w, 200, SecretReveal{State: "revealed", Value: value, HideSeconds: tenantSecretHidden})
}

func (m *Module) openSecret(ctx context.Context, t tenant.ID, id, sealed string) (string, error) {
	// A value that is not bound to a row was not written here.
	if m.OpenFor == nil || !strings.HasPrefix(sealed, "v2:") {
		return "", errors.New("Secrets are unavailable")
	}
	return m.OpenFor(ctx, t, tenantSecretSeal, id, sealed)
}

func secretReason(w http.ResponseWriter, text string) (string, bool) {
	reason := strings.TrimSpace(text)
	if len(reason) < 5 || len(reason) > 500 || strings.ContainsRune(reason, 0) {
		platform.Error(w, 400, "Give a reason of 5 to 500 characters")
		return "", false
	}
	return reason, true
}

var errAsked = errors.New("Another Admin was already asked about this. Wait for the answer.")

// SaveSecretSettings turns the second approver on or off. It constrains
// whoever turns it off, so that needs a reason and another Owner or Admin
// to agree. With nobody else to ask it is done directly, and every Owner
// and Admin is told.
func (m *Module) SaveSecretSettings(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	var in SecretSettingsInput
	if !platform.Decode(w, r, &in) || !m.stepUpSecret(w, r) {
		return
	}
	ctx, u := tenant.AsPlatform(r.Context()), platform.CurrentUser(r)
	on, err := m.secretApprover(ctx, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	reason := ""
	if on && !in.SecondApprover {
		if reason, ok = secretReason(w, in.Reason); !ok {
			return
		}
	}
	waits := false
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if reason != "" {
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenant_members x JOIN users u ON u.id=x.user_id WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role IN ('owner','admin') AND u.kind='person' AND u.status='active' AND u.id::text<>$2)`,
				int64(a.Tenant), u.ID).Scan(&waits); err != nil {
				return err
			}
		}
		if waits {
			if _, err := tx.Exec(ctx, `UPDATE tenant_secret_requests SET state='rejected' WHERE tenant_id=$1 AND secret_id IS NULL AND state='waiting' AND open_until<=now()`, int64(a.Tenant)); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `INSERT INTO tenant_secret_requests(id,tenant_id,user_id,username,reason,state,open_until) VALUES($1,$2,$3,$4,$5,'waiting',$6) ON CONFLICT DO NOTHING`,
				platform.ID(), int64(a.Tenant), u.ID, u.Username, reason, time.Now().Add(secretRequestWait))
			if err == nil && tag.RowsAffected() != 1 {
				err = errAsked
			}
			return err
		}
		if reason == "" && !in.SecondApprover {
			// It was off when read; somebody may have turned it on since.
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_secret_settings(tenant_id,second_approver) VALUES($1,$2) ON CONFLICT(tenant_id) DO UPDATE SET second_approver=EXCLUDED.second_approver`, int64(a.Tenant), in.SecondApprover); err != nil {
			return err
		}
		if reason == "" {
			return nil
		}
		return tellSecretAdmins(ctx, tx, a.Tenant, u.Username+" turned it off without an approval, because there is no other active Owner or Admin. Reason: "+reason)
	})
	if errors.Is(err, errAsked) {
		platform.Error(w, 409, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	details := map[string]any{"secondApprover": in.SecondApprover}
	if reason != "" {
		details["reason"] = reason
	}
	if waits {
		m.audit(r, a.Tenant, "tenancy.secret.settings.request", "secrets", nil, details)
		platform.JSON(w, 202, SecretSettings{SecondApprover: true, Waiting: true})
		return
	}
	m.audit(r, a.Tenant, "tenancy.secret.settings", "secrets", nil, details)
	if on, err = m.secretApprover(ctx, a.Tenant); err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, SecretSettings{SecondApprover: on})
}

// tellSecretAdmins puts a notice in the inbox of the tenant's Owners and
// Admins. One whose account is not active finds it on coming back.
func tellSecretAdmins(ctx context.Context, tx pgx.Tx, t tenant.ID, body string) error {
	_, err := tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id)
 SELECT x.user_id,0,'event','Reveals no longer need a second Admin',$2,'/tenant/secrets','warning','Secrets',$1 FROM tenant_members x JOIN users u ON u.id=x.user_id
 WHERE x.tenant_id=$1 AND x.removed_at IS NULL AND x.role IN ('owner','admin') AND u.kind='person' AND u.status<>'deleted'`, int64(t), body)
	return err
}

// answerSecretSettings approves or rejects turning the second approver off.
func (m *Module) answerSecretSettings(w http.ResponseWriter, r *http.Request, t tenant.ID, request, username, reason, action string) {
	ctx, u := tenant.AsPlatform(r.Context()), platform.CurrentUser(r)
	state := map[string]string{"approve": "done", "reject": "rejected"}[action]
	if state == "" {
		platform.Error(w, 409, "There is nothing to open")
		return
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tenant_secret_requests SET state=$3,approver=$4,open_until=now() WHERE id::text=$1 AND tenant_id=$2 AND secret_id IS NULL AND state='waiting' AND open_until>now() AND user_id<>$5`,
			request, int64(t), state, u.Username, u.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return pgx.ErrNoRows
		}
		if state != "done" {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE tenant_secret_settings SET second_approver=false WHERE tenant_id=$1`, int64(t)); err != nil {
			return err
		}
		return tellSecretAdmins(ctx, tx, t, username+" turned it off, approved by "+u.Username+". Reason: "+reason)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "This request was answered or has expired. Ask again.")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the answer")
		return
	}
	m.audit(r, t, "tenancy.secret.settings."+action, "secrets", nil, map[string]any{"askedBy": username, "reason": reason})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// AnswerSecretRequest approves or rejects another Admin's request, or opens
// the caller's own approved one, once.
func (m *Module) AnswerSecretRequest(w http.ResponseWriter, r *http.Request) {
	a, ok := m.secretAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	action, request := r.PathValue("action"), r.PathValue("id")
	if !slices.Contains([]string{"approve", "reject", "open"}, action) {
		platform.Error(w, 404, "Not found")
		return
	}
	u, ctx := platform.CurrentUser(r), tenant.AsPlatform(r.Context())
	var secret, asker, username, reason, approver, name, sealed string
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(q.secret_id::text,''),q.user_id,q.username,q.reason,q.approver,COALESCE(s.name,''),COALESCE(s.value,'') FROM tenant_secret_requests q LEFT JOIN tenant_secrets s ON s.id=q.secret_id AND s.tenant_id=q.tenant_id WHERE q.id::text=$1 AND q.tenant_id=$2`,
		request, int64(a.Tenant)).Scan(&secret, &asker, &username, &reason, &approver, &name, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Request not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the request")
		return
	}
	if (action == "open") != (asker == u.ID) {
		platform.Error(w, 403, "The person who asks cannot answer, and only they can open the value")
		return
	}
	if !m.stepUpSecret(w, r) {
		return
	}
	if secret == "" {
		m.answerSecretSettings(w, r, a.Tenant, request, username, reason, action)
		return
	}
	from, to, until := "waiting", "rejected", time.Now()
	switch action {
	case "approve":
		to, until = "approved", time.Now().Add(secretRequestOpen)
	case "open":
		from, to = "approved", "done"
	}
	tag, err := m.DB.Exec(ctx, `UPDATE tenant_secret_requests SET state=$3,open_until=$4,approver=CASE WHEN $3='done' THEN approver ELSE $5 END WHERE id::text=$1 AND tenant_id=$2 AND state=$6 AND open_until>now()`,
		request, int64(a.Tenant), to, until, u.Username, from)
	if err != nil {
		platform.Error(w, 500, "Could not save the answer")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "This request was answered or has expired. Ask again.")
		return
	}
	if action == "open" {
		m.showSecret(w, r, a.Tenant, secret, name, sealed, map[string]any{"reason": reason, "approver": approver})
		return
	}
	m.audit(r, a.Tenant, "tenancy.secret.reveal."+action, "secret/"+name, nil, map[string]any{"askedBy": username, "reason": reason})
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// withSecrets puts the tenant's secrets into a Stack's Compose file for one
// deployment. hide removes their values from text Compose or a server
// answered with.
func (m *Module) withSecrets(ctx context.Context, t tenant.ID, definition string) (expanded string, hide func(string) string, err error) {
	values, ids := []string{}, []string{}
	expanded, _, err = workload.ExpandSecrets(definition, func(name string) (string, error) {
		var id, sealed string
		err := m.DB.QueryRow(tenant.AsPlatform(ctx), `SELECT id::text,value FROM tenant_secrets WHERE tenant_id=$1 AND name=$2`, int64(t), name).Scan(&id, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", &secretMissing{name}
		}
		if err == nil {
			sealed, err = m.openSecret(ctx, t, id, sealed)
		}
		if err != nil {
			return "", errors.New("The secret " + name + " could not be read")
		}
		values, ids = append(values, sealed), append(ids, id)
		return sealed, nil
	})
	if err != nil {
		return "", nil, err
	}
	if len(ids) > 0 {
		_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `UPDATE tenant_secrets SET used_at=now() WHERE tenant_id=$1 AND id::text=ANY($2)`, int64(t), ids)
	}
	return expanded, func(s string) string { return platform.HideSecrets(s, values...) }, nil
}

// secretMissing is a Stack naming a secret the tenant does not have.
type secretMissing struct{ name string }

func (e *secretMissing) Error() string { return "There is no secret named " + e.name }

// hiddenError is an error whose text has the tenant's secrets removed. It
// still counts as what it wraps.
type hiddenError struct {
	err  error
	text string
}

func (e *hiddenError) Error() string { return e.text }
func (e *hiddenError) Unwrap() error { return e.err }

// readyStack is a Stack's Compose file with the tenant's secrets in it,
// checked, for one deployment. Only deploy may be given definition.
type readyStack struct {
	definition string
	need       workload.Footprint
	hide       func(string) string
}

// ready puts the secrets in a Stack's file and checks the result, so that
// what the policy accepted is what runs.
func (m *Module) ready(ctx context.Context, t tenant.ID, definition string) (readyStack, error) {
	var s readyStack
	var err error
	if s.definition, s.hide, err = m.withSecrets(ctx, t, definition); err != nil {
		return s, err
	}
	if s.need, err = prepareStack(t, s.definition); err != nil {
		return s, s.hidden(err)
	}
	return s, nil
}

func (s readyStack) hidden(err error) error {
	if err == nil {
		return nil
	}
	return &hiddenError{err, s.hide(err.Error())}
}

// deployReady runs a ready Stack; neither its output nor its error holds a
// secret.
func (m *Module) deployReady(ctx context.Context, t tenant.ID, server, name string, s readyStack) (string, error) {
	out, err := m.deploy(ctx, t, server, name, s.definition)
	return s.hide(out), s.hidden(err)
}
