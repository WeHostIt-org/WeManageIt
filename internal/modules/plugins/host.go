package plugins

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Host functions (API 3) travel over a handler's stdin and stdout as JSON
// lines: after the call's first line, the handler writes {"rpc": n, "fn",
// "args"} and Core answers {"id": n, "result"} or {"id": n, "error"}. A
// request with rpc 0 (logging) gets no answer. The handler's last line is
// its outcome. Host functions need no network access, so they work in
// schedules and hooks too.

// Caller is who a handler runs for; nil for schedules, start-up and hooks.
type Caller struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

// invocation is what a handler run needs beyond execute's arguments. It
// travels in the context, so execute keeps its signature.
type invocation struct {
	Plugin     *pluginkit.Manifest
	Tier       string
	Connection string
	Caller     *Caller
	// Log receives ctx.log: a job's Execution output, or nil to keep it
	// with the handler's own logs.
	Log io.Writer
	// Install runs the manifest's install handler, which needs no
	// connection.
	Install bool
	// ForCore marks a run Core makes for a contribution, such as a sync
	// plan: reads get as long as writes, since they may import first.
	ForCore bool
}

type invocationKey struct{}

func withInvocation(ctx context.Context, inv invocation) context.Context {
	return context.WithValue(ctx, invocationKey{}, inv)
}

func invocationFrom(ctx context.Context) (invocation, bool) {
	inv, ok := ctx.Value(invocationKey{}).(invocation)
	return inv, ok
}

// Alert is an alert a plugin raises.
type Alert struct {
	Key           string `json:"key"`
	Type          string `json:"type"`
	Title         string `json:"title"`
	Message       string `json:"message"`
	EnvironmentID string `json:"environmentId"`
	Level         string `json:"level"`
}

// Host is what Core lends plugins beyond their storage. Server wiring
// fills it; a nil function makes that host function unavailable.
type Host struct {
	// Raise raises an alert of type "plugin:<plugin>:<type>"; Resolve
	// resolves it by key.
	Raise   func(ctx context.Context, plugin string, a Alert) error
	Resolve func(ctx context.Context, key, message string) error
	// ExposureChanged recomputes vulnerability priorities.
	ExposureChanged func(ctx context.Context)
	// PublicURL is the address people and services reach Core at.
	PublicURL func(ctx context.Context) string
	// SharedValue resolves a shared value by name, for sharedValue fields.
	SharedValue func(ctx context.Context, name string) (string, error)
	// Legacy maps an official plugin to the prefix of the tables an
	// earlier WeManageIt kept its built-in integration in.
	Legacy map[string]string
	// StepUp requires a recent sign-in, answering the request when not.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Environment checks a server exists, for container panels.
	Environment func(ctx context.Context, id string) error
	// DeployContainer creates or replaces a container straight away, the
	// original kept stopped as a backup (named in the result) and restored
	// when the replacement does not run; RemoveContainer removes a stopped
	// one. The input is the container editor's model.
	DeployContainer func(ctx context.Context, environmentID string, in json.RawMessage, out io.Writer) (string, error)
	RemoveContainer func(ctx context.Context, environmentID, name string) error
	// RestorePlan reads a reviewed backup restore plan; RunRestore runs it.
	RestorePlan func(ctx context.Context, id string) (any, error)
	RunRestore  func(ctx context.Context, id, digest, confirm string, out io.Writer) (any, error)
	// Fire starts the triggers listening for a plugin's event and says
	// how many started (API 4, events.go).
	Fire func(ctx context.Context, e FiredEvent) (int, error)
}

// hostCall is one request from a handler.
type hostCall struct {
	RPC  int64             `json:"rpc"`
	Fn   string            `json:"fn"`
	Args []json.RawMessage `json:"args"`
}

func (c hostCall) arg(i int, v any) error {
	if i >= len(c.Args) || string(c.Args[i]) == "null" {
		return nil
	}
	if err := json.Unmarshal(c.Args[i], v); err != nil {
		return fmt.Errorf("%s: argument %d is not valid", c.Fn, i+1)
	}
	return nil
}

func (c hostCall) str(i int) string {
	var s string
	_ = c.arg(i, &s)
	return s
}

// serveHost answers one host function call.
func (m *Module) serveHost(ctx context.Context, inv invocation, c hostCall, logs io.Writer) (any, error) {
	plugin := inv.Plugin.ID
	need := func(fn string) error {
		if !inv.Plugin.HostAllowed(fn) {
			return fmt.Errorf("%s is not allowed: the plugin's manifest does not ask for host %q", c.Fn, fn)
		}
		return nil
	}
	version := func(i int) *int64 {
		var v *int64
		_ = c.arg(i, &v)
		return v
	}
	switch c.Fn {
	case "log":
		w := inv.Log
		if w == nil {
			w = logs
		}
		fmt.Fprintln(w, strings.TrimRight(c.str(0), "\n"))
		return nil, nil
	case "store.get":
		return m.StoreGet(ctx, plugin, c.str(0))
	case "store.put":
		var raw json.RawMessage
		if len(c.Args) > 1 {
			raw = c.Args[1]
		}
		v, err := m.StorePut(ctx, plugin, c.str(0), raw, version(2))
		return map[string]int64{"version": v}, err
	case "store.delete":
		return nil, m.StoreDelete(ctx, plugin, c.str(0), version(1))
	case "store.list":
		var limit int
		_ = c.arg(2, &limit)
		return m.StoreList(ctx, plugin, c.str(0), c.str(1), limit)
	case "secrets.get":
		return m.SecretGet(ctx, plugin, c.str(0))
	case "secrets.put":
		return nil, m.SecretPut(ctx, plugin, c.str(0), c.str(1))
	case "secrets.delete":
		return nil, m.SecretPut(ctx, plugin, c.str(0), "")
	case "alerts.raise", "alerts.resolve":
		if err := need("alerts"); err != nil {
			return nil, err
		}
		if m.Host.Raise == nil || m.Host.Resolve == nil {
			return nil, errors.New("Alerts are unavailable")
		}
		if c.Fn == "alerts.resolve" {
			return nil, m.Host.Resolve(ctx, alertKey(plugin, c.str(0)), c.str(1))
		}
		var a Alert
		if err := c.arg(0, &a); err != nil {
			return nil, err
		}
		declared := false
		if inv.Plugin.Contributes != nil {
			for _, t := range inv.Plugin.Contributes.Alerts {
				declared = declared || t.Type == a.Type
			}
		}
		if !declared || a.Key == "" || a.Title == "" {
			return nil, errors.New("alerts.raise needs a key, a title and a type the manifest declares")
		}
		if a.Level != "critical" && a.Level != "info" {
			a.Level = "warning"
		}
		a.Key = alertKey(plugin, a.Key)
		return nil, m.Host.Raise(ctx, plugin, a)
	case "audit":
		if err := need("audit"); err != nil {
			return nil, err
		}
		var e struct {
			Action, Target, Outcome, Actor string
			Details                        any
		}
		if err := c.arg(0, &e); err != nil {
			return nil, err
		}
		if !auditAction.MatchString(e.Action) || len(e.Target) > 200 || len(e.Outcome) > 300 || len(e.Actor) > 120 {
			return nil, errors.New("audit needs an action of letters, digits, dots and hyphens, and a short target and outcome")
		}
		entry := platform.AuditEntry{Actor: plugin, Action: "plugin." + plugin + "." + e.Action, Resource: e.Target, Outcome: e.Outcome, Details: e.Details}
		if inv.Caller != nil {
			entry.Actor, entry.ActorID = inv.Caller.Username, inv.Caller.ID
		}
		if e.Actor != "" {
			// Something the service reports someone did there.
			entry.Actor, entry.ActorID, entry.Outcome = inv.Plugin.Name+":"+e.Actor, "", "external"
		}
		if entry.Outcome == "" {
			entry.Outcome = "success"
		}
		return nil, platform.WriteAudit(ctx, m.DB, entry)
	case "exposure.changed":
		if err := need("exposure"); err != nil {
			return nil, err
		}
		if m.Host.ExposureChanged != nil {
			go m.Host.ExposureChanged(context.WithoutCancel(ctx))
		}
		return nil, nil
	case "identity.users", "identity.providers":
		if err := need("identity.read"); err != nil {
			return nil, err
		}
		if c.Fn == "identity.users" {
			return m.identityUsers(ctx)
		}
		return m.identityProviders(ctx)
	case "identity.grant", "identity.revoke":
		if err := need("identity.roles"); err != nil {
			return nil, err
		}
		if c.Fn == "identity.grant" {
			return m.identityGrant(ctx, plugin, c.str(0), c.str(1), c.str(2))
		}
		return m.identityRevoke(ctx, plugin, c.str(0), c.str(1))
	case "containers.deploy", "containers.remove", "backups.plan", "backups.restore":
		permission := "containers"
		if strings.HasPrefix(c.Fn, "backups.") {
			permission = "backups.restore"
		}
		if err := need(permission); err != nil {
			return nil, err
		}
		// These change servers: only for an active administrator.
		if u := platform.ContextUser(ctx); u.Role != "admin" {
			return nil, fmt.Errorf("%s needs an administrator; this run acts for nobody who is one", c.Fn)
		}
		w := inv.Log
		if w == nil {
			w = logs
		}
		switch {
		case c.Fn == "containers.deploy" && m.Host.DeployContainer != nil:
			var spec json.RawMessage
			if len(c.Args) > 1 {
				spec = c.Args[1]
			}
			backup, err := m.Host.DeployContainer(ctx, c.str(0), spec, w)
			return map[string]string{"backup": backup}, err
		case c.Fn == "containers.remove" && m.Host.RemoveContainer != nil:
			return nil, m.Host.RemoveContainer(ctx, c.str(0), c.str(1))
		case c.Fn == "backups.plan" && m.Host.RestorePlan != nil:
			return m.Host.RestorePlan(ctx, c.str(0))
		case c.Fn == "backups.restore" && m.Host.RunRestore != nil:
			return m.Host.RunRestore(ctx, c.str(0), c.str(1), c.str(2), w)
		}
		return nil, fmt.Errorf("%s is unavailable", c.Fn)
	case "legacy.tables", "legacy.rows", "legacy.unseal", "legacy.connection":
		if err := need("legacy"); err != nil {
			return nil, err
		}
		prefix := m.Host.Legacy[plugin]
		if prefix == "" || inv.Tier != TierOfficial {
			return nil, errors.New("This WeManageIt kept nothing for this plugin")
		}
		switch c.Fn {
		case "legacy.tables":
			return m.legacyTables(ctx, prefix)
		case "legacy.rows":
			var offset int
			_ = c.arg(1, &offset)
			return m.legacyRows(ctx, prefix, c.str(0), offset)
		case "legacy.connection":
			var values map[string]string
			if err := c.arg(2, &values); err != nil {
				return nil, err
			}
			return m.legacyConnection(ctx, inv.Plugin, c.str(0), c.str(1), values)
		}
		return m.Vault.Open(c.str(0))
	}
	return nil, fmt.Errorf("Unknown host function %q", c.Fn)
}

var auditAction = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,79}$`)

// alertKey keeps a plugin's alert keys apart from Core's and other
// plugins'.
func alertKey(plugin, key string) string { return "plugin:" + plugin + ":" + key }

// IdentityUser is a WeManageIt account as identity alignment sees it.
type IdentityUser struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	Role       string `json:"role"`
	RoleSource string `json:"roleSource"`
	Status     string `json:"status"`
	// StatusChangedAt is when the status last changed.
	StatusChangedAt *time.Time `json:"statusChangedAt"`
	Offboarded      bool       `json:"offboarded"`
	// Identities are the account's identity-provider subjects and the
	// groups each provider last reported.
	Identities []UserIdentity `json:"identities"`
}

// UserIdentity is an account's subject at an identity provider.
type UserIdentity struct {
	Provider string   `json:"provider"`
	Subject  string   `json:"subject"`
	Groups   []string `json:"groups"`
}

func (m *Module) identityUsers(ctx context.Context) ([]IdentityUser, error) {
	rows, err := m.DB.Query(ctx, `SELECT u.id::text,u.username,u.role,u.role_source,u.status,u.status_changed_at,u.offboarded_at IS NOT NULL,
 COALESCE(i.provider_id::text,''),COALESCE(i.subject,''),COALESCE(i.groups,'{}') FROM users u LEFT JOIN auth_identities i ON i.user_id=u.id ORDER BY u.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IdentityUser{}
	index := map[string]int{}
	for rows.Next() {
		var u IdentityUser
		var id UserIdentity
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &u.RoleSource, &u.Status, &u.StatusChangedAt, &u.Offboarded, &id.Provider, &id.Subject, &id.Groups); err != nil {
			return nil, err
		}
		i, seen := index[u.ID]
		if !seen {
			u.Identities = []UserIdentity{}
			out = append(out, u)
			i = len(out) - 1
			index[u.ID] = i
		}
		if id.Provider != "" {
			out[i].Identities = append(out[i].Identities, id)
		}
	}
	return out, rows.Err()
}

// IdentityProvider is a sign-in provider.
type IdentityProvider struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Issuer  string `json:"issuer"`
	Enabled bool   `json:"enabled"`
}

func (m *Module) identityProviders(ctx context.Context) ([]IdentityProvider, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,kind,issuer,enabled FROM auth_providers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IdentityProvider{}
	for rows.Next() {
		var p IdentityProvider
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Issuer, &p.Enabled); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

var roleRank = map[string]int{"viewer": 1, "operator": 2, "admin": 3}

var ownerPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// identityGrant raises an account to viewer or operator for owner. It
// never lowers a role and never grants administrator; the role source
// plugin:<plugin>:<owner> lets the same owner revoke it later.
func (m *Module) identityGrant(ctx context.Context, plugin, userID, role, owner string) (map[string]bool, error) {
	if role != "viewer" && role != "operator" {
		return nil, errors.New("Plugins grant viewer or operator, never administrator")
	}
	if !ownerPattern.MatchString(owner) {
		return nil, errors.New("Name the grant's owner with letters, digits, dots, hyphens and underscores")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var current string
	if err = tx.QueryRow(ctx, `SELECT role FROM users WHERE id::text=$1 FOR UPDATE`, userID).Scan(&current); err != nil {
		return nil, errors.New("There is no such account")
	}
	if roleRank[role] <= roleRank[current] {
		return map[string]bool{"changed": false}, tx.Commit(ctx)
	}
	source := "plugin:" + plugin + ":" + owner
	if _, err = tx.Exec(ctx, `UPDATE users SET role=$2,role_source=$3,privilege_epoch=privilege_epoch+1 WHERE id::text=$1`, userID, role, source); err != nil {
		return nil, err
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: plugin, Action: "auth.plugin.grant", Resource: userID, Outcome: role + " from " + source}); err != nil {
		return nil, err
	}
	return map[string]bool{"changed": true}, tx.Commit(ctx)
}

// identityRevoke returns an account to viewer, only when owner granted
// its current role.
func (m *Module) identityRevoke(ctx context.Context, plugin, userID, owner string) (map[string]bool, error) {
	source := "plugin:" + plugin + ":" + owner
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE users SET role='viewer',role_source='default',privilege_epoch=privilege_epoch+1 WHERE id::text=$1 AND role_source=$2`, userID, source)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return map[string]bool{"changed": false}, tx.Commit(ctx)
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: plugin, Action: "auth.plugin.revoke", Resource: userID, Outcome: "viewer; " + source + " ended"}); err != nil {
		return nil, err
	}
	return map[string]bool{"changed": true}, tx.Commit(ctx)
}

// legacyConnection recreates a connection an earlier WeManageIt kept,
// under its old ID, so what refers to it (such as Procedure steps) still
// does. An existing connection with that ID is left as it is.
func (m *Module) legacyConnection(ctx context.Context, manifest *pluginkit.Manifest, id, name string, in map[string]string) (map[string]bool, error) {
	if !manifest.Connection.Multiple {
		return nil, errors.New("Only plugins with several connections recreate them")
	}
	if !uuidPattern.MatchString(id) || strings.TrimSpace(name) == "" || len(name) > 80 {
		return nil, errors.New("legacy.connection needs the old connection's ID and name")
	}
	values, err := checkValues(manifest.Connection.Fields, in, map[string]string{})
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(values)
	tag, err := m.DB.Exec(ctx, `INSERT INTO plugin_connections(id,plugin,name,connection) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, manifest.ID, strings.TrimSpace(name), m.Vault.Seal(string(raw)))
	if err != nil {
		return nil, err
	}
	return map[string]bool{"created": tag.RowsAffected() == 1}, nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

var tableName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)

func (m *Module) legacyTables(ctx context.Context, prefix string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT table_name FROM information_schema.tables WHERE table_schema=current_schema() AND table_type='BASE TABLE' AND starts_with(table_name,$1) ORDER BY 1`, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// legacyRows reads up to 1000 rows of an earlier integration's table.
func (m *Module) legacyRows(ctx context.Context, prefix, table string, offset int) ([]json.RawMessage, error) {
	tables, err := m.legacyTables(ctx, prefix)
	if err != nil {
		return nil, err
	}
	known := false
	for _, t := range tables {
		known = known || t == table
	}
	if !known || !tableName.MatchString(table) || !strings.HasPrefix(table, prefix) {
		return nil, fmt.Errorf("There is no table %q from the earlier integration", table)
	}
	rows, err := m.DB.Query(ctx, `SELECT to_jsonb(t) FROM `+table+` t ORDER BY 1 LIMIT 1000 OFFSET $1`, max(offset, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []json.RawMessage{}
	for rows.Next() {
		var row json.RawMessage
		if err := rows.Scan(&row); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// connectionInput gives handlers the connection's values: numbers and
// booleans as such, shared values resolved, and certificate fields
// written to one CA file in dir, whose path it returns.
func (m *Module) connectionInput(ctx context.Context, manifest *pluginkit.Manifest, values map[string]string, dir string) (map[string]any, string, error) {
	connection := map[string]any{}
	var pem []string
	for _, f := range manifest.Connection.Fields {
		v := values[f.ID]
		switch f.Type {
		case "sharedValue":
			if v != "" {
				if m.Host.SharedValue == nil {
					return nil, "", errors.New("Shared values are unavailable to plugins")
				}
				resolved, err := m.Host.SharedValue(ctx, v)
				if err != nil {
					return nil, "", fmt.Errorf("%s: %v", f.Label, err)
				}
				v = resolved
			}
		case "certificate":
			if v != "" {
				pem = append(pem, strings.TrimSpace(v))
			}
		}
		connection[f.ID] = fieldValue(f, v)
	}
	if len(pem) == 0 {
		return connection, "", nil
	}
	file := filepath.Join(dir, ".wmi-ca.pem")
	if err := os.WriteFile(file, []byte(strings.Join(pem, "\n")+"\n"), 0o600); err != nil {
		return nil, "", err
	}
	return connection, file, nil
}

// hostInput is what API 3 handlers learn about their call.
func (m *Module) hostInput(ctx context.Context, inv invocation) map[string]any {
	hooks := map[string]string{}
	if len(inv.Plugin.Hooks) > 0 && m.Host.PublicURL != nil {
		base := strings.TrimRight(m.Host.PublicURL(ctx), "/")
		conn := inv.Connection
		if conn == "" {
			conn = "default"
		}
		for _, h := range inv.Plugin.Hooks {
			hooks[h.ID] = base + "/hooks/plugins/" + inv.Plugin.ID + "/" + h.ID + "/" + conn
		}
	}
	// Webhook sources' addresses (API 4); their secrets stay in Core.
	webhooks := map[string]string{}
	if inv.Plugin.API >= 4 {
		for _, s := range inv.Plugin.Sources {
			if s.Webhook != nil {
				webhooks[s.ID] = m.webhookURL(ctx, inv.Plugin.ID, s.ID, inv.Connection)
			}
		}
	}
	return map[string]any{"connectionId": inv.Connection, "caller": inv.Caller, "hooks": hooks, "webhooks": webhooks}
}

// maxLine bounds one line from a handler: an 8 MiB result and its framing.
const maxLine = 8<<20 + 1024

var errLineTooLong = errors.New("line too long")

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, more, err := r.ReadLine()
		line = append(line, chunk...)
		if len(line) > maxLine {
			return nil, errLineTooLong
		}
		if err != nil || !more {
			return line, err
		}
	}
}

// converse runs the handler: it sends the call, answers host function
// calls until the handler ends, and returns the handler's last line.
func (m *Module) converse(ctx context.Context, cmd *exec.Cmd, input []byte, inv invocation, logs io.Writer) ([]byte, bool, error) {
	shared := &lockedWriter{w: logs}
	cmd.Stderr = shared
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, false, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err = cmd.Start(); err != nil {
		return nil, false, err
	}
	_, _ = stdin.Write(append(input, '\n'))
	r := bufio.NewReaderSize(stdout, 64<<10)
	var last []byte
	over := false
	for {
		line, err := readLine(r)
		if errors.Is(err, errLineTooLong) {
			over = true
			_ = cmd.Process.Kill()
			_, _ = io.Copy(io.Discard, stdout)
			break
		}
		if len(line) > 0 {
			var c hostCall
			if json.Unmarshal(line, &c) == nil && c.Fn != "" {
				var result any
				var callErr error
				if inv.Plugin == nil || inv.Plugin.API < 3 {
					callErr = errors.New("Host functions need plugin API 3")
				} else {
					result, callErr = m.serveHost(ctx, inv, c, shared)
				}
				if c.RPC != 0 {
					answer := map[string]any{"id": c.RPC, "result": result}
					if callErr != nil {
						answer = map[string]any{"id": c.RPC, "error": callErr.Error()}
					}
					b, _ := json.Marshal(answer)
					if _, err := stdin.Write(append(b, '\n')); err != nil {
						break
					}
				}
				continue
			}
			last = line
		}
		if err != nil {
			break
		}
	}
	_ = stdin.Close()
	return last, over, cmd.Wait()
}

// lockedWriter lets the handler's stderr and ctx.log share one writer.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// actingUser is who a run without a request acts as, for ctx.wmi: the
// job's caller, or else the administrator who installed the plugin while
// they are still an active administrator. Nobody otherwise, so such runs
// cannot call WeManageIt.
func (m *Module) actingUser(ctx context.Context, p *Installed, inv invocation) platform.User {
	var u platform.User
	if inv.Caller != nil {
		_ = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, inv.Caller.ID).Scan(&u.ID, &u.Username, &u.Role)
		return u
	}
	_ = m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE username=$1 AND status='active' AND role='admin'`, p.InstalledBy).Scan(&u.ID, &u.Username, &u.Role)
	return u
}
