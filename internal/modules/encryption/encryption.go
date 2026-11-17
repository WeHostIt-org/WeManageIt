// Package encryption reports how each of WeManageIt's network paths is
// protected on this installation: browsers and clients to Core, agents and
// workers, Core's database and callbacks, and outbound integrations. Every
// path that is not encrypted is named with the change that fixes it, so an
// insecure fallback is never silent. See docs/design/encryption-in-transit.md.
package encryption

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/platform"
)

// States, from best to worst. Local paths (loopback, Unix sockets) never
// touch a network.
const (
	Encrypted = "encrypted"
	Local     = "local"
	Warning   = "warning"
	Plain     = "plain"
)

// Check is one network path.
type Check struct {
	ID string `json:"id"`
	// Area is clients, agents, services or outbound.
	Area  string `json:"area"`
	Name  string `json:"name"`
	State string `json:"state"`
	// Detail says what protects the path, or what does not.
	Detail string `json:"detail"`
	// Fix is the change that makes the path encrypted, when it is not.
	Fix string `json:"fix,omitempty"`
	// Items names the servers, destinations or plugins concerned.
	Items []string `json:"items,omitempty"`
	// Page is where to fix it in the app.
	Page string `json:"page,omitempty"`
}

// Report lists every check with counts per state.
type Report struct {
	Checks      []Check        `json:"checks"`
	Counts      map[string]int `json:"counts"`
	GeneratedAt time.Time      `json:"generatedAt"`
}

type Module struct {
	DB           *pgxpool.Pool
	Vault        *platform.Vault
	Certificates *certificates.Module
	// APIBase is the loopback address Actions and plugin handlers on this
	// machine call back on; PublicURL the address containers and remote
	// workers use.
	APIBase   func() string
	PublicURL func(context.Context) string
	// Sources add paths other modules own, such as Status's Docker socket
	// hosts.
	Sources []func(context.Context) []Check
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security/encryption", m.report)
}

func (m *Module) report(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.Report(r.Context()))
}

// Report checks every path. A path whose state cannot be read is left out
// rather than guessed.
func (m *Module) Report(ctx context.Context) Report {
	out := Report{Checks: []Check{}, Counts: map[string]int{Encrypted: 0, Local: 0, Warning: 0, Plain: 0}, GeneratedAt: time.Now()}
	add := func(c Check) {
		out.Checks = append(out.Checks, c)
		out.Counts[c.State]++
	}
	m.web(ctx, add)
	m.peers(ctx, add)
	m.database(ctx, add)
	m.callbacks(ctx, add)
	m.outbound(ctx, add)
	for _, source := range m.Sources {
		for _, c := range source(ctx) {
			add(c)
		}
	}
	return out
}

// Plural formats a count with its noun, for sources' details.
func Plural(n int, one, many string) string { return plural(n, one, many) }

// Unencrypted counts paths that send data in the clear, for the attention
// queue.
func (m *Module) Unencrypted(ctx context.Context) int {
	return m.Report(ctx).Counts[Plain]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

// web covers browsers, the CLI, MCP and API clients reaching Core.
func (m *Module) web(ctx context.Context, add func(Check)) {
	if m.Certificates == nil {
		return
	}
	s, err := m.Certificates.Status(ctx)
	if err != nil {
		return
	}
	traffic := m.Certificates.PlainTraffic()
	proxied, direct := traffic[string(PlainProxy)].Count, traffic[string(PlainDirect)].Count
	c := Check{ID: "web", Area: "clients", Name: "Browsers, CLI and API clients to Core", Page: "Settings"}
	switch {
	case !s.Serving && direct > 0:
		c.State, c.Detail = Plain, fmt.Sprintf("Core serves plain HTTP (TLS=off) and received %s straight from clients since it started.", plural(int(direct), "request", "requests"))
		c.Fix = "Remove TLS=off so Core serves HTTPS (plain http:// links are then redirected), or put an HTTPS reverse proxy in front and send all traffic through it."
	case !s.Serving:
		c.State, c.Detail = Warning, "Core serves plain HTTP (TLS=off). Clients are only encrypted if an HTTPS reverse proxy is in front, and the hop from it to Core is plain HTTP."
		c.Fix = "Remove TLS=off so Core serves HTTPS itself; a reverse proxy can keep forwarding to it over https://."
	default:
		c.State = Encrypted
		switch {
		case s.Trusted:
			c.Detail = "HTTPS with a certificate browsers trust"
		case s.Source == "generated":
			c.Detail = "HTTPS with a certificate from Core's own authority, which devices trust once for every name they use"
		default:
			c.Detail = "HTTPS with a certificate public authorities do not trust"
		}
		if s.HSTS == "on" || (s.HSTS == "auto" && s.Trusted) {
			c.Detail += "; browsers are told to use HTTPS only (HSTS)."
		} else {
			c.Detail += "."
		}
		if n := traffic[string(PlainRedirected)].Count; n > 0 {
			c.Detail += fmt.Sprintf(" %s over plain HTTP got a redirect to HTTPS since Core started.", plural(int(n), "request", "requests"))
		}
		if !s.Trusted {
			c.Fix = "Download the authority in Settings → HTTPS and trust it on each device, or turn on certificates from Let's Encrypt for a public name."
		}
	}
	add(c)
	if s.Serving && proxied > 0 {
		add(Check{ID: "proxy", Area: "clients", Name: "Reverse proxy to Core", State: Warning, Page: "Settings",
			Detail: fmt.Sprintf("A reverse proxy ended HTTPS and forwarded %s to Core over plain HTTP since Core started.", plural(int(proxied), "request", "requests")),
			Fix:    "Point the proxy at https:// on Core's port (with ingress-nginx, backend-protocol HTTPS) so the hop behind it is encrypted too."})
	}
}

// Kinds of plain requests certificates.Observe counts, as server.Plain
// names them; PlainDirect is plain HTTP that Core served with TLS off.
const (
	PlainProxy      = "proxy"
	PlainRedirected = "redirected"
	PlainDirect     = "direct"
)

// peers covers agents and wmi-workers, by how their last request arrived.
func (m *Module) peers(ctx context.Context, add func(Check)) {
	for _, p := range []struct{ id, name, query, page string }{
		{"agents", "Agents to Core", `SELECT e.name,a.transport FROM agents a JOIN environments e ON e.id=a.id WHERE NOT a.revoked AND a.last_seen>now()-interval '30 days' ORDER BY e.name`, "Servers"},
		{"workers", "Workers to Core", `SELECT group_name||'/'||name,transport FROM workers WHERE last_seen>now()-interval '30 days' ORDER BY 1`, "Workers"},
	} {
		rows, err := m.DB.Query(ctx, p.query)
		if err != nil {
			continue
		}
		by := map[string][]string{}
		total := 0
		for rows.Next() {
			var name, transport string
			if rows.Scan(&name, &transport) == nil {
				by[transport] = append(by[transport], name)
				total++
			}
		}
		rows.Close()
		if total == 0 {
			continue
		}
		c := Check{ID: p.id, Area: "agents", Name: p.name, Page: p.page}
		switch {
		case len(by["plain"]) > 0:
			c.State, c.Items = Plain, by["plain"]
			c.Detail = plural(len(by["plain"]), "connects", "connect") + " over plain HTTP."
			c.Fix = "Connect them to Core's https:// address."
		case len(by["proxy"]) > 0:
			c.State, c.Items = Warning, by["proxy"]
			c.Detail = plural(len(by["proxy"]), "reaches", "reach") + " Core through a reverse proxy that forwards plain HTTP to Core."
			c.Fix = "Point the proxy at https:// on Core's port."
		case p.id == "agents" && len(by["tls"]) > 0:
			c.State, c.Items = Warning, by["tls"]
			c.Detail = fmt.Sprintf("Encrypted with TLS and signed requests; %s not use mutual TLS yet.", plural(len(by["tls"]), "agent does", "agents do"))
			c.Fix = "Update these agents to Core's version; they then present their certificate in the TLS handshake."
		default:
			c.State = Encrypted
			if p.id == "agents" {
				c.Detail = fmt.Sprintf("%s: mutual TLS with automatically rotated certificates.", plural(total, "agent", "agents"))
			} else {
				c.Detail = fmt.Sprintf("%s over HTTPS.", plural(total, "worker", "workers"))
			}
		}
		if local := by["local"]; len(local) > 0 && c.State == Encrypted {
			c.Detail += fmt.Sprintf(" %s on this machine.", plural(len(local), "connects", "connect"))
		}
		add(c)
	}
}

// database covers Core's PostgreSQL connection.
func (m *Module) database(ctx context.Context, add func(Check)) {
	link, err := platform.DatabaseTransport(ctx, m.DB)
	if err != nil {
		return
	}
	c := Check{ID: "database", Area: "services", Name: "Core to PostgreSQL"}
	switch link.Kind {
	case "socket":
		c.State, c.Detail = Local, "Unix socket: the database is not on a network."
	case "local":
		c.State, c.Detail = Local, "TCP on this machine (loopback)."
	case "tls":
		if link.Verified {
			c.State, c.Detail = Encrypted, "TLS ("+link.Version+"), with the server's certificate verified."
		} else {
			c.State, c.Detail = Warning, "TLS ("+link.Version+"), but the server's certificate is not verified."
			c.Fix = "Set DATABASE_SSLMODE=verify-full and DATABASE_SSLROOTCERT to the database's CA (or sslmode=verify-full in DATABASE_URL)."
		}
	default:
		c.State, c.Detail = Plain, "Plain TCP to "+link.Host+"."
		c.Fix = "With Compose, use the current compose.yaml, which shares PostgreSQL's Unix socket with Core. For a separate database server, turn on TLS there and set DATABASE_SSLMODE=verify-full."
	}
	add(c)
}

// callbacks covers Actions, plugin handlers and containers calling Core.
func (m *Module) callbacks(ctx context.Context, add func(Check)) {
	if m.APIBase != nil {
		c := Check{ID: "callbacks", Area: "services", Name: "Actions and plugin handlers on Core to Core"}
		u, err := url.Parse(m.APIBase())
		switch {
		case err != nil:
		case loopback(u.Hostname()):
			c.State, c.Detail = Local, "Loopback ("+u.Scheme+"://"+u.Host+"): never leaves this machine."
		case u.Scheme == "https":
			c.State, c.Detail = Encrypted, "HTTPS to "+u.Host+"."
		default:
			c.State, c.Detail = Plain, "Plain HTTP to "+u.Host+" (ACTIONS_API_URL)."
			c.Fix = "Set ACTIONS_API_URL to https://, or leave it unset to use loopback."
		}
		if c.State != "" {
			add(c)
		}
	}
	if m.PublicURL != nil {
		c := Check{ID: "public-url", Area: "services", Name: "Containers, workers and links to Core's public address", Page: "Settings"}
		var public string
		_ = m.DB.QueryRow(ctx, `SELECT public_url FROM auth_settings`).Scan(&public)
		u, err := url.Parse(strings.TrimSpace(public))
		switch {
		case public == "" || err != nil:
			c.State, c.Detail = Warning, "No public URL is set, so container Actions, worker packages and links in notifications use a loopback address they cannot reach."
			c.Fix = "Set Core's public https:// address in Settings."
		case u.Scheme == "https":
			c.State, c.Detail = Encrypted, "HTTPS ("+u.Host+")."
		default:
			c.State, c.Detail = Plain, "The public URL is plain HTTP ("+u.Host+")."
			c.Fix = "Change the public URL to https://; Core serves HTTPS on the same port."
		}
		add(c)
	}
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// outbound covers destinations administrators configure. Paths that refuse
// plain text on their own (Git, registries, Kubernetes, Proxmox, OIDC,
// LDAP) are listed together.
func (m *Module) outbound(ctx context.Context, add func(Check)) {
	// Audit forwarding.
	if rows, err := m.DB.Query(ctx, `SELECT name,kind,address,transport FROM audit_destinations WHERE enabled ORDER BY name`); err == nil {
		var plain []string
		total := 0
		for rows.Next() {
			var name, kind, address, transport string
			if rows.Scan(&name, &kind, &address, &transport) != nil {
				continue
			}
			total++
			if (kind == "http" && strings.HasPrefix(strings.ToLower(address), "http://")) || (kind == "syslog" && transport != "tls") {
				plain = append(plain, name)
			}
		}
		rows.Close()
		if total > 0 {
			c := Check{ID: "audit", Area: "outbound", Name: "Audit and log forwarding", Page: "Audit", State: Encrypted, Detail: plural(total, "destination", "destinations") + ", all over TLS."}
			if len(plain) > 0 {
				c.State, c.Items, c.Detail = Plain, plain, plural(len(plain), "destination sends", "destinations send")+" audit records in plain text (http://, or syslog over UDP or TCP)."
				c.Fix = "Use https:// addresses and syslog over TLS."
			}
			add(c)
		}
	}
	// Sealed settings with a URL or a mail security mode.
	for _, s := range []struct {
		id, name, query, page string
		open                  func(row, sealed string) (string, error)
	}{
		// Alerter destinations are bound to their row (alerts.DestinationPurpose).
		{"alerters", "Alert destinations", `SELECT id::text,name,destination FROM alerters WHERE enabled ORDER BY name`, "Alerts",
			func(row, sealed string) (string, error) {
				plain, _, err := alerts.OpenDestination(m.Vault, row, sealed)
				return plain, err
			}},
		{"plugins", "Plugin connections", `SELECT id,id,connection FROM plugins WHERE connection<>'' ORDER BY id`, "Plugins",
			func(_, sealed string) (string, error) { return m.Vault.Open(sealed) }},
	} {
		rows, err := m.DB.Query(ctx, s.query)
		if err != nil {
			continue
		}
		var plain []string
		total := 0
		for rows.Next() {
			var row, name, sealed string
			if rows.Scan(&row, &name, &sealed) != nil {
				continue
			}
			opened, err := s.open(row, sealed)
			if err != nil {
				continue
			}
			var fields map[string]any
			if json.Unmarshal([]byte(opened), &fields) != nil {
				continue
			}
			total++
			if insecureFields(fields) {
				plain = append(plain, name)
			}
		}
		rows.Close()
		if total == 0 {
			continue
		}
		c := Check{ID: s.id, Area: "outbound", Name: s.name, Page: s.page, State: Encrypted, Detail: fmt.Sprintf("%d configured; none uses plain HTTP or mail without TLS.", total)}
		if len(plain) > 0 {
			sort.Strings(plain)
			c.State, c.Items = Plain, plain
			c.Detail = plural(len(plain), "uses", "use") + " plain http:// or mail without TLS."
			c.Fix = "Use https:// addresses (and STARTTLS or TLS for mail) where the service offers them."
		}
		add(c)
	}
	add(Check{ID: "verified", Area: "outbound", Name: "Git, registries, Kubernetes, Proxmox, single sign-on and LDAP", State: Encrypted,
		Detail: "These connections refuse plain text and always verify certificates (with a CA or fingerprint you give them)."})
}

// insecureFields finds plain-text destinations in a settings object: a URL
// field that is http://, or mail with security none.
func insecureFields(fields map[string]any) bool {
	for k, v := range fields {
		s, ok := v.(string)
		if !ok {
			continue
		}
		key := strings.ToLower(k)
		if (key == "url" || strings.HasSuffix(key, "url")) && strings.HasPrefix(strings.ToLower(strings.TrimSpace(s)), "http://") {
			if u, err := url.Parse(s); err == nil && !loopback(u.Hostname()) {
				return true
			}
		}
		if key == "security" && s == "none" {
			return true
		}
	}
	return false
}
