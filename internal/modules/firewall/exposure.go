package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Exposure (FW4): what each Server exposes, declared against observed.
//
// Observed: the listening sockets and interface addresses each agent
// reports (exposure-listen, every ExposureSeconds), the ports Docker
// publishes (FW1's firewall read), routers in containers' Traefik labels,
// and what the external scan found open from outside (scan.go).
// Declared: the ports people expect a Server to expose (Expected Ports),
// the proxies' front doors (80 and 443 where Traefik or Pangolin runs),
// Pangolin routes (from plugins' exposure evidence) and Cloudflare DNS
// records pointing at a Server's addresses. Findings come from the
// difference; each has an owner, a status and an expiry for acknowledging
// or suppressing it. Nothing here changes a Server.

// schemaExposure is FW4's tables.
const schemaExposure = `
CREATE TABLE fw_exposure_hosts(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 state text NOT NULL, message text NOT NULL DEFAULT '', sockets jsonb NOT NULL DEFAULT '[]', addresses jsonb NOT NULL DEFAULT '[]',
 routers jsonb NOT NULL DEFAULT '[]', truncated boolean NOT NULL DEFAULT false, took_ms integer NOT NULL DEFAULT 0,
 checked_at timestamptz NOT NULL, ok_at timestamptz);
CREATE TABLE fw_exposure_expected(
 environment_id uuid PRIMARY KEY REFERENCES environments(id) ON DELETE CASCADE,
 ports jsonb NOT NULL DEFAULT '[]', version integer NOT NULL DEFAULT 1, updated_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '');
CREATE TABLE fw_cloudflare_dns(
 connection_id uuid NOT NULL REFERENCES fw_cloudflare(id) ON DELETE CASCADE, zone_id text NOT NULL, record_id text NOT NULL,
 name text NOT NULL, type text NOT NULL, content text NOT NULL, proxied boolean NOT NULL DEFAULT false, checked_at timestamptz NOT NULL,
 PRIMARY KEY(connection_id, record_id));
ALTER TABLE fw_cloudflare_zones ADD COLUMN dns_message text NOT NULL DEFAULT '';
CREATE TABLE fw_scans(
 id uuid PRIMARY KEY, state text NOT NULL CHECK(state IN ('approval','queued','running','done','failed','stopped','rejected')),
 vantage_id uuid REFERENCES environments(id) ON DELETE SET NULL, vantage_name text NOT NULL DEFAULT '',
 targets jsonb NOT NULL DEFAULT '[]', profile text NOT NULL DEFAULT '', port_count integer NOT NULL DEFAULT 0, digest text NOT NULL DEFAULT '',
 approval_id text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', options jsonb NOT NULL DEFAULT '{}', source text NOT NULL DEFAULT '', notes jsonb NOT NULL DEFAULT '[]',
 attempted integer NOT NULL DEFAULT 0, open integer NOT NULL DEFAULT 0, skipped integer NOT NULL DEFAULT 0,
 requested_by text NOT NULL DEFAULT '', requested_by_name text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, started_at timestamptz, beat_at timestamptz, finished_at timestamptz);
CREATE INDEX fw_scans_created ON fw_scans(created_at DESC);
CREATE TABLE fw_scan_results(
 scan_id uuid NOT NULL REFERENCES fw_scans(id) ON DELETE CASCADE, environment_id uuid REFERENCES environments(id) ON DELETE CASCADE,
 address inet NOT NULL, port integer NOT NULL, state text NOT NULL, banner text NOT NULL DEFAULT '', tls jsonb, checked_at timestamptz NOT NULL,
 PRIMARY KEY(scan_id, address, port));
CREATE INDEX fw_scan_results_env ON fw_scan_results(environment_id, checked_at DESC);
CREATE TABLE sec_exposure_findings(
 id uuid PRIMARY KEY, environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('unexpected_port','outside_proxy','cert_expiring','dns_origin')), key text NOT NULL,
 severity text NOT NULL CHECK(severity IN ('low','medium','high')), title text NOT NULL, detail text NOT NULL DEFAULT '', evidence jsonb NOT NULL DEFAULT '{}',
 status text NOT NULL DEFAULT 'open' CHECK(status IN ('open','acknowledged','suppressed','resolved')),
 owner_id text NOT NULL DEFAULT '', owner_name text NOT NULL DEFAULT '', until timestamptz, note text NOT NULL DEFAULT '',
 first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, resolved_at timestamptz,
 updated_by text NOT NULL DEFAULT '', updated_at timestamptz, version integer NOT NULL DEFAULT 1,
 UNIQUE(environment_id, kind, key));
CREATE INDEX sec_exposure_findings_status ON sec_exposure_findings(status);
INSERT INTO module_migrations VALUES('firewall',4);`

// ExposureRight lets its holder declare a Server's expected ports and
// acknowledge, suppress, assign and reopen its exposure findings, on
// Servers they may change (the right's Applies To).
const ExposureRight = "firewall.exposure"

// Finding kinds.
const (
	FindingUnexpectedPort = "unexpected_port"
	FindingOutsideProxy   = "outside_proxy"
	FindingCertExpiring   = "cert_expiring"
	FindingDNSOrigin      = "dns_origin"
)

// Finding statuses.
const (
	StatusOpen         = "open"
	StatusAcknowledged = "acknowledged"
	StatusSuppressed   = "suppressed"
	StatusResolved     = "resolved"
)

// maxHold is the longest a finding may be acknowledged or suppressed.
const maxHold = 365 * 24 * time.Hour

// PeerAddress is where a Server's agent last connected to Core from,
// directly, and when.
type PeerAddress struct {
	Address string
	Seen    time.Time
}

// IngressRoute is a workload a plugin (Pangolin) routes to: its level
// (unauthenticated, authenticated or private) and description.
type IngressRoute struct {
	Level, Detail, Source string
	// Target is the address the proxy sends to, and Tunnel says whether
	// the proxy reaches the Server through a tunnel agent; both are
	// optional in a plugin's evidence (Network Paths).
	Target string
	Tunnel bool
}

// ExpectedPort is a port people expect a Server to expose.
type ExpectedPort struct {
	Proto string `json:"proto"`
	Port  int    `json:"port"`
	Note  string `json:"note"`
}

// Expected is a Server's expected ports.
type Expected struct {
	EnvironmentID string         `json:"environmentId"`
	Ports         []ExpectedPort `json:"ports"`
	Version       int            `json:"version"`
	UpdatedAt     *time.Time     `json:"updatedAt,omitempty"`
	UpdatedBy     string         `json:"updatedBy,omitempty"`
}

// Router is a Traefik router declared in a container's labels.
type Router struct {
	Name      string   `json:"name"`
	Container string   `json:"container"`
	Hosts     []string `json:"hosts"`
	TLS       bool     `json:"tls"`
}

// OwnedAddress is a public address Core holds as one of a Server's own,
// and how that was proven: "connection" (the agent connected to Core from
// it, directly), "interface" (the agent reports it on a network
// interface), or both.
type OwnedAddress struct {
	Address   string    `json:"address"`
	Proofs    []string  `json:"proofs"`
	Interface string    `json:"interface,omitempty"`
	Seen      time.Time `json:"seen"`
	// Conflict names another Server claiming the same address; such an
	// address is never scanned.
	Conflict string `json:"conflict,omitempty"`
	// conflictEnv is that Server's ID, to name it only to who may read it.
	conflictEnv string
}

// hideConflicts names a Server claiming the same address only to someone
// who may read it.
func hideConflicts(list []OwnedAddress, visible func(string) bool) {
	for i := range list {
		if list[i].Conflict != "" && !visible(list[i].conflictEnv) {
			list[i].Conflict = "another Server"
		}
	}
}

// readExposureDue reads the listening sockets of Servers not read for
// ExposureSeconds (a Server that cannot be read, every 10 minutes).
func (m *Module) readExposureDue(ctx context.Context) {
	if m.Listen == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+eligible+`) t(id,name,agent)
 LEFT JOIN fw_exposure_hosts x ON x.environment_id::text=t.id
 WHERE x.checked_at IS NULL OR (x.state='ok' AND x.checked_at < $1) OR x.checked_at < $2 ORDER BY x.checked_at NULLS FIRST LIMIT 100`,
		m.now().Add(-time.Duration(s.ExposureSeconds)*time.Second), m.now().Add(-10*time.Minute))
	if err != nil {
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	for _, t := range due {
		if err := m.readExposure(ctx, t); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: reading exposure failed", "server_id", t.ID, "server", t.Name, "error", err)
		}
	}
	if len(due) > 0 {
		m.evaluateAll(ctx)
	}
}

// readExposure reads one Server's listening sockets, interface addresses
// and Traefik routers, and keeps them.
func (m *Module) readExposure(ctx context.Context, t target) error {
	if _, busy := m.reading.LoadOrStore("exposure:"+t.ID, true); busy {
		return nil
	}
	defer m.reading.Delete("exposure:" + t.ID)
	rctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	res, err := m.Listen(rctx, t.Agent, agentprotocol.ExposureListenRequest{})
	if err != nil {
		res = agentprotocol.ExposureListen{State: agentprotocol.ExposureError, Message: err.Error()}
		if strings.Contains(err.Error(), "predates") || strings.Contains(err.Error(), "Unknown agent operation") {
			res.State, res.Message = agentprotocol.ExposureUnavailable, "This Server's agent predates exposure reads; upgrade it"
		}
	}
	now := m.now().UTC()
	if res.State != agentprotocol.ExposureOK {
		_, err = m.DB.Exec(ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,message,checked_at) VALUES($1::uuid,$2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET state=EXCLUDED.state,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`, t.ID, res.State, clip(res.Message, 500), now)
		return err
	}
	sockets := cleanSockets(res.Sockets)
	addrs := []agentprotocol.InterfaceAddress{}
	for _, a := range res.Addresses {
		if p, err := netip.ParseAddr(a.Address); err == nil && len(addrs) < agentprotocol.MaxInterfaceAddresses {
			addrs = append(addrs, agentprotocol.InterfaceAddress{Interface: printable(a.Interface, 40), Address: p.Unmap().WithZone("").String()})
		}
	}
	routers := []Router{}
	if m.Containers != nil {
		if list, err := m.Containers(rctx, t.ID); err == nil {
			routers = routersOf(list)
		}
	}
	rawS, _ := json.Marshal(sockets)
	rawA, _ := json.Marshal(addrs)
	rawR, _ := json.Marshal(routers)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO fw_exposure_hosts(environment_id,state,message,sockets,addresses,routers,truncated,took_ms,checked_at,ok_at)
 VALUES($1::uuid,'ok','',$2,$3,$4,$5,$6,$7,$7)
 ON CONFLICT(environment_id) DO UPDATE SET state='ok',message='',sockets=EXCLUDED.sockets,addresses=EXCLUDED.addresses,routers=EXCLUDED.routers,
 truncated=EXCLUDED.truncated,took_ms=EXCLUDED.took_ms,checked_at=EXCLUDED.checked_at,ok_at=EXCLUDED.ok_at`,
		t.ID, rawS, rawA, rawR, res.Truncated, res.TookMillis, now); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// cleanSockets keeps well-formed sockets.
func cleanSockets(in []agentprotocol.ListeningSocket) []agentprotocol.ListeningSocket {
	out := []agentprotocol.ListeningSocket{}
	for _, s := range in {
		a, err := netip.ParseAddr(s.Address)
		if err != nil || (s.Proto != "tcp" && s.Proto != "udp") || s.Port < 1 || s.Port > 65535 || len(out) >= agentprotocol.MaxListenSockets {
			continue
		}
		out = append(out, agentprotocol.ListeningSocket{Proto: s.Proto, Address: a.Unmap().String(), Port: s.Port, Process: printable(s.Process, 100), Container: printable(s.Container, 200)})
	}
	return out
}

var (
	routerRule = regexp.MustCompile(`^traefik\.http\.routers\.([A-Za-z0-9_.@-]{1,100})\.rule$`)
	hostCall   = regexp.MustCompile("Host\\(([^)]*)\\)")
	quotedHost = regexp.MustCompile("[`\"']([^`\"']+)[`\"']")
)

// routersOf reads Traefik routers from containers' labels (as the Docker
// API lists them): each router's Host rules and whether it serves TLS.
func routersOf(rows []map[string]any) []Router {
	out := []Router{}
	for _, row := range rows {
		labels := map[string]string{}
		if l, ok := row["Labels"].(map[string]any); ok {
			for k, v := range l {
				if s, ok := v.(string); ok {
					labels[k] = s
				}
			}
		}
		if labels["traefik.enable"] == "false" {
			continue
		}
		name := ""
		if names, ok := row["Names"].([]any); ok && len(names) > 0 {
			if s, ok := names[0].(string); ok {
				name = strings.TrimPrefix(s, "/")
			}
		}
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			m := routerRule.FindStringSubmatch(k)
			if m == nil || len(out) >= 500 {
				continue
			}
			r := Router{Name: m[1], Container: clip(name, 200), Hosts: hostsOfRule(labels[k])}
			p := "traefik.http.routers." + m[1] + "."
			r.TLS = labels[p+"tls"] == "true" || labels[p+"tls.certresolver"] != ""
			out = append(out, r)
		}
	}
	return out
}

// hostsOfRule reads the names of a Traefik rule's Host(...) matchers.
func hostsOfRule(rule string) []string {
	out := []string{}
	if len(rule) > 2000 {
		rule = rule[:2000]
	}
	for _, call := range hostCall.FindAllStringSubmatch(rule, 20) {
		for _, q := range quotedHost.FindAllStringSubmatch(call[1], 20) {
			if n := cleanName(q[1]); n != "" && len(out) < 20 {
				out = append(out, n)
			}
		}
	}
	return out
}

// ownership is every Server's owned addresses, from the agents'
// connections (Peers) and interface addresses (fw_exposure_hosts),
// public addresses only; an address two Servers claim is marked.
type ownership struct {
	byEnv  map[string][]OwnedAddress
	owners map[string][]string // address to environment IDs
	names  map[string]string   // environment ID to name
}

// peerWindow is how recently an agent must have connected from an address
// for it to count.
const peerWindow = 10 * time.Minute

// owned works out which public addresses belong to which Server. A typed
// address or a name never counts: only what an agent reported or how it
// connected.
func (m *Module) owned(ctx context.Context, peerAge time.Duration) (ownership, error) {
	o := ownership{byEnv: map[string][]OwnedAddress{}, owners: map[string][]string{}, names: map[string]string{}}
	type claim struct {
		proof, iface string
		seen         time.Time
	}
	claims := map[string]map[string]*claim{} // env -> address -> claim
	agents := map[string]string{}            // agent ID -> env
	add := func(env, addr, proof, iface string, seen time.Time) {
		a, err := netip.ParseAddr(addr)
		if err != nil || agentprotocol.ScanRefusal(a) != "" {
			return
		}
		addr = a.Unmap().String()
		if claims[env] == nil {
			claims[env] = map[string]*claim{}
		}
		c := claims[env][addr]
		if c == nil {
			c = &claim{seen: seen}
			claims[env][addr] = c
		}
		if !strings.Contains(c.proof, proof) {
			c.proof = strings.Trim(c.proof+","+proof, ",")
		}
		if iface != "" {
			c.iface = iface
		}
		if seen.After(c.seen) {
			c.seen = seen
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent,x.addresses,x.ok_at FROM (`+eligible+`) t(id,name,agent) LEFT JOIN fw_exposure_hosts x ON x.environment_id::text=t.id`)
	if err != nil {
		return o, err
	}
	for rows.Next() {
		var env, name, agent string
		var raw []byte
		var at *time.Time
		if rows.Scan(&env, &name, &agent, &raw, &at) != nil {
			continue
		}
		o.names[env] = name
		agents[agent] = env
		var list []agentprotocol.InterfaceAddress
		_ = json.Unmarshal(raw, &list)
		for _, a := range list {
			if at != nil {
				add(env, a.Address, "interface", a.Interface, *at)
			}
		}
	}
	rows.Close()
	if m.Peers != nil {
		peers, err := m.Peers(ctx, peerAge)
		if err == nil {
			for agent, p := range peers {
				if env, ok := agents[agent]; ok {
					add(env, p.Address, "connection", "", p.Seen)
				}
			}
		}
	}
	for env, list := range claims {
		for addr := range list {
			o.owners[addr] = append(o.owners[addr], env)
		}
	}
	for env, list := range claims {
		addrs := make([]string, 0, len(list))
		for a := range list {
			addrs = append(addrs, a)
		}
		sort.Strings(addrs)
		for _, a := range addrs {
			c := list[a]
			oa := OwnedAddress{Address: a, Proofs: strings.Split(c.proof, ","), Interface: c.iface, Seen: c.seen.UTC()}
			sort.Strings(oa.Proofs)
			for _, other := range o.owners[a] {
				if other != env {
					oa.Conflict, oa.conflictEnv = o.names[other], other
				}
			}
			o.byEnv[env] = append(o.byEnv[env], oa)
		}
	}
	return o, nil
}

// Expected reads a Server's expected ports.
func (m *Module) readExpected(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, env string) (Expected, error) {
	e := Expected{EnvironmentID: env, Ports: []ExpectedPort{}}
	var raw []byte
	err := q.QueryRow(ctx, `SELECT ports,version,updated_at,updated_by FROM fw_exposure_expected WHERE environment_id::text=$1`, env).Scan(&raw, &e.Version, &e.UpdatedAt, &e.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	_ = json.Unmarshal(raw, &e.Ports)
	if e.Ports == nil {
		e.Ports = []ExpectedPort{}
	}
	return e, nil
}

func (e *Expected) normalize() error {
	seen := map[string]bool{}
	out := []ExpectedPort{}
	for _, p := range e.Ports {
		p.Proto = strings.ToLower(strings.TrimSpace(p.Proto))
		p.Note = strings.TrimSpace(p.Note)
		if p.Proto == "" {
			p.Proto = "tcp"
		}
		if (p.Proto != "tcp" && p.Proto != "udp") || p.Port < 1 || p.Port > 65535 {
			return errors.New("Each expected port is tcp or udp, 1 to 65535")
		}
		if len(p.Note) > 200 {
			return errors.New("A note is at most 200 characters")
		}
		k := p.Proto + "/" + strconv.Itoa(p.Port)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	if len(out) > 500 {
		return errors.New("At most 500 expected ports a Server")
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Proto < out[j].Proto
	})
	e.Ports = out
	return nil
}

func (m *Module) getExpected(w http.ResponseWriter, r *http.Request) {
	if env := r.PathValue("id"); !uuidLike(env) || !m.visibleTo(r.Context(), platform.CurrentUser(r))(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	e, err := m.readExpected(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not read the expected ports")
		return
	}
	platform.JSON(w, 200, e)
}

// mayReview reports whether a person may declare expected ports and change
// findings: administrators and holders of ExposureRight. The routes also
// need write (expected ports) or execute (findings) on the Server.
func (m *Module) mayReview(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, ExposureRight))
}

func (m *Module) saveExpected(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayReview(ctx, u) {
		platform.Error(w, 403, "Declaring expected ports needs the Exposure Review right")
		return
	}
	var in Expected
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid expected ports")
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !uuidLike(env) || !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	if !m.canWrite(ctx, u, env) {
		platform.Error(w, 403, "Declaring expected ports needs write access to the Server")
		return
	}
	if _, err := m.targetOf(ctx, env); err != nil {
		platform.Error(w, 409, errNoServer.Error())
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.expected:' || $1))`, env); err != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	before, err := m.readExpected(ctx, tx, env)
	if err != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The expected ports changed since you opened them; reload and try again")
		return
	}
	raw, _ := json.Marshal(in.Ports)
	now := m.now().UTC()
	if _, err = tx.Exec(ctx, `INSERT INTO fw_exposure_expected(environment_id,ports,version,updated_at,updated_by) VALUES($1::uuid,$2,2,$3,$4)
 ON CONFLICT(environment_id) DO UPDATE SET ports=EXCLUDED.ports,version=fw_exposure_expected.version+1,updated_at=EXCLUDED.updated_at,updated_by=EXCLUDED.updated_by`,
		env, raw, now, u.Username); err != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.exposure.expected", env, "success", before.Ports, in.Ports); err != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the expected ports")
		return
	}
	m.evaluateAll(context.WithoutCancel(ctx))
	out, _ := m.readExpected(ctx, m.DB, env)
	platform.JSON(w, 200, out)
}

// facts is what findings and the map are built from, for one Server.
type facts struct {
	env, name    string
	listenOK     bool
	sockets      []agentprotocol.ListeningSocket
	routers      []Router
	firewallOK   bool
	published    []agentprotocol.PublishedPort
	engines      []agentprotocol.FirewallEngine
	enginesAt    *time.Time // when the agent last reported its firewall
	proxy        bool       // Traefik or Pangolin runs here
	pangolin     bool
	expected     map[string]ExpectedPort
	ingress      map[string]IngressRoute // container name to route
	owned        []OwnedAddress
	scan         map[string]scanSeen // "address/port" to the latest scan
	scanned      bool
	records      []dnsRecord // Cloudflare records pointing at owned addresses
	proxiedOwned bool        // some proxied record points here
	checkedAt    *time.Time
	state, msg   string
}

type scanSeen struct {
	Address, State, Banner, Vantage string
	Port                            int
	At                              time.Time
	TLS                             *agentprotocol.ScanTLS
}

type dnsRecord struct {
	Name, Type, Content, Zone string
	Proxied                   bool
}

// proxyNames are containers or processes that are the proxy itself.
var proxyNames = regexp.MustCompile(`(?i)traefik|pangolin|gerbil|newt|caddy|nginx-proxy|haproxy|envoy`)

// gather reads every Server's facts the person may see (all for nil).
func (m *Module) gather(ctx context.Context, visible func(string) bool) ([]*facts, error) {
	o, err := m.owned(ctx, peerWindow)
	if err != nil {
		return nil, err
	}
	var ingress map[string]IngressRoute
	if m.Ingress != nil {
		ingress, _ = m.Ingress(ctx)
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,COALESCE(x.state,'unknown'),COALESCE(x.message,''),COALESCE(x.sockets,'[]'),COALESCE(x.routers,'[]'),x.checked_at,
 COALESCE(f.state,''),COALESCE(f.published,'[]'),COALESCE(f.engines,'[]'),COALESCE(p.state,''),COALESCE(p.pangolin,false),COALESCE(e.ports,'[]'),f.checked_at
 FROM (`+eligible+`) t(id,name,agent) LEFT JOIN fw_exposure_hosts x ON x.environment_id::text=t.id LEFT JOIN fw_hosts f ON f.environment_id::text=t.id
 LEFT JOIN fw_proxy_hosts p ON p.environment_id::text=t.id LEFT JOIN fw_exposure_expected e ON e.environment_id::text=t.id ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	var out []*facts
	byEnv := map[string]*facts{}
	for rows.Next() {
		f := &facts{expected: map[string]ExpectedPort{}, ingress: map[string]IngressRoute{}, scan: map[string]scanSeen{}}
		var sockets, routers, published, engines, expected []byte
		var fwState, proxyState string
		if rows.Scan(&f.env, &f.name, &f.state, &f.msg, &sockets, &routers, &f.checkedAt, &fwState, &published, &engines, &proxyState, &f.pangolin, &expected, &f.enginesAt) != nil {
			continue
		}
		if visible != nil && !visible(f.env) {
			continue
		}
		f.listenOK = f.state == agentprotocol.ExposureOK
		_ = json.Unmarshal(sockets, &f.sockets)
		_ = json.Unmarshal(routers, &f.routers)
		f.firewallOK = fwState == agentprotocol.FirewallOK
		_ = json.Unmarshal(published, &f.published)
		_ = json.Unmarshal(engines, &f.engines)
		var exp []ExpectedPort
		_ = json.Unmarshal(expected, &exp)
		for _, p := range exp {
			f.expected[p.Proto+"/"+strconv.Itoa(p.Port)] = p
		}
		f.proxy = proxyState == "ok" || f.pangolin || len(f.routers) > 0
		for _, s := range f.sockets {
			if proxyNames.MatchString(s.Process) || proxyNames.MatchString(s.Container) {
				if s.Port == 80 || s.Port == 443 {
					f.proxy = true
				}
			}
		}
		for k, in := range ingress {
			if env, container, ok := strings.Cut(k, "/"); ok && env == f.env && !strings.HasPrefix(container, "#") {
				f.ingress[container] = in
			}
		}
		f.owned = o.byEnv[f.env]
		out = append(out, f)
		byEnv[f.env] = f
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	// The latest scan result of each address and port in the last 30 days.
	if rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (r.address,r.port) r.environment_id::text,host(r.address),r.port,r.state,r.banner,r.tls,r.checked_at,s.vantage_name
 FROM fw_scan_results r JOIN fw_scans s ON s.id=r.scan_id WHERE r.checked_at > $1 AND r.environment_id IS NOT NULL ORDER BY r.address,r.port,r.checked_at DESC`, m.now().Add(-30*24*time.Hour)); err == nil {
		for rows.Next() {
			var env string
			var s scanSeen
			var raw []byte
			if rows.Scan(&env, &s.Address, &s.Port, &s.State, &s.Banner, &raw, &s.At, &s.Vantage) != nil {
				continue
			}
			if len(raw) > 0 && string(raw) != "null" {
				s.TLS = &agentprotocol.ScanTLS{}
				_ = json.Unmarshal(raw, s.TLS)
			}
			if f := byEnv[env]; f != nil {
				f.scan[s.Address+"/"+strconv.Itoa(s.Port)] = s
				f.scanned = true
			}
		}
		rows.Close()
	}
	// Cloudflare records pointing at owned addresses.
	if rows, err := m.DB.Query(ctx, `SELECT d.name,d.type,d.content,d.proxied,COALESCE(z.name,'') FROM fw_cloudflare_dns d
 LEFT JOIN fw_cloudflare_zones z ON z.connection_id=d.connection_id AND z.zone_id=d.zone_id WHERE d.type IN ('A','AAAA') ORDER BY d.name`); err == nil {
		for rows.Next() {
			var r dnsRecord
			if rows.Scan(&r.Name, &r.Type, &r.Content, &r.Proxied, &r.Zone) != nil {
				continue
			}
			a, err := netip.ParseAddr(r.Content)
			if err != nil {
				continue
			}
			for _, env := range o.owners[a.Unmap().String()] {
				if f := byEnv[env]; f != nil {
					f.records = append(f.records, r)
					f.proxiedOwned = f.proxiedOwned || r.Proxied
				}
			}
		}
		rows.Close()
	}
	return out, nil
}

// declaredPort reports whether a port is declared on a Server, and how:
// an expected port, or a proxy's front door.
func (f *facts) declaredPort(proto string, port int) []string {
	var why []string
	if e, ok := f.expected[proto+"/"+strconv.Itoa(port)]; ok {
		w := "Expected"
		if e.Note != "" {
			w += ": " + e.Note
		}
		why = append(why, w)
	}
	if f.proxy && proto == "tcp" && (port == 80 || port == 443) {
		why = append(why, "Proxy entry")
	}
	return why
}

// exposedBind reports whether a socket is bound where others can reach it:
// every address, or a public address.
func exposedBind(addr string) bool {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return false
	}
	if a.IsUnspecified() {
		return true
	}
	return agentprotocol.ScanRefusal(a) == ""
}

// publicHost reports whether a Server has a public address of its own.
func (f *facts) publicHost() bool { return len(f.owned) > 0 }

// FindingDraft is a finding as evaluation computes it.
type FindingDraft struct {
	Kind, Key, Severity, Title, Detail string
	Evidence                           map[string]any
}

// findings computes a Server's findings and the kinds whose data was
// complete enough to also resolve findings that are gone.
func (f *facts) findings(now time.Time, certDays int) ([]FindingDraft, map[string]bool) {
	var out []FindingDraft
	judged := map[string]bool{}
	bypass := map[string]bool{}
	// Exposed outside the proxy: Docker publishes a container's port on a
	// reachable address on a Server where a proxy fronts services.
	if f.firewallOK {
		judged[FindingOutsideProxy] = true
		if f.proxy || len(f.ingress) > 0 {
			for _, p := range f.published {
				proto := strings.ToLower(p.Proto)
				if proto == "" {
					proto = "tcp"
				}
				host := p.HostIP
				if host == "" {
					host = "0.0.0.0"
				}
				if !exposedBind(host) || proxyNames.MatchString(p.Container) || len(f.declaredPort(proto, p.HostPort)) > 0 {
					continue
				}
				key := proto + "/" + strconv.Itoa(p.HostPort)
				if bypass[key] {
					continue
				}
				bypass[key] = true
				d := FindingDraft{Kind: FindingOutsideProxy, Key: key, Severity: "medium", Title: "Service Exposed Outside the Proxy",
					Detail:   "Docker publishes " + p.Container + " on " + host + " port " + strconv.Itoa(p.HostPort) + ", so it is reachable without passing the proxy.",
					Evidence: map[string]any{"container": p.Container, "hostIp": host, "hostPort": p.HostPort, "port": p.Port, "proto": proto}}
				if in, ok := f.ingress[p.Container]; ok {
					d.Severity = "high"
					d.Detail += " It also has a proxy route (" + in.Detail + "), which this bypasses."
					d.Evidence["route"] = in.Detail
				}
				out = append(out, d)
			}
		}
	}
	// Unexpected ports: open from outside in the latest scan, or listening
	// on every or a public address without having been scanned since.
	if f.listenOK || f.scanned {
		judged[FindingUnexpectedPort] = true
	}
	type portSeen struct {
		open, closed bool
		at           time.Time
		addrs        []string
		vantage      string
	}
	scanned := map[int]*portSeen{}
	for _, s := range f.scan {
		ps := scanned[s.Port]
		if ps == nil {
			ps = &portSeen{}
			scanned[s.Port] = ps
		}
		if s.State == agentprotocol.PortOpen {
			ps.open = true
			ps.addrs = append(ps.addrs, s.Address)
		} else {
			ps.closed = true
		}
		if s.At.After(ps.at) {
			ps.at, ps.vantage = s.At, s.Vantage
		}
	}
	ports := make([]int, 0, len(scanned))
	for p := range scanned {
		ports = append(ports, p)
	}
	sort.Ints(ports)
	for _, port := range ports {
		ps := scanned[port]
		key := "tcp/" + strconv.Itoa(port)
		if !ps.open || bypass[key] || len(f.declaredPort("tcp", port)) > 0 {
			continue
		}
		sort.Strings(ps.addrs)
		out = append(out, FindingDraft{Kind: FindingUnexpectedPort, Key: key, Severity: "high", Title: "Unexpected Open Port",
			Detail:   "Port " + strconv.Itoa(port) + " answered from outside on " + strings.Join(ps.addrs, ", ") + " (scan from " + ps.vantage + "), and it is not expected.",
			Evidence: map[string]any{"port": port, "proto": "tcp", "addresses": ps.addrs, "source": "scan", "at": ps.at}})
		bypass[key] = true
	}
	if f.listenOK && f.publicHost() {
		for _, s := range f.sockets {
			key := s.Proto + "/" + strconv.Itoa(s.Port)
			if bypass[key] || !exposedBind(s.Address) || len(f.declaredPort(s.Proto, s.Port)) > 0 {
				continue
			}
			if ps := scanned[s.Port]; s.Proto == "tcp" && ps != nil && !ps.open {
				// The latest scan found it closed or filtered from outside.
				continue
			}
			bypass[key] = true
			who := s.Process
			if s.Container != "" {
				who = "container " + s.Container
			}
			if who == "" {
				who = "an unknown process"
			}
			out = append(out, FindingDraft{Kind: FindingUnexpectedPort, Key: key, Severity: "medium", Title: "Unexpected Listening Port",
				Detail:   strings.ToUpper(s.Proto) + " port " + strconv.Itoa(s.Port) + " listens on " + s.Address + " (" + who + "), on a Server with a public address, and it is not expected.",
				Evidence: map[string]any{"port": s.Port, "proto": s.Proto, "bind": s.Address, "process": s.Process, "container": s.Container, "source": "listening"}})
		}
	}
	// Certificates the scan read.
	if f.scanned {
		judged[FindingCertExpiring] = true
		keys := make([]string, 0, len(f.scan))
		for k := range f.scan {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			s := f.scan[k]
			if s.State != agentprotocol.PortOpen || s.TLS == nil || s.TLS.NotAfter.IsZero() {
				continue
			}
			left := s.TLS.NotAfter.Sub(now)
			if left > time.Duration(certDays)*24*time.Hour {
				continue
			}
			d := FindingDraft{Kind: FindingCertExpiring, Key: s.Address + ":" + strconv.Itoa(s.Port), Severity: "medium", Title: "Certificate Expiring",
				Detail:   "The certificate on " + s.Address + " port " + strconv.Itoa(s.Port) + " expires " + s.TLS.NotAfter.Format("2006-01-02") + ".",
				Evidence: map[string]any{"address": s.Address, "port": s.Port, "notAfter": s.TLS.NotAfter, "subject": s.TLS.Subject, "name": s.TLS.Name}}
			if left <= 0 {
				d.Severity, d.Title = "high", "Certificate Expired"
				d.Detail = "The certificate on " + s.Address + " port " + strconv.Itoa(s.Port) + " expired " + s.TLS.NotAfter.Format("2006-01-02") + "."
			}
			out = append(out, d)
		}
	}
	// A DNS-only record reveals an origin that proxied records hide.
	judged[FindingDNSOrigin] = true
	if f.proxiedOwned {
		for _, r := range f.records {
			if r.Proxied {
				continue
			}
			out = append(out, FindingDraft{Kind: FindingDNSOrigin, Key: r.Name, Severity: "high", Title: "DNS Reveals the Origin",
				Detail:   r.Name + " points at " + r.Content + " without Cloudflare's proxy, while other names hide this Server behind it. Anyone can reach the origin directly.",
				Evidence: map[string]any{"name": r.Name, "type": r.Type, "content": r.Content, "zone": r.Zone}})
		}
	}
	return out, judged
}

// evaluateAll recomputes every Server's findings.
func (m *Module) evaluateAll(ctx context.Context) {
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	list, err := m.gather(ctx, nil)
	if err != nil {
		if ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: reading exposure facts failed", "error", err)
		}
		return
	}
	for _, f := range list {
		if err := m.evaluate(ctx, f, s); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "Firewall: evaluating exposure failed", "server_id", f.env, "error", err)
		}
	}
	if m.pathsStart() {
		m.pathsLoop(ctx)
	}
}

type findingState struct {
	id, status, severity string
	until                *time.Time
}

// severityRank orders severities, low first.
var severityRank = map[string]int{"low": 0, "medium": 1, "high": 2}

// evaluate keeps one Server's findings: new ones open, ones seen again
// keep their status (a resolved one opens again), ones gone are resolved,
// and holds past their expiry open again. Opening raises an alert;
// leaving open resolves it.
func (m *Module) evaluate(ctx context.Context, f *facts, s Settings) error {
	now := m.now().UTC()
	drafts, judged := f.findings(now, s.CertDays)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.findings:' || $1))`, f.env); err != nil {
		return err
	}
	before := map[string]findingState{}
	rows, err := tx.Query(ctx, `SELECT id::text,kind,key,status,severity,until FROM sec_exposure_findings WHERE environment_id::text=$1`, f.env)
	if err != nil {
		return err
	}
	for rows.Next() {
		var st findingState
		var kind, key string
		if rows.Scan(&st.id, &kind, &key, &st.status, &st.severity, &st.until) == nil {
			before[kind+"|"+key] = st
		}
	}
	rows.Close()
	type change struct {
		id, title, detail, severity string
		open                        bool
	}
	var changes []change
	seen := map[string]bool{}
	for _, d := range drafts {
		k := d.Kind + "|" + d.Key
		if seen[k] {
			continue
		}
		seen[k] = true
		ev, _ := json.Marshal(d.Evidence)
		prev, existed := before[k]
		status := StatusOpen
		var until *time.Time
		if existed && prev.status != StatusResolved {
			status, until = prev.status, prev.until
			if until != nil && !until.After(now) && status != StatusOpen {
				status, until = StatusOpen, nil
			}
			// A hold covers what was judged: a port acknowledged while it
			// only listened does not hide it once it answers from outside.
			if status != StatusOpen && severityRank[d.Severity] > severityRank[prev.severity] {
				status, until = StatusOpen, nil
			}
		}
		id := prev.id
		if !existed {
			id = platform.ID()
		}
		if _, err = tx.Exec(ctx, `INSERT INTO sec_exposure_findings(id,environment_id,kind,key,severity,title,detail,evidence,status,until,first_seen,last_seen)
 VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)
 ON CONFLICT(environment_id,kind,key) DO UPDATE SET severity=EXCLUDED.severity,title=EXCLUDED.title,detail=EXCLUDED.detail,evidence=EXCLUDED.evidence,
 status=EXCLUDED.status,until=EXCLUDED.until,last_seen=EXCLUDED.last_seen,resolved_at=NULL,
 version=sec_exposure_findings.version+CASE WHEN sec_exposure_findings.status<>EXCLUDED.status THEN 1 ELSE 0 END`,
			id, f.env, d.Kind, clip(d.Key, 300), d.Severity, d.Title, clip(d.Detail, 1000), ev, status, until, now); err != nil {
			return err
		}
		wasOpen := existed && prev.status == StatusOpen
		if status == StatusOpen && !wasOpen {
			changes = append(changes, change{id: id, title: d.Title, detail: d.Detail, severity: d.Severity, open: true})
		} else if status != StatusOpen && wasOpen {
			changes = append(changes, change{id: id})
		}
	}
	for k, prev := range before {
		kind, _, _ := strings.Cut(k, "|")
		if seen[k] || prev.status == StatusResolved || !judged[kind] {
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE sec_exposure_findings SET status='resolved',resolved_at=$2,until=NULL,version=version+1 WHERE id::text=$1`, prev.id, now); err != nil {
			return err
		}
		if prev.status == StatusOpen {
			changes = append(changes, change{id: prev.id})
		}
	}
	if len(changes) > 0 {
		if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil {
			return err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	for _, c := range changes {
		m.alertFinding(ctx, f.env, f.name, c.id, c.title, c.detail, c.severity, c.open)
	}
	return nil
}

// alertFinding raises an open finding as a firewall_exposure alert, or
// resolves it.
func (m *Module) alertFinding(ctx context.Context, env, server, id, title, detail, severity string, open bool) {
	key := "firewall-exposure:" + id
	if !open {
		if m.Resolve != nil {
			_ = m.Resolve(ctx, key, "No longer open")
		}
		return
	}
	if m.Raise == nil {
		return
	}
	level := map[string]string{"high": "critical", "medium": "warning", "low": "info"}[severity]
	_ = m.Raise(ctx, alerts.Event{Key: key, Type: alerts.FirewallExposure, Level: level, EnvironmentID: env, ResourceKind: "environment", ResourceID: env, ResourceName: server,
		Title: title + " on " + server, Message: detail, Details: map[string]string{"finding": id, "severity": severity}})
}

// reopenExpired opens findings whose acknowledgement or suppression ran
// out.
func (m *Module) reopenExpired(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `UPDATE sec_exposure_findings f SET status='open',until=NULL,version=version+1,updated_at=$1,updated_by='system'
 FROM environments e WHERE e.id=f.environment_id AND f.status IN ('acknowledged','suppressed') AND f.until IS NOT NULL AND f.until <= $1
 RETURNING f.id::text,f.environment_id::text,e.name,f.title,f.detail,f.severity`, m.now().UTC())
	if err != nil {
		return
	}
	type re struct{ id, env, name, title, detail, severity string }
	var list []re
	for rows.Next() {
		var x re
		if rows.Scan(&x.id, &x.env, &x.name, &x.title, &x.detail, &x.severity) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	for _, x := range list {
		m.alertFinding(ctx, x.env, x.name, x.id, x.title, x.detail, x.severity, true)
	}
}

// Finding is an exposure finding.
type Finding struct {
	ID            string         `json:"id"`
	EnvironmentID string         `json:"environmentId"`
	Server        string         `json:"server"`
	Kind          string         `json:"kind"`
	Key           string         `json:"key"`
	Severity      string         `json:"severity"`
	Title         string         `json:"title"`
	Detail        string         `json:"detail"`
	Evidence      map[string]any `json:"evidence"`
	Status        string         `json:"status"`
	OwnerID       string         `json:"ownerId"`
	OwnerName     string         `json:"ownerName"`
	Until         *time.Time     `json:"until"`
	Note          string         `json:"note"`
	FirstSeen     time.Time      `json:"firstSeen"`
	LastSeen      time.Time      `json:"lastSeen"`
	ResolvedAt    *time.Time     `json:"resolvedAt"`
	UpdatedBy     string         `json:"updatedBy"`
	UpdatedAt     *time.Time     `json:"updatedAt"`
	Version       int            `json:"version"`
	// MayChange says the person may change it.
	MayChange bool `json:"mayChange"`
}

const findingColumns = `f.id::text,f.environment_id::text,e.name,f.kind,f.key,f.severity,f.title,f.detail,f.evidence,f.status,f.owner_id,f.owner_name,f.until,f.note,
 f.first_seen,f.last_seen,f.resolved_at,f.updated_by,f.updated_at,f.version`

func scanFinding(row pgx.Row) (Finding, error) {
	var f Finding
	var ev []byte
	err := row.Scan(&f.ID, &f.EnvironmentID, &f.Server, &f.Kind, &f.Key, &f.Severity, &f.Title, &f.Detail, &ev, &f.Status, &f.OwnerID, &f.OwnerName, &f.Until, &f.Note,
		&f.FirstSeen, &f.LastSeen, &f.ResolvedAt, &f.UpdatedBy, &f.UpdatedAt, &f.Version)
	f.Evidence = map[string]any{}
	_ = json.Unmarshal(ev, &f.Evidence)
	return f, err
}

// queryFindings lists findings of the given Servers (the viewer's, always
// passed in the query), newest and most severe first.
func (m *Module) queryFindings(ctx context.Context, envs []string, status, kind string, limit int) ([]Finding, error) {
	rows, err := m.DB.Query(ctx, `SELECT `+findingColumns+` FROM sec_exposure_findings f JOIN environments e ON e.id=f.environment_id
 WHERE f.environment_id::text=ANY($1) AND ($2='' OR f.status=$2 OR ($2='active' AND f.status<>'resolved')) AND ($3='' OR f.kind=$3)
 ORDER BY f.status='resolved',CASE f.severity WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END,f.last_seen DESC LIMIT $4`, envs, status, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Finding{}
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (m *Module) listFindings(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	q := r.URL.Query()
	status, kind := q.Get("status"), q.Get("kind")
	if status != "" && status != "active" && status != StatusOpen && status != StatusAcknowledged && status != StatusSuppressed && status != StatusResolved {
		platform.Error(w, 400, "status is active, open, acknowledged, suppressed or resolved")
		return
	}
	envs, err := m.visibleEnvs(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the findings")
		return
	}
	if env := q.Get("server"); env != "" {
		if !contains(envs, env) {
			platform.Error(w, 403, "You do not have permission for this operation")
			return
		}
		envs = []string{env}
	}
	out, err := m.queryFindings(ctx, envs, status, kind, 1000)
	if err != nil {
		platform.Error(w, 500, "Could not read the findings")
		return
	}
	may := m.mayReview(ctx, u)
	for i := range out {
		out[i].MayChange = may && (m.CanExecute == nil || m.CanExecute(ctx, u.ID, "server", out[i].EnvironmentID))
	}
	platform.JSON(w, 200, out)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// FindingInput changes a finding: acknowledge (optionally until a time),
// suppress (until a time, at most a year), reopen, assign an owner, note.
type FindingInput struct {
	Status  string     `json:"status"`
	Until   *time.Time `json:"until"`
	OwnerID string     `json:"ownerId"`
	Note    string     `json:"note"`
	Version int        `json:"version"`
}

func (m *Module) saveFinding(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	var in FindingInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid finding change")
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	now := m.now().UTC()
	switch {
	case in.Status != StatusOpen && in.Status != StatusAcknowledged && in.Status != StatusSuppressed:
		platform.Error(w, 400, "status is open, acknowledged or suppressed")
		return
	case in.Status == StatusSuppressed && in.Until == nil:
		platform.Error(w, 400, "Suppressing a finding needs an end date")
		return
	case in.Until != nil && (!in.Until.After(now) || in.Until.Sub(now) > maxHold):
		platform.Error(w, 400, "The end date is in the next 365 days")
		return
	case in.Status == StatusOpen && in.Until != nil:
		platform.Error(w, 400, "An open finding has no end date")
		return
	case len(in.Note) > 1000:
		platform.Error(w, 400, "A note is at most 1,000 characters")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not change the finding")
		return
	}
	defer tx.Rollback(ctx)
	before, err := scanFinding(tx.QueryRow(ctx, `SELECT `+findingColumns+` FROM sec_exposure_findings f JOIN environments e ON e.id=f.environment_id WHERE f.id::text=$1 FOR UPDATE OF f`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !m.visibleTo(ctx, u)(before.EnvironmentID)) {
		platform.Error(w, 404, "Finding not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not change the finding")
		return
	}
	if !m.mayReview(ctx, u) || (m.CanExecute != nil && !m.CanExecute(ctx, u.ID, "server", before.EnvironmentID)) {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.exposure.finding", id, "denied", map[string]any{"server": before.EnvironmentID}))
		platform.Error(w, 403, "Changing findings needs the Exposure Review right and execute access to the Server")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The finding changed since you opened it; reload and try again")
		return
	}
	if before.Status == StatusResolved {
		platform.Error(w, 409, "This finding is resolved; it opens again if it is seen again")
		return
	}
	ownerName := ""
	if in.OwnerID != "" {
		if err := tx.QueryRow(ctx, `SELECT username FROM users WHERE id::text=$1 AND status='active' AND COALESCE(to_jsonb(users)->>'kind','person')='person'`, in.OwnerID).Scan(&ownerName); err != nil {
			platform.Error(w, 400, "The owner is not an active person")
			return
		}
	}
	var after Finding
	after, err = scanFinding(tx.QueryRow(ctx, `WITH u AS (UPDATE sec_exposure_findings SET status=$2,until=$3,owner_id=$4,owner_name=$5,note=$6,updated_by=$7,updated_at=$8,version=version+1
 WHERE id::text=$1 RETURNING *) SELECT `+strings.ReplaceAll(findingColumns, "f.", "u.")+` FROM u JOIN environments e ON e.id=u.environment_id`,
		id, in.Status, in.Until, in.OwnerID, ownerName, in.Note, u.Username, now))
	if err != nil {
		platform.Error(w, 500, "Could not change the finding")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "firewall.exposure.finding", id, "success",
		map[string]any{"status": before.Status, "until": before.Until, "owner": before.OwnerName, "note": before.Note, "title": before.Title, "server": before.Server},
		map[string]any{"status": after.Status, "until": after.Until, "owner": after.OwnerName, "note": after.Note}); err != nil {
		platform.Error(w, 500, "Could not change the finding")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not change the finding")
		return
	}
	if (before.Status == StatusOpen) != (after.Status == StatusOpen) {
		m.alertFinding(context.WithoutCancel(ctx), after.EnvironmentID, after.Server, after.ID, after.Title, after.Detail, after.Severity, after.Status == StatusOpen)
	}
	after.MayChange = true
	platform.JSON(w, 200, after)
}
