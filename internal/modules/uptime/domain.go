package uptime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// RDAPBootstrap is IANA's registry of RDAP servers by top-level domain;
// tests replace it.
var RDAPBootstrap = "https://data.iana.org/rdap/dns.json"

var rdap struct {
	sync.Mutex
	servers map[string]string
	at      time.Time
}

func (m *Module) client() *http.Client {
	if m.Client != nil {
		return m.Client
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// rdapServer finds the RDAP base URL for a top-level domain, reading
// IANA's bootstrap file at most daily.
func (m *Module) rdapServer(ctx context.Context, tld string) (string, error) {
	rdap.Lock()
	defer rdap.Unlock()
	if rdap.servers == nil || time.Since(rdap.at) > 24*time.Hour {
		req, _ := http.NewRequestWithContext(ctx, "GET", RDAPBootstrap, nil)
		res, err := m.client().Do(req)
		if err != nil {
			return "", fmt.Errorf("reading IANA's RDAP list: %v", err)
		}
		defer res.Body.Close()
		var boot struct {
			Services [][][]string `json:"services"`
		}
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&boot) != nil {
			return "", errors.New("IANA's RDAP list could not be read")
		}
		servers := map[string]string{}
		for _, s := range boot.Services {
			if len(s) < 2 || len(s[1]) == 0 {
				continue
			}
			base := s[1][0]
			for _, u := range s[1] {
				if strings.HasPrefix(u, "https://") {
					base = u
					break
				}
			}
			for _, t := range s[0] {
				servers[strings.ToLower(t)] = strings.TrimRight(base, "/") + "/"
			}
		}
		rdap.servers, rdap.at = servers, time.Now()
	}
	base, ok := rdap.servers[tld]
	if !ok {
		return "", fmt.Errorf("the .%s registry publishes no RDAP service", tld)
	}
	return base, nil
}

// domainExpiry looks up when a host's registered domain expires.
func (m *Module) domainExpiry(ctx context.Context, host string) (string, time.Time, error) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if net.ParseIP(host) != nil {
		return "", time.Time{}, errors.New("an IP address has no domain registration")
	}
	domain, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("%s is not a registered domain", host)
	}
	base, err := m.rdapServer(ctx, domain[strings.LastIndex(domain, ".")+1:])
	if err != nil {
		return domain, time.Time{}, err
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", base+"domain/"+url.PathEscape(domain), nil)
	req.Header.Set("Accept", "application/rdap+json")
	res, err := m.client().Do(req)
	if err != nil {
		return domain, time.Time{}, fmt.Errorf("RDAP lookup failed: %v", strings.TrimPrefix(err.Error(), "Get \""+req.URL.String()+"\": "))
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return domain, time.Time{}, fmt.Errorf("the registry answered %s", res.Status)
	}
	var doc struct {
		Events []struct {
			Action string `json:"eventAction"`
			Date   string `json:"eventDate"`
		} `json:"events"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&doc); err != nil {
		return domain, time.Time{}, errors.New("the registry's answer could not be read")
	}
	for _, e := range doc.Events {
		if e.Action == "expiration" {
			t, err := time.Parse(time.RFC3339, e.Date)
			if err != nil {
				return domain, time.Time{}, errors.New("the registry's expiry date could not be read")
			}
			return domain, t, nil
		}
	}
	return domain, time.Time{}, errors.New("the registry publishes no expiry date")
}

// hostOf is the host a monitor's domain expiry follows.
func hostOf(spec map[string]any) string {
	if raw, ok := spec["url"].(string); ok && raw != "" {
		if u, err := url.Parse(raw); err == nil {
			return u.Hostname()
		}
	}
	host, _ := spec["hostname"].(string)
	return host
}

// domains checks domain registrations of monitors that ask for it, once a
// day each, a few at a time.
func (s *scheduler) domains(ctx context.Context) {
	if s.domainBusy.Load() {
		return
	}
	s.domainBusy.Store(true)
	go func() {
		defer s.domainBusy.Store(false)
		rows, err := s.m.DB.Query(ctx, `SELECT m.id::text,m.name,m.spec,COALESCE(s.domain_notified,0) FROM uptime_monitors m JOIN uptime_state s ON s.monitor_id=m.id
 WHERE m.active AND m.domain_expiry AND (s.domain_checked IS NULL OR s.domain_checked<now()-interval '24 hours') LIMIT 50`)
		if err != nil {
			return
		}
		type due struct {
			id, name string
			spec     map[string]any
			notified int
		}
		list := []due{}
		for rows.Next() {
			var d due
			if rows.Scan(&d.id, &d.name, &d.spec, &d.notified) == nil {
				list = append(list, d)
			}
		}
		rows.Close()
		s.mu.Lock()
		days := s.certDays
		s.mu.Unlock()
		for _, d := range list {
			if ctx.Err() != nil {
				return
			}
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			_, expires, err := s.m.domainExpiry(cctx, hostOf(d.spec))
			cancel()
			msg := ""
			notified := d.notified
			var exp any
			if err != nil {
				msg = err.Error()
			} else {
				exp = expires
				notified = s.m.expiry(ctx, domainKey(d.id), "The domain registration", d.id, d.name, expires, days, d.notified)
			}
			if _, err := s.m.DB.Exec(ctx, `UPDATE uptime_state SET domain_checked=now(),domain_expires=COALESCE($2,domain_expires),domain_error=$3,domain_notified=$4 WHERE monitor_id::text=$1`,
				d.id, exp, msg, notified); err != nil {
				slog.ErrorContext(ctx, "Uptime: saving the domain check failed", "monitor_id", d.id, "error", err)
			}
		}
	}()
}
