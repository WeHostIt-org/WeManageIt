package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// SCIM 2.0 (RFC 7643, 7644) provisions accounts and groups from an
// identity provider. Each connector has its own bearer token and sees only
// the accounts and groups it created: it never adopts an existing account
// by name or email. Deactivating or deleting an account goes through the
// same suspension or offboarding as an administrator would (WMI-1155), and
// an offboarded account is never reactivated by SCIM. Group memberships it
// adds are owned by it (source scim:<connector>); manual and role-mapping
// memberships are left alone. Accounts sign in through the connector's
// provider once its identity claim names their SCIM externalId.

const scimSchema = `
CREATE TABLE IF NOT EXISTS auth_scim_connectors(id uuid PRIMARY KEY,name text NOT NULL,provider_id uuid REFERENCES auth_providers(id) ON DELETE SET NULL,
 token_digest text UNIQUE NOT NULL,identity_claim text NOT NULL DEFAULT '',deprovision text NOT NULL DEFAULT 'suspend' CHECK(deprovision IN ('suspend','offboard')),
 enabled boolean NOT NULL DEFAULT true,last_used timestamptz,last_error text NOT NULL DEFAULT '',version integer NOT NULL DEFAULT 1,created_by text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now());
CREATE UNIQUE INDEX IF NOT EXISTS auth_scim_connectors_name ON auth_scim_connectors(lower(name));
CREATE TABLE IF NOT EXISTS auth_scim_users(connector_id uuid NOT NULL REFERENCES auth_scim_connectors(id) ON DELETE CASCADE,user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 external_id text NOT NULL DEFAULT '',given_name text NOT NULL DEFAULT '',family_name text NOT NULL DEFAULT '',active boolean NOT NULL DEFAULT true,
 version integer NOT NULL DEFAULT 1,created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connector_id,user_id));
CREATE UNIQUE INDEX IF NOT EXISTS auth_scim_users_external ON auth_scim_users(connector_id,external_id) WHERE external_id<>'';
ALTER TABLE iam_groups ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();
`

const (
	scimUserSchema  = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimGroupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"
	scimListSchema  = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrorSchema = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimPatchSchema = "urn:ietf:params:scim:api:messages:2.0:PatchOp"
)

// Connector is a SCIM client's credential and policy.
type Connector struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ProviderID is the sign-in provider its accounts use.
	ProviderID string `json:"providerId"`
	Provider   string `json:"provider"`
	// IdentityClaim is the provider's claim that carries the SCIM
	// externalId (such as oid for Entra ID), so a provisioned account is
	// linked at its first sign-in. Empty links nothing automatically.
	IdentityClaim string `json:"identityClaim"`
	// Deprovision is suspend or offboard, for deactivation and deletion.
	Deprovision string     `json:"deprovision"`
	Enabled     bool       `json:"enabled"`
	LastUsed    *time.Time `json:"lastUsed"`
	LastError   string     `json:"lastError"`
	Users       int        `json:"users"`
	Groups      int        `json:"groups"`
	Version     int        `json:"version"`
	CreatedBy   string     `json:"createdBy"`
	// Token is returned once, when made or rotated.
	Token string `json:"token,omitempty"`
}

const connectorColumns = `c.id,c.name,COALESCE(c.provider_id::text,''),COALESCE(p.name,''),c.identity_claim,c.deprovision,c.enabled,c.last_used,c.last_error,
 (SELECT count(*) FROM auth_scim_users s WHERE s.connector_id=c.id),(SELECT count(*) FROM iam_groups g WHERE g.source='scim:'||c.id::text),c.version,c.created_by`

func scanConnector(row pgx.Row) (Connector, error) {
	var c Connector
	err := row.Scan(&c.ID, &c.Name, &c.ProviderID, &c.Provider, &c.IdentityClaim, &c.Deprovision, &c.Enabled, &c.LastUsed, &c.LastError, &c.Users, &c.Groups, &c.Version, &c.CreatedBy)
	return c, err
}

func (m *Module) listConnectors(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+connectorColumns+` FROM auth_scim_connectors c LEFT JOIN auth_providers p ON p.id=c.provider_id ORDER BY lower(c.name)`)
	if err != nil {
		platform.Error(w, 500, "Could not load SCIM connectors")
		return
	}
	defer rows.Close()
	out := []Connector{}
	for rows.Next() {
		c, err := scanConnector(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read SCIM connectors")
			return
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveConnector(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardConnectorSave(w, r) {
		return
	}
	var in Connector
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.IdentityClaim = strings.TrimSpace(in.Name), strings.TrimSpace(in.IdentityClaim)
	if in.Deprovision == "" {
		in.Deprovision = "suspend"
	}
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > 80:
		platform.Error(w, 400, "Use a name of 1–80 characters")
		return
	case in.Deprovision != "suspend" && in.Deprovision != "offboard":
		platform.Error(w, 400, "Deprovisioning suspends or offboards")
		return
	case in.IdentityClaim != "" && !claimPath.MatchString(in.IdentityClaim):
		platform.Error(w, 400, "Name the identity claim, with dots for nested fields")
		return
	case in.IdentityClaim != "" && in.ProviderID == "":
		platform.Error(w, 400, "Choose the sign-in provider the identity claim comes from")
		return
	}
	ctx := r.Context()
	var provider any
	if in.ProviderID != "" {
		if _, _, err := m.provider(ctx, in.ProviderID); err != nil {
			platform.Error(w, 400, "Provider not found")
			return
		}
		provider = in.ProviderID
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the connector")
		return
	}
	defer tx.Rollback(ctx)
	id := r.PathValue("id")
	token := ""
	action := "iam.scim.update"
	if id == "" {
		id, token, action = platform.ID(), "wmis_"+randomToken(), "iam.scim.create"
		_, err = tx.Exec(ctx, `INSERT INTO auth_scim_connectors(id,name,provider_id,token_digest,identity_claim,deprovision,enabled,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, provider, digest(token), in.IdentityClaim, in.Deprovision, in.Enabled, platform.CurrentUser(r).Username)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE auth_scim_connectors SET name=$2,provider_id=$3,identity_claim=$4,deprovision=$5,enabled=$6,version=version+1 WHERE id::text=$1 AND version=$7`,
			id, in.Name, provider, in.IdentityClaim, in.Deprovision, in.Enabled, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The connector is missing or changed; reload and try again")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "Another connector has that name")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", nil, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the connector")
		return
	}
	c, _ := scanConnector(m.DB.QueryRow(ctx, `SELECT `+connectorColumns+` FROM auth_scim_connectors c LEFT JOIN auth_providers p ON p.id=c.provider_id WHERE c.id::text=$1`, id))
	c.Token = token
	platform.JSON(w, 200, c)
}

// rotateConnector replaces a connector's token at once.
func (m *Module) rotateConnector(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	if !m.guardConnector(w, r, r.PathValue("id")) {
		return
	}
	token := "wmis_" + randomToken()
	tag, err := m.DB.Exec(r.Context(), `UPDATE auth_scim_connectors SET token_digest=$2,version=version+1 WHERE id::text=$1`, r.PathValue("id"), digest(token))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Connector not found")
		return
	}
	platform.Audit(m.DB, r, "iam.scim.rotate", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"token": token})
}

func (m *Module) removeConnector(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	if !platform.RequireRole(w, r, "admin") || !m.recent(w, r) {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not remove the connector")
		return
	}
	defer tx.Rollback(ctx)
	id := r.PathValue("id")
	// Its accounts stay; its groups and memberships become manual, so
	// removing a connector never removes anyone's access by itself.
	steps := []string{
		`UPDATE iam_group_members SET source='manual',added_by='scim connector removed' WHERE source='scim:'||$1`,
		`UPDATE iam_groups SET source='manual' WHERE source='scim:'||$1`,
		`DELETE FROM auth_scim_connectors WHERE id::text=$1`,
	}
	for _, s := range steps {
		if _, err = tx.Exec(ctx, s, id); err != nil {
			platform.Error(w, 500, "Could not remove the connector")
			return
		}
	}
	if err = platform.AuditTx(ctx, tx, r, "iam.scim.remove", id, "success", nil, nil); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not remove the connector")
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// ScimReport compares what a connector provisioned with WeManageIt now.
type ScimReport struct {
	Users  map[string]int `json:"users"`
	Groups int            `json:"groups"`
	// Drift lists accounts whose state here differs from what the
	// connector last sent, and manual members of its groups.
	Drift []string `json:"drift"`
}

func (m *Module) connectorReport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	out := ScimReport{Users: map[string]int{}, Drift: []string{}}
	rows, err := m.DB.Query(ctx, `SELECT u.username,u.status,s.active FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE s.connector_id::text=$1 ORDER BY u.username`, id)
	if err != nil {
		platform.Error(w, 500, "Could not build the report")
		return
	}
	for rows.Next() {
		var name, status string
		var active bool
		if rows.Scan(&name, &status, &active) != nil {
			continue
		}
		out.Users[status]++
		switch {
		case active && status != "active":
			out.Drift = append(out.Drift, fmt.Sprintf("%s is %s here but active in the provider", name, status))
		case !active && status == "active":
			out.Drift = append(out.Drift, name+" is active here but deactivated in the provider")
		}
	}
	rows.Close()
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM iam_groups WHERE source='scim:'||$1`, id).Scan(&out.Groups)
	rows, err = m.DB.Query(ctx, `SELECT g.name,u.username FROM iam_group_members mem JOIN iam_groups g ON g.id=mem.group_id JOIN users u ON u.id=mem.user_id WHERE g.source='scim:'||$1 AND mem.source<>'scim:'||$1 ORDER BY 1,2`, id)
	if err == nil {
		for rows.Next() {
			var g, u string
			if rows.Scan(&g, &u) == nil {
				out.Drift = append(out.Drift, u+" was added to "+g+" outside SCIM")
			}
		}
		rows.Close()
	}
	platform.JSON(w, 200, out)
}

// scimError is RFC 7644 section 3.12.
func scimError(w http.ResponseWriter, status int, scimType, detail string) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	body := map[string]any{"schemas": []string{scimErrorSchema}, "status": strconv.Itoa(status), "detail": detail}
	if scimType != "" {
		body["scimType"] = scimType
	}
	_ = json.NewEncoder(w).Encode(body)
}

func scimJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// connector authenticates a SCIM request.
func (m *Module) connector(w http.ResponseWriter, r *http.Request) (Connector, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(token, "wmis_") {
		scimError(w, 401, "", "A SCIM connector token is required")
		return Connector{}, false
	}
	c, err := scanConnector(m.DB.QueryRow(r.Context(), `SELECT `+connectorColumns+` FROM auth_scim_connectors c LEFT JOIN auth_providers p ON p.id=c.provider_id WHERE c.token_digest=$1 AND c.enabled`, digest(token)))
	if err != nil {
		scimError(w, 401, "", "The SCIM token is invalid or its connector is disabled")
		return c, false
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE auth_scim_connectors SET last_used=now() WHERE id=$1 AND (last_used IS NULL OR last_used<now()-interval '1 minute')`, c.ID)
	return c, true
}

func (m *Module) failConnector(ctx context.Context, c Connector, msg string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE auth_scim_connectors SET last_error=$2 WHERE id=$1`, c.ID, keepWords(msg, 300))
}

// scimActor names a connector in the audit trail.
func scimActor(c Connector, action, resource, outcome string, details any) platform.AuditEntry {
	return platform.AuditEntry{Actor: "scim:" + c.Name, Action: action, Resource: resource, Outcome: outcome, Category: "identity", Details: details}
}

func (m *Module) RegisterSCIM(public *http.ServeMux) {
	public.HandleFunc("GET /scim/v2/ServiceProviderConfig", m.scimConfig)
	public.HandleFunc("GET /scim/v2/ResourceTypes", m.scimResourceTypes)
	public.HandleFunc("GET /scim/v2/Schemas", m.scimSchemas)
	public.HandleFunc("GET /scim/v2/Users", m.scimListUsers)
	public.HandleFunc("POST /scim/v2/Users", m.scimCreateUser)
	public.HandleFunc("GET /scim/v2/Users/{id}", m.scimGetUser)
	public.HandleFunc("PUT /scim/v2/Users/{id}", m.scimReplaceUser)
	public.HandleFunc("PATCH /scim/v2/Users/{id}", m.scimPatchUser)
	public.HandleFunc("DELETE /scim/v2/Users/{id}", m.scimDeleteUser)
	public.HandleFunc("GET /scim/v2/Groups", m.scimListGroups)
	public.HandleFunc("POST /scim/v2/Groups", m.scimCreateGroup)
	public.HandleFunc("GET /scim/v2/Groups/{id}", m.scimGetGroup)
	public.HandleFunc("PUT /scim/v2/Groups/{id}", m.scimReplaceGroup)
	public.HandleFunc("PATCH /scim/v2/Groups/{id}", m.scimPatchGroup)
	public.HandleFunc("DELETE /scim/v2/Groups/{id}", m.scimDeleteGroup)
}

func (m *Module) scimConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.connector(w, r); !ok {
		return
	}
	scimJSON(w, 200, map[string]any{
		"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		"patch":   map[string]bool{"supported": true}, "bulk": map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
		"filter": map[string]any{"supported": true, "maxResults": 200}, "changePassword": map[string]bool{"supported": false},
		"sort": map[string]bool{"supported": false}, "etag": map[string]bool{"supported": false},
		"authenticationSchemes": []map[string]any{{"type": "oauthbearertoken", "name": "Connector token", "description": "A wmis_ token made for one SCIM connector", "primary": true}},
	})
}

func (m *Module) scimResourceTypes(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.connector(w, r); !ok {
		return
	}
	types := []map[string]any{
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "User", "name": "User", "endpoint": "/Users", "schema": scimUserSchema},
		{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "Group", "name": "Group", "endpoint": "/Groups", "schema": scimGroupSchema},
	}
	scimJSON(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": len(types), "itemsPerPage": len(types), "startIndex": 1, "Resources": types})
}

func (m *Module) scimSchemas(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.connector(w, r); !ok {
		return
	}
	attr := func(name, typ string, required bool) map[string]any {
		return map[string]any{"name": name, "type": typ, "multiValued": false, "required": required, "mutability": "readWrite", "returned": "default", "uniqueness": "none"}
	}
	schemas := []map[string]any{
		{"id": scimUserSchema, "name": "User", "attributes": []map[string]any{attr("userName", "string", true), attr("externalId", "string", false), attr("displayName", "string", false), attr("active", "boolean", false), attr("name", "complex", false), attr("emails", "complex", false)}},
		{"id": scimGroupSchema, "name": "Group", "attributes": []map[string]any{attr("displayName", "string", true), attr("externalId", "string", false), attr("members", "complex", false)}},
	}
	scimJSON(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": len(schemas), "itemsPerPage": len(schemas), "startIndex": 1, "Resources": schemas})
}

// scimUser is the provisioned state of one account.
type scimUser struct {
	ID, UserName, ExternalID, DisplayName, Email, GivenName, FamilyName string
	Active                                                              bool
	Status                                                              string
	Created, Modified                                                   time.Time
	Version                                                             int
}

const scimUserColumns = `u.id::text,u.username,s.external_id,u.display_name,u.email,s.given_name,s.family_name,s.active,u.status,s.created_at,s.updated_at,s.version`

func (m *Module) loadScimUser(ctx context.Context, q querier, c Connector, id string) (scimUser, error) {
	var u scimUser
	err := q.QueryRow(ctx, `SELECT `+scimUserColumns+` FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE s.connector_id=$1 AND u.id::text=$2`, c.ID, id).
		Scan(&u.ID, &u.UserName, &u.ExternalID, &u.DisplayName, &u.Email, &u.GivenName, &u.FamilyName, &u.Active, &u.Status, &u.Created, &u.Modified, &u.Version)
	return u, err
}

func (m *Module) scimUserJSON(ctx context.Context, r *http.Request, c Connector, u scimUser) map[string]any {
	groups := []map[string]string{}
	if rows, err := m.DB.Query(ctx, `SELECT g.id::text,g.name FROM iam_group_members mem JOIN iam_groups g ON g.id=mem.group_id WHERE mem.user_id::text=$1 AND g.source='scim:'||$2 ORDER BY g.name`, u.ID, c.ID); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				groups = append(groups, map[string]string{"value": id, "display": name, "$ref": scimBase(r) + "/Groups/" + id})
			}
		}
		rows.Close()
	}
	out := map[string]any{
		"schemas": []string{scimUserSchema}, "id": u.ID, "userName": u.UserName, "displayName": u.DisplayName,
		"active": u.Active && u.Status == "active",
		"name":   map[string]string{"givenName": u.GivenName, "familyName": u.FamilyName, "formatted": strings.TrimSpace(u.GivenName + " " + u.FamilyName)},
		"emails": []map[string]any{}, "groups": groups,
		"meta": map[string]string{"resourceType": "User", "created": u.Created.UTC().Format(time.RFC3339), "lastModified": u.Modified.UTC().Format(time.RFC3339),
			"location": scimBase(r) + "/Users/" + u.ID, "version": fmt.Sprintf(`W/"%d"`, u.Version)},
	}
	if u.ExternalID != "" {
		out["externalId"] = u.ExternalID
	}
	if u.Email != "" {
		out["emails"] = []map[string]any{{"value": u.Email, "primary": true, "type": "work"}}
	}
	return out
}

// scimBase is the absolute SCIM base URL of this request.
func scimBase(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/scim/v2"
}

var scimFilter = regexp.MustCompile(`^\s*([A-Za-z.]+)\s+eq\s+"((?:[^"\\]|\\.)*)"\s*$`)

// paging reads startIndex (1-based) and count (default 100, at most 200).
func paging(r *http.Request) (int, int) {
	start, _ := strconv.Atoi(r.URL.Query().Get("startIndex"))
	count, err := strconv.Atoi(r.URL.Query().Get("count"))
	if start < 1 {
		start = 1
	}
	if err != nil || count < 0 {
		count = 100
	}
	if count > 200 {
		count = 200
	}
	return start, count
}

func (m *Module) scimListUsers(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	where, args := `s.connector_id=$1`, []any{c.ID}
	if f := r.URL.Query().Get("filter"); f != "" {
		match := scimFilter.FindStringSubmatch(f)
		column := map[string]string{"username": "u.username", "externalid": "s.external_id", "id": "u.id::text", "emails.value": "lower(u.email)", "displayname": "u.display_name"}
		if match == nil || column[strings.ToLower(match[1])] == "" {
			scimError(w, 400, "invalidFilter", "Filters are attribute eq \"value\" on userName, externalId, id, emails.value or displayName")
			return
		}
		value := strings.ReplaceAll(match[2], `\"`, `"`)
		if strings.EqualFold(match[1], "emails.value") {
			value = strings.ToLower(value)
		}
		where += ` AND ` + column[strings.ToLower(match[1])] + `=$2`
		args = append(args, value)
	}
	start, count := paging(r)
	var total int
	if err := m.DB.QueryRow(r.Context(), `SELECT count(*) FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE `+where, args...).Scan(&total); err != nil {
		scimError(w, 500, "", "Could not list users")
		return
	}
	args = append(args, count, start-1)
	rows, err := m.DB.Query(r.Context(), `SELECT `+scimUserColumns+` FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE `+where+
		` ORDER BY s.created_at,u.id LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		scimError(w, 500, "", "Could not list users")
		return
	}
	list := []scimUser{}
	for rows.Next() {
		var u scimUser
		if rows.Scan(&u.ID, &u.UserName, &u.ExternalID, &u.DisplayName, &u.Email, &u.GivenName, &u.FamilyName, &u.Active, &u.Status, &u.Created, &u.Modified, &u.Version) == nil {
			list = append(list, u)
		}
	}
	rows.Close()
	resources := []map[string]any{}
	for _, u := range list {
		resources = append(resources, m.scimUserJSON(r.Context(), r, c, u))
	}
	scimJSON(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": total, "itemsPerPage": len(resources), "startIndex": start, "Resources": resources})
}

func (m *Module) scimGetUser(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	u, err := m.loadScimUser(r.Context(), m.DB, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "User not found")
		return
	}
	scimJSON(w, 200, m.scimUserJSON(r.Context(), r, c, u))
}

// scimUserInput is the writable part of a User.
type scimUserInput struct {
	UserName    string `json:"userName"`
	ExternalID  string `json:"externalId"`
	DisplayName string `json:"displayName"`
	Active      *bool  `json:"active"`
	Name        struct {
		GivenName  string `json:"givenName"`
		FamilyName string `json:"familyName"`
		Formatted  string `json:"formatted"`
	} `json:"name"`
	Emails []struct {
		Value   string `json:"value"`
		Primary any    `json:"primary"`
		Type    string `json:"type"`
	} `json:"emails"`
}

// readSCIM decodes a SCIM body, ignoring attributes and extension schemas
// WeManageIt does not keep.
func readSCIM(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || json.Unmarshal(body, v) != nil {
		scimError(w, 400, "invalidSyntax", "The body is not a valid SCIM resource")
		return false
	}
	return true
}

func (in *scimUserInput) email() string {
	for _, e := range in.Emails {
		if primary, _ := e.Primary.(bool); primary || strings.EqualFold(fmt.Sprint(e.Primary), "true") {
			return strings.TrimSpace(e.Value)
		}
	}
	if len(in.Emails) > 0 {
		return strings.TrimSpace(in.Emails[0].Value)
	}
	return ""
}

func (in *scimUserInput) validate() error {
	in.UserName, in.ExternalID, in.DisplayName = strings.TrimSpace(in.UserName), strings.TrimSpace(in.ExternalID), strings.TrimSpace(in.DisplayName)
	switch {
	case utf8.RuneCountInString(in.UserName) < 3 || len(in.UserName) > 64 || strings.ContainsAny(in.UserName, "\r\n\x00"):
		return errors.New("userName must have 3–64 characters")
	case len(in.ExternalID) > 512:
		return errors.New("externalId is limited to 512 characters")
	case utf8.RuneCountInString(in.DisplayName) > 120 || len(in.Name.GivenName) > 120 || len(in.Name.FamilyName) > 120:
		return errors.New("Names are limited to 120 characters")
	case len(in.email()) > 254:
		return errors.New("The email address is too long")
	}
	if _, err := validEmail(in.email()); err != nil {
		return errors.New("emails[].value must be a plain address, such as you@example.com")
	}
	if in.DisplayName == "" {
		in.DisplayName = strings.TrimSpace(in.Name.Formatted)
	}
	return nil
}

func (m *Module) scimCreateUser(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	var in scimUserInput
	if !readSCIM(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		scimError(w, 400, "invalidValue", err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	// The same externalId, or a username or email taken by any account,
	// conflicts: SCIM never adopts an account it did not create.
	if taken, err := scimConflict(ctx, tx, c, "", in); err != nil || taken {
		scimConflictError(w, err)
		return
	}
	id := platform.ID()
	active := in.Active == nil || *in.Active
	status := "active"
	if !active {
		status = "suspended"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO users(id,username,password_hash,role,status,role_source,email,display_name,status_reason) VALUES($1,$2,'','viewer',$3,'default',$4,$5,$6)`,
		id, in.UserName, status, in.email(), in.DisplayName, map[bool]string{true: "", false: "Deactivated by SCIM"}[active]); err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO auth_scim_users(connector_id,user_id,external_id,given_name,family_name,active) VALUES($1,$2,$3,$4,$5,$6)`, c.ID, id, in.ExternalID, in.Name.GivenName, in.Name.FamilyName, active)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, scimActor(c, "user.scim.create", id, "success", map[string]any{"userName": in.UserName, "externalId": in.ExternalID, "active": active}))
	}
	if err != nil || tx.Commit(ctx) != nil {
		m.failConnector(ctx, c, "create "+in.UserName+" failed")
		scimError(w, 500, "", "Could not create the user")
		return
	}
	u, _ := m.loadScimUser(ctx, m.DB, c, id)
	w.Header().Set("Location", scimBase(r)+"/Users/"+id)
	scimJSON(w, 201, m.scimUserJSON(ctx, r, c, u))
}

// applyUser writes a user's new state. Deactivation suspends or
// offboards; reactivation lifts a SCIM suspension but never an
// offboarding.
func (m *Module) applyUser(ctx context.Context, tx pgx.Tx, c Connector, old scimUser, in scimUserInput) (int, string, error) {
	// The externalId is what sign-ins link by, so once set it is fixed.
	if err := externalIDChange(old.ExternalID, in.ExternalID); err != nil {
		return 400, "mutability", err
	}
	// Conflicts are checked before anything changes, with one answer.
	if taken, err := scimConflict(ctx, tx, c, old.ID, in); err != nil {
		return 500, "", err
	} else if taken {
		return 409, "uniqueness", errSCIMConflict
	}
	active := old.Active
	if in.Active != nil {
		active = *in.Active
	}
	var offboarded bool
	_ = tx.QueryRow(ctx, `SELECT offboarded_at IS NOT NULL FROM users WHERE id::text=$1`, old.ID).Scan(&offboarded)
	if active && !old.Active && offboarded {
		return 400, "mutability", errors.New("This account was offboarded; only an administrator can reactivate it in WeManageIt")
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET username=$2,display_name=$3,email=$4 WHERE id::text=$1`, old.ID, in.UserName, in.DisplayName, in.email()); err != nil {
		return 500, "", err
	}
	if err := carryUsername(ctx, tx, old.UserName, in.UserName); err != nil {
		return 500, "", err
	}
	if emailChanged(old.Email, in.email()) {
		if err := voidForEmailChange(ctx, tx, old.ID); err != nil {
			return 500, "", err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE auth_scim_users SET external_id=$3,given_name=$4,family_name=$5,active=$6,version=version+1,updated_at=now() WHERE connector_id=$1 AND user_id::text=$2`,
		c.ID, old.ID, in.ExternalID, in.Name.GivenName, in.Name.FamilyName, active); err != nil {
		return 500, "", err
	}
	switch {
	case old.Active && !active:
		if err := m.deprovision(ctx, tx, c, old.ID); err != nil {
			return 500, "", err
		}
	case !old.Active && active:
		if _, err := tx.Exec(ctx, `UPDATE users SET status='active',status_reason='',status_changed_at=now() WHERE id::text=$1 AND status='suspended' AND status_reason='Deactivated by SCIM'`, old.ID); err != nil {
			return 500, "", err
		}
	}
	return 0, "", nil
}

// deprovision suspends or offboards an account the connector
// deactivated, through the same steps as an administrator.
func (m *Module) deprovision(ctx context.Context, tx pgx.Tx, c Connector, id string) error {
	var role, status string
	if err := tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id::text=$1 FOR UPDATE`, id).Scan(&role, &status); err != nil {
		return err
	}
	if role == "admin" {
		var others bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE role='admin' AND status='active' AND id::text<>$1)`, id).Scan(&others)
		if !others {
			return errLastAdmin
		}
	}
	if c.Deprovision == "offboard" {
		return m.offboardOne(ctx, tx, id, OffboardInput{Reason: "Deprovisioned by SCIM connector " + c.Name, Jobs: "cancel"}, "scim:"+c.Name)
	}
	if status != "active" {
		return nil
	}
	for _, q := range []string{
		`UPDATE users SET status='suspended',status_reason='Deactivated by SCIM',status_changed_at=now(),auth_epoch=auth_epoch+1 WHERE id::text=$1`,
		`DELETE FROM sessions WHERE user_id::text=$1`,
		`DELETE FROM auth_challenges WHERE user_id::text=$1`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	if m.Terminals != nil {
		var name string
		_ = tx.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1`, id).Scan(&name)
		m.Terminals(name, true)
	}
	return nil
}

func (m *Module) scimReplaceUser(w http.ResponseWriter, r *http.Request) {
	m.scimWriteUser(w, r, func(old scimUser, in *scimUserInput) (int, string, error) {
		if !readSCIM(w, r, in) {
			return -1, "", nil
		}
		// A PUT that leaves externalId out keeps it; changing it is refused.
		if strings.TrimSpace(in.ExternalID) == "" {
			in.ExternalID = old.ExternalID
		}
		return 0, "", nil
	})
}

func (m *Module) scimPatchUser(w http.ResponseWriter, r *http.Request) {
	m.scimWriteUser(w, r, func(old scimUser, in *scimUserInput) (int, string, error) {
		var patch scimPatch
		if !readSCIM(w, r, &patch) {
			return -1, "", nil
		}
		*in = old.input()
		for _, op := range patch.Operations {
			if err := in.apply(op); err != nil {
				return 400, "invalidPath", err
			}
		}
		return 0, "", nil
	})
}

func (u scimUser) input() scimUserInput {
	in := scimUserInput{UserName: u.UserName, ExternalID: u.ExternalID, DisplayName: u.DisplayName}
	active := u.Active
	in.Active = &active
	in.Name.GivenName, in.Name.FamilyName = u.GivenName, u.FamilyName
	if u.Email != "" {
		in.Emails = append(in.Emails, struct {
			Value   string `json:"value"`
			Primary any    `json:"primary"`
			Type    string `json:"type"`
		}{u.Email, true, "work"})
	}
	return in
}

// scimWriteUser runs a PUT or PATCH: read builds the new state from the
// old; everything applies in one transaction or not at all.
func (m *Module) scimWriteUser(w http.ResponseWriter, r *http.Request, read func(scimUser, *scimUserInput) (int, string, error)) {
	defer m.accessChanged(r.Context())
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	old, err := m.loadScimUser(ctx, tx, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "User not found")
		return
	}
	var in scimUserInput
	status, scimType, err := read(old, &in)
	if status == -1 {
		return
	}
	if err == nil {
		if err = in.validate(); err != nil {
			status, scimType = 400, "invalidValue"
		}
	}
	if err == nil {
		status, scimType, err = m.applyUser(ctx, tx, c, old, in)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, scimActor(c, "user.scim.update", old.ID, "success", map[string]any{"userName": in.UserName, "externalId": in.ExternalID, "active": in.Active, "before": map[string]any{"userName": old.UserName, "active": old.Active}}))
	}
	if err != nil {
		if errors.Is(err, errLastAdmin) {
			status, scimType = 409, "mutability"
		}
		if status == 0 || status == 500 {
			m.failConnector(ctx, c, "update "+old.UserName+" failed")
			scimError(w, 500, "", "Could not update the user")
			return
		}
		scimError(w, status, scimType, err.Error())
		return
	}
	if err = tx.Commit(ctx); err != nil {
		scimError(w, 500, "", "Could not update the user")
		return
	}
	if emailChanged(old.Email, in.email()) {
		m.tellEmailChanged(ctx, c, old, in.email())
	}
	u, _ := m.loadScimUser(ctx, m.DB, c, old.ID)
	scimJSON(w, 200, m.scimUserJSON(ctx, r, c, u))
}

// scimDeleteUser deprovisions the account (suspend or offboard) and
// stops the connector managing it; the account and its history stay.
func (m *Module) scimDeleteUser(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	old, err := m.loadScimUser(ctx, tx, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "User not found")
		return
	}
	err = m.deprovision(ctx, tx, c, old.ID)
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM iam_group_members WHERE user_id::text=$1 AND source='scim:'||$2`, old.ID, c.ID)
	}
	if err == nil {
		err = m.recomputeGroupRole(ctx, tx, old.ID)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM auth_scim_users WHERE connector_id=$1 AND user_id::text=$2`, c.ID, old.ID)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, scimActor(c, "user.scim.delete", old.ID, "deprovisioned ("+c.Deprovision+")", map[string]string{"userName": old.UserName}))
	}
	if err != nil {
		if errors.Is(err, errLastAdmin) {
			scimError(w, 409, "mutability", err.Error())
			return
		}
		scimError(w, 500, "", "Could not deprovision the user")
		return
	}
	if err = tx.Commit(ctx); err != nil {
		scimError(w, 500, "", "Could not deprovision the user")
		return
	}
	w.WriteHeader(204)
}

// scimPatch is a PatchOp request.
type scimPatch struct {
	Operations []scimOp `json:"Operations"`
}

type scimOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

// scimBool reads booleans, which some clients send as strings.
func scimBool(raw json.RawMessage) (bool, error) {
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		return b, nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		switch strings.ToLower(s) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return false, errors.New("active must be true or false")
}

func scimString(raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errors.New("expected a string")
	}
	return s, nil
}

// apply applies one PatchOp operation to a user.
func (in *scimUserInput) apply(op scimOp) error {
	kind := strings.ToLower(op.Op)
	if kind != "add" && kind != "replace" && kind != "remove" {
		return errors.New("op is add, replace or remove")
	}
	if op.Path == "" {
		if kind == "remove" {
			return errors.New("remove needs a path")
		}
		var attrs map[string]json.RawMessage
		if err := json.Unmarshal(op.Value, &attrs); err != nil {
			return errors.New("a patch without a path needs an object value")
		}
		for name, value := range attrs {
			if err := in.apply(scimOp{Op: kind, Path: name, Value: value}); err != nil {
				return err
			}
		}
		return nil
	}
	path := strings.ToLower(op.Path)
	set := func(target *string) error {
		if kind == "remove" {
			*target = ""
			return nil
		}
		s, err := scimString(op.Value)
		*target = s
		return err
	}
	switch path {
	case "active":
		if kind == "remove" {
			return errors.New("active cannot be removed")
		}
		b, err := scimBool(op.Value)
		in.Active = &b
		return err
	case "username":
		return set(&in.UserName)
	case "externalid":
		return set(&in.ExternalID)
	case "displayname", "name.formatted":
		return set(&in.DisplayName)
	case "name.givenname":
		return set(&in.Name.GivenName)
	case "name.familyname":
		return set(&in.Name.FamilyName)
	case "name":
		var name struct{ GivenName, FamilyName, Formatted string }
		if kind != "remove" && json.Unmarshal(op.Value, &name) != nil {
			return errors.New("name must be an object")
		}
		in.Name.GivenName, in.Name.FamilyName = name.GivenName, name.FamilyName
		if name.Formatted != "" {
			in.DisplayName = name.Formatted
		}
		return nil
	case "emails", `emails[type eq "work"].value`, `emails[primary eq true].value`:
		email := ""
		if kind != "remove" {
			if path == "emails" {
				var list []struct{ Value string }
				if json.Unmarshal(op.Value, &list) != nil {
					return errors.New("emails must be a list")
				}
				if len(list) > 0 {
					email = list[0].Value
				}
			} else if s, err := scimString(op.Value); err == nil {
				email = s
			} else {
				return err
			}
		}
		in.Emails = in.Emails[:0]
		if email != "" {
			in.Emails = append(in.Emails, struct {
				Value   string `json:"value"`
				Primary any    `json:"primary"`
				Type    string `json:"type"`
			}{email, true, "work"})
		}
		return nil
	}
	// Extension attributes (enterprise user and others) are not kept.
	if strings.HasPrefix(path, "urn:") || strings.HasPrefix(path, "title") || strings.HasPrefix(path, "preferredlanguage") || strings.HasPrefix(path, "locale") ||
		strings.HasPrefix(path, "phonenumbers") || strings.HasPrefix(path, "addresses") || strings.HasPrefix(path, "nickname") || strings.HasPrefix(path, "usertype") || strings.HasPrefix(path, "roles") {
		return nil
	}
	return errors.New("WeManageIt does not keep " + op.Path)
}

// scimGroup is a group a connector created.
type scimGroup struct {
	ID, Name, ExternalID string
	Version              int
	Created, Modified    time.Time
}

func (m *Module) loadScimGroup(ctx context.Context, q querier, c Connector, id string) (scimGroup, error) {
	var g scimGroup
	err := q.QueryRow(ctx, `SELECT id::text,name,external_id,version,created_at,updated_at FROM iam_groups WHERE id::text=$1 AND source='scim:'||$2`, id, c.ID).Scan(&g.ID, &g.Name, &g.ExternalID, &g.Version, &g.Created, &g.Modified)
	return g, err
}

func (m *Module) scimGroupJSON(ctx context.Context, r *http.Request, c Connector, g scimGroup, members bool) map[string]any {
	out := map[string]any{
		"schemas": []string{scimGroupSchema}, "id": g.ID, "displayName": g.Name,
		"meta": map[string]string{"resourceType": "Group", "created": g.Created.UTC().Format(time.RFC3339), "lastModified": g.Modified.UTC().Format(time.RFC3339),
			"location": scimBase(r) + "/Groups/" + g.ID, "version": fmt.Sprintf(`W/"%d"`, g.Version)},
	}
	if g.ExternalID != "" {
		out["externalId"] = g.ExternalID
	}
	if members {
		list := []map[string]string{}
		rows, err := m.DB.Query(ctx, `SELECT u.id::text,u.username FROM iam_group_members mem JOIN users u ON u.id=mem.user_id WHERE mem.group_id::text=$1 AND mem.source='scim:'||$2 ORDER BY u.username`, g.ID, c.ID)
		if err == nil {
			for rows.Next() {
				var id, name string
				if rows.Scan(&id, &name) == nil {
					list = append(list, map[string]string{"value": id, "display": name, "$ref": scimBase(r) + "/Users/" + id})
				}
			}
			rows.Close()
		}
		out["members"] = list
	}
	return out
}

func (m *Module) scimListGroups(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	where, args := `source='scim:'||$1`, []any{c.ID}
	if f := r.URL.Query().Get("filter"); f != "" {
		match := scimFilter.FindStringSubmatch(f)
		column := map[string]string{"displayname": "name", "externalid": "external_id", "id": "id::text"}
		if match == nil || column[strings.ToLower(match[1])] == "" {
			scimError(w, 400, "invalidFilter", "Filters are attribute eq \"value\" on displayName, externalId or id")
			return
		}
		where += ` AND ` + column[strings.ToLower(match[1])] + `=$2`
		args = append(args, strings.ReplaceAll(match[2], `\"`, `"`))
	}
	start, count := paging(r)
	var total int
	_ = m.DB.QueryRow(r.Context(), `SELECT count(*) FROM iam_groups WHERE `+where, args...).Scan(&total)
	args = append(args, count, start-1)
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,external_id,version,created_at,updated_at FROM iam_groups WHERE `+where+` ORDER BY created_at,id LIMIT $`+strconv.Itoa(len(args)-1)+` OFFSET $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		scimError(w, 500, "", "Could not list groups")
		return
	}
	list := []scimGroup{}
	for rows.Next() {
		var g scimGroup
		if rows.Scan(&g.ID, &g.Name, &g.ExternalID, &g.Version, &g.Created, &g.Modified) == nil {
			list = append(list, g)
		}
	}
	rows.Close()
	// excludedAttributes=members keeps large groups light, as clients ask.
	members := !strings.Contains(r.URL.Query().Get("excludedAttributes"), "members")
	resources := []map[string]any{}
	for _, g := range list {
		resources = append(resources, m.scimGroupJSON(r.Context(), r, c, g, members))
	}
	scimJSON(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": total, "itemsPerPage": len(resources), "startIndex": start, "Resources": resources})
}

func (m *Module) scimGetGroup(w http.ResponseWriter, r *http.Request) {
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	g, err := m.loadScimGroup(r.Context(), m.DB, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "Group not found")
		return
	}
	scimJSON(w, 200, m.scimGroupJSON(r.Context(), r, c, g, !strings.Contains(r.URL.Query().Get("excludedAttributes"), "members")))
}

type scimGroupInput struct {
	DisplayName string `json:"displayName"`
	ExternalID  string `json:"externalId"`
	Members     []struct {
		Value string `json:"value"`
	} `json:"members"`
}

// setMembers makes the connector's memberships of a group exactly these
// accounts (only ones it provisioned), and recomputes roles.
func (m *Module) setMembers(ctx context.Context, tx pgx.Tx, c Connector, group string, add, remove []string, replace bool) error {
	source := "scim:" + c.ID
	touched := map[string]bool{}
	if replace {
		rows, err := tx.Query(ctx, `DELETE FROM iam_group_members WHERE group_id::text=$1 AND source=$2 RETURNING user_id::text`, group, source)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				touched[id] = true
			}
		}
		rows.Close()
	}
	for _, id := range add {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_scim_users WHERE connector_id=$1 AND user_id::text=$2)`, c.ID, id).Scan(&owned); err != nil {
			return err
		}
		if !owned {
			return fmt.Errorf("member %s is not a user this connector provisioned", id)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO iam_group_members(group_id,user_id,source,added_by) VALUES($1::uuid,$2::uuid,$3,$4) ON CONFLICT DO NOTHING`, group, id, source, "scim:"+c.Name); err != nil {
			return err
		}
		touched[id] = true
	}
	for _, id := range remove {
		if _, err := tx.Exec(ctx, `DELETE FROM iam_group_members WHERE group_id::text=$1 AND user_id::text=$2 AND source=$3`, group, id, source); err != nil {
			return err
		}
		touched[id] = true
	}
	for id := range touched {
		if err := m.recomputeGroupRole(ctx, tx, id); err != nil && !errors.Is(err, errLastAdmin) {
			return err
		}
		_, _ = tx.Exec(ctx, `UPDATE users SET privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, id)
	}
	_, err := tx.Exec(ctx, `UPDATE iam_groups SET version=version+1,updated_at=now() WHERE id::text=$1`, group)
	return err
}

func (in *scimGroupInput) validate() error {
	in.DisplayName, in.ExternalID = strings.TrimSpace(in.DisplayName), strings.TrimSpace(in.ExternalID)
	switch {
	case in.DisplayName == "" || utf8.RuneCountInString(in.DisplayName) > 80:
		return errors.New("displayName must have 1–80 characters")
	case len(in.ExternalID) > 512:
		return errors.New("externalId is limited to 512 characters")
	}
	return nil
}

func memberIDs(in scimGroupInput) []string {
	out := []string{}
	for _, mem := range in.Members {
		if mem.Value != "" {
			out = append(out, mem.Value)
		}
	}
	return out
}

func (m *Module) scimCreateGroup(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	var in scimGroupInput
	if !readSCIM(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		scimError(w, 400, "invalidValue", err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var exists bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE lower(name)=lower($1)) OR ($2<>'' AND EXISTS(SELECT 1 FROM iam_groups WHERE source='scim:'||$3 AND external_id=$2))`, in.DisplayName, in.ExternalID, c.ID).Scan(&exists)
	if exists {
		scimError(w, 409, "uniqueness", "A group with that displayName or externalId already exists")
		return
	}
	id := platform.ID()
	_, err = tx.Exec(ctx, `INSERT INTO iam_groups(id,name,source,external_id,created_by) VALUES($1,$2,$3,$4,$5)`, id, in.DisplayName, "scim:"+c.ID, in.ExternalID, "scim:"+c.Name)
	if err == nil {
		err = m.setMembers(ctx, tx, c, id, memberIDs(in), nil, false)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, scimActor(c, "iam.scim.group.create", id, "success", map[string]any{"displayName": in.DisplayName, "members": len(in.Members)}))
	}
	if err != nil {
		scimError(w, 400, "invalidValue", err.Error())
		return
	}
	if err = tx.Commit(ctx); err != nil {
		scimError(w, 500, "", "Could not create the group")
		return
	}
	g, _ := m.loadScimGroup(ctx, m.DB, c, id)
	w.Header().Set("Location", scimBase(r)+"/Groups/"+id)
	scimJSON(w, 201, m.scimGroupJSON(ctx, r, c, g, true))
}

// scimWriteGroup runs a PUT or PATCH on a group in one transaction.
func (m *Module) scimWriteGroup(w http.ResponseWriter, r *http.Request, patch bool) {
	defer m.accessChanged(r.Context())
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	g, err := m.loadScimGroup(ctx, tx, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "Group not found")
		return
	}
	name, external := g.Name, g.ExternalID
	var add, remove []string
	replace := false
	if patch {
		var p scimPatch
		if !readSCIM(w, r, &p) {
			return
		}
		for _, op := range p.Operations {
			kind, path := strings.ToLower(op.Op), strings.ToLower(op.Path)
			switch {
			case path == "displayname" && kind != "remove":
				if name, err = scimString(op.Value); err != nil {
					scimError(w, 400, "invalidValue", "displayName must be a string")
					return
				}
			case path == "externalid":
				if kind == "remove" {
					external = ""
				} else if external, err = scimString(op.Value); err != nil {
					scimError(w, 400, "invalidValue", "externalId must be a string")
					return
				}
			case path == "" && kind != "remove":
				var attrs scimGroupInput
				if json.Unmarshal(op.Value, &attrs) != nil {
					scimError(w, 400, "invalidValue", "A patch without a path needs an object value")
					return
				}
				if attrs.DisplayName != "" {
					name = attrs.DisplayName
				}
				if attrs.Members != nil {
					add = append(add, memberIDs(attrs)...)
					replace = replace || kind == "replace"
				}
			case path == "members":
				var list []struct {
					Value string `json:"value"`
				}
				if len(op.Value) > 0 && json.Unmarshal(op.Value, &list) != nil {
					scimError(w, 400, "invalidValue", "members must be a list")
					return
				}
				ids := []string{}
				for _, mem := range list {
					ids = append(ids, mem.Value)
				}
				switch kind {
				case "add":
					add = append(add, ids...)
				case "replace":
					replace, add = true, ids
				case "remove":
					if len(ids) == 0 {
						replace, add = true, nil
					} else {
						remove = append(remove, ids...)
					}
				}
			case strings.HasPrefix(path, "members[value eq ") && kind == "remove":
				match := regexp.MustCompile(`^members\[value eq "([^"]+)"\]$`).FindStringSubmatch(op.Path)
				if match == nil {
					scimError(w, 400, "invalidPath", "Use members[value eq \"<id>\"]")
					return
				}
				remove = append(remove, match[1])
			default:
				scimError(w, 400, "invalidPath", "WeManageIt does not keep "+op.Path+" on groups")
				return
			}
		}
	} else {
		var in scimGroupInput
		if !readSCIM(w, r, &in) {
			return
		}
		name, external, add, replace = in.DisplayName, in.ExternalID, memberIDs(in), true
	}
	in := scimGroupInput{DisplayName: name, ExternalID: external}
	if err = in.validate(); err != nil {
		scimError(w, 400, "invalidValue", err.Error())
		return
	}
	if !strings.EqualFold(in.DisplayName, g.Name) {
		var taken bool
		_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE lower(name)=lower($1) AND id::text<>$2)`, in.DisplayName, g.ID).Scan(&taken)
		if taken {
			scimError(w, 409, "uniqueness", "Another group has that displayName")
			return
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE iam_groups SET name=$2,external_id=$3 WHERE id::text=$1`, g.ID, in.DisplayName, in.ExternalID); err == nil {
		err = m.setMembers(ctx, tx, c, g.ID, add, remove, replace)
	}
	if err == nil {
		err = platform.WriteAudit(ctx, tx, scimActor(c, "iam.scim.group.update", g.ID, "success", map[string]any{"displayName": in.DisplayName, "added": add, "removed": remove, "replaced": replace}))
	}
	if err != nil {
		scimError(w, 400, "invalidValue", err.Error())
		return
	}
	if err = tx.Commit(ctx); err != nil {
		scimError(w, 500, "", "Could not update the group")
		return
	}
	g, _ = m.loadScimGroup(ctx, m.DB, c, g.ID)
	scimJSON(w, 200, m.scimGroupJSON(ctx, r, c, g, true))
}

func (m *Module) scimReplaceGroup(w http.ResponseWriter, r *http.Request) {
	m.scimWriteGroup(w, r, false)
}
func (m *Module) scimPatchGroup(w http.ResponseWriter, r *http.Request) { m.scimWriteGroup(w, r, true) }

// scimDeleteGroup removes a group the connector created, with its
// memberships, permissions and role assignments.
func (m *Module) scimDeleteGroup(w http.ResponseWriter, r *http.Request) {
	defer m.accessChanged(r.Context())
	c, ok := m.connector(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	g, err := m.loadScimGroup(ctx, tx, c, r.PathValue("id"))
	if err != nil {
		scimError(w, 404, "", "Group not found")
		return
	}
	members := []string{}
	if rows, err := tx.Query(ctx, `SELECT user_id::text FROM iam_group_members WHERE group_id::text=$1`, g.ID); err == nil {
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				members = append(members, id)
			}
		}
		rows.Close()
	}
	for _, q := range []string{
		`DELETE FROM iam_permissions WHERE principal='group:'||$1`,
		`DELETE FROM iam_role_assignments WHERE principal='group:'||$1`,
		`DELETE FROM auth_role_mappings WHERE target='group:'||$1`,
		`DELETE FROM iam_groups WHERE id::text=$1`,
	} {
		if _, err = tx.Exec(ctx, q, g.ID); err != nil {
			scimError(w, 500, "", "Could not delete the group")
			return
		}
	}
	for _, id := range members {
		if err = m.recomputeGroupRole(ctx, tx, id); err != nil && !errors.Is(err, errLastAdmin) {
			scimError(w, 500, "", "Could not delete the group")
			return
		}
	}
	if err = platform.WriteAudit(ctx, tx, scimActor(c, "iam.scim.group.delete", g.ID, "success", map[string]string{"displayName": g.Name})); err != nil || tx.Commit(ctx) != nil {
		scimError(w, 500, "", "Could not delete the group")
		return
	}
	w.WriteHeader(204)
}

// scimMatch finds the account a connector provisioned for a provider
// sign-in whose identity claim carries its SCIM externalId.
func (m *Module) scimMatch(ctx context.Context, tx pgx.Tx, providerID string, claims map[string]any) string {
	for _, c := range scimCandidates(ctx, tx, providerID, claims) {
		// An account that holds more than viewer is never adopted by a
		// claim alone: an administrator links it.
		if !scimLinkable(c.role) {
			m.notifyUser(context.WithoutCancel(ctx), c.user, "warning", "SCIM account {user} needs an administrator to link it",
				"A sign-in through the provider names this SCIM-provisioned account, which has the "+c.role+" role. It was not linked automatically; an administrator can link it from the account's sign-in methods.")
			continue
		}
		return c.user
	}
	return ""
}

type scimCandidate struct{ user, role string }

// scimCandidates lists the accounts the provider's connectors provisioned
// whose externalId the sign-in's identity claim carries, and that have no
// identity from this provider yet.
func scimCandidates(ctx context.Context, q querier, providerID string, claims map[string]any) []scimCandidate {
	rows, err := q.Query(ctx, `SELECT id::text,identity_claim FROM auth_scim_connectors WHERE provider_id::text=$1 AND enabled AND identity_claim<>''`, providerID)
	if err != nil {
		return nil
	}
	type conn struct{ id, claim string }
	list := []conn{}
	for rows.Next() {
		var c conn
		if rows.Scan(&c.id, &c.claim) == nil {
			list = append(list, c)
		}
	}
	rows.Close()
	out := []scimCandidate{}
	for _, c := range list {
		value, ok := scalar(claimValue(claims, c.claim))
		if !ok || value == "" {
			continue
		}
		var found scimCandidate
		if q.QueryRow(ctx, `SELECT s.user_id::text,u.role FROM auth_scim_users s JOIN users u ON u.id=s.user_id WHERE s.connector_id::text=$1 AND s.external_id=$2
 AND NOT EXISTS(SELECT 1 FROM auth_identities i WHERE i.user_id=s.user_id AND i.provider_id::text=$3)`, c.id, value, providerID).Scan(&found.user, &found.role) == nil {
			out = append(out, found)
		}
	}
	return out
}

// scimLinkable says whether a SCIM-provisioned account with role may be
// linked at first sign-in without an administrator: only viewers.
func scimLinkable(role string) bool {
	return role == "viewer"
}

// ScimLinkRefusal is what a sign-in answers when scimNeedsApproval holds.
const ScimLinkRefusal = "This account holds more than viewer access; an administrator must link it to this provider"

// scimNeedsApproval reports whether a provider sign-in's identity claim
// names a SCIM-provisioned account that scimMatch refuses to adopt. Sign-in
// should then refuse with ScimLinkRefusal rather than provision another
// account.
func scimNeedsApproval(ctx context.Context, q querier, providerID string, claims map[string]any) bool {
	for _, c := range scimCandidates(ctx, q, providerID, claims) {
		if !scimLinkable(c.role) {
			return true
		}
	}
	return false
}

// errSCIMConflict is the one answer for any userName, externalId or email
// conflict, so a connector cannot learn which accounts or addresses exist.
var errSCIMConflict = errors.New("A user with that userName, externalId or email already exists")

func scimConflictError(w http.ResponseWriter, err error) {
	if err != nil {
		scimError(w, 503, "", "Storage unavailable")
		return
	}
	scimError(w, 409, "uniqueness", errSCIMConflict.Error())
}

// scimConflict reports whether another account than self holds the
// userName or email, or another of the connector's users the externalId.
// It runs before anything is written.
func scimConflict(ctx context.Context, q querier, c Connector, self string, in scimUserInput) (bool, error) {
	var taken bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(username)=lower($1) AND id::text<>$4)
 OR ($2<>'' AND EXISTS(SELECT 1 FROM auth_scim_users WHERE connector_id=$3 AND external_id=$2 AND user_id::text<>$4))`, in.UserName, in.ExternalID, c.ID, self).Scan(&taken); err != nil || taken {
		return taken, err
	}
	email := in.email()
	if email == "" {
		return false, nil
	}
	free, err := freeEmail(ctx, q, email, self)
	return err == nil && free == "", err
}

// externalIDChange refuses changing an externalId once it is set.
func externalIDChange(old, next string) error {
	if old != "" && strings.TrimSpace(next) != old {
		return errors.New("externalId cannot change once set")
	}
	return nil
}

func emailChanged(old, next string) bool {
	return !strings.EqualFold(strings.TrimSpace(old), strings.TrimSpace(next))
}

// voidForEmailChange ends what the old address could still be used for:
// sessions, sign-in challenges in flight and reset links sent to it.
func voidForEmailChange(ctx context.Context, tx pgx.Tx, id string) error {
	for _, q := range []string{
		`UPDATE users SET auth_epoch=auth_epoch+1 WHERE id::text=$1`,
		`DELETE FROM sessions WHERE user_id::text=$1`,
		`DELETE FROM auth_challenges WHERE user_id::text=$1`,
		`UPDATE auth_password_resets SET used_at=now() WHERE user_id::text=$1 AND used_at IS NULL`,
	} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

// tellEmailChanged tells the old address that a connector changed the
// account's email, or raises an identity alert when mail is not set up.
func (m *Module) tellEmailChanged(ctx context.Context, c Connector, old scimUser, next string) {
	ctx = context.WithoutCancel(ctx)
	message := "The email address of the WeManageIt account " + old.UserName + " was changed by the SCIM connector " + c.Name + "."
	if next == "" {
		message += " The account no longer has an email address."
	} else {
		message += " It is now " + next + "."
	}
	message += " Every session of the account was signed out and earlier password reset links stopped working. If you did not expect this, tell your administrator."
	if old.Email != "" {
		if s, err := m.mailServer(ctx); err == nil && s.Configured && m.SendMail != nil && m.send(ctx, s, old.Email, "Your WeManageIt email address changed", message) == nil {
			return
		}
	}
	m.notifyUser(ctx, old.ID, "info", "Email of {user} changed by SCIM", message)
}

// scimManaged reports whether a SCIM connector manages the account. Such
// an account signs in through its provider only: password resets and
// local passwords are refused. It fails closed.
func scimManaged(ctx context.Context, q querier, userID string) bool {
	var managed bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth_scim_users WHERE user_id::text=$1)`, userID).Scan(&managed); err != nil {
		return true
	}
	return managed
}

// ErrSCIMManaged is the answer when a local password is refused for a
// SCIM-managed account.
var ErrSCIMManaged = errors.New("A SCIM connector manages this account; it signs in through its identity provider")
