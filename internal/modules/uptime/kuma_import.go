package uptime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/kuma"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// Uptime Kuma import (design §10). An import reads Kuma once (a backup
// file, a live connection or Kuma 2.x's MariaDB), keeps what it found
// sealed in the vault, and shows a plan: each item with what applying it
// would do. Applying runs as an uptime.import execution that creates or
// updates the chosen items through WeManageIt's own API as the importing
// administrator, so validation, encryption and audit apply as usual.

// schemaImport keeps imports (phase h's migration).
const schemaImport = `CREATE TABLE uptime_imports(id uuid PRIMARY KEY,source text NOT NULL CHECK(source IN ('backup','live','mariadb')),
 address text NOT NULL DEFAULT '',kuma_version text NOT NULL DEFAULT '',inventory text NOT NULL,mapping jsonb NOT NULL DEFAULT '{}',
 results jsonb NOT NULL DEFAULT '{}',job_id uuid,version integer NOT NULL DEFAULT 1,created_by text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),applied_at timestamptz);`

// KumaSource says what to read. Credentials are used once and not stored.
type KumaSource struct {
	// Source is backup, live or mariadb.
	Source string `json:"source"`
	// File is the backup's JSON.
	File string `json:"file,omitempty"`
	// Address is Kuma's URL (live).
	Address  string `json:"address,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	// Token is the 2FA code (live).
	Token string `json:"token,omitempty"`
	// Host, Port, Database and TLS reach MariaDB.
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Database string `json:"database,omitempty"`
	TLS      bool   `json:"tls,omitempty"`
	// HistoryDays reads heartbeats over 1–365 days (live and MariaDB).
	HistoryDays int `json:"historyDays,omitempty"`
}

// ImportItem is one thing found in Kuma and what applying it does.
type ImportItem struct {
	Key  string `json:"key"`
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Detail says what it is, such as a monitor's type and address.
	Detail string `json:"detail"`
	// Status is new, exists (a WeManageIt item of the same name) or
	// attention (it cannot be created as it is; Reasons say why).
	Status string `json:"status"`
	// Action is the planned action: create, update or skip; Actions are
	// the choices.
	Action     string        `json:"action"`
	Actions    []string      `json:"actions"`
	Reasons    []string      `json:"reasons"`
	Notes      []string      `json:"notes"`
	ExistingID string        `json:"existingId,omitempty"`
	Result     *ImportResult `json:"result,omitempty"`
}

// ImportResult is what the last apply did with an item: created, updated,
// skipped, attention or failed.
type ImportResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	ID      string `json:"id,omitempty"`
}

// ImportDockerHost is a Kuma Docker host and the environment its container
// monitors use.
type ImportDockerHost struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Daemon string `json:"daemon"`
	// EnvironmentID is the chosen WeManageIt environment ("" unmapped).
	EnvironmentID string `json:"environmentId"`
	Monitors      int    `json:"monitors"`
}

// ImportTarget is something a Kuma Docker host can map to.
type ImportTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is environment. Phase f adds socket-proxy hosts here.
	Kind string `json:"kind"`
}

// UptimeImport is a read Kuma and its plan.
type UptimeImport struct {
	ID          string             `json:"id"`
	Source      string             `json:"source"`
	Address     string             `json:"address"`
	KumaVersion string             `json:"kumaVersion"`
	CreatedAt   time.Time          `json:"createdAt"`
	CreatedBy   string             `json:"createdBy"`
	Version     int                `json:"version"`
	JobID       string             `json:"jobId"`
	AppliedAt   *time.Time         `json:"appliedAt"`
	Items       []ImportItem       `json:"items"`
	DockerHosts []ImportDockerHost `json:"dockerHosts"`
	Targets     []ImportTarget     `json:"targets"`
	// AppriseURL is the Apprise API address Kuma's Apprise notifications use.
	AppriseURL string `json:"appriseUrl"`
	// HistoryDays and HistoryBeats describe the history that was read.
	HistoryDays  int      `json:"historyDays"`
	HistoryBeats int      `json:"historyBeats"`
	Notes        []string `json:"notes"`
}

// UptimeImportSummary is an import in the list.
type UptimeImportSummary struct {
	ID        string     `json:"id"`
	Source    string     `json:"source"`
	Address   string     `json:"address"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy string     `json:"createdBy"`
	AppliedAt *time.Time `json:"appliedAt"`
	Applied   int        `json:"applied"`
}

// ImportMapping maps Kuma's Docker hosts and sets the Apprise address.
type ImportMapping struct {
	DockerHosts map[string]string `json:"dockerHosts"`
	AppriseURL  string            `json:"appriseUrl"`
	Version     int               `json:"version"`
}

// ImportApply chooses each item's action (missing keys keep the planned
// action), whether history is imported, and whether new monitors start
// paused.
type ImportApply struct {
	Actions map[string]string `json:"actions"`
	History bool              `json:"history"`
	Paused  bool              `json:"paused"`
	Version int               `json:"version"`
}

type importRunInput struct {
	ImportID string            `json:"importId"`
	Actions  map[string]string `json:"actions"`
	History  bool              `json:"history"`
	Paused   bool              `json:"paused"`
}

func (m *Module) registerImport(mux *http.ServeMux) {
	if m.Jobs != nil {
		m.Jobs.Handle("uptime.import", m.executeImport)
	}
	mux.HandleFunc("GET /api/uptime/imports", m.listImports)
	mux.HandleFunc("POST /api/uptime/imports", m.readKuma)
	mux.HandleFunc("GET /api/uptime/imports/{id}", m.getImport)
	mux.HandleFunc("PUT /api/uptime/imports/{id}/mapping", m.mapImport)
	mux.HandleFunc("POST /api/uptime/imports/{id}/apply", m.applyImport)
	mux.HandleFunc("DELETE /api/uptime/imports/{id}", m.removeImport)
	mux.HandleFunc("GET /api/uptime/export", m.export)
}

// minKumaPushToken is the shortest Kuma push token an import keeps; shorter
// ones get a new token.
const minKumaPushToken = 20

// maxKumaUpload bounds a Kuma import request: a backup file can be large,
// beyond platform.Decode's 2 MiB.
const maxKumaUpload = 64 << 20

// decodeLarge is platform.Decode with a larger body limit: one JSON object,
// no unknown fields.
func decodeLarge(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			platform.Error(w, 413, fmt.Sprintf("The import is larger than %d MiB", limit>>20))
			return false
		}
		platform.Error(w, 400, "Invalid request body")
		return false
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		platform.Error(w, 400, "Expected one JSON object")
		return false
	}
	return true
}

func (m *Module) kumaClient() *http.Client {
	if m.KumaClient != nil {
		return m.KumaClient
	}
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (m *Module) readSource(ctx context.Context, in KumaSource) (kuma.Inventory, error) {
	switch in.Source {
	case "backup":
		if strings.TrimSpace(in.File) == "" {
			return kuma.Inventory{}, errors.New("Choose a backup file")
		}
		return kuma.ParseBackup([]byte(in.File))
	case "live":
		return kuma.Live{Address: strings.TrimRight(strings.TrimSpace(in.Address), "/"), Username: in.Username, Password: in.Password, Token: strings.TrimSpace(in.Token),
			HistoryDays: in.HistoryDays, HTTP: m.kumaClient()}.Read(ctx)
	case "mariadb":
		return kuma.MariaDB{Host: in.Host, Port: in.Port, User: in.Username, Password: in.Password, Database: in.Database, TLS: in.TLS, HistoryDays: in.HistoryDays}.Read(ctx)
	}
	return kuma.Inventory{}, errors.New("Choose a backup file, a live connection or MariaDB")
}

func (m *Module) readKuma(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in KumaSource
	if !decodeLarge(w, r, &in, maxKumaUpload) {
		return
	}
	limit := 3 * time.Minute
	if in.HistoryDays > 0 {
		limit = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), limit)
	defer cancel()
	inv, err := m.readSource(ctx, in)
	if err != nil {
		platform.Audit(m.DB, r, "uptime.import.read", in.Source, "failed")
		slog.ErrorContext(r.Context(), "Uptime import: reading the source failed", "source", in.Source, "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(inv)
	id := platform.ID()
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO uptime_imports(id,source,address,kuma_version,inventory,created_by) VALUES($1,$2,$3,$4,$5,$6)`,
		id, inv.Source, inv.Address, inv.Version, m.Vault.Seal(string(raw)), platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the import")
		return
	}
	platform.Audit(m.DB, r, "uptime.import.read", "uptime-import:"+id, "success")
	out, err := m.loadImport(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

type storedImport struct {
	id, source, address, version string
	inv                          kuma.Inventory
	mapping                      ImportMapping
	results                      map[string]ImportResult
	revision                     int
	jobID                        string
	createdBy                    string
	createdAt                    time.Time
	appliedAt                    *time.Time
}

func (m *Module) storedImport(ctx context.Context, id string) (storedImport, error) {
	var s storedImport
	if !uuidPattern.MatchString(id) {
		return s, pgx.ErrNoRows
	}
	var sealed string
	var mapping, results []byte
	var job *string
	err := m.DB.QueryRow(ctx, `SELECT id::text,source,address,kuma_version,inventory,mapping,results,version,job_id::text,created_by,created_at,applied_at FROM uptime_imports WHERE id=$1`, id).
		Scan(&s.id, &s.source, &s.address, &s.version, &sealed, &mapping, &results, &s.revision, &job, &s.createdBy, &s.createdAt, &s.appliedAt)
	if err != nil {
		return s, err
	}
	if job != nil {
		s.jobID = *job
	}
	plain, err := m.Vault.Open(sealed)
	if err == nil {
		err = json.Unmarshal([]byte(plain), &s.inv)
	}
	if err != nil {
		return s, errors.New("Could not read the saved import")
	}
	_ = json.Unmarshal(mapping, &s.mapping)
	_ = json.Unmarshal(results, &s.results)
	if s.results == nil {
		s.results = map[string]ImportResult{}
	}
	if s.mapping.DockerHosts == nil {
		s.mapping.DockerHosts = map[string]string{}
	}
	return s, nil
}

// call runs a request against Core's API as user, in process.
func (m *Module) call(ctx context.Context, user platform.User, method, path string, body, out any) error {
	if m.API == nil {
		return errors.New("The API is not available")
	}
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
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

// existing is what WeManageIt already has, by name.
type existing struct {
	id      string
	version int
}

type kumaPlanned struct {
	items       []ImportItem
	byKey       map[string]*ImportItem
	monitors    map[string]importedMonitor
	alerters    map[string]alerterDraft
	proxies     map[string]Proxy
	windows     map[string]Window
	pages       map[string]PageInput
	incidents   map[string]IncidentInput
	dockerHosts []ImportDockerHost
	targets     []ImportTarget
	kinds       map[string]alertKind
	// existing WeManageIt items by kind and lower-case name.
	have map[string]map[string]existing
}

func (p *kumaPlanned) add(it ImportItem) {
	if it.Reasons == nil {
		it.Reasons = []string{}
	}
	if it.Notes == nil {
		it.Notes = []string{}
	}
	if it.ExistingID != "" && len(it.Reasons) > 0 {
		// It is skipped as existing; updating it would need attention.
		it.Notes = append(it.Notes, "It cannot be updated from Kuma: "+strings.Join(it.Reasons, " "))
		it.Reasons, it.Actions = []string{}, []string{"skip"}
	}
	switch {
	case len(it.Reasons) > 0:
		it.Status, it.Action, it.Actions = "attention", "skip", []string{"skip"}
	case it.ExistingID != "":
		it.Status, it.Action = "exists", "skip"
		if it.Actions == nil {
			it.Actions = []string{"skip", "update"}
		}
	default:
		it.Status, it.Action, it.Actions = "new", "create", []string{"create", "skip"}
	}
	p.items = append(p.items, it)
}

func (m *Module) loadExisting(ctx context.Context) (map[string]map[string]existing, error) {
	have := map[string]map[string]existing{}
	queries := map[string]string{
		"monitor":      `SELECT id::text,name,version FROM uptime_monitors ORDER BY created_at`,
		"notification": `SELECT id::text,name,version FROM alerters`,
		"tag":          `SELECT id::text,name,1 FROM uptime_tags`,
		"proxy":        `SELECT id::text,name,version FROM uptime_proxies`,
		"maintenance":  `SELECT id::text,title,version FROM uptime_maintenance ORDER BY created_at`,
		"page":         `SELECT id::text,slug,version FROM uptime_pages`,
		"page-name":    `SELECT id::text,name,version FROM uptime_pages`,
		"incident":     `SELECT i.id::text,p::text||'/'||i.title,i.version FROM uptime_incidents i,unnest(i.page_ids) p`,
		"domain":       `SELECT id::text,hostname,1 FROM uptime_domains`,
	}
	for kind, q := range queries {
		rows, err := m.DB.Query(ctx, q)
		if err != nil {
			return nil, err
		}
		have[kind] = map[string]existing{}
		for rows.Next() {
			var id, name string
			var version int
			if err := rows.Scan(&id, &name, &version); err != nil {
				rows.Close()
				return nil, err
			}
			key := strings.ToLower(strings.TrimSpace(name))
			if _, dup := have[kind][key]; !dup {
				have[kind][key] = existing{id, version}
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// Proxies also match by address.
	rows, err := m.DB.Query(ctx, `SELECT id::text,protocol,host,port,version FROM uptime_proxies`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, protocol, host string
		var port, version int
		if err := rows.Scan(&id, &protocol, &host, &port, &version); err != nil {
			return nil, err
		}
		have["proxy"][strings.ToLower(kumaProxyName(protocol, host, port))] = existing{id, version}
	}
	return have, rows.Err()
}

// plan maps the inventory against what WeManageIt has now.
func (m *Module) planImport(ctx context.Context, user platform.User, s storedImport) (*kumaPlanned, error) {
	have, err := m.loadExisting(ctx)
	if err != nil {
		return nil, err
	}
	p := &kumaPlanned{have: have, byKey: map[string]*ImportItem{}, monitors: map[string]importedMonitor{}, alerters: map[string]alerterDraft{}, proxies: map[string]Proxy{},
		windows: map[string]Window{}, pages: map[string]PageInput{}, incidents: map[string]IncidentInput{}, kinds: map[string]alertKind{}}
	var kinds []alertKind
	if err := m.call(ctx, user, "GET", "/api/alerters/kinds", nil, &kinds); err == nil {
		for _, k := range kinds {
			p.kinds[k.Name] = k
		}
	}
	find := func(kind, name string) existing { return have[kind][strings.ToLower(strings.TrimSpace(name))] }
	inv := s.inv

	// Docker hosts map to environments: as chosen, or by matching name.
	rows, err := m.DB.Query(ctx, `SELECT id::text,name FROM environments WHERE kind='docker' ORDER BY name`)
	if err == nil {
		for rows.Next() {
			var t ImportTarget
			if rows.Scan(&t.ID, &t.Name) == nil {
				t.Kind = "environment"
				p.targets = append(p.targets, t)
			}
		}
		rows.Close()
	}
	// Phase f (socket proxy) adds its read-only Docker hosts to p.targets
	// here, with Kind "socket-proxy", and the docker monitor's resource
	// points at the chosen host.
	if p.targets == nil {
		p.targets = []ImportTarget{}
	}
	hostEnv := map[string]string{}
	hostName := map[string]string{}
	for _, h := range inv.DockerHosts {
		dh := ImportDockerHost{ID: h.ID(), Name: h.Str("name"), Daemon: h.Str("docker_daemon", "dockerDaemon")}
		chosen, set := s.mapping.DockerHosts[dh.ID]
		if !set {
			for _, t := range p.targets {
				if strings.EqualFold(t.Name, dh.Name) {
					chosen = t.ID
				}
			}
		}
		if chosen != "" && !slices.ContainsFunc(p.targets, func(t ImportTarget) bool { return t.ID == chosen }) {
			chosen = ""
		}
		dh.EnvironmentID = chosen
		for _, mon := range inv.Monitors {
			if mon.Str("type") == "docker" && kumaID(mon.Str("docker_host", "dockerHost")) == dh.ID {
				dh.Monitors++
			}
		}
		hostEnv[dh.ID], hostName[dh.ID] = chosen, dh.Name
		p.dockerHosts = append(p.dockerHosts, dh)
	}
	if p.dockerHosts == nil {
		p.dockerHosts = []ImportDockerHost{}
	}

	// Tags.
	for _, t := range inv.Tags {
		name := strings.TrimSpace(t.Str("name"))
		if name == "" {
			continue
		}
		it := ImportItem{Key: "tag:" + strings.ToLower(name), Kind: "tag", Name: name, Detail: mapKumaTagColor(t.Str("color")), ExistingID: find("tag", name).id}
		if utf8.RuneCountInString(name) > 60 {
			it.Reasons = append(it.Reasons, "Tag names have up to 60 characters.")
		}
		p.add(it)
	}
	// Proxies.
	for _, o := range inv.Proxies {
		px, reasons := mapKumaProxy(o)
		key := "proxy:" + o.ID()
		p.proxies[key] = px
		it := ImportItem{Key: key, Kind: "proxy", Name: px.Name, Detail: map[bool]string{true: "Default proxy", false: "Proxy"}[px.Default], Reasons: reasons, ExistingID: find("proxy", px.Name).id}
		if px.Username != "" {
			it.Notes = append(it.Notes, "With a user name and password.")
		}
		p.add(it)
	}
	// Notifications.
	for _, o := range inv.Notifications {
		a, notes, reasons := mapKumaNotification(o, p.kinds, s.mapping.AppriseURL)
		key := "notification:" + o.ID()
		p.alerters[key] = a
		detail := o.Str("type")
		if a.Kind != "" {
			label := a.Kind
			if k, ok := p.kinds[a.Kind]; ok && k.Label != "" {
				label = k.Label
			}
			detail = o.Str("type") + " → " + label
		}
		it := ImportItem{Key: key, Kind: "notification", Name: a.Name, Detail: detail, Notes: notes, Reasons: reasons, ExistingID: find("notification", a.Name).id}
		p.add(it)
	}
	// Monitors.
	remote := map[string]string{}
	for _, b := range inv.RemoteBrowsers {
		remote[b.ID()] = b.Str("url")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	for _, o := range inv.Monitors {
		km := mapKumaMonitor(o, remote)
		key := "monitor:" + o.ID()
		in := km.Input
		if in.Type == "docker" {
			env := hostEnv[km.DockerHost]
			if env == "" {
				name := hostName[km.DockerHost]
				if name == "" {
					name = "its Docker host"
				}
				km.Reasons = append(km.Reasons, "Map "+name+" to an environment under Docker hosts.")
			} else {
				var c struct {
					Container string `json:"container"`
				}
				_ = json.Unmarshal(in.Spec, &c)
				km.Input.Resource = &Resource{Kind: "container", EnvironmentID: env, Name: c.Container, Label: c.Container}
				in.Resource = km.Input.Resource
			}
		}
		if len(km.Reasons) == 0 {
			// Check the settings as saving will, without references that
			// are only resolved on apply.
			check := in
			check.ParentID, check.ProxyID, check.Tags, check.Alerters = nil, nil, nil, []string{}
			if _, err := tx.Exec(ctx, `SAVEPOINT kuma_check`); err == nil {
				if _, _, err := m.validate(ctx, tx, platform.ID(), &check, nil); err != nil {
					km.Reasons = append(km.Reasons, err.Error()+".")
				}
				_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT kuma_check`)
			}
		}
		p.monitors[key] = km
		detail := in.Type
		var target struct {
			URL      string `json:"url"`
			Hostname string `json:"hostname"`
		}
		_ = json.Unmarshal(in.Spec, &target)
		if target.URL != "" {
			detail += " · " + target.URL
		} else if target.Hostname != "" {
			detail += " · " + target.Hostname
		}
		it := ImportItem{Key: key, Kind: "monitor", Name: in.Name, Detail: detail, Notes: km.Notes, Reasons: km.Reasons, ExistingID: find("monitor", in.Name).id}
		switch {
		case km.PushToken != "" && len(km.PushToken) < minKumaPushToken:
			it.Notes = append(it.Notes, fmt.Sprintf("Its push token is shorter than %d characters and could be guessed, so it gets a new one: the service that pushes must use the new URL.", minKumaPushToken))
		case km.PushToken != "":
			it.Notes = append(it.Notes, "Its push token is kept, so push clients only change their host.")
		}
		if n := len(inv.Beats[o.ID()]); n > 0 {
			it.Notes = append(it.Notes, fmt.Sprintf("%d beats of history.", n))
		}
		p.add(it)
	}
	// Maintenance.
	for _, o := range inv.Maintenance {
		win, notes, reasons := mapKumaWindow(o)
		key := "maintenance:" + o.ID()
		p.windows[key] = win
		var pages []string
		o.JSON(&pages, "statusPages")
		if len(pages) > 0 {
			notes = append(notes, "It applied to status pages in Kuma; it covers those pages' monitors here.")
		}
		p.add(ImportItem{Key: key, Kind: "maintenance", Name: win.Title, Detail: win.Strategy, Notes: notes, Reasons: reasons, ExistingID: find("maintenance", win.Title).id})
	}
	// Status pages, their incidents and domains.
	for _, sp := range inv.StatusPages {
		in, notes, reasons := mapKumaPage(sp)
		key := "page:" + in.Slug
		ex := find("page", in.Slug)
		if ex.id == "" {
			if other := find("page-name", in.Name); other.id != "" {
				in.Name = in.Title + " (" + in.Slug + ")"
			}
		}
		p.pages[key] = in
		monitors := 0
		for _, g := range sp.Groups {
			monitors += len(g.Monitors)
		}
		if in.CSS != "" {
			notes = append(notes, "Its custom CSS is sanitized; anything unsafe is refused.")
		}
		p.add(ImportItem{Key: key, Kind: "page", Name: in.Title, Detail: fmt.Sprintf("/status/%s · %d groups, %d monitors", in.Slug, len(sp.Groups), monitors),
			Notes: notes, Reasons: reasons, ExistingID: ex.id})
		if sp.Incident != nil && sp.Incident.Str("title")+sp.Incident.Str("content") != "" {
			inc := mapKumaIncident(sp.Incident)
			ikey := "incident:" + in.Slug
			p.incidents[ikey] = inc
			existingID := ""
			if ex.id != "" {
				existingID = find("incident", ex.id+"/"+inc.Title).id
			}
			p.add(ImportItem{Key: ikey, Kind: "incident", Name: inc.Title, Detail: "On " + in.Title + " · " + inc.Style, ExistingID: existingID, Actions: []string{"skip"},
				Notes: []string{"Kuma's incidents have no state; it opens as investigating and pinned."}})
		}
		for _, d := range sp.Domains {
			host, err := normalizeHostname(d)
			it := ImportItem{Key: "domain:" + strings.ToLower(d), Kind: "domain", Name: d, Detail: "On " + in.Title, Actions: []string{"skip"},
				Notes: []string{"Added as pending: it serves the page once its DNS is checked."}}
			if err != nil {
				it.Reasons = []string{err.Error() + "."}
			} else {
				it.Name, it.ExistingID = host, find("domain", host).id
			}
			p.add(it)
		}
	}
	for i := range p.items {
		it := &p.items[i]
		if r, ok := s.results[it.Key]; ok {
			r := r
			it.Result = &r
		}
		p.byKey[it.Key] = it
	}
	return p, nil
}

func (m *Module) loadImport(ctx context.Context, user platform.User, id string) (UptimeImport, error) {
	s, err := m.storedImport(ctx, id)
	if err != nil {
		return UptimeImport{}, err
	}
	p, err := m.planImport(ctx, user, s)
	if err != nil {
		return UptimeImport{}, err
	}
	out := UptimeImport{ID: s.id, Source: s.source, Address: s.address, KumaVersion: s.version, CreatedAt: s.createdAt, CreatedBy: s.createdBy, Version: s.revision,
		JobID: s.jobID, AppliedAt: s.appliedAt, Items: p.items, DockerHosts: p.dockerHosts, Targets: p.targets, AppriseURL: s.mapping.AppriseURL,
		HistoryDays: s.inv.HistoryDays, Notes: s.inv.Notes}
	for _, b := range s.inv.Beats {
		out.HistoryBeats += len(b)
	}
	if out.Items == nil {
		out.Items = []ImportItem{}
	}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	if s.inv.APIKeys > 0 {
		out.Notes = append(out.Notes, fmt.Sprintf("Kuma has %d API key(s); they are not imported. Create WeManageIt API keys for scripts and Prometheus.", s.inv.APIKeys))
	}
	return out, nil
}

func (m *Module) getImport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.loadImport(r.Context(), platform.CurrentUser(r), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Import not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) listImports(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,source,address,created_by,created_at,applied_at,
 (SELECT count(*) FROM jsonb_each(results) e WHERE e.value->>'status' IN ('created','updated')) FROM uptime_imports ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		platform.Error(w, 500, "Could not load imports")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (UptimeImportSummary, error) {
		var s UptimeImportSummary
		err := row.Scan(&s.ID, &s.Source, &s.Address, &s.CreatedBy, &s.CreatedAt, &s.AppliedAt, &s.Applied)
		return s, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not read imports")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) mapImport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ImportMapping
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	s, err := m.storedImport(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Import not found")
		return
	}
	if in.DockerHosts == nil {
		in.DockerHosts = map[string]string{}
	}
	for host, env := range in.DockerHosts {
		if !slices.ContainsFunc(s.inv.DockerHosts, func(h kuma.Object) bool { return h.ID() == host }) {
			platform.Error(w, 400, "Unknown Kuma Docker host "+host)
			return
		}
		if env == "" {
			continue
		}
		var kind string
		if !uuidPattern.MatchString(env) || m.DB.QueryRow(r.Context(), `SELECT kind FROM environments WHERE id=$1`, env).Scan(&kind) != nil || kind != "docker" {
			platform.Error(w, 400, "Map Docker hosts to Docker environments")
			return
		}
	}
	in.AppriseURL = strings.TrimSpace(in.AppriseURL)
	if in.AppriseURL != "" && !strings.HasPrefix(in.AppriseURL, "http://") && !strings.HasPrefix(in.AppriseURL, "https://") {
		platform.Error(w, 400, "The Apprise API address starts with http:// or https://")
		return
	}
	raw, _ := json.Marshal(map[string]any{"dockerHosts": in.DockerHosts, "appriseUrl": in.AppriseURL})
	tag, err := m.DB.Exec(r.Context(), `UPDATE uptime_imports SET mapping=$2,version=version+1 WHERE id=$1 AND version=$3`, id, raw, in.Version)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The import changed; reload it and try again")
		return
	}
	out, err := m.loadImport(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) applyImport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.Jobs == nil {
		platform.Error(w, 503, "Executions are not available")
		return
	}
	var in ImportApply
	if !platform.Decode(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	s, err := m.storedImport(r.Context(), id)
	if err != nil {
		platform.Error(w, 404, "Import not found")
		return
	}
	if s.revision != in.Version {
		platform.Error(w, 409, "The import changed; reload it and review it again")
		return
	}
	if len(in.Actions) > 20000 {
		platform.Error(w, 400, "Too many items")
		return
	}
	for key, action := range in.Actions {
		if !slices.Contains([]string{"create", "update", "skip"}, action) || len(key) > 300 {
			platform.Error(w, 400, "Each action is create, update or skip")
			return
		}
	}
	var busy bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM jobs WHERE id=(SELECT job_id FROM uptime_imports WHERE id=$1) AND state IN ('pending','running'))`, id).Scan(&busy)
	if busy {
		platform.Error(w, 409, "This import is being applied")
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "uptime.import", "uptime-import:"+id, "Import from Uptime Kuma ("+s.address+")",
		importRunInput{ImportID: id, Actions: in.Actions, History: in.History, Paused: in.Paused})
	if err == nil {
		_, _ = m.DB.Exec(r.Context(), `UPDATE uptime_imports SET job_id=$2 WHERE id=$1`, id, j.ID)
		platform.Audit(m.DB, r, "uptime.import.apply", "uptime-import:"+id, "queued")
	}
	jobs.Accepted(w, j, err)
}

func (m *Module) removeImport(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "Import not found")
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM uptime_imports WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM jobs WHERE id=uptime_imports.job_id AND state IN ('pending','running'))`, id)
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Import not found, or it is being applied")
		return
	}
	platform.Audit(m.DB, r, "uptime.import.remove", "uptime-import:"+id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
