package compliance

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// DialFunc connects to an endpoint (through the probe guard).
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// weakSuites are cipher suites a server should not offer: Go's insecure
// list (RC4, 3DES, NULL) and the CBC and non-forward-secret suites.
var weakSuites = func() []uint16 {
	ids := []uint16{}
	for _, s := range tls.InsecureCipherSuites() {
		ids = append(ids, s.ID)
	}
	for _, s := range tls.CipherSuites() {
		if strings.Contains(s.Name, "_CBC_") || strings.HasPrefix(s.Name, "TLS_RSA_") {
			ids = append(ids, s.ID)
		}
	}
	return ids
}()

// ProbeTLS observes an endpoint's TLS posture with at most 12 handshakes:
// the certificate and chain, the protocol versions it accepts, weak cipher
// suites, OCSP stapling and, for HTTPS, Strict-Transport-Security.
func ProbeTLS(ctx context.Context, dial DialFunc, host string, port int, roots *x509.CertPool, now time.Time) (TLSObservation, error) {
	obs := TLSObservation{Protocols: map[string]bool{}, WeakCiphers: []string{}}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	handshake := func(cfg *tls.Config) (tls.ConnectionState, error) {
		hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		raw, err := dial(hctx, "tcp", addr)
		if err != nil {
			return tls.ConnectionState{}, err
		}
		defer raw.Close()
		_ = raw.SetDeadline(time.Now().Add(10 * time.Second))
		cfg.ServerName = host
		cfg.InsecureSkipVerify = true // verified below, so a bad chain is reported, not a failure
		c := tls.Client(raw, cfg)
		if err := c.HandshakeContext(hctx); err != nil {
			return tls.ConnectionState{}, err
		}
		return c.ConnectionState(), nil
	}
	state, err := handshake(&tls.Config{MinVersion: tls.VersionTLS10})
	if err != nil {
		return obs, fmt.Errorf("TLS handshake with %s failed: %w", addr, err)
	}
	if len(state.PeerCertificates) > 0 {
		leaf := state.PeerCertificates[0]
		cf := &CertificateFacts{NotAfter: leaf.NotAfter.UTC(), Subject: leaf.Subject.String(), Issuer: leaf.Issuer.String(), Names: leaf.DNSNames,
			SignatureAlgorithm: leaf.SignatureAlgorithm.String(), OCSPServer: len(leaf.OCSPServer) > 0, SelfSigned: leaf.Subject.String() == leaf.Issuer.String()}
		if cf.Names == nil {
			cf.Names = []string{}
		}
		cf.DaysLeft = int(leaf.NotAfter.Sub(now).Hours() / 24)
		cf.HostnameMatch = leaf.VerifyHostname(host) == nil
		inter := x509.NewCertPool()
		for _, c := range state.PeerCertificates[1:] {
			inter.AddCert(c)
		}
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: now}); err != nil {
			cf.TrustError = err.Error()
		} else {
			cf.Trusted = true
		}
		switch k := leaf.PublicKey.(type) {
		case *rsa.PublicKey:
			cf.KeyType, cf.KeyBits = "RSA", k.N.BitLen()
		case *ecdsa.PublicKey:
			cf.KeyType, cf.KeyBits = "ECDSA", k.Curve.Params().BitSize
		case ed25519.PublicKey:
			cf.KeyType, cf.KeyBits = "Ed25519", 256
		default:
			cf.KeyType = fmt.Sprintf("%T", k)
		}
		obs.Certificate = cf
	}
	obs.OCSPStapled = len(state.OCSPResponse) > 0
	for name, v := range map[string]uint16{"tls10": tls.VersionTLS10, "tls11": tls.VersionTLS11, "tls12": tls.VersionTLS12, "tls13": tls.VersionTLS13} {
		_, err := handshake(&tls.Config{MinVersion: v, MaxVersion: v})
		obs.Protocols[name] = err == nil
	}
	// Weak suites: offer only weak ones over TLS 1.2 (1.3 has none), and
	// drop each accepted one to find the next.
	offer := slices.Clone(weakSuites)
	for i := 0; i < 4 && len(offer) > 0; i++ {
		st, err := handshake(&tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS12, CipherSuites: offer})
		if err != nil {
			break
		}
		obs.WeakCiphers = append(obs.WeakCiphers, tls.CipherSuiteName(st.CipherSuite))
		offer = slices.DeleteFunc(offer, func(id uint16) bool { return id == st.CipherSuite })
	}
	if port == 443 || port == 8443 {
		obs.HTTP = probeHSTS(ctx, dial, host, port)
	}
	return obs, nil
}

var maxAge = regexp.MustCompile(`(?i)max-age\s*=\s*"?(\d+)`)

func probeHSTS(ctx context.Context, dial DialFunc, host string, port int) HTTPFacts {
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: dial, TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: host}, DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+net.JoinHostPort(host, strconv.Itoa(port))+"/", nil)
	if err != nil {
		return HTTPFacts{}
	}
	req.Header.Set("User-Agent", "WeManageIt-compliance")
	res, err := client.Do(req)
	if err != nil {
		return HTTPFacts{}
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	h := res.Header.Get("Strict-Transport-Security")
	out := HTTPFacts{Checked: true, HSTS: h != ""}
	if m := maxAge.FindStringSubmatch(h); m != nil {
		out.HSTSMaxAge, _ = strconv.Atoi(m[1])
	}
	return out
}

// Endpoint is a TLS endpoint compliance checks.
type Endpoint struct {
	ID          string `json:"id"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	Source      string `json:"source"`
	Vantage     string `json:"vantage,omitempty"`
	Internal    bool   `json:"internal"`
	Environment string `json:"environmentId,omitempty"`
	Excluded    bool   `json:"excluded"`
	Posture     *Scan  `json:"posture,omitempty"`
	DaysLeft    *int   `json:"daysLeft,omitempty"`
	CreatedBy   string `json:"createdBy,omitempty"`
}

// EndpointInput adds an endpoint by hand.
type EndpointInput struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Vantage  string `json:"vantage"`
	Internal bool   `json:"internal"`
}

var hostname = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// syncEndpoints records discovered endpoints and forgets discovered ones
// that are gone; added ones stay.
func (m *Module) syncEndpoints(ctx context.Context) error {
	if m.Endpoints == nil {
		return nil
	}
	found, err := m.Endpoints(ctx)
	if err != nil {
		return err
	}
	keep := []string{}
	for _, e := range found {
		host := strings.ToLower(strings.TrimSuffix(e.Host, "."))
		if !hostname.MatchString(host) && net.ParseIP(host) == nil {
			continue
		}
		if e.Port == 0 {
			e.Port = 443
		}
		keep = append(keep, host+":"+strconv.Itoa(e.Port))
		if _, err = m.DB.Exec(ctx, `INSERT INTO compliance_endpoints(id,host,port,source,internal,environment_id) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(host,port) DO UPDATE SET source=CASE WHEN compliance_endpoints.source='manual' THEN 'manual' ELSE excluded.source END,
 internal=compliance_endpoints.internal OR excluded.internal,environment_id=COALESCE(compliance_endpoints.environment_id,excluded.environment_id)`,
			platform.ID(), host, e.Port, e.Source, e.Internal, nullable(e.Environment)); err != nil {
			return err
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM compliance_endpoints WHERE source<>'manual' AND NOT (host||':'||port)=ANY($1)`, keep)
	return err
}

func (m *Module) endpointList(ctx context.Context, sync bool) ([]Endpoint, error) {
	if sync {
		_ = m.syncEndpoints(ctx)
	}
	s, _ := m.Settings(ctx)
	rows, err := m.DB.Query(ctx, `SELECT id::text,host,port,source,vantage,internal,COALESCE(environment_id::text,''),created_by FROM compliance_endpoints ORDER BY host,port`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Endpoint{}
	for rows.Next() {
		var e Endpoint
		if err = rows.Scan(&e.ID, &e.Host, &e.Port, &e.Source, &e.Vantage, &e.Internal, &e.Environment, &e.CreatedBy); err != nil {
			return nil, err
		}
		e.Excluded = slices.Contains(s.ExcludedEndpoints, e.Host+":"+strconv.Itoa(e.Port))
		out = append(out, e)
	}
	return out, rows.Err()
}

func (m *Module) endpoints(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx := r.Context()
	list, err := m.endpointList(ctx, true)
	if err != nil {
		platform.Error(w, 500, "Could not load endpoints")
		return
	}
	reach := reachOf(r)
	out := []Endpoint{}
	for _, e := range list {
		if e.Environment != "" && !platform.Everything(reach) && !reach("server", e.Environment) {
			continue
		}
		key := EndpointKey(e.Host, e.Port)
		if s, err := scanScan(m.DB.QueryRow(ctx, `SELECT `+scanColumns+` FROM compliance_scans WHERE asset=$1 AND benchmark_id='tls-endpoints' ORDER BY started_at DESC LIMIT 1`, key)); err == nil {
			e.Posture = &s
		}
		var days int
		if m.DB.QueryRow(ctx, `SELECT (facts->'tls'->'certificate'->>'daysLeft')::int FROM compliance_facts WHERE asset=$1`, key).Scan(&days) == nil {
			e.DaysLeft = &days
		}
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addEndpoint(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	var in EndpointInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Host = strings.ToLower(strings.TrimSpace(in.Host))
	if in.Port == 0 {
		in.Port = 443
	}
	if (!hostname.MatchString(in.Host) && net.ParseIP(in.Host) == nil) || in.Port < 1 || in.Port > 65535 {
		platform.Error(w, 400, "Give a host name or address and a port")
		return
	}
	u := platform.CurrentUser(r)
	if in.Internal && u.Role != "admin" {
		platform.Error(w, 403, "Administrators mark endpoints internal (reachable on private addresses)")
		return
	}
	ctx := r.Context()
	id := platform.ID()
	if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_endpoints(id,host,port,source,vantage,internal,created_by) VALUES($1,$2,$3,'manual',$4,$5,$6)
 ON CONFLICT(host,port) DO UPDATE SET source='manual',vantage=excluded.vantage,internal=excluded.internal`, id, in.Host, in.Port, in.Vantage, in.Internal, u.Username); err != nil {
		platform.Error(w, 500, "Could not add the endpoint")
		return
	}
	platform.Audit(m.DB, r, "compliance.endpoint.add", in.Host+":"+strconv.Itoa(in.Port), "success")
	var e Endpoint
	_ = m.DB.QueryRow(ctx, `SELECT id::text,host,port,source,vantage,internal,COALESCE(environment_id::text,''),created_by FROM compliance_endpoints WHERE host=$1 AND port=$2`, in.Host, in.Port).
		Scan(&e.ID, &e.Host, &e.Port, &e.Source, &e.Vantage, &e.Internal, &e.Environment, &e.CreatedBy)
	platform.JSON(w, 201, e)
}

func (m *Module) removeEndpoint(w http.ResponseWriter, r *http.Request) {
	if !operator(w, r) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM compliance_endpoints WHERE id::text=$1 AND source='manual'`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Added endpoint not found; discovered endpoints are excluded in the settings instead")
		return
	}
	platform.Audit(m.DB, r, "compliance.endpoint.remove", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// scanEndpoint checks one endpoint's TLS posture.
func (m *Module) scanEndpoint(ctx context.Context, asset AssetInfo, only, checks []string, jobID string, out io.Writer) error {
	if m.Probe == nil {
		return errors.New("TLS checks are unavailable")
	}
	hostPort := strings.TrimPrefix(asset.Key, "endpoint:")
	i := strings.LastIndex(hostPort, ":")
	if i < 0 {
		return errors.New("Invalid endpoint")
	}
	host := hostPort[:i]
	port, _ := strconv.Atoi(hostPort[i+1:])
	var internal bool
	_ = m.DB.QueryRow(ctx, `SELECT internal FROM compliance_endpoints WHERE host=$1 AND port=$2`, host, port).Scan(&internal)
	benches, from, err := m.benchmarksFor(ctx, asset, only)
	if err != nil {
		return err
	}
	s, _ := m.Settings(ctx)
	obs, probeErr := m.Probe(ctx, host, port, internal)
	facts := map[string]any{"tls": plain(obs)}
	errs := map[string]string{}
	_, fromPlugins := splitFamilies(families(benches))
	m.addPluginFacts(ctx, asset.Key, fromPlugins, facts, errs)
	if probeErr == nil {
		m.keepFacts(ctx, asset.Key, asset.Environment, facts)
	}
	for _, b := range benches {
		b = limitChecks(b, checks)
		params := map[string]any{"failDays": s.TLS.FailDays, "warnDays": s.TLS.WarnDays, "profile": s.TLS.Profile}
		if probeErr != nil {
			_, _ = m.storeScan(ctx, from[b.ID], jobID, b, asset, "tls", "", "", nil, nil, probeErr)
			continue
		}
		results := m.runBenchmark(ctx, b, integers(facts).(map[string]any), errs, params, asset)
		if _, err := m.storeScan(ctx, from[b.ID], jobID, b, asset, "tls", "", digestOf(facts), nil, results, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: %s\n", hostPort, summarize(results))
	}
	if probeErr != nil {
		return probeErr
	}
	if len(checks) == 0 {
		key := asset.Key
		_ = m.evaluateContinuous(ctx, []string{"endpoint"}, func(a AssetInfo) bool { return a.Key == key }, jobID, out)
	}
	return nil
}
