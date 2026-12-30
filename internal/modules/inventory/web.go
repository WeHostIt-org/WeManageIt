package inventory

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

// certKey names a certificate by what both Core's certificate and a
// monitor's view of one carry: issuer, subject, expiry and names.
func certKey(issuer, subject string, notAfter time.Time, names []string) string {
	n := append([]string(nil), names...)
	for i := range n {
		n[i] = strings.ToLower(n[i])
	}
	sort.Strings(n)
	h := sha256.Sum256([]byte(issuer + "|" + subject + "|" + notAfter.UTC().Format(time.RFC3339) + "|" + strings.Join(n, ",")))
	return "certificate:" + hex.EncodeToString(h[:16])
}

// dnsCache keeps DNS enrichment answers for 30 minutes per name (§11.5).
type dnsCache struct {
	mu      sync.Mutex
	answers map[string]dnsAnswer
}

type dnsAnswer struct {
	ips []string
	at  time.Time
}

var resolved = &dnsCache{answers: map[string]dnsAnswer{}}

// maxLookups bounds DNS enrichment per collection.
const maxLookups = 200

// webAsset is a derived asset being assembled.
type webAsset struct {
	asset Asset
}

// collectWeb derives domains, endpoints and certificates from every
// module that names a public host (§4.1), with their edges, and enriches
// domains through DNS (rule dns.resolve).
func (m *Module) collectWeb(ctx context.Context, live Live) (Batch, error) {
	b := Batch{Complete: true}
	assets := map[string]*Asset{}
	add := func(a Asset) *Asset {
		if x, ok := assets[a.Key]; ok {
			return x
		}
		a.PermKind = "derived"
		if a.Facts == nil {
			a.Facts = map[string]any{}
		}
		assets[a.Key] = &a
		return assets[a.Key]
	}
	domain := func(host string) string {
		host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
		if !validHost(host) {
			return ""
		}
		key := "domain:" + host
		add(Asset{Key: key, Kind: "domain", Name: host, Ref: host, Identifiers: []Identifier{{Scheme: "fqdn", Value: host, Strength: 1, Trusted: true}}})
		return key
	}
	endpoint := func(host string, port int) string {
		d := domain(host)
		if d == "" {
			return ""
		}
		key := "endpoint:" + strings.ToLower(host) + ":" + itoa(port)
		add(Asset{Key: key, Kind: "endpoint", Name: strings.ToLower(host) + ":" + itoa(port), Ref: host, Facts: map[string]any{"port": port}})
		b.Edges = append(b.Edges, Edge{From: key, To: d, Type: PartOf, Rule: "web.endpoint"})
		return key
	}
	certificate := func(issuer, subject string, notAfter time.Time, names []string, valid *bool) string {
		key := certKey(issuer, subject, notAfter, names)
		a := add(Asset{Key: key, Kind: "certificate", Name: subject, Ref: key})
		a.Facts["issuer"], a.Facts["subject"], a.Facts["notAfter"], a.Facts["names"] = issuer, subject, notAfter.UTC().Format(time.RFC3339), names
		if valid != nil {
			a.Facts["valid"] = *valid
		}
		return key
	}
	// Websites' domains route to the site.
	rows, err := m.DB.Query(ctx, `SELECT id::text,domains FROM website_sites`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id string
		var domains []string
		if rows.Scan(&id, &domains) == nil {
			for _, h := range domains {
				if d := domain(h); d != "" {
					b.Edges = append(b.Edges, Edge{From: d, To: "website:" + id, Type: RoutesTo, Rule: "website.site"})
				}
			}
		}
	}
	rows.Close()
	// Status page domains route to their page.
	rows, err = m.DB.Query(ctx, `SELECT page_id::text,hostname,state FROM uptime_domains`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var page, host, state string
		if rows.Scan(&page, &host, &state) == nil {
			if d := domain(host); d != "" {
				b.Edges = append(b.Edges, Edge{From: d, To: "status-page:" + page, Type: RoutesTo, Rule: "status.domain", Evidence: map[string]any{"state": state}})
				endpoint(host, 443)
			}
		}
	}
	rows.Close()
	// Core's own certificate and the names it serves.
	var pemText string
	var hostnames []string
	if err := m.DB.QueryRow(ctx, `SELECT certificate,COALESCE(hostnames,'{}') FROM core_tls LIMIT 1`).Scan(&pemText, &hostnames); err == nil && pemText != "" {
		if block, _ := pem.Decode([]byte(pemText)); block != nil {
			if c, err := x509.ParseCertificate(block.Bytes); err == nil {
				names := c.DNSNames
				ck := certificate(c.Issuer.String(), c.Subject.String(), c.NotAfter, names, nil)
				assets[ck].Facts["core"] = true
				for _, h := range hostnames {
					if ep := endpoint(h, 443); ep != "" {
						b.Edges = append(b.Edges, Edge{From: ep, To: ck, Type: DependsOn, Via: "tls", Rule: "core.tls"})
					}
				}
			}
		}
	}
	// Monitors: the host they check, and the certificate they saw.
	rows, err = m.DB.Query(ctx, `SELECT m.id::text,m.type,m.spec,s.cert FROM uptime_monitors m LEFT JOIN uptime_state s ON s.monitor_id=m.id WHERE m.tenant_id=1`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var id, typ string
		var spec, cert []byte
		if rows.Scan(&id, &typ, &spec, &cert) != nil {
			continue
		}
		var sp map[string]any
		_ = json.Unmarshal(spec, &sp)
		target, _ := sp["url"].(string)
		port := 0
		if target == "" {
			target, _ = sp["hostname"].(string)
			if p, ok := sp["port"].(float64); ok {
				port = int(p)
			}
		}
		host := hostOf(target)
		d := domain(host)
		if d == "" {
			continue
		}
		b.Edges = append(b.Edges, Edge{From: d, To: "uptime-monitor:" + id, Type: MonitoredBy, Rule: "monitor.url"})
		if strings.HasPrefix(strings.ToLower(target), "https://") {
			port = 443
		}
		var c struct {
			Subject  string    `json:"subject"`
			Issuer   string    `json:"issuer"`
			Names    []string  `json:"names"`
			NotAfter time.Time `json:"notAfter"`
			Valid    bool      `json:"valid"`
		}
		if len(cert) > 0 && json.Unmarshal(cert, &c) == nil && !c.NotAfter.IsZero() {
			if port == 0 {
				port = 443
			}
			ep := endpoint(host, port)
			ck := certificate(c.Issuer, c.Subject, c.NotAfter, c.Names, &c.Valid)
			b.Edges = append(b.Edges, Edge{From: ep, To: ck, Type: DependsOn, Via: "tls", Rule: "monitor.url"})
			b.Edges = append(b.Edges, Edge{From: ep, To: "uptime-monitor:" + id, Type: MonitoredBy, Rule: "monitor.url"})
		}
	}
	rows.Close()
	// Kubernetes Ingress hosts, from the inventory's own snapshot.
	rows, err = m.DB.Query(ctx, `SELECT key,facts FROM inventory_assets WHERE kind='k8s-object' AND state<>'removed' AND facts->>'objectKind'='Ingress'`)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var key string
		var raw []byte
		if rows.Scan(&key, &raw) != nil {
			continue
		}
		var f struct {
			Hosts []string `json:"hosts"`
		}
		_ = json.Unmarshal(raw, &f)
		for _, h := range f.Hosts {
			if d := domain(h); d != "" {
				b.Edges = append(b.Edges, Edge{From: d, To: key, Type: RoutesTo, Rule: "k8s.ingress"})
			}
		}
	}
	rows.Close()
	// Plugins' ingress evidence (Pangolin).
	if live.Exposure != nil {
		if exposed, err := live.Exposure(ctx); err == nil {
			for host, t := range exposed {
				if d := domain(host); d != "" && t.EnvironmentID != "" && t.Container != "" {
					b.Edges = append(b.Edges, Edge{From: d, To: "container:" + t.EnvironmentID + "/" + t.Container, Type: RoutesTo, Via: t.Plugin, Rule: "plugin.exposure"})
				}
			}
		}
	}
	// DNS enrichment: domains whose answer is one server's address.
	if m.Resolver != nil && m.settings(ctx).DNSEnrichment {
		m.enrich(ctx, assets, &b)
	}
	for _, a := range assets {
		b.Assets = append(b.Assets, *a)
	}
	sort.Slice(b.Assets, func(i, j int) bool { return b.Assets[i].Key < b.Assets[j].Key })
	return b, nil
}

// enrich resolves domains through the probe guard's resolver, without
// connecting, and links a domain to the one server whose trusted address
// it resolves to (rule dns.resolve).
func (m *Module) enrich(ctx context.Context, assets map[string]*Asset, b *Batch) {
	servers := map[string][]string{}
	rows, err := m.DB.Query(ctx, `SELECT i.value,a.key FROM inventory_identifiers i JOIN inventory_assets a ON a.id=i.asset_id
 WHERE i.scheme='ip' AND i.trusted AND a.state<>'removed' AND (a.kind IN ('server','proxmox-guest') OR a.facts->>'class'='cloud.server')`)
	if err != nil {
		return
	}
	for rows.Next() {
		var ip, key string
		if rows.Scan(&ip, &key) == nil {
			servers[ip] = append(servers[ip], key)
		}
	}
	rows.Close()
	lookups := 0
	keys := make([]string, 0, len(assets))
	for k := range assets {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a := assets[k]
		if a.Kind != "domain" || strings.Contains(a.Ref, "*") {
			continue
		}
		resolved.mu.Lock()
		ans, ok := resolved.answers[a.Ref]
		resolved.mu.Unlock()
		if !ok || time.Since(ans.at) > 30*time.Minute {
			if lookups >= maxLookups {
				continue
			}
			lookups++
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			ips, err := m.Resolver(cctx, a.Ref)
			cancel()
			if err != nil {
				ips = nil
			}
			ans = dnsAnswer{ips: ips, at: time.Now()}
			resolved.mu.Lock()
			resolved.answers[a.Ref] = ans
			resolved.mu.Unlock()
		}
		if len(ans.ips) > 0 {
			sorted := append([]string(nil), ans.ips...)
			sort.Strings(sorted)
			a.Facts["addresses"] = sorted
		}
		targets := map[string]bool{}
		for _, ip := range ans.ips {
			if p := net.ParseIP(ip); p == nil {
				continue
			}
			if keys := servers[normalize("ip", ip)]; len(keys) == 1 {
				targets[keys[0]] = true
			}
		}
		for t := range targets {
			b.Edges = append(b.Edges, Edge{From: a.Key, To: t, Type: RoutesTo, Via: "dns", Rule: "dns.resolve", Evidence: map[string]any{"addresses": ans.ips}})
		}
	}
}
