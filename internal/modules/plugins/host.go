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
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretref"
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
	// IP is the caller's address as Core's trusted-proxy handling sees
	// it, for page calls (API 6).
	IP string `json:"ip,omitempty"`
	// Email is the person's address, given only to a handler that asks for
	// it with callerEmail (API 15).
	Email string `json:"email,omitempty"`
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
	// Uncounted runs say nothing about reads of the service (reads.go): a
	// connection's test, which has a result of its own, and a webhook,
	// which only takes in what someone sent.
	Uncounted bool
	// ForCore marks a run Core makes for a contribution, such as a sync
	// plan: reads get as long as writes, since they may import first.
	ForCore bool
	// Nobody runs a handler for nobody, with no fallback to the
	// administrator who installed the plugin: no ctx.wmi, egress-only
	// relays and a read's time limit (Work request forms for customers).
	Nobody bool
	// Mode is the handler's mode, set by Run: read handlers that someone
	// calls cannot change anything through host functions.
	Mode string
	// Hook is the hook a public request runs: it acts for nobody, and its
	// host functions are limited to what the hook asks for.
	Hook *pluginkit.Hook
	// Environments are the servers containers.* may change, set by Run:
	// those the connection names, those an administrator chose for this
	// call, and those one chose for the connection before.
	Environments []string
	// Binds are the folders of a server an administrator chose for the
	// connection, set by Run: a container may get no other.
	Binds []chosenBind
	// API 6: Workspace is the workspace the run is for (the scope's, else
	// the connection's) and WorkspaceRole the caller's own role there;
	// Owner is the connection's own workspace ("" for an instance
	// connection); Private says its hosts may be on private networks;
	// Scope is the scope the call names.
	Workspace, WorkspaceRole, Owner string
	Private                         bool
	Scope                           *Scope
	// Purpose names why Core itself runs a handler (item 35).
	Purpose string
	// Background names the background work Core runs a handler for with
	// nobody calling: "schedule", "poll" or "job" (API 17: backupState.read
	// is for those and administrators only).
	Background string
	// Login runs a session's login handler, which alone sees the fields
	// Core holds (credentials.go).
	Login bool
	// Credential is a node's workspace Credential, whose hosts Core reaches
	// for the handler (API 7, nodes.go).
	Credential *credentials.Use
	// NotifyHosts, when not nil, are the only hosts a Notifications
	// handler reaches, as host:port (API 8, notify8.go).
	NotifyHosts []string
	// Guarded says the run's API 11 checks passed for the person calling
	// (guard.go): a handler that needs a person's right, switch or Change
	// Calendar answer runs only with it set.
	Guarded bool
	// Console says Core itself runs a console's open handler (API 12,
	// consoles.go); no other path may run one.
	Console bool
	// Contribution says Core itself runs a handler for an API 14
	// contribution ("publish" or "mesh", publish.go); no other path may run
	// one, since Core checks the person's rights before them.
	Contribution string
	// Holds says the run is a guarded action's, whose person may be asked
	// about with rights.holds (API 12), set by Run.
	Holds bool
	// Tool says the run is a tool's (API 20, runTool), which the assistant,
	// MCP clients and the CLI may start as something that only reads: its
	// requests all go through Core, which lets only GET and HEAD through,
	// and it calls only the host functions in toolReads.
	Tool bool
	// Tenant is the tenant the run is for, 0 for the platform (API 24,
	// tenants.go); WorkspaceRole is then the caller's role in it.
	// TenantOwned says the connection is the tenant's own and TenantInfo is
	// ctx.tenant, both set by Run. ServesAll marks Core signing in to a
	// platform connection the tenant has a scope of.
	Tenant      tenant.ID
	TenantOwned bool
	TenantInfo  map[string]string
	ServesAll   bool
}

type invocationKey struct{}

func withInvocation(ctx context.Context, inv invocation) context.Context {
	return context.WithValue(ctx, invocationKey{}, inv)
}

func invocationFrom(ctx context.Context) (invocation, bool) {
	inv, ok := ctx.Value(invocationKey{}).(invocation)
	return inv, ok
}

// ConnectionWorkspace is the workspace that owns the connection a host
// call runs for ("" for an instance connection or outside a call), so
// what a workspace's connection writes stays that workspace's.
func ConnectionWorkspace(ctx context.Context) string {
	inv, _ := invocationFrom(ctx)
	return inv.Owner
}

// Alert is an alert a plugin raises.
type Alert struct {
	Key           string `json:"key"`
	Type          string `json:"type"`
	Title         string `json:"title"`
	Message       string `json:"message"`
	EnvironmentID string `json:"environmentId"`
	Level         string `json:"level"`
	// Details are the alert's named facts Core adds (API 6, incidents6.go).
	Details map[string]string `json:"-"`
}

// Host is what Core lends plugins beyond their storage. Server wiring
// fills it; a nil function makes that host function unavailable.
type Host struct {
	// SecretFolders are where a server's agent keeps files with secrets;
	// no plugin's container gets one.
	SecretFolders func(ctx context.Context, environmentID string) ([]string, error)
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
	// API 6. WorkspaceRole is the caller's own role in a workspace (nil
	// asks the workspaces tables); WorkspaceExists checks a workspace;
	// CanUseServer says whether the caller may run things on a server, for
	// agent fields of a workspace's connection.
	WorkspaceRole   func(ctx context.Context, workspaceID string) string
	WorkspaceExists func(ctx context.Context, workspaceID string) bool
	CanUseServer    func(ctx context.Context, environmentID string) bool
	// Assets is the inventory's plugin intake, ComplianceCheck the
	// compliance module's check of plugin checks, and Telemetry the
	// Observability writer (core6.go, telemetry.go).
	Assets          AssetIntake
	ComplianceCheck ComplianceCheck
	Telemetry       Telemetry
	// ResolveServer finds the server an alert's resource identifier
	// (hostname:, fqdn:, ip:, environment:) names; Acknowledge tells
	// Incidents a plugin's alert was acknowledged in its service (item 4).
	ResolveServer func(ctx context.Context, identifier string) (string, error)
	Acknowledge   func(ctx context.Context, key, actor, message string, acknowledged bool) error
	// SearchUpsert and SearchRemove keep a plugin's documents in Core's
	// search, for the types its manifest declares (contributes.search).
	SearchUpsert func(ctx context.Context, plugin, typ string, docs json.RawMessage) error
	SearchRemove func(ctx context.Context, plugin, typ string, ids []string) error
	// API 11 (guard.go). HoldsRight says whether a person holds a right,
	// such as a plugin's plugin:<plugin>:<right>; ChangeGate asks the Change
	// Calendar whether a change may happen now. Without them guarded
	// actions are refused.
	HoldsRight func(ctx context.Context, userID, right string) bool
	ChangeGate func(ctx context.Context, u platform.User, kind, label string, servers []string) error
	// API 12 (consoles.go). Session names the browser session a request
	// came with ("" for a token); SessionAlive returns a check that fails
	// once that session is signed out, revoked or expired.
	Session      func(r *http.Request) string
	SessionAlive func(r *http.Request) func(ctx context.Context) error
	// BackupState reads backup coverage for the given servers (all when
	// none), for host backups.read (API 17).
	BackupState func(ctx context.Context, servers []string) (any, error)
	// ServerState says how the Servers chosen for a connection are doing,
	// for host servers.read (API 27).
	ServerState func(ctx context.Context, plugin, connection string) ([]ServerState, error)
	// AppBackups reads the backup state of the containers that run the
	// given apps, with their volumes (API 24, contributes.apps).
	AppBackups func(ctx context.Context, apps []pluginkit.App) (any, error)
	// Files reads and writes the folders a connection names on a server,
	// for host files (API 20, folders.go).
	Files ServerFiles
	// API 17 (api17.go). FlowTemplates brings a plugin's shipped Flow
	// templates into the template library, archived, and returns what was
	// skipped; DropFlowTemplates archives them when it is uninstalled.
	FlowTemplates     func(ctx context.Context, plugin, pluginName, actor string, files map[string][]byte) []string
	DropFlowTemplates func(ctx context.Context, plugin, actor string) error
	// DropQuietTimes forgets which Servers were chosen for the quiet times
	// of a plugin that is uninstalled (API 26).
	DropQuietTimes func(ctx context.Context, plugin string) error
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

// mutating are the host functions that change something: they need an
// administrator when someone calls, and never run for a read handler that
// someone calls. changesCore are those that change WeManageIt or its
// servers rather than the plugin's own data: never from a read handler.
var (
	mutating = map[string]bool{"store.put": true, "store.delete": true, "secrets.put": true, "secrets.delete": true, "identity.grant": true, "identity.revoke": true,
		"containers.deploy": true, "containers.remove": true, "backups.plan": true, "backups.restore": true, "legacy.connection": true,
		"search.upsert": true, "search.remove": true, "files.write": true}
	changesCore = map[string]bool{"identity.grant": true, "identity.revoke": true, "containers.deploy": true, "containers.remove": true,
		"backups.plan": true, "backups.restore": true, "legacy.connection": true, "files.write": true}
)

// toolReads are the host functions a tool's run may call (API 20): reads of
// the plugin's own data and of what it may know. A server's files are not
// among them, since a tool's answer may go to an AI client.
var toolReads = map[string]bool{"log": true, "store.get": true, "store.list": true, "secrets.get": true, "session.baseUrl": true, "backupState.read": true, "backupState.apps": true}

// hookGroup is the pluginkit.HookHost group a hook must ask for to call
// fn, or "".
func hookGroup(fn string) string {
	group, _, _ := strings.Cut(fn, ".")
	if _, ok := pluginkit.HookHost[group]; ok {
		return group
	}
	return ""
}

// allowed says whether this run may call fn at all, before the manifest's
// own host list is checked.
func (inv invocation) allowed(fn string) error {
	if inv.Tenant > tenant.Platform && !tenantHost[fn] {
		return fmt.Errorf("%s is not available in a tenant", fn)
	}
	if inv.Contribution == rotatorRun && !rotatorReads[fn] {
		return fmt.Errorf("%s is not for a rotation: it was given a secret, and may only answer with it", fn)
	}
	if inv.Tool && !toolReads[fn] {
		return fmt.Errorf("%s is not for tools, which only read what the plugin's service answers", fn)
	}
	if inv.Hook != nil {
		if g := hookGroup(fn); g != "" && !slices.Contains(inv.Hook.Host, g) {
			return fmt.Errorf("%s is not available to hook %q: it acts for nobody, and its manifest does not ask for %s", fn, inv.Hook.ID, g)
		}
	}
	if !mutating[fn] {
		return nil
	}
	if inv.Mode == "read" && (changesCore[fn] || inv.Caller != nil) {
		return fmt.Errorf("%s changes things, which a read handler may not do; use a write or job handler", fn)
	}
	if inv.Caller != nil && inv.Caller.Role != "admin" {
		// API 6: a workspace's member whose role the handler accepts may
		// change the plugin's own data, never Core or its servers.
		if inv.WorkspaceRole != "" && !changesCore[fn] {
			return nil
		}
		return fmt.Errorf("%s changes things, so it needs an administrator; this call is for a %s", fn, inv.Caller.Role)
	}
	if inv.Owner != "" && changesCore[fn] {
		// A workspace's connection never changes Core or its servers.
		return fmt.Errorf("%s changes WeManageIt itself, which a workspace's connection may not do", fn)
	}
	return nil
}

// serveHost answers one host function call.
func (m *Module) serveHost(ctx context.Context, inv invocation, c hostCall, logs io.Writer) (any, error) {
	plugin := inv.Plugin.ID
	if c.Fn != "log" {
		if err := inv.allowed(c.Fn); err != nil {
			return nil, err
		}
	}
	if inv.Tenant > tenant.Platform {
		if out, done, err := m.tenantHostCall(ctx, inv, c); done {
			return out, err
		}
		if c.Fn == "audit" {
			ctx = tenant.With(ctx, inv.Tenant)
		}
	}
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
		if inv.Contribution == rotatorRun {
			return nil, nil
		}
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
	case "search.upsert", "search.remove":
		if err := need("search"); err != nil {
			return nil, err
		}
		if m.Host.SearchUpsert == nil || m.Host.SearchRemove == nil {
			return nil, errors.New("Search is unavailable")
		}
		if c.Fn == "search.remove" {
			var ids []string
			if err := c.arg(1, &ids); err != nil {
				return nil, err
			}
			return nil, m.Host.SearchRemove(ctx, plugin, c.str(0), ids)
		}
		var docs json.RawMessage
		if len(c.Args) > 1 {
			docs = c.Args[1]
		}
		return nil, m.Host.SearchUpsert(ctx, plugin, c.str(0), docs)
	case "secrets.get":
		return m.SecretGet(ctx, plugin, c.str(0))
	case "secrets.put":
		return nil, m.SecretPut(ctx, plugin, c.str(0), c.str(1))
	case "secrets.delete":
		return nil, m.SecretPut(ctx, plugin, c.str(0), "")
	case "alerts.acknowledge", "alerts.unacknowledge":
		if err := need("alerts"); err != nil {
			return nil, err
		}
		if inv.Plugin.API < 6 {
			return nil, fmt.Errorf("%s needs plugin API 6", c.Fn)
		}
		var raw json.RawMessage
		if len(c.Args) > 1 {
			raw = c.Args[1]
		}
		return nil, m.acknowledge(ctx, inv, c.str(0), raw, c.Fn == "alerts.acknowledge")
	case "session.baseUrl":
		if inv.Plugin.API < 6 {
			return nil, errors.New("session.baseUrl needs plugin API 6")
		}
		return m.sessionBase(ctx, inv, c.str(0))
	case "logs.write", "metrics.write":
		if err := need(strings.TrimSuffix(c.Fn, ".write")); err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if len(c.Args) > 0 {
			raw = c.Args[0]
		}
		return m.writeTelemetry(ctx, inv, c.Fn, raw)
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
		if err := m.place(ctx, inv, raiseFields(c.Args[0]), &a); err != nil {
			return nil, fmt.Errorf("alerts.raise: %v", err)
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
	case "rights.holds":
		// API 12: a guarded run asks whether its person also holds another
		// of the plugin's own rights, for an action whose input decides what
		// it changes. Only the person Core checked, only declared rights.
		if inv.Plugin.API < 12 {
			return nil, errors.New("rights.holds needs plugin API 12")
		}
		if !inv.Holds || inv.Caller == nil || inv.Caller.ID == "" {
			return nil, errors.New("rights.holds is for guarded actions a person calls")
		}
		id := c.str(0)
		if _, ok := inv.Plugin.RightOf(id); !ok {
			return nil, fmt.Errorf("rights.holds: %q is not one of the plugin's rights", id)
		}
		return m.Host.HoldsRight != nil && m.Host.HoldsRight(ctx, inv.Caller.ID, pluginkit.RightName(plugin, id)), nil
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
		if strings.HasPrefix(c.Fn, "containers.") && !slices.Contains(inv.Environments, c.str(0)) {
			return nil, fmt.Errorf("%s may only change servers this connection names or an administrator chose for it", c.Fn)
		}
		switch {
		case c.Fn == "containers.deploy" && m.Host.DeployContainer != nil:
			var spec json.RawMessage
			if len(c.Args) > 1 {
				spec = c.Args[1]
			}
			chosen := chosenOn(inv.Binds, c.str(0))
			spec, err := checkContainer(spec, chosen)
			if err == nil && m.Host.SecretFolders != nil && bindsChosen(spec) {
				var folders []string
				if folders, err = m.Host.SecretFolders(ctx, c.str(0)); err != nil {
					return nil, fmt.Errorf("containers.deploy: could not check where the server keeps files with secrets: %w", err)
				}
				spec, err = checkContainer(spec, chosen, folders...)
			}
			if err != nil {
				return nil, err
			}
			backup, err := m.Host.DeployContainer(ctx, c.str(0), spec, w)
			if err == nil {
				m.bindEnvironment(ctx, plugin, inv.Connection, c.str(0))
			}
			return map[string]string{"backup": backup}, err
		case c.Fn == "containers.remove" && m.Host.RemoveContainer != nil:
			return nil, m.Host.RemoveContainer(ctx, c.str(0), c.str(1))
		case c.Fn == "backups.plan" && m.Host.RestorePlan != nil:
			return m.Host.RestorePlan(ctx, c.str(0))
		case c.Fn == "backups.restore" && m.Host.RunRestore != nil:
			return m.Host.RunRestore(ctx, c.str(0), c.str(1), c.str(2), w)
		}
		return nil, fmt.Errorf("%s is unavailable", c.Fn)
	case "backupState.read", "backupState.apps":
		return m.backupState(ctx, inv, c, need)
	case "servers.state":
		return m.serverState(ctx, inv, need)
	case "files.list", "files.read", "files.write":
		return m.folderFiles(ctx, inv, c, need)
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
		// Only values the earlier integration kept for this plugin, so a
		// plugin cannot unseal Core's other secrets.
		held, err := m.legacyHolds(ctx, prefix, c.str(0))
		if err != nil {
			return nil, err
		}
		if !held {
			return nil, errors.New("legacy.unseal opens only values from this plugin's earlier tables")
		}
		return m.Vault.Open(c.str(0))
	}
	return nil, fmt.Errorf("Unknown host function %q", c.Fn)
}

var auditAction = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,79}$`)

// chosenBind is a folder, or one file, on a server that an administrator
// typed into a plugin's connection.
type chosenBind struct {
	server, path string
	readOnly     bool
}

// chosenBinds are those of a connection. Only paths CheckFolders takes
// count, none of the system's and none inside another the plugin may write
// to, whatever the connection was saved with.
func chosenBinds(p *pluginkit.Manifest, values map[string]string) []chosenBind {
	out := []chosenBind{}
	if p.API < 20 {
		return out
	}
	for _, f := range p.Connection.Folders {
		if clean, err := pluginkit.CleanFolderPath(f, values[f.Path]); err == nil && values[f.Server] != "" && p.Nested(f, values) == "" {
			out = append(out, chosenBind{values[f.Server], clean, f.Write == ""})
		}
	}
	return out
}

func chosenOn(list []chosenBind, server string) []chosenBind {
	return slices.DeleteFunc(slices.Clone(list), func(b chosenBind) bool { return b.server != server })
}

// harmlessBinds are what containers commonly take from /etc. They get them
// to read.
var harmlessBinds = []string{"/etc/localtime", "/etc/timezone", "/etc/ssl/certs"}

// touches says whether one path is, is in or holds a folder.
func touches(clean, folder string) bool {
	within := func(p, folder string) bool {
		return p == folder || strings.HasPrefix(p, strings.TrimSuffix(folder, "/")+"/")
	}
	folder = path.Clean("/" + folder)
	return folder != "/" && (within(clean, folder) || within(folder, clean))
}

// checkContainer refuses what a plugin's container could take the server
// with: privileged mode and added capabilities, the host's namespaces, and
// folders of the host. It may have named volumes, the folders an
// administrator chose for the connection, and harmlessBinds to read. It
// also refuses Shared Configuration: a plugin gets a secret only through
// its connection, where an administrator named it. secretFolders are where
// the server's agent keeps files, which nobody can choose. It answers the
// container to deploy.
func checkContainer(raw json.RawMessage, chosen []chosenBind, secretFolders ...string) (json.RawMessage, error) {
	var in containers.CreateInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, errors.New("containers.deploy: the container is not valid")
	}
	refuse := func(what string) error {
		return fmt.Errorf("containers.deploy: plugins may not deploy containers with %s", what)
	}
	if in.Network == "host" || strings.HasPrefix(in.Network, "container:") {
		return nil, refuse("the host's or another container's network")
	}
	if len(in.Bindings) > 0 {
		return nil, refuse("shared values; name the secret in the plugin's connection")
	}
	if in.Labels["io.wemanageit.shared-bindings"] != "" {
		return nil, refuse("shared values in a label")
	}
	for i := range in.Mounts {
		mt := &in.Mounts[i]
		if (mt.Type == "" || mt.Type == "volume") && !strings.Contains(mt.Source, "/") {
			continue
		}
		clean := path.Clean("/" + strings.TrimSpace(mt.Source))
		if mt.Type != "bind" || slices.ContainsFunc(secretFolders, func(f string) bool { return touches(clean, f) }) {
			return nil, refuse("a bind of " + clean)
		}
		if slices.Contains(harmlessBinds, clean) {
			mt.Source, mt.ReadOnly = clean, true
			continue
		}
		// Exactly the folder: what is in it is the container's to change,
		// also into a link to somewhere else.
		at := slices.IndexFunc(chosen, func(b chosenBind) bool { return b.path == clean })
		if at < 0 {
			return nil, refuse("a bind of " + clean + ": use a named volume, or a folder of the connection")
		}
		mt.Source, mt.ReadOnly = clean, mt.ReadOnly || chosen[at].readOnly
	}
	pairs, err := containers.ParseRunArgs(in.Args)
	if err != nil {
		return nil, fmt.Errorf("containers.deploy: %v", err)
	}
	for _, p := range pairs {
		switch p[0] {
		case "privileged":
			if p[1] == "true" {
				return nil, refuse("privileged mode")
			}
		case "cap-add", "security-opt", "device", "device-cgroup-rule":
			return nil, refuse("--" + p[0])
		case "pid", "ipc", "uts", "userns", "cgroupns":
			if p[1] == "host" || strings.HasPrefix(p[1], "container:") {
				return nil, refuse("the host's " + p[0] + " namespace")
			}
		}
	}
	return json.Marshal(in)
}

// bindsChosen says whether a container gets a folder of the host other than
// the harmless ones.
func bindsChosen(raw json.RawMessage) bool {
	var in containers.CreateInput
	_ = json.Unmarshal(raw, &in)
	return slices.ContainsFunc(in.Mounts, func(mt containers.Mount) bool { return mt.Type == "bind" && !slices.Contains(harmlessBinds, mt.Source) })
}

// environments are the servers a run's containers.* calls may change:
// those its connection's agent fields name, the environmentId an
// administrator passed to a write or job handler, and those an
// administrator chose for this connection before.
func (m *Module) environments(ctx context.Context, p *Installed, conn string, values map[string]string, inv invocation, args map[string]any) []string {
	out := []string{}
	for _, f := range p.Manifest.Connection.Fields {
		if f.Type == "agent" && values[f.ID] != "" {
			out = append(out, values[f.ID])
		}
	}
	if inv.Caller != nil && inv.Caller.Role == "admin" && inv.Mode != "read" {
		if env, _ := args["environmentId"].(string); env != "" {
			out = append(out, env)
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT environment FROM plugin_environments WHERE plugin=$1 AND connection=$2`, p.ID, conn)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var env string
			if rows.Scan(&env) == nil {
				out = append(out, env)
			}
		}
	}
	return out
}

// bindEnvironment remembers a server a plugin deployed to for a
// connection, so its later runs (such as a job replacing the container)
// may change it again.
func (m *Module) bindEnvironment(ctx context.Context, plugin, conn, env string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO plugin_environments(plugin,connection,environment) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, plugin, conn, env)
}

// legacyHolds says whether one of an earlier integration's tables holds a
// sealed value.
func (m *Module) legacyHolds(ctx context.Context, prefix, sealed string) (bool, error) {
	if sealed == "" || len(sealed) > 64<<10 {
		return false, nil
	}
	tables, err := m.legacyTables(ctx, prefix)
	if err != nil {
		return false, err
	}
	for _, t := range tables {
		if !tableName.MatchString(t) || !strings.HasPrefix(t, prefix) {
			continue
		}
		var held bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM `+t+` t, jsonb_each_text(to_jsonb(t)) e WHERE e.value=$1)`, sealed).Scan(&held); err != nil {
			return false, err
		}
		if held {
			return true, nil
		}
	}
	return false, nil
}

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
	held := manifest.HeldFields()
	inv, _ := invocationFrom(ctx)
	ctx = consumer(ctx, manifest, inv.Connection, values)
	for _, f := range manifest.Connection.Fields {
		v := values[f.ID]
		if held[f.ID] && !inv.Login && manifest.API >= 6 {
			// Core adds it to requests itself (credentials.go).
			continue
		}
		if inv.TenantOwned && platformValue(v) {
			return nil, "", fmt.Errorf("%s: a tenant's connection cannot use the platform's references", f.Label)
		}
		switch f.Type {
		case "sharedValue", "secret":
			// A secret field may hold a bao:// reference, read from
			// OpenBao for each call; a sharedValue field names a Shared
			// Value or a reference.
			if v != "" && (f.Type == "sharedValue" || secretref.Is(v)) {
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
	if inv.Tenant > tenant.Platform {
		// Nothing of the platform's: no hook or webhook addresses, no
		// connection details, no workspace (tenants.go).
		c := inv.Caller
		if c != nil {
			c = &Caller{ID: c.ID, Username: c.Username, Role: c.Role}
		}
		return map[string]any{"connectionId": inv.Connection, "caller": c, "hooks": map[string]string{}, "webhooks": map[string]string{}, "scope": inv.Scope, "tenant": inv.TenantInfo}
	}
	hooks := map[string]string{}
	if len(inv.Plugin.Hooks) > 0 && m.Host.PublicURL != nil {
		base := strings.TrimRight(m.Host.PublicURL(ctx), "/")
		conn := inv.Connection
		if conn == "" {
			conn = "default"
		}
		// Each address carries the connection's hook key, which Core checks
		// before a hook runs (background.go).
		if key, err := m.hookKey(ctx, inv.Plugin.ID, inv.Connection); err == nil {
			for _, h := range inv.Plugin.Hooks {
				hooks[h.ID] = base + "/hooks/plugins/" + inv.Plugin.ID + "/" + h.ID + "/" + conn + "/" + key
			}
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
	out := map[string]any{"connectionId": inv.Connection, "caller": inv.Caller, "hooks": hooks, "webhooks": webhooks}
	if inv.Plugin.API >= 6 {
		// ctx.scope and ctx.workspace (API 6).
		out["scope"] = inv.Scope
		if inv.Connection != "" {
			out["connectionMeta"] = m.connectionMeta(ctx, inv.Plugin.ID, inv.Connection)
		}
		if inv.Workspace != "" {
			out["workspace"] = map[string]string{"id": inv.Workspace, "role": inv.WorkspaceRole}
		}
	} else if inv.Caller != nil {
		// The caller's address is API 6's.
		c := *inv.Caller
		c.IP = ""
		out["caller"] = &c
	}
	return out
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
