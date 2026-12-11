package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

// The external scan (FW4). It is off until an administrator turns it on
// and chooses a vantage point: a Server whose agent runs with
// -exposure-scanner, ideally at another provider, so "external" means the
// public internet and not the Servers' own network.
//
// Ownership: a scan targets only public addresses Core verified as a
// Server's own, never a typed address or a name. An address is verified
// when the Server's agent connected to Core from it directly ("connection":
// a TCP handshake from that address reached Core, so it routes to the
// Server), or when the authenticated agent reports it on a network
// interface that is up ("interface"). An address two Servers claim is
// refused. Ownership is checked again when each Server's turn comes, with a
// fresh read of its interfaces; what no longer holds is skipped. Names
// (from Cloudflare records and Traefik routers) are sent only as the TLS
// server name: nothing in the scan resolves a name, so a name that changes
// its answers cannot redirect it. The agent dials IP literals only and
// refuses private, loopback, link-local, shared, documentation, multicast
// and metadata addresses by the same rule Core applies (ScanRefusal).

// ScanRight lets its holder preview, start and stop external scans of
// Servers they may change, from a vantage Server they may change (the
// right's Applies To).
const ScanRight = "firewall.scan"

// ScanApprovalKind is the kind of approvals scans wait for.
const ScanApprovalKind = "firewall_scan"

// Limits of one scan.
const (
	maxScanServers   = 20
	maxScanAddresses = agentprotocol.MaxScanTargets // per Server
	broadPorts       = 100
	scanStaleAfter   = 10 * time.Minute
)

// commonPorts are the ports the "common" profile tries.
var commonPorts = []int{21, 22, 23, 25, 53, 80, 110, 111, 135, 139, 143, 389, 443, 445, 465, 587, 631, 636, 853, 993, 995, 1433, 1521, 2049, 2375, 2376, 3000, 3306, 3389, 5000, 5432, 5601, 5900, 5984, 6379, 6443, 8000, 8006, 8080, 8443, 8888, 9000, 9090, 9200, 9443, 10250, 11211, 27017}

// ScanInput asks for a scan of Servers.
type ScanInput struct {
	EnvironmentIDs []string `json:"environmentIds"`
	// Profile is common, observed (what the Servers listen on, publish or
	// expect) or custom (Ports).
	Profile string `json:"profile"`
	Ports   []int  `json:"ports"`
	// Banners reads the first line a service sends; TLS reads certificates.
	Banners bool `json:"banners"`
	TLS     bool `json:"tls"`
	// Digest and Confirm start a previewed scan: the plan's digest and every
	// target address, typed back as confirmation.
	Digest  string   `json:"digest"`
	Confirm []string `json:"confirm"`
}

// ScanTargetPlan is one address a scan would try.
type ScanTargetPlan struct {
	EnvironmentID string   `json:"environmentId"`
	Server        string   `json:"server"`
	Address       string   `json:"address"`
	Proofs        []string `json:"proofs"`
	Ports         []int    `json:"ports"`
	Names         []string `json:"names"`
}

// ScanRefusedPlan is a Server or address a scan will not try, and why.
type ScanRefusedPlan struct {
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	Address       string `json:"address,omitempty"`
	Reason        string `json:"reason"`
	// conflictEnv is the other Server claiming Address, named in Reason
	// only to who may read it.
	conflictEnv string
}

// ScanPlan is what a scan would do: shown before it starts and named in
// its confirmation.
type ScanPlan struct {
	Vantage       string            `json:"vantage"`
	VantageName   string            `json:"vantageName"`
	Targets       []ScanTargetPlan  `json:"targets"`
	Refused       []ScanRefusedPlan `json:"refused"`
	PortCount     int               `json:"portCount"`
	Broad         bool              `json:"broad"`
	NeedsApproval bool              `json:"needsApproval"`
	Notes         []string          `json:"notes"`
	Rate          int               `json:"rate"`
	Concurrency   int               `json:"concurrency"`
	// Seconds is about how long it takes at the rate.
	Seconds int    `json:"seconds"`
	Digest  string `json:"digest"`
}

func uuidLike(s string) bool { return uuidRE.MatchString(s) }

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// mayScan reports whether a person may run scans at all: administrators
// and holders of ScanRight. Each Server also needs execute access.
func (m *Module) mayScan(ctx context.Context, u platform.User) bool {
	return u.Role == "admin" || (m.HasRight != nil && m.HasRight(ctx, u.ID, ScanRight))
}

// canWrite: write access to a Server; without a checker, execute access.
func (m *Module) canWrite(ctx context.Context, u platform.User, env string) bool {
	if u.Role == "admin" {
		return true
	}
	if m.CanWrite != nil {
		return m.CanWrite(ctx, u.ID, env)
	}
	return m.canExecute(ctx, u, env)
}

func (m *Module) canExecute(ctx context.Context, u platform.User, env string) bool {
	return u.Role == "admin" || m.CanExecute == nil || m.CanExecute(ctx, u.ID, "server", env)
}

// vantageOf is the vantage Server: its name and agent, and whether the
// agent reports -exposure-scanner.
func (m *Module) vantageOf(ctx context.Context, env string) (name, agent string, scanner bool, err error) {
	var options []string
	err = m.DB.QueryRow(ctx, `SELECT e.name,substr(e.endpoint,9),COALESCE(a.options,'{}') FROM environments e
 LEFT JOIN agents a ON a.id::text=substr(e.endpoint,9) WHERE e.id::text=$1 AND e.endpoint LIKE 'agent://%'`, env).Scan(&name, &agent, &options)
	for _, o := range options {
		scanner = scanner || o == "exposure-scanner"
	}
	return
}

// plan works out a scan from what Core verified; it refuses rather than
// guesses.
func (m *Module) plan(ctx context.Context, in ScanInput, s Settings) (ScanPlan, error) {
	p := ScanPlan{Targets: []ScanTargetPlan{}, Refused: []ScanRefusedPlan{}, Notes: []string{}, Vantage: s.ScanVantage, Rate: s.ScanRate, Concurrency: s.ScanConcurrency}
	if s.ScanVantage == "" {
		return p, errors.New("Choose the vantage point Server in the firewall settings first")
	}
	name, _, scanner, err := m.vantageOf(ctx, s.ScanVantage)
	if err != nil {
		return p, errors.New("The vantage point is not a Server with an agent")
	}
	p.VantageName = name
	if !scanner {
		p.Notes = append(p.Notes, name+"'s agent does not report -exposure-scanner; it will refuse the scan until it runs with it")
	}
	envs := uniq(in.EnvironmentIDs)
	switch {
	case len(envs) == 0:
		return p, errors.New("Choose the Servers to scan")
	case len(envs) > maxScanServers:
		return p, fmt.Errorf("A scan covers at most %d Servers", maxScanServers)
	}
	ports, err := profilePorts(in)
	if err != nil {
		return p, err
	}
	all, err := m.gather(ctx, nil)
	if err != nil {
		return p, err
	}
	byEnv := map[string]*facts{}
	for _, f := range all {
		byEnv[f.env] = f
	}
	vantageAddrs := map[string]bool{}
	if v := byEnv[s.ScanVantage]; v != nil {
		for _, a := range v.owned {
			vantageAddrs[a.Address] = true
		}
	}
	// oneProof: an address proven only one way. An interface alone is the
	// Server's own word; a connection alone may be a NAT or load balancer
	// address that others share (several hosts behind one gateway, a proxy
	// in front of Core). Only an address on the Server's interface that its
	// agent also connects from is its own beyond doubt.
	oneProof := false
	for _, env := range envs {
		f := byEnv[env]
		if f == nil {
			p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Reason: "Not a Server with host management on"})
			continue
		}
		if env == s.ScanVantage {
			p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Reason: "This is the vantage point; it cannot scan itself from outside"})
			continue
		}
		if len(f.owned) == 0 {
			p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Reason: "No public address of this Server is verified yet"})
			continue
		}
		list := ports
		if in.Profile == "observed" {
			list = f.observedPorts()
			if len(list) == 0 {
				p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Reason: "Nothing is known to listen here; choose Common or Custom ports"})
				continue
			}
		}
		n := 0
		for _, a := range f.owned {
			switch {
			case a.Conflict != "":
				p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Address: a.Address, Reason: "Also claimed by " + a.Conflict, conflictEnv: a.conflictEnv})
				continue
			case vantageAddrs[a.Address]:
				p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Address: a.Address, Reason: "The vantage point's own address"})
				continue
			case n >= maxScanAddresses:
				p.Refused = append(p.Refused, ScanRefusedPlan{EnvironmentID: env, Server: f.name, Address: a.Address, Reason: "More than 16 addresses on one Server"})
				continue
			}
			n++
			t := ScanTargetPlan{EnvironmentID: env, Server: f.name, Address: a.Address, Proofs: a.Proofs, Ports: list, Names: f.namesFor(a.Address)}
			if !contains(a.Proofs, "connection") || !contains(a.Proofs, "interface") {
				oneProof = true
			}
			p.Targets = append(p.Targets, t)
			p.PortCount += len(list)
		}
	}
	servers := map[string]bool{}
	for _, t := range p.Targets {
		servers[t.EnvironmentID] = true
	}
	p.Broad = len(servers) > 1 || p.PortCount > broadPorts
	switch s.ScanApproval {
	case "always":
		p.NeedsApproval = true
	case "never":
		p.NeedsApproval = oneProof
	default:
		p.NeedsApproval = p.Broad || oneProof
	}
	if oneProof {
		p.Notes = append(p.Notes, "Some addresses are proven only one way (only by the Server's own interface list, or only by the address its agent connects from, which a NAT or load balancer may share), so the scan waits for approval")
	}
	p.Notes = append(p.Notes, m.vantageNotes(vantageAddrs, p.Targets)...)
	if p.Rate > 0 {
		p.Seconds = (p.PortCount + p.Rate - 1) / p.Rate
	}
	p.Digest = planDigest(p, in)
	return p, nil
}

// vantageNotes warn when the vantage point is close to a target, where
// results may show what its network reaches rather than the internet.
func (m *Module) vantageNotes(vantage map[string]bool, targets []ScanTargetPlan) []string {
	out := []string{}
	geo := m.geoLookup()
	seen := map[string]bool{}
	for v := range vantage {
		va, err := netip.ParseAddr(v)
		if err != nil {
			continue
		}
		for _, t := range targets {
			ta, err := netip.ParseAddr(t.Address)
			if err != nil || seen[t.Address] {
				continue
			}
			bits := 24
			if ta.Is6() {
				bits = 48
			}
			pv, _ := va.Prefix(bits)
			same := va.Is4() == ta.Is4() && pv.Contains(ta)
			if !same && geo != nil {
				_, a1, _ := geo.lookup(va)
				_, a2, _ := geo.lookup(ta)
				same = a1 != 0 && a1 == a2
			}
			if same {
				seen[t.Address] = true
				out = append(out, "The vantage point shares a network with "+t.Address+" ("+t.Server+"); results may show internal reachability rather than the internet's view")
			}
		}
	}
	sort.Strings(out)
	return out
}

func planDigest(p ScanPlan, in ScanInput) string {
	type canon struct {
		Vantage string
		Targets []ScanTargetPlan
		Banners bool
		TLS     bool
		Rate    int
		Conc    int
	}
	b, _ := json.Marshal(canon{p.Vantage, p.Targets, in.Banners, in.TLS, p.Rate, p.Concurrency})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
}

func uniq(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// profilePorts are the ports of the common or custom profile.
func profilePorts(in ScanInput) ([]int, error) {
	switch in.Profile {
	case "common", "":
		return append([]int(nil), commonPorts...), nil
	case "observed":
		return nil, nil
	case "custom":
		seen := map[int]bool{}
		out := []int{}
		for _, p := range in.Ports {
			if p < 1 || p > 65535 {
				return nil, errors.New("Ports are 1 to 65535")
			}
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
		if len(out) == 0 || len(out) > agentprotocol.MaxScanPorts {
			return nil, errors.New("Choose 1 to 1,024 ports")
		}
		sort.Ints(out)
		return out, nil
	}
	return nil, errors.New("The port profile is common, observed or custom")
}

// observedPorts are the TCP ports a Server listens on where others can
// reach, publishes or expects, with the proxy's 80 and 443.
func (f *facts) observedPorts() []int {
	seen := map[int]bool{}
	for _, s := range f.sockets {
		if s.Proto == "tcp" && exposedBind(s.Address) {
			seen[s.Port] = true
		}
	}
	for _, p := range f.published {
		if strings.ToLower(p.Proto) != "udp" && exposedBind(firstNonEmpty(p.HostIP, "0.0.0.0")) {
			seen[p.HostPort] = true
		}
	}
	for _, e := range f.expected {
		if e.Proto == "tcp" {
			seen[e.Port] = true
		}
	}
	if f.proxy {
		seen[80], seen[443] = true, true
	}
	out := make([]int, 0, len(seen))
	for p := range seen {
		if p > 0 && p <= 65535 {
			out = append(out, p)
		}
	}
	sort.Ints(out)
	if len(out) > agentprotocol.MaxScanPorts {
		out = out[:agentprotocol.MaxScanPorts]
	}
	return out
}

// namesFor are the names known to point at an address (Cloudflare records)
// or served on the Server (Traefik routers), sent only as TLS server names.
func (f *facts) namesFor(addr string) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(n string) {
		if n != "" && !seen[n] && len(out) < agentprotocol.MaxScanNames {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, r := range f.records {
		if r.Content == addr {
			add(r.Name)
		}
	}
	for _, r := range f.routers {
		for _, h := range r.Hosts {
			add(h)
		}
	}
	return out
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// previewScan answers what a scan would do, without starting it.
func (m *Module) previewScan(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	in, s, ok := m.scanRequest(w, r)
	if !ok {
		return
	}
	p, err := m.plan(ctx, in, s)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.mayRunPlan(ctx, u, p, in) {
		platform.Error(w, 403, "Scanning needs the External Exposure Scans right and execute access to every Server and the vantage point")
		return
	}
	visible := m.visibleTo(ctx, u)
	for i, x := range p.Refused {
		if x.conflictEnv != "" && !visible(x.conflictEnv) {
			p.Refused[i].Reason = "Also claimed by another Server"
		}
	}
	platform.JSON(w, 200, p)
}

// scanRequest reads a scan request and refuses while scans are off.
func (m *Module) scanRequest(w http.ResponseWriter, r *http.Request) (ScanInput, Settings, bool) {
	var in ScanInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		platform.Error(w, 400, "Invalid scan")
		return in, Settings{}, false
	}
	m.forgetSettings()
	s, err := m.Settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall settings")
		return in, s, false
	}
	if !s.ExposureScans {
		platform.Error(w, 409, "External scans are off; an administrator turns them on in the firewall settings")
		return in, s, false
	}
	if !m.mayScan(r.Context(), platform.CurrentUser(r)) {
		platform.Error(w, 403, "Scanning needs the External Exposure Scans right")
		return in, s, false
	}
	return in, s, true
}

func (m *Module) mayRunPlan(ctx context.Context, u platform.User, p ScanPlan, in ScanInput) bool {
	if !m.canExecute(ctx, u, p.Vantage) {
		return false
	}
	for _, env := range uniq(in.EnvironmentIDs) {
		if !m.canExecute(ctx, u, env) {
			return false
		}
	}
	return true
}

// ScanRun is a scan, as listed.
type ScanRun struct {
	ID              string           `json:"id"`
	State           string           `json:"state"`
	Vantage         string           `json:"vantage"`
	VantageName     string           `json:"vantageName"`
	Targets         []ScanTargetPlan `json:"targets"`
	Profile         string           `json:"profile"`
	PortCount       int              `json:"portCount"`
	ApprovalID      string           `json:"approvalId"`
	Message         string           `json:"message"`
	Source          string           `json:"source"`
	Notes           []string         `json:"notes"`
	Attempted       int              `json:"attempted"`
	Open            int              `json:"open"`
	Skipped         int              `json:"skipped"`
	RequestedBy     string           `json:"requestedBy"`
	RequestedByName string           `json:"requestedByName"`
	CreatedAt       time.Time        `json:"createdAt"`
	StartedAt       *time.Time       `json:"startedAt"`
	FinishedAt      *time.Time       `json:"finishedAt"`
	Results         []ScanResultRow  `json:"results,omitempty"`
	MayStop         bool             `json:"mayStop"`
}

// ScanResultRow is one address and port a scan tried.
type ScanResultRow struct {
	EnvironmentID string                 `json:"environmentId"`
	Address       string                 `json:"address"`
	Port          int                    `json:"port"`
	State         string                 `json:"state"`
	Banner        string                 `json:"banner"`
	TLS           *agentprotocol.ScanTLS `json:"tls"`
	CheckedAt     time.Time              `json:"checkedAt"`
}

const scanColumns = `id::text,state,COALESCE(vantage_id::text,''),vantage_name,targets,profile,port_count,approval_id,message,source,notes,attempted,open,skipped,
 requested_by,requested_by_name,created_at,started_at,finished_at`

func scanRun(row pgx.Row) (ScanRun, error) {
	var s ScanRun
	var targets, notes []byte
	err := row.Scan(&s.ID, &s.State, &s.Vantage, &s.VantageName, &targets, &s.Profile, &s.PortCount, &s.ApprovalID, &s.Message, &s.Source, &notes, &s.Attempted, &s.Open, &s.Skipped,
		&s.RequestedBy, &s.RequestedByName, &s.CreatedAt, &s.StartedAt, &s.FinishedAt)
	_ = json.Unmarshal(targets, &s.Targets)
	_ = json.Unmarshal(notes, &s.Notes)
	if s.Targets == nil {
		s.Targets = []ScanTargetPlan{}
	}
	if s.Notes == nil {
		s.Notes = []string{}
	}
	return s, err
}

// startScan starts a previewed scan once its digest and the typed targets
// match, after a recent sign-in, the Change Calendar and, when the policy
// asks, Approvals.
func (m *Module) startScan(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	in, s, ok := m.scanRequest(w, r)
	if !ok {
		return
	}
	deny := func(code int, msg string, details map[string]any) {
		details["reason"] = msg
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.exposure.scan.request", "scan", "denied", details))
		platform.Error(w, code, msg)
	}
	p, err := m.plan(ctx, in, s)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	details := map[string]any{"servers": uniq(in.EnvironmentIDs), "vantage": p.VantageName, "ports": p.PortCount}
	if !m.mayRunPlan(ctx, u, p, in) {
		deny(403, "Scanning needs the External Exposure Scans right and execute access to every Server and the vantage point", details)
		return
	}
	if len(p.Targets) == 0 {
		platform.Error(w, 400, "Nothing in this scan may be scanned")
		return
	}
	if in.Digest == "" || in.Digest != p.Digest {
		platform.Error(w, 409, "What the scan covers changed since the preview; preview it again")
		return
	}
	want := map[string]bool{}
	for _, t := range p.Targets {
		want[t.Address] = true
	}
	got := map[string]bool{}
	for _, c := range in.Confirm {
		if a, err := netip.ParseAddr(strings.TrimSpace(c)); err == nil {
			got[a.Unmap().String()] = true
		}
	}
	if len(got) != len(want) {
		platform.Error(w, 400, "Confirm every address the scan covers, and only those")
		return
	}
	for a := range want {
		if !got[a] {
			platform.Error(w, 400, "Confirm every address the scan covers, and only those")
			return
		}
	}
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	servers := []string{}
	for _, t := range p.Targets {
		if !contains(servers, t.EnvironmentID) {
			servers = append(servers, t.EnvironmentID)
		}
	}
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "firewall.exposure.scan", fmt.Sprintf("External scan of %d Servers from %s", len(servers), p.VantageName), servers); err != nil {
			deny(409, err.Error(), details)
			return
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.firewall.scan'))`); err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	var busy int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM fw_scans WHERE state IN ('approval','queued','running')`).Scan(&busy); err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	if busy > 0 {
		platform.Error(w, 409, "Another scan is waiting or running; one runs at a time")
		return
	}
	id := platform.ID()
	targets, _ := json.Marshal(p.Targets)
	notes, _ := json.Marshal(p.Notes)
	state := "queued"
	if p.NeedsApproval {
		state = "approval"
	}
	profile := firstNonEmpty(in.Profile, "common")
	// The pace runs as previewed (the digest covers it), whatever the
	// settings say by the time an approval comes.
	opts, _ := json.Marshal(scanOptions{Banners: in.Banners, TLS: in.TLS, Rate: p.Rate, Concurrency: p.Concurrency})
	if _, err = tx.Exec(ctx, `INSERT INTO fw_scans(id,state,vantage_id,vantage_name,targets,profile,port_count,digest,notes,requested_by,requested_by_name,created_at,options)
 VALUES($1::uuid,$2,$3::uuid,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, state, p.Vantage, p.VantageName, targets, profile, p.PortCount, p.Digest, notes, u.ID, u.Username, m.now().UTC(), opts); err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	details["scan"], details["addresses"], details["approval"] = id, len(p.Targets), p.NeedsApproval
	if p.NeedsApproval {
		if m.OpenApproval == nil {
			platform.Error(w, 409, "This scan needs approval, and Approvals are not available in this edition")
			return
		}
		addrs := make([]string, 0, len(p.Targets))
		for _, t := range p.Targets {
			addrs = append(addrs, t.Address+" ("+t.Server+")")
		}
		a, err := m.OpenApproval(ctx, approvals.Request{WorkspaceID: workspaces.DefaultID, Kind: ScanApprovalKind, RunID: id, Key: "scan", SourceID: id, SourceName: "Firewall Exposure",
			Title:       fmt.Sprintf("External scan of %d addresses from %s", len(p.Targets), p.VantageName),
			Description: fmt.Sprintf("%s asks to scan %d ports from %s on: %s.", u.Username, p.PortCount, p.VantageName, strings.Join(addrs, ", ")),
			RequireAuth: true, DisallowSelf: !s.ScanSelfApproval, Groups: s.ScanApprovalGroups, Roles: []string{"admin", "operator"}, Timeout: 24 * time.Hour, StartedBy: u})
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if _, err = tx.Exec(ctx, `UPDATE fw_scans SET approval_id=$2 WHERE id::text=$1`, id, a.ID); err != nil {
			platform.Error(w, 500, "Could not start the scan")
			return
		}
		details["approvalId"] = a.ID
	}
	if err = platform.WriteAudit(ctx, tx, platform.Entry(r, "firewall.exposure.scan.request", id, "success", details)); err != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not start the scan")
		return
	}
	if !p.NeedsApproval {
		m.launchScan(id)
	}
	out, _ := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, id))
	out.MayStop = true
	platform.JSON(w, 202, out)
}

// ApprovalPermit decides, after the approval's own checks, who may answer a
// scan's approval: someone who may run things on every Server it covers
// and on the vantage point, as starting it needs. Approving launches the
// scan, so it is not left to a role alone.
func (m *Module) ApprovalPermit(ctx context.Context, a approvals.Approval, u platform.User) (bool, string) {
	run, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, a.RunID))
	if err != nil {
		return false, "The scan is not found"
	}
	envs := []string{run.Vantage}
	for _, t := range run.Targets {
		envs = append(envs, t.EnvironmentID)
	}
	for _, env := range uniq(envs) {
		if !m.canExecute(ctx, u, env) {
			return false, "Answering needs execute access to every Server the scan covers and to the vantage point"
		}
	}
	return true, ""
}

// ApprovalResolved runs an approved scan, or closes a rejected one.
func (m *Module) ApprovalResolved(ctx context.Context, a approvals.Approval) {
	if a.State != "approved" {
		tag, err := m.DB.Exec(ctx, `UPDATE fw_scans SET state='rejected',message=$2,finished_at=$3 WHERE id::text=$1 AND state='approval'`, a.RunID, a.Failure(), m.now().UTC())
		if err == nil && tag.RowsAffected() > 0 {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.exposure.scan.rejected", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID, "state": a.State}})
			_ = live.Publish(ctx, m.DB, "/firewall/exposure")
		}
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE fw_scans SET state='queued' WHERE id::text=$1 AND state='approval'`, a.RunID)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.Responder, Action: "firewall.exposure.scan.approved", Resource: a.RunID, Outcome: "success", Details: map[string]any{"approval": a.ID}})
	_ = live.Publish(ctx, m.DB, "/firewall/exposure")
	m.launchScan(a.RunID)
}

// LaunchScan runs a queued scan; tests replace it.
var launchHook func(m *Module, id string)

func (m *Module) launchScan(id string) {
	if launchHook != nil {
		launchHook(m, id)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(maxScanServers)*(agentprotocol.MaxScanSeconds+60)*time.Second)
		defer cancel()
		if err := m.runScan(ctx, id); err != nil {
			slog.WarnContext(ctx, "Firewall: scan failed", "scan", id, "error", err)
		}
	}()
}

// scanOptions are what a scan was started with, kept with it.
type scanOptions struct {
	Banners     bool `json:"banners"`
	TLS         bool `json:"tls"`
	Rate        int  `json:"rate,omitempty"`
	Concurrency int  `json:"concurrency,omitempty"`
}

// stillOwned checks one Server's targets again when its turn comes: a
// fresh read of its interfaces (an interface proof must come from that
// read, not an older one) and the agent's direct connection in the last
// peerWindow. Every proof the plan named must still hold, since whether
// the scan waited for approval was decided on them; anything else is
// refused.
func (m *Module) stillOwned(ctx context.Context, env string, targets []ScanTargetPlan) ([]ScanTargetPlan, []map[string]any) {
	var keep []ScanTargetPlan
	var refused []map[string]any
	refuse := func(t ScanTargetPlan, why string) {
		refused = append(refused, map[string]any{"address": t.Address, "reason": why})
	}
	tgt, err := m.targetOf(ctx, env)
	if err != nil {
		for _, t := range targets {
			refuse(t, "The Server no longer has host management on")
		}
		return nil, refused
	}
	needIface := false
	for _, t := range targets {
		needIface = needIface || contains(t.Proofs, "interface")
	}
	ifaceFresh := false
	if needIface && m.Listen != nil {
		start := m.now().UTC()
		_ = m.readExposure(ctx, tgt)
		var state string
		var okAt *time.Time
		if m.DB.QueryRow(ctx, `SELECT state,ok_at FROM fw_exposure_hosts WHERE environment_id::text=$1`, env).Scan(&state, &okAt) == nil {
			ifaceFresh = state == agentprotocol.ExposureOK && okAt != nil && !okAt.Before(start.Add(-time.Second))
		}
	}
	o, err := m.owned(ctx, peerWindow)
	if err != nil {
		for _, t := range targets {
			refuse(t, "Ownership could not be checked again")
		}
		return nil, refused
	}
	now := map[string]OwnedAddress{}
	for _, a := range o.byEnv[env] {
		now[a.Address] = a
	}
	for _, t := range targets {
		a, ok := now[t.Address]
		switch {
		case !ok:
			refuse(t, "No longer verified as this Server's address")
			continue
		case a.Conflict != "":
			refuse(t, "Now also claimed by "+a.Conflict)
			continue
		}
		why := ""
		for _, p := range t.Proofs {
			switch {
			case p == "interface" && !ifaceFresh:
				why = "The Server's interfaces could not be read again"
			case !contains(a.Proofs, p):
				why = "No longer proven by its " + p
			}
		}
		if len(t.Proofs) == 0 {
			why = "No proof"
		}
		if why != "" {
			refuse(t, why)
			continue
		}
		keep = append(keep, t)
	}
	return keep, refused
}

// runScan scans one Server at a time from the vantage point, checking the
// kill switch, the scan's own state and ownership before each.
func (m *Module) runScan(ctx context.Context, id string) error {
	now := m.now().UTC()
	tag, err := m.DB.Exec(ctx, `UPDATE fw_scans SET state='running',started_at=$2,beat_at=$2 WHERE id::text=$1 AND state='queued'`, id, now)
	if err != nil || tag.RowsAffected() == 0 {
		return errors.New("The scan is not waiting to run")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.scans.Store(id, cancel)
	defer m.scans.Delete(id)
	// Another Core's Stop or kill switch reaches this one through the
	// table.
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				var state string
				s, _ := m.Settings(ctx)
				if m.DB.QueryRow(ctx, `SELECT state FROM fw_scans WHERE id::text=$1`, id).Scan(&state) == nil && (state != "running" || !s.ExposureScans) {
					cancel()
					return
				}
			}
		}
	}()
	run, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, id))
	if err != nil {
		return err
	}
	var opts scanOptions
	var rawOpts []byte
	_ = m.DB.QueryRow(ctx, `SELECT options FROM fw_scans WHERE id::text=$1`, id).Scan(&rawOpts)
	_ = json.Unmarshal(rawOpts, &opts)
	audit := func(action, outcome string, details map[string]any) {
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: run.RequestedByName, ActorID: run.RequestedBy, Action: action, Resource: id, Outcome: outcome, Details: details})
	}
	finish := func(state, msg string, source string) error {
		var open, attempted, skipped int
		_ = m.DB.QueryRow(context.WithoutCancel(ctx), `SELECT count(*) FILTER (WHERE state='open'),count(*) FROM fw_scan_results WHERE scan_id::text=$1`, id).Scan(&open, &attempted)
		_ = m.DB.QueryRow(context.WithoutCancel(ctx), `SELECT skipped FROM fw_scans WHERE id::text=$1`, id).Scan(&skipped)
		_, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE fw_scans SET state=CASE WHEN state='running' THEN $2 ELSE state END,message=CASE WHEN state='running' THEN $3 ELSE message END,
 source=CASE WHEN $4<>'' THEN $4 ELSE source END,open=$5,attempted=$6,finished_at=$7 WHERE id::text=$1`, id, state, clip(msg, 500), source, open, attempted, m.now().UTC())
		audit("firewall.exposure.scan.finish", "success", map[string]any{"state": state, "message": msg, "open": open, "attempted": attempted, "skipped": skipped})
		_ = live.Publish(context.WithoutCancel(ctx), m.DB, "/firewall/exposure")
		m.evaluateAll(context.WithoutCancel(ctx))
		return err
	}
	audit("firewall.exposure.scan.start", "success", map[string]any{"vantage": run.VantageName, "addresses": len(run.Targets), "ports": run.PortCount})
	_ = live.Publish(ctx, m.DB, "/firewall/exposure")
	_, agent, _, err := m.vantageOf(ctx, run.Vantage)
	if err != nil || m.Scan == nil {
		return finish("failed", "The vantage point is no longer a Server with an agent", "")
	}
	if s, err := m.Settings(ctx); err == nil && (opts.Rate == 0 || opts.Concurrency == 0) {
		opts.Rate, opts.Concurrency = s.ScanRate, s.ScanConcurrency
	}
	// One agent task per Server.
	var order []string
	byEnv := map[string][]ScanTargetPlan{}
	for _, t := range run.Targets {
		if _, ok := byEnv[t.EnvironmentID]; !ok {
			order = append(order, t.EnvironmentID)
		}
		byEnv[t.EnvironmentID] = append(byEnv[t.EnvironmentID], t)
	}
	source := ""
	for _, env := range order {
		if ctx.Err() != nil {
			break
		}
		m.forgetSettings()
		if s2, err := m.Settings(ctx); err != nil || !s2.ExposureScans {
			return finish("stopped", "Stopped: external scans were turned off", source)
		}
		// A heartbeat per Server, so a long ownership check is not taken for
		// a Core that stopped.
		_, _ = m.DB.Exec(ctx, `UPDATE fw_scans SET beat_at=$2 WHERE id::text=$1`, id, m.now().UTC())
		req := agentprotocol.ExposureScanRequest{ScanID: id, RatePerSecond: opts.Rate, Concurrency: opts.Concurrency, Banners: opts.Banners, TLS: opts.TLS}
		keep, refused := m.stillOwned(ctx, env, byEnv[env])
		for _, t := range keep {
			req.Targets = append(req.Targets, agentprotocol.ScanTarget{Address: t.Address, Ports: t.Ports, Names: t.Names})
		}
		if len(refused) > 0 {
			audit("firewall.exposure.scan.refused", "success", map[string]any{"server": env, "refused": refused})
		}
		if len(req.Targets) == 0 {
			continue
		}
		audit("firewall.exposure.scan.chunk", "success", map[string]any{"server": env, "addresses": len(req.Targets), "vantage": run.VantageName})
		res, err := m.Scan(ctx, agent, req)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return finish("failed", err.Error(), source)
		}
		if res.State != agentprotocol.ExposureOK && len(res.Ports) == 0 {
			return finish("failed", firstNonEmpty(res.Message, "The vantage point could not scan"), source)
		}
		if a, err := netip.ParseAddr(res.Source); err == nil {
			source = a.Unmap().String()
		}
		if err := m.keepResults(context.WithoutCancel(ctx), id, env, req, res); err != nil {
			return finish("failed", "Could not keep the results", source)
		}
		if len(res.Refused) > 0 {
			audit("firewall.exposure.scan.refused", "success", map[string]any{"server": env, "refusedByAgent": res.Refused})
		}
	}
	if ctx.Err() != nil {
		return finish("stopped", "Stopped before every Server was scanned", source)
	}
	return finish("done", "", source)
}

// keepResults stores what a scan found on one Server: only the addresses
// and ports Core asked about (a vantage agent's answer is not trusted to
// name others), with what the scanned services said made printable and
// bounded.
func (m *Module) keepResults(ctx context.Context, id, env string, req agentprotocol.ExposureScanRequest, res agentprotocol.ExposureScanResult) error {
	asked := map[netip.AddrPort]bool{}
	for _, t := range req.Targets {
		a, err := netip.ParseAddr(t.Address)
		if err != nil {
			continue
		}
		for _, p := range t.Ports {
			if p >= 1 && p <= 65535 {
				asked[netip.AddrPortFrom(a.Unmap(), uint16(p))] = true
			}
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	now := m.now().UTC()
	for _, p := range res.Ports {
		a, err := netip.ParseAddr(p.Address)
		if err != nil || p.Port < 1 || p.Port > 65535 || (p.State != agentprotocol.PortOpen && p.State != agentprotocol.PortClosed && p.State != agentprotocol.PortFiltered) {
			continue
		}
		key := netip.AddrPortFrom(a.Unmap(), uint16(p.Port))
		if !asked[key] {
			continue
		}
		delete(asked, key)
		var tlsRaw []byte
		if t := cleanTLS(p.TLS); t != nil {
			tlsRaw, _ = json.Marshal(t)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fw_scan_results(scan_id,environment_id,address,port,state,banner,tls,checked_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(scan_id,address,port) DO UPDATE SET state=EXCLUDED.state,banner=EXCLUDED.banner,tls=EXCLUDED.tls,checked_at=EXCLUDED.checked_at`,
			id, env, key.Addr().String(), p.Port, p.State, printable(p.Banner, agentprotocol.MaxBannerBytes), tlsRaw, now); err != nil {
			return err
		}
	}
	if res.Skipped < 0 || res.Skipped > agentprotocol.MaxScanTargets*agentprotocol.MaxScanPorts {
		res.Skipped = 0
	}
	if _, err = tx.Exec(ctx, `UPDATE fw_scans SET skipped=skipped+$2,beat_at=$3 WHERE id::text=$1`, id, res.Skipped, now); err != nil {
		return err
	}
	if err = live.Publish(ctx, tx, "/firewall/exposure"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// printable keeps text a scanned service or a server chose (banners,
// certificate fields, process names) safe to show anywhere, a terminal
// included: valid UTF-8 without control or bidirectional formatting
// characters, at most n bytes.
func printable(s string, n int) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "\uFFFD") {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			r = ' '
		case unicode.IsControl(r), r >= 0x200B && r <= 0x200F, r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069, r == 0xFEFF:
			continue
		}
		if b.Len()+utf8.RuneLen(r) > n {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}

// cleanTLS bounds and cleans a certificate as the vantage agent described
// it; its fields are the scanned service's choice.
func cleanTLS(t *agentprotocol.ScanTLS) *agentprotocol.ScanTLS {
	if t == nil {
		return nil
	}
	out := &agentprotocol.ScanTLS{Name: printable(t.Name, 253), Version: printable(t.Version, 20), Subject: printable(t.Subject, 200), Issuer: printable(t.Issuer, 200),
		NotBefore: t.NotBefore.UTC(), NotAfter: t.NotAfter.UTC(), SelfSigned: t.SelfSigned, Trusted: t.Trusted, Problem: printable(t.Problem, 200), Error: printable(t.Error, 200)}
	for _, n := range t.DNSNames {
		if len(out.DNSNames) >= 20 {
			break
		}
		if n = printable(n, 253); n != "" {
			out.DNSNames = append(out.DNSNames, n)
		}
	}
	return out
}

// stopScan stops a waiting or running scan.
func (m *Module) stopScan(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	run, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !m.scanVisible(ctx, u, run)) {
		platform.Error(w, 404, "Scan not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not stop the scan")
		return
	}
	if !(u.Role == "admin" || run.RequestedBy == u.ID || m.mayScan(ctx, u)) {
		platform.Error(w, 403, "Stopping a scan needs the External Exposure Scans right")
		return
	}
	if err := m.stop(ctx, id, "Stopped by "+u.Username); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.exposure.scan.stop", id, "success", map[string]any{"state": run.State}))
	out, _ := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, id))
	platform.JSON(w, 200, out)
}

func (m *Module) stop(ctx context.Context, id, why string) error {
	tag, err := m.DB.Exec(ctx, `UPDATE fw_scans SET state='stopped',message=$2,finished_at=COALESCE(finished_at,$3) WHERE id::text=$1 AND state IN ('approval','queued','running')`, id, why, m.now().UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errors.New("The scan already finished")
	}
	if c, ok := m.scans.Load(id); ok {
		c.(context.CancelFunc)()
	}
	if m.CloseApproval != nil {
		m.CloseApproval(ctx, ScanApprovalKind, id)
	}
	return live.Publish(ctx, m.DB, "/firewall/exposure")
}

// stopAllScans is the kill switch.
func (m *Module) stopAllScans(ctx context.Context, by string) {
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM fw_scans WHERE state IN ('approval','queued','running')`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.stop(ctx, id, "Stopped: external scans were turned off") == nil {
			_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: by, Action: "firewall.exposure.scan.stop", Resource: id, Outcome: "success", Details: map[string]any{"reason": "kill switch"}})
		}
	}
}

// failStaleScans closes scans whose Core stopped mid-scan.
func (m *Module) failStaleScans(ctx context.Context) {
	cut := m.now().Add(-scanStaleAfter)
	if tag, err := m.DB.Exec(ctx, `UPDATE fw_scans SET state='failed',message='Interrupted: Core stopped during the scan',finished_at=$2
 WHERE (state='running' AND COALESCE(beat_at,started_at) < $1) OR (state='queued' AND created_at < $1)`, cut, m.now().UTC()); err == nil && tag.RowsAffected() > 0 {
		_ = live.Publish(ctx, m.DB, "/firewall/exposure")
	}
}

// scanVisible: a person sees a scan when they may read every Server it
// covers and its vantage point.
func (m *Module) scanVisible(ctx context.Context, u platform.User, s ScanRun) bool {
	visible := m.visibleTo(ctx, u)
	if s.Vantage != "" && !visible(s.Vantage) {
		return false
	}
	for _, t := range s.Targets {
		if !visible(t.EnvironmentID) {
			return false
		}
	}
	return true
}

func (m *Module) listScans(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	envs, err := m.visibleEnvs(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the scans")
		return
	}
	// The viewer's Servers are in the query: a scan is listed only when its
	// vantage point and every target are among them.
	rows, err := m.DB.Query(ctx, `SELECT `+scanColumns+` FROM fw_scans s WHERE ($1 OR ((s.vantage_id IS NULL OR s.vantage_id::text=ANY($2))
 AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(s.targets) t WHERE NOT (t->>'environmentId')=ANY($2)))) ORDER BY created_at DESC LIMIT 100`, u.Role == "admin", envs)
	if err != nil {
		platform.Error(w, 500, "Could not read the scans")
		return
	}
	defer rows.Close()
	out := []ScanRun{}
	may := m.mayScan(ctx, u)
	for rows.Next() {
		s, err := scanRun(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read the scans")
			return
		}
		s.MayStop = (may || s.RequestedBy == u.ID) && (s.State == "approval" || s.State == "queued" || s.State == "running")
		out = append(out, s)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getScan(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	s, err := scanRun(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM fw_scans WHERE id::text=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !m.scanVisible(ctx, u, s)) {
		platform.Error(w, 404, "Scan not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the scan")
		return
	}
	s.Results = []ScanResultRow{}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(environment_id::text,''),host(address),port,state,banner,tls,checked_at FROM fw_scan_results WHERE scan_id::text=$1
 ORDER BY state<>'open',address,port LIMIT 20000`, id)
	if err != nil {
		platform.Error(w, 500, "Could not read the scan")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var x ScanResultRow
		var raw []byte
		if rows.Scan(&x.EnvironmentID, &x.Address, &x.Port, &x.State, &x.Banner, &raw, &x.CheckedAt) != nil {
			continue
		}
		if len(raw) > 0 {
			x.TLS = &agentprotocol.ScanTLS{}
			_ = json.Unmarshal(raw, x.TLS)
		}
		s.Results = append(s.Results, x)
	}
	s.MayStop = (m.mayScan(ctx, u) || s.RequestedBy == u.ID) && (s.State == "approval" || s.State == "queued" || s.State == "running")
	platform.JSON(w, 200, s)
}
