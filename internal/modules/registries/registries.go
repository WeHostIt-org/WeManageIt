// Package registries stores container registry credentials and applies them
// to image pulls and Compose runs. Credentials can apply to every environment
// or only to chosen ones; secrets are encrypted or read from a file on Core,
// and are never returned by the API.
package registries

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

type Registry struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Provider       string   `json:"provider"`
	Address        string   `json:"address"`
	Username       string   `json:"username"`
	HasSecret      bool     `json:"hasSecret"`
	SecretFile     string   `json:"secretFile"`
	HasCA          bool     `json:"hasCA"`
	EnvironmentIDs []string `json:"environmentIds"`
	// GroupIDs are environment groups whose environments use the registry.
	GroupIDs  []string  `json:"groupIds"`
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	UpdatedBy string    `json:"updatedBy"`
}

// Input creates or updates a registry. Omit secret or ca to keep the stored
// value; secretFile replaces a stored secret with a file read on Core.
type Input struct {
	Name           string   `json:"name"`
	Provider       string   `json:"provider"`
	Address        string   `json:"address"`
	Username       string   `json:"username"`
	Secret         *string  `json:"secret,omitempty"`
	SecretFile     string   `json:"secretFile"`
	CA             *string  `json:"ca,omitempty"`
	EnvironmentIDs []string `json:"environmentIds"`
	GroupIDs       []string `json:"groupIds"`
	Version        int      `json:"version"`
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Perf, when set, keeps registry answers for pages for a while
	// (docs/PERFORMANCE.md).
	Perf *perfcache.Layer
	// Transport, HubURL and ECREndpoint are replaced in tests.
	Transport   http.RoundTripper
	HubURL      string
	ECREndpoint func(region string) string
	// Groups returns the environment groups an environment belongs to, so
	// registries limited to groups apply to their environments.
	Groups func(ctx context.Context, environmentID string) ([]string, error)
}

const schema = `CREATE TABLE IF NOT EXISTS registries(id uuid PRIMARY KEY, name text UNIQUE NOT NULL,
 provider text NOT NULL, address text NOT NULL, username text NOT NULL,
 secret text NOT NULL DEFAULT '', secret_file text NOT NULL DEFAULT '', ca text NOT NULL DEFAULT '',
 environment_ids uuid[] NOT NULL DEFAULT '{}', version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL);
ALTER TABLE registries ADD COLUMN IF NOT EXISTS group_ids uuid[] NOT NULL DEFAULT '{}';
ALTER TABLE registries ADD COLUMN IF NOT EXISTS addon text NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS registry_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 token_hosts jsonb NOT NULL DEFAULT '[{"registry":"docker.io","host":"auth.docker.io"},{"registry":"registry.gitlab.com","host":"gitlab.com"},{"registry":"registry.digitalocean.com","host":"api.digitalocean.com"},{"registry":"registry.redhat.io","host":"sso.redhat.com"},{"registry":"lscr.io","host":"ghcr.io"}]',
 version integer NOT NULL DEFAULT 1);
INSERT INTO registry_settings DEFAULT VALUES ON CONFLICT DO NOTHING;`

func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.registries.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Vault: vault, HubURL: "https://hub.docker.com"}, nil
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/registries", m.list)
	mux.HandleFunc("POST /api/registries", m.save)
	mux.HandleFunc("GET /api/registries/settings", m.getSettings)
	mux.HandleFunc("PUT /api/registries/settings", m.saveSettings)
	mux.HandleFunc("PUT /api/registries/{id}", m.save)
	mux.HandleFunc("DELETE /api/registries/{id}", m.remove)
	mux.HandleFunc("POST /api/registries/{id}/test", m.test)
	mux.HandleFunc("GET /api/registries/{id}/repositories", m.repositories)
	mux.HandleFunc("GET /api/registries/{id}/tags", m.tags)
	mux.HandleFunc("GET /api/registries/{id}/scans", m.scans)
	mux.HandleFunc("GET /api/registries/{id}/findings", m.findings)
}

const dockerHub = "docker.io"

var (
	hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
	// Fixed addresses and address patterns per provider.
	providers = map[string]*regexp.Regexp{
		"dockerhub": regexp.MustCompile(`^docker\.io$`),
		"ghcr":      regexp.MustCompile(`^ghcr\.io$`),
		"quay":      regexp.MustCompile(`^quay\.io$`),
		"gitlab":    hostPattern,
		"google":    regexp.MustCompile(`^([a-z0-9-]+-docker\.pkg\.dev|([a-z]+\.)?gcr\.io)$`),
		"azure":     regexp.MustCompile(`^[a-z0-9]+\.azurecr\.io$`),
		"ecr":       ecrAddress,
		"custom":    hostPattern,
	}
)

// normalize turns user input or an image host into a registry address.
func normalize(address string) string {
	a := strings.ToLower(strings.TrimSpace(address))
	a = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://"), "/")
	a = strings.TrimSuffix(a, "/v1")
	switch a {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com", "hub.docker.com":
		return dockerHub
	}
	return a
}

// ImageHost returns the registry address an image reference pulls from.
func ImageHost(image string) string {
	if first, _, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		return normalize(first)
	}
	return dockerHub
}

func validate(in *Input) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Username = strings.TrimSpace(in.Username)
	in.SecretFile = strings.TrimSpace(in.SecretFile)
	in.Address = normalize(in.Address)
	switch in.Provider {
	case "dockerhub":
		in.Address = dockerHub
	case "ghcr":
		in.Address = "ghcr.io"
	case "quay":
		in.Address = "quay.io"
	}
	pattern, ok := providers[in.Provider]
	switch {
	case !ok:
		return errors.New("Choose a registry provider")
	case in.Name == "" || len([]rune(in.Name)) > 80:
		return errors.New("Name must contain 1–80 characters")
	case !hostPattern.MatchString(in.Address) || !pattern.MatchString(in.Address):
		return errors.New("Enter the registry address as a host name (and optional port) that matches the provider, such as registry.example.com:5000")
	case in.Username == "" || len(in.Username) > 256:
		return errors.New("Enter the registry user name (or access key ID)")
	case in.Secret != nil && len(*in.Secret) > 16<<10:
		return errors.New("The password or token is too long")
	case in.SecretFile != "" && in.Secret != nil && *in.Secret != "":
		return errors.New("Use either a password or token, or a secret file, not both")
	case in.SecretFile != "" && (!filepath.IsAbs(in.SecretFile) || len(in.SecretFile) > 1024):
		return errors.New("The secret file must be an absolute path on Core")
	case in.CA != nil && len(*in.CA) > 64<<10:
		return errors.New("The CA certificate is too large")
	case len(in.EnvironmentIDs) > 256 || len(in.GroupIDs) > 64:
		return errors.New("Choose at most 256 environments and 64 groups")
	}
	if in.SecretFile != "" {
		if _, err := os.Stat(in.SecretFile); err != nil {
			return errors.New("Core cannot read the secret file " + in.SecretFile)
		}
	}
	return nil
}

const columns = `id,name,provider,address,username,secret<>'',secret_file,ca<>'',environment_ids::text[],group_ids::text[],version,updated_at,updated_by`

func scan(row pgx.Row) (Registry, error) {
	var r Registry
	err := row.Scan(&r.ID, &r.Name, &r.Provider, &r.Address, &r.Username, &r.HasSecret, &r.SecretFile, &r.HasCA, &r.EnvironmentIDs, &r.GroupIDs, &r.Version, &r.UpdatedAt, &r.UpdatedBy)
	if r.EnvironmentIDs == nil {
		r.EnvironmentIDs = []string{}
	}
	if r.GroupIDs == nil {
		r.GroupIDs = []string{}
	}
	return r, err
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` FROM registries ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load registries")
		return
	}
	defer rows.Close()
	out := []Registry{}
	for rows.Next() {
		reg, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read registries")
			return
		}
		out = append(out, reg)
	}
	platform.JSON(w, 200, out)
}

// overlapsScope reports whether two registries for one address would both
// apply to some environment at the same precedence: both global, or sharing
// an environment or a group.
func overlapsScope(envsA, groupsA, envsB, groupsB []string) bool {
	if len(envsA)+len(groupsA) == 0 || len(envsB)+len(groupsB) == 0 {
		return len(envsA)+len(groupsA) == len(envsB)+len(groupsB)
	}
	return (len(envsA) > 0 && len(envsB) > 0 && overlaps(envsA, envsB)) || (len(groupsA) > 0 && len(groupsB) > 0 && overlaps(groupsA, groupsB))
}

func overlaps(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	set := map[string]bool{}
	for _, id := range a {
		set[id] = true
	}
	for _, id := range b {
		if set[id] {
			return true
		}
	}
	return false
}

func (m *Module) save(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validate(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the registry")
		return
	}
	defer tx.Rollback(ctx)
	// Serialise saves so overlapping scopes cannot be created concurrently.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.registries'))`); err != nil {
		platform.Error(w, 500, "Could not save the registry")
		return
	}
	if in.EnvironmentIDs == nil {
		in.EnvironmentIDs = []string{}
	}
	if in.GroupIDs == nil {
		in.GroupIDs = []string{}
	}
	var known int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM environments WHERE id::text = ANY($1)`, in.EnvironmentIDs).Scan(&known); err != nil || known != len(in.EnvironmentIDs) {
		platform.Error(w, 400, "Choose existing environments, each once")
		return
	}
	if len(in.GroupIDs) > 0 {
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM fleet_groups WHERE id::text = ANY($1)`, in.GroupIDs).Scan(&known); err != nil || known != len(in.GroupIDs) {
			platform.Error(w, 400, "Choose existing environment groups, each once")
			return
		}
	}
	rows, err := tx.Query(ctx, `SELECT name,environment_ids::text[],group_ids::text[] FROM registries WHERE address=$1 AND id::text<>$2`, in.Address, id)
	if err != nil {
		platform.Error(w, 500, "Could not save the registry")
		return
	}
	for rows.Next() {
		var name string
		var scope, groups []string
		if rows.Scan(&name, &scope, &groups) == nil && overlapsScope(scope, groups, in.EnvironmentIDs, in.GroupIDs) {
			rows.Close()
			platform.Error(w, 409, fmt.Sprintf("%s already provides %s credentials for some of these environments; limit one of them to different environments", name, in.Address))
			return
		}
	}
	rows.Close()
	user := platform.CurrentUser(r).Username
	secret, ca := "", ""
	if in.Secret != nil && *in.Secret != "" {
		secret = m.Vault.Seal(*in.Secret)
	}
	if in.CA != nil && *in.CA != "" {
		ca = m.Vault.Seal(*in.CA)
	}
	if id == "" {
		if secret == "" && in.SecretFile == "" {
			platform.Error(w, 400, "Enter a password or token, or a secret file on Core")
			return
		}
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO registries(id,name,provider,address,username,secret,secret_file,ca,environment_ids,updated_by,group_ids) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9::uuid[],$10,$11::uuid[])`,
			id, in.Name, in.Provider, in.Address, in.Username, secret, in.SecretFile, ca, in.EnvironmentIDs, user, in.GroupIDs)
	} else {
		// A secret file replaces a stored secret; a new secret clears the file.
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE registries SET name=$2,provider=$3,address=$4,username=$5,
 secret=CASE WHEN $8<>'' THEN '' WHEN $6<>'' THEN $6 ELSE secret END,
 secret_file=CASE WHEN $6<>'' THEN '' ELSE $8 END,
 ca=CASE WHEN $7::boolean THEN $9 ELSE ca END,
 environment_ids=$10::uuid[],group_ids=$13::uuid[],version=version+1,updated_at=now(),updated_by=$11
 WHERE id::text=$1 AND version=$12 AND ($6<>'' OR $8<>'' OR secret<>'')`,
			id, in.Name, in.Provider, in.Address, in.Username, secret, in.CA != nil, in.SecretFile, ca, in.EnvironmentIDs, user, in.Version, in.GroupIDs)
		if err == nil && tag.RowsAffected() == 0 {
			var version int
			var hasSecret bool
			switch tx.QueryRow(ctx, `SELECT version,secret<>'' FROM registries WHERE id::text=$1`, id).Scan(&version, &hasSecret) {
			case nil:
				if version != in.Version {
					platform.Error(w, 409, "This registry changed since you opened it. Reload it before saving.")
				} else {
					platform.Error(w, 400, "Enter a password or token, or a secret file on Core")
				}
			default:
				platform.Error(w, 404, "Registry not found")
			}
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Could not save the registry. Check that its name is unique.")
		return
	}
	saved, err := scan(tx.QueryRow(ctx, `SELECT `+columns+` FROM registries WHERE id=$1`, id))
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the registry")
		return
	}
	action := "registry.update"
	if r.PathValue("id") == "" {
		action = "registry.create"
	}
	// Answers read with the previous secret or address are not served.
	m.Perf.Forget(ctx, perfcache.Registry, "registry:"+id)
	m.Perf.Forget(ctx, perfcache.Versions, "registry:"+id)
	platform.Audit(m.DB, r, action, id, "success")
	platform.JSON(w, 200, saved)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Version int `json:"version"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM registries WHERE id::text=$1 AND version=$2`, r.PathValue("id"), in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not delete the registry")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The registry is missing or changed since you opened it")
		return
	}
	m.Perf.Forget(r.Context(), perfcache.Registry, "registry:"+r.PathValue("id"))
	m.Perf.Forget(r.Context(), perfcache.Versions, "registry:"+r.PathValue("id"))
	platform.Audit(m.DB, r, "registry.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// credential is a registry with its secret resolved for one use.
type credential struct {
	Registry
	password string
	ca       string
	// Amazon ECR: the stored access key pair, before exchange.
	accessKey, secretKey string
}

// open loads a registry's secret: decrypted, read from its file, or (for
// Amazon ECR) exchanged for a short-lived registry password.
func (m *Module) open(ctx context.Context, where string, args ...any) (*credential, error) {
	var c credential
	var secret, ca string
	err := m.DB.QueryRow(ctx, `SELECT `+columns+`,secret,ca FROM registries WHERE `+where, args...).Scan(&c.ID, &c.Name, &c.Provider, &c.Address, &c.Username, &c.HasSecret, &c.SecretFile, &c.HasCA, &c.EnvironmentIDs, &c.GroupIDs, &c.Version, &c.UpdatedAt, &c.UpdatedBy, &secret, &ca)
	if err != nil {
		return nil, err
	}
	if ca != "" {
		if c.ca, err = m.Vault.Open(ca); err != nil {
			return nil, errors.New("Could not decrypt the registry CA certificate")
		}
	}
	switch {
	case c.SecretFile != "":
		b, err := os.ReadFile(c.SecretFile)
		if err != nil {
			return nil, fmt.Errorf("Registry %s: Core cannot read its secret file", c.Name)
		}
		c.password = strings.TrimRight(string(b), "\r\n")
	default:
		if c.password, err = m.Vault.Open(secret); err != nil {
			return nil, fmt.Errorf("Registry %s: could not decrypt its secret", c.Name)
		}
	}
	if c.Provider == "ecr" {
		match := ecrAddress.FindStringSubmatch(c.Address)
		c.accessKey, c.secretKey = c.Username, c.password
		if c.password, err = m.ecrPassword(ctx, match[2], c.Username, c.password); err != nil {
			return nil, fmt.Errorf("Registry %s: %w", c.Name, err)
		}
		c.Username = "AWS"
	}
	return &c, nil
}

// scoped selects registries that apply to an environment ($1) in groups
// ($N): those for every environment, the environment itself or one of its
// groups. specific orders them environment first, then group, then global.
func scoped(groups int) string {
	return fmt.Sprintf(`((cardinality(environment_ids)=0 AND cardinality(group_ids)=0) OR $1::uuid = ANY(environment_ids) OR group_ids && $%d::uuid[])`, groups)
}

const specific = `NOT ($1::uuid = ANY(environment_ids)), cardinality(environment_ids)=0 AND cardinality(group_ids)=0`

// inTenant reports work done for a tenant. Registries are the platform's
// and tenants have none of their own yet, so the platform's credentials
// never resolve for a tenant's work (TN5 part three): a tenant's container
// or Compose file could otherwise pull with them, or read them.
func inTenant(ctx context.Context) bool {
	return tenant.Of(ctx) != tenant.Platform
}

// groupsOf lists an environment's groups, when groups are available.
func (m *Module) groupsOf(ctx context.Context, environmentID string) ([]string, error) {
	if m.Groups == nil {
		return []string{}, nil
	}
	return m.Groups(ctx, environmentID)
}

func serverAddress(c *credential) string {
	if c.Address == dockerHub {
		return "https://index.docker.io/v1/"
	}
	return c.Address
}

// EngineAuth returns the X-Registry-Auth header for pulling image on an
// environment, the registry's name, or empty values when no registry applies.
func (m *Module) EngineAuth(ctx context.Context, environmentID, image string) (string, string, error) {
	if inTenant(ctx) {
		return "", "", nil
	}
	groups, err := m.groupsOf(ctx, environmentID)
	if err != nil {
		return "", "", err
	}
	c, err := m.open(ctx, `address=$2 AND `+scoped(3)+` ORDER BY `+specific+`, name LIMIT 1`, environmentID, ImageHost(image), groups)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	b, _ := json.Marshal(map[string]string{"username": c.Username, "password": c.password, "serveraddress": serverAddress(c)})
	return base64.URLEncoding.EncodeToString(b), c.Name, nil
}

// DockerConfig returns a Docker client config.json with credentials for every
// registry that applies to the environment, or nil when none do. Compose
// reads it through DOCKER_CONFIG.
func (m *Module) DockerConfig(ctx context.Context, environmentID string) ([]byte, error) {
	if inTenant(ctx) {
		return nil, nil
	}
	groups, err := m.groupsOf(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (address) id FROM registries WHERE `+scoped(2)+` ORDER BY address, `+specific+`, name`, environmentID, groups)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	if len(ids) == 0 {
		return nil, nil
	}
	auths := map[string]map[string]string{}
	for _, id := range ids {
		c, err := m.open(ctx, `id=$1`, id)
		if err != nil {
			return nil, err
		}
		auths[serverAddress(c)] = map[string]string{"auth": base64.StdEncoding.EncodeToString([]byte(c.Username + ":" + c.password))}
	}
	return json.Marshal(map[string]any{"auths": auths})
}
