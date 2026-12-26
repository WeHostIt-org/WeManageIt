package connresources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/awssig"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/secretref"
)

// External secret backends: HashiCorp Vault (KV version 2), Azure Key
// Vault and AWS Secrets Manager. Administrators configure them, with
// their credentials sealed, and name the workspaces whose resources may
// read from them. A resource field refers to a secret as
// $secret:<backend>/<key>; the value is fetched for each run that uses
// the resource, never stored, and hidden in the run's output. Reads fail
// closed: an unreachable backend fails the run with its name.

const schemaBackends = `
CREATE TABLE secret_backends(id uuid PRIMARY KEY,name text NOT NULL UNIQUE,kind text NOT NULL CHECK(kind IN ('vault','azure','aws')),
 config jsonb NOT NULL DEFAULT '{}',secret text NOT NULL DEFAULT '',workspaces uuid[] NOT NULL DEFAULT '{}',version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
INSERT INTO module_migrations VALUES('connresources',2);`

// schemaOpenBao (version 3) adds OpenBao, the default backend that bao://
// references read, the OpenBao add-on's managed backend (its
// installation) and per-workspace path prefixes.
const schemaOpenBao = `
ALTER TABLE secret_backends DROP CONSTRAINT IF EXISTS secret_backends_kind_check;
ALTER TABLE secret_backends ADD CONSTRAINT secret_backends_kind_check CHECK(kind IN ('openbao','vault','azure','aws'));
ALTER TABLE secret_backends ADD COLUMN is_default boolean NOT NULL DEFAULT false,ADD COLUMN managed text NOT NULL DEFAULT '',
 ADD COLUMN prefixes jsonb NOT NULL DEFAULT '{}';
CREATE UNIQUE INDEX secret_backends_default ON secret_backends((true)) WHERE is_default;
INSERT INTO module_migrations VALUES('connresources',3);`

// BackendKinds are the supported backends.
var BackendKinds = []string{"openbao", "vault", "azure", "aws"}

// BackendConfig is a backend's settings; which apply depends on its kind.
// Credentials are not part of it: they are in BackendInput.Secret and
// never returned.
type BackendConfig struct {
	// Vault: the server address, an optional namespace, the KV version 2
	// mount (default "secret"), and AppRole's role ID when the secret is
	// an AppRole secret ID rather than a token.
	Address   string `json:"address,omitempty"`
	Namespace string `json:"namespace,omitempty"`
	Mount     string `json:"mount,omitempty"`
	RoleID    string `json:"roleId,omitempty"`
	// CACert (OpenBao and Vault), when set, is the only authority trusted
	// for the address, such as a private CA or the add-on's certificate.
	CACert string `json:"caCert,omitempty"`
	// Azure Key Vault: the vault URL, the tenant and the client (the
	// secret is the client secret); AuthorityHost overrides
	// https://login.microsoftonline.com for sovereign clouds.
	VaultURL      string `json:"vaultUrl,omitempty"`
	TenantID      string `json:"tenantId,omitempty"`
	ClientID      string `json:"clientId,omitempty"`
	AuthorityHost string `json:"authorityHost,omitempty"`
	// AWS Secrets Manager: the region, the access key ID (the secret is
	// the secret access key) and an optional endpoint, such as LocalStack.
	Region      string `json:"region,omitempty"`
	AccessKeyID string `json:"accessKeyId,omitempty"`
	Endpoint    string `json:"endpoint,omitempty"`
	// DynamicRoles (OpenBao and Vault) are the database roles, as
	// <mount>/<role>, whose short-lived accounts the backend's workspaces
	// may borrow.
	DynamicRoles []string `json:"dynamicRoles,omitempty"`
}

// Backend is an external secret backend as administrators read it.
type Backend struct {
	ID     string        `json:"id"`
	Name   string        `json:"name"`
	Kind   string        `json:"kind"`
	Config BackendConfig `json:"config"`
	// HasSecret reports whether credentials are stored.
	HasSecret bool `json:"hasSecret"`
	// Workspaces may refer to the backend from their resources; empty
	// means only administrators' resources may.
	Workspaces []string `json:"workspaces"`
	// Prefixes limit, per workspace ID, the bao:// references the
	// workspace may read to a <mount>/<path> prefix; none means any.
	Prefixes map[string]string `json:"prefixes"`
	// Default marks the OpenBao or Vault backend bao:// references read.
	Default bool `json:"default"`
	// Managed is set for the OpenBao add-on's backend, which Core created
	// and keeps: only its workspaces, prefixes and default can change.
	Managed bool `json:"managed"`
	// Capabilities are what Core can do with this kind of backend.
	Capabilities Capabilities `json:"capabilities"`
	// TransitKey wraps workspace keys, as <mount>/<key>; empty for none.
	TransitKey string        `json:"transitKey"`
	Health     BackendHealth `json:"health"`
	Version    int           `json:"version"`
	UpdatedAt  time.Time     `json:"updatedAt"`
	UpdatedBy  string        `json:"updatedBy"`
}

// BackendInput creates or updates a backend. Secret left empty keeps the
// stored credentials.
type BackendInput struct {
	Name       string            `json:"name"`
	Kind       string            `json:"kind"`
	Config     BackendConfig     `json:"config"`
	Secret     string            `json:"secret"`
	Workspaces []string          `json:"workspaces"`
	Prefixes   map[string]string `json:"prefixes"`
	Default    bool              `json:"default"`
	Version    int               `json:"version"`
}

// BackendTest reads one key to check a backend, without returning it.
type BackendTest struct {
	Key string `json:"key"`
}

const secretPrefix = "$secret:"

var backendName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

const backendColumns = `id::text,name,kind,config,secret<>'',workspaces::text[],prefixes,is_default,managed<>'',version,updated_at,updated_by,transit_key,health`

func scanBackend(row pgx.Row) (Backend, error) {
	var b Backend
	var raw, prefixes, health []byte
	err := row.Scan(&b.ID, &b.Name, &b.Kind, &raw, &b.HasSecret, &b.Workspaces, &prefixes, &b.Default, &b.Managed, &b.Version, &b.UpdatedAt, &b.UpdatedBy, &b.TransitKey, &health)
	if err == nil {
		err = json.Unmarshal(raw, &b.Config)
	}
	if err == nil {
		err = json.Unmarshal(prefixes, &b.Prefixes)
	}
	_ = json.Unmarshal(health, &b.Health)
	b.Capabilities = capabilities(b.Kind)
	if b.Workspaces == nil {
		b.Workspaces = []string{}
	}
	if b.Prefixes == nil {
		b.Prefixes = map[string]string{}
	}
	return b, err
}

var prefixRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}(/[A-Za-z0-9_.@+=-]{1,128})*$`)

// administrator answers for instance administrators acting as themselves.
func administrator(w http.ResponseWriter, r *http.Request) bool {
	if workspaces.Caller(r.Context()).Role != "admin" || workspaces.Delegated(r.Context()) {
		platform.Error(w, 403, "Administrators manage secret backends")
		return false
	}
	return platforms(w, r)
}

func (m *Module) listBackends(w http.ResponseWriter, r *http.Request) {
	if !administrator(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+backendColumns+` FROM secret_backends ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load secret backends")
		return
	}
	defer rows.Close()
	out := []Backend{}
	for rows.Next() {
		b, err := scanBackend(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read secret backends")
			return
		}
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

func checkURL(name, raw string, required bool) error {
	if raw == "" && !required {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("%s must be an http or https address", name)
	}
	return nil
}

func (in *BackendInput) check() error {
	c := &in.Config
	if in.Default && in.Kind != "vault" && in.Kind != "openbao" {
		return errors.New("Only an OpenBao or Vault backend can be the default for bao:// references")
	}
	for workspace, prefix := range in.Prefixes {
		if prefix = strings.Trim(prefix, "/"); prefix == "" {
			delete(in.Prefixes, workspace)
			continue
		}
		if !slices.Contains(in.Workspaces, workspace) || !prefixRe.MatchString(prefix) {
			return errors.New("Give path prefixes such as secret/web for workspaces the backend serves")
		}
		in.Prefixes[workspace] = prefix
	}
	roles, err := checkRoles(in.Kind, c.DynamicRoles)
	if err != nil {
		return err
	}
	c.DynamicRoles = roles
	switch in.Kind {
	case "vault", "openbao":
		if c.Mount == "" {
			c.Mount = "secret"
		}
		if err := checkURL("The address", c.Address, true); err != nil {
			return err
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_/-]{1,100}$`).MatchString(c.Mount) {
			return errors.New("Name the KV version 2 mount, such as secret")
		}
		if c.CACert = strings.TrimSpace(c.CACert); c.CACert != "" {
			if _, err := secretref.Pinned(c.CACert); err != nil || len(c.CACert) > 32<<10 {
				return errors.New("Paste the CA certificate in PEM")
			}
		}
	case "azure":
		if err := checkURL("The vault URL", c.VaultURL, true); err != nil {
			return err
		}
		if err := checkURL("The authority host", c.AuthorityHost, false); err != nil {
			return err
		}
		if c.TenantID == "" || c.ClientID == "" {
			return errors.New("Give the tenant ID and the client ID")
		}
	case "aws":
		if !regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d$`).MatchString(c.Region) {
			return errors.New("Give the AWS region, such as eu-west-1")
		}
		if c.AccessKeyID == "" {
			return errors.New("Give the access key ID")
		}
		if err := checkURL("The endpoint", c.Endpoint, false); err != nil {
			return err
		}
	default:
		return errors.New("A backend is openbao, vault, azure or aws")
	}
	return nil
}

func (m *Module) saveBackend(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	var in BackendInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if id != "" {
		// The OpenBao add-on's backend keeps what Core set up: its name,
		// address, AppRole and certificate.
		var managed bool
		var kind, name string
		var raw []byte
		if m.DB.QueryRow(ctx, `SELECT managed<>'',kind,name,config FROM secret_backends WHERE id::text=$1`, id).Scan(&managed, &kind, &name, &raw) == nil {
			roles := in.Config.DynamicRoles
			var before BackendConfig
			_ = json.Unmarshal(raw, &before)
			switch {
			case managed:
				in.Kind, in.Name, in.Secret = kind, name, ""
				in.Config = before
				in.Config.DynamicRoles = roles
			case in.Secret == "" && (in.Kind != kind || sentTo(in.Config) != sentTo(before)):
				// The stored credentials would go to a server they were
				// not given for.
				platform.Error(w, 400, "Give the credentials again when you change where they are sent")
				return
			}
			if in.Kind != kind || strings.TrimSpace(in.Name) != name {
				if why, err := m.named(ctx, kind, name); err != nil || why != "" {
					platform.Error(w, 409, or(why, "Could not check what uses the backend"))
					return
				}
			}
			if in.Kind != kind {
				if why, err := m.inUse(ctx, id); err != nil || why != "" {
					platform.Error(w, 409, or(why, "Could not check what uses the backend"))
					return
				}
			}
		}
	}
	in.Name = strings.TrimSpace(in.Name)
	if !backendName.MatchString(in.Name) {
		platform.Error(w, 400, "Name the backend in lower case: letters, digits and dashes")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if utf8.RuneCountInString(in.Secret) > 16<<10 {
		platform.Error(w, 400, "Keep the credentials under 16 KiB")
		return
	}
	for _, id := range in.Workspaces {
		if !workspaces.Exists(ctx, m.DB, id) {
			platform.Error(w, 400, "Choose existing workspaces")
			return
		}
	}
	if in.Workspaces == nil {
		in.Workspaces = []string{}
	}
	if in.Prefixes == nil {
		in.Prefixes = map[string]string{}
	}
	config, _ := json.Marshal(in.Config)
	prefixes, _ := json.Marshal(in.Prefixes)
	u := workspaces.Caller(ctx)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Could not save the backend")
		return
	}
	defer tx.Rollback(ctx)
	if in.Default {
		// One default: marking this one takes it from the other.
		if _, err = tx.Exec(ctx, `UPDATE secret_backends SET is_default=false WHERE is_default AND id::text<>$1`, id); err != nil {
			platform.Error(w, 500, "Could not save the backend")
			return
		}
	}
	if id == "" {
		if in.Secret == "" {
			platform.Error(w, 400, "Give the backend's credentials")
			return
		}
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO secret_backends(id,name,kind,config,secret,workspaces,prefixes,is_default,updated_by) VALUES($1,$2,$3,$4,$5,$6::uuid[],$7,$8,$9)`,
			id, in.Name, in.Kind, config, m.Vault.Seal(in.Secret), in.Workspaces, prefixes, in.Default, u.Username)
	} else {
		var tag pgconn.CommandTag
		tag, err = tx.Exec(ctx, `UPDATE secret_backends SET name=$2,kind=$3,config=$4,secret=CASE WHEN $5='' THEN secret ELSE $5 END,workspaces=$6::uuid[],
 prefixes=$9,is_default=$10,version=version+1,updated_at=now(),updated_by=$7 WHERE id::text=$1 AND version=$8`,
			id, in.Name, in.Kind, config, sealOrEmpty(m.Vault, in.Secret), in.Workspaces, u.Username, in.Version, prefixes, in.Default)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone changed this backend; reload it")
			return
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		platform.Error(w, 409, "A backend named "+in.Name+" already exists")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the backend")
		return
	}
	platform.Audit(m.DB, r, "secret.backend.save", in.Name, "success")
	b, err := scanBackend(m.DB.QueryRow(ctx, `SELECT `+backendColumns+` FROM secret_backends WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the backend")
		return
	}
	platform.JSON(w, 200, b)
}

// sentTo is where a backend's credentials go.
func sentTo(c BackendConfig) string {
	return strings.Join([]string{c.Address, c.CACert, c.VaultURL, c.AuthorityHost, c.TenantID, c.Endpoint}, "\n")
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

func sealOrEmpty(v *platform.Vault, s string) string {
	if s == "" {
		return ""
	}
	return v.Seal(s)
}

func (m *Module) removeBackend(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	var managed bool
	if m.DB.QueryRow(r.Context(), `SELECT managed<>'' FROM secret_backends WHERE id::text=$1`, r.PathValue("id")).Scan(&managed) == nil && managed {
		platform.Error(w, 409, "This is the OpenBao add-on's backend; uninstall the add-on to remove it")
		return
	}
	if why, err := m.inUse(r.Context(), r.PathValue("id")); err != nil || why != "" {
		platform.Error(w, 409, or(why, "Could not check what uses the backend"))
		return
	}
	var name, kind string
	if m.DB.QueryRow(r.Context(), `SELECT name,kind FROM secret_backends WHERE id::text=$1`, r.PathValue("id")).Scan(&name, &kind) == nil {
		if why, err := m.named(r.Context(), kind, name); err != nil || why != "" {
			platform.Error(w, 409, or(why, "Could not check what uses the backend"))
			return
		}
	}
	if err := m.DB.QueryRow(r.Context(), `DELETE FROM secret_backends WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Backend not found")
		return
	}
	m.forgetBackend(r.Context(), r.PathValue("id"))
	platform.Audit(m.DB, r, "secret.backend.delete", name, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// named says why an Azure or AWS backend has to keep its name: references
// name it. The inventory knows them.
func (m *Module) named(ctx context.Context, kind, name string) (string, error) {
	if kind != secretref.Azure && kind != secretref.AWS {
		return "", nil
	}
	var known bool
	if err := m.DB.QueryRow(ctx, `SELECT to_regclass('secret_inventory') IS NOT NULL`).Scan(&known); err != nil || !known {
		return "", err
	}
	var used string
	err := m.DB.QueryRow(ctx, `SELECT name FROM secret_inventory WHERE reference AND gone_at IS NULL AND starts_with(detail,$1) ORDER BY source<>'shared',name LIMIT 1`, secretref.SchemeOf(kind)+name+"/").Scan(&used)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return "The secret " + used + " is kept in this backend. Move it to Core first, or remove the reference to it.", nil
}

// testBackend reads a key to check the backend's address and credentials;
// it answers whether that worked, never with the value.
func (m *Module) testBackend(w http.ResponseWriter, r *http.Request) {
	if !own(w, r) {
		return
	}
	var in BackendTest
	if !platform.Decode(w, r, &in) {
		return
	}
	var name string
	if err := m.DB.QueryRow(r.Context(), `SELECT name FROM secret_backends WHERE id::text=$1`, r.PathValue("id")).Scan(&name); err != nil {
		platform.Error(w, 404, "Backend not found")
		return
	}
	start := time.Now()
	value, err := m.fetch(r.Context(), name, strings.TrimSpace(in.Key))
	out := TestResult{OK: err == nil, Message: "Read the secret", Milliseconds: time.Since(start).Milliseconds()}
	if err != nil {
		out.Message = err.Error()
	} else if value == "" {
		out.Message = "Read the secret; it is empty"
	}
	outcome := "success"
	if !out.OK {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "secret.backend.test", name, outcome)
	platform.JSON(w, 200, out)
}

// splitSecret reads <backend>/<key> from a $secret: reference.
func splitSecret(ref string) (backend, key string, ok bool) {
	rest, found := strings.CutPrefix(ref, secretPrefix)
	if !found {
		return "", "", false
	}
	backend, key, ok = strings.Cut(rest, "/")
	return backend, key, ok && backendName.MatchString(backend) && key != "" && len(key) <= 512
}

// backendAllowed reports whether a workspace's resources may refer to a
// backend's key: administrators' always, members' when the backend lists the
// workspace and, for Azure and AWS, the key is under its prefix.
func (m *Module) backendAllowed(ctx context.Context, u platform.User, workspace, name, key string) bool {
	var listed []string
	var kind, prefix string
	if m.DB.QueryRow(ctx, `SELECT workspaces::text[],kind,COALESCE(prefixes->>$2,'') FROM secret_backends WHERE name=$1`, name, workspace).Scan(&listed, &kind, &prefix) != nil {
		return false
	}
	if u.Role == "admin" {
		return true
	}
	if prefix = strings.Trim(prefix, "/"); prefix != "" && (kind == secretref.Azure || kind == secretref.AWS) {
		path, _ := field(key, "")
		if !(secretref.Ref{Kind: kind, Path: path}).Under(prefix) {
			return false
		}
	}
	return slices.Contains(listed, workspace)
}

// client is the HTTP client for backends.
func (m *Module) client() *http.Client {
	if m.BackendClient != nil {
		return m.BackendClient
	}
	// No redirects: a credential stays with the server it was given for.
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// fetch reads a key from a backend: for Vault and AWS a JSON field may
// follow '#' (Vault defaults to "value"; AWS returns the whole secret
// string without one).
func (m *Module) fetch(ctx context.Context, name, key string) (string, error) {
	var kind, sealed string
	var raw []byte
	if err := m.DB.QueryRow(ctx, `SELECT kind,config,secret FROM secret_backends WHERE name=$1`, name).Scan(&kind, &raw, &sealed); err != nil {
		return "", fmt.Errorf("There is no secret backend %s", name)
	}
	var c BackendConfig
	_ = json.Unmarshal(raw, &c)
	credential, err := m.Vault.Open(sealed)
	if err != nil {
		return "", fmt.Errorf("Could not decrypt the credentials of backend %s", name)
	}
	if key == "" {
		return "", errors.New("Name the secret to read")
	}
	var value string
	switch kind {
	case "vault", "openbao":
		value, err = m.vault(ctx, c, credential, key)
	case "azure":
		value, err = m.azure(ctx, c, credential, key)
	case "aws":
		value, err = m.aws(ctx, c, credential, key)
	}
	if err != nil {
		return "", fmt.Errorf("Secret backend %s: %w", name, err)
	}
	return value, nil
}

func (m *Module) send(req *http.Request, into any) error { return m.sendVia(m.client(), req, into) }

func (m *Module) sendVia(hc *http.Client, req *http.Request, into any) error {
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach %s", req.URL.Host)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == 404 {
		return errors.New("the secret does not exist")
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s answered HTTP %d", req.URL.Host, res.StatusCode)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("%s answered something that is not JSON", req.URL.Host)
	}
	return nil
}

func field(path string, def string) (string, string) {
	if p, f, ok := strings.Cut(path, "#"); ok {
		return p, f
	}
	return path, def
}

// vault reads a KV version 2 secret with a token, or logs in with AppRole
// (role ID in the configuration, secret ID as the credential).
func (m *Module) vault(ctx context.Context, c BackendConfig, credential, key string) (string, error) {
	hc := m.client()
	if c.CACert != "" && m.BackendClient == nil {
		var err error
		if hc, err = secretref.Pinned(c.CACert); err != nil {
			return "", err
		}
	}
	base := strings.TrimRight(c.Address, "/")
	request := func(method, path string, body []byte, token string) *http.Request {
		req, _ := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
		if token != "" {
			req.Header.Set("X-Vault-Token", token)
		}
		if c.Namespace != "" {
			req.Header.Set("X-Vault-Namespace", c.Namespace)
		}
		return req
	}
	token := credential
	if c.RoleID != "" {
		login, _ := json.Marshal(map[string]string{"role_id": c.RoleID, "secret_id": credential})
		var auth struct {
			Auth struct {
				ClientToken string `json:"client_token"`
			} `json:"auth"`
		}
		if err := m.sendVia(hc, request("POST", "/v1/auth/approle/login", login, ""), &auth); err != nil {
			return "", fmt.Errorf("AppRole login failed: %w", err)
		}
		token = auth.Auth.ClientToken
	}
	path, name := field(key, "value")
	var out struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := m.sendVia(hc, request("GET", "/v1/"+strings.Trim(c.Mount, "/")+"/data/"+strings.TrimLeft(path, "/"), nil, token), &out); err != nil {
		return "", err
	}
	v, ok := out.Data.Data[name]
	if !ok {
		return "", fmt.Errorf("the secret has no field %s", name)
	}
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, _ := json.Marshal(v)
	return string(b), nil
}

// azureToken exchanges the client's credentials with Entra ID for a token.
func (m *Module) azureToken(ctx context.Context, c BackendConfig, credential string) (string, error) {
	authority := strings.TrimRight(c.AuthorityHost, "/")
	if authority == "" {
		authority = "https://login.microsoftonline.com"
	}
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {c.ClientID}, "client_secret": {credential}, "scope": {"https://vault.azure.net/.default"}}
	req, _ := http.NewRequestWithContext(ctx, "POST", authority+"/"+url.PathEscape(c.TenantID)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := m.send(req, &token); err != nil {
		return "", fmt.Errorf("Entra ID sign-in failed: %w", err)
	}
	return token.AccessToken, nil
}

// azure reads a secret's current version.
func (m *Module) azure(ctx context.Context, c BackendConfig, credential, key string) (string, error) {
	token, err := m.azureToken(ctx, c, credential)
	if err != nil {
		return "", err
	}
	if !regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`).MatchString(key) {
		return "", errors.New("Key Vault secret names are letters, digits and dashes")
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(c.VaultURL, "/")+"/secrets/"+key+"?api-version=7.4", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	var out struct {
		Value string `json:"value"`
	}
	if err := m.send(req, &out); err != nil {
		return "", err
	}
	return out.Value, nil
}

// aws calls GetSecretValue, signed with Signature Version 4.
func (m *Module) aws(ctx context.Context, c BackendConfig, credential, key string) (string, error) {
	endpoint := strings.TrimRight(c.Endpoint, "/")
	if endpoint == "" {
		endpoint = "https://secretsmanager." + c.Region + ".amazonaws.com"
	}
	id, name := field(key, "")
	body, _ := json.Marshal(map[string]string{"SecretId": id})
	req, _ := http.NewRequestWithContext(ctx, "POST", endpoint+"/", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "secretsmanager.GetSecretValue")
	awssig.Sign(req, body, c.AccessKeyID, credential, c.Region, "secretsmanager", time.Now())
	var out struct {
		SecretString string `json:"SecretString"`
	}
	if err := m.send(req, &out); err != nil {
		return "", err
	}
	if name == "" {
		return out.SecretString, nil
	}
	var fields map[string]any
	if json.Unmarshal([]byte(out.SecretString), &fields) != nil {
		return "", errors.New("the secret is not JSON, so it has no field " + name)
	}
	v, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("the secret has no field %s", name)
	}
	if s, ok := v.(string); ok {
		return s, nil
	}
	b, _ := json.Marshal(v)
	return string(b), nil
}
