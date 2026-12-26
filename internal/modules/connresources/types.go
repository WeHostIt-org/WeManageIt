package connresources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// Type is a resource type: the fields a resource of the type holds, as a
// JSON Schema object (the subset Action inputs use). Fields with the
// password format are secret: they are sealed and never returned.
type Type struct {
	ID string `json:"id"`
	// WorkspaceID is empty for built-in types.
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Schema      *actions.Schema `json:"schema"`
	Builtin     bool            `json:"builtin"`
	// Testable types can check a resource's connection.
	Testable bool `json:"testable"`
	// Credential types are Credentials v2 types: Flow nodes pick them and
	// Core adds them to requests at egress (credentials.go).
	Credential bool `json:"credential"`
	// Plugin is the plugin a credential type comes from, and Auth how Core
	// sends it (plugin API 7, plugintypes.go).
	Plugin string `json:"plugin,omitempty"`
	// Kind is the built-in kind a plugin type behaves as: oauth2 or plugin.
	Kind      string      `json:"kind,omitempty"`
	Auth      *PluginAuth `json:"-"`
	Version   int         `json:"version"`
	UpdatedAt *time.Time  `json:"updatedAt"`
	UpdatedBy string      `json:"updatedBy"`
}

// TypeInput creates or updates a custom resource type.
type TypeInput struct {
	WorkspaceID string          `json:"workspaceId"`
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Schema      *actions.Schema `json:"schema"`
	Version     int             `json:"version"`
}

var typeName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func str(title, description string) *actions.Schema {
	return &actions.Schema{Type: "string", Title: title, Description: description}
}
func secret(title, description string) *actions.Schema {
	return &actions.Schema{Type: "string", Title: title, Description: description, Format: "password"}
}
func num(title string, def float64) *actions.Schema {
	return &actions.Schema{Type: "integer", Title: title, Default: def}
}
func flag(title, description string) *actions.Schema {
	return &actions.Schema{Type: "boolean", Title: title, Description: description}
}

// auth is a database's authentication; aws offers AWS IAM.
func auth(aws bool) *actions.Schema {
	choices := []any{"password", "entra-id", "dynamic"}
	if aws {
		choices = []any{"password", "aws-iam", "entra-id", "dynamic"}
	}
	return &actions.Schema{Type: "string", Title: "Authentication", Enum: choices, Default: "password",
		Description: "aws-iam signs in to RDS or Aurora with an aws resource; entra-id signs in to Azure with an entra_id resource; dynamic borrows a short-lived account from a secrets backend for each run."}
}

// identityField names the aws or entra_id resource a cloud identity uses.
func identityField() *actions.Schema {
	return str("Identity", "For aws-iam or entra-id: $res:<the aws or entra_id resource>.")
}

// backendField and roleField say where dynamic borrows its account.
func backendField() *actions.Schema {
	return str("Secrets backend", "For dynamic: the OpenBao or Vault backend's name.")
}
func roleField() *actions.Schema {
	return str("Database role", "For dynamic: <mount>/<role>, as an administrator listed it on the backend.")
}

func object(order []string, required []string, props map[string]*actions.Schema) *actions.Schema {
	return &actions.Schema{Type: "object", Properties: props, Order: order, Required: required}
}

// Builtins are the resource types every workspace has.
var Builtins = []Type{
	{Name: "postgresql", Title: "PostgreSQL", Description: "A PostgreSQL database.", Testable: true,
		Schema: object([]string{"host", "port", "user", "auth", "password", "identity", "backend", "role", "dbname", "sslmode"}, []string{"host", "dbname"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 5432), "user": str("User", ""), "password": secret("Password", ""), "dbname": str("Database", ""),
			"sslmode": {Type: "string", Title: "TLS", Enum: []any{"disable", "prefer", "require", "verify-ca", "verify-full"}, Default: "prefer"},
			"auth":    auth(true), "identity": identityField(), "backend": backendField(), "role": roleField(),
		})},
	{Name: "mysql", Title: "MySQL", Description: "A MySQL or MariaDB database.", Testable: true,
		Schema: object([]string{"host", "port", "user", "auth", "password", "identity", "backend", "role", "database", "tls"}, []string{"host", "database"}, map[string]*actions.Schema{
			"auth": auth(true), "identity": identityField(), "backend": backendField(), "role": roleField(),
			"host": str("Host", ""), "port": num("Port", 3306), "user": str("User", ""), "password": secret("Password", ""), "database": str("Database", ""),
			"tls": flag("TLS", "Connect over TLS."),
		})},
	{Name: "mssql", Title: "Microsoft SQL Server", Description: "A SQL Server or Azure SQL database.", Testable: true,
		Schema: object([]string{"host", "port", "user", "auth", "password", "identity", "backend", "role", "database", "encrypt"}, []string{"host", "database"}, map[string]*actions.Schema{
			"auth": auth(false), "identity": identityField(), "backend": backendField(), "role": roleField(),
			"host": str("Host", ""), "port": num("Port", 1433), "user": str("User", ""), "password": secret("Password", ""), "database": str("Database", ""),
			"encrypt": {Type: "string", Title: "Encryption", Enum: []any{"true", "false", "strict"}, Default: "true"},
		})},
	{Name: "entra_id", Title: "Entra ID app", Description: "An app registration in Microsoft Entra ID, signing in with its client secret; Azure databases use it as their identity.",
		Schema: object([]string{"tenantId", "clientId", "clientSecret", "authorityHost", "allowPrivate"}, []string{"tenantId", "clientId", "clientSecret"}, map[string]*actions.Schema{
			"tenantId": str("Tenant ID", ""), "clientId": str("Client ID", ""), "clientSecret": secret("Client secret", ""),
			"authorityHost": str("Authority host", "For sovereign clouds; https://login.microsoftonline.com when empty. It has to be https."),
			"allowPrivate":  flag("Allow Private Addresses", "For an authority host in a private network, or when Core reaches it through an outgoing proxy. Only administrators turn it on."),
		})},
	{Name: "s3", Title: "S3 bucket", Description: "An Amazon S3 bucket, or a bucket on an S3-compatible store such as Cloudflare R2 or MinIO.", Testable: true,
		Schema: object([]string{"bucket", "region", "endpoint", "accessKeyId", "secretAccessKey", "pathStyle"}, []string{"bucket", "accessKeyId", "secretAccessKey"}, map[string]*actions.Schema{
			"bucket": str("Bucket", ""), "region": {Type: "string", Title: "Region", Default: "us-east-1"},
			"endpoint":    str("Endpoint", "Leave empty for Amazon S3; for R2 or MinIO, the store's address."),
			"accessKeyId": str("Access key ID", ""), "secretAccessKey": secret("Secret access key", ""),
			"pathStyle": flag("Path-style addresses", "Name the bucket in the path, as MinIO needs."),
		})},
	{Name: "azure_blob", Title: "Azure Blob Storage", Description: "A container in an Azure storage account.",
		Schema: object([]string{"accountName", "accountKey", "container", "endpoint"}, []string{"accountName", "accountKey", "container"}, map[string]*actions.Schema{
			"accountName": str("Storage account", ""), "accountKey": secret("Account key", ""), "container": str("Container", ""),
			"endpoint": str("Endpoint", "Leave empty for https://<account>.blob.core.windows.net."),
		})},
	{Name: "gcs", Title: "Google Cloud Storage", Description: "A Google Cloud Storage bucket, with a service account key.",
		Schema: object([]string{"bucket", "serviceAccountKey", "endpoint"}, []string{"bucket", "serviceAccountKey"}, map[string]*actions.Schema{
			"bucket": str("Bucket", ""), "serviceAccountKey": secret("Service account key (JSON)", ""),
			"endpoint": str("Endpoint", "Leave empty for https://storage.googleapis.com."),
		})},
	{Name: "aws", Title: "AWS credentials", Description: "An AWS access key, for AWS APIs.",
		Schema: object([]string{"region", "accessKeyId", "secretAccessKey", "sessionToken"}, []string{"region", "accessKeyId", "secretAccessKey"}, map[string]*actions.Schema{
			"region": str("Region", ""), "accessKeyId": str("Access key ID", ""), "secretAccessKey": secret("Secret access key", ""), "sessionToken": secret("Session token", "Only for temporary credentials."),
		})},
	{Name: "http", Title: "HTTP API", Description: "An HTTP API with a base address and an authorization header.", Testable: true,
		Schema: object([]string{"baseUrl", "authorization"}, []string{"baseUrl"}, map[string]*actions.Schema{
			"baseUrl": {Type: "string", Title: "Base address", Format: "uri"}, "authorization": secret("Authorization header", "For example: Bearer <token>."),
		})},
	{Name: "smtp", Title: "SMTP server", Description: "An SMTP server for sending email.",
		Schema: object([]string{"host", "port", "user", "password", "from", "tls"}, []string{"host"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 587), "user": str("User", ""), "password": secret("Password", ""), "from": {Type: "string", Title: "From", Format: "email"},
			"tls": flag("Implicit TLS", "Connect with TLS from the start (port 465) instead of STARTTLS."),
		})},
	{Name: "redis", Title: "Redis", Description: "A Redis or Valkey server.",
		Schema: object([]string{"host", "port", "user", "password", "database", "tls"}, []string{"host"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 6379), "user": str("User", ""), "password": secret("Password", ""), "database": num("Database", 0), "tls": flag("TLS", ""),
		})},
	{Name: "mongodb", Title: "MongoDB", Description: "A MongoDB database, by connection string.",
		Schema: object([]string{"connectionString", "database"}, []string{"connectionString"}, map[string]*actions.Schema{
			"connectionString": secret("Connection string", "mongodb:// or mongodb+srv://"), "database": str("Database", ""),
		})},
	{Name: "kafka", Title: "Kafka", Description: "A Kafka cluster, or a Kafka-compatible one such as Redpanda.",
		Schema: object([]string{"brokers", "sasl", "user", "password", "tls"}, []string{"brokers"}, map[string]*actions.Schema{
			"brokers": str("Brokers", "host:port of one or more brokers, separated by commas."),
			"sasl":    {Type: "string", Title: "SASL", Enum: []any{"none", "plain", "scram-sha-256", "scram-sha-512"}, Default: "none"},
			"user":    str("User", ""), "password": secret("Password", ""), "tls": flag("TLS", "Connect over TLS, checking the brokers' certificates."),
		})},
	{Name: "amqp", Title: "RabbitMQ (AMQP)", Description: "A RabbitMQ or other AMQP 0-9-1 broker.",
		Schema: object([]string{"host", "port", "vhost", "user", "password", "tls"}, []string{"host"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 5672), "vhost": str("Virtual host", "Empty is /."),
			"user": str("User", ""), "password": secret("Password", ""), "tls": flag("TLS", "Connect over TLS (usually port 5671), checking the broker's certificate."),
		})},
	{Name: "mqtt", Title: "MQTT broker", Description: "An MQTT 3.1.1 broker, such as Mosquitto, EMQX or HiveMQ.",
		Schema: object([]string{"host", "port", "user", "password", "tls"}, []string{"host"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 1883), "user": str("User", ""), "password": secret("Password", ""),
			"tls": flag("TLS", "Connect over TLS (usually port 8883), checking the broker's certificate."),
		})},
	{Name: "oracledb", Title: "Oracle Database", Description: "An Oracle Database, by host and service name.",
		Schema: object([]string{"host", "port", "service", "user", "password", "tls"}, []string{"host", "service", "user"}, map[string]*actions.Schema{
			"host": str("Host", ""), "port": num("Port", 1521), "service": str("Service name", "Such as ORCLPDB1 or FREEPDB1."),
			"user": str("User", ""), "password": secret("Password", ""), "tls": flag("TLS", "Connect over TCPS, checking the server's certificate."),
		})},
}

func builtin(name string) (Type, bool) {
	for _, t := range Builtins {
		if t.Name == name {
			t.Builtin = true
			return t, true
		}
	}
	return pluginType(name)
}

// SecretFields lists a schema's secret fields.
func SecretFields(s *actions.Schema) []string {
	out := []string{}
	if s == nil {
		return out
	}
	for _, n := range s.Names() {
		if s.Properties[n].Format == "password" {
			out = append(out, n)
		}
	}
	return out
}

const typeColumns = `id::text,workspace_id::text,name,title,description,schema,version,updated_at,updated_by`

func scanType(row pgx.Row) (Type, error) {
	var t Type
	var raw []byte
	var at time.Time
	err := row.Scan(&t.ID, &t.WorkspaceID, &t.Name, &t.Title, &t.Description, &raw, &t.Version, &at, &t.UpdatedBy)
	if err == nil {
		t.UpdatedAt = &at
		err = json.Unmarshal(raw, &t.Schema)
	}
	return t, err
}

// typeOf finds a type by name: built in, or custom in the workspace.
func (m *Module) typeOf(ctx context.Context, workspace, name string) (Type, error) {
	if t, ok := builtin(name); ok {
		return t, nil
	}
	t, err := scanType(m.DB.QueryRow(ctx, `SELECT `+typeColumns+` FROM resource_types WHERE workspace_id::text=$1 AND name=$2`, workspace, name))
	if err != nil {
		return Type{}, errors.New("There is no resource type " + name + " in this workspace")
	}
	return t, nil
}

func (m *Module) listTypes(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	if workspace == "" {
		workspace = workspaces.DefaultID
	}
	if _, ok := m.member(w, r, workspace); !ok {
		return
	}
	out := []Type{}
	for _, t := range Builtins {
		t.Builtin = true
		out = append(out, t)
	}
	out = append(out, PluginTypes()...)
	rows, err := m.DB.Query(r.Context(), `SELECT `+typeColumns+` FROM resource_types WHERE workspace_id::text=$1 ORDER BY name`, workspace)
	if err != nil {
		platform.Error(w, 500, "Could not load resource types")
		return
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanType(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read resource types")
			return
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveType(w http.ResponseWriter, r *http.Request) {
	var in TypeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	ctx := r.Context()
	if id != "" {
		if err := m.DB.QueryRow(ctx, `SELECT workspace_id::text FROM resource_types WHERE id::text=$1`, id).Scan(&in.WorkspaceID); err != nil {
			platform.Error(w, 404, "Resource type not found")
			return
		}
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = workspaces.DefaultID
	}
	role, ok := m.member(w, r, in.WorkspaceID)
	if !ok {
		return
	}
	if !develops(role) {
		platform.Error(w, 403, "Workspace developers and admins define resource types")
		return
	}
	in.Name, in.Title = strings.TrimSpace(in.Name), strings.TrimSpace(in.Title)
	switch {
	case !typeName.MatchString(in.Name):
		platform.Error(w, 400, "Name the type in lower case: letters, digits and underscores, starting with a letter")
		return
	case utf8.RuneCountInString(in.Title) > 80 || utf8.RuneCountInString(in.Description) > 500:
		platform.Error(w, 400, "Keep the title to 80 and the description to 500 characters")
		return
	case in.Schema == nil || len(in.Schema.Properties) == 0:
		platform.Error(w, 400, "Describe at least one field")
		return
	}
	if _, isBuiltin := builtin(in.Name); isBuiltin {
		platform.Error(w, 409, in.Name+" is a built-in type")
		return
	}
	in.Schema.Type = "object"
	if err := in.Schema.Validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for _, n := range in.Schema.Names() {
		if p := in.Schema.Properties[n]; p.Format == "password" && p.Type != "string" {
			platform.Error(w, 400, n+": secret fields are text")
			return
		}
	}
	if in.Title == "" {
		in.Title = in.Name
	}
	raw, _ := json.Marshal(in.Schema)
	u := workspaces.Caller(r.Context())
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Resource storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO resource_types(id,workspace_id,name,title,description,schema,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			id, in.WorkspaceID, in.Name, in.Title, in.Description, raw, u.Username)
	} else {
		var tag interface{ RowsAffected() int64 }
		tag, err = tx.Exec(ctx, `UPDATE resource_types SET name=$2,title=$3,description=$4,schema=$5,version=version+1,updated_at=now(),updated_by=$6 WHERE id::text=$1 AND version=$7`,
			id, in.Name, in.Title, in.Description, raw, u.Username, in.Version)
		if err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "Someone changed this type; reload it")
			return
		}
	}
	if err != nil {
		platform.Error(w, 409, "A resource type named "+in.Name+" already exists in this workspace")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "resource.type.save", id, "success", nil, map[string]string{"name": in.Name}); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the type")
		return
	}
	t, err := scanType(m.DB.QueryRow(ctx, `SELECT `+typeColumns+` FROM resource_types WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not load the type")
		return
	}
	platform.JSON(w, 200, t)
}

func (m *Module) removeType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var workspace, name string
	if err := m.DB.QueryRow(ctx, `SELECT workspace_id::text,name FROM resource_types WHERE id::text=$1`, r.PathValue("id")).Scan(&workspace, &name); err != nil {
		platform.Error(w, 404, "Resource type not found")
		return
	}
	role, ok := m.member(w, r, workspace)
	if !ok {
		return
	}
	if !develops(role) {
		platform.Error(w, 403, "Workspace developers and admins define resource types")
		return
	}
	var used int
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM connection_resources WHERE workspace_id::text=$1 AND type=$2`, workspace, name).Scan(&used)
	if used > 0 {
		platform.Error(w, 409, "Resources still use this type; delete or retype them first")
		return
	}
	if _, err := m.DB.Exec(ctx, `DELETE FROM resource_types WHERE id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not delete the type")
		return
	}
	platform.Audit(m.DB, r, "resource.type.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func develops(role string) bool {
	return slices.Contains([]string{"owner", "admin", "developer"}, role)
}
