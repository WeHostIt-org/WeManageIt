package observability

import (
	"context"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/ingest"
)

// Scrape discovery: static targets, Prometheus HTTP service discovery and
// containers labelled prometheus.io/scrape=true on a server, read from
// its live container list. Every discovered target goes through the job's
// target relabel rules before it is scraped, by Core or by an agent.

// maxTargets bounds one job's targets after discovery.
const maxTargets = 1000

// Container labels that opt a container into scraping (the convention
// Prometheus' Kubernetes and Docker examples use).
const (
	labelScrape = "prometheus.io/scrape"
	labelPort   = "prometheus.io/port"
	labelPath   = "prometheus.io/path"
	labelScheme = "prometheus.io/scheme"
)

var invalidLabelChars = regexp.MustCompile(`[^a-zA-Z0-9_]`)

// EndpointHost is the host Core reaches a server on, from its engine
// endpoint (tcp://host:2376, ssh://user@host); "" for agent and local
// servers, whose published ports Core cannot assume to reach.
func EndpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "tcp" && u.Scheme != "ssh" && u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.Hostname()
}

// discoveryServer is the server whose containers a job discovers: the
// agent's for agent scrapes, otherwise the server its data is labelled with.
func discoveryServer(j ScrapeJob) string {
	if j.Scraper == "agent" {
		return j.AgentServer
	}
	return j.EnvironmentID
}

func str(row map[string]any, key string) string { s, _ := row[key].(string); return s }

// containerTargets turns a container list (Docker's /containers/json) into
// discovered targets. Only running containers labelled
// prometheus.io/scrape=true are scraped, on prometheus.io/port (or the
// lowest exposed TCP port) and prometheus.io/path (or the job's path).
//
// An agent scrapes the container's address on its Docker network (or the
// loopback address for host networking); its own allowlist still decides
// what it dials. Core scrapes the port published on the server's host when
// it knows one, otherwise the container's address (which needs "private
// addresses" on the job).
func containerTargets(rows []map[string]any, j ScrapeJob, viaAgent bool, host string) []map[string]string {
	var out []map[string]string
	for _, row := range rows {
		labels := map[string]string{}
		if raw, ok := row["Labels"].(map[string]any); ok {
			for k, v := range raw {
				if s, ok := v.(string); ok {
					labels[k] = s
				}
			}
		}
		if !strings.EqualFold(labels[labelScrape], "true") || str(row, "State") != "running" {
			continue
		}
		type port struct {
			private, public int
			ip              string
		}
		var ports []port
		if list, ok := row["Ports"].([]any); ok {
			for _, p := range list {
				pm, _ := p.(map[string]any)
				if t := str(pm, "Type"); t != "" && t != "tcp" {
					continue
				}
				priv, _ := pm["PrivatePort"].(float64)
				pub, _ := pm["PublicPort"].(float64)
				if priv > 0 {
					ports = append(ports, port{int(priv), int(pub), str(pm, "IP")})
				}
			}
		}
		sort.Slice(ports, func(a, b int) bool { return ports[a].private < ports[b].private })
		want := 0
		if v := labels[labelPort]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 65535 {
				continue
			}
			want = n
		} else if len(ports) > 0 {
			want = ports[0].private
		}
		if want == 0 {
			continue
		}
		path := j.MetricsPath
		if p := labels[labelPath]; strings.HasPrefix(p, "/") {
			path = p
		}
		scheme := j.Scheme
		if s := labels[labelScheme]; s == "http" || s == "https" {
			scheme = s
		}
		ip, network := "", ""
		if ns, ok := row["NetworkSettings"].(map[string]any); ok {
			if nets, ok := ns["Networks"].(map[string]any); ok {
				names := make([]string, 0, len(nets))
				for n := range nets {
					names = append(names, n)
				}
				sort.Strings(names)
				for _, n := range names {
					nm, _ := nets[n].(map[string]any)
					if a := str(nm, "IPAddress"); a != "" {
						ip, network = a, n
						break
					}
				}
			}
		}
		published := 0
		for _, p := range ports {
			if p.private == want && p.public > 0 && !strings.Contains(p.ip, ":") {
				published = p.public
				break
			}
		}
		address := ""
		switch {
		case viaAgent && ip != "":
			address = net.JoinHostPort(ip, strconv.Itoa(want))
		case viaAgent && published > 0:
			address = net.JoinHostPort("127.0.0.1", strconv.Itoa(published))
		case viaAgent:
			address = net.JoinHostPort("127.0.0.1", strconv.Itoa(want)) // host networking
		case host != "" && published > 0:
			address = net.JoinHostPort(host, strconv.Itoa(published))
		case ip != "":
			address = net.JoinHostPort(ip, strconv.Itoa(want))
		default:
			continue
		}
		id := str(row, "Id")
		name := ""
		if names, ok := row["Names"].([]any); ok && len(names) > 0 {
			name, _ = names[0].(string)
			name = strings.TrimPrefix(name, "/")
		}
		meta := map[string]string{
			"__meta_docker_container_id":   id,
			"__meta_docker_container_name": name,
			"__meta_docker_network_name":   network,
			"__meta_docker_network_ip":     ip,
			"__meta_docker_port_private":   strconv.Itoa(want),
			// Kept unless a rule drops it: which container the series is from.
			"container": name,
		}
		if published > 0 {
			meta["__meta_docker_port_public"] = strconv.Itoa(published)
		}
		for k, v := range labels {
			meta["__meta_docker_container_label_"+invalidLabelChars.ReplaceAllString(k, "_")] = v
		}
		out = append(out, ingest.DiscoveredTarget(address, scheme, path, j.Name, meta))
		if len(out) >= maxTargets {
			break
		}
	}
	return out
}

// discover lists a job's targets before relabelling.
func (m *Module) discover(ctx context.Context, j ScrapeJob) []map[string]string {
	var out []map[string]string
	for _, t := range j.Targets {
		out = append(out, ingest.DiscoveredTarget(t, j.Scheme, j.MetricsPath, j.Name, nil))
	}
	if j.Discovery.HTTPSD != "" {
		client := guard.Client(guard.Options{AllowPrivate: j.AllowPrivate, Timeout: time.Duration(j.TimeoutS) * time.Second})
		for _, g := range httpSD(ctx, client, j.Discovery.HTTPSD) {
			out = append(out, ingest.DiscoveredTarget(g.target, j.Scheme, j.MetricsPath, j.Name, g.labels))
		}
	}
	if j.Discovery.Containers && m.Containers != nil {
		if server := discoveryServer(j); server != "" {
			if rows, err := m.Containers(ctx, server); err == nil {
				host := ""
				if j.Scraper != "agent" && m.ServerHost != nil {
					host = m.ServerHost(ctx, server)
				}
				out = append(out, containerTargets(rows, j, j.Scraper == "agent", host)...)
			}
		}
	}
	if len(out) > maxTargets {
		out = out[:maxTargets]
	}
	return out
}

// resolveTargets discovers a job's targets and applies its target relabel rules;
// targets that end up at the same URL with the same labels are scraped once.
func (m *Module) resolveTargets(ctx context.Context, j ScrapeJob) []ingest.ResolvedTarget {
	var out []ingest.ResolvedTarget
	seen := map[string]bool{}
	for _, d := range m.discover(ctx, j) {
		rt, ok := ingest.RelabelTarget(d, j.Relabel)
		if !ok {
			continue
		}
		key := rt.URL() + "\x00" + targetKey(rt.Labels)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, rt)
	}
	return out
}

func targetKey(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k + "=" + m[k] + "\x00")
	}
	return b.String()
}

// agentTarget is the string an agent scrapes for a resolved target: the
// plain host:port when the job's scheme and path apply (what every agent
// understands), otherwise the full URL.
func agentTarget(j ScrapeJob, rt ingest.ResolvedTarget) string {
	if rt.Scheme == j.Scheme && rt.Path == j.MetricsPath && len(rt.Params) == 0 {
		return rt.Address
	}
	return rt.URL()
}

// agentJobTargets remembers, per server, the labels each agent scrape
// target gets when its text arrives with a check-in.
type agentJobTargets struct {
	at   time.Time
	jobs map[string]agentJobState
}

type agentJobState struct {
	honor   bool
	metric  []ingest.RelabelConfig
	targets map[string]map[string]string // agent target -> target labels
}

var (
	agentTargetsMu sync.Mutex
	agentTargets   = map[string]agentJobTargets{}
)

// agentTargetsTTL bounds how long a server's resolved targets are reused
// for check-ins before discovery runs again (Core recomputes them whenever
// it sends the agent its settings).
const agentTargetsTTL = 5 * time.Minute

func rememberAgentTargets(environmentID string, jobs map[string]agentJobState) {
	agentTargetsMu.Lock()
	agentTargets[environmentID] = agentJobTargets{at: time.Now(), jobs: jobs}
	agentTargetsMu.Unlock()
}

// agentJob returns what Core knows of an agent scrape job's targets,
// resolving them again when it has nothing recent.
func (m *Module) agentJob(ctx context.Context, environmentID, job string) (agentJobState, bool) {
	agentTargetsMu.Lock()
	cached, ok := agentTargets[environmentID]
	agentTargetsMu.Unlock()
	if !ok || time.Since(cached.at) > agentTargetsTTL {
		m.agentScrapes(ctx, environmentID)
		agentTargetsMu.Lock()
		cached = agentTargets[environmentID]
		agentTargetsMu.Unlock()
	}
	st, ok := cached.jobs[job]
	return st, ok
}
