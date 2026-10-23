package plugins

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// The Core-to-plugin call path (API 6, item 35) and what uses it:
// provisioners, which create storage for Core's own editors and hand its
// credentials to Core only, and import providers (item 48), whose scans
// Core plans and applies through its own API.

// CoreCall is a handler run Core makes for one of its own features.
type CoreCall struct {
	Plugin, Connection, Scope, Handler string
	// Kind is the contribution the handler is declared for, and Purpose
	// what Core runs it for, as audited.
	Kind, Purpose string
	Actor         platform.User
	Args          map[string]any
	Log           io.Writer
}

// CallFor runs a handler for a Core feature: only one the manifest
// declares for that contribution kind, as an actor who may use the
// connection (items 1 and 2). It is audited as plugin.core-call.
func (m *Module) CallFor(ctx context.Context, c CoreCall) (json.RawMessage, error) {
	p, _, err := m.Plugin(ctx, c.Plugin)
	if err != nil {
		return nil, err
	}
	if !declaredFor(&p.Manifest, c.Kind, c.Handler) {
		return nil, fmt.Errorf("%s does not offer %q as a %s", p.Manifest.Name, c.Handler, c.Kind)
	}
	h := p.Manifest.Handlers[c.Handler]
	ctx = platform.WithUser(ctx, c.Actor)
	g, err := m.authorize(ctx, &p, c.Connection, c.Scope, neededRole(h))
	if err != nil {
		return nil, err
	}
	inv := invocation{Connection: c.Connection, Caller: &Caller{ID: c.Actor.ID, Username: c.Actor.Username, Role: workspaces.Caller(ctx).Role},
		Workspace: g.Workspace, Owner: g.Owner, Private: g.Private, Scope: g.Scope, Purpose: c.Purpose, Log: c.Log, ForCore: true}
	if !g.Admin {
		inv.WorkspaceRole = g.Role
	}
	res, err := m.Run(withInvocation(ctx, inv), p.ID, c.Handler, c.Args)
	outcome := "success; " + c.Purpose
	switch {
	case err != nil:
		outcome = truncate("failure: "+err.Error(), 250) + "; " + c.Purpose
	case res.Error != "":
		outcome = truncate("failure: "+res.Error, 250) + "; " + c.Purpose
		err = errors.New(res.Error)
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: c.Actor.Username, ActorID: c.Actor.ID, Action: "plugin.core-call", Resource: p.ID + "/" + c.Handler, Outcome: outcome})
	if err != nil {
		return nil, err
	}
	return res.Result, nil
}

// declaredFor says whether a handler is declared for a contribution kind.
func declaredFor(mf *pluginkit.Manifest, kind, handler string) bool {
	c := mf.Contributes
	if mf.API < 6 || c == nil {
		return false
	}
	switch kind {
	case "provisioner":
		for _, p := range c.Provisioners {
			if p.Handler == handler {
				return true
			}
		}
	case "import":
		for _, x := range c.Imports {
			if x.Scan == handler {
				return true
			}
		}
	}
	return false
}

// Provisioned is what a provisioner returns: an S3 location (endpoint,
// region, bucket, prefix, pathStyle, immutability) or an SFTP one (host,
// port, path, username), with its credentials, for Core only.
type Provisioned struct {
	Endpoint     string `json:"endpoint,omitempty"`
	Region       string `json:"region,omitempty"`
	Bucket       string `json:"bucket,omitempty"`
	Prefix       string `json:"prefix,omitempty"`
	PathStyle    bool   `json:"pathStyle,omitempty"`
	Immutability string `json:"immutability,omitempty"`
	Host         string `json:"host,omitempty"`
	Port         int    `json:"port,omitempty"`
	Path         string `json:"path,omitempty"`
	Username     string `json:"username,omitempty"`
	HostKey      string `json:"hostKey,omitempty"`
	// Credentials are accessKeyId and secretAccessKey (s3), or password
	// or privateKey (sftp).
	Credentials map[string]string `json:"credentials"`
}

// check checks a provisioner's result for its kind.
func (p *Provisioned) check(kind string) error {
	switch kind {
	case "s3":
		if pluginkit.URLHost(p.Endpoint) == "" || p.Bucket == "" || p.Credentials["accessKeyId"] == "" || p.Credentials["secretAccessKey"] == "" {
			return errors.New("an S3 provisioner returns endpoint, bucket and credentials {accessKeyId, secretAccessKey}")
		}
	case "sftp":
		if p.Host == "" || p.Username == "" || (p.Credentials["password"] == "" && p.Credentials["privateKey"] == "") {
			return errors.New("an SFTP provisioner returns host, username and credentials {password} or {privateKey}")
		}
	}
	for k, v := range p.Credentials {
		if len(k) > 40 || len(v) > 16<<10 {
			return errors.New("credentials are short named values")
		}
	}
	return nil
}

// Consumer creates what a provisioner provisioned for one of Core's
// editors, sealing the credentials into it; it returns its ID.
type Consumer func(ctx context.Context, actor platform.User, name string, kind string, p Provisioned) (string, error)

// RegisterConsumer adds one of Core's consumers of provisioners.
func (m *Module) RegisterConsumer(name string, c Consumer) {
	if m.consumers == nil {
		m.consumers = map[string]Consumer{}
	}
	m.consumers[name] = c
}

// Provisioner is a provisioner for an editor, with the connections the
// caller may use.
type ProvisionerOffer struct {
	Plugin      string            `json:"plugin"`
	PluginName  string            `json:"pluginName"`
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Kind        string            `json:"kind"`
	Fields      []pluginkit.Field `json:"fields"`
	Connections []ConnectionRef   `json:"connections"`
}

// ProvisionInput asks a provisioner for storage for a consumer.
type ProvisionInput struct {
	Connection string         `json:"connection"`
	Consumer   string         `json:"consumer"`
	Name       string         `json:"name"`
	Fields     map[string]any `json:"fields"`
}

func (m *Module) registerCoreCalls(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/provisioners", m.listProvisioners)
	mux.HandleFunc("POST /api/plugins/{id}/provisioners/{prov}", m.provision)
	mux.HandleFunc("POST /api/plugins/{id}/imports/{imp}", m.scanImport)
	mux.HandleFunc("GET /api/plugins/{id}/imports/{imp}/{importId}", m.getImport)
	mux.HandleFunc("POST /api/plugins/{id}/imports/{imp}/{importId}/apply", m.applyImport)
	if m.Jobs != nil {
		m.Jobs.Handle("plugin.import.scan", m.runImportScan)
		m.Jobs.Handle("plugin.import.apply", m.runImportApply)
	}
}

func (m *Module) listProvisioners(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	consumer := r.URL.Query().Get("consumer")
	list, err := m.Plugins(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load plugins")
		return
	}
	out := []ProvisionerOffer{}
	for i := range list {
		p := &list[i]
		if p.Manifest.API < 6 || p.Manifest.Contributes == nil {
			continue
		}
		for _, x := range p.Manifest.Contributes.Provisioners {
			if consumer != "" && !containsString(x.Consumers, consumer) {
				continue
			}
			refs, _ := m.connectionRefs(r.Context(), p)
			o := ProvisionerOffer{Plugin: p.ID, PluginName: p.Manifest.Name, ID: x.ID, Label: x.Label, Kind: x.Kind, Fields: x.Fields, Connections: []ConnectionRef{}}
			for _, c := range refs {
				if _, err := m.authorize(r.Context(), p, c.ID, "", "admin"); err == nil {
					o.Connections = append(o.Connections, c)
				}
			}
			if len(o.Connections) > 0 {
				out = append(out, o)
			}
		}
	}
	platform.JSON(w, 200, out)
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// provision runs a provisioner and hands its result to the consumer; the
// response carries only what the consumer created.
func (m *Module) provision(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator", "viewer") {
		return
	}
	var in ProvisionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	x, ok := p.Manifest.Provisioner(r.PathValue("prov"))
	if !ok || p.Manifest.API < 6 || !containsString(x.Consumers, in.Consumer) {
		platform.Error(w, 404, p.Manifest.Name+" provisions no such thing for that editor")
		return
	}
	consumer := m.consumers[in.Consumer]
	if consumer == nil {
		platform.Error(w, 501, "This WeManageIt cannot use provisioned "+in.Consumer+" yet")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		platform.Error(w, 400, "Name what is created, up to 120 characters")
		return
	}
	if _, err := m.authorize(r.Context(), &p, in.Connection, "", "admin"); err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if h := p.Manifest.Handlers[x.Handler]; h.StepUp && m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	if in.Fields == nil {
		in.Fields = map[string]any{}
	}
	actor := workspaces.Caller(r.Context())
	raw, err := m.CallFor(r.Context(), CoreCall{Plugin: p.ID, Connection: in.Connection, Handler: x.Handler, Kind: "provisioner", Purpose: "provision " + in.Consumer,
		Actor: platform.CurrentUser(r), Args: map[string]any{"consumer": in.Consumer, "name": in.Name, "fields": in.Fields}})
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	var out Provisioned
	if err := json.Unmarshal(raw, &out); err != nil {
		platform.Error(w, 502, "The provisioner's result is not valid")
		return
	}
	if err := out.check(x.Kind); err != nil {
		platform.Error(w, 502, "The provisioner's result is not valid: "+err.Error())
		return
	}
	id, err := consumer(r.Context(), platform.CurrentUser(r), in.Name, x.Kind, out)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "plugin.provision", p.ID+"/"+x.ID, "success; "+in.Consumer+" "+id+" by "+actor.Username)
	platform.JSON(w, 200, map[string]string{"consumer": in.Consumer, "id": id})
}

// apiCall runs a request against Core's API in-process, as user.
func (m *Module) apiCall(ctx context.Context, user platform.User, method, path string, body, out any) error {
	if m.API == nil {
		return errors.New("Core's API is unavailable to plugins")
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(platform.WithUser(ctx, user), method, "http://core"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}

// BackupRepositoryConsumer creates a restic repository from a provisioned
// location through Core's own API, with a repository password Core
// generates, so the plugin never sees it (storage question 2).
func (m *Module) BackupRepositoryConsumer(ctx context.Context, actor platform.User, name, kind string, p Provisioned) (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", err
	}
	in := map[string]any{"name": name, "kind": kind, "password": hex.EncodeToString(secret)}
	switch kind {
	case "s3":
		in["config"] = map[string]any{"provider": "other", "endpoint": p.Endpoint, "bucket": p.Bucket, "prefix": p.Prefix, "region": p.Region}
		in["env"] = map[string]string{"AWS_ACCESS_KEY_ID": p.Credentials["accessKeyId"], "AWS_SECRET_ACCESS_KEY": p.Credentials["secretAccessKey"]}
		if p.Immutability != "" {
			in["immutability"] = p.Immutability
		}
	case "sftp":
		auth := "password"
		env := map[string]string{"SFTP_PASSWORD": p.Credentials["password"]}
		if p.Credentials["privateKey"] != "" {
			auth, env = "key", map[string]string{"SFTP_PRIVATE_KEY": p.Credentials["privateKey"]}
		}
		port := p.Port
		if port == 0 {
			port = 22
		}
		in["config"] = map[string]any{"host": p.Host, "port": port, "user": p.Username, "path": p.Path, "hostKey": p.HostKey, "auth": auth}
		in["env"] = env
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := m.apiCall(ctx, actor, "POST", "/api/backup-repositories", in, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// Import providers (item 48).

const importsSchema = `CREATE TABLE IF NOT EXISTS plugin_imports(id uuid PRIMARY KEY,plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,provider text NOT NULL,
 connection text NOT NULL DEFAULT '',scan text NOT NULL DEFAULT '',state text NOT NULL DEFAULT 'scanning',error text NOT NULL DEFAULT '',results jsonb NOT NULL DEFAULT '{}',
 version integer NOT NULL DEFAULT 1,created_by text NOT NULL,created_at timestamptz NOT NULL DEFAULT now(),job_id uuid,applied_at timestamptz);`

// ImportItem is one thing an import provider found, and what applying it
// would do or did.
type ImportItem struct {
	Key    string          `json:"key"`
	Kind   string          `json:"kind"`
	Name   string          `json:"name"`
	Status string          `json:"status,omitempty"`
	Detail string          `json:"detail,omitempty"`
	Notes  []string        `json:"notes,omitempty"`
	Body   json.RawMessage `json:"body,omitempty"`
	Refs   []string        `json:"refs,omitempty"`
	// Plan is what Core can do with it: apply, or why not.
	Plan   string        `json:"plan"`
	Result *ImportResult `json:"result,omitempty"`
}

// importScan is what a scan returns.
type importScan struct {
	Items  []ImportItem `json:"items"`
	Notes  []string     `json:"notes"`
	Report string       `json:"report"`
}

// PluginImport is a scanned import and its plan.
type PluginImport struct {
	ID        string       `json:"id"`
	Plugin    string       `json:"plugin"`
	Provider  string       `json:"provider"`
	State     string       `json:"state"`
	Error     string       `json:"error,omitempty"`
	Version   int          `json:"version"`
	CreatedBy string       `json:"createdBy"`
	CreatedAt time.Time    `json:"createdAt"`
	AppliedAt *time.Time   `json:"appliedAt,omitempty"`
	JobID     string       `json:"jobId,omitempty"`
	Items     []ImportItem `json:"items"`
	Notes     []string     `json:"notes"`
	Report    string       `json:"report,omitempty"`
}

// importTargets are the Core operations each importable kind is created
// with; kinds without one wait for their module.
var importTargets = map[string]string{"alerter": "/api/alerters", "uptimeMonitor": "/api/uptime/monitors", "group": "/api/iam/groups",
	"maintenanceWindow": "/api/uptime/maintenance", "tag": "/api/uptime/tags"}

// ImportScanInput starts a scan.
type ImportScanInput struct {
	Connection string         `json:"connection"`
	Fields     map[string]any `json:"fields"`
}

type importJob struct {
	Import, Plugin, Provider, Connection string
	Fields                               map[string]any
	Items                                []string
	Caller                               *Caller
}

func (m *Module) scanImport(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	var in ImportScanInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	x, ok := p.Manifest.ImportProvider(r.PathValue("imp"))
	if !ok || p.Manifest.API < 6 {
		platform.Error(w, 404, p.Manifest.Name+" has no such import")
		return
	}
	if _, err := m.authorize(r.Context(), &p, in.Connection, "", "admin"); err != nil {
		writeErr(w, err, "Could not check the connection")
		return
	}
	if h := p.Manifest.Handlers[x.Scan]; h.StepUp && m.Host.StepUp != nil && !m.Host.StepUp(w, r) {
		return
	}
	if m.Jobs == nil {
		platform.Error(w, 503, "Executions are unavailable")
		return
	}
	id := platform.ID()
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO plugin_imports(id,plugin,provider,connection,created_by) VALUES($1,$2,$3,$4,$5)`, id, p.ID, x.ID, in.Connection, u.Username); err != nil {
		platform.Error(w, 500, "Could not start the import")
		return
	}
	// Secret fields travel in the job's sealed payload once, and are not
	// kept with the import.
	j, err := m.Jobs.Enqueue(r.Context(), u, "plugin.import.scan", "plugin:"+p.ID, p.Manifest.Name+": scan "+x.Label,
		importJob{Import: id, Plugin: p.ID, Provider: x.ID, Connection: in.Connection, Fields: in.Fields, Caller: callerOf(r)})
	if err == nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE plugin_imports SET job_id=$2 WHERE id=$1`, id, j.ID)
		platform.Audit(m.DB, r, "plugin.import.scan", p.ID+"/"+x.ID, "queued "+id)
	}
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 202, map[string]string{"import": id, "job": j.ID})
}

func (m *Module) runImportScan(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in importJob
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	fail := func(err error) error {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_imports SET state='failed',error=$2 WHERE id=$1`, in.Import, truncate(err.Error(), 2000))
		return err
	}
	p, _, err := m.Plugin(ctx, in.Plugin)
	if err != nil {
		return fail(err)
	}
	x, ok := p.Manifest.ImportProvider(in.Provider)
	if !ok {
		return fail(errors.New("The plugin no longer offers this import"))
	}
	actor := platform.ContextUser(ctx)
	if in.Caller != nil && actor.ID == "" {
		actor = platform.User{ID: in.Caller.ID, Username: in.Caller.Username, Role: in.Caller.Role}
	}
	if in.Fields == nil {
		in.Fields = map[string]any{}
	}
	res, err := m.CallFor(ctx, CoreCall{Plugin: p.ID, Connection: in.Connection, Handler: x.Scan, Kind: "import", Purpose: "import " + x.ID, Actor: actor,
		Args: map[string]any{"fields": in.Fields}, Log: out})
	if err != nil {
		return fail(err)
	}
	var scan importScan
	if err := json.Unmarshal(res, &scan); err != nil {
		return fail(errors.New("The scan must return {items, notes, report}"))
	}
	if len(scan.Items) > 5000 {
		return fail(errors.New("A scan returns up to 5000 items"))
	}
	keys := map[string]bool{}
	for _, it := range scan.Items {
		if it.Key == "" || len(it.Key) > 200 || keys[it.Key] {
			return fail(errors.New("Every item needs its own key of up to 200 characters"))
		}
		keys[it.Key] = true
	}
	sealed, _ := json.Marshal(scan)
	if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_imports SET scan=$2,state='planned',version=version+1 WHERE id=$1`, in.Import, m.Vault.Seal(string(sealed))); err != nil {
		return fail(err)
	}
	fmt.Fprintf(out, "Found %d items; review the plan before applying it.\n", len(scan.Items))
	return nil
}

// loadImport reads an import with its plan.
func (m *Module) loadImport(ctx context.Context, plugin, id string) (PluginImport, error) {
	var x PluginImport
	var sealed string
	var results []byte
	var job *string
	err := m.DB.QueryRow(ctx, `SELECT id::text,plugin,provider,state,error,version,created_by,created_at,applied_at,job_id::text,scan,results FROM plugin_imports WHERE plugin=$1 AND id::text=$2`, plugin, id).
		Scan(&x.ID, &x.Plugin, &x.Provider, &x.State, &x.Error, &x.Version, &x.CreatedBy, &x.CreatedAt, &x.AppliedAt, &job, &sealed, &results)
	if err != nil {
		return x, errors.New("There is no such import")
	}
	if job != nil {
		x.JobID = *job
	}
	x.Items, x.Notes = []ImportItem{}, []string{}
	if sealed != "" {
		plain, err := m.Vault.Open(sealed)
		if err != nil {
			return x, errors.New("The import could not be decrypted")
		}
		var scan importScan
		_ = json.Unmarshal([]byte(plain), &scan)
		x.Items, x.Report = scan.Items, scan.Report
		if scan.Notes != nil {
			x.Notes = scan.Notes
		}
	}
	done := map[string]*ImportResult{}
	_ = json.Unmarshal(results, &done)
	keys := map[string]bool{}
	for _, it := range x.Items {
		keys[it.Key] = true
	}
	for i := range x.Items {
		it := &x.Items[i]
		it.Result = done[it.Key]
		_, target := importTargets[it.Kind]
		var body map[string]any
		switch {
		case !containsString(pluginkit.ImportKinds, it.Kind):
			it.Plan = "unknown kind"
		case !target:
			it.Plan = "unsupported: this WeManageIt has no " + it.Kind + " to create yet"
		case json.Unmarshal(it.Body, &body) != nil:
			it.Plan = "invalid: body is not an object"
		default:
			it.Plan = "apply"
			for _, r := range it.Refs {
				if !keys[r] {
					it.Plan = "invalid: refers to " + r + ", which the scan did not find"
				}
			}
		}
	}
	return x, nil
}

func (m *Module) getImport(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	x, err := m.loadImport(r.Context(), r.PathValue("id"), r.PathValue("importId"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, x)
}

// ImportApplyInput selects the items to apply.
type ImportApplyInput struct {
	Items   []string `json:"items"`
	Version int      `json:"version"`
}

func (m *Module) applyImport(w http.ResponseWriter, r *http.Request) {
	if !instanceAdmin(w, r) {
		return
	}
	var in ImportApplyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	x, err := m.loadImport(r.Context(), r.PathValue("id"), r.PathValue("importId"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if x.Version != in.Version || x.State != "planned" {
		platform.Error(w, 409, "The import changed; reload it and review it again")
		return
	}
	if len(in.Items) == 0 || len(in.Items) > 5000 {
		platform.Error(w, 400, "Select the items to apply")
		return
	}
	u := platform.CurrentUser(r)
	j, err := m.Jobs.Enqueue(r.Context(), u, "plugin.import.apply", "plugin:"+x.Plugin, "Apply an import from "+x.Plugin,
		importJob{Import: x.ID, Plugin: x.Plugin, Items: in.Items, Caller: callerOf(r)})
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE plugin_imports SET job_id=$2,state='applying' WHERE id=$1`, x.ID, j.ID)
	platform.Audit(m.DB, r, "plugin.import.apply", x.Plugin+"/"+x.ID, "queued")
	platform.JSON(w, 202, map[string]string{"job": j.ID})
}

// runImportApply creates the chosen items through Core's API as the
// applying administrator, in dependency order, replacing {{ref:<key>}}
// in a body with the ID Core created for that item.
func (m *Module) runImportApply(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in importJob
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	x, err := m.loadImport(ctx, in.Plugin, in.Import)
	if err != nil {
		return err
	}
	actor := platform.ContextUser(ctx)
	if actor.ID == "" && in.Caller != nil {
		actor = platform.User{ID: in.Caller.ID, Username: in.Caller.Username, Role: in.Caller.Role}
	}
	byKey := map[string]ImportItem{}
	for _, it := range x.Items {
		byKey[it.Key] = it
	}
	chosen := map[string]bool{}
	for _, k := range in.Items {
		chosen[k] = true
	}
	results := map[string]*ImportResult{}
	ids := map[string]string{}
	var order []string
	seen := map[string]int{}
	var visit func(k string) bool
	visit = func(k string) bool {
		switch seen[k] {
		case 1:
			return false
		case 2:
			return true
		}
		seen[k] = 1
		for _, r := range byKey[k].Refs {
			if !visit(r) {
				return false
			}
		}
		seen[k] = 2
		order = append(order, k)
		return true
	}
	keys := append([]string{}, in.Items...)
	sort.Strings(keys)
	for _, k := range keys {
		if !visit(k) {
			results[k] = &ImportResult{Status: "failed", Message: "its references form a loop"}
		}
	}
	created, failed := 0, 0
	for _, k := range order {
		it, ok := byKey[k]
		if !ok || !chosen[k] || results[k] != nil {
			continue
		}
		if it.Plan != "apply" {
			results[k] = &ImportResult{Status: "skipped", Message: it.Plan}
			continue
		}
		body := string(it.Body)
		missing := ""
		for _, r := range it.Refs {
			if ids[r] == "" {
				missing = r
				break
			}
			body = strings.ReplaceAll(body, "{{ref:"+r+"}}", ids[r])
		}
		if missing != "" {
			results[k] = &ImportResult{Status: "failed", Message: "needs " + missing + ", which was not created"}
			failed++
			continue
		}
		var made struct {
			ID string `json:"id"`
		}
		if err := m.apiCall(ctx, actor, "POST", importTargets[it.Kind], json.RawMessage(body), &made); err != nil {
			results[k] = &ImportResult{Status: "failed", Message: err.Error()}
			failed++
			fmt.Fprintf(out, "%s %s: %v\n", it.Kind, it.Name, err)
			continue
		}
		ids[k] = made.ID
		results[k] = &ImportResult{Status: "created", ID: made.ID}
		created++
		fmt.Fprintf(out, "Created %s %s\n", it.Kind, it.Name)
	}
	b, _ := json.Marshal(results)
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_imports SET results=$2,applied_at=now(),state='applied' WHERE id=$1`, x.ID, b)
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor.Username, ActorID: actor.ID, Action: "plugin.import.applied", Resource: x.Plugin + "/" + x.ID,
		Outcome: fmt.Sprintf("created %d, failed %d", created, failed)})
	if failed > 0 {
		return fmt.Errorf("%d item(s) could not be applied; the rest were", failed)
	}
	return nil
}

// ImportResult is what applying an import item did: created, skipped or
// failed, with the ID Core created.
type ImportResult struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
	ID      string `json:"id,omitempty"`
}
