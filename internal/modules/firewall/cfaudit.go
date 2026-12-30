package firewall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/probe"
)

// What Cloudflare knows beyond its security events: how much of a zone's
// traffic looks automated (bot scores, which only its Bot Management
// gives), and an audit of the zone's DNS records. Both are read once an
// hour and change nothing.

const schemaCloudflareAudit = `
ALTER TABLE fw_cloudflare_zones ADD COLUMN bots jsonb, ADD COLUMN dns_audit jsonb, ADD COLUMN audited_at timestamptz;
INSERT INTO module_migrations VALUES('firewall',16);`

const (
	// cfAuditEvery is how often a zone's bots and DNS records are read.
	cfAuditEvery = time.Hour
	// cfAuditRecords and cfAuditLookups bound one audit.
	cfAuditRecords = 5000
	cfAuditLookups = 200
	// cfAuditFindings bounds the findings kept.
	cfAuditFindings = 200
)

// CloudflareBots is a zone's requests of 24 hours by bot score: 1 is
// certainly automated, 99 certainly a person.
type CloudflareBots struct {
	// Message says why there are no scores.
	Message string `json:"message"`
	// Automated scored 1, LikelyAutomated 2 to 29, LikelyHuman 30 to 99;
	// Verified are bots Cloudflare knows, such as search engines.
	Automated       int64 `json:"automated"`
	LikelyAutomated int64 `json:"likelyAutomated"`
	LikelyHuman     int64 `json:"likelyHuman"`
	Verified        int64 `json:"verified"`
	// NotScored requests have no score.
	NotScored int64      `json:"notScored"`
	Sources   []KeyCount `json:"sources"`
}

// DNSFinding is something the audit of a zone's records found.
type DNSFinding struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Name     string `json:"name"`
	Text     string `json:"text"`
}

// CloudflareDNSAudit is the audit of a zone's records.
type CloudflareDNSAudit struct {
	// Message says why it could not be read, or read fully.
	Message  string       `json:"message"`
	Records  int          `json:"records"`
	Proxied  int          `json:"proxied"`
	DNSSEC   string       `json:"dnssec"`
	More     bool         `json:"more"` // findings beyond the first 200 left out
	Findings []DNSFinding `json:"findings"`
}

const cfBotsQuery = `query ListBotScores($zoneTag: string, $filter: ZoneHttpRequestsAdaptiveGroupsFilter_InputObject) {
  viewer {
    zones(filter: { zoneTag: $zoneTag }) {
      httpRequestsAdaptiveGroups(filter: $filter, limit: 1000, orderBy: [count_DESC]) {
        count
        dimensions {
          botScore
          botScoreSrcName
        }
      }
    }
  }
}`

// cfBots reads a zone's bot scores of the last 24 hours. Plans without Bot
// Management refuse the fields; that is said, not a failure.
func (m *Module) cfBots(ctx context.Context, token, zone string) CloudflareBots {
	now := m.now().UTC()
	out := CloudflareBots{Sources: []KeyCount{}}
	var data struct {
		Viewer struct {
			Zones []struct {
				Groups []struct {
					Count      int64 `json:"count"`
					Dimensions struct {
						Score  json.Number `json:"botScore"`
						Source string      `json:"botScoreSrcName"`
					} `json:"dimensions"`
				} `json:"httpRequestsAdaptiveGroups"`
			} `json:"zones"`
		} `json:"viewer"`
	}
	err := m.cfCall(ctx, token, "POST", "/graphql", map[string]any{"query": cfBotsQuery, "variables": map[string]any{
		"zoneTag": zone,
		"filter":  map[string]any{"datetime_geq": now.Add(-24 * time.Hour).Format(time.RFC3339), "datetime_leq": now.Format(time.RFC3339), "requestSource": "eyeball"},
	}}, &data)
	if err != nil {
		out.Message = err.Error()
		var cf cfError
		if errors.As(err, &cf) && cf.Status == 200 {
			out.Message = "Cloudflare gives bot scores only to zones with Bot Management (an Enterprise add-on)"
		}
		return out
	}
	sources := map[string]int64{}
	for _, z := range data.Viewer.Zones {
		for _, g := range z.Groups {
			source := clip(g.Dimensions.Source, 60)
			score, _ := g.Dimensions.Score.Int64()
			switch {
			case strings.EqualFold(source, "Verified Bot"):
				out.Verified += g.Count
			case score == 1:
				out.Automated += g.Count
			case score > 1 && score < 30:
				out.LikelyAutomated += g.Count
			case score >= 30:
				out.LikelyHuman += g.Count
			default:
				out.NotScored += g.Count
				continue
			}
			if source != "" {
				sources[source] += g.Count
			}
		}
	}
	for k, n := range sources {
		out.Sources = append(out.Sources, KeyCount{Key: k, Count: n})
	}
	slices.SortFunc(out.Sources, func(a, b KeyCount) int {
		if a.Count != b.Count {
			return int(b.Count - a.Count)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

// cfDNSAudit reads and judges a zone's records.
func (m *Module) cfDNSAudit(ctx context.Context, token string, zone CloudflareZone) CloudflareDNSAudit {
	out := CloudflareDNSAudit{Findings: []DNSFinding{}}
	var records []cfRecord
	base := "/zones/" + url.PathEscape(zone.ID)
	for page := 1; len(records) < cfAuditRecords; page++ {
		var list []cfRecord
		if err := m.cfCall(ctx, token, "GET", base+"/dns_records?per_page=1000&page="+strconv.Itoa(page), nil, &list); err != nil {
			out.Message = err.Error()
			var cf cfError
			if errors.As(err, &cf) && (cf.Status == 401 || cf.Status == 403) {
				out.Message = "The token cannot read DNS records; add DNS Read to audit them"
			}
			return out
		}
		records = append(records, list...)
		if len(list) < 1000 {
			break
		}
	}
	if len(records) >= cfAuditRecords {
		out.Message = fmt.Sprintf("Only the first %d records were audited", cfAuditRecords)
	}
	var sec struct {
		Status string `json:"status"`
	}
	if m.cfCall(ctx, token, "GET", base+"/dnssec", nil, &sec) == nil {
		out.DNSSEC = clip(sec.Status, 40)
	}
	out.Records = len(records)
	for _, r := range records {
		if r.Proxied {
			out.Proxied++
		}
	}
	findings := auditRecords(strings.ToLower(zone.Name), records, out.DNSSEC)
	findings = append(findings, m.danglingNames(ctx, strings.ToLower(zone.Name), records)...)
	rank := map[string]int{"high": 0, "medium": 1, "low": 2}
	slices.SortStableFunc(findings, func(a, b DNSFinding) int { return rank[a.Severity] - rank[b.Severity] })
	if len(findings) > cfAuditFindings {
		findings, out.More = findings[:cfAuditFindings], true
	}
	out.Findings = append(out.Findings, findings...)
	return out
}

func dnsName(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

// auditRecords judges a zone's records by themselves.
func auditRecords(zone string, records []cfRecord, dnssec string) []DNSFinding {
	var out []DNSFinding
	add := func(kind, severity, name, text string) {
		out = append(out, DNSFinding{Kind: kind, Severity: severity, Name: printable(name, 253), Text: printable(text, 400)})
	}
	origins := map[string]string{} // address behind a proxied record -> its name
	names := map[string]bool{}
	mail, caa := false, false
	var spf, dmarc []string
	for _, r := range records {
		name := dnsName(r.Name)
		names[name] = true
		text := strings.Trim(strings.TrimSpace(r.Content), `"`)
		switch r.Type {
		case "A", "AAAA":
			if r.Proxied && origins[r.Content] == "" {
				origins[r.Content] = name
			}
		case "MX":
			mail = mail || dnsName(r.Content) != ""
		case "CAA":
			caa = true
		case "TXT":
			lower := strings.ToLower(text)
			if name == zone && (lower == "v=spf1" || strings.HasPrefix(lower, "v=spf1 ")) {
				spf = append(spf, lower)
			}
			if name == "_dmarc."+zone && strings.HasPrefix(lower, "v=dmarc1") {
				dmarc = append(dmarc, lower)
			}
		}
	}
	for _, r := range records {
		name := dnsName(r.Name)
		if strings.HasPrefix(name, "*.") {
			add("wildcard", "low", name, "Every name nobody made a record for also answers, which hides typing mistakes and forgotten names")
		}
		switch r.Type {
		case "A", "AAAA":
			a, err := netip.ParseAddr(strings.TrimSpace(r.Content))
			if err != nil {
				continue
			}
			if probe.IsPrivate(a) {
				add("private_address", "medium", name, "It answers with "+a.String()+", an address inside your network that anybody can read here")
			} else if behind := origins[r.Content]; !r.Proxied && behind != "" {
				add("origin_exposed", "medium", name, "It is not proxied and answers with "+a.String()+", the address behind "+behind+", so Cloudflare can be passed by")
			}
		case "CNAME":
			target := dnsName(r.Content)
			if (target == zone || strings.HasSuffix(target, "."+zone)) && !names[target] && !covering(names, target) {
				add("dangling", "medium", name, "It points to "+target+", which this zone has no record for")
			}
		}
	}
	switch {
	case len(spf) == 0 && mail:
		add("no_spf", "medium", zone, "It receives mail but has no SPF record, so others can send mail in its name more easily")
	case len(spf) == 0:
		add("no_spf", "low", zone, "It has no SPF record; a domain that sends no mail says so with v=spf1 -all")
	case len(spf) > 1:
		add("many_spf", "medium", zone, "It has more than one SPF record, which receivers treat as an error")
	}
	for _, s := range spf {
		if f := strings.Fields(s); slices.Contains(f, "+all") || slices.Contains(f, "all") {
			add("open_spf", "high", zone, "Its SPF record lets every server in the world send mail in its name")
		}
	}
	switch {
	case len(dmarc) == 0:
		severity := "low"
		if mail {
			severity = "medium"
		}
		add("no_dmarc", severity, "_dmarc."+zone, "It has no DMARC record, so receivers are not told what to do with mail that fails its checks")
	case strings.Contains(strings.ReplaceAll(dmarc[0], " ", ""), ";p=none"):
		add("weak_dmarc", "low", "_dmarc."+zone, "Its DMARC policy is none: mail that fails its checks is still delivered")
	}
	if !caa {
		add("no_caa", "low", zone, "It has no CAA record, so any certificate authority may issue certificates for it")
	}
	if dnssec != "" && dnssec != "active" {
		add("no_dnssec", "low", zone, "DNSSEC is not active, so answers can be forged on the way")
	}
	return out
}

// covering reports whether a wildcard record answers for a name.
func covering(names map[string]bool, name string) bool {
	for {
		_, rest, ok := strings.Cut(name, ".")
		if !ok {
			return false
		}
		if names["*."+rest] {
			return true
		}
		name = rest
	}
}

// danglingNames looks up what CNAME records outside the zone point to: a
// name that no longer exists can be registered by somebody else, who then
// answers for yours.
func (m *Module) danglingNames(ctx context.Context, zone string, records []cfRecord) []DNSFinding {
	resolve := m.ResolveName
	if resolve == nil {
		resolve = func(ctx context.Context, name string) error {
			_, err := net.DefaultResolver.LookupHost(ctx, name)
			return err
		}
	}
	by := map[string][]string{}
	for _, r := range records {
		target := dnsName(r.Content)
		if r.Type != "CNAME" || cleanName(target) == "" || target == zone || strings.HasSuffix(target, "."+zone) {
			continue
		}
		if by[target] == nil && len(by) >= cfAuditLookups {
			continue
		}
		by[target] = append(by[target], dnsName(r.Name))
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	var out []DNSFinding
	slot := make(chan struct{}, 8)
	for target, names := range by {
		wg.Add(1)
		slot <- struct{}{}
		go func() {
			defer func() { <-slot; wg.Done() }()
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			var dns *net.DNSError
			// Only a clear "no such name" counts; a failure says nothing.
			if err := resolve(c, target); !errors.As(err, &dns) || !dns.IsNotFound || dns.IsTemporary || dns.IsTimeout {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, n := range names {
				out = append(out, DNSFinding{Kind: "dangling", Severity: "high", Name: printable(n, 253),
					Text: "It points to " + printable(target, 253) + ", which does not exist; whoever gets that name answers for yours"})
			}
		}()
	}
	wg.Wait()
	slices.SortFunc(out, func(a, b DNSFinding) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// auditZone keeps a zone's bots and DNS audit when the last are an hour
// old, or at once when forced.
func (m *Module) auditZone(ctx context.Context, conn, token string, z CloudflareZone) error {
	now := m.now().UTC()
	var last *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT audited_at FROM fw_cloudflare_zones WHERE connection_id::text=$1 AND zone_id=$2`, conn, z.ID).Scan(&last); err != nil {
		return err
	}
	if last != nil && now.Sub(*last) < cfAuditEvery {
		return nil
	}
	bots, _ := json.Marshal(m.cfBots(ctx, token, z.ID))
	audit, _ := json.Marshal(m.cfDNSAudit(ctx, token, z))
	_, err := m.DB.Exec(ctx, `UPDATE fw_cloudflare_zones SET bots=$3,dns_audit=$4,audited_at=$5 WHERE connection_id::text=$1 AND zone_id=$2`, conn, z.ID, bots, audit, now)
	return err
}
