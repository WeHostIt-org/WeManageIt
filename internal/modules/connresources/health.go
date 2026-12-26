package connresources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/awssig"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
)

// What Core can do with each secrets backend, and how each one is: Core
// asks every few minutes, keeps the last answer for the page and raises an
// alert when a backend is sealed, does not answer, refuses Core's sign-in,
// or when Core's own token there ends soon (docs/SECRETS.md "Secrets
// backends").

// schemaBackendUse is what secrets backends do beyond reading: their
// health, the short-lived accounts they lend and the transit key that
// wraps workspace keys.
const schemaBackendUse = `
ALTER TABLE secret_backends ADD COLUMN transit_key text NOT NULL DEFAULT '',ADD COLUMN health jsonb NOT NULL DEFAULT '{}';
CREATE TABLE secret_leases(id uuid PRIMARY KEY,backend_id uuid NOT NULL REFERENCES secret_backends(id) ON DELETE CASCADE,workspace_id uuid NOT NULL,
 resource_id text NOT NULL,resource_name text NOT NULL,job_id text NOT NULL DEFAULT '',role text NOT NULL,account text NOT NULL,
 state text NOT NULL CHECK(state IN ('active','revoked','expired')),lifetime integer NOT NULL,renewable boolean NOT NULL,renewals integer NOT NULL DEFAULT 0,
 issued_at timestamptz NOT NULL DEFAULT now(),expires_at timestamptz NOT NULL,ended_at timestamptz,error text NOT NULL DEFAULT '');
CREATE INDEX secret_leases_active ON secret_leases(resource_id,job_id) WHERE state='active';
INSERT INTO module_migrations VALUES('connresources',6);`

// Capabilities are what Core can do with a kind of backend.
type Capabilities struct {
	// Read: references resolve from it.
	Read bool `json:"read"`
	// Write: Core creates, changes and deletes secrets there.
	Write bool `json:"write"`
	// Rotate: Core makes a new value and saves it there.
	Rotate bool `json:"rotate"`
	// Dynamic: it lends short-lived database accounts.
	Dynamic bool `json:"dynamic"`
	// Transit: it wraps workspace encryption keys.
	Transit bool `json:"transit"`
}

func capabilities(kind string) Capabilities {
	switch kind {
	case "openbao", "vault":
		return Capabilities{Read: true, Write: true, Rotate: true, Dynamic: true, Transit: true}
	case "azure", "aws":
		return Capabilities{Read: true, Write: true, Rotate: true}
	}
	return Capabilities{}
}

// BackendHealth is what the last check found.
type BackendHealth struct {
	// State is ok, sealed, unreachable, refused, or unchecked when Core
	// would have to sign in without TLS; empty before the first check.
	State string `json:"state"`
	// Message says why it is not ok, never with a credential.
	Message string `json:"message"`
	// ServerVersion is the server's own, where it tells.
	ServerVersion string `json:"serverVersion"`
	// TokenExpiresAt is when Core's own token there ends; empty for
	// AppRole, which gets a new one each time, and tokens without an end.
	TokenExpiresAt *time.Time `json:"tokenExpiresAt"`
	CheckedAt      *time.Time `json:"checkedAt"`
	// Failures counts the checks in a row that did not find it ok.
	Failures int `json:"failures"`
}

const notSecure = "Its address is not https, so Core does not check its sign-in there, and only reads from it"

// own requires an administrator in their own right: not an AI client, a
// delegated administrator or a role raised for one request.
func own(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	if !platforms(w, r) {
		return false
	}
	_, ai := platform.AIPrincipalFrom(ctx)
	d, raised := platform.DelegationFrom(ctx)
	if workspaces.Caller(ctx).Role != "admin" || workspaces.Delegated(ctx) || ai || raised && d.Role != "admin" || platform.RaisedWithoutGrant(ctx) {
		platform.Error(w, 403, "Administrators manage secret backends")
		return false
	}
	return true
}

// platforms refuses a tenant's people: secrets backends are the platform's.
func platforms(w http.ResponseWriter, r *http.Request) bool {
	if tenant.Of(r.Context()) != tenant.Platform {
		platform.Error(w, 403, "Secret backends belong to the platform")
		return false
	}
	return true
}

func (m *Module) recent(w http.ResponseWriter, r *http.Request) bool {
	if m.StepUp == nil {
		platform.Error(w, 503, "Sign-in confirmation is unavailable")
		return false
	}
	return m.StepUp(w, r)
}

// openBackend is a client for an OpenBao or Vault backend, by ID or name.
func (m *Module) openBackend(ctx context.Context, which string) (*secretref.Client, BackendConfig, string, error) {
	var id, name, kind, sealed, managed string
	var raw []byte
	var version int
	var c BackendConfig
	if err := m.DB.QueryRow(ctx, `SELECT id::text,name,kind,config,secret,managed,version FROM secret_backends WHERE id::text=$1 OR name=$1`, which).
		Scan(&id, &name, &kind, &raw, &sealed, &managed, &version); err != nil {
		return nil, c, "", errors.New("There is no such secret backend")
	}
	if kind != "openbao" && kind != "vault" {
		return nil, c, id, fmt.Errorf("Secret backend %s is not an OpenBao or Vault server", name)
	}
	_ = json.Unmarshal(raw, &c)
	credential, err := m.Vault.Open(sealed)
	if err != nil {
		return nil, c, id, fmt.Errorf("Could not decrypt the credentials of backend %s", name)
	}
	client, err := secretref.NewClient(secretref.Backend{ID: id, Name: name, Address: c.Address, Namespace: c.Namespace, RoleID: c.RoleID, CACert: c.CACert,
		Credential: credential, Managed: managed, Version: version}, m.BackendClient)
	return client, c, id, err
}

// Health checks one backend.
func (m *Module) health(ctx context.Context, id, kind string) BackendHealth {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	now := time.Now()
	out := BackendHealth{State: "ok", CheckedAt: &now}
	if kind == "openbao" || kind == "vault" {
		c, _, _, err := m.openBackend(ctx, id)
		if err != nil {
			out.State, out.Message = "refused", err.Error()
			return out
		}
		h, err := c.Health(ctx)
		if err != nil {
			out.State, out.Message = "unreachable", err.Error()
			return out
		}
		out.ServerVersion = clip(h.Version, 40)
		switch {
		case !h.Initialized:
			out.State, out.Message = "sealed", "It is not initialised yet"
			return out
		case h.Sealed:
			out.State, out.Message = "sealed", "Unseal it. Nothing can read from it until then."
			return out
		}
		if c.Secure() != nil {
			out.State, out.Message = "unchecked", notSecure
			return out
		}
		token, err := c.LookupToken(ctx)
		if err == nil && c.B.RoleID == "" && token.Renewable && !token.Forever && token.Left < token.Lifetime/2 && c.RenewToken(ctx) == nil {
			token, err = c.LookupToken(ctx)
		}
		if err != nil {
			out.State, out.Message = "refused", err.Error()
			return out
		}
		if c.B.RoleID == "" && !token.Forever {
			at := now.Add(token.Left)
			out.TokenExpiresAt = &at
		}
		return out
	}
	var raw []byte
	var sealed, credential string
	var c BackendConfig
	err := m.DB.QueryRow(ctx, `SELECT config,secret FROM secret_backends WHERE id::text=$1`, id).Scan(&raw, &sealed)
	if err == nil {
		credential, err = m.Vault.Open(sealed)
	}
	if err != nil {
		out.State, out.Message = "refused", "Could not decrypt its credentials"
		return out
	}
	_ = json.Unmarshal(raw, &c)
	client := m.cloud("", kind, c, credential)
	if err = reason(client.Secure()); err != nil {
		out.State, out.Message = "refused", err.Error()
		return out
	}
	if kind == secretref.Azure {
		err = reason(client.SignIn(ctx))
	} else {
		err = m.awsCheck(ctx, c, credential)
	}
	if err != nil {
		out.State, out.Message = "refused", err.Error()
		if strings.Contains(err.Error(), "could not reach") {
			out.State = "unreachable"
		}
	}
	return out
}

// awsCheck signs a request that needs no particular permission: an answer
// that only says the action is not allowed proves the key works.
func (m *Module) awsCheck(ctx context.Context, c BackendConfig, credential string) error {
	endpoint := strings.TrimRight(c.Endpoint, "/")
	if endpoint == "" {
		endpoint = "https://secretsmanager." + c.Region + ".amazonaws.com"
	}
	body := []byte(`{"MaxResults":1}`)
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint+"/", strings.NewReader(string(body)))
	if err != nil {
		return errors.New("the endpoint is not valid")
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "secretsmanager.ListSecrets")
	awssig.Sign(req, body, c.AccessKeyID, credential, c.Region, "secretsmanager", time.Now())
	res, err := m.cloud("", secretref.AWS, c, credential).HTTP.Do(req)
	if err != nil {
		if why := secretref.Blocked(err); why != "" {
			return errors.New(req.URL.Host + " " + why)
		}
		return fmt.Errorf("could not reach %s", req.URL.Host)
	}
	defer res.Body.Close()
	var answer struct {
		Type string `json:"__type"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&answer)
	switch {
	case res.StatusCode < 300 || strings.Contains(answer.Type, "AccessDenied"):
		return nil
	case res.StatusCode >= 500:
		return fmt.Errorf("could not reach %s: it answered HTTP %d", req.URL.Host, res.StatusCode)
	}
	return fmt.Errorf("%s refused the access key", req.URL.Host)
}

// CheckBackends asks every backend how it is, and raises and resolves
// alerts. tokenDays is how early a token's end is told.
func (m *Module) CheckBackends(ctx context.Context, tokenDays int) error {
	ctx = tenant.AsPlatform(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,managed<>'',health FROM secret_backends ORDER BY name`)
	if err != nil {
		return err
	}
	type row struct {
		id, name, kind string
		managed        bool
		health         []byte
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.id, &x.name, &x.kind, &x.managed, &x.health)
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		var before BackendHealth
		_ = json.Unmarshal(x.health, &before)
		h := m.health(ctx, x.id, x.kind)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fine := h.State == "ok" || h.State == "unchecked"
		if !fine {
			h.Failures = before.Failures + 1
		}
		raw, _ := json.Marshal(h)
		if _, err = m.DB.Exec(ctx, `UPDATE secret_backends SET health=$2 WHERE id::text=$1`, x.id, raw); err != nil {
			return err
		}
		if m.Alert == nil {
			continue
		}
		// One answer that fails can be a restart. The OpenBao add-on has
		// its own alert for being sealed or not answering.
		title := map[string]string{"sealed": "is sealed", "unreachable": "does not answer", "refused": "refuses Core's sign-in"}[h.State]
		own := x.managed && h.State != "refused"
		if err = m.Alert(ctx, !fine && !own && (h.Failures > 1 || h.State != "unreachable"), "secret_backend:"+x.id, x.id, x.name, "critical",
			"Secrets backend "+x.name+" "+title, h.Message+" What reads secrets from it fails until then."); err != nil {
			return err
		}
		if !fine {
			continue
		}
		soon := h.TokenExpiresAt != nil && time.Until(*h.TokenExpiresAt) < time.Duration(tokenDays)*24*time.Hour
		text := ""
		if soon {
			text = "Core's token there ends on " + h.TokenExpiresAt.UTC().Format("2 January 2006, 15:04 UTC") + ". Save a new one under Shared Configuration, Secret Backends."
		}
		if err = m.Alert(ctx, soon, "secret_backend_token:"+x.id, x.id, x.name, "warning", "The token for secrets backend "+x.name+" ends soon", text); err != nil {
			return err
		}
	}
	return nil
}

// forgetBackend closes a deleted backend's alerts.
func (m *Module) forgetBackend(ctx context.Context, id string) {
	if m.Alert == nil {
		return
	}
	for _, k := range []string{"secret_backend:", "secret_backend_token:", "secret_backend_lease:"} {
		_ = m.Alert(ctx, false, k+id, id, "", "", "", "The backend was removed")
	}
}

// checkNow checks every backend at once, for the page.
func (m *Module) checkNow(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	if err := m.CheckBackends(r.Context(), m.tokenDays(r.Context())); err != nil {
		platform.Error(w, 500, "Could not check the backends")
		return
	}
	platform.Audit(m.DB, r, "secret.backend.check", "all", "success")
	m.listBackends(w, r)
}

func (m *Module) tokenDays(ctx context.Context) int {
	if m.HealthSettings != nil {
		_, days, _ := m.HealthSettings(ctx)
		return days
	}
	return 7
}

// Run keeps leases and the backends' health current on the leading Core.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := m.TendLeases(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("Secret backends: leases could not be checked", "error", err)
		}
		every, days := 5, 7
		if m.HealthSettings != nil {
			every, days, _ = m.HealthSettings(ctx)
		}
		if time.Since(last) < time.Duration(every)*time.Minute {
			continue
		}
		last = time.Now()
		if err := m.CheckBackends(ctx, days); err != nil && ctx.Err() == nil {
			slog.Warn("Secret backends: their health could not be checked", "error", err)
		}
	}
}

// inUse says why a backend cannot be removed or pointed elsewhere.
func (m *Module) inUse(ctx context.Context, id string) (string, error) {
	var wrapped, leased bool
	err := m.DB.QueryRow(ctx, `SELECT transit_key<>'' OR EXISTS(SELECT 1 FROM workspace_keys WHERE key LIKE $2),EXISTS(SELECT 1 FROM secret_leases WHERE backend_id::text=$1 AND state IN ('active','pending'))
 FROM secret_backends WHERE id::text=$1`, id, transitPrefix+id+":%").Scan(&wrapped, &leased)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return "", nil
	case err != nil:
		return "", err
	case wrapped:
		return "This backend wraps workspace keys. Stop wrapping them first, or no Credential can be opened.", nil
	case leased:
		return "This backend has lent database accounts that still run. Revoke them first.", nil
	}
	return "", nil
}

// checkRoles checks the database roles workspaces may borrow accounts of.
func checkRoles(kind string, roles []string) ([]string, error) {
	out := []string{}
	for _, r := range roles {
		if r = strings.Trim(strings.TrimSpace(r), "/"); r == "" {
			continue
		}
		if !roleRe.MatchString(r) {
			return nil, errors.New("Name database roles as <mount>/<role>, such as database/app")
		}
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	if len(out) > 100 {
		return nil, errors.New("Name at most 100 database roles")
	}
	if len(out) > 0 && !capabilities(kind).Dynamic {
		return nil, errors.New("Only OpenBao and Vault lend database accounts")
	}
	return out, nil
}
