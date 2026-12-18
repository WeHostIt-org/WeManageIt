package proxmox

// Expose through the proxy (Phase 2 with Network Paths). On a guest, and
// as a step of the create wizard, an operator publishes an app through a
// connected reverse proxy plugin (plugin API 13, contributes.publish), or
// records that the guest stays internal. Core names no proxy product: the
// plugin creates the resource and its target and says whether its tunnel
// agent picked the change up.
//
// Three modules' rights apply: changing guests (administrator, or the
// Infrastructure administration right), declaring Network Paths intents
// (the Exposure Review right and write access to the guest's Server), and
// the proxy plugin's own right for publishing. Nothing is public by
// default: public needs a reason, and a guest with no exposure is
// recorded as internal only. The intent goes to Network Paths as soon as
// the guest is a WeManageIt Server; until then it waits here.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

const exposeSchema = `CREATE TABLE IF NOT EXISTS proxmox_exposures(id uuid PRIMARY KEY,
 integration_id uuid NOT NULL REFERENCES proxmox_integrations(id) ON DELETE CASCADE,vmid integer NOT NULL DEFAULT 0,guest text NOT NULL DEFAULT '',
 provision_id uuid,mode text NOT NULL CHECK(mode IN ('internal','public','private')),plugin text NOT NULL DEFAULT '',connection text NOT NULL DEFAULT '',
 hostname text NOT NULL DEFAULT '',proto text NOT NULL DEFAULT 'tcp',port integer NOT NULL DEFAULT 0,target_mode text NOT NULL DEFAULT '',
 auth_provider text NOT NULL DEFAULT '',groups jsonb NOT NULL DEFAULT '[]',note text NOT NULL DEFAULT '',
 state text NOT NULL DEFAULT 'waiting',detail text NOT NULL DEFAULT '',resource_id text NOT NULL DEFAULT '',
 tunnel text NOT NULL DEFAULT 'unknown',tunnel_note text NOT NULL DEFAULT '',intent text NOT NULL DEFAULT 'waiting',
 created_by text NOT NULL DEFAULT '',created_by_id text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT now(),updated_at timestamptz NOT NULL DEFAULT now());
ALTER TABLE proxmox_exposures ADD COLUMN IF NOT EXISTS tenant_id bigint NOT NULL DEFAULT 1;
CREATE INDEX IF NOT EXISTS proxmox_exposures_guest ON proxmox_exposures(integration_id,vmid);
CREATE INDEX IF NOT EXISTS proxmox_exposures_pending ON proxmox_exposures(state) WHERE state='waiting' OR intent='waiting';
`

// Publisher is a reverse proxy plugin the Expose step may publish
// through; Right is the plugin right a person needs for it.
type Publisher struct {
	Plugin      string              `json:"plugin"`
	Name        string              `json:"name"`
	Label       string              `json:"label"`
	Right       string              `json:"right"`
	Connections []PublishConnection `json:"connections"`
}

// PublishConnection is one of a publisher's configured connections.
type PublishConnection struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ExposeInput is one Expose request. Mode internal records only the
// intent; public and private publish Hostname to the guest's Port through
// the plugin, private behind AuthProvider with Groups allowed.
type ExposeInput struct {
	Mode         string   `json:"mode"`
	Plugin       string   `json:"plugin"`
	Connection   string   `json:"connection"`
	Hostname     string   `json:"hostname"`
	Proto        string   `json:"proto"`
	Port         int      `json:"port"`
	TargetMode   string   `json:"targetMode"`
	AuthProvider string   `json:"authProvider"`
	Groups       []string `json:"groups"`
	Note         string   `json:"note"`
}

// Exposure is a recorded Expose request and how it went.
type Exposure struct {
	ID           string    `json:"id"`
	VMID         int       `json:"vmid"`
	Guest        string    `json:"guest"`
	Mode         string    `json:"mode"`
	Plugin       string    `json:"plugin"`
	Connection   string    `json:"connection"`
	Hostname     string    `json:"hostname"`
	Proto        string    `json:"proto"`
	Port         int       `json:"port"`
	TargetMode   string    `json:"targetMode"`
	AuthProvider string    `json:"authProvider"`
	Groups       []string  `json:"groups"`
	Note         string    `json:"note"`
	State        string    `json:"state"`
	Detail       string    `json:"detail"`
	ResourceID   string    `json:"resourceId"`
	Tunnel       string    `json:"tunnel"`
	TunnelNote   string    `json:"tunnelNote"`
	Intent       string    `json:"intent"`
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// PublishOptions is what a proxy offers, as its plugin reported it.
type PublishOptions struct {
	AuthProviders []Choice `json:"authProviders"`
	Groups        []Choice `json:"groups"`
	TargetModes   []Choice `json:"targetModes"`
	// Note is the plugin's advice, such as how its tunnel agent picks up
	// new targets.
	Note string `json:"note"`
}

// Choice is one option a plugin offers.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

var (
	publishHostname = regexp.MustCompile(`^(\*\.)?([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	choiceID        = regexp.MustCompile(`^[A-Za-z0-9._:@/-]{1,120}$`)
	exposeModes     = []string{"internal", "public", "private"}
	tunnelStates    = []string{"picked-up", "pending", "recreate", "unknown"}
)

func (m *Module) registerExpose(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-expose/publishers", m.exposePublishers)
	mux.HandleFunc("GET /api/proxmox-expose/options", m.exposeOptions)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/expose", m.listExposures)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/expose", m.expose)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/expose/{exposure}/check", m.checkExposure)
}

// cleanExpose checks a request; it returns the message to refuse with.
func cleanExpose(in *ExposeInput) string {
	in.Mode = strings.TrimSpace(in.Mode)
	in.Note = strings.TrimSpace(in.Note)
	in.Hostname = strings.ToLower(strings.TrimSpace(in.Hostname))
	in.Proto = strings.ToLower(firstNonEmpty(strings.TrimSpace(in.Proto), "tcp"))
	if !slices.Contains(exposeModes, in.Mode) {
		return "Choose internal, public or private"
	}
	if len(in.Note) > 200 {
		return "Keep the note to 200 characters"
	}
	if in.Mode == "internal" {
		*in = ExposeInput{Mode: "internal", Proto: "tcp", Note: in.Note, Groups: []string{}}
		return ""
	}
	switch {
	case in.Plugin == "" || len(in.Plugin) > 100:
		return "Choose the proxy to publish through"
	case len(in.Connection) > 100:
		return "Choose one of the proxy's connections"
	case len(in.Hostname) > 253 || !publishHostname.MatchString(in.Hostname):
		return "Give the hostname as a DNS name, such as app.example.com"
	case in.Proto != "tcp" && in.Proto != "udp":
		return "The protocol is tcp or udp"
	case in.Port < 1 || in.Port > 65535:
		return "The port is 1 to 65535"
	case in.TargetMode != "" && !choiceID.MatchString(in.TargetMode):
		return "Choose one of the proxy's target modes"
	case in.Mode == "public" && len(in.Note) < 5:
		return "Nothing is public by default: give a reason of 5 to 200 characters to publish without authentication"
	case in.Mode == "private" && !choiceID.MatchString(in.AuthProvider):
		return "Choose the authentication the proxy puts in front"
	case len(in.Groups) > 20:
		return "Allow at most 20 roles or groups"
	}
	if in.Mode == "public" {
		in.AuthProvider, in.Groups = "", nil
	}
	groups := []string{}
	for _, g := range in.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) {
			if !choiceID.MatchString(g) {
				return "Choose roles or groups the proxy offers"
			}
			groups = append(groups, g)
		}
	}
	in.Groups = groups
	return ""
}

// publisher finds a publisher by plugin.
func (m *Module) publisher(ctx context.Context, plugin string) (Publisher, error) {
	if m.Publishers == nil {
		return Publisher{}, errors.New("No proxy plugin is connected")
	}
	list, err := m.Publishers(ctx)
	if err != nil {
		return Publisher{}, err
	}
	for _, p := range list {
		if p.Plugin == plugin {
			return p, nil
		}
	}
	return Publisher{}, errors.New("No connected proxy plugin has that name")
}

// mayExpose checks the rights of the modules an Expose request touches,
// for the person themselves. It returns the status and message to refuse
// with.
func (m *Module) mayExpose(ctx context.Context, u platform.User, in ExposeInput, env string) (int, string) {
	if m.MayDeclare == nil || !m.MayDeclare(ctx, u, env) {
		return 403, "Exposing a guest declares its Network Paths intent: it needs the Exposure Review right and write access to the guest's Server"
	}
	if in.Mode == "internal" {
		return 0, ""
	}
	p, err := m.publisher(ctx, in.Plugin)
	if err != nil {
		return 400, err.Error()
	}
	if !slices.ContainsFunc(p.Connections, func(c PublishConnection) bool { return c.ID == in.Connection }) {
		return 400, "Choose one of the proxy's configured connections"
	}
	if m.HoldsRight == nil || !m.HoldsRight(ctx, u.ID, p.Right) {
		return 403, "Publishing through " + p.Name + " needs its right (" + p.Right + ")"
	}
	return 0, ""
}

func (m *Module) exposePublishers(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out := []Publisher{}
	if m.Publishers != nil {
		list, err := m.Publishers(r.Context())
		if err != nil {
			platform.Error(w, 502, "Could not list the proxy plugins")
			return
		}
		out = list
	}
	platform.JSON(w, 200, out)
}

// exposeOptions asks a proxy plugin what it offers. Its answer is checked
// and bounded: a plugin's output is not trusted.
func (m *Module) exposeOptions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, plugin, conn := r.Context(), r.URL.Query().Get("plugin"), r.URL.Query().Get("connection")
	p, err := m.publisher(ctx, plugin)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if !slices.ContainsFunc(p.Connections, func(c PublishConnection) bool { return c.ID == conn }) {
		platform.Error(w, 400, "Choose one of the proxy's configured connections")
		return
	}
	raw, err := m.PublishCall(ctx, plugin, conn, "options", nil)
	if err != nil {
		platform.Error(w, 502, truncate(p.Name+" did not answer: "+err.Error(), 300))
		return
	}
	platform.JSON(w, 200, parseOptions(raw))
}

func parseOptions(raw json.RawMessage) PublishOptions {
	var in struct {
		AuthProviders []Choice `json:"authProviders"`
		Groups        []Choice `json:"groups"`
		TargetModes   []Choice `json:"targetModes"`
		Note          string   `json:"note"`
	}
	_ = json.Unmarshal(raw, &in)
	clean := func(list []Choice) []Choice {
		out := []Choice{}
		for _, c := range list {
			if len(out) < 100 && choiceID.MatchString(c.ID) {
				out = append(out, Choice{ID: c.ID, Label: truncate(firstNonEmpty(strings.TrimSpace(c.Label), c.ID), 80)})
			}
		}
		return out
	}
	return PublishOptions{AuthProviders: clean(in.AuthProviders), Groups: clean(in.Groups), TargetModes: clean(in.TargetModes), Note: truncate(strings.TrimSpace(in.Note), 500)}
}

func (m *Module) listExposures(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	list, err := m.exposures(r.Context(), r.PathValue("id"), g.VMID)
	if err != nil {
		platform.Error(w, 500, "Could not load the exposures")
		return
	}
	platform.JSON(w, 200, list)
}

const exposureColumns = `id::text,vmid,guest,mode,plugin,connection,hostname,proto,port,target_mode,auth_provider,groups,note,state,detail,resource_id,tunnel,tunnel_note,intent,created_by,created_at,updated_at`

func scanExposure(row interface{ Scan(...any) error }) (Exposure, error) {
	var e Exposure
	err := row.Scan(&e.ID, &e.VMID, &e.Guest, &e.Mode, &e.Plugin, &e.Connection, &e.Hostname, &e.Proto, &e.Port, &e.TargetMode, &e.AuthProvider, &e.Groups,
		&e.Note, &e.State, &e.Detail, &e.ResourceID, &e.Tunnel, &e.TunnelNote, &e.Intent, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt)
	if e.Groups == nil {
		e.Groups = []string{}
	}
	return e, err
}

func (m *Module) exposures(ctx context.Context, cluster string, vmid int) ([]Exposure, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+exposureColumns+` FROM proxmox_exposures WHERE integration_id::text=$1 AND vmid=$2 ORDER BY created_at DESC LIMIT 100`, cluster, vmid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Exposure{}
	for rows.Next() {
		if e, err := scanExposure(rows); err == nil {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

// expose publishes an app of a guest, or records that it stays internal.
func (m *Module) expose(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ExposeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if msg := cleanExpose(&in); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx, cluster, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	env := m.servers(ctx, cluster)[strconv.Itoa(g.VMID)].ID
	if status, msg := m.mayExpose(ctx, u, in, env); status != 0 {
		platform.Error(w, status, msg)
		return
	}
	if in.Mode == "public" && m.Recent != nil && !m.Recent(w, r) {
		return
	}
	if in.Mode != "internal" && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.expose.create", "Publish "+in.Hostname+" to "+guestName(g)); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	// One operation at a time per guest: publishing is recorded as one.
	op := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,status,requested_by,created_at)
 SELECT $1::uuid,$2::uuid,$3::text,$4::int,$5::text,$6::text,'expose',$7::text,'running',$8::text,$9::timestamptz
 WHERE NOT EXISTS (SELECT 1 FROM proxmox_operations WHERE integration_id=$2::uuid AND vmid=$4::int AND status IN ('queued','running','approval'))
 AND NOT EXISTS (SELECT 1 FROM job_leases WHERE resource=$10::text)`,
		op, cluster, g.Node, g.VMID, g.Type, g.Name, firstNonEmpty(in.Hostname, "internal"), u.Username, m.now(), fmt.Sprintf("proxmox:%s:%d", cluster, g.VMID))
	if err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Another operation on "+guestName(g)+" is waiting or running")
		return
	}
	opStatus := "failed"
	defer func() {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_operations SET status=$2,finished_at=$3 WHERE id=$1`, op, opStatus, m.now())
	}()
	id, err := m.recordExposure(ctx, cluster, g.VMID, guestName(g), "", in, u)
	if err != nil {
		platform.Error(w, 500, "Could not record the exposure")
		return
	}
	e := m.applyExposure(ctx, id)
	outcome := "success"
	if e.State == "failed" {
		outcome = "failed"
	} else {
		opStatus = "succeeded"
	}
	_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.create", fmt.Sprintf("%s/%d %s", cluster, g.VMID, firstNonEmpty(in.Hostname, "internal")), outcome, nil,
		map[string]any{"mode": in.Mode, "plugin": in.Plugin, "hostname": in.Hostname, "port": in.Port, "authProvider": in.AuthProvider, "groups": in.Groups, "note": in.Note, "state": e.State, "intent": e.Intent})
	platform.JSON(w, 200, e)
}

// recordExposure keeps a request, waiting to be applied.
func (m *Module) recordExposure(ctx context.Context, cluster string, vmid int, guest, provision string, in ExposeInput, u platform.User) (string, error) {
	id := platform.ID()
	var prov any
	if provision != "" {
		prov = provision
	}
	if in.Groups == nil {
		in.Groups = []string{}
	}
	_, err := m.DB.Exec(ctx, `INSERT INTO proxmox_exposures(id,integration_id,vmid,guest,provision_id,mode,plugin,connection,hostname,proto,port,target_mode,auth_provider,groups,note,
 state,intent,created_by,created_by_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'waiting','waiting',$16,$17,$18,$18)`,
		id, cluster, vmid, guest, prov, in.Mode, in.Plugin, in.Connection, in.Hostname, in.Proto, in.Port, in.TargetMode, in.AuthProvider, in.Groups, in.Note, u.Username, u.ID, m.now())
	return id, err
}

// applyExposure publishes a waiting exposure through its plugin and
// records its intent once the guest is a Server. The rights were checked
// when the person asked.
func (m *Module) applyExposure(ctx context.Context, id string) Exposure {
	var cluster string
	e, err := scanExposure(m.DB.QueryRow(ctx, `SELECT `+exposureColumns+` FROM proxmox_exposures WHERE id::text=$1`, id))
	if err == nil {
		err = m.DB.QueryRow(ctx, `SELECT integration_id::text FROM proxmox_exposures WHERE id::text=$1`, id).Scan(&cluster)
	}
	if err != nil {
		return Exposure{ID: id, State: "failed", Detail: "Not found"}
	}
	var byID string
	_ = m.DB.QueryRow(ctx, `SELECT created_by_id FROM proxmox_exposures WHERE id::text=$1`, id).Scan(&byID)
	if e.State == "waiting" && e.VMID > 0 {
		if e.Mode == "internal" {
			e.State, e.Detail = "done", "Internal only: nothing is published"
		} else {
			e = m.publishApp(ctx, cluster, e)
		}
	}
	if e.Intent == "waiting" && e.VMID > 0 && e.State == "done" {
		if env := m.servers(ctx, cluster)[strconv.Itoa(e.VMID)].ID; env != "" && m.DeclareIntent != nil {
			port := e.Port
			if e.Mode == "internal" {
				port = 0
			}
			// An internal default never replaces an intent someone declared.
			if err := m.DeclareIntent(ctx, e.CreatedBy, byID, env, e.Proto, port, e.Mode, firstNonEmpty(e.Note, "Expose step"), e.Mode == "internal"); err == nil {
				e.Intent = "recorded"
			}
		}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state=$2,detail=$3,resource_id=$4,tunnel=$5,tunnel_note=$6,intent=$7,updated_at=$8 WHERE id::text=$1`,
		id, e.State, e.Detail, e.ResourceID, e.Tunnel, e.TunnelNote, e.Intent, m.now())
	return e
}

// guestAddresses are a guest's addresses in the address registry.
func (m *Module) guestAddresses(ctx context.Context, cluster string, vmid int) []string {
	out := []string{}
	rows, err := m.DB.Query(ctx, `SELECT address FROM proxmox_addresses WHERE integration_id::text=$1 AND vmid=$2 ORDER BY address LIMIT 16`, cluster, vmid)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if rows.Scan(&a) == nil {
			out = append(out, a)
		}
	}
	return out
}

// publishApp asks the plugin to create the resource and target.
func (m *Module) publishApp(ctx context.Context, cluster string, e Exposure) Exposure {
	if m.PublishCall == nil {
		e.State, e.Detail = "failed", "No proxy plugin is connected"
		return e
	}
	addresses := m.guestAddresses(ctx, cluster, e.VMID)
	env := m.servers(ctx, cluster)[strconv.Itoa(e.VMID)].ID
	args := map[string]any{"hostname": e.Hostname, "proto": e.Proto, "port": e.Port, "exposure": e.Mode, "authProvider": e.AuthProvider, "groups": e.Groups,
		"targetMode": e.TargetMode, "addresses": addresses, "environmentId": env, "guest": map[string]any{"cluster": cluster, "vmid": e.VMID, "name": e.Guest}}
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := m.PublishCall(pctx, e.Plugin, e.Connection, "apply", args)
	if err != nil {
		e.State, e.Detail = "failed", truncate("The proxy plugin refused: "+err.Error(), 500)
		return e
	}
	res := parsePublished(raw)
	e.State, e.Detail, e.ResourceID, e.Tunnel, e.TunnelNote = "done", firstNonEmpty(res.Detail, "Published"), res.ResourceID, res.Tunnel, res.TunnelNote
	return e
}

type published struct {
	ResourceID, Detail, Tunnel, TunnelNote string
}

// parsePublished bounds what a plugin answered.
func parsePublished(raw json.RawMessage) published {
	var in struct {
		ResourceID string `json:"resourceId"`
		Detail     string `json:"detail"`
		Tunnel     struct {
			State string `json:"state"`
			Note  string `json:"note"`
		} `json:"tunnel"`
	}
	_ = json.Unmarshal(raw, &in)
	out := published{ResourceID: truncate(strings.TrimSpace(in.ResourceID), 120), Detail: truncate(strings.TrimSpace(in.Detail), 500), Tunnel: in.Tunnel.State, TunnelNote: truncate(strings.TrimSpace(in.Tunnel.Note), 500)}
	if !slices.Contains(tunnelStates, out.Tunnel) {
		out.Tunnel = "unknown"
	}
	return out
}

// checkExposure asks the plugin again whether its tunnel agent picked the
// change up.
func (m *Module) checkExposure(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, ok := m.guestFor(w, r)
	if !ok {
		return
	}
	ctx, cluster := r.Context(), r.PathValue("id")
	e, err := scanExposure(m.DB.QueryRow(ctx, `SELECT `+exposureColumns+` FROM proxmox_exposures WHERE id::text=$1 AND integration_id::text=$2 AND vmid=$3`, r.PathValue("exposure"), cluster, g.VMID))
	if err != nil {
		platform.Error(w, 404, "Exposure not found")
		return
	}
	if e.Mode == "internal" || e.State != "done" || m.PublishCall == nil {
		platform.JSON(w, 200, e)
		return
	}
	raw, err := m.PublishCall(ctx, e.Plugin, e.Connection, "status", map[string]any{"resourceId": e.ResourceID, "hostname": e.Hostname})
	if err != nil {
		platform.Error(w, 502, truncate("The proxy plugin did not answer: "+err.Error(), 300))
		return
	}
	res := parsePublished(raw)
	e.Tunnel, e.TunnelNote = res.Tunnel, res.TunnelNote
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET tunnel=$2,tunnel_note=$3,updated_at=$4 WHERE id::text=$1`, e.ID, e.Tunnel, e.TunnelNote, m.now())
	platform.JSON(w, 200, e)
}

// ExposeDue applies exposures the create wizard recorded, once their
// guest exists, and records intents whose guest became a Server. Requests
// older than a week that never found their guest are marked failed.
func (m *Module) ExposeDue(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures e SET vmid=p.vmid,updated_at=$1 FROM proxmox_provisions p
 WHERE e.provision_id=p.id AND e.vmid=0 AND p.vmid>0 AND p.status='succeeded'`, m.now())
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures e SET state='failed',detail='The guest was not created',updated_at=$1 FROM proxmox_provisions p
 WHERE e.provision_id=p.id AND e.state='waiting' AND p.status='failed'`, m.now())
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='failed',detail='No guest after a week',updated_at=$1 WHERE state='waiting' AND vmid=0 AND created_at<$2`, m.now(), m.now().Add(-7*24*time.Hour))
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET intent='not-a-server',updated_at=$1 WHERE intent='waiting' AND state IN ('done','failed') AND created_at<$2`, m.now(), m.now().Add(-7*24*time.Hour))
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM proxmox_exposures WHERE vmid>0 AND (state='waiting' OR intent='waiting' AND state='done') ORDER BY created_at LIMIT 50`)
	if err != nil {
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		m.applyExposure(ctx, id)
	}
}

// exposureMode sums up a guest's exposures for its onboarding: public if
// any app is public, else private, else internal.
func (m *Module) exposureMode(ctx context.Context, cluster string, vmid int) string {
	var mode int
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(CASE mode WHEN 'public' THEN 3 WHEN 'private' THEN 2 ELSE 1 END),1) FROM proxmox_exposures
 WHERE integration_id::text=$1 AND vmid=$2 AND state<>'failed'`, cluster, vmid).Scan(&mode)
	return map[int]string{3: "public", 2: "private", 1: "internal"}[mode]
}
