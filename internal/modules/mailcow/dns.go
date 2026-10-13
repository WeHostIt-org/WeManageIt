package mailcow

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"wemanageit/internal/platform"
)

// Resolver is the part of net.Resolver DNS checks use.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupHost(ctx context.Context, host string) ([]string, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
	LookupAddr(ctx context.Context, addr string) ([]string, error)
}

// Check is one DNS record a mail domain needs. Status is ok, warn or bad.
type Check struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Expected string   `json:"expected"`
	Found    []string `json:"found"`
	Status   string   `json:"status"`
	Hint     string   `json:"hint"`
}

// DNSReport is a domain's DNS checked against mailcow's settings.
type DNSReport struct {
	Domain   string  `json:"domain"`
	Hostname string  `json:"hostname"`
	Checks   []Check `json:"checks"`
}

func (m *Module) resolver() Resolver {
	if m.Resolver != nil {
		return m.Resolver
	}
	return net.DefaultResolver
}

// dns checks a domain's MX, SPF, DKIM, DMARC, autodiscover/autoconfig and
// SRV records, the mail host's reverse DNS, and that its relayhost matches
// what SPF authorizes.
func (m *Module) dns(w http.ResponseWriter, r *http.Request) {
	c, s, ok := m.connected(w, r)
	if !ok {
		return
	}
	domain := strings.ToLower(strings.TrimSuffix(r.PathValue("domain"), "."))
	if !forPattern.MatchString(domain) || !strings.Contains(domain, ".") || strings.Contains(domain, "@") {
		platform.Error(w, 400, "Enter a domain")
		return
	}
	ctx := r.Context()
	info, err := c.List(ctx, "get/domain/"+domain)
	if err != nil {
		apiError(w, err, nil)
		return
	}
	if len(info) == 0 || info[0]["domain_name"] == nil {
		platform.Error(w, 404, domain+" is not a domain on "+s.Name)
		return
	}
	u, _ := url.Parse(s.URL)
	host := strings.ToLower(u.Hostname())
	rep := DNSReport{Domain: domain, Hostname: host, Checks: []Check{}}
	res := m.resolver()
	add := func(c Check) {
		if c.Found == nil {
			c.Found = []string{}
		}
		rep.Checks = append(rep.Checks, c)
	}
	hostIPs, _ := res.LookupHost(ctx, host)
	sort.Strings(hostIPs)

	// MX
	mx := Check{Name: domain, Type: "MX", Expected: host}
	if list, err := res.LookupMX(ctx, domain); err != nil || len(list) == 0 {
		mx.Status, mx.Hint = "bad", "Add an MX record pointing at "+host+"."
	} else {
		mx.Status = "bad"
		for _, r := range list {
			name := strings.ToLower(strings.TrimSuffix(r.Host, "."))
			mx.Found = append(mx.Found, fmt.Sprintf("%d %s", r.Pref, name))
			if name == host {
				mx.Status = "ok"
			}
		}
		if mx.Status != "ok" {
			mx.Hint = "Mail for " + domain + " goes elsewhere; point MX at " + host + "."
		}
	}
	add(mx)

	// SPF and the relayhost.
	relay := fmt.Sprint(info[0]["relayhost"])
	spf := Check{Name: domain, Type: "TXT (SPF)", Expected: "v=spf1 … ~all or -all"}
	txt, _ := res.LookupTXT(ctx, domain)
	var record string
	for _, t := range txt {
		if strings.HasPrefix(strings.ToLower(t), "v=spf1") {
			spf.Found = append(spf.Found, t)
			record = t
		}
	}
	switch {
	case len(spf.Found) == 0:
		spf.Status, spf.Hint = "bad", "Add an SPF record, such as v=spf1 mx ~all, or include your relay's SPF."
	case len(spf.Found) > 1:
		spf.Status, spf.Hint = "bad", "Keep one SPF record; receivers reject two."
	case strings.Contains(record, "include:") && (relay == "0" || relay == "" || relay == "<nil>") && !strings.Contains(record, " mx") && !strings.Contains(record, " a "):
		spf.Status, spf.Hint = "bad", "SPF only authorizes an included relay, but this domain has no relayhost in mailcow, so mail goes out directly and fails SPF. Set the domain's relayhost (Sender-dependent transports), or add mx to SPF."
	case relay != "0" && relay != "" && relay != "<nil>" && !strings.Contains(record, "include:"):
		spf.Status, spf.Hint = "warn", "This domain relays through transport "+relay+"; include the relay's SPF (such as include:spf.smtp2go.com)."
	default:
		spf.Status = "ok"
	}
	add(spf)

	// DKIM
	var key struct {
		Selector string `json:"dkim_selector"`
		TXT      string `json:"dkim_txt"`
	}
	dkim := Check{Type: "TXT (DKIM)"}
	if err := c.Get(ctx, "get/dkim/"+domain, &key); err != nil || key.TXT == "" {
		dkim.Name, dkim.Status, dkim.Hint = "dkim._domainkey."+domain, "warn", "mailcow has no DKIM key for this domain; add one (Security → DKIM). A relay may sign instead."
	} else {
		dkim.Name = key.Selector + "._domainkey." + domain
		dkim.Expected = key.TXT
		found, _ := res.LookupTXT(ctx, dkim.Name)
		want := normalizeDKIM(key.TXT)
		dkim.Status, dkim.Hint = "bad", "Publish mailcow's DKIM value exactly, with nothing before it."
		for _, f := range found {
			dkim.Found = append(dkim.Found, f)
			if normalizeDKIM(f) == want {
				dkim.Status, dkim.Hint = "ok", ""
			} else if strings.Count(strings.ToLower(f), "v=dkim1") > 1 {
				dkim.Hint = "The record holds mailcow's value inside another one (v=DKIM1 appears twice); replace it with mailcow's value alone."
			}
		}
		if len(found) == 0 {
			dkim.Hint = "Add a TXT record " + dkim.Name + " with mailcow's DKIM value."
		}
	}
	add(dkim)

	// DMARC
	dmarc := Check{Name: "_dmarc." + domain, Type: "TXT (DMARC)", Expected: "v=DMARC1; p=quarantine; rua=mailto:dmarc@" + domain}
	found, _ := res.LookupTXT(ctx, dmarc.Name)
	for _, f := range found {
		if strings.HasPrefix(strings.ToLower(strings.ReplaceAll(f, " ", "")), "v=dmarc1") {
			dmarc.Found = append(dmarc.Found, f)
		}
	}
	switch {
	case len(dmarc.Found) == 0:
		dmarc.Status, dmarc.Hint = "bad", "Add a DMARC record; Gmail and Yahoo require one for bulk senders."
	case strings.Contains(strings.ToLower(strings.ReplaceAll(dmarc.Found[0], " ", "")), "p=none"):
		dmarc.Status, dmarc.Hint = "warn", "p=none only monitors; move to quarantine once reports are clean."
	default:
		dmarc.Status = "ok"
	}
	add(dmarc)

	// autodiscover and autoconfig should reach mailcow, not a wildcard.
	for _, name := range []string{"autodiscover", "autoconfig"} {
		fq := name + "." + domain
		ch := Check{Name: fq, Type: "CNAME", Expected: host}
		cname, _ := res.LookupCNAME(ctx, fq)
		cname = strings.ToLower(strings.TrimSuffix(cname, "."))
		ips, _ := res.LookupHost(ctx, fq)
		sort.Strings(ips)
		if cname != "" && cname != fq {
			ch.Found = append(ch.Found, cname)
		}
		ch.Found = append(ch.Found, ips...)
		switch {
		case cname == host || (len(ips) > 0 && sameSet(ips, hostIPs)):
			ch.Status = "ok"
		case len(ips) == 0:
			ch.Status, ch.Hint = "warn", "Add a CNAME "+fq+" → "+host+" (DNS only, not proxied) so mail clients set themselves up."
		default:
			ch.Status, ch.Hint = "bad", fq+" resolves somewhere else, often a proxied wildcard record; add an explicit DNS-only CNAME to "+host+"."
		}
		add(ch)
	}

	// SRV for Outlook's autodiscover.
	srv := Check{Name: "_autodiscover._tcp." + domain, Type: "SRV", Expected: "0 1 443 " + host}
	if _, list, err := res.LookupSRV(ctx, "autodiscover", "tcp", domain); err == nil && len(list) > 0 {
		srv.Status = "warn"
		srv.Hint = "Point the SRV record at " + host + " port 443."
		for _, r := range list {
			target := strings.ToLower(strings.TrimSuffix(r.Target, "."))
			srv.Found = append(srv.Found, fmt.Sprintf("%d %d %d %s", r.Priority, r.Weight, r.Port, target))
			if target == host && r.Port == 443 {
				srv.Status, srv.Hint = "ok", ""
			}
		}
	} else {
		srv.Status, srv.Hint = "warn", "Optional: add SRV _autodiscover._tcp → 0 1 443 "+host+"."
	}
	add(srv)

	// Reverse DNS of the mail host.
	for _, ip := range hostIPs {
		ptr := Check{Name: ip, Type: "PTR", Expected: host}
		names, _ := res.LookupAddr(ctx, ip)
		ptr.Status, ptr.Hint = "warn", "Ask the provider of "+ip+" to set its reverse DNS to "+host+"; receivers distrust generic names."
		for _, n := range names {
			n = strings.ToLower(strings.TrimSuffix(n, "."))
			ptr.Found = append(ptr.Found, n)
			if n == host {
				ptr.Status, ptr.Hint = "ok", ""
			}
		}
		if relay != "0" && relay != "" && relay != "<nil>" && ptr.Status != "ok" {
			ptr.Hint += " (Less important while this domain relays.)"
		}
		add(ptr)
	}
	platform.JSON(w, 200, rep)
}

func normalizeDKIM(s string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "\"", "", "\t", "", "\n", "").Replace(s))
}

func sameSet(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	for _, x := range a {
		if !contains(b, x) {
			return false
		}
	}
	return true
}
