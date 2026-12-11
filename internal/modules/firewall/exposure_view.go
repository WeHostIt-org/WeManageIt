package firewall

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// ExposureView is Firewall › Exposure: each Server's ports, declared
// against observed, its verified addresses, proxy routes and DNS records,
// with the scan settings a person may use. The page draws the map and its
// table alternative from it.
type ExposureView struct {
	Servers     []ExposureServer `json:"servers"`
	Records     []DNSRow         `json:"records"`
	DNSProblems []string         `json:"dnsProblems"`
	Open        int              `json:"open"`
	High        int              `json:"high"`
	Scans       ScanStatus       `json:"scans"`
	MayReview   bool             `json:"mayReview"`
	CheckedAt   time.Time        `json:"checkedAt"`
}

// ExposureServer is one Server's exposure.
type ExposureServer struct {
	EnvironmentID string         `json:"environmentId"`
	Name          string         `json:"name"`
	State         string         `json:"state"`
	Message       string         `json:"message"`
	CheckedAt     *time.Time     `json:"checkedAt"`
	Proxy         bool           `json:"proxy"`
	Addresses     []OwnedAddress `json:"addresses"`
	Ports         []PortRow      `json:"ports"`
	Routers       []Router       `json:"routers"`
	Routes        []RouteRow     `json:"routes"`
	Expected      []ExpectedPort `json:"expected"`
	LastScanAt    *time.Time     `json:"lastScanAt"`
	MayReview     bool           `json:"mayReview"`
}

// PortRow is one port of a Server: where it was observed (listening,
// published by Docker, open from outside) and why it is declared
// (expected, the proxy's entry). Status says which, in words.
type PortRow struct {
	Proto     string   `json:"proto"`
	Port      int      `json:"port"`
	Binds     []string `json:"binds"`
	Process   string   `json:"process"`
	Container string   `json:"container"`
	Published bool     `json:"published"`
	Observed  []string `json:"observed"`
	Declared  []string `json:"declared"`
	// Status is both (declared and observed), observed (observed only) or
	// declared (declared only).
	Status string `json:"status"`
	// Scan is the latest external result (open, closed or filtered), or
	// empty when never scanned.
	Scan    string     `json:"scan"`
	ScanAt  *time.Time `json:"scanAt"`
	Exposed bool       `json:"exposed"`
}

// RouteRow is a proxy route to a container on the Server.
type RouteRow struct {
	Container string `json:"container"`
	Level     string `json:"level"`
	Detail    string `json:"detail"`
	Source    string `json:"source"`
}

// DNSRow is a Cloudflare address record and the Server it points at.
type DNSRow struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Content       string `json:"content"`
	Proxied       bool   `json:"proxied"`
	Zone          string `json:"zone"`
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
}

// ScanStatus is what the page needs to offer scans.
type ScanStatus struct {
	Enabled        bool   `json:"enabled"`
	Vantage        string `json:"vantage"`
	VantageName    string `json:"vantageName"`
	VantageScanner bool   `json:"vantageScanner"`
	MayScan        bool   `json:"mayScan"`
	Approval       string `json:"approval"`
	Rate           int    `json:"rate"`
	Concurrency    int    `json:"concurrency"`
	Busy           bool   `json:"busy"`
}

func (m *Module) exposureView(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	visible := m.visibleTo(ctx, u)
	list, err := m.gather(ctx, visible)
	if err != nil {
		platform.Error(w, 500, "Could not read the exposure map")
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not read the exposure map")
		return
	}
	review := m.mayReview(ctx, u)
	v := ExposureView{Servers: []ExposureServer{}, Records: []DNSRow{}, DNSProblems: []string{}, MayReview: review, CheckedAt: m.now().UTC()}
	byAddr := map[string]*facts{}
	for _, f := range list {
		hideConflicts(f.owned, visible)
		v.Servers = append(v.Servers, f.view(m.canExecute(ctx, u, f.env) && review))
		for _, a := range f.owned {
			byAddr[a.Address] = f
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT d.name,d.type,d.content,d.proxied,COALESCE(z.name,'') FROM fw_cloudflare_dns d
 LEFT JOIN fw_cloudflare_zones z ON z.connection_id=d.connection_id AND z.zone_id=d.zone_id ORDER BY d.name,d.type LIMIT 5000`)
	if err == nil {
		for rows.Next() {
			var d DNSRow
			if rows.Scan(&d.Name, &d.Type, &d.Content, &d.Proxied, &d.Zone) != nil {
				continue
			}
			if f := byAddr[d.Content]; f != nil {
				d.EnvironmentID, d.Server = f.env, f.name
			} else if u.Role != "admin" {
				// Records that point at no Server of theirs are an
				// administrator's.
				continue
			}
			v.Records = append(v.Records, d)
		}
		rows.Close()
	}
	if u.Role == "admin" {
		if rows, err := m.DB.Query(ctx, `SELECT z.name,z.dns_message FROM fw_cloudflare_zones z WHERE z.dns_message<>'' ORDER BY z.name`); err == nil {
			for rows.Next() {
				var zone, msg string
				if rows.Scan(&zone, &msg) == nil {
					v.DNSProblems = append(v.DNSProblems, zone+": "+msg)
				}
			}
			rows.Close()
		}
	}
	envs := make([]string, 0, len(list))
	for _, f := range list {
		envs = append(envs, f.env)
	}
	_ = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='open'),count(*) FILTER (WHERE status='open' AND severity='high') FROM sec_exposure_findings WHERE environment_id::text=ANY($1)`, envs).Scan(&v.Open, &v.High)
	v.Scans = ScanStatus{Enabled: s.ExposureScans, Vantage: s.ScanVantage, MayScan: m.mayScan(ctx, u) && s.ExposureScans, Approval: s.ScanApproval, Rate: s.ScanRate, Concurrency: s.ScanConcurrency}
	if s.ScanVantage != "" {
		v.Scans.VantageName, _, v.Scans.VantageScanner, _ = m.vantageOf(ctx, s.ScanVantage)
	}
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fw_scans WHERE state IN ('approval','queued','running'))`).Scan(&v.Scans.Busy)
	platform.JSON(w, 200, v)
}

// view lays out a Server's ports, declared against observed.
func (f *facts) view(mayReview bool) ExposureServer {
	out := ExposureServer{EnvironmentID: f.env, Name: f.name, State: f.state, Message: f.msg, CheckedAt: f.checkedAt, Proxy: f.proxy,
		Addresses: nonNil(f.owned), Ports: []PortRow{}, Routers: nonNil(f.routers), Routes: []RouteRow{}, Expected: []ExpectedPort{}, MayReview: mayReview}
	rows := map[string]*PortRow{}
	get := func(proto string, port int) *PortRow {
		k := proto + "/" + strconv.Itoa(port)
		r := rows[k]
		if r == nil {
			r = &PortRow{Proto: proto, Port: port, Binds: []string{}, Observed: []string{}, Declared: f.declaredPort(proto, port)}
			if r.Declared == nil {
				r.Declared = []string{}
			}
			rows[k] = r
		}
		return r
	}
	addObs := func(r *PortRow, what string) {
		if !contains(r.Observed, what) {
			r.Observed = append(r.Observed, what)
		}
	}
	for _, s := range f.sockets {
		r := get(s.Proto, s.Port)
		if !contains(r.Binds, s.Address) {
			r.Binds = append(r.Binds, s.Address)
		}
		r.Process = firstNonEmpty(r.Process, s.Process)
		r.Container = firstNonEmpty(r.Container, s.Container)
		r.Exposed = r.Exposed || exposedBind(s.Address)
		addObs(r, "Listening")
	}
	for _, p := range f.published {
		proto := strings.ToLower(firstNonEmpty(p.Proto, "tcp"))
		r := get(proto, p.HostPort)
		r.Published = true
		r.Container = firstNonEmpty(r.Container, p.Container)
		host := firstNonEmpty(p.HostIP, "0.0.0.0")
		if !contains(r.Binds, host) {
			r.Binds = append(r.Binds, host)
		}
		r.Exposed = r.Exposed || exposedBind(host)
		addObs(r, "Published")
	}
	for _, s := range f.scan {
		r := get("tcp", s.Port)
		at := s.At
		if r.ScanAt == nil || at.After(*r.ScanAt) || s.State == "open" {
			if r.Scan != "open" || s.State == "open" {
				r.Scan, r.ScanAt = s.State, &at
			}
		}
		if s.State == "open" {
			r.Exposed = true
			addObs(r, "Open From Outside")
		}
		if out.LastScanAt == nil || at.After(*out.LastScanAt) {
			out.LastScanAt = &at
		}
	}
	for _, e := range f.expected {
		get(e.Proto, e.Port)
		out.Expected = append(out.Expected, e)
	}
	if f.proxy {
		get("tcp", 80)
		get("tcp", 443)
	}
	for _, r := range rows {
		// A scan result of closed or filtered, alone, is neither.
		if len(r.Observed) == 0 && len(r.Declared) == 0 {
			continue
		}
		switch {
		case len(r.Observed) > 0 && len(r.Declared) > 0:
			r.Status = "both"
		case len(r.Observed) > 0:
			r.Status = "observed"
		default:
			r.Status = "declared"
		}
		sort.Strings(r.Binds)
		out.Ports = append(out.Ports, *r)
	}
	sort.Slice(out.Ports, func(i, j int) bool {
		if out.Ports[i].Port != out.Ports[j].Port {
			return out.Ports[i].Port < out.Ports[j].Port
		}
		return out.Ports[i].Proto < out.Ports[j].Proto
	})
	sort.Slice(out.Expected, func(i, j int) bool { return out.Expected[i].Port < out.Expected[j].Port })
	for c, in := range f.ingress {
		out.Routes = append(out.Routes, RouteRow{Container: c, Level: in.Level, Detail: in.Detail, Source: in.Source})
	}
	sort.Slice(out.Routes, func(i, j int) bool { return out.Routes[i].Container < out.Routes[j].Container })
	return out
}

// refreshExposure reads a Server's listening ports now (Refresh).
func (m *Module) refreshExposure(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.visibleTo(ctx, u)(env) {
		platform.Error(w, 404, "Server not found")
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || !s.Live {
		platform.Error(w, 409, "Live reads are off; Servers are read in the background")
		return
	}
	t, err := m.targetOf(ctx, env)
	if err != nil {
		platform.Error(w, 409, errNoServer.Error())
		return
	}
	if m.Listen == nil {
		platform.Error(w, 409, "Listening ports are not read in this edition")
		return
	}
	var checked *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT checked_at FROM fw_exposure_hosts WHERE environment_id::text=$1`, env).Scan(&checked)
	if checked == nil || m.now().Sub(*checked) >= LiveMax {
		if err := m.readExposure(ctx, t); err != nil {
			platform.Error(w, 500, "Could not read the listening ports")
			return
		}
		m.evaluateAll(context.WithoutCancel(ctx))
	}
	w.WriteHeader(204)
}
