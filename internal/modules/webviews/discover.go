package webviews

import (
	"cmp"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/tenancy/workload"
)

// App is a container that serves, or may serve, a web interface, with the
// addresses it can be reached at.
type App struct {
	Container   string `json:"container"`
	ContainerID string `json:"containerId"`
	// Name is a friendly name: a Homepage or image title label, the Compose
	// service or the container name.
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Health  string `json:"health"`
	Project string `json:"project"`
	Service string `json:"service"`
	URLs    []Link `json:"urls"`
	// Unaddressed are published web ports that cannot be linked until the
	// server's address is known.
	Unaddressed []int `json:"unaddressed"`
}

// Link is one way to reach an app.
type Link struct {
	URL string `json:"url"`
	// Source is port, traefik, caddy, homepage, label or pangolin.
	Source string `json:"source"`
	Detail string `json:"detail"`
	// Port is the published host port, for port links.
	Port int `json:"port,omitempty"`
	// Likely is false for published ports that are not usual web ports.
	Likely bool `json:"likely"`
	// Allowed reports whether the embed policy lets the caller embed it;
	// Blocked says why not.
	Allowed bool   `json:"allowed"`
	Blocked string `json:"blocked,omitempty"`
}

// webPorts are container ports that usually serve HTTP; tlsPorts serve
// HTTPS. Other published TCP ports are offered as less likely.
var (
	webPorts = map[int]bool{80: true, 81: true, 443: true, 1880: true, 2283: true, 3000: true, 3001: true, 3002: true, 4000: true, 4200: true, 5000: true, 5001: true, 5055: true,
		5173: true, 5601: true, 5678: true, 6080: true, 7575: true, 7860: true, 8000: true, 8001: true, 8006: true, 8008: true, 8010: true, 8020: true, 8080: true, 8081: true,
		8082: true, 8083: true, 8085: true, 8086: true, 8088: true, 8090: true, 8096: true, 8123: true, 8181: true, 8200: true, 8384: true, 8443: true, 8888: true,
		8989: true, 9000: true, 9001: true, 9090: true, 9091: true, 9093: true, 9117: true, 9443: true, 9696: true, 10000: true}
	tlsPorts = map[int]bool{443: true, 8443: true, 9443: true, 8006: true}
	// notWeb are well-known ports of databases, brokers, mail and the like.
	notWeb = map[int]bool{21: true, 22: true, 23: true, 25: true, 53: true, 110: true, 143: true, 389: true, 465: true, 587: true, 636: true, 993: true, 995: true,
		1433: true, 1521: true, 1883: true, 2375: true, 2376: true, 3306: true, 3389: true, 4222: true, 5222: true, 5432: true, 5672: true, 6379: true, 6443: true,
		8883: true, 9042: true, 9092: true, 9200: true, 9300: true, 11211: true, 25565: true, 27017: true, 51820: true}
	traefikRule = regexp.MustCompile(`^traefik\.http\.routers\.([^.]+)\.rule$`)
	hostCall    = regexp.MustCompile("Host(?:Regexp)?\\(([^)]*)\\)")
	pathCall    = regexp.MustCompile("PathPrefix\\(\\s*[`\"']([^`\"']*)[`\"']")
	quoted      = regexp.MustCompile("[`\"']([^`\"']+)[`\"']")
	hostOnly    = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*(:[0-9]{1,5})?$`)
	// pangolinAddress finds the public address in a Pangolin exposure
	// detail, "name (app.example.com) behind …".
	pangolinAddress = regexp.MustCompile(`\(([A-Za-z0-9.-]+\.[A-Za-z]{2,}(?::[0-9]{1,5})?)\)`)
)

// health reads a container's health from its status line, such as
// "Up 2 hours (healthy)".
func health(status string) string {
	switch {
	case strings.Contains(status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(status, "(healthy)"):
		return "healthy"
	case strings.Contains(status, "health: starting"):
		return "starting"
	}
	return ""
}

func str(v any) string { s, _ := v.(string); return s }

func number(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

// discover finds the web interfaces of an engine's containers: published
// TCP ports at the server's address (when known), routes in Traefik, Caddy
// and Homepage labels, an explicit wemanageit.web.url label, and public
// routes in ingress (keyed by container name, from Pangolin).
func discover(rows []map[string]any, address string, ingress map[string]string) []App {
	out := []App{}
	for _, row := range rows {
		labels := map[string]string{}
		if l, ok := row["Labels"].(map[string]any); ok {
			for k, v := range l {
				labels[k] = str(v)
			}
		}
		name := ""
		if names, ok := row["Names"].([]any); ok && len(names) > 0 {
			name = strings.TrimPrefix(str(names[0]), "/")
		}
		id := str(row["Id"])
		if name == "" {
			name = id[:min(12, len(id))]
		}
		a := App{Container: name, ContainerID: id, Image: str(row["Image"]), State: str(row["State"]), Status: str(row["Status"]),
			Project: labels["com.docker.compose.project"], Service: labels["com.docker.compose.service"],
			// Lists are never null in JSON: a container whose ports wait for
			// the server's address has no links yet.
			URLs: []Link{}, Unaddressed: []int{}}
		a.Health = health(a.Status)
		// WeManageIt's own labels are ignored on a tenant's container,
		// whose labels are its image's to choose.
		if workload.LabelsUntrusted(labels, name) {
			delete(labels, "wemanageit.web.name")
			delete(labels, "wemanageit.web.url")
		}
		a.Name = firstOf(labels["wemanageit.web.name"], labels["homepage.name"], labels["org.opencontainers.image.title"], a.Service, name)
		seen := map[string]bool{}
		add := func(l Link) {
			u, err := url.Parse(l.URL)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || seen[l.URL] {
				return
			}
			seen[l.URL] = true
			a.URLs = append(a.URLs, l)
		}
		if v := labels["wemanageit.web.url"]; v != "" {
			add(Link{URL: v, Source: "label", Detail: "wemanageit.web.url label", Likely: true})
		}
		if v := labels["homepage.href"]; v != "" {
			add(Link{URL: v, Source: "homepage", Detail: "Homepage label", Likely: true})
		}
		if labels["traefik.enable"] != "false" {
			for _, l := range traefikLinks(labels) {
				add(l)
			}
		}
		for _, l := range caddyLinks(labels) {
			add(l)
		}
		if host, ok := ingress[name]; ok {
			add(Link{URL: "https://" + host, Source: "pangolin", Detail: "Pangolin route", Likely: true})
		}
		if ports, ok := row["Ports"].([]any); ok {
			published, bound := map[int]int{}, map[int]string{}
			for _, p := range ports {
				port, _ := p.(map[string]any)
				public, private := number(port["PublicPort"]), number(port["PrivatePort"])
				if public == 0 || (str(port["Type"]) != "" && str(port["Type"]) != "tcp") {
					continue
				}
				// Ports bound to the loopback address are not reachable
				// from browsers elsewhere.
				if ip := net.ParseIP(str(port["IP"])); ip != nil && ip.IsLoopback() {
					continue
				}
				published[public] = private
				// A port bound to one address is reached there.
				if ip := net.ParseIP(str(port["IP"])); ip != nil && !ip.IsUnspecified() {
					bound[public] = ip.String()
				}
			}
			keys := make([]int, 0, len(published))
			for k := range published {
				keys = append(keys, k)
			}
			sort.Ints(keys)
			for _, public := range keys {
				private := published[public]
				if notWeb[private] && !webPorts[public] {
					continue
				}
				host := cmp.Or(bound[public], address)
				if host == "" {
					a.Unaddressed = append(a.Unaddressed, public)
					continue
				}
				scheme := "http"
				if tlsPorts[private] || tlsPorts[public] {
					scheme = "https"
				}
				if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
					host = "[" + host + "]"
				}
				u := scheme + "://" + host
				if !(scheme == "http" && public == 80) && !(scheme == "https" && public == 443) {
					u += ":" + strconv.Itoa(public)
				}
				detail := "Port " + strconv.Itoa(public)
				if private != public {
					detail += " → " + strconv.Itoa(private)
				}
				add(Link{URL: u + "/", Source: "port", Detail: detail, Port: public, Likely: webPorts[private] || webPorts[public]})
			}
		}
		if len(a.URLs) > 0 || len(a.Unaddressed) > 0 {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].State == "running") != (out[j].State == "running") {
			return out[i].State == "running"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func firstOf(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// traefikLinks reads Traefik routers' Host and PathPrefix rules. A router
// with TLS, or on an entry point named like https, is served over HTTPS.
func traefikLinks(labels map[string]string) []Link {
	routers := []string{}
	for k := range labels {
		if m := traefikRule.FindStringSubmatch(k); m != nil {
			routers = append(routers, m[1])
		}
	}
	sort.Strings(routers)
	out := []Link{}
	for _, r := range routers {
		rule := labels["traefik.http.routers."+r+".rule"]
		prefix := "traefik.http.routers." + r + "."
		entry := strings.ToLower(labels[prefix+"entrypoints"])
		scheme := "http"
		if labels[prefix+"tls"] == "true" || labels[prefix+"tls.certresolver"] != "" || strings.Contains(entry, "secure") || strings.Contains(entry, "https") || strings.Contains(entry, "443") {
			scheme = "https"
		}
		path := ""
		if m := pathCall.FindStringSubmatch(rule); m != nil && strings.HasPrefix(m[1], "/") {
			path = m[1]
		}
		if strings.Contains(rule, "HostRegexp") {
			continue
		}
		for _, call := range hostCall.FindAllStringSubmatch(rule, -1) {
			for _, h := range quoted.FindAllStringSubmatch(call[1], -1) {
				if hostOnly.MatchString(h[1]) {
					out = append(out, Link{URL: scheme + "://" + strings.ToLower(h[1]) + cleanPath(path), Source: "traefik", Detail: "Traefik router " + r, Likely: true})
				}
			}
		}
	}
	return out
}

func cleanPath(p string) string {
	if p == "" || p == "/" {
		return "/"
	}
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	return p
}

// caddyLinks reads caddy-docker-proxy site addresses: caddy, caddy_0 … a
// space- or comma-separated list of hosts, HTTPS unless written http://.
func caddyLinks(labels map[string]string) []Link {
	keys := []string{}
	for k := range labels {
		if k == "caddy" || (strings.HasPrefix(k, "caddy_") && !strings.Contains(k, ".")) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	out := []Link{}
	for _, k := range keys {
		for _, site := range strings.FieldsFunc(labels[k], func(r rune) bool { return r == ' ' || r == ',' }) {
			scheme := "https"
			if after, ok := strings.CutPrefix(site, "http://"); ok {
				scheme, site = "http", after
			} else {
				site = strings.TrimPrefix(site, "https://")
			}
			if strings.HasPrefix(site, "*") || strings.HasPrefix(site, ":") || !hostOnly.MatchString(site) {
				continue
			}
			out = append(out, Link{URL: scheme + "://" + strings.ToLower(site) + "/", Source: "caddy", Detail: "Caddy label", Likely: true})
		}
	}
	return out
}

// endpointHost is the host of a Docker endpoint that browsers can also
// reach: tcp://, https:// and ssh:// endpoints name it; local sockets are
// Core's own host ("core"); agents do not say.
func endpointHost(endpoint string) (host, source string) {
	if strings.HasPrefix(endpoint, "unix://") || strings.HasPrefix(endpoint, "npipe://") {
		return "", "core"
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" {
		return "", ""
	}
	switch u.Scheme {
	case "tcp", "https", "http", "ssh":
		h := u.Hostname()
		if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
			return "", "core"
		}
		return h, "endpoint"
	}
	return "", ""
}

// ingressHosts reads Pangolin exposure evidence for one server: container
// name to public HTTP address. Raw TCP and UDP resources and private
// resources are not web pages.
func ingressHosts(environmentID string, details map[string]string) map[string]string {
	out := map[string]string{}
	for key, detail := range details {
		env, container, ok := strings.Cut(key, "/")
		if !ok || env != environmentID || strings.HasPrefix(container, "#") || strings.Contains(detail, ", raw ") {
			continue
		}
		if m := pangolinAddress.FindStringSubmatch(detail); m != nil {
			out[container] = strings.ToLower(m[1])
		}
	}
	return out
}
