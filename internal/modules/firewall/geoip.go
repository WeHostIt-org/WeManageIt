package firewall

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// GeoIP and ASN data come from DB-IP's free "IP to Country Lite" and "IP
// to ASN Lite" databases, licensed under Creative Commons Attribution 4.0
// (https://db-ip.com, "IP Geolocation by DB-IP"). They are downloaded
// monthly when the settings turn GeoIP on, never bundled.
const (
	geoSource  = "DB-IP Lite (db-ip.com)"
	geoLicence = "CC BY 4.0"
	geoBase    = "https://download.db-ip.com/free/"
	// geoMaxDownload caps one compressed file.
	geoMaxDownload = 64 << 20
)

// geoRange is a range of addresses with its country, or ASN and owner.
type geoRange struct {
	lo, hi netip.Addr
	cc     string
	asn    int64
	org    string
}

// geoDB looks addresses up in sorted ranges.
type geoDB struct {
	country, asn []geoRange
}

func find(list []geoRange, a netip.Addr) *geoRange {
	i := sort.Search(len(list), func(i int) bool { return a.Less(list[i].lo) })
	if i == 0 {
		return nil
	}
	r := &list[i-1]
	if a.Compare(r.hi) <= 0 {
		return r
	}
	return nil
}

// lookup is an address's country code, ASN and AS organisation.
func (g *geoDB) lookup(a netip.Addr) (string, int64, string) {
	a = a.Unmap()
	cc, asn, org := "", int64(0), ""
	if r := find(g.country, a); r != nil {
		cc = r.cc
	}
	if r := find(g.asn, a); r != nil {
		asn, org = r.asn, r.org
	}
	return cc, asn, org
}

// parseGeoCSV reads a DB-IP Lite CSV: ip_start,ip_end,country for the
// country file, ip_start,ip_end,as_number,as_organization for the ASN one.
func parseGeoCSV(r io.Reader, kind string) ([]geoRange, error) {
	cr := csv.NewReader(bufio.NewReader(r))
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true
	var out []geoRange
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 3 {
			continue
		}
		lo, err1 := netip.ParseAddr(strings.TrimSpace(rec[0]))
		hi, err2 := netip.ParseAddr(strings.TrimSpace(rec[1]))
		if err1 != nil || err2 != nil || lo.Is4() != hi.Is4() || hi.Less(lo) {
			continue
		}
		g := geoRange{lo: lo.Unmap(), hi: hi.Unmap()}
		if kind == "country" {
			g.cc = strings.ToUpper(strings.TrimSpace(rec[2]))
			if len(g.cc) != 2 {
				continue
			}
		} else {
			n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(rec[2]), "AS"), 10, 64)
			if err != nil || n <= 0 {
				continue
			}
			g.asn = n
			if len(rec) > 3 {
				g.org = clip(strings.TrimSpace(rec[3]), 200)
			}
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].lo.Less(out[j].lo) })
	return out, nil
}

func gunzipCSV(data []byte, kind string) ([]geoRange, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return parseGeoCSV(io.LimitReader(zr, 1<<30), kind)
}

// geoLookup is the loaded database, or nil when GeoIP is off or empty.
func (m *Module) geoLookup() *geoDB {
	s, err := m.Settings(context.Background())
	if err != nil || !s.GeoIP {
		return nil
	}
	m.geoMu.RLock()
	defer m.geoMu.RUnlock()
	return m.geo
}

// Country is the country code of an address, or empty when it is unknown
// or GeoIP is off.
func (m *Module) Country(a netip.Addr) string {
	g := m.geoLookup()
	if g == nil {
		return ""
	}
	cc, _, _ := g.lookup(a)
	return cc
}

// loadGeo loads the stored databases into memory.
func (m *Module) loadGeo(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT kind,data FROM sec_geoip`)
	if err != nil {
		return
	}
	defer rows.Close()
	g := &geoDB{}
	n := 0
	for rows.Next() {
		var kind string
		var data []byte
		if rows.Scan(&kind, &data) != nil {
			continue
		}
		list, err := gunzipCSV(data, kind)
		if err != nil {
			slog.WarnContext(ctx, "Firewall: the stored GeoIP database does not read", "kind", kind, "error", err)
			continue
		}
		if kind == "country" {
			g.country = list
		} else {
			g.asn = list
		}
		n++
	}
	if n > 0 {
		m.geoMu.Lock()
		m.geo = g
		m.geoMu.Unlock()
	}
}

// GeoStatus is what the settings show about the databases.
type GeoStatus struct {
	Kind      string    `json:"kind"`
	Release   string    `json:"release"`
	Source    string    `json:"source"`
	Licence   string    `json:"licence"`
	Ranges    int       `json:"ranges"`
	FetchedAt time.Time `json:"fetchedAt"`
}

func (m *Module) geoStatus(ctx context.Context) []GeoStatus {
	out := []GeoStatus{}
	rows, err := m.DB.Query(ctx, `SELECT kind,release,source,licence,ranges,fetched_at FROM sec_geoip ORDER BY kind DESC`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var g GeoStatus
		if rows.Scan(&g.Kind, &g.Release, &g.Source, &g.Licence, &g.Ranges, &g.FetchedAt) == nil {
			out = append(out, g)
		}
	}
	return out
}

// geoDue reports whether the databases should be downloaded again: none
// yet, or older than 32 days.
func (m *Module) geoDue(ctx context.Context) bool {
	var oldest *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT min(fetched_at) FROM sec_geoip`).Scan(&oldest)
	return oldest == nil || m.now().Sub(*oldest) > 32*24*time.Hour
}

// refreshGeo downloads this month's databases (last month's when this
// month's is not out yet) and keeps them. force downloads even when the
// stored ones are recent.
func (m *Module) refreshGeo(ctx context.Context, force bool) error {
	s, err := m.Settings(ctx)
	if err != nil {
		return err
	}
	if !s.GeoIP {
		return errors.New("Turn GeoIP on in the firewall settings first")
	}
	if !force && !m.geoDue(ctx) {
		return nil
	}
	base := geoBase
	if s.GeoIPMirror != "" {
		base = strings.TrimSuffix(s.GeoIPMirror, "/") + "/"
	}
	fetch := m.Fetch
	if fetch == nil {
		fetch = guardedFetch
	}
	for _, kind := range []string{"country", "asn"} {
		var data []byte
		var release string
		var lastErr error
		for _, month := range []time.Time{m.now().UTC(), m.now().UTC().AddDate(0, -1, 0)} {
			release = month.Format("2006-01")
			data, lastErr = fetch(ctx, base+"dbip-"+kind+"-lite-"+release+".csv.gz")
			if lastErr == nil {
				break
			}
		}
		if lastErr != nil {
			return fmt.Errorf("Could not download the %s database: %w", kind, lastErr)
		}
		list, err := gunzipCSV(data, kind)
		if err != nil || len(list) == 0 {
			return fmt.Errorf("The %s database does not read as DB-IP's CSV", kind)
		}
		sum := sha256.Sum256(data)
		if _, err = m.DB.Exec(ctx, `INSERT INTO sec_geoip(kind,release,source,licence,sha256,ranges,fetched_at,data) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(kind) DO UPDATE SET release=EXCLUDED.release,source=EXCLUDED.source,licence=EXCLUDED.licence,sha256=EXCLUDED.sha256,ranges=EXCLUDED.ranges,fetched_at=EXCLUDED.fetched_at,data=EXCLUDED.data`,
			kind, release, geoSource, geoLicence, hex.EncodeToString(sum[:]), len(list), m.now(), data); err != nil {
			return err
		}
	}
	m.loadGeo(ctx)
	return nil
}

// guardedFetch downloads over HTTPS, refusing private, loopback and
// metadata addresses after name resolution.
func guardedFetch(ctx context.Context, u string) ([]byte, error) {
	dialer := netguard.Guard(&net.Dialer{Timeout: 15 * time.Second, Control: func(_, addr string, _ syscall.RawConn) error {
		h, _, err := net.SplitHostPort(addr)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(h)
		if err != nil || probe.IsPrivate(ip) || probe.IsMetadata(ip) {
			return errors.New("refusing a private address")
		}
		return nil
	}})
	client := &http.Client{Timeout: 5 * time.Minute, Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, TLSHandshakeTimeout: 15 * time.Second},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) > 3 {
				return errors.New("redirect refused")
			}
			return nil
		}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "WeManageIt")
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, geoMaxDownload+1))
	if err == nil && len(b) > geoMaxDownload {
		err = errors.New("file too large")
	}
	return b, err
}

func (m *Module) updateGeo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Minute)
	defer cancel()
	err := m.refreshGeo(ctx, true)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.geoip.update", "firewall", outcome, map[string]any{"source": geoSource}))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, m.geoStatus(ctx))
}
