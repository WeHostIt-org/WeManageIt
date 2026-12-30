package duckdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/storage"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// A DuckDB script reaches the workspace through what its text asks for:
//
//	-- @use time_helpers          a macro library
//	-- @attach data               the data tables, as data.<schema>.<table>
//	-- @attach lake               the DuckLake tables, as lake.<table>
//	'storage://events/*.parquet'  the workspace's storage
//
// Core puts what connects them in front of the script. Everything it sets
// up is then locked: the script can use the connections but not read
// their passwords, and it reads and writes only the workspace's storage,
// its own arguments and result, and addresses on the web.

// Request and Prepared are what a DuckDB run asks and gets.
type (
	Request  = actions.DuckDBRequest
	Prepared = actions.DuckDBPrepared
)

var (
	annotations = regexp.MustCompile(`(?m)^[ \t]*--[ \t]*@(use|attach)[ \t]+(.+?)[ \t]*$`)
	// storageURL starts a path in the workspace's storage, as WeManageIt
	// and as Windmill write it.
	storageURL = regexp.MustCompile(`'(?:storage://|s3:///)`)
	// dotCommand is a command of DuckDB's shell, such as .read.
	dotCommand = regexp.MustCompile(`(?m)^\.[a-z]`)
	variable   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
)

// Literal quotes a text for SQL.
func Literal(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, "\x00", ""), "'", "''") + "'"
}

// Ident quotes a name for SQL.
func Ident(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func list(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// Uses reads which macro libraries and attachments a script asks for.
func Uses(script string) (macros, attach []string) {
	for _, a := range annotations.FindAllStringSubmatch(script, -1) {
		if a[1] == "use" {
			macros = append(macros, list(a[2])...)
		} else {
			attach = append(attach, list(a[2])...)
		}
	}
	return macros, attach
}

// StoragePath rewrites the script's storage paths to where a run finds
// them.
func StoragePath(script, workspace string) (string, bool) {
	out := storageURL.ReplaceAllString(script, "'"+storage.GatewayURL(workspace, ""))
	return out, out != script
}

// file is the storage key of a file reference ({"s3": key}), or "".
func file(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	key, _ := m["s3"].(string)
	return key
}

// Prepare puts in front of a script what it asks for. A script that asks
// for nothing runs as it is.
func (m *Module) Prepare(ctx context.Context, in Request) (Prepared, error) {
	macros, attach := Uses(in.Script)
	script, files := StoragePath(in.Script, in.Workspace)
	vars, inputs := variables(in.Arguments, in.Workspace)
	files = files || inputs
	for _, a := range attach {
		if a != "data" && a != "lake" {
			return Prepared{}, fmt.Errorf("-- @attach is data or lake, not %s", a)
		}
	}
	lake, data := slices.Contains(attach, "lake"), slices.Contains(attach, "data")
	if len(macros) == 0 && !files && !lake && !data {
		return Prepared{Script: vars + script}, nil
	}
	var b strings.Builder
	b.WriteString(".bail on\n")
	connected := files || lake || data
	if connected {
		if dotCommand.MatchString(script) {
			return Prepared{}, errors.New("A script that uses the workspace's data has no commands of DuckDB's shell, such as .read or .shell")
		}
		if err := m.allowed(ctx, in); err != nil {
			return Prepared{}, err
		}
		// A container keeps extensions in a volume of its own, a worker in
		// DuckDB's usual folder. DuckDB checks their signature either way.
		if in.Dir == "/work" {
			fmt.Fprintf(&b, "SET extension_directory=%s;\n", Literal(actions.DuckDBExtensions))
		}
	}
	if files || lake {
		if err := m.storage(&b, in); err != nil {
			return Prepared{}, err
		}
	}
	if data || lake {
		dsn, _, err := m.Data.DSN(ctx, in.Workspace, in.Job)
		if err != nil {
			return Prepared{}, err
		}
		attachment, err := postgres(&b, dsn)
		if err != nil {
			return Prepared{}, err
		}
		if data {
			fmt.Fprintf(&b, "ATTACH %s AS data (TYPE postgres, SECRET wmi_data);\n", Literal(attachment))
		}
		if lake {
			c, err := m.config(ctx, in.Workspace)
			if err != nil {
				return Prepared{}, err
			}
			if !c.Configured {
				return Prepared{}, errors.New("This workspace keeps no DuckLake tables yet; a workspace admin turns them on under Pipelines")
			}
			fmt.Fprintf(&b, "INSTALL ducklake; LOAD ducklake;\nCREATE SECRET wmi_lake (TYPE ducklake, METADATA_PATH %s, METADATA_SCHEMA %s, DATA_PATH %s, METADATA_PARAMETERS MAP {'TYPE': 'postgres', 'SECRET': 'wmi_data'});\nATTACH 'ducklake:wmi_lake' AS lake;\n",
				Literal(attachment), Literal(c.Schema), Literal(storage.GatewayURL(in.Workspace, c.Folder+"/")))
		}
	}
	if err := m.macros(ctx, &b, in.Workspace, macros); err != nil {
		return Prepared{}, err
	}
	if connected {
		// DuckDB writes a result again beside the first one, as tmp_….
		dir := strings.TrimRight(in.Dir, "/")
		fmt.Fprintf(&b, "SET allowed_paths=[%s, %s, %s];\nSET allowed_directories=[%s, 'https://', 'http://'];\nSET enable_external_access=false;\nSET lock_configuration=true;\n",
			Literal(dir+"/args.json"), Literal(dir+"/result.json"), Literal(dir+"/tmp_result.json"), Literal(storage.GatewayURL(in.Workspace, "")))
	}
	return Prepared{Script: b.String() + vars + script, Extensions: connected}, nil
}

// allowed checks that who runs a script may write in the workspace. (Its
// authors develop there, or they could not have saved it.)
func (m *Module) allowed(ctx context.Context, in Request) error {
	var u platform.User
	if m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, in.UserID).Scan(&u.ID, &u.Username, &u.Role) != nil {
		return errors.New("The person this runs as has no active account")
	}
	if role := workspaces.Role(ctx, m.DB, in.Workspace, u); role == "" || role == "viewer" {
		return errors.New("Operators, developers and workspace admins run scripts that use the workspace's data")
	}
	return nil
}

// storage signs the script in to the workspace's storage, at Core.
func (m *Module) storage(b *strings.Builder, in Request) error {
	u, err := url.Parse(in.API)
	if err != nil || u.Host == "" {
		return errors.New("Set the public address of WeManageIt under Sign-In Settings: the script reaches the workspace's storage there")
	}
	fmt.Fprintf(b, "INSTALL httpfs; LOAD httpfs;\nCREATE SECRET wmi_storage (TYPE s3, KEY_ID 'run', SECRET 'run', SESSION_TOKEN %s, ENDPOINT %s, URL_STYLE 'path', USE_SSL %t, SCOPE %s);\n",
		Literal(in.Token), Literal(u.Host), u.Scheme == "https", Literal("s3://"+storage.GatewayBucket))
	return nil
}

// postgres declares the data tables' connection as a secret, which SQL
// cannot read back, and returns what of it is not secret.
func postgres(b *strings.Builder, dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil || u.Hostname() == "" {
		return "", errors.New("The data tables resource is not a valid connection")
	}
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	password, _ := u.User.Password()
	fmt.Fprintf(b, "INSTALL postgres; LOAD postgres;\nCREATE SECRET wmi_data (TYPE postgres, HOST %s, PORT %s, DATABASE %s, USER %s, PASSWORD %s);\n",
		Literal(u.Hostname()), port, Literal(strings.TrimPrefix(u.Path, "/")), Literal(u.User.Username()), Literal(password))
	if mode := u.Query().Get("sslmode"); regexp.MustCompile(`^[a-z-]+$`).MatchString(mode) {
		return "sslmode=" + mode, nil
	}
	return "", nil
}

// macros defines the libraries a script uses, in its own database.
func (m *Module) macros(ctx context.Context, b *strings.Builder, workspace string, names []string) error {
	for _, n := range names {
		var script string
		if m.DB.QueryRow(ctx, `SELECT script FROM duckdb_macros WHERE workspace_id::text=$1 AND name=$2`, workspace, n).Scan(&script) != nil {
			return fmt.Errorf("This workspace has no macro library named %s", n)
		}
		b.WriteString(strings.TrimRight(strings.TrimSpace(script), ";") + ";\n")
	}
	return nil
}

// variables sets a run's inputs as variables, which getvariable('name')
// reads; a file input becomes its path. Files says whether there is one.
func variables(args map[string]any, workspace string) (out string, files bool) {
	names := make([]string, 0, len(args))
	for n := range args {
		if variable.MatchString(n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		value := "NULL"
		switch v := args[n].(type) {
		case nil:
		case string:
			value = Literal(v)
		case bool, float64, int, int64, json.Number:
			value = fmt.Sprint(v)
			if f, ok := v.(float64); ok {
				raw, _ := json.Marshal(f)
				value = string(raw)
			}
		default:
			if key := file(v); key != "" {
				value, files = Literal(storage.GatewayURL(workspace, key)), true
				break
			}
			raw, _ := json.Marshal(v)
			value = Literal(string(raw)) + "::JSON"
		}
		fmt.Fprintf(&b, "SET VARIABLE %s = %s;\n", Ident(n), value)
	}
	return b.String(), files
}
