package secrets

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
)

// Usage is one thing that uses a secret. It names the consumer, never the
// value.
type Usage struct {
	Kind     string `json:"kind"`
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	Detail   string `json:"detail"`
	// Redeploy: it reads the secret only when it is deployed, so a changed
	// value needs a redeploy. The rest read it on every run.
	Redeploy bool   `json:"redeploy"`
	secret   string // source:ref
}

// Consumer kinds that hold a copy of the value until they are deployed
// again.
func copies(kind string) bool { return kind == "stack" || kind == "container" }

// document is a table whose rows name secrets inside a JSON document or a
// text, sealed or not.
type document struct{ kind, table, ref, name, workspace, server, body, where string }

var documents = []document{
	{kind: "flow", table: "flows", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "t.definition"},
	{kind: "procedure", table: "procedures", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "t.definition::text"},
	{kind: "action", table: "actions", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "t.settings::text"},
	{kind: "app", table: "apps", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "t.tables::text"},
	{kind: "trigger", table: "event_triggers", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "jsonb_build_object('connection',t.secret,'config',t.config)::text"},
	{kind: "backup_repository", table: "backup_repositories", ref: "t.id::text", name: "t.name", body: "jsonb_build_object('passwordSecret',t.password_secret,'env',t.shared_env)::text"},
	{kind: "credential", table: "connection_resources", ref: "t.id::text", name: "t.name", workspace: "t.workspace_id::text", body: "t.value::text"},
	{kind: "infrastructure", table: "iac_variables", ref: "t.id::text", name: "t.name", body: "jsonb_build_object('connection',t.reference)::text", where: "t.source='reference'"},
	{kind: "infrastructure", table: "iac_environments", ref: "t.id::text", name: "t.name", body: "jsonb_build_object('credential',t.credential_id)::text", where: "t.credential_id<>''"},
	{kind: "remote_connection", table: "remote_connections", ref: "t.id::text", name: "t.name", server: "t.environment_id", body: "jsonb_build_object('credential',t.credential_id)::text", where: "t.credential_id<>''"},
	{kind: "plugin", table: "plugins", ref: "t.id", name: "COALESCE(t.manifest->>'name',t.id)", body: "t.connection", where: "t.connection<>''"},
	{kind: "plugin", table: "plugin_connections", ref: "t.id::text", name: "COALESCE((SELECT p.manifest->>'name' FROM plugins p WHERE p.id=t.plugin),t.plugin)||': '||t.name", workspace: "COALESCE(t.workspace_id::text,'')", body: "t.connection", where: "t.connection<>''"},
	{kind: "ssh_server", table: "ssh_servers", ref: "t.id::text", name: "t.name", server: "COALESCE(t.environment_id::text,'')", body: "jsonb_build_object('credential',t.credential_id::text)::text"},
}

// bindingKeys are the JSON fields whose strings are names of Shared
// Configuration values, on their own or as a map's values.
var bindingKeys = map[string]bool{"env": true, "bindings": true, "sharedValues": true, "connection": true, "ssh": true, "passwordSecret": true, "secret": true}

var (
	sharedRef   = regexp.MustCompile(`\$var:([A-Za-z_][A-Za-z0-9_]{0,127})`)
	resourceRef = regexp.MustCompile(`\$res:([A-Za-z0-9][A-Za-z0-9_./-]{0,127})`)
	braceRef    = regexp.MustCompile(`\$\{secret:([A-Za-z_][A-Za-z0-9_]{0,127})\}`)
	backendRef  = regexp.MustCompile(`(?:bao|azurekv|awssm)://[^\s"'\\<>]+`)
)

// index finds inventory entries by the ways documents name them.
type index struct {
	shared      map[string]bool   // name
	credentials map[string]bool   // id
	named       map[string]string // workspace/name to id
}

func newIndex(all []found) index {
	x := index{map[string]bool{}, map[string]bool{}, map[string]string{}}
	for _, f := range all {
		switch f.source {
		case SourceShared:
			x.shared[f.ref] = true
		case SourceCredential:
			x.credentials[f.ref] = true
			x.named[f.workspace+"/"+f.name] = f.ref
		}
	}
	return x
}

// references lists the secrets a document names: "shared:NAME",
// "credential:ID" and "reference:bao://..." or another backend's.
func (x index) references(workspace, body string) []string {
	hits := map[string]bool{}
	inText := func(s string) {
		for _, m := range sharedRef.FindAllStringSubmatch(s, -1) {
			if x.shared[m[1]] {
				hits[SourceShared+":"+m[1]] = true
			}
		}
		for _, m := range resourceRef.FindAllStringSubmatch(s, -1) {
			if id, ok := x.named[workspace+"/"+m[1]]; ok {
				hits[SourceCredential+":"+id] = true
			}
		}
		for _, m := range backendRef.FindAllString(s, -1) {
			if r, err := secretref.Parse(strings.TrimRight(m, ".,;)")); err == nil {
				hits[SourceReference+":"+r.String()] = true
			}
		}
	}
	var walk func(v any, bound bool)
	walk = func(v any, bound bool) {
		switch v := v.(type) {
		case string:
			if x.credentials[v] {
				hits[SourceCredential+":"+v] = true
			}
			if bound && x.shared[v] {
				hits[SourceShared+":"+v] = true
			}
			inText(v)
		case []any:
			for _, e := range v {
				walk(e, bound)
			}
		case map[string]any:
			for k, e := range v {
				walk(e, bindingKeys[k] || bound && k != "$sealed")
			}
		}
	}
	var doc any
	if json.Unmarshal([]byte(body), &doc) == nil {
		walk(doc, false)
	} else {
		inText(body)
	}
	out := make([]string, 0, len(hits))
	for h := range hits {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// unseal opens a sealed document and passes a plain one through.
func (m *Module) unseal(body string) string {
	if body == "" || strings.HasPrefix(body, "{") || strings.HasPrefix(body, "[") {
		return body
	}
	if plain, err := m.Vault.Open(body); err == nil {
		return plain
	}
	return body
}

// collectUsages reads every consumer Core knows. It returns the usages,
// the backend references they name, the Servers whose containers were
// read, and by source:ref why a binding is broader than it needs to be.
func (m *Module) collectUsages(ctx context.Context, exists, tenanted map[string]bool, all []found) (usages []Usage, refs, complete []string, broad map[string][]string, err error) {
	broad = map[string][]string{}
	used := map[string]bool{} // source:ref|workspace
	x := newIndex(all)
	seen, seenRef := map[string]bool{}, map[string]bool{}
	add := func(u Usage) {
		key := u.secret + "|" + u.Kind + "|" + u.Ref
		if seen[key] {
			return
		}
		seen[key] = true
		if r, ok := strings.CutPrefix(u.secret, SourceReference+":"); ok && !seenRef[r] {
			seenRef[r] = true
			refs = append(refs, r)
		}
		usages = append(usages, u)
	}
	for _, f := range all {
		// A Shared Configuration value of type reference uses the secret
		// in the backend.
		if f.source == SourceShared && f.reference {
			for _, h := range x.references("", f.detail) {
				add(Usage{Kind: "shared", Ref: f.ref, Name: f.name, secret: h})
			}
		}
	}
	files, err := m.fileUsages(ctx, x.shared)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("could not read config files: %w", err)
	}
	for _, u := range files {
		add(u)
	}
	inGit, err := m.mentionUsages(ctx, x)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, u := range inGit {
		add(u)
	}
	filter := func(table, where string) string {
		if tenanted[table] {
			where = "t.tenant_id=" + tenant.Platform.String() + " AND " + or(where, "true")
		}
		return or(where, "true")
	}
	for _, d := range documents {
		if !exists[d.table] {
			continue
		}
		rows, err := m.DB.Query(ctx, fmt.Sprintf(`SELECT %s,%s,%s,%s,%s FROM %s t WHERE %s`,
			d.ref, d.name, or(d.workspace, "''"), or(d.server, "''"), d.body, pgx.Identifier{d.table}.Sanitize(), filter(d.table, d.where)))
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("could not read %s: %w", d.table, err)
		}
		for rows.Next() {
			u := Usage{Kind: d.kind}
			var workspace, body string
			if err = rows.Scan(&u.Ref, &u.Name, &workspace, &u.ServerID, &body); err != nil {
				rows.Close()
				return nil, nil, nil, nil, err
			}
			for _, h := range x.references(workspace, m.unseal(body)) {
				used[h+"|"+workspace] = true
				if h != SourceCredential+":"+u.Ref || d.kind != "credential" {
					u.secret = h
					add(u)
				}
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	// A schedule uses what its Procedure uses.
	if exists["schedules"] {
		rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.name,t.procedure_id::text FROM schedules t WHERE `+filter("schedules", ""))
		if err != nil {
			return nil, nil, nil, nil, err
		}
		type schedule struct{ id, name string }
		by := map[string][]schedule{}
		for rows.Next() {
			var s schedule
			var procedure string
			if err = rows.Scan(&s.id, &s.name, &procedure); err != nil {
				rows.Close()
				return nil, nil, nil, nil, err
			}
			by[procedure] = append(by[procedure], s)
		}
		rows.Close()
		for _, u := range append([]Usage{}, usages...) {
			if u.Kind == "procedure" {
				for _, s := range by[u.Ref] {
					add(Usage{Kind: "schedule", Ref: s.id, Name: s.name, Detail: "Runs " + u.Name, secret: u.secret})
				}
			}
		}
	}
	if exists["git_repositories"] {
		rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.name,t.account_id::text,COALESCE(t.environment_id::text,'') FROM git_repositories t WHERE t.account_id IS NOT NULL AND `+filter("git_repositories", ""))
		if err != nil {
			return nil, nil, nil, nil, err
		}
		for rows.Next() {
			u := Usage{Kind: "git_repository"}
			var account string
			if err = rows.Scan(&u.Ref, &u.Name, &account, &u.ServerID); err != nil {
				rows.Close()
				return nil, nil, nil, nil, err
			}
			u.secret = "git_account:" + account
			add(u)
		}
		rows.Close()
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.name,t.environment_id::text,t.definition,t.configuration FROM stacks t WHERE `+filter("stacks", ""))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		u := Usage{Kind: "stack"}
		var definition, configuration string
		if err = rows.Scan(&u.Ref, &u.Name, &u.ServerID, &definition, &configuration); err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		configuration, definition = m.unseal(configuration), m.unseal(definition)
		for name, keys := range unnamed(definition, configuration) {
			sort.Strings(keys)
			h := SourceShared + ":" + name
			broad[h] = append(broad[h], "The Stack "+u.Name+" gets it as "+strings.Join(keys, ", ")+", which nothing in the Stack names")
		}
		for _, body := range []string{configuration, definition} {
			for _, h := range x.references("", body) {
				u.secret = h
				add(u)
			}
		}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, nil, nil, nil, err
	}
	if err = m.unusedAllowances(ctx, used, broad); err != nil {
		return nil, nil, nil, nil, err
	}
	if m.Containers != nil {
		ids, err := m.servers(ctx, filter("environments", ""))
		if err != nil {
			return nil, nil, nil, nil, err
		}
		for _, id := range ids {
			list, err := m.Containers(ctx, id)
			if err != nil {
				continue
			}
			complete = append(complete, id)
			for _, c := range list {
				for _, value := range c.Bindings {
					h := SourceShared + ":" + value
					if secretref.Is(value) {
						r, err := secretref.Parse(value)
						if err != nil {
							continue
						}
						h = SourceReference + ":" + r.String()
					}
					detail := ""
					if c.Unconfirmed {
						detail = "Not confirmed: only the container's label says so"
					}
					add(Usage{Kind: "container", Ref: id + "/" + c.Name, Name: c.Name, ServerID: id, Detail: detail, secret: h})
				}
			}
		}
	}
	return usages, refs, append([]string{}, complete...), broad, nil
}

// unusedAllowances adds the values a workspace may use that nothing in it
// names.
func (m *Module) unusedAllowances(ctx context.Context, used map[string]bool, broad map[string][]string) error {
	rows, err := m.DB.Query(ctx, `SELECT w.id::text,w.name,v FROM workspaces w,unnest(w.shared_values) v ORDER BY lower(w.name),v`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, workspace, name string
		if err = rows.Scan(&id, &workspace, &name); err != nil {
			return err
		}
		if h := SourceShared + ":" + name; !used[h+"|"+id] {
			broad[h] = append(broad[h], "The workspace "+workspace+" may use it, and nothing there does")
		}
	}
	return rows.Err()
}

func (m *Module) servers(ctx context.Context, where string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.id::text FROM environments t WHERE t.kind<>'kubernetes' AND `+where)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// usagesOf lists what uses a secret, as the last scan saw it.
func (m *Module) usagesOf(ctx context.Context, q querier, id string) ([]Usage, error) {
	rows, err := q.Query(ctx, `SELECT u.kind,u.ref,u.name,u.server_id,COALESCE(e.name,''),u.detail FROM secret_usages u LEFT JOIN environments e ON e.id::text=u.server_id
 WHERE u.secret_id::text=$1 ORDER BY u.kind,lower(u.name),u.ref`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Usage{}
	for rows.Next() {
		var u Usage
		if err = rows.Scan(&u.Kind, &u.Ref, &u.Name, &u.ServerID, &u.Server, &u.Detail); err != nil {
			return nil, err
		}
		u.Redeploy = copies(u.Kind)
		out = append(out, u)
	}
	return out, rows.Err()
}
