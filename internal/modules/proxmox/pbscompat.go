package proxmox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// The built-in Proxmox Backup Server replaces the retired PBS plugin. Its
// operations keep the plugin's handler names; its servers keep the plugin
// connections' IDs, carried over by CarryOverPBS; and the plugin's events,
// Flow steps and webhook address keep working through plugins.Builtin
// (wired in server.go) once the plugin is removed. Nothing of the plugin is
// deleted here: an administrator removes the plugin when the built-in has
// everything it had.

// PBSCallInput runs one operation.
type PBSCallInput struct {
	Args map[string]any `json:"args"`
	// Confirm repeats what a destructive change removes, as typed.
	Confirm string `json:"confirm"`
}

// StartPBS carries the plugin's servers over once, then polls each
// server's health until ctx ends. Only the active Core runs it.
func (m *Module) StartPBS(ctx context.Context) {
	go func() {
		// The start-up carry-over runs once for the installation, not on
		// every change of leader: a server removed afterwards stays removed.
		if !m.carriedAtStart(ctx) {
			if lines, n, err := m.CarryOverPBS(ctx); err != nil {
				slog.WarnContext(ctx, "Proxmox Backup Server: carrying over the plugin's servers failed", "error", err)
			} else {
				_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_carry_runs(trigger,carried) VALUES('startup',$1)`, n)
				if n > 0 {
					slog.InfoContext(ctx, "Proxmox Backup Server: carried over servers", "count", n, "detail", strings.Join(lines, "; "))
				}
			}
		}
		tick := m.Tick
		if tick == 0 {
			tick = 30 * time.Second
		}
		t := time.NewTicker(tick)
		defer t.Stop()
		for {
			m.PollPBS(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (m *Module) callPBS(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	name := r.PathValue("handler")
	h, ok := pbsHandlers[name]
	if !ok {
		platform.Error(w, 404, "Proxmox Backup Server has no operation "+truncate(name, 60))
		return
	}
	var in PBSCallInput
	if !platform.Decode(w, r, &in) {
		return
	}
	res, err := m.RunPBS(r.Context(), w, r, platform.CurrentUser(r), r.PathValue("id"), name, h, pbsArgs(in.Args), in.Confirm)
	if err != nil {
		if !errors.Is(err, errAnswered) {
			pbsFail(w, err)
		}
		return
	}
	if res == nil {
		res = map[string]any{}
	}
	platform.JSON(w, 200, PBSCallResult{Result: res})
}

// PBSCompat answers the retired plugin's call route,
// POST /api/plugins/wemanageit.pbs/call/<handler> with {"connection",
// "args", "confirmed"}, with the built-in operation of the same name, so
// Schedules, Actions and scripts made for the plugin keep working. The
// same rules apply as on the built-in route: administrators only, Allow
// changes, typed confirmation, a recent sign-in and the Change Calendar.
func (m *Module) PBSCompat(w http.ResponseWriter, r *http.Request, connection, name string, args map[string]any, confirm string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// A scoped API key reaches this route under the plugins' scope: it must
	// also allow the built-in route the call now runs on.
	if have := platform.ScopesFrom(r.Context()); len(have) > 0 {
		need := "proxmox:write"
		if m.ScopeOf != nil {
			need = m.ScopeOf("POST", "/api/proxmox-pbs/{id}/call/{handler}")
		}
		if !platform.ScopeAllows(have, need, m.ExplicitScopes) {
			platform.JSON(w, 403, map[string]string{"error": "scope", "need": need, "message": "This key's scopes do not include " + need})
			return
		}
	}
	h, ok := pbsHandlers[name]
	if !ok {
		platform.Error(w, 404, "Proxmox Backup Server has no operation "+truncate(name, 60))
		return
	}
	id, err := m.PBSConnection(r.Context(), connection)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	res, err := m.RunPBS(r.Context(), w, r, platform.CurrentUser(r), id, name, h, pbsArgs(args), confirm)
	if err != nil {
		if !errors.Is(err, errAnswered) {
			pbsFail(w, err)
		}
		return
	}
	if res == nil {
		res = map[string]any{}
	}
	// The plugin answered {"result": …} too.
	platform.JSON(w, 200, PBSCallResult{Result: res})
}

// errAnswered says the request was answered already (a recent sign-in is
// asked for).
var errAnswered = errors.New("answered")

// RunPBS runs one operation as u: writes need the server's Allow changes,
// destructive ones their confirmation, the riskiest a recent sign-in (when
// w and r are a person's request), and every change passes the Change
// Calendar and is audited as proxmox.pbs.<operation>.
func (m *Module) RunPBS(ctx context.Context, w http.ResponseWriter, r *http.Request, u platform.User, id, name string, h pbsHandler, a pbsArgs, confirm string) (any, error) {
	if a == nil {
		a = pbsArgs{}
	}
	write := pbsWrites(name, a)
	if write {
		if want := pbsConfirmText(name, h, a); want != "" || h.Confirm != "" || name == "apiConsole" {
			if want == "" || strings.TrimSpace(confirm) != want {
				return nil, fmt.Errorf("Type %s to confirm", want)
			}
		}
	}
	if write && h.Recent && r != nil && m.Recent != nil && !m.Recent(w, r) {
		return nil, errAnswered
	}
	c, err := m.pbsConnect(ctx, id)
	if err != nil {
		return nil, err
	}
	if name == "apiConsole" && write {
		if err := consoleGuard(c, a); err != nil {
			return nil, err
		}
	}
	if write {
		if !c.allowChanges {
			return nil, errReadOnly
		}
		if m.ChangeGate != nil {
			if err := m.ChangeGate(ctx, u, "proxmox.pbs."+name, h.Label+" on "+c.name); err != nil {
				return nil, &pbsError{status: 409, msg: err.Error()}
			}
		}
	}
	limit := 2 * time.Minute
	if strings.HasPrefix(name, "flow") {
		limit = followFor + time.Minute
	}
	callCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := h.fn(callCtx, c, a)
	leaves := pbsLeaves[name]
	dryRun := h.DryRun != "" && a.dry(h.DryRun)
	if write || leaves || dryRun {
		outcome := "success"
		if err != nil {
			outcome = "failure: " + truncate(err.Error(), 280)
		}
		details := map[string]any{"server": c.name, "operation": h.Label, "inputs": auditInputs(name, a)}
		if leaves {
			// What left Core: where it came from and how large, never what
			// it holds.
			details = map[string]any{"server": c.name, "operation": h.Label, "store": a.s("store"), "ns": a.s("ns"), "snapshot": a.s("snapshot"),
				"file": a.s("file"), "path": a.s("path"), "task": a.s("upid"), "bytes": downloadSize(res)}
		}
		e := platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "proxmox.pbs." + name, Resource: c.id, Outcome: outcome, Details: details}
		if r != nil {
			e = platform.Entry(r, e.Action, e.Resource, e.Outcome, e.Details)
		}
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, e)
	}
	return res, err
}

// pbsLeaves are the reads that hand a file or the server's secrets to the
// caller; each is audited, without its contents.
var pbsLeaves = map[string]bool{"downloadFile": true, "downloadPath": true, "taskLogFile": true, "report": true}

// downloadSize is the size of a file an operation handed over.
func downloadSize(res any) int {
	b, _ := json.Marshal(res)
	var d struct {
		File struct {
			Text   string `json:"text"`
			Base64 string `json:"base64"`
		} `json:"file"`
	}
	if json.Unmarshal(b, &d) == nil {
		if d.File.Base64 != "" {
			if raw, err := base64.StdEncoding.DecodeString(d.File.Base64); err == nil {
				return len(raw)
			}
		}
		if d.File.Text != "" {
			return len(d.File.Text)
		}
	}
	return len(b)
}

// pbsConfirmText is what a person types to confirm a destructive change:
// the thing it removes with the datastore and namespace it is in, or for
// the API console "METHOD path". "" when the change needs none.
func pbsConfirmText(name string, h pbsHandler, a pbsArgs) string {
	if name == "apiConsole" {
		method, path := consoleTarget(a)
		if method == "GET" || path == "" {
			return ""
		}
		return method + " " + path
	}
	if h.Confirm == "" {
		return ""
	}
	value := a.s(h.Confirm)
	if value == "" {
		return ""
	}
	store, ns := a.s("store"), strings.Trim(a.s("ns"), "/")
	switch {
	case h.Confirm == "store":
		if ns != "" {
			return store + "/" + ns
		}
		return store
	case h.Confirm == "ns" && store != "":
		return store + "/" + value
	case store != "" && ns != "":
		return value + " in " + store + "/" + ns
	case store != "":
		return value + " in " + store
	}
	return value
}

// consoleTarget is the API console's method and path as it calls them.
func consoleTarget(a pbsArgs) (string, string) {
	method := strings.ToUpper(strings.TrimSpace(a.s("method")))
	if method == "" {
		method = "GET"
	}
	path := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(a.s("path")), "/api2/json"), "api2/json")
	return method, path
}

// consoleGuard keeps the API console from changing the token WeManageIt
// uses or its user: that would lock WeManageIt out or widen its rights
// outside the page that shows what changed.
func consoleGuard(c *pbsClient, a pbsArgs) error {
	user, tokenName, _ := strings.Cut(c.tokenID, "!")
	_, path := consoleTarget(a)
	decoded, err := url.PathUnescape(path)
	if err != nil {
		return errors.New("Enter the path without broken escapes")
	}
	lower := strings.ToLower(decoded)
	refused := &pbsError{status: 403, ours: true, msg: "The API console does not change the token WeManageIt uses (" + c.tokenID + ") or its user. Change them in Proxmox Backup Server itself."}
	if user != "" && strings.Contains(lower, strings.ToLower(user)) {
		return refused
	}
	if tokenName != "" && strings.Contains(lower, "/token/"+strings.ToLower(tokenName)) {
		return refused
	}
	// Permissions are changed on /access/acl, naming the user or token in
	// the body.
	if strings.HasPrefix(lower, "/access/") {
		params := strings.ToLower(a.s("params"))
		if user != "" && strings.Contains(params, strings.ToLower(user)) {
			return refused
		}
	}
	return nil
}

// auditInputs records which inputs a change had, with secrets and the
// addresses of notification targets left out.
func auditInputs(name string, a pbsArgs) map[string]string {
	out := map[string]string{}
	target := strings.Contains(name, "Target") || strings.Contains(name, "Matcher")
	for k := range a {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "token") && k != "tokenid" || k == "key" || k == "params" || k == "notes" || k == "body" || k == "headers" ||
			(target && (lower == "url" || lower == "server" || lower == "endpoint" || lower == "topic" || lower == "mailto" || lower == "from")) {
			out[k] = "(set)"
			continue
		}
		out[k] = truncate(a.raw(k), 200)
	}
	return out
}

// PBSHandler describes an operation for the page and the API reference.
type PBSHandler struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Write   bool   `json:"write"`
	Confirm string `json:"confirm,omitempty"`
	DryRun  string `json:"dryRun,omitempty"`
	Recent  bool   `json:"recent,omitempty"`
}

func (m *Module) pbsHandlerList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := []PBSHandler{}
	for name, h := range pbsHandlers {
		out = append(out, PBSHandler{Name: name, Label: h.Label, Write: h.Write, Confirm: h.Confirm, DryRun: h.DryRun, Recent: h.Recent})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	platform.JSON(w, 200, out)
}

// CallPBSStep runs one of the plugin's Flow step handlers for a Flow.
func (m *Module) CallPBSStep(ctx context.Context, u platform.User, conn, handler string, args map[string]any) (any, error) {
	h, ok := pbsHandlers[handler]
	if !ok || !strings.HasPrefix(handler, "flow") {
		return nil, fmt.Errorf("Proxmox Backup Server has no Flow step %q", handler)
	}
	// The Flow engine marks its runs' change origin; the Change Calendar
	// reads it from ctx.
	return m.RunPBS(ctx, nil, nil, u, conn, handler, h, pbsArgs(args), "")
}

// PBSConnection finds a server by ID or name, for Flow steps.
func (m *Module) PBSConnection(ctx context.Context, ref string) (string, error) {
	var id string
	if err := m.DB.QueryRow(ctx, `SELECT id::text FROM proxmox_pbs_servers WHERE id::text=$1 OR name=$1 ORDER BY id::text=$1 DESC LIMIT 1`, ref).Scan(&id); err != nil {
		return "", fmt.Errorf("There is no Proxmox Backup Server %q", ref)
	}
	return id, nil
}

// PBSConnections names every server, ID then name.
func (m *Module) PBSConnections(ctx context.Context) ([][2]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM proxmox_pbs_servers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := [][2]string{}
	for rows.Next() {
		var c [2]string
		if rows.Scan(&c[0], &c[1]) == nil {
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// PBSMigration says what is left of the plugin and the integration built in
// before it, and what was carried over.
type PBSMigration struct {
	PluginInstalled   bool `json:"pluginInstalled"`
	PluginConnections int  `json:"pluginConnections"`
	LegacyServers     int  `json:"legacyServers"`
	// Waiting counts connections or servers not carried over yet.
	Waiting int `json:"waiting"`
	Servers int `json:"servers"`
	// FromPlugin and FromCore count servers carried over from each.
	FromPlugin int `json:"fromPlugin"`
	FromCore   int `json:"fromCore"`
}

func (m *Module) tableExists(ctx context.Context, name string) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&yes)
	return yes
}

// PBSMigrationState reads the carry-over's state.
func (m *Module) PBSMigrationState(ctx context.Context) (PBSMigration, error) {
	var s PBSMigration
	if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE carried_from='plugin'),count(*) FILTER (WHERE carried_from='core') FROM proxmox_pbs_servers`).
		Scan(&s.Servers, &s.FromPlugin, &s.FromCore); err != nil {
		return s, err
	}
	if m.tableExists(ctx, "plugins") {
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plugins WHERE id=$1)`, PBSPlugin).Scan(&s.PluginInstalled)
	}
	if m.tableExists(ctx, "plugin_connections") {
		var waiting int
		_ = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE NOT EXISTS(SELECT 1 FROM proxmox_pbs_servers s WHERE s.id=c.id) AND NOT EXISTS(SELECT 1 FROM proxmox_pbs_carried k WHERE k.id=c.id)) FROM plugin_connections c WHERE plugin=$1`, PBSPlugin).
			Scan(&s.PluginConnections, &waiting)
		s.Waiting += waiting
	}
	if m.tableExists(ctx, "pbs_servers") {
		var waiting int
		_ = m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE NOT EXISTS(SELECT 1 FROM proxmox_pbs_servers s WHERE s.id=p.id) AND NOT EXISTS(SELECT 1 FROM proxmox_pbs_carried k WHERE k.id::text=p.id::text)) FROM pbs_servers p`).
			Scan(&s.LegacyServers, &waiting)
		s.Waiting += waiting
	}
	return s, nil
}

func (m *Module) pbsMigration(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.PBSMigrationState(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the carry-over")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) pbsMigrate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	lines, n, err := m.CarryOverPBS(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not carry the servers over: "+truncate(err.Error(), 300))
		return
	}
	_, _ = m.DB.Exec(r.Context(), `INSERT INTO proxmox_pbs_carry_runs(trigger,carried) VALUES('manual',$1)`, n)
	outcome := fmt.Sprintf("%d carried over", n)
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "proxmox.pbs.carry_over", "proxmox-pbs", outcome, map[string]any{"lines": lines}))
	m.publish(r.Context())
	platform.JSON(w, 200, PBSCarried{Carried: n, Lines: lines})
}

// CarryOverPBS recreates the plugin's connections, and the servers of the
// integration built in before the plugin, as built-in servers under the
// same IDs, with their address, token, pinned fingerprint, Allow changes,
// agent, webhook secret, poll cursor and seen events, so alerts are not
// raised twice. It reads only: the plugin's data stays until the plugin is
// removed, and running it again leaves carried servers as they are.
func (m *Module) CarryOverPBS(ctx context.Context) ([]string, int, error) {
	lines := []string{}
	n := 0
	if m.tableExists(ctx, "plugin_connections") {
		type conn struct{ id, name, sealed string }
		rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name,c.connection FROM plugin_connections c WHERE c.plugin=$1
 AND NOT EXISTS(SELECT 1 FROM proxmox_pbs_servers s WHERE s.id=c.id) AND NOT EXISTS(SELECT 1 FROM proxmox_pbs_carried k WHERE k.id=c.id) ORDER BY c.name`, PBSPlugin)
		if err != nil {
			return lines, n, err
		}
		var list []conn
		for rows.Next() {
			var c conn
			if rows.Scan(&c.id, &c.name, &c.sealed) == nil {
				list = append(list, c)
			}
		}
		rows.Close()
		for _, c := range list {
			line, ok := m.carryConnection(ctx, c.id, c.name, c.sealed)
			lines = append(lines, line)
			if ok {
				n++
			}
		}
	}
	if m.tableExists(ctx, "pbs_servers") {
		rows, err := m.DB.Query(ctx, `SELECT row_to_json(p)::text FROM pbs_servers p WHERE NOT EXISTS(SELECT 1 FROM proxmox_pbs_servers s WHERE s.id::text=p.id::text)
 AND NOT EXISTS(SELECT 1 FROM proxmox_pbs_carried k WHERE k.id::text=p.id::text)`)
		if err != nil {
			return lines, n, err
		}
		var list []map[string]any
		for rows.Next() {
			var raw string
			var v map[string]any
			if rows.Scan(&raw) == nil && json.Unmarshal([]byte(raw), &v) == nil {
				list = append(list, v)
			}
		}
		rows.Close()
		for _, v := range list {
			line, ok := m.carryLegacy(ctx, v)
			lines = append(lines, line)
			if ok {
				n++
			}
		}
	}
	if n > 0 {
		m.publish(ctx)
	}
	return lines, n, nil
}

// carriedAtStart says whether the start-up carry-over already ran.
func (m *Module) carriedAtStart(ctx context.Context) bool {
	var yes bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_pbs_carry_runs WHERE trigger='startup')`).Scan(&yes)
	return yes
}

// markCarried records an ID as carried over, for good: removing the server
// later never brings it back.
func (m *Module) markCarried(ctx context.Context, id, source, name string) {
	_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_carried(id,source,name) VALUES($1,$2,$3) ON CONFLICT (id) DO NOTHING`, id, source, name)
}

// freeName is name, or name with a number when another server has it.
func (m *Module) freeName(ctx context.Context, name string) string {
	name = truncate(strings.TrimSpace(name), 70)
	if name == "" {
		name = "Proxmox Backup Server"
	}
	candidate := name
	for i := 2; i < 100; i++ {
		var taken bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_pbs_servers WHERE name=$1)`, candidate).Scan(&taken)
		if !taken {
			return candidate
		}
		candidate = name + " " + strconv.Itoa(i)
	}
	return name + " " + platform.ID()[:8]
}

func (m *Module) carryConnection(ctx context.Context, id, name, sealed string) (string, bool) {
	values := map[string]string{}
	if sealed != "" {
		plain, err := m.Vault.Open(sealed)
		if err != nil {
			return name + ": its settings could not be decrypted; add it again", false
		}
		if json.Unmarshal([]byte(plain), &values) != nil {
			var loose map[string]any
			_ = json.Unmarshal([]byte(plain), &loose)
			for k, v := range loose {
				values[k] = str(v)
			}
		}
	}
	address, err := pbsAddress(values["url"])
	if err != nil || !tokenPattern.MatchString(values["tokenId"]) {
		return name + ": its address or token ID is not valid; add it again", false
	}
	fingerprint := normalizeFingerprint(values["fingerprint"])
	if fingerprint != "" && !fingerprintPattern.MatchString(fingerprint) {
		fingerprint = ""
	}
	secret := ""
	if values["tokenSecret"] != "" {
		secret = m.Vault.Seal(values["tokenSecret"])
	}
	via := values["server"]
	if !uuidPattern.MatchString(via) {
		via = ""
	}
	var hook string
	var since int64
	var legacy []byte
	if m.tableExists(ctx, "plugin_event_sources") {
		_ = m.DB.QueryRow(ctx, `SELECT secret FROM plugin_event_sources WHERE plugin=$1 AND connection=$2 AND source='notifications'`, PBSPlugin, id).Scan(&hook)
		var cursor []byte
		if m.DB.QueryRow(ctx, `SELECT cursor FROM plugin_event_sources WHERE plugin=$1 AND connection=$2 AND source='health'`, PBSPlugin, id).Scan(&cursor) == nil {
			var c struct {
				Since int64 `json:"since"`
			}
			if json.Unmarshal(cursor, &c) == nil {
				since = c.Since
			}
		}
	}
	if m.tableExists(ctx, "plugin_store") {
		_ = m.DB.QueryRow(ctx, `SELECT value::text FROM plugin_store WHERE plugin=$1 AND key=$2`, PBSPlugin, "c/"+id+"/legacy").Scan(&legacy)
	}
	var legacyValue any
	if len(legacy) > 0 {
		legacyValue = string(legacy)
	}
	final := m.freeName(ctx, name)
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_servers(id,name,url,token_id,token_secret,fingerprint,allow_changes,via_server,carried_from,carried_at,legacy,webhook_secret,poll_since)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,'plugin',now(),$9::jsonb,$10,$11) ON CONFLICT (id) DO NOTHING`,
		id, final, address, values["tokenId"], secret, fingerprint, values["allowChanges"] == "true", via, legacyValue, hook, since)
	if err != nil {
		return name + ": not carried over: " + truncate(err.Error(), 200), false
	}
	if tag.RowsAffected() == 0 {
		return name + ": already carried over", false
	}
	m.markCarried(ctx, id, "plugin", final)
	if m.tableExists(ctx, "plugin_events") {
		// The events the plugin saw, so they are not reported again.
		_, _ = m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_events(id,server_id,source,type,key,dedupe,title,resolve,data,outcome,at)
 SELECT id,connection::uuid,source,type,key,dedupe,title,resolve,data,'carried over from the plugin',at FROM plugin_events WHERE plugin=$1 AND connection=$2
 ON CONFLICT DO NOTHING`, PBSPlugin, id)
	}
	line := name + ": carried over from the plugin"
	if final != name {
		line += " as " + final
	}
	if secret == "" {
		line += "; enter its token secret again"
	}
	return line, true
}

func (m *Module) carryLegacy(ctx context.Context, v map[string]any) (string, bool) {
	id, name := str(v["id"]), str(v["name"])
	if !uuidPattern.MatchString(id) {
		return name + ": not carried over: its ID is not a UUID", false
	}
	address, err := pbsAddress(str(v["url"]))
	if err != nil || !tokenPattern.MatchString(str(v["token_id"])) {
		return name + ": its address or token ID is not valid; add it again", false
	}
	fingerprint := normalizeFingerprint(str(v["fingerprint"]))
	if fingerprint != "" && !fingerprintPattern.MatchString(fingerprint) {
		fingerprint = ""
	}
	// The secret was sealed by this Core's vault: it is kept as it is.
	secret := str(v["token_secret"])
	if secret != "" {
		if _, err := m.Vault.Open(secret); err != nil {
			secret = ""
		}
	}
	legacy, _ := json.Marshal(map[string]any{"name": name, "createdAt": v["created_at"], "discoveredAt": v["discovered_at"], "lastError": str(v["last_error"]), "inventory": v["inventory"]})
	final := m.freeName(ctx, name)
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_pbs_servers(id,name,url,token_id,token_secret,fingerprint,carried_from,carried_at,legacy)
 VALUES($1,$2,$3,$4,$5,$6,'core',now(),$7::jsonb) ON CONFLICT (id) DO NOTHING`, id, final, address, str(v["token_id"]), secret, fingerprint, string(legacy))
	if err != nil {
		return name + ": not carried over: " + truncate(err.Error(), 200), false
	}
	if tag.RowsAffected() == 0 {
		return name + ": already carried over", false
	}
	m.markCarried(ctx, id, "core", final)
	line := name + ": carried over from the earlier built-in integration, read-only"
	if secret == "" {
		line += "; enter its token secret again"
	}
	return line, true
}

// PBSProtection is what a backup server holds of one guest: its backup
// group on each linked server's datastores.
type PBSProtection struct {
	VMID      int        `json:"vmid"`
	Kind      string     `json:"kind"`
	Server    string     `json:"server"`
	ServerID  string     `json:"serverId"`
	Store     string     `json:"store"`
	NS        string     `json:"ns"`
	Group     string     `json:"group"`
	Snapshots float64    `json:"snapshots"`
	Last      *time.Time `json:"last"`
}

// cacheProtection keeps, for a backup server linked to a cluster, the
// vm/<vmid> and ct/<vmid> groups in the datastore and namespace the link
// names. The health poll runs it, so the Guests tab reads no backup server.
func (m *Module) cacheProtection(ctx context.Context, c *pbsClient) {
	var cluster *string
	var store, ns string
	if m.DB.QueryRow(ctx, `SELECT cluster_id::text,cluster_store,cluster_ns FROM proxmox_pbs_servers WHERE id::text=$1`, c.id).Scan(&cluster, &store, &ns) != nil || cluster == nil {
		return
	}
	args := pbsArgs{}
	if store != "" {
		args = pbsArgs{"store": store, "ns": ns}
	}
	groups, err := pbsGroups(ctx, c, args)
	problem := ""
	list := []PBSProtection{}
	if err != nil {
		problem = truncate(err.Error(), 300)
	} else if rows, ok := groups.([]map[string]any); ok {
		for _, g := range rows {
			typ := str(g["type"])
			vmid, convErr := strconv.Atoi(str(g["id"]))
			if (typ != "vm" && typ != "ct") || convErr != nil || vmid <= 0 {
				continue
			}
			if store != "" && (str(g["store"]) != store || strings.Trim(str(g["ns"]), "/") != ns) {
				continue
			}
			p := PBSProtection{VMID: vmid, Kind: typ, ServerID: c.id, Server: c.name, Store: str(g["store"]), NS: str(g["ns"]), Group: str(g["group"]), Snapshots: numOr(g["count"], 0)}
			if t, err := time.Parse(time.RFC3339, str(g["last"])); err == nil {
				p.Last = &t
			}
			list = append(list, p)
		}
	}
	cached, _ := json.Marshal(protectionCache{Groups: list, Problem: problem})
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_pbs_servers SET protection=$2,protection_at=now() WHERE id::text=$1`, c.id, cached)
}

// protectionCache is what the health poll keeps of a server's groups.
type protectionCache struct {
	Groups  []PBSProtection `json:"groups"`
	Problem string          `json:"problem"`
}

// pbsProtection lists, for a cluster, the backup groups its linked backup
// servers hold of the cluster's own guests (vm/<vmid> for a virtual
// machine, ct/<vmid> for a container), in the datastore and namespace each
// link names, as the last health poll read them.
func (m *Module) pbsProtection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	guests := map[string]bool{}
	if inv, err := m.Inventory(ctx, cluster); err == nil {
		for _, g := range inv.Guests {
			kind := "vm"
			if g.Type == "lxc" {
				kind = "ct"
			}
			guests[kind+"/"+strconv.Itoa(g.VMID)] = true
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT name,cluster_store,cluster_ns,protection,protection_at FROM proxmox_pbs_servers WHERE cluster_id::text=$1 ORDER BY name`, cluster)
	if err != nil {
		platform.Error(w, 500, "Could not load the backup servers")
		return
	}
	defer rows.Close()
	out := PBSProtectionReport{Groups: []PBSProtection{}, Problems: []string{}}
	for rows.Next() {
		var name, store, ns string
		var raw []byte
		var at *time.Time
		if rows.Scan(&name, &store, &ns, &raw, &at) != nil {
			continue
		}
		where := "every datastore"
		if store != "" {
			where = store
			if ns != "" {
				where += "/" + ns
			}
		}
		out.Links = append(out.Links, PBSProtectionLink{Server: name, Store: store, NS: ns, Covers: where, ReadAt: at})
		var cache protectionCache
		if len(raw) == 0 || json.Unmarshal(raw, &cache) != nil {
			out.Problems = append(out.Problems, name+": not read yet; the health poll reads it within five minutes")
			continue
		}
		if cache.Problem != "" {
			out.Problems = append(out.Problems, name+": "+cache.Problem)
		}
		for _, g := range cache.Groups {
			if guests[g.Kind+"/"+strconv.Itoa(g.VMID)] {
				out.Groups = append(out.Groups, g)
			}
		}
	}
	platform.JSON(w, 200, out)
}

// PBSProtectionLink is a backup server linked to the cluster and the
// datastore and namespace the link covers.
type PBSProtectionLink struct {
	Server string     `json:"server"`
	Store  string     `json:"store"`
	NS     string     `json:"ns"`
	Covers string     `json:"covers"`
	ReadAt *time.Time `json:"readAt"`
}

// PBSProtectionReport is a cluster's guests' backup groups, and the
// linked backup servers that could not be read.
type PBSProtectionReport struct {
	Groups   []PBSProtection     `json:"groups"`
	Problems []string            `json:"problems"`
	Links    []PBSProtectionLink `json:"links"`
}

// PBSCarried is what a carry-over did.
type PBSCarried struct {
	Carried int      `json:"carried"`
	Lines   []string `json:"lines"`
}

// PBSCallResult is an operation's answer: rows, an object, a message, a
// file to download or a secret shown once.
type PBSCallResult struct {
	Result any `json:"result"`
}

// PBSManifest declares the retired plugin's events, Flow steps and
// connection, so Flows, triggers and the Builder keep finding them under
// its name (plugins.Builtin).
const PBSManifest = `{"id":"wemanageit.pbs","name":"Proxmox Backup Server","version":"built-in","api":4,
"description":"Built into Core under Proxmox. Its events, Flow steps and webhook keep working under the plugin's name.",
"connection":{"multiple":true,"fields":[{"id":"url","label":"Address","type":"url","required":true}]},
"events":[
{"id":"jobFailed","label":"A verify, prune, sync or garbage collection job failed","fields":[{"key":"kind","label":"Job kind","type":"string"},{"key":"job","label":"Job","type":"string"},{"key":"store","label":"Datastore","type":"string"},{"key":"state","label":"Last state","type":"string"},{"key":"task","label":"Task","type":"string"}],"alert":{"level":"warning"}},
{"id":"backupFailed","label":"A backup to PBS failed","fields":[{"key":"target","label":"Datastore and group","type":"string"},{"key":"task","label":"Task","type":"string"},{"key":"status","label":"Status","type":"string"},{"key":"user","label":"Client","type":"string"},{"key":"at","label":"Started","type":"string"}],"alert":{"level":"warning"}},
{"id":"datastoreSpace","label":"A datastore is over 85% full","fields":[{"key":"store","label":"Datastore","type":"string"},{"key":"usedPercent","label":"Used %","type":"number"},{"key":"used","label":"Used bytes","type":"number"},{"key":"total","label":"Size bytes","type":"number"},{"key":"fullBy","label":"Estimated full","type":"string"}],"alert":{"level":"warning"}},
{"id":"datastoreUnavailable","label":"A datastore is unavailable","fields":[{"key":"store","label":"Datastore","type":"string"},{"key":"error","label":"Error","type":"string"}],"alert":{"level":"critical"}},
{"id":"certificateExpiring","label":"PBS's certificate expires within three weeks","fields":[{"key":"expires","label":"Expires","type":"string"},{"key":"subject","label":"Subject","type":"string"},{"key":"days","label":"Days left","type":"number"}],"alert":{"level":"warning"}},
{"id":"notificationError","label":"PBS sent an error notification","fields":[{"key":"severity","label":"Severity","type":"string"},{"key":"kind","label":"Type","type":"string"},{"key":"subject","label":"About","type":"string"},{"key":"fields","label":"PBS's fields","type":"object"},{"key":"at","label":"At","type":"string"}],"alert":{"level":"warning"}},
{"id":"notification","label":"PBS sent a notification","fields":[{"key":"severity","label":"Severity","type":"string"},{"key":"kind","label":"Type","type":"string"},{"key":"subject","label":"About","type":"string"},{"key":"fields","label":"PBS's fields","type":"object"},{"key":"at","label":"At","type":"string"}]}
],
"sources":[{"id":"health","label":"Health check","poll":"pollHealth","every":"5m"},{"id":"notifications","label":"PBS notifications (webhook target)","webhook":{"handler":"notification","verify":"token","header":"Authorization"}}],
"contributes":{"flowSteps":[
{"id":"run-job","label":"Run a PBS job","description":"Runs a verify, prune or sync job now, and optionally waits up to 100 seconds for it to finish. Needs Allow changes.","handler":"flowRunJob","inputs":[{"id":"kind","label":"Kind","type":"select","required":true,"options":[{"value":"verify","label":"Verify"},{"value":"prune","label":"Prune"},{"value":"sync","label":"Sync"}]},{"id":"job","label":"Job ID","type":"text","required":true},{"id":"wait","label":"Wait for it","type":"boolean"}],"outputs":[{"key":"upid","label":"Task","type":"string"},{"key":"status","label":"Status","type":"string"},{"key":"finished","label":"Finished","type":"boolean"}]},
{"id":"garbage-collection","label":"Collect garbage on a PBS datastore","description":"Starts garbage collection, and optionally waits up to 100 seconds. Needs Allow changes.","handler":"flowGc","inputs":[{"id":"store","label":"Datastore","type":"text","required":true},{"id":"wait","label":"Wait for it","type":"boolean"}],"outputs":[{"key":"upid","label":"Task","type":"string"},{"key":"status","label":"Status","type":"string"},{"key":"finished","label":"Finished","type":"boolean"}]},
{"id":"verify","label":"Verify a PBS datastore","description":"Verifies snapshots not verified yet, in a datastore or one namespace. Needs Allow changes.","handler":"flowVerify","inputs":[{"id":"store","label":"Datastore","type":"text","required":true},{"id":"ns","label":"Namespace","type":"text"},{"id":"wait","label":"Wait for it","type":"boolean"}],"outputs":[{"key":"upid","label":"Task","type":"string"},{"key":"status","label":"Status","type":"string"},{"key":"finished","label":"Finished","type":"boolean"}]},
{"id":"datastore-usage","label":"Read a PBS datastore's space","description":"Used, free and total bytes, and the used percentage, for a Flow to decide on.","handler":"flowUsage","inputs":[{"id":"store","label":"Datastore","type":"text","required":true}],"outputs":[{"key":"used","label":"Used bytes","type":"number"},{"key":"available","label":"Free bytes","type":"number"},{"key":"total","label":"Size bytes","type":"number"},{"key":"usedPercent","label":"Used %","type":"number"}]}
]}}`
