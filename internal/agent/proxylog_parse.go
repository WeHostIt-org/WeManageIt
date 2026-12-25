package agent

import (
	"encoding/json"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
)

// accessLine is one access log line in the fields WeManageIt uses.
type accessLine struct {
	At         time.Time
	Client     string
	Host       string
	Method     string
	Path       string
	Status     int
	Bytes      int64
	Router     string
	DurationMs int64
	UserAgent  string
	Referrer   string
	// Signal is a Do Not Track or Global Privacy Control header.
	Signal bool
}

// parseTraefikJSON reads one line of Traefik's JSON access log. Field names
// are Traefik's (its access log documentation): StartUTC, Duration in
// nanoseconds, RouterName, ClientHost, RequestHost, RequestMethod,
// RequestPath, DownstreamStatus, DownstreamContentSize, and the User-Agent
// header as request_User-Agent when headers are kept (they are dropped by
// default).
func parseTraefikJSON(line string) (accessLine, bool) {
	var raw struct {
		StartUTC              string          `json:"StartUTC"`
		Time                  string          `json:"time"`
		Duration              json.Number     `json:"Duration"`
		RouterName            string          `json:"RouterName"`
		ClientHost            string          `json:"ClientHost"`
		ClientAddr            string          `json:"ClientAddr"`
		RequestHost           string          `json:"RequestHost"`
		RequestMethod         string          `json:"RequestMethod"`
		RequestPath           string          `json:"RequestPath"`
		DownstreamStatus      json.Number     `json:"DownstreamStatus"`
		DownstreamContentSize json.Number     `json:"DownstreamContentSize"`
		UserAgent             json.RawMessage `json:"request_User-Agent"`
		Referrer              json.RawMessage `json:"request_Referer"`
		GPC                   json.RawMessage `json:"request_Sec-Gpc"`
		DNT                   json.RawMessage `json:"request_Dnt"`
	}
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") {
		return accessLine{}, false
	}
	d := json.NewDecoder(strings.NewReader(line))
	d.UseNumber()
	if d.Decode(&raw) != nil {
		return accessLine{}, false
	}
	status, err := raw.DownstreamStatus.Int64()
	if err != nil || status < 100 || status > 999 {
		return accessLine{}, false
	}
	a := accessLine{Status: int(status), Router: raw.RouterName, Host: raw.RequestHost, Method: raw.RequestMethod, Path: raw.RequestPath}
	if a.At, err = time.Parse(time.RFC3339Nano, raw.StartUTC); err != nil {
		if a.At, err = time.Parse(time.RFC3339Nano, raw.Time); err != nil {
			a.At = time.Time{}
		}
	}
	a.Client = raw.ClientHost
	if a.Client == "" && raw.ClientAddr != "" {
		if ap, err := netip.ParseAddrPort(raw.ClientAddr); err == nil {
			a.Client = ap.Addr().String()
		}
	}
	if n, err := raw.Duration.Int64(); err == nil && n > 0 {
		a.DurationMs = n / int64(time.Millisecond)
	}
	if n, err := raw.DownstreamContentSize.Int64(); err == nil && n > 0 {
		a.Bytes = n
	}
	header := func(v json.RawMessage) (s string) {
		if len(v) > 0 {
			_ = json.Unmarshal(v, &s)
		}
		return s
	}
	a.UserAgent, a.Referrer = header(raw.UserAgent), header(raw.Referrer)
	a.Signal = header(raw.GPC) == "1" || header(raw.DNT) == "1"
	return a, true
}

// clfFields splits a Traefik common log format line into its fields:
// bare words, [bracketed] and "quoted" (with \" escapes) ones.
func clfFields(line string) []string {
	var out []string
	i := 0
	for i < len(line) {
		switch c := line[i]; {
		case c == ' ':
			i++
		case c == '"':
			var b strings.Builder
			j := i + 1
			for j < len(line) && line[j] != '"' {
				if line[j] == '\\' && j+1 < len(line) {
					j++
				}
				b.WriteByte(line[j])
				j++
			}
			out = append(out, b.String())
			i = j + 1
		case c == '[':
			j := strings.IndexByte(line[i:], ']')
			if j < 0 {
				return nil
			}
			out = append(out, line[i+1:i+j])
			i += j + 1
		default:
			j := strings.IndexByte(line[i:], ' ')
			if j < 0 {
				j = len(line) - i
			}
			out = append(out, line[i:i+j])
			i += j
		}
		if len(out) > 32 {
			return nil
		}
	}
	return out
}

// parseTraefikCLF reads one line of Traefik's common log format, as its
// documentation gives it:
//
//	<remote_IP_address> - <client_user_name_if_available> [<timestamp>]
//	"<request_method> <request_path> <request_protocol>" <HTTP_status> <content-length>
//	"<request_referrer>" "<request_user_agent>" <number_of_requests_received_since_Traefik_started>
//	"<Traefik_router_name>" "<Traefik_server_URL>" <request_duration_in_ms>ms
//
// The status is the downstream status. The timestamp is the common log
// format's 02/Jan/2006:15:04:05 -0700.
func parseTraefikCLF(line string) (accessLine, bool) {
	f := clfFields(strings.TrimSpace(line))
	if len(f) < 7 {
		return accessLine{}, false
	}
	client := f[0]
	if _, err := netip.ParseAddr(client); err != nil {
		return accessLine{}, false
	}
	at, err := time.Parse("02/Jan/2006:15:04:05 -0700", f[3])
	if err != nil {
		return accessLine{}, false
	}
	req := strings.Fields(f[4])
	if len(req) < 2 {
		return accessLine{}, false
	}
	status, err := strconv.Atoi(f[5])
	if err != nil || status < 100 || status > 999 {
		return accessLine{}, false
	}
	a := accessLine{At: at.UTC(), Client: client, Method: req[0], Path: req[1], Status: status}
	if n, err := strconv.ParseInt(f[6], 10, 64); err == nil && n > 0 {
		a.Bytes = n
	}
	if len(f) > 7 && f[7] != "-" {
		a.Referrer = f[7]
	}
	if len(f) > 8 && f[8] != "-" {
		a.UserAgent = f[8]
	}
	if len(f) > 10 && f[10] != "-" {
		a.Router = f[10]
	}
	if len(f) > 12 {
		if n, err := strconv.ParseInt(strings.TrimSuffix(f[12], "ms"), 10, 64); err == nil && n >= 0 {
			a.DurationMs = n
		}
	}
	return a, true
}

// parseAccessLine reads a JSON or CLF line and says which it was.
func parseAccessLine(line string) (accessLine, string, bool) {
	if a, ok := parseTraefikJSON(line); ok {
		return a, "json", true
	}
	if a, ok := parseTraefikCLF(line); ok {
		return a, "clf", true
	}
	return accessLine{}, "", false
}

// cleanPath keeps a request path without its query string (which can carry
// tokens or personal data), at most 200 bytes.
func cleanPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	if len(p) > 200 {
		p = p[:200]
	}
	return p
}

// refusedKind is the kind of a refused request, or "".
func refusedKind(status int) string {
	switch status {
	case 401:
		return agentprotocol.ProxyAuthFailed
	case 403:
		return agentprotocol.ProxyDenied
	case 429:
		return agentprotocol.ProxyRateLimited
	}
	return ""
}

// proxyAgg aggregates access lines into per-minute counts, top keys and
// refused requests.
type proxyAgg struct {
	minutes map[[2]string]*agentprotocol.ProxyMinute
	top     map[[2]string]map[string]int
	refused []agentprotocol.ProxyRequest
	lines   int
	// pages collects page views instead, when set.
	pages *proxyPages
}

func newProxyAgg() *proxyAgg {
	return &proxyAgg{minutes: map[[2]string]*agentprotocol.ProxyMinute{}, top: map[[2]string]map[string]int{}}
}

func (g *proxyAgg) add(a accessLine, now time.Time) {
	g.lines++
	if a.At.IsZero() {
		a.At = now
	}
	if g.pages != nil {
		g.pages.add(a)
		return
	}
	minute := a.At.UTC().Truncate(time.Minute)
	mk := minute.Format(time.RFC3339)
	router := clipText(a.Router, 200)
	m := g.minutes[[2]string{mk, router}]
	if m == nil {
		m = &agentprotocol.ProxyMinute{Minute: minute, Router: router}
		g.minutes[[2]string{mk, router}] = m
	}
	m.Requests++
	switch {
	case a.Status >= 500:
		m.S5xx++
	case a.Status >= 400:
		m.S4xx++
	case a.Status >= 300:
		m.S3xx++
	case a.Status >= 200:
		m.S2xx++
	}
	m.Bytes += a.Bytes
	m.DurationMs += a.DurationMs
	path := cleanPath(a.Path)
	kind := refusedKind(a.Status)
	switch kind {
	case agentprotocol.ProxyDenied:
		m.Denied++
	case agentprotocol.ProxyAuthFailed:
		m.AuthFailed++
	case agentprotocol.ProxyRateLimited:
		m.RateLimited++
	}
	count := func(k, key string) {
		if key == "" {
			return
		}
		t := g.top[[2]string{mk, k}]
		if t == nil {
			t = map[string]int{}
			g.top[[2]string{mk, k}] = t
		}
		// Bound memory: past 2,000 distinct keys a minute, only keys
		// already counted grow.
		if _, ok := t[key]; ok || len(t) < 2000 {
			t[key]++
		}
	}
	count("path", path)
	count("agent", clipText(a.UserAgent, 200))
	if kind != "" {
		count("client", a.Client)
		g.refused = append(g.refused, agentprotocol.ProxyRequest{At: a.At.UTC(), Kind: kind, Client: a.Client, Host: clipText(a.Host, 200), Method: clipText(a.Method, 16),
			Path: path, Status: a.Status, Router: router, UserAgent: clipText(a.UserAgent, 200)})
	}
}

// result fills a ProxyLog's counts, keeping at most max refused requests,
// evenly spread.
func (g *proxyAgg) result(res *agentprotocol.ProxyLog, max int) {
	res.Minutes = make([]agentprotocol.ProxyMinute, 0, len(g.minutes))
	for _, m := range g.minutes {
		res.Minutes = append(res.Minutes, *m)
	}
	sort.Slice(res.Minutes, func(i, j int) bool {
		if !res.Minutes[i].Minute.Equal(res.Minutes[j].Minute) {
			return res.Minutes[i].Minute.Before(res.Minutes[j].Minute)
		}
		return res.Minutes[i].Router < res.Minutes[j].Router
	})
	res.Top = []agentprotocol.ProxyTop{}
	keys := make([][2]string, 0, len(g.top))
	for k := range g.top {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i][0]+keys[i][1] < keys[j][0]+keys[j][1] })
	for _, k := range keys {
		minute, _ := time.Parse(time.RFC3339, k[0])
		type kv struct {
			k string
			n int
		}
		var list []kv
		for key, n := range g.top[k] {
			list = append(list, kv{key, n})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].n != list[j].n {
				return list[i].n > list[j].n
			}
			return list[i].k < list[j].k
		})
		if len(list) > agentprotocol.MaxProxyTop {
			list = list[:agentprotocol.MaxProxyTop]
		}
		for _, e := range list {
			res.Top = append(res.Top, agentprotocol.ProxyTop{Minute: minute, Kind: k[1], Key: e.k, Count: e.n})
		}
	}
	res.Lines += g.lines
	res.Events = []agentprotocol.ProxyRequest{}
	if g.pages != nil {
		res.Pages, res.Dropped = g.pages.list, g.pages.dropped
		if g.pages.nameless > 0 && g.pages.nameless == g.lines {
			res.Message = "The access log does not say which host was asked for; use Traefik's JSON format"
		}
		return
	}
	if len(g.refused) <= max {
		res.Events = append(res.Events, g.refused...)
		return
	}
	step := float64(len(g.refused)) / float64(max)
	for i := 0; i < max; i++ {
		res.Events = append(res.Events, g.refused[int(float64(i)*step)])
	}
	res.Dropped = len(g.refused) - max
}
