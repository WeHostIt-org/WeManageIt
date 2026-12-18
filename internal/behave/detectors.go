package behave

import (
	"fmt"
	"math"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Detector describes one technique: what it looks for, in words, what else
// could explain a finding, what it cannot see and how noisy it is.
type Detector struct {
	Name      string   `json:"name"`
	Title     string   `json:"title"`
	Technique string   `json:"technique"`
	Kind      string   `json:"kind"`
	Severity  string   `json:"severity"`
	Explain   string   `json:"explain"`
	Hints     []string `json:"hints"`
	CannotSee string   `json:"cannotSee"`
	// Noise is the expected false-positive level: low, medium or high.
	Noise string `json:"noise"`
	// OptIn detectors are off unless turned on for a host group.
	OptIn bool `json:"optIn"`
	// Volume detectors rest on timing or volume alone: their findings are
	// medium at most unless corroborated.
	Volume bool `json:"volume"`
	// Baseline detectors need a learned baseline.
	Baseline bool `json:"baseline"`

	events func(Input) int
	run    func(*run, Input)
}

func flows(in Input) int  { return len(in.Flows) }
func dnsN(in Input) int   { return len(in.DNS) }
func auths(in Input) int  { return len(in.Auth) }
func certs(in Input) int  { return len(in.Certs) }
func clouds(in Input) int { return len(in.Cloud) }
func syslg(in Input) int  { return len(in.Syslog) }
func blocked(in Input) int {
	n := 0
	for _, d := range in.DNS {
		if d.Blocked {
			n++
		}
	}
	return n
}

// Detectors are every detector, in the order they run and are listed.
var Detectors = []Detector{
	{Name: "beaconing", Title: "Beaconing", Technique: "Regular connection intervals", Kind: KindFlow, Severity: Medium, Volume: true, Noise: "medium",
		Explain:   "One source connected to the same destination and port at regular intervals with little jitter, as malware calling home does.",
		Hints:     []string{"Monitoring, backups, update checks and time sync also run on timers", "A destination many Servers reached during the baseline is left out as shared software"},
		CannotSee: "Traffic inside encrypted tunnels, connections WeManageIt does not collect, and beacons with heavy random jitter.",
		events:    flows, run: detectBeaconing},
	{Name: "dns-dga", Title: "Algorithmic domain names", Technique: "High-entropy or generated names", Kind: KindDNS, Severity: Medium, Noise: "medium",
		Explain:   "A client looked up several names that look machine-generated: long, random-looking labels with few vowels and many digits.",
		Hints:     []string{"Content delivery networks and cloud storage use random-looking names", "Exclude domains your software is known to use"},
		CannotSee: "Lookups over DNS over HTTPS or TLS, and lookups by resolvers WeManageIt does not read.",
		events:    dnsN, run: detectDGA},
	{Name: "dns-nxdomain", Title: "Burst of failed lookups", Technique: "NXDOMAIN burst", Kind: KindDNS, Severity: Medium, Volume: true, Noise: "low",
		Explain:   "A client had many lookups for names that do not exist, as generated-domain malware does while it searches for a live server.",
		Hints:     []string{"A typo in a configuration or a broken search domain fails over and over"},
		CannotSee: "Lookups the resolver answered from cache without logging.",
		events:    dnsN, run: detectNXDomain},
	{Name: "dns-tunnel", Title: "DNS tunnelling", Technique: "Long labels and many subdomains", Kind: KindDNS, Severity: Medium, Volume: true, Noise: "medium",
		Explain:   "A client sent many lookups with long, unique subdomains under one domain, as data carried inside DNS looks.",
		Hints:     []string{"Some security and telemetry products encode data in lookups on purpose"},
		CannotSee: "Tunnels over DNS over HTTPS, and tunnels kept below the thresholds.",
		events:    dnsN, run: detectTunnel},
	{Name: "dns-rare-tld", Title: "Rare top-level domain", Technique: "Uncommon TLD", Kind: KindDNS, Severity: Low, OptIn: true, Noise: "high",
		Explain:   "A single client looked up a name under an uncommon top-level domain no other client used.",
		Hints:     []string{"Many legitimate sites use newer top-level domains"},
		CannotSee: "Whether the site itself is harmful.",
		events:    dnsN, run: detectRareTLD},
	{Name: "dns-blocked", Title: "Blocked DNS activity", Technique: "Repeated blocked lookups", Kind: KindDNS, Severity: Medium, Volume: true, Noise: "low",
		Explain:   "A client kept looking up names a DNS filter blocks, which can mean software that keeps trying to reach a blocked server.",
		Hints:     []string{"Advertising and telemetry in ordinary apps is blocked over and over"},
		CannotSee: "Anything without a DNS filter's logs (such as Pi-hole or AdGuard Home).",
		events:    blocked, run: detectBlocked},
	{Name: "scanning", Title: "Scanning", Technique: "One source, many ports or hosts", Kind: KindFlow, Severity: Medium, Volume: true, Noise: "low",
		Explain:   "One source touched many ports on a host, or the same port on many hosts, as a scan does.",
		Hints:     []string{"Monitoring and inventory tools scan on purpose", "Exclude your own scanners"},
		CannotSee: "Slow scans spread over longer than the window.",
		events:    flows, run: detectScanning},
	{Name: "exfiltration", Title: "Unusual outbound volume", Technique: "Outbound volume above baseline", Kind: KindFlow, Severity: Medium, Volume: true, Baseline: true, Noise: "medium",
		Explain:   "A host sent far more data out than it usually does, compared with its own baseline.",
		Hints:     []string{"Backups, replication and large uploads also send a lot", "A new job can change what is normal"},
		CannotSee: "Data sent slowly enough to stay within the baseline, or through a service WeManageIt does not see.",
		events:    flows, run: detectExfil},
	{Name: "auth-fail-success", Title: "Success after failures", Technique: "Failures then success", Kind: KindAuth, Severity: Medium, Noise: "low",
		Explain:   "A source failed to sign in several times and then succeeded, as a guessed password does.",
		Hints:     []string{"People mistype passwords, and password managers retry"},
		CannotSee: "Sign-ins through services that do not log the source address.",
		events:    auths, run: detectFailSuccess},
	{Name: "auth-spray", Title: "Password spraying", Technique: "Failures across many accounts", Kind: KindAuth, Severity: Medium, Noise: "low",
		Explain:   "One source failed to sign in to many different accounts, as password spraying does.",
		Hints:     []string{"A shared address (NAT or a proxy) can carry many people"},
		CannotSee: "Failures that do not name the account; WeManageIt's own failed sign-ins do not.",
		events:    auths, run: detectSpray},
	{Name: "auth-new-source", Title: "Sign-in from a new source", Technique: "New source for an account", Kind: KindAuth, Severity: Low, OptIn: true, Baseline: true, Noise: "high",
		Explain:   "An account signed in from an address it had not used during the baseline.",
		Hints:     []string{"Travel, a new network or a changed address explain most of these"},
		CannotSee: "Accounts with fewer sign-ins than the baseline needs.",
		events:    auths, run: detectNewSource},
	{Name: "tls-odd-cert", Title: "Odd TLS certificate", Technique: "Self-signed, short-lived or odd certificate", Kind: KindTLS, Severity: Low, Noise: "medium",
		Explain:   "A server presented a certificate that is self-signed, valid for very short or very long, expired, or without a subject.",
		Hints:     []string{"Internal services and test servers often use self-signed certificates"},
		CannotSee: "Certificates in TLS 1.3 handshakes, which are encrypted; it needs certificate logs such as Zeek's.",
		events:    certs, run: detectCerts},
	{Name: "cloud-audit", Title: "Cloud audit event", Technique: "Sensitive cloud actions", Kind: KindCloud, Severity: Medium, Noise: "low",
		Explain:   "A cloud account used the root user, signed in without MFA, turned off logging or changed access policies, or was denied many times.",
		Hints:     []string{"Planned administration looks the same; check it was expected"},
		CannotSee: "Accounts whose audit logs are not imported.",
		events:    clouds, run: detectCloud},
	{Name: "syslog-crash", Title: "Repeated service crashes", Technique: "Crash patterns", Kind: KindSyslog, Severity: Low, Volume: true, Noise: "medium",
		Explain:   "A program crashed repeatedly (segmentation faults, core dumps or killed services), which can follow exploitation attempts.",
		Hints:     []string{"Bugs and memory pressure also crash programs"},
		CannotSee: "Crashes not written to syslog or the journal.",
		events:    syslg, run: detectCrashes},
	{Name: "syslog-privilege", Title: "Repeated privilege use", Technique: "sudo and su patterns", Kind: KindSyslog, Severity: Low, Volume: true, OptIn: true, Noise: "medium",
		Explain:   "An account used sudo or su many times, or failed to, in the window.",
		Hints:     []string{"Administrators and automation use sudo all day"},
		CannotSee: "Privilege use that does not go through sudo or su.",
		events:    syslg, run: detectPrivilege},
}

// byName is filled in init: the detectors refer to it through run.add.
var byName = map[string]Detector{}

func init() {
	for _, d := range Detectors {
		byName[d.Name] = d
	}
}

// Lookup returns a detector's description.
func Lookup(name string) (Detector, bool) {
	d, ok := byName[name]
	return d, ok
}

// Thresholds, documented in docs/SECURITY-BEHAVIOUR.md.
const (
	beaconMinEvents  = 8
	beaconMinSpan    = time.Hour
	beaconMaxCV      = 0.15
	beaconMinGap     = 30 * time.Second
	beaconPopular    = 3
	dgaMinLabel      = 12
	dgaMinEntropy    = 3.4
	dgaMinNames      = 3
	nxMin            = 20
	nxRatio          = 0.5
	tunnelMinNames   = 50
	tunnelMinLabel   = 30
	blockedMin       = 10
	scanMinPorts     = 20
	scanMinHosts     = 20
	exfilMinBytes    = 50 << 20
	exfilFactor      = 3.0
	failsBefore      = 5
	sprayMinAccounts = 5
	cloudDeniedMin   = 10
	crashMin         = 3
	privilegeMin     = 20
	privilegeFailMin = 3
	maxNameLen       = 253
)

// beaconing: per (host, source, destination, port), the intervals between
// connections; a low coefficient of variation is a timer.
func detectBeaconing(r *run, in Input) {
	type key struct {
		host, src, dst string
		port           int
	}
	times := map[key][]time.Time{}
	for _, f := range in.Flows {
		if f.Dst == "" || f.Port == 123 || f.Port == 53 || r.cfg.excludedAddr(f.Dst) || r.cfg.excludedHost(f.Host) {
			continue
		}
		k := key{f.Host, f.Src, f.Dst, f.Port}
		t, ok := times[k]
		if !ok && len(times) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		if len(t) >= r.lim.MaxPerKey {
			r.truncated = true
			continue
		}
		times[k] = append(t, f.At)
	}
	keys := make([]key, 0, len(times))
	for k := range times {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	for _, k := range keys {
		ts := times[k]
		// Shared software is judged on the baseline: a destination many
		// hosts reached before the window. Many hosts reaching it only in
		// the window could be the same malware everywhere.
		if len(ts) < beaconMinEvents || r.base.Reach[k.dst] >= beaconPopular {
			continue
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i].Before(ts[j]) })
		if ts[len(ts)-1].Sub(ts[0]) < beaconMinSpan {
			continue
		}
		var gaps []float64
		for i := 1; i < len(ts); i++ {
			if g := ts[i].Sub(ts[i-1]); g > 0 {
				gaps = append(gaps, g.Seconds())
			}
		}
		if len(gaps) < beaconMinEvents-1 {
			continue
		}
		m, sd := meanStd(gaps)
		if m < beaconMinGap.Seconds() || m == 0 {
			continue
		}
		cv := sd / m
		if cv > beaconMaxCV {
			continue
		}
		var evs []Evidence
		for i, t := range ts {
			if i >= r.lim.MaxEvidence {
				break
			}
			evs = append(evs, ev(t, KindFlow, "source", k.src, "destination", k.dst, "port", strconv.Itoa(k.port)))
		}
		subject := k.src
		if subject == "" {
			subject = k.host
		}
		r.add(Finding{Detector: "beaconing", Host: k.host, Subject: subject, Peer: k.dst, Detail: "port " + strconv.Itoa(k.port), Score: 1 - cv, From: ts[0], To: ts[len(ts)-1], Count: len(ts), Evidence: evs,
			Summary: fmt.Sprintf("%d connections on port %d about every %s (jitter %.0f%%)", len(ts), k.port, (time.Duration(median(gaps)) * time.Second).Round(time.Second), cv*100)})
	}
}

// entropy is a string's Shannon entropy in bits a character.
func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	var h float64
	for _, c := range counts {
		p := float64(c) / float64(n)
		h -= p * math.Log2(p)
	}
	return h
}

// splitName returns a lower-case name's labels and its registrable domain
// (two labels, three under a short country code second level).
func splitName(name string) (labels []string, base string) {
	name = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
	if name == "" || len(name) > maxNameLen {
		return nil, ""
	}
	labels = strings.Split(name, ".")
	if len(labels) < 2 {
		return labels, name
	}
	n := 2
	if len(labels) >= 3 && len(labels[len(labels)-1]) == 2 {
		switch labels[len(labels)-2] {
		case "co", "com", "net", "org", "gov", "ac", "edu":
			n = 3
		}
	}
	return labels, strings.Join(labels[len(labels)-n:], ".")
}

// generated reports whether a label looks machine-generated: long, high
// entropy, and few vowels or many digits.
func generated(label string) (bool, float64) {
	if len(label) < dgaMinLabel {
		return false, 0
	}
	h := entropy(label)
	if h < dgaMinEntropy {
		return false, h
	}
	var vowels, digits, letters int
	for _, c := range label {
		switch {
		case strings.ContainsRune("aeiou", c):
			vowels++
			letters++
		case c >= 'a' && c <= 'z':
			letters++
		case c >= '0' && c <= '9':
			digits++
		}
	}
	if letters == 0 {
		return digits >= dgaMinLabel, h
	}
	return float64(vowels)/float64(letters) < 0.3 || float64(digits)/float64(len(label)) > 0.25, h
}

func (r *run) dnsUsable(d DNS) bool {
	return d.Name != "" && len(d.Name) <= maxNameLen && !r.cfg.excludedDomain(d.Name) && !r.cfg.excludedAddr(d.Client) && !r.cfg.excludedHost(d.Host)
}

func client(d DNS) string {
	if d.Client != "" {
		return d.Client
	}
	return d.Host
}

func detectDGA(r *run, in Input) {
	perClient := map[string][]Evidence{}
	scores := map[string][]float64{}
	baseClients := newCounter(r.lim)
	type hit struct {
		c, base string
		e       Evidence
		h       float64
		host    string
	}
	var hits []hit
	for _, d := range in.DNS {
		if !r.dnsUsable(d) {
			continue
		}
		labels, base := splitName(d.Name)
		if len(labels) < 2 {
			continue
		}
		baseClients.add(base, client(d))
		// The registrable label is the one a generated domain is made of:
		// random subdomains under a fixed name (CDNs, storage) are not.
		left := labels[len(labels)-strings.Count(base, ".")-1]
		if ok, h := generated(left); ok {
			if len(hits) >= r.lim.MaxKeys {
				r.truncated = true
				continue
			}
			hits = append(hits, hit{client(d), base, ev(d.At, KindDNS, "client", client(d), "name", d.Name, "rcode", d.RCode), h, d.Host})
		}
	}
	hosts := map[string]string{}
	for _, h := range hits {
		if len(baseClients.sets[h.base]) >= beaconPopular {
			continue
		}
		if len(perClient[h.c]) < r.lim.MaxEvidence {
			perClient[h.c] = append(perClient[h.c], h.e)
		}
		scores[h.c] = append(scores[h.c], h.h)
		hosts[h.c] = h.host
	}
	for _, c := range sortedKeys(scores) {
		if len(scores[c]) < dgaMinNames {
			continue
		}
		evs := perClient[c]
		r.add(Finding{Detector: "dns-dga", Host: hosts[c], Subject: c, Score: median(scores[c]), Count: len(scores[c]), Evidence: evs,
			From: evs[0].At, To: evs[len(evs)-1].At, Summary: fmt.Sprintf("%d generated-looking names, such as %s", len(scores[c]), evs[0].Fields["name"])})
	}
}

func detectNXDomain(r *run, in Input) {
	total, nx := map[string]int{}, map[string]int{}
	evs := map[string][]Evidence{}
	hosts := map[string]string{}
	for _, d := range in.DNS {
		if !r.dnsUsable(d) {
			continue
		}
		c := client(d)
		if _, ok := total[c]; !ok && len(total) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		total[c]++
		hosts[c] = d.Host
		if strings.EqualFold(d.RCode, "NXDOMAIN") {
			nx[c]++
			if len(evs[c]) < r.lim.MaxEvidence {
				evs[c] = append(evs[c], ev(d.At, KindDNS, "client", c, "name", d.Name, "rcode", "NXDOMAIN"))
			}
		}
	}
	for _, c := range sortedKeys(nx) {
		if nx[c] < nxMin || float64(nx[c])/float64(total[c]) < nxRatio {
			continue
		}
		e := evs[c]
		r.add(Finding{Detector: "dns-nxdomain", Host: hosts[c], Subject: c, Score: float64(nx[c]) / float64(total[c]), Count: nx[c], Evidence: e,
			From: e[0].At, To: e[len(e)-1].At, Summary: fmt.Sprintf("%d of %d lookups failed with NXDOMAIN", nx[c], total[c])})
	}
}

func detectTunnel(r *run, in Input) {
	subs := newCounter(r.lim)
	longest := map[string]int{}
	evs := map[string][]Evidence{}
	hosts := map[string]string{}
	for _, d := range in.DNS {
		if !r.dnsUsable(d) {
			continue
		}
		labels, base := splitName(d.Name)
		if base == "" || len(labels) <= strings.Count(base, ".")+1 {
			continue
		}
		sub := strings.Join(labels[:len(labels)-strings.Count(base, ".")-1], ".")
		k := client(d) + "|" + base
		subs.add(k, sub)
		hosts[k] = d.Host
		for _, l := range labels {
			longest[k] = max(longest[k], len(l))
		}
		if len(evs[k]) < r.lim.MaxEvidence && len(sub) >= tunnelMinLabel {
			evs[k] = append(evs[k], ev(d.At, KindDNS, "client", client(d), "name", d.Name))
		}
	}
	r.truncated = r.truncated || subs.truncated
	for _, k := range sortedKeys(subs.sets) {
		n := len(subs.sets[k])
		if n < tunnelMinNames || longest[k] < tunnelMinLabel || len(evs[k]) == 0 {
			continue
		}
		c, base, _ := strings.Cut(k, "|")
		e := evs[k]
		r.add(Finding{Detector: "dns-tunnel", Host: hosts[k], Subject: c, Peer: base, Score: float64(n), Count: n, Evidence: e, From: e[0].At, To: e[len(e)-1].At,
			Summary: fmt.Sprintf("%d unique subdomains of %s, labels up to %d characters", n, base, longest[k])})
	}
}

// commonTLDs are top-level domains not treated as rare.
var commonTLDs = map[string]bool{"com": true, "net": true, "org": true, "io": true, "dev": true, "app": true, "edu": true, "gov": true, "mil": true, "int": true,
	"arpa": true, "local": true, "lan": true, "home": true, "internal": true, "cloud": true, "ai": true, "co": true, "me": true, "info": true, "biz": true,
	"eu": true, "uk": true, "de": true, "nl": true, "fr": true, "be": true, "ca": true, "us": true, "au": true, "jp": true, "ch": true, "se": true,
	"no": true, "dk": true, "fi": true, "es": true, "it": true, "pl": true, "at": true, "ie": true, "nz": true, "in": true, "br": true, "test": true,
	"example": true, "invalid": true, "localhost": true}

func detectRareTLD(r *run, in Input) {
	clients := newCounter(r.lim)
	first := map[string]DNS{}
	for _, d := range in.DNS {
		if !r.dnsUsable(d) {
			continue
		}
		labels, _ := splitName(d.Name)
		if len(labels) < 2 {
			continue
		}
		tld := labels[len(labels)-1]
		if commonTLDs[tld] {
			continue
		}
		clients.add(tld, client(d))
		if _, ok := first[tld]; !ok {
			first[tld] = d
		}
	}
	for _, tld := range sortedKeys(clients.sets) {
		if len(clients.sets[tld]) != 1 {
			continue
		}
		d := first[tld]
		r.add(Finding{Detector: "dns-rare-tld", Host: d.Host, Subject: client(d), Peer: "." + tld, Score: 1, Count: 1, From: d.At, To: d.At,
			Evidence: []Evidence{ev(d.At, KindDNS, "client", client(d), "name", d.Name)}, Summary: "Only this client looked up a name under ." + tld})
	}
}

func detectBlocked(r *run, in Input) {
	count := map[string]int{}
	names := newCounter(r.lim)
	evs := map[string][]Evidence{}
	hosts := map[string]string{}
	for _, d := range in.DNS {
		if !d.Blocked || !r.dnsUsable(d) {
			continue
		}
		c := client(d)
		if _, ok := count[c]; !ok && len(count) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		count[c]++
		hosts[c] = d.Host
		names.add(c, strings.ToLower(d.Name))
		if len(evs[c]) < r.lim.MaxEvidence {
			evs[c] = append(evs[c], ev(d.At, KindDNS, "client", c, "name", d.Name, "result", "blocked"))
		}
	}
	for _, c := range sortedKeys(count) {
		if count[c] < blockedMin {
			continue
		}
		e := evs[c]
		r.add(Finding{Detector: "dns-blocked", Host: hosts[c], Subject: c, Score: float64(count[c]), Count: count[c], Evidence: e, From: e[0].At, To: e[len(e)-1].At,
			Summary: fmt.Sprintf("%d blocked lookups of %d names", count[c], len(names.sets[c]))})
	}
}

func detectScanning(r *run, in Input) {
	ports := newCounter(r.lim) // src|dst -> ports
	hostsOn := newCounter(r.lim)
	first := map[string]Flow{}
	var evs = map[string][]Evidence{}
	for _, f := range in.Flows {
		if f.Src == "" || f.Dst == "" || r.cfg.excludedAddr(f.Src) || r.cfg.excludedHost(f.Host) {
			continue
		}
		pk, hk := f.Src+"|"+f.Dst, f.Src+"|"+strconv.Itoa(f.Port)
		ports.add(pk, strconv.Itoa(f.Port))
		hostsOn.add(hk, f.Dst)
		for _, k := range []string{pk, hk} {
			if _, ok := first[k]; !ok {
				first[k] = f
			}
			if len(evs[k]) < r.lim.MaxEvidence {
				evs[k] = append(evs[k], ev(f.At, KindFlow, "source", f.Src, "destination", f.Dst, "port", strconv.Itoa(f.Port)))
			}
		}
	}
	r.truncated = r.truncated || ports.truncated || hostsOn.truncated
	reported := map[string]bool{}
	for _, k := range sortedKeys(ports.sets) {
		if n := len(ports.sets[k]); n >= scanMinPorts {
			src, dst, _ := strings.Cut(k, "|")
			reported[src] = true
			f := first[k]
			r.add(Finding{Detector: "scanning", Host: f.Host, Subject: src, Peer: dst, Score: float64(n), Count: n, Evidence: evs[k], From: f.At, To: evs[k][len(evs[k])-1].At,
				Summary: fmt.Sprintf("Touched %d ports on one host", n)})
		}
	}
	for _, k := range sortedKeys(hostsOn.sets) {
		if n := len(hostsOn.sets[k]); n >= scanMinHosts {
			src, port, _ := strings.Cut(k, "|")
			f := first[k]
			r.add(Finding{Detector: "scanning", Host: f.Host, Subject: src, Peer: "port " + port, Score: float64(n), Count: n, Evidence: evs[k], From: f.At, To: evs[k][len(evs[k])-1].At,
				Summary: fmt.Sprintf("Touched port %s on %d hosts", port, n)})
		}
	}
}

func detectExfil(r *run, in Input) {
	out := map[string]int64{}
	evs := map[string][]Evidence{}
	for _, f := range in.Flows {
		if f.BytesOut <= 0 || r.cfg.excludedHost(f.Host) || r.cfg.excludedAddr(f.Dst) {
			continue
		}
		if _, ok := out[f.Host]; !ok && len(out) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		out[f.Host] += f.BytesOut
		if len(evs[f.Host]) < r.lim.MaxEvidence && f.BytesOut >= 1<<20 {
			evs[f.Host] = append(evs[f.Host], ev(f.At, KindFlow, "destination", f.Dst, "port", strconv.Itoa(f.Port), "bytes_out", strconv.FormatInt(f.BytesOut, 10)))
		}
	}
	days := r.to.Sub(r.from).Hours() / 24
	if days <= 0 {
		days = 1
	}
	for _, h := range sortedKeys(out) {
		hist := r.base.OutBytes[h]
		if len(hist) < WarmupDays(r.cfg.BaselineDays) {
			continue
		}
		xs := make([]float64, len(hist))
		for i, v := range hist {
			xs[i] = float64(v) * days
		}
		m, sd := meanStd(xs)
		med := median(xs)
		v := float64(out[h])
		if v < exfilMinBytes || v < med*exfilFactor || v < m+4*sd {
			continue
		}
		score := v / math.Max(med, 1)
		// The magnitude (a power of ten of the bytes sent) is part of the
		// key: a verdict on a hundred megabytes does not silence ten
		// gigabytes.
		r.add(Finding{Detector: "exfiltration", Host: h, Subject: h, Detail: "1e" + strconv.Itoa(int(math.Log10(math.Max(v, 1)))), Score: score, Count: len(evs[h]), Evidence: evs[h], From: r.from, To: r.to,
			Summary: fmt.Sprintf("Sent %s out, %.1f times its usual %s", bytesText(v), score, bytesText(med))})
	}
}

func bytesText(v float64) string {
	switch {
	case v >= 1<<30:
		return fmt.Sprintf("%.1f GiB", v/(1<<30))
	case v >= 1<<20:
		return fmt.Sprintf("%.1f MiB", v/(1<<20))
	}
	return fmt.Sprintf("%.0f KiB", v/1024)
}

func (r *run) authUsable(a Auth) bool {
	return a.Source != "" && !r.cfg.excludedAddr(a.Source) && !r.cfg.excludedUser(a.User) && !r.cfg.excludedHost(a.Host)
}

func detectFailSuccess(r *run, in Input) {
	list := append([]Auth(nil), in.Auth...)
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
	fails := map[string][]Auth{}
	done := map[string]bool{}
	for _, a := range list {
		if !r.authUsable(a) {
			continue
		}
		k := a.Host + "|" + a.Source
		if !a.OK {
			if _, ok := fails[k]; !ok && len(fails) >= r.lim.MaxKeys {
				r.truncated = true
				continue
			}
			f := fails[k]
			if len(f) >= r.lim.MaxPerKey {
				f = f[1:]
			}
			fails[k] = append(f, a)
			continue
		}
		var recent []Auth
		for _, f := range fails[k] {
			if a.At.Sub(f.At) <= time.Hour {
				recent = append(recent, f)
			}
		}
		if len(recent) >= failsBefore && !done[k+"|"+a.User] {
			done[k+"|"+a.User] = true
			var evs []Evidence
			for _, f := range recent[max(0, len(recent)-r.lim.MaxEvidence+1):] {
				evs = append(evs, ev(f.At, KindAuth, "source", f.Source, "user", f.User, "result", "failed"))
			}
			evs = append(evs, ev(a.At, KindAuth, "source", a.Source, "user", a.User, "result", "success"))
			r.add(Finding{Detector: "auth-fail-success", Host: a.Host, Subject: a.Source, Peer: a.User, Score: float64(len(recent)), Count: len(recent) + 1, Evidence: evs,
				From: recent[0].At, To: a.At, Summary: fmt.Sprintf("%d failed sign-ins, then a success%s", len(recent), forUser(a.User))})
		}
		delete(fails, k)
	}
}

func forUser(u string) string {
	if u == "" {
		return ""
	}
	return " as " + u
}

func detectSpray(r *run, in Input) {
	users := newCounter(r.lim)
	evs := map[string][]Evidence{}
	hosts := map[string]string{}
	for _, a := range in.Auth {
		if a.OK || a.User == "" || !r.authUsable(a) {
			continue
		}
		users.add(a.Source, strings.ToLower(a.User))
		hosts[a.Source] = a.Host
		if len(evs[a.Source]) < r.lim.MaxEvidence {
			evs[a.Source] = append(evs[a.Source], ev(a.At, KindAuth, "source", a.Source, "user", a.User, "result", "failed"))
		}
	}
	for _, s := range sortedKeys(users.sets) {
		n := len(users.sets[s])
		if n < sprayMinAccounts {
			continue
		}
		e := evs[s]
		r.add(Finding{Detector: "auth-spray", Host: hosts[s], Subject: s, Score: float64(n), Count: n, Evidence: e, From: e[0].At, To: e[len(e)-1].At,
			Summary: fmt.Sprintf("Failed sign-ins to %d accounts from %s", n, s)})
	}
}

func detectNewSource(r *run, in Input) {
	seen := map[string]bool{}
	for _, a := range in.Auth {
		if !a.OK || a.User == "" || !r.authUsable(a) {
			continue
		}
		known := r.base.AuthSources[strings.ToLower(a.User)]
		if len(known) == 0 || known[a.Source] || seen[a.User+"|"+a.Source] {
			continue
		}
		seen[a.User+"|"+a.Source] = true
		r.add(Finding{Detector: "auth-new-source", Host: a.Host, Subject: a.Source, Peer: a.User, Score: 1, Count: 1, From: a.At, To: a.At,
			Evidence: []Evidence{ev(a.At, KindAuth, "source", a.Source, "user", a.User, "result", "success")},
			Summary:  fmt.Sprintf("%s signed in from %s for the first time in the baseline", a.User, a.Source)})
	}
}

func detectCerts(r *run, in Input) {
	seen := map[string]bool{}
	for _, c := range in.Certs {
		if r.cfg.excludedAddr(c.Server) || r.cfg.excludedDomain(c.Name) || r.cfg.excludedHost(c.Host) {
			continue
		}
		var why []string
		if c.Subject == "" {
			why = append(why, "no subject")
		} else if c.Issuer != "" && c.Subject == c.Issuer {
			why = append(why, "self-signed")
		}
		if !c.NotBefore.IsZero() && !c.NotAfter.IsZero() {
			life := c.NotAfter.Sub(c.NotBefore)
			switch {
			case life < 72*time.Hour:
				why = append(why, "valid for under 3 days")
			case life > 10*365*24*time.Hour:
				why = append(why, "valid for over 10 years")
			}
			if c.At.After(c.NotAfter) {
				why = append(why, "expired")
			}
		}
		k := c.Server + "|" + c.Subject
		if len(why) == 0 || seen[k] || len(seen) >= r.lim.MaxKeys {
			continue
		}
		seen[k] = true
		peer := c.Name
		if peer == "" {
			peer = c.Server
		}
		r.add(Finding{Detector: "tls-odd-cert", Host: c.Host, Subject: c.Server, Peer: peer, Score: float64(len(why)), Count: 1, From: c.At, To: c.At,
			Evidence: []Evidence{ev(c.At, KindTLS, "server", c.Server, "name", c.Name, "subject", c.Subject, "issuer", c.Issuer, "not_after", c.NotAfter.UTC().Format(time.RFC3339))},
			Summary:  "Certificate: " + strings.Join(why, ", ")})
	}
}

// sensitiveCloud are actions that turn off logging or open access.
var sensitiveCloud = map[string]string{
	"StopLogging": "turned off audit logging", "DeleteTrail": "deleted an audit trail", "UpdateTrail": "changed an audit trail",
	"PutBucketPolicy": "changed a storage bucket policy", "PutBucketAcl": "changed a storage bucket's access list",
	"CreateAccessKey": "created an access key", "AttachUserPolicy": "attached a policy to a user", "PutUserPolicy": "gave a user a policy",
	"CreateLoginProfile": "gave a user a console password", "DisableKey": "disabled an encryption key", "ScheduleKeyDeletion": "scheduled an encryption key's deletion",
	"DeleteFlowLogs": "deleted flow logs", "AuthorizeSecurityGroupIngress": "opened a security group",
}

func detectCloud(r *run, in Input) {
	denied := map[string][]Cloud{}
	seen := map[string]bool{}
	for _, c := range in.Cloud {
		if r.cfg.excludedUser(c.Actor) || r.cfg.excludedAddr(c.Source) {
			continue
		}
		var why, sev string
		switch {
		case c.Root && c.Error == "":
			why, sev = "the root user was used for "+c.Action, High
		case c.Action == "ConsoleLogin" && c.MFA == "no" && c.Error == "":
			why, sev = "a console sign-in without MFA", Medium
		case sensitiveCloud[c.Action] != "" && c.Error == "":
			why, sev = sensitiveCloud[c.Action], Medium
		}
		if strings.Contains(c.Error, "AccessDenied") || strings.Contains(c.Error, "UnauthorizedOperation") {
			if _, ok := denied[c.Actor]; ok || len(denied) < r.lim.MaxKeys {
				if len(denied[c.Actor]) < r.lim.MaxPerKey {
					denied[c.Actor] = append(denied[c.Actor], c)
				}
			}
		}
		k := c.Actor + "|" + c.Action
		if why == "" || seen[k] {
			continue
		}
		seen[k] = true
		r.add(Finding{Detector: "cloud-audit", Host: c.Account, Subject: c.Actor, Peer: c.Action, Severity: sev, Score: 1, Count: 1, From: c.At, To: c.At,
			Evidence: []Evidence{ev(c.At, KindCloud, "actor", c.Actor, "action", c.Action, "source", c.Source, "mfa", c.MFA)}, Summary: firstUpper(why)})
	}
	for _, a := range sortedKeys(denied) {
		list := denied[a]
		if len(list) < cloudDeniedMin {
			continue
		}
		var evs []Evidence
		for _, c := range list[:min(len(list), r.lim.MaxEvidence)] {
			evs = append(evs, ev(c.At, KindCloud, "actor", c.Actor, "action", c.Action, "error", c.Error))
		}
		r.add(Finding{Detector: "cloud-audit", Host: list[0].Account, Subject: a, Peer: "denied", Severity: Medium, Score: float64(len(list)), Count: len(list), Evidence: evs,
			From: list[0].At, To: list[len(list)-1].At, Summary: fmt.Sprintf("%d actions denied", len(list))})
	}
}

func firstUpper(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// crashMarks are substrings of crash messages (lower case).
var crashMarks = []string{"segfault", "core dumped", "code=dumped", "code=killed, status=11", "general protection fault", "trap invalid opcode", "stack smashing detected"}

func detectCrashes(r *run, in Input) {
	evs := map[string][]Evidence{}
	count := map[string]int{}
	for _, s := range in.Syslog {
		if r.cfg.excludedHost(s.Host) {
			continue
		}
		msg := strings.ToLower(s.Message)
		if len(msg) > 2048 {
			msg = msg[:2048]
		}
		hit := false
		for _, m := range crashMarks {
			if strings.Contains(msg, m) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		k := s.Host + "|" + crashedProgram(s)
		if _, ok := count[k]; !ok && len(count) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		count[k]++
		if len(evs[k]) < r.lim.MaxEvidence {
			evs[k] = append(evs[k], ev(s.At, KindSyslog, "program", s.Program, "message", s.Message))
		}
	}
	for _, k := range sortedKeys(count) {
		if count[k] < crashMin {
			continue
		}
		h, p, _ := strings.Cut(k, "|")
		e := evs[k]
		r.add(Finding{Detector: "syslog-crash", Host: h, Subject: h, Peer: p, Score: float64(count[k]), Count: count[k], Evidence: e, From: e[0].At, To: e[len(e)-1].At,
			Summary: fmt.Sprintf("%s crashed %d times", p, count[k])})
	}
}

// crashedProgram names what crashed: the word before "[pid]:" in a kernel
// segfault line, else the program that logged.
func crashedProgram(s Syslog) string {
	if i := strings.Index(s.Message, "["); i > 0 && (s.Program == "kernel" || s.Program == "") {
		f := strings.Fields(s.Message[:i])
		if len(f) > 0 {
			return Clean(f[len(f)-1], 64)
		}
	}
	if s.Program == "systemd" {
		if u, _, ok := strings.Cut(s.Message, ":"); ok && strings.HasSuffix(u, ".service") {
			return Clean(u, 64)
		}
	}
	return Clean(s.Program, 64)
}

func detectPrivilege(r *run, in Input) {
	uses, fails := map[string]int{}, map[string]int{}
	evs := map[string][]Evidence{}
	for _, s := range in.Syslog {
		if s.Program != "sudo" && s.Program != "su" || r.cfg.excludedHost(s.Host) {
			continue
		}
		msg := s.Message
		if len(msg) > 2048 {
			msg = msg[:2048]
		}
		user := strings.TrimSpace(strings.SplitN(msg, ":", 2)[0])
		if strings.Contains(msg, "pam_unix") {
			if i := strings.Index(msg, " user="); i >= 0 {
				user = strings.Fields(msg[i+6:] + " ")[0]
			} else if i := strings.Index(msg, "logname="); i >= 0 {
				user = strings.Fields(msg[i+8:] + " ")[0]
			}
		}
		if user == "" || strings.ContainsAny(user, " =") || r.cfg.excludedUser(user) {
			continue
		}
		k := s.Host + "|" + s.Program + "|" + Clean(user, 64)
		if _, ok := uses[k]; !ok && len(uses) >= r.lim.MaxKeys {
			r.truncated = true
			continue
		}
		lower := strings.ToLower(msg)
		failed := strings.Contains(lower, "authentication failure") || strings.Contains(lower, "incorrect password") || strings.Contains(lower, "not in sudoers")
		if failed {
			fails[k]++
		} else if strings.Contains(msg, "COMMAND=") || strings.Contains(lower, "session opened") {
			uses[k]++
		} else {
			continue
		}
		if len(evs[k]) < r.lim.MaxEvidence {
			evs[k] = append(evs[k], ev(s.At, KindSyslog, "program", s.Program, "message", s.Message))
		}
	}
	keys := sortedKeys(uses)
	for _, k := range sortedKeys(fails) {
		if _, ok := uses[k]; !ok {
			keys = append(keys, k)
		}
	}
	for _, k := range keys {
		if uses[k] < privilegeMin && fails[k] < privilegeFailMin {
			continue
		}
		h, rest, _ := strings.Cut(k, "|")
		prog, u, _ := strings.Cut(rest, "|")
		e := evs[k]
		r.add(Finding{Detector: "syslog-privilege", Host: h, Subject: u, Peer: prog, Score: float64(uses[k] + 5*fails[k]), Count: uses[k] + fails[k], Evidence: e, From: e[0].At, To: e[len(e)-1].At,
			Summary: fmt.Sprintf("%s used %s %d times and failed %d times", u, prog, uses[k], fails[k])})
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ParseNetworks reads an exclusion list of addresses and ranges.
func ParseNetworks(list []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or range", Clean(s, 60))
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}
