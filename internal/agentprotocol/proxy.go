package agentprotocol

import "time"

// ProxyLogTask reads a reverse proxy's access log on a server, read-only:
// Traefik's, which Pangolin also runs. The agent reads new lines since the
// cursor Core sends, from the file Core names (checked by
// ValidProxyLogPath) or one of the usual files, else from the standard
// output of a running container whose image is Traefik. It returns
// per-minute counts, the most frequent paths, user agents and clients, and
// the requests that were refused (body ProxyLogRequest, answer ProxyLog).
// Nothing in the request becomes part of a command. Agents that predate it
// answer "Unknown agent operation" and Core says to upgrade.
const ProxyLogTask = "proxy-log"

// ProxyLogRequest is the body of a ProxyLogTask.
type ProxyLogRequest struct {
	// Cursor is what the last answer returned; empty the first time, when
	// the agent starts at the end of the log and reads nothing old.
	Cursor string `json:"cursor,omitempty"`
	// Path is an access log file on the host chosen by an administrator,
	// or empty to look in the usual places.
	Path string `json:"path,omitempty"`
	// MaxEvents caps the refused requests one answer carries; more are
	// counted in Dropped.
	MaxEvents int `json:"maxEvents,omitempty"`
	// Hosts asks for page views of these domains and the names below them
	// (Web Analytics) instead of counts: the answer has Pages, and neither
	// Minutes, Top nor Events. Query names the query parameters that stay
	// with a page's path; all others are left out on the server.
	Hosts []string `json:"hosts,omitempty"`
	Query []string `json:"query,omitempty"`
}

// MaxProxyPages is the most page views one answer carries.
const MaxProxyPages = 10_000

// ProxyPage is a page a visitor was served. Signal is set when the log
// keeps the headers and the browser sent Do Not Track or Global Privacy
// Control.
type ProxyPage struct {
	At        time.Time `json:"at"`
	Client    string    `json:"client"`
	Host      string    `json:"host"`
	Path      string    `json:"path"`
	Referrer  string    `json:"referrer,omitempty"`
	UserAgent string    `json:"userAgent,omitempty"`
	Signal    bool      `json:"signal,omitempty"`
}

// Proxy log states.
const (
	ProxyOK          = "ok"
	ProxyNotFound    = "not_found"
	ProxyUnavailable = "unavailable"
	ProxyError       = "error"
)

// Refused request kinds, from the response status.
const (
	ProxyDenied      = "denied"       // 403
	ProxyAuthFailed  = "auth_failed"  // 401
	ProxyRateLimited = "rate_limited" // 429
)

// ProxyLog answers a ProxyLogTask.
type ProxyLog struct {
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
	// Source says where the lines came from: "file:<path>" or
	// "container:<name>".
	Source string `json:"source,omitempty"`
	// Format is json or clf (Traefik's common log format).
	Format string `json:"format,omitempty"`
	// Pangolin is set when a Pangolin container runs on the server, so its
	// proxy's lines are Pangolin's.
	Pangolin bool           `json:"pangolin,omitempty"`
	Cursor   string         `json:"cursor,omitempty"`
	Minutes  []ProxyMinute  `json:"minutes"`
	Top      []ProxyTop     `json:"top"`
	Events   []ProxyRequest `json:"events"`
	// Pages answers a request that names Hosts; nil from an agent that
	// predates it.
	Pages []ProxyPage `json:"pages"`
	// Lines is how many access log lines were read; Unparsed how many of
	// them were not access log lines.
	Lines    int `json:"lines"`
	Unparsed int `json:"unparsed,omitempty"`
	// Dropped counts refused requests left out because of MaxEvents.
	Dropped    int       `json:"dropped,omitempty"`
	CheckedAt  time.Time `json:"checkedAt"`
	TookMillis int64     `json:"tookMillis"`
}

// ProxyMinute counts one router's requests in one minute.
type ProxyMinute struct {
	Minute      time.Time `json:"minute"`
	Router      string    `json:"router"`
	Requests    int       `json:"requests"`
	S2xx        int       `json:"s2xx"`
	S3xx        int       `json:"s3xx"`
	S4xx        int       `json:"s4xx"`
	S5xx        int       `json:"s5xx"`
	Denied      int       `json:"denied"`
	AuthFailed  int       `json:"authFailed"`
	RateLimited int       `json:"rateLimited"`
	Bytes       int64     `json:"bytes"`
	DurationMs  int64     `json:"durationMs"`
}

// ProxyTop is how often a path, user agent or (for refused requests) a
// client address was seen in a minute; at most MaxProxyTop per kind and
// minute.
type ProxyTop struct {
	Minute time.Time `json:"minute"`
	Kind   string    `json:"kind"`
	Key    string    `json:"key"`
	Count  int       `json:"count"`
}

// MaxProxyTop is the most keys per kind and minute.
const MaxProxyTop = 10

// ProxyRequest is a refused request (401, 403 or 429).
type ProxyRequest struct {
	At        time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Client    string    `json:"client"`
	Host      string    `json:"host,omitempty"`
	Method    string    `json:"method,omitempty"`
	Path      string    `json:"path,omitempty"`
	Status    int       `json:"status"`
	Router    string    `json:"router,omitempty"`
	UserAgent string    `json:"userAgent,omitempty"`
}

// ValidProxyLogPath reports whether p may name an access log: an absolute,
// clean path of letters, digits and ._-/ below /var/log, /opt or /srv,
// ending in .log or .json, at most 200 bytes. Core and the agent both
// check it.
func ValidProxyLogPath(p string) bool {
	if p == "" || len(p) > 200 || p[0] != '/' {
		return false
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == '/') {
			return false
		}
	}
	prev := byte(0)
	for i := 0; i < len(p); i++ {
		if p[i] == '/' && prev == '/' {
			return false
		}
		prev = p[i]
	}
	for _, seg := range splitPath(p) {
		if seg == "." || seg == ".." || seg == "" {
			return false
		}
	}
	ok := false
	for _, base := range []string{"/var/log/", "/opt/", "/srv/"} {
		if len(p) > len(base) && p[:len(base)] == base {
			ok = true
		}
	}
	if !ok {
		return false
	}
	return hasSuffix(p, ".log") || hasSuffix(p, ".json")
}

func splitPath(p string) []string {
	var out []string
	start := 1
	for i := 1; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' {
			out = append(out, p[start:i])
			start = i + 1
		}
	}
	return out
}

func hasSuffix(s, suf string) bool { return len(s) > len(suf) && s[len(s)-len(suf):] == suf }
