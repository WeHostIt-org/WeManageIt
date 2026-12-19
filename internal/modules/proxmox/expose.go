package proxmox

// Expose through the proxy (Phase 2 with Network Paths). On a guest, and
// as a step of the create wizard, an operator publishes an app through a
// connected reverse proxy plugin (plugin API 14, contributes.publish), or
// records that the guest stays internal. Core names no proxy product: the
// plugin creates, updates and removes the resource and its target and
// says whether its tunnel agent picked the change up.
//
// Three modules' rights apply: changing guests (administrator, or the
// Infrastructure administration right), declaring Network Paths intents
// (the Exposure Review right and write access to the guest's Server), and
// the proxy plugin's own right for publishing. Nothing is public by
// default: public needs a reason, anything but internal needs a browser
// session with a recent sign-in, and a guest with no exposure is recorded
// as internal only. The intent goes to Network Paths as soon as the guest
// is a WeManageIt Server; until then it waits here.
//
// An exposure belongs to a guest, not to its number: the guest's identity
// (name, creation time, configuration digest and card MAC addresses) is
// recorded with the request and checked before publishing and before the
// intent is declared. A request the create wizard queued is applied later
// for the person who asked, with their rights, the Change Calendar and
// the plugin's options checked again, and expires after the configured
// hours. When the guest is deleted or replaced, its exposures are marked
// orphaned and their proxy resources removed; a removal that fails raises
// an alert.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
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
ALTER TABLE proxmox_exposures ADD COLUMN IF NOT EXISTS identity jsonb;
ALTER TABLE proxmox_exposures ADD COLUMN IF NOT EXISTS expires_at timestamptz;
ALTER TABLE proxmox_exposures ADD COLUMN IF NOT EXISTS claimed_at timestamptz;
ALTER TABLE proxmox_exposures ADD COLUMN IF NOT EXISTS addresses jsonb NOT NULL DEFAULT '[]';
CREATE INDEX IF NOT EXISTS proxmox_exposures_guest ON proxmox_exposures(integration_id,vmid);
CREATE INDEX IF NOT EXISTS proxmox_exposures_pending ON proxmox_exposures(state) WHERE state='waiting' OR intent='waiting';
CREATE UNIQUE INDEX IF NOT EXISTS proxmox_exposures_hostname ON proxmox_exposures(hostname) WHERE hostname<>'' AND state NOT IN ('failed','removed','expired');
ALTER TABLE proxmox_guest_settings ADD COLUMN IF NOT EXISTS expose_hours integer NOT NULL DEFAULT 24;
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
// the plugin, private behind AuthProvider with Groups allowed. Private
// with no groups lets everyone who can sign in through AuthProvider in:
// ConfirmNoGroups says the person meant that.
type ExposeInput struct {
	Mode            string   `json:"mode"`
	Plugin          string   `json:"plugin"`
	Connection      string   `json:"connection"`
	Hostname        string   `json:"hostname"`
	Proto           string   `json:"proto"`
	Port            int      `json:"port"`
	TargetMode      string   `json:"targetMode"`
	AuthProvider    string   `json:"authProvider"`
	Groups          []string `json:"groups"`
	Note            string   `json:"note"`
	ConfirmNoGroups bool     `json:"confirmNoGroups"`
}

// Exposure is a recorded Expose request and how it went. State is
// waiting, applying, done, unknown (the proxy may hold a resource: check
// it there), failed, expired, orphaned (the guest is gone and removing its
// resource failed) or removed. Intent is waiting, recorded, not-a-server
// refused, kept (someone declared another intent before it could be
// recorded; theirs stays) or withdrawn.
type Exposure struct {
	ID           string     `json:"id"`
	VMID         int        `json:"vmid"`
	Guest        string     `json:"guest"`
	Mode         string     `json:"mode"`
	Plugin       string     `json:"plugin"`
	Connection   string     `json:"connection"`
	Hostname     string     `json:"hostname"`
	Proto        string     `json:"proto"`
	Port         int        `json:"port"`
	TargetMode   string     `json:"targetMode"`
	AuthProvider string     `json:"authProvider"`
	Groups       []string   `json:"groups"`
	Note         string     `json:"note"`
	State        string     `json:"state"`
	Detail       string     `json:"detail"`
	ResourceID   string     `json:"resourceId"`
	Tunnel       string     `json:"tunnel"`
	TunnelNote   string     `json:"tunnelNote"`
	Intent       string     `json:"intent"`
	Addresses    []string   `json:"addresses"`
	CreatedBy    string     `json:"createdBy"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	ExpiresAt    *time.Time `json:"expiresAt"`
}

// input is the request an exposure records.
func (e Exposure) input() ExposeInput {
	return ExposeInput{Mode: e.Mode, Plugin: e.Plugin, Connection: e.Connection, Hostname: e.Hostname, Proto: e.Proto, Port: e.Port, TargetMode: e.TargetMode,
		AuthProvider: e.AuthProvider, Groups: e.Groups, Note: e.Note, ConfirmNoGroups: true}
}

// summary is what the audit keeps of an exposure.
func (e Exposure) summary() map[string]any {
	return map[string]any{"mode": e.Mode, "plugin": e.Plugin, "hostname": e.Hostname, "port": e.Port, "authProvider": e.AuthProvider, "groups": e.Groups,
		"targetMode": e.TargetMode, "note": e.Note, "state": e.State, "intent": e.Intent, "resourceId": e.ResourceID}
}

// live says whether the proxy may hold a resource for the exposure.
func (e Exposure) live() bool {
	return e.Mode != "internal" && (e.State == "done" || e.State == "unknown" || e.State == "orphaned" || e.State == "applying")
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
	// No wildcards: one exposure publishes one name.
	publishHostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	choiceID        = regexp.MustCompile(`^[A-Za-z0-9._:@/-]{1,120}$`)
	exposeModes     = []string{"internal", "public", "private"}
	tunnelStates    = []string{"picked-up", "pending", "recreate", "unknown"}
	macPattern      = regexp.MustCompile(`^[0-9A-Fa-f]{2}(:[0-9A-Fa-f]{2}){5}$`)
	cardKey         = regexp.MustCompile(`^(net|ipconfig)\d{1,2}$`)
	errHostnameUsed = errors.New("hostname already exposed")
	errGuestBusy    = errors.New("another operation is waiting or running")
)

// exposeApplyStale is how long an exposure may stay applying before it
// counts as unknown; exposeOrphanEvery is how often exposures are checked
// against their guests.
const (
	exposeApplyStale  = 10 * time.Minute
	exposeOrphanEvery = 10 * time.Minute
)

func (m *Module) registerExpose(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/proxmox-expose/publishers", m.exposePublishers)
	mux.HandleFunc("GET /api/proxmox-expose/options", m.exposeOptions)
	mux.HandleFunc("GET /api/proxmox/{id}/guests/{vmid}/expose", m.listExposures)
	mux.HandleFunc("POST /api/proxmox/{id}/guests/{vmid}/expose", m.expose)
	mux.HandleFunc("PUT /api/proxmox/{id}/guests/{vmid}/expose/{exposure}", m.changeExposure)
	mux.HandleFunc("DELETE /api/proxmox/{id}/guests/{vmid}/expose/{exposure}", m.removeExposure)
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
	case strings.Contains(in.Hostname, "*"):
		return "Publish one name: wildcards are not allowed"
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
		in.AuthProvider, in.Groups, in.ConfirmNoGroups = "", nil, false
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

// exposeGate is what a person asking to publish must show: anything but
// internal needs a browser session with a recent sign-in (API keys, MCP
// and AI clients are refused), and private with no groups an explicit
// confirmation.
func (m *Module) exposeGate(w http.ResponseWriter, r *http.Request, in ExposeInput) bool {
	if in.Mode == "internal" {
		return true
	}
	if in.Mode == "private" && len(in.Groups) == 0 && !in.ConfirmNoGroups {
		platform.Error(w, 400, "No roles or groups are chosen, so everyone who can sign in through "+in.AuthProvider+" gets in: confirm that, or choose groups")
		return false
	}
	if r.Header.Get("Authorization") != "" {
		platform.Error(w, 403, "Publishing a guest needs a browser session: API keys and AI clients are refused")
		return false
	}
	if m.Recent == nil {
		platform.Error(w, 403, "Publishing a guest needs a recent sign-in")
		return false
	}
	return m.Recent(w, r)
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

// checkRequest checks an Expose request for a person: the three modules'
// rights, the hostname and the plugin's own options. own is the exposure
// being changed, if any.
func (m *Module) checkRequest(ctx context.Context, u platform.User, in ExposeInput, env, own string) (int, string) {
	if status, msg := m.mayExpose(ctx, u, in, env); status != 0 {
		return status, msg
	}
	if in.Mode == "internal" {
		return 0, ""
	}
	if status, msg := m.checkHostname(ctx, in.Hostname, own); status != 0 {
		return status, msg
	}
	return m.checkOptions(ctx, in)
}

// checkOptions checks a request against what the plugin itself offers.
func (m *Module) checkOptions(ctx context.Context, in ExposeInput) (int, string) {
	if m.PublishCall == nil {
		return 400, "No proxy plugin is connected"
	}
	pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, err := m.PublishCall(pctx, in.Plugin, in.Connection, "options", nil)
	if err != nil {
		return 502, truncate("The proxy plugin did not say what it offers: "+err.Error(), 300)
	}
	o := parseOptions(raw)
	has := func(list []Choice, id string) bool {
		return slices.ContainsFunc(list, func(c Choice) bool { return c.ID == id })
	}
	if in.Mode == "private" && !has(o.AuthProviders, in.AuthProvider) {
		return 400, "Choose an authentication the proxy offers"
	}
	for _, g := range in.Groups {
		if !has(o.Groups, g) {
			return 400, "Choose roles or groups the proxy offers"
		}
	}
	if in.TargetMode != "" && !has(o.TargetModes, in.TargetMode) {
		return 400, "Choose one of the proxy's target modes"
	}
	return 0, ""
}

// checkHostname refuses a name already exposed, one of WeManageIt's own
// (its address and the status page domains it serves) and a name under
// another tenant's domain.
func (m *Module) checkHostname(ctx context.Context, host, own string) (int, string) {
	if m.PublicURL != nil {
		if u, err := url.Parse(m.PublicURL(ctx)); err == nil && strings.EqualFold(u.Hostname(), host) {
			return 409, host + " is WeManageIt's own address"
		}
	}
	pctx := tenant.AsPlatform(ctx)
	var n int
	if err := m.DB.QueryRow(pctx, `SELECT count(*) FROM proxmox_exposures WHERE hostname=$1 AND state NOT IN ('failed','removed','expired') AND id::text<>$2`, host, own).Scan(&n); err != nil {
		return 500, "Could not check the hostname"
	}
	if n > 0 {
		return 409, host + " is already exposed"
	}
	checks := []struct {
		query, msg string
		args       []any
	}{
		{`SELECT count(*) FROM uptime_domains WHERE hostname=$1`, host + " is a status page domain WeManageIt serves", []any{host}},
		{`SELECT count(*) FROM tenant_domains WHERE status<>'removed' AND tenant_id<>$2 AND ($1=domain OR right($1,length(domain)+1)='.'||domain)`,
			host + " is under another tenant's domain", []any{host, int64(tenant.Of(ctx))}},
	}
	for _, c := range checks {
		err := m.DB.QueryRow(pctx, c.query, c.args...).Scan(&n)
		var pe *pgconn.PgError
		switch {
		case errors.As(err, &pe) && pe.Code == "42P01":
			// The module that keeps these names is not installed.
		case err != nil:
			return 500, "Could not check the hostname"
		case n > 0:
			return 409, c.msg
		}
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

const exposureColumns = `id::text,vmid,guest,mode,plugin,connection,hostname,proto,port,target_mode,auth_provider,groups,note,state,detail,resource_id,tunnel,tunnel_note,intent,addresses,created_by,created_at,updated_at,expires_at`

func scanExposure(row interface{ Scan(...any) error }, extra ...any) (Exposure, error) {
	var e Exposure
	err := row.Scan(append([]any{&e.ID, &e.VMID, &e.Guest, &e.Mode, &e.Plugin, &e.Connection, &e.Hostname, &e.Proto, &e.Port, &e.TargetMode, &e.AuthProvider, &e.Groups,
		&e.Note, &e.State, &e.Detail, &e.ResourceID, &e.Tunnel, &e.TunnelNote, &e.Intent, &e.Addresses, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt, &e.ExpiresAt}, extra...)...)
	if e.Groups == nil {
		e.Groups = []string{}
	}
	if e.Addresses == nil {
		e.Addresses = []string{}
	}
	return e, err
}

// exposureRow is an exposure with what only Core reads: its cluster, the
// person who asked and the guest's recorded identity.
type exposureRow struct {
	Exposure
	cluster, byID string
	identity      map[string]any
}

func (m *Module) loadExposure(ctx context.Context, id string) (exposureRow, error) {
	var x exposureRow
	e, err := scanExposure(m.DB.QueryRow(ctx, `SELECT `+exposureColumns+`,integration_id::text,created_by_id,identity FROM proxmox_exposures WHERE id::text=$1`, id),
		&x.cluster, &x.byID, &x.identity)
	x.Exposure = e
	return x, err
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

// cardFacts reads a guest's network cards: their MAC addresses and the
// static addresses configured on them (a container's ip= and ip6=, a
// machine's cloud-init ipconfig).
func cardFacts(cfg GuestConfig) (macs, addresses []string) {
	macs, addresses = []string{}, []string{}
	for _, e := range cfg.Entries {
		if !cardKey.MatchString(e.Key) {
			continue
		}
		for _, part := range strings.Split(e.Value, ",") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch {
			case strings.HasPrefix(e.Key, "net") && macPattern.MatchString(v):
				macs = append(macs, strings.ToUpper(v))
			case k == "ip" || k == "ip6":
				a, _, _ := strings.Cut(v, "/")
				if addr, err := netip.ParseAddr(a); err == nil && !addr.IsLoopback() && !addr.IsLinkLocalUnicast() && !slices.Contains(addresses, addr.String()) {
					addresses = append(addresses, addr.String())
				}
			}
		}
	}
	slices.Sort(macs)
	return slices.Compact(macs), addresses
}

// exposureIdentity is what an exposure records of its guest.
func exposureIdentity(cfg GuestConfig) map[string]any {
	id := cfg.identity()
	id["macs"], _ = cardFacts(cfg)
	return id
}

// errOtherGuest says the guest an exposure names is not the one it was
// made for.
type errOtherGuest struct{ error }

// sameExposedGuest compares a live guest with an exposure's recorded
// identity. Without a creation time the digest changes with every edit,
// so the cards' MAC addresses, when recorded, tell the same guest apart.
func sameExposedGuest(recorded map[string]any, cfg GuestConfig) error {
	err := sameGuest(recorded, cfg)
	if err == nil || recorded == nil {
		if err != nil {
			return errOtherGuest{err}
		}
		return nil
	}
	name, _ := recorded["name"].(string)
	created, _ := recorded["created"].(string)
	var macs []string
	switch v := recorded["macs"].(type) {
	case []string:
		macs = v
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				macs = append(macs, s)
			}
		}
	}
	now, _ := cardFacts(cfg)
	if name == cfg.Name && created == "" && cfg.Created == "" && len(macs) > 0 && slices.Equal(macs, now) {
		return nil
	}
	return errOtherGuest{err}
}

// guestNow reads a discovered guest's configuration from Proxmox.
func (m *Module) guestNow(ctx context.Context, cluster string, vmid int) (Guest, *Client, GuestConfig, error) {
	g, err := m.guestOf(ctx, cluster, vmid)
	if err != nil {
		return g, nil, GuestConfig{}, err
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return g, nil, GuestConfig{}, err
	}
	cfg, err := c.readConfig(ctx, g)
	if err != nil {
		return g, c, cfg, errors.New("Could not read the guest's configuration: " + err.Error())
	}
	return g, c, cfg, nil
}

// exposeAddresses are the addresses a proxy target may use, from Proxmox
// first (the guest agent, then the cards' configuration) and the address
// registry last.
func (m *Module) exposeAddresses(ctx context.Context, cluster string, g Guest, c *Client, cfg GuestConfig) []string {
	if c != nil {
		if a := c.addresses(ctx, g); len(a) > 0 {
			return a[:min(len(a), 16)]
		}
	}
	if _, a := cardFacts(cfg); len(a) > 0 {
		return a[:min(len(a), 16)]
	}
	return m.guestAddresses(ctx, cluster, g.VMID)
}

// lockGuest records an expose operation on a guest: one operation at a
// time per guest.
func (m *Module) lockGuest(ctx context.Context, cluster string, g Guest, target, by string) (string, error) {
	op := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,status,requested_by,created_at)
 SELECT $1::uuid,$2::uuid,$3::text,$4::int,$5::text,$6::text,'expose',$7::text,'running',$8::text,$9::timestamptz
 WHERE NOT EXISTS (SELECT 1 FROM proxmox_operations WHERE integration_id=$2::uuid AND vmid=$4::int AND status IN ('queued','running','approval'))
 AND NOT EXISTS (SELECT 1 FROM job_leases WHERE resource=$10::text)`,
		op, cluster, g.Node, g.VMID, g.Type, g.Name, target, by, m.now(), fmt.Sprintf("proxmox:%s:%d", cluster, g.VMID))
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", errGuestBusy
	}
	return op, nil
}

func (m *Module) unlockGuest(ctx context.Context, op string, ok bool) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE proxmox_operations SET status=$2,finished_at=$3 WHERE id=$1`, op, map[bool]string{true: "succeeded", false: "failed"}[ok], m.now())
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
	if !m.exposeGate(w, r, in) {
		return
	}
	if status, msg := m.checkRequest(ctx, u, in, env, ""); status != 0 {
		platform.Error(w, status, msg)
		return
	}
	_, c, cfg, err := m.guestNow(ctx, cluster, g.VMID)
	if err != nil {
		platform.Error(w, 502, truncate(err.Error(), 300))
		return
	}
	if in.Mode != "internal" && len(m.exposeAddresses(ctx, cluster, g, c, cfg)) == 0 {
		platform.Error(w, 409, "No address is known for "+guestName(g)+": neither its guest agent, its cards' configuration nor the address registry gives one")
		return
	}
	if in.Mode != "internal" && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.expose.create", "Publish "+in.Hostname+" to "+guestName(g)); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	before, _ := m.exposures(ctx, cluster, g.VMID)
	op, err := m.lockGuest(ctx, cluster, g, firstNonEmpty(in.Hostname, "internal"), u.Username)
	if errors.Is(err, errGuestBusy) {
		platform.Error(w, 409, "Another operation on "+guestName(g)+" is waiting or running")
		return
	} else if err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	id, err := m.recordExposure(ctx, m.DB, cluster, g.VMID, guestName(g), "", in, u, exposureIdentity(cfg))
	if err != nil {
		m.unlockGuest(ctx, op, false)
		if errors.Is(err, errHostnameUsed) {
			platform.Error(w, 409, in.Hostname+" is already exposed")
		} else {
			platform.Error(w, 500, "Could not record the exposure")
		}
		return
	}
	e := m.applyExposure(ctx, id, true)
	m.unlockGuest(ctx, op, e.State == "done")
	outcome := "success"
	if e.State != "done" {
		outcome = "failed"
	}
	summaries := []map[string]any{}
	for _, b := range before {
		if b.State != "removed" && b.State != "failed" && b.State != "expired" {
			summaries = append(summaries, b.summary())
		}
	}
	_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.create", fmt.Sprintf("%s/%d %s", cluster, g.VMID, firstNonEmpty(in.Hostname, "internal")), outcome,
		map[string]any{"exposures": summaries}, e.summary())
	platform.JSON(w, 200, e)
}

// recordExposure keeps a request, waiting to be applied. q is the pool or
// the create wizard's transaction. A request expires after the guest
// settings' hours when it was not applied by then.
func (m *Module) recordExposure(ctx context.Context, q platform.Execer, cluster string, vmid int, guest, provision string, in ExposeInput, u platform.User, identity map[string]any) (string, error) {
	id := platform.ID()
	var prov, ident any
	if provision != "" {
		prov = provision
	}
	if identity != nil {
		ident = identity
	}
	if in.Groups == nil {
		in.Groups = []string{}
	}
	hours := 24
	if s, err := m.guestSettings(ctx); err == nil && s.ExposeHours > 0 {
		hours = s.ExposeHours
	}
	now := m.now()
	_, err := q.Exec(ctx, `INSERT INTO proxmox_exposures(id,integration_id,vmid,guest,provision_id,mode,plugin,connection,hostname,proto,port,target_mode,auth_provider,groups,note,
 state,intent,created_by,created_by_id,created_at,updated_at,identity,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,'waiting','waiting',$16,$17,$18,$18,$19,$20)`,
		id, cluster, vmid, guest, prov, in.Mode, in.Plugin, in.Connection, in.Hostname, in.Proto, in.Port, in.TargetMode, in.AuthProvider, in.Groups, in.Note, u.Username, u.ID, now,
		ident, now.Add(time.Duration(hours)*time.Hour))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return "", errHostnameUsed
	}
	return id, err
}

// applyExposure claims a waiting exposure (state applying, so the live
// request and the loop never publish it twice), checks its guest is the
// one it was made for and publishes it through its plugin; then it records
// the intent once the guest is a Server. live is a request the person is
// waiting on, whose rights and Change Calendar were checked moments ago;
// otherwise they are checked again for the person who asked, as they are
// now, and the outcome is audited.
func (m *Module) applyExposure(ctx context.Context, id string, live bool) Exposure {
	tag, err := m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='applying',claimed_at=$2,updated_at=$2 WHERE id::text=$1 AND state='waiting' AND vmid>0`, id, m.now())
	claimed := err == nil && tag.RowsAffected() == 1
	x, err := m.loadExposure(ctx, id)
	if err != nil {
		return Exposure{ID: id, State: "failed", Detail: "Not found", Groups: []string{}, Addresses: []string{}}
	}
	e := x.Exposure
	declare := e.State == "done" && e.Intent == "waiting"
	if !claimed && !declare {
		return e
	}
	before := e.summary()
	if claimed {
		before["state"] = "waiting"
	}
	var u platform.User
	active := false
	if m.ActiveUser != nil {
		u, active = m.ActiveUser(ctx, x.byID)
	}
	env := m.servers(ctx, x.cluster)[strconv.Itoa(e.VMID)].ID
	var g Guest
	var c *Client
	var cfg GuestConfig
	var readErr, otherErr error
	if claimed || env != "" {
		g, c, cfg, readErr = m.guestNow(ctx, x.cluster, e.VMID)
		if readErr == nil && x.identity == nil {
			// A guest the create wizard made: the request records it the
			// first time it finds it.
			x.identity = exposureIdentity(cfg)
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET identity=$2 WHERE id::text=$1`, id, x.identity)
		}
		if readErr == nil {
			otherErr = sameExposedGuest(x.identity, cfg)
		}
	}
	if claimed {
		in := e.input()
		switch {
		case !active:
			e.State, e.Detail = "failed", "Not published: the person who asked is no longer active"
		case !live && e.ExpiresAt != nil && m.now().After(*e.ExpiresAt):
			e.State, e.Detail = "expired", "The request expired before it could be applied"
		case readErr != nil:
			// Proxmox did not answer: try again next round.
			e.State, e.Detail = "waiting", truncate(readErr.Error(), 500)
		case otherErr != nil:
			e.State, e.Detail = "failed", truncate("Not published: "+otherErr.Error(), 500)
		default:
			status, msg := 0, ""
			if !live {
				status, msg = m.checkRequest(ctx, u, in, env, e.ID)
			}
			if status == 0 && !live && in.Mode != "internal" && m.ChangeGate != nil {
				if err := m.ChangeGate(ctx, u, "proxmox.expose.create", "Publish "+in.Hostname+" to "+e.Guest); err != nil {
					status, msg = 409, err.Error()
				}
			}
			addresses := []string{}
			if status == 0 && in.Mode != "internal" {
				if addresses = m.exposeAddresses(ctx, x.cluster, g, c, cfg); len(addresses) == 0 {
					status, msg = 409, "no address is known for the guest from its guest agent, its cards or the address registry"
				}
			}
			switch {
			case status != 0:
				e.State, e.Detail = "failed", truncate("Not published: "+msg, 500)
			case in.Mode == "internal":
				e.State, e.Detail = "done", "Internal only: nothing is published"
			default:
				e.Addresses = addresses
				e = m.publishApp(ctx, x.cluster, e, env)
			}
		}
	}
	if e.State == "done" && e.Intent == "waiting" && env != "" && m.DeclareIntent != nil && readErr == nil {
		switch {
		case otherErr != nil:
			e.Intent = "refused"
		case !active || m.MayDeclare == nil || !m.MayDeclare(ctx, u, env):
			// The person who asked may no longer declare intents for this
			// Server.
			e.Intent = "refused"
		default:
			port := e.Port
			if e.Mode == "internal" {
				port = 0
			}
			// An internal default never replaces an intent someone declared,
			// and neither does a request applied after the person asked:
			// an intent someone declared since then is theirs.
			recorded, err := m.DeclareIntent(ctx, e.CreatedBy, x.byID, env, e.Proto, port, e.Mode, firstNonEmpty(e.Note, "Expose step"), e.Mode == "internal" || !live)
			switch {
			case err != nil:
			case recorded || live:
				e.Intent = "recorded"
			default:
				e.Intent = "kept"
			}
		}
	}
	if e.Addresses == nil {
		e.Addresses = []string{}
	}
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state=$2,detail=$3,resource_id=$4,tunnel=$5,tunnel_note=$6,intent=$7,addresses=$8,updated_at=$9 WHERE id::text=$1`,
		id, e.State, e.Detail, e.ResourceID, e.Tunnel, e.TunnelNote, e.Intent, e.Addresses, m.now())
	if claimed && !live && e.State != "waiting" {
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: e.CreatedBy, ActorID: x.byID, Action: "proxmox.expose.apply",
			Resource: fmt.Sprintf("%s/%d %s", x.cluster, e.VMID, firstNonEmpty(e.Hostname, "internal")), Outcome: map[bool]string{true: "success", false: "failed"}[e.State == "done"],
			Details: map[string]any{"before": before, "after": e.summary()}})
	}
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

// publishApp asks the plugin to create the resource and target, or to
// update the one it made before (resourceId). When the plugin refuses, it
// is asked by hostname whether a resource exists before the exposure is
// called failed: one that may be live is unknown.
func (m *Module) publishApp(ctx context.Context, cluster string, e Exposure, env string) Exposure {
	if m.PublishCall == nil {
		e.State, e.Detail = "failed", "No proxy plugin is connected"
		return e
	}
	args := map[string]any{"hostname": e.Hostname, "proto": e.Proto, "port": e.Port, "exposure": e.Mode, "authProvider": e.AuthProvider, "groups": e.Groups,
		"targetMode": e.TargetMode, "addresses": e.Addresses, "environmentId": env, "guest": map[string]any{"cluster": cluster, "vmid": e.VMID, "name": e.Guest}}
	if e.ResourceID != "" {
		args["resourceId"] = e.ResourceID
	}
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := m.PublishCall(pctx, e.Plugin, e.Connection, "apply", args)
	if err != nil {
		return m.afterApplyError(ctx, e, err)
	}
	res := parsePublished(raw)
	e.State, e.Detail, e.ResourceID, e.Tunnel, e.TunnelNote = "done", firstNonEmpty(res.Detail, "Published"), firstNonEmpty(res.ResourceID, e.ResourceID), res.Tunnel, res.TunnelNote
	return e
}

// afterApplyError asks the plugin, by hostname, whether a refused apply
// left a resource behind.
func (m *Module) afterApplyError(ctx context.Context, e Exposure, applyErr error) Exposure {
	refused := truncate("The proxy plugin refused: "+applyErr.Error(), 300)
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	raw, err := m.PublishCall(pctx, e.Plugin, e.Connection, "status", map[string]any{"hostname": e.Hostname, "resourceId": e.ResourceID})
	if err != nil {
		e.State, e.Detail = "unknown", truncate(refused+". It did not say afterwards whether "+e.Hostname+" exists: check the proxy, then remove or try again", 500)
		return e
	}
	res := parsePublished(raw)
	if !res.Exists {
		e.State, e.Detail = "failed", refused
		return e
	}
	e.State, e.ResourceID, e.Tunnel, e.TunnelNote = "unknown", firstNonEmpty(res.ResourceID, e.ResourceID), res.Tunnel, res.TunnelNote
	e.Detail = truncate(refused+". The proxy holds a resource for "+e.Hostname+": remove it or try again", 500)
	return e
}

type published struct {
	ResourceID, Detail, Tunnel, TunnelNote string
	// Exists is a status answer saying the proxy holds a resource.
	Exists bool
}

// parsePublished bounds what a plugin answered.
func parsePublished(raw json.RawMessage) published {
	var in struct {
		ResourceID string `json:"resourceId"`
		Detail     string `json:"detail"`
		Exists     bool   `json:"exists"`
		Tunnel     struct {
			State string `json:"state"`
			Note  string `json:"note"`
		} `json:"tunnel"`
	}
	_ = json.Unmarshal(raw, &in)
	out := published{ResourceID: truncate(strings.TrimSpace(in.ResourceID), 120), Detail: truncate(strings.TrimSpace(in.Detail), 500), Tunnel: in.Tunnel.State, TunnelNote: truncate(strings.TrimSpace(in.Tunnel.Note), 500)}
	out.Exists = in.Exists || out.ResourceID != ""
	if !slices.Contains(tunnelStates, out.Tunnel) {
		out.Tunnel = "unknown"
	}
	return out
}

// removeResource asks the plugin to remove what it made for an exposure.
func (m *Module) removeResource(ctx context.Context, cluster string, e Exposure) error {
	if m.PublishCall == nil {
		return errors.New("no proxy plugin is connected")
	}
	pctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	_, err := m.PublishCall(pctx, e.Plugin, e.Connection, "remove", map[string]any{"resourceId": e.ResourceID, "hostname": e.Hostname,
		"guest": map[string]any{"cluster": cluster, "vmid": e.VMID, "name": e.Guest}})
	return err
}

// exposeAlert raises or resolves the alert of a proxy resource WeManageIt
// could not remove.
func (m *Module) exposeAlert(ctx context.Context, cluster string, e Exposure, message string, raise bool) {
	m.alert(ctx, "proxmox-expose:"+e.ID, cluster, e.Hostname, "warning", "Proxy resource for "+e.Hostname+" was not removed", message, raise)
}

// exposureFor loads the exposure a request names, of the guest it names.
func (m *Module) exposureFor(w http.ResponseWriter, r *http.Request) (Guest, exposureRow, bool) {
	g, ok := m.guestFor(w, r)
	if !ok {
		return g, exposureRow{}, false
	}
	x, err := m.loadExposure(r.Context(), r.PathValue("exposure"))
	if err != nil || x.cluster != r.PathValue("id") || x.VMID != g.VMID {
		platform.Error(w, 404, "Exposure not found")
		return g, x, false
	}
	return g, x, true
}

// removeExposure takes a published app down: the plugin removes its
// resource. It needs the same rights as publishing, a recent sign-in and
// the Change Calendar. A request not applied yet is simply withdrawn.
func (m *Module) removeExposure(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	g, x, ok := m.exposureFor(w, r)
	if !ok {
		return
	}
	ctx, u, e := r.Context(), platform.CurrentUser(r), x.Exposure
	if e.State == "removed" {
		platform.Error(w, 409, "Already removed")
		return
	}
	env := m.servers(ctx, x.cluster)[strconv.Itoa(g.VMID)].ID
	in := e.input()
	if !m.exposeGate(w, r, in) {
		return
	}
	if status, msg := m.mayExpose(ctx, u, in, env); status != 0 {
		platform.Error(w, status, msg)
		return
	}
	if e.live() && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.expose.remove", "Take "+e.Hostname+" down"); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	op, err := m.lockGuest(ctx, x.cluster, g, firstNonEmpty(e.Hostname, "internal"), u.Username)
	if errors.Is(err, errGuestBusy) {
		platform.Error(w, 409, "Another operation on "+guestName(g)+" is waiting or running")
		return
	} else if err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	before := e.summary()
	if e.live() {
		if err := m.removeResource(ctx, x.cluster, e); err != nil {
			m.unlockGuest(ctx, op, false)
			msg := truncate("Removing "+e.Hostname+" failed: "+err.Error(), 500)
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET detail=$2,updated_at=$3 WHERE id::text=$1`, e.ID, msg, m.now())
			m.exposeAlert(ctx, x.cluster, e, msg+". Remove it in the proxy, or try again.", true)
			_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.remove", fmt.Sprintf("%s/%d %s", x.cluster, g.VMID, e.Hostname), "failed", before, nil)
			platform.Error(w, 502, msg)
			return
		}
	}
	// The lock is held until the exposure is marked removed and its intent
	// withdrawn, so Core's loop never records that intent in between.
	defer m.unlockGuest(ctx, op, true)
	e.State, e.Detail = "removed", "Removed by "+u.Username
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='removed',detail=$2,updated_at=$3 WHERE id::text=$1`, e.ID, e.Detail, m.now())
	m.exposeAlert(ctx, x.cluster, e, "Removed", false)
	// The intent the exposure declared goes with it, unless someone changed
	// it since.
	if m.withdrawIntent(ctx, x, env, u.Username, u.ID) {
		e.Intent = "withdrawn"
	}
	_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.remove", fmt.Sprintf("%s/%d %s", x.cluster, g.VMID, firstNonEmpty(e.Hostname, "internal")), "success", before, e.summary())
	platform.JSON(w, 200, e)
}

// changeExposure changes how an app is published: its mode, its
// authentication or groups, or its target. The old resource is updated in
// place through the same plugin and connection, or removed when the app
// becomes internal or moves to another proxy: it is never left behind.
func (m *Module) changeExposure(w http.ResponseWriter, r *http.Request) {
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
	g, x, ok := m.exposureFor(w, r)
	if !ok {
		return
	}
	ctx, u, old := r.Context(), platform.CurrentUser(r), x.Exposure
	if old.State != "done" && old.State != "unknown" {
		platform.Error(w, 409, "Only a published or unknown exposure can be changed; remove this one and expose again")
		return
	}
	env := m.servers(ctx, x.cluster)[strconv.Itoa(g.VMID)].ID
	// Leaving private or public needs the same as entering it.
	gate := in
	if in.Mode == "internal" {
		gate = old.input()
	}
	if !m.exposeGate(w, r, gate) {
		return
	}
	if status, msg := m.mayExpose(ctx, u, old.input(), env); status != 0 {
		platform.Error(w, status, msg)
		return
	}
	if status, msg := m.checkRequest(ctx, u, in, env, old.ID); status != 0 {
		platform.Error(w, status, msg)
		return
	}
	_, c, cfg, err := m.guestNow(ctx, x.cluster, g.VMID)
	if err != nil {
		platform.Error(w, 502, truncate(err.Error(), 300))
		return
	}
	if err := sameExposedGuest(x.identity, cfg); err != nil {
		platform.Error(w, 409, "Not changed: "+err.Error())
		return
	}
	addresses := []string{}
	if in.Mode != "internal" {
		if addresses = m.exposeAddresses(ctx, x.cluster, g, c, cfg); len(addresses) == 0 {
			platform.Error(w, 409, "No address is known for "+guestName(g)+": neither its guest agent, its cards' configuration nor the address registry gives one")
			return
		}
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.expose.change", "Change "+firstNonEmpty(old.Hostname, in.Hostname)+" on "+guestName(g)+" to "+in.Mode); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	op, err := m.lockGuest(ctx, x.cluster, g, firstNonEmpty(in.Hostname, old.Hostname, "internal"), u.Username)
	if errors.Is(err, errGuestBusy) {
		platform.Error(w, 409, "Another operation on "+guestName(g)+" is waiting or running")
		return
	} else if err != nil {
		platform.Error(w, 500, "Could not record the operation")
		return
	}
	resource := fmt.Sprintf("%s/%d %s", x.cluster, g.VMID, firstNonEmpty(old.Hostname, in.Hostname, "internal"))
	fail := func(status int, msg string) {
		m.unlockGuest(ctx, op, false)
		_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.change", resource, "failed", old.summary(), map[string]any{"mode": in.Mode, "hostname": in.Hostname, "error": msg})
		platform.Error(w, status, msg)
	}
	e := old
	e.Mode, e.Plugin, e.Connection, e.Hostname, e.Proto, e.Port, e.TargetMode, e.AuthProvider, e.Groups, e.Note =
		in.Mode, in.Plugin, in.Connection, in.Hostname, in.Proto, in.Port, in.TargetMode, in.AuthProvider, in.Groups, in.Note
	samePlace := old.Mode != "internal" && in.Mode != "internal" && old.Plugin == in.Plugin && old.Connection == in.Connection
	switch {
	case in.Mode == "internal" || old.Mode != "internal" && !samePlace:
		// The old resource goes first, so nothing old is left reachable.
		if old.Mode != "internal" {
			if err := m.removeResource(ctx, x.cluster, old); err != nil {
				msg := truncate("Removing the old resource for "+old.Hostname+" failed: "+err.Error(), 500)
				m.exposeAlert(ctx, x.cluster, old, msg+". Nothing was changed.", true)
				fail(502, msg)
				return
			}
		}
		e.ResourceID, e.Tunnel, e.TunnelNote = "", "unknown", ""
		if in.Mode == "internal" {
			e.State, e.Detail, e.Addresses = "done", "Internal only: the published resource was removed", []string{}
		} else {
			e.Addresses = addresses
			e = m.publishApp(ctx, x.cluster, e, env)
		}
	default:
		if old.Mode == "internal" {
			e.ResourceID = ""
		}
		e.Addresses = addresses
		e = m.publishApp(ctx, x.cluster, e, env)
	}
	if e.State != "done" {
		// The old resource is gone or was being updated: the row keeps
		// what is known now.
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET mode=$2,plugin=$3,connection=$4,hostname=$5,proto=$6,port=$7,target_mode=$8,auth_provider=$9,groups=$10,note=$11,
 state=$12,detail=$13,resource_id=$14,addresses=$15,updated_at=$16 WHERE id::text=$1`, e.ID, e.Mode, e.Plugin, e.Connection, e.Hostname, e.Proto, e.Port, e.TargetMode,
			e.AuthProvider, e.Groups, e.Note, e.State, e.Detail, e.ResourceID, e.Addresses, m.now())
		if e.State == "unknown" || old.Mode != "internal" && !samePlace {
			m.exposeAlert(ctx, x.cluster, e, e.Detail, true)
		}
		fail(502, e.Detail)
		return
	}
	// The old intent goes when the new one names another service (or the
	// whole Server): it would otherwise outlive what it described.
	oldPort, newPort := old.Port, e.Port
	if old.Mode == "internal" {
		oldPort = 0
	}
	if e.Mode == "internal" {
		newPort = 0
	}
	if oldPort != newPort || old.Proto != e.Proto {
		m.withdrawIntent(ctx, x, env, u.Username, u.ID)
	}
	e.Intent = "waiting"
	if env != "" && m.DeclareIntent != nil {
		port := e.Port
		if e.Mode == "internal" {
			port = 0
		}
		// As when exposing, an internal default never replaces a choice.
		if _, err := m.DeclareIntent(ctx, u.Username, u.ID, env, e.Proto, port, e.Mode, firstNonEmpty(e.Note, "Expose step"), e.Mode == "internal"); err == nil {
			e.Intent = "recorded"
		}
	}
	_, err = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET mode=$2,plugin=$3,connection=$4,hostname=$5,proto=$6,port=$7,target_mode=$8,auth_provider=$9,groups=$10,note=$11,
 state=$12,detail=$13,resource_id=$14,tunnel=$15,tunnel_note=$16,intent=$17,addresses=$18,created_by=$19,created_by_id=$20,updated_at=$21 WHERE id::text=$1`,
		e.ID, e.Mode, e.Plugin, e.Connection, e.Hostname, e.Proto, e.Port, e.TargetMode, e.AuthProvider, e.Groups, e.Note, e.State, e.Detail, e.ResourceID, e.Tunnel, e.TunnelNote,
		e.Intent, e.Addresses, u.Username, u.ID, m.now())
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		fail(409, in.Hostname+" is already exposed")
		return
	}
	m.unlockGuest(ctx, op, true)
	m.exposeAlert(ctx, x.cluster, e, "Changed", false)
	_ = platform.AuditTx(ctx, m.DB, r, "proxmox.expose.change", resource, "success", old.summary(), e.summary())
	platform.JSON(w, 200, e)
}

// checkExposure asks the plugin again whether its tunnel agent picked the
// change up.
func (m *Module) checkExposure(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_, x, ok := m.exposureFor(w, r)
	if !ok {
		return
	}
	ctx, e := r.Context(), x.Exposure
	if !e.live() || e.State == "applying" || m.PublishCall == nil {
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
// guest exists, and records intents whose guest became a Server. Each
// publish takes the guest's operation lock; a guest busy with another
// operation is tried next round. Requests past their expiry are expired;
// one left applying without an answer becomes unknown.
func (m *Module) ExposeDue(ctx context.Context) {
	now := m.now()
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures e SET vmid=p.vmid,updated_at=$1 FROM proxmox_provisions p
 WHERE e.provision_id=p.id AND e.vmid=0 AND p.vmid>0 AND p.status='succeeded'`, now)
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures e SET state='failed',detail='The guest was not created',updated_at=$1 FROM proxmox_provisions p
 WHERE e.provision_id=p.id AND e.state='waiting' AND p.status='failed'`, now)
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='expired',detail='The request expired before it could be applied',updated_at=$1
 WHERE state='waiting' AND (expires_at<$1 OR expires_at IS NULL AND created_at<$2)`, now, now.Add(-7*24*time.Hour))
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='unknown',detail='Publishing stopped without an answer from the proxy plugin: check whether '||hostname||' exists in the proxy',updated_at=$1
 WHERE state='applying' AND claimed_at<$2`, now, now.Add(-exposeApplyStale))
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET intent='not-a-server',updated_at=$1 WHERE intent='waiting' AND state IN ('done','failed','expired') AND created_at<$2`, now, now.Add(-7*24*time.Hour))
	type due struct {
		id, cluster, hostname, state string
		vmid                         int
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,integration_id::text,hostname,state,vmid FROM proxmox_exposures WHERE vmid>0 AND (state='waiting' OR intent='waiting' AND state='done') ORDER BY created_at LIMIT 50`)
	if err != nil {
		return
	}
	list := []due{}
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.cluster, &d.hostname, &d.state, &d.vmid) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		// Recording an intent that waited, as publishing, holds the
		// guest's operation lock, so a removal or change in progress
		// finishes first; applyExposure reads the exposure again under it.
		// Until the guest is a Server there is nothing to record, and no
		// operation is shown for it.
		if d.state != "waiting" && m.servers(ctx, d.cluster)[strconv.Itoa(d.vmid)].ID == "" {
			continue
		}
		g, err := m.guestOf(ctx, d.cluster, d.vmid)
		if err != nil {
			continue
		}
		op, err := m.lockGuest(ctx, d.cluster, g, firstNonEmpty(d.hostname, "internal"), "WeManageIt")
		if err != nil {
			continue
		}
		e := m.applyExposure(ctx, d.id, false)
		m.unlockGuest(ctx, op, e.State == "done")
	}
	if last := m.exposeScan.Load(); now.Unix()-last >= int64(exposeOrphanEvery/time.Second) {
		m.exposeScan.Store(now.Unix())
		m.ExposeOrphans(ctx)
	}
}

// ExposeOrphans checks published exposures against their guests. One
// whose guest is gone, or whose number now belongs to another guest, is
// orphaned and its plugin asked to remove the resource; a removal that
// fails raises an alert and is tried again next time.
func (m *Module) ExposeOrphans(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM proxmox_exposures WHERE vmid>0 AND mode<>'internal' AND state IN ('done','unknown','orphaned') ORDER BY updated_at LIMIT 50`)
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
		x, err := m.loadExposure(ctx, id)
		if err != nil {
			continue
		}
		e := x.Exposure
		if e.State != "orphaned" {
			inv, err := m.Inventory(ctx, x.cluster)
			if err != nil {
				continue
			}
			reason := ""
			if !slices.ContainsFunc(inv.Guests, func(g Guest) bool { return g.VMID == e.VMID }) {
				reason = "The guest was deleted"
			} else if _, _, cfg, err := m.guestNow(ctx, x.cluster, e.VMID); err != nil {
				continue
			} else if x.identity != nil {
				if err := sameExposedGuest(x.identity, cfg); err != nil {
					reason = "A different guest now has this ID (" + err.Error() + ")"
				}
			}
			if reason == "" {
				continue
			}
			x.State, x.Detail = "orphaned", reason
			_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='orphaned',detail=$2,updated_at=$3 WHERE id::text=$1`, id, reason, m.now())
		}
		m.retireOrphan(ctx, x, m.servers(ctx, x.cluster)[strconv.Itoa(e.VMID)].ID)
	}
}

// OrphanGuestExposures marks a guest's exposures at once when WeManageIt
// deletes the guest, instead of waiting for the orphan scan: published ones
// are orphaned and their resources removed, requests not applied yet fail
// and internal ones are closed. env is the guest's Server, read before the
// guest's links are forgotten, whose intents are withdrawn.
func (m *Module) OrphanGuestExposures(ctx context.Context, cluster string, vmid int, env, reason string) {
	now := m.now()
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='failed',detail=$3,updated_at=$4 WHERE integration_id::text=$1 AND vmid=$2 AND state IN ('waiting','applying')`,
		cluster, vmid, reason+": the request was not applied", now)
	rows, err := m.DB.Query(ctx, `UPDATE proxmox_exposures SET state=CASE WHEN mode='internal' THEN 'removed' ELSE 'orphaned' END,detail=$3,updated_at=$4
 WHERE integration_id::text=$1 AND vmid=$2 AND state IN ('done','unknown','orphaned') RETURNING id::text`, cluster, vmid, reason, now)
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
		x, err := m.loadExposure(ctx, id)
		if err != nil {
			continue
		}
		if x.Mode == "internal" {
			m.withdrawIntent(ctx, x, env, "WeManageIt", "")
			continue
		}
		m.retireOrphan(ctx, x, env)
	}
}

// retireOrphan removes an orphaned exposure's proxy resource and withdraws
// the intent it declared; a removal that fails raises an alert and is tried
// again by the next scan.
func (m *Module) retireOrphan(ctx context.Context, x exposureRow, env string) {
	e := x.Exposure
	before := e.summary()
	if err := m.removeResource(ctx, x.cluster, e); err != nil {
		msg := truncate(firstNonEmpty(strings.SplitN(e.Detail, ";", 2)[0], "The guest is gone")+"; removing "+e.Hostname+" from the proxy failed: "+err.Error(), 500)
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET detail=$2,updated_at=$3 WHERE id::text=$1`, e.ID, msg, m.now())
		m.exposeAlert(ctx, x.cluster, e, msg+". Remove it in the proxy.", true)
		return
	}
	e.State, e.Detail = "removed", truncate(strings.SplitN(e.Detail, ";", 2)[0]+": its proxy resource was removed", 500)
	_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET state='removed',detail=$2,updated_at=$3 WHERE id::text=$1`, e.ID, e.Detail, m.now())
	m.exposeAlert(ctx, x.cluster, e, "Removed", false)
	m.withdrawIntent(ctx, x, env, "WeManageIt", "")
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "proxmox.expose.orphan",
		Resource: fmt.Sprintf("%s/%d %s", x.cluster, e.VMID, e.Hostname), Outcome: "success", Details: map[string]any{"before": before, "after": e.summary()}})
}

// withdrawIntent withdraws the Network Paths intent an exposure recorded,
// in the name of by, when it still says exactly what the exposure
// declared and no other live exposure of the guest declares the same.
func (m *Module) withdrawIntent(ctx context.Context, x exposureRow, env, by, byID string) bool {
	if x.Intent != "recorded" || env == "" || m.WithdrawIntent == nil {
		return false
	}
	port := x.Port
	if x.Mode == "internal" {
		port = 0
	}
	if m.intentShared(ctx, x) {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET intent='withdrawn' WHERE id::text=$1`, x.ID)
		return false
	}
	done, err := m.WithdrawIntent(ctx, by, byID, env, x.Proto, port, x.Mode, firstNonEmpty(x.Note, "Expose step"), x.CreatedBy)
	if err == nil {
		_, _ = m.DB.Exec(ctx, `UPDATE proxmox_exposures SET intent='withdrawn' WHERE id::text=$1`, x.ID)
	}
	return done
}

// intentShared reports whether another live exposure of the same guest
// (waiting, applying, done or unknown) declares the same intent: the same
// mode for the whole Server when internal, else the same protocol and
// port. Its intent stays while that one does.
func (m *Module) intentShared(ctx context.Context, x exposureRow) bool {
	var shared bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_exposures WHERE integration_id::text=$1 AND vmid=$2 AND id::text<>$3
 AND state IN ('waiting','applying','done','unknown') AND mode=$4 AND (mode='internal' OR (proto=$5 AND port=$6)))`,
		x.cluster, x.VMID, x.ID, x.Mode, x.Proto, x.Port).Scan(&shared)
	return shared
}

// exposureMode sums up a guest's exposures for its onboarding: public if
// any app is public, else private, else internal. One whose resource may
// be live counts: only failed, expired and removed ones do not.
func (m *Module) exposureMode(ctx context.Context, cluster string, vmid int) string {
	var mode int
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(max(CASE mode WHEN 'public' THEN 3 WHEN 'private' THEN 2 ELSE 1 END),1) FROM proxmox_exposures
 WHERE integration_id::text=$1 AND vmid=$2 AND state NOT IN ('failed','expired','removed')`, cluster, vmid).Scan(&mode)
	return map[int]string{3: "public", 2: "private", 1: "internal"}[mode]
}
