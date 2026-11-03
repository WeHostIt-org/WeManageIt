package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"

	"wemanageit/internal/agentprotocol"
)

// Agent-side scrapes (§5.4): Prometheus endpoints on this server or its
// Docker networks, fetched on the job's interval and sent as text for Core
// to parse. Only loopback, the host's own addresses and Docker bridge
// networks are reached; the check runs on the address actually dialled, so
// a name cannot resolve elsewhere.

const (
	scrapeTimeout = 10 * time.Second
	maxScrapeBody = 32 << 20
)

// scrapeNets lists the networks scrapes may reach, refreshed every minute.
type scrapeNets struct {
	mu   sync.Mutex
	at   time.Time
	nets []*net.IPNet
	// docker lists the Docker networks' subnets; tests replace it.
	docker func(ctx context.Context) []*net.IPNet
}

func (c *Client) dockerSubnets(ctx context.Context) []*net.IPNet {
	if c.docker == nil || c.config.Kubernetes {
		return nil
	}
	var list []struct {
		Driver string
		IPAM   struct{ Config []struct{ Subnet string } }
	}
	if c.dockerJSON(ctx, "GET", "/networks", nil, &list) != nil {
		return nil
	}
	out := []*net.IPNet{}
	for _, n := range list {
		if n.Driver != "bridge" {
			continue
		}
		for _, cfg := range n.IPAM.Config {
			if _, ipnet, err := net.ParseCIDR(cfg.Subnet); err == nil {
				out = append(out, ipnet)
			}
		}
	}
	return out
}

// hostNets are loopback and this host's own addresses (as single hosts).
func hostNets() []*net.IPNet {
	out := []*net.IPNet{{IP: net.IPv4(127, 0, 0, 0), Mask: net.CIDRMask(8, 32)}, {IP: net.IPv6loopback, Mask: net.CIDRMask(128, 128)}}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok {
			bits := 32
			if ipnet.IP.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ipnet.IP, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

func (s *scrapeNets) allowed(ctx context.Context) []*net.IPNet {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nets == nil || time.Since(s.at) > time.Minute {
		s.nets = hostNets()
		if s.docker != nil {
			s.nets = append(s.nets, s.docker(ctx)...)
		}
		s.at = time.Now()
	}
	return s.nets
}

// scrapeAllowed reports whether ip is in one of the allowed networks.
// Unspecified, multicast and link-local addresses (cloud metadata) never are.
func scrapeAllowed(ip net.IP, allowed []*net.IPNet) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	for _, n := range allowed {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// scrapeClient fetches only from allowed addresses, without redirects
// or proxies.
func scrapeClient(nets *scrapeNets) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !scrapeAllowed(net.ParseIP(host), nets.allowed(context.Background())) {
			return fmt.Errorf("scrape target %s is not on this server or its Docker networks", host)
		}
		return nil
	}}
	return &http.Client{Timeout: scrapeTimeout, Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, MaxIdleConns: 8, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// scrapeURL builds a target's URL. The target is host:port, scraped with
// the job's scheme and path, or a full http or https URL when Core's
// discovery or relabelling gave it its own (a container's
// prometheus.io/path). The dial check applies either way.
func scrapeURL(job observeScrape, target string) (string, error) {
	if strings.Contains(target, "://") {
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" || !strings.HasPrefix(u.Path, "/") {
			return "", errors.New("invalid scrape target")
		}
		return u.String(), nil
	}
	scheme := job.Scheme
	if scheme == "" {
		scheme = "http"
	}
	if scheme != "http" && scheme != "https" {
		return "", errors.New("scheme must be http or https")
	}
	p := job.Path
	if p == "" {
		p = "/metrics"
	}
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(target, "/?#@ ") || target == "" {
		return "", errors.New("invalid scrape target")
	}
	return scheme + "://" + target + p, nil
}

// scrape fetches one target.
func scrape(ctx context.Context, client *http.Client, job observeScrape, target string, now time.Time) agentprotocol.ScrapeResult {
	r := agentprotocol.ScrapeResult{Job: job.Job, Instance: target, Millis: now.UnixMilli()}
	u, err := scrapeURL(job, target)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	req.Header.Set("Accept", "text/plain;version=0.0.4;q=1,application/openmetrics-text;q=0.5,*/*;q=0.1")
	res, err := client.Do(req)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		r.Error = fmt.Sprintf("HTTP %d", res.StatusCode)
		return r
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxScrapeBody+1))
	switch {
	case err != nil:
		r.Error = err.Error()
	case len(body) > maxScrapeBody:
		r.Error = "scrape body over 32 MiB"
	default:
		r.Text = string(body)
	}
	return r
}

// scrapeLoop runs one job on its interval (at least 5 s, 60 s by default).
func (o *observer) scrapeLoop(ctx context.Context, job observeScrape) {
	interval := time.Duration(job.Interval) * time.Second
	if interval <= 0 {
		interval = time.Minute
	}
	interval = max(interval, 5*time.Second)
	client := scrapeClient(&scrapeNets{docker: o.c.dockerSubnets})
	defer client.CloseIdleConnections()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		var wg sync.WaitGroup
		for _, target := range job.Targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				o.buf.addScrape(scrape(ctx, client, job, target, o.now()))
			}()
		}
		wg.Wait()
		o.notify()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
