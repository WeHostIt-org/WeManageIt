package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/platform/timing"
)

// pending is a task from queueing until it ends. Its hand-over and lease
// (m.mu guards these fields):
//
//	queued     delivered=false: the next poll of its agent takes it; a
//	           poll whose request is already gone takes nothing
//	handed     delivered, not confirmed: a poll answered it to instance
//	           (one process of the agent) at deliveredAt. An agent that
//	           reports SafeReoffer starts nothing before Core confirms its
//	           first lease, so if none follows within handover.timeout the
//	           task is queued again (same ID), at most handover.offers
//	           times, and then fails as never run. Terminals, whose single
//	           accepted WebSocket is their confirmation, are offered again
//	           the same way. Any other agent may already run it and might
//	           run it twice: it is never offered again, and fails after
//	           handover.lease with its outcome unknown
//	running    confirmed by the first lease or result Core accepted from
//	           instance (from any other process: 410); every lease or
//	           result renews it (heard); with none for handover.lease it
//	           fails with its outcome unknown
//	ended      its context is done (finished, canceled, failed, offline or
//	           past its deadline) and it leaves m.tasks
//
// Whoever waits for it waits on results and ctx; every way out of running
// ends ctx with a cause (see failed), so no wait outlives the task. A task
// Core gave up on with its outcome unknown leaves a doubt: the same
// operation on that server waits until the agent reported or its grace is
// over (see awaitDoubt).
type pending struct {
	agent  string
	task   agentprotocol.Task
	ctx    context.Context
	cancel context.CancelFunc
	// fail ends the task with an error its waiters return.
	fail        func(error)
	delivered   bool
	deliveredAt time.Time
	offers      int
	// gone counts offers whose poll was gone as it was answered: they do
	// not count as offers, up to goneOffers of them.
	gone int
	// instance is the agent process the task was last offered to, and
	// capable whether it reports SafeReoffer.
	instance string
	capable  bool
	acked    bool
	heard    time.Time
	results  chan agentprotocol.Result
	sequence int
	resultMu sync.Mutex
	// terminal receives the agent's terminal connection for terminal
	// tasks; socket is set once one was accepted.
	terminal chan terminalHandoff
	socket   bool
	// artifact is a local file the agent may download for this task.
	artifact string
	// assist is set for the tunnel to a screen its person shares.
	assist bool
}

// Transport says how an agent request reached Core: "mtls" (TLS with the
// agent's certificate, verified in the handshake), "tls" (TLS to Core, no
// client certificate: an older agent), "proxy" (plain HTTP from a reverse
// proxy that says it terminated HTTPS), "local" (plain HTTP from this
// machine) or "plain" (plain HTTP over the network).
func Transport(r *http.Request) string {
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		return "mtls"
	}
	return platform.RequestTransport(r)
}

// authenticate verifies a signed agent request and records what the agent
// reports with it (its version, container, trust in Core's certificate…)
// and that it was seen.
func (m *Module) authenticate(r *http.Request, body []byte) (string, error) {
	return m.authenticateFor(r, body, false)
}

// authenticateFor is authenticate; renewal allows an expired certificate
// within the renewal grace (see verify).
func (m *Module) authenticateFor(r *http.Request, body []byte, renewal bool) (string, error) {
	id, err := m.verify(r, body, renewal)
	if err != nil {
		return "", err
	}
	// The version and platform it reports, when well formed.
	agentVersion, platform := r.Header.Get("X-WMI-Agent-Version"), r.Header.Get("X-WMI-Agent-Platform")
	if !versionPattern.MatchString(agentVersion) {
		agentVersion = ""
	}
	if !versionPattern.MatchString(platform) {
		platform = ""
	}
	// And the container it runs in with its image, for in-app upgrades.
	container, image := r.Header.Get("X-WMI-Agent-Container"), r.Header.Get("X-WMI-Agent-Image")
	if !containerPattern.MatchString(container) || (image != "" && !imagePattern.MatchString(image)) {
		container, image = "", ""
	}
	// What it trusts for Core's certificate (Agent Trust); a request that
	// arrived means it verified the certificate, so a reported problem is
	// over. How it is installed and its last native upgrade's outcome.
	trust := r.Header.Get("X-WMI-Agent-Trust")
	if !agentprotocol.ValidTrust(trust) {
		trust = ""
	}
	install := r.Header.Get("X-WMI-Agent-Install")
	if install != agentprotocol.InstallSystemd && install != agentprotocol.InstallWindows {
		install = ""
	}
	// Whether it runs with -docker-restricted: "docker" or "none"; an
	// agent that reports a version but not this is from before it.
	var restricted *bool
	switch r.Header.Get("X-WMI-Agent-Restrictions") {
	case "docker":
		restricted = new(bool)
		*restricted = true
	case "none":
		restricted = new(bool)
	}
	note := r.Header.Get("X-WMI-Agent-Upgrade")
	if !upgradeNotePattern.MatchString(note) {
		note = ""
	}
	// The opt-in options it runs with; nil (unknown) for an agent that
	// reports a version but not these, which is from before them.
	options, ok := agentprotocol.ParseOptions(r.Header.Get("X-WMI-Agent-Options"))
	if !ok {
		options = nil
	}
	// The tenant workload policy version it enforces; nil for an agent
	// from before tenant work, which then never receives it.
	var tenancyPolicy *int
	if v, err := strconv.Atoi(r.Header.Get("X-WMI-Agent-Tenancy")); err == nil && v > 0 && v < 1000 {
		tenancyPolicy = &v
	}
	// Where it connected from, when it reached Core's own TLS directly
	// (Firewall Exposure's ownership proof); behind a proxy it is not kept.
	transport := Transport(r)
	var peer *string
	if p, ok := peerAddress(r, transport); ok {
		peer = &p
	}
	// With batching on, a request that reports nothing new only refreshes
	// the agent's last-seen time in Valkey, for the next batched write;
	// what it reports is written at once when it changed, and at least
	// every fullSeenWrite (seenWrite).
	report := seenReport(agentVersion, platform, container, image, transport, trust, install, note, restricted, options, peer, tenancyPolicy)
	if m.seenBatched(r.Context(), id, report) {
		return id, nil
	}
	// The owning tenant is only needed for batching. Without batching it
	// is not asked for, so the request does not depend on tenant_id,
	// which only the tenancy migration of a whole Core adds. An unknown
	// tenant (NULL, or 0 here) means only that the next request writes
	// directly again.
	var owner *int64
	returning := "0::bigint"
	if m.Perf.SeenBatching() {
		returning = "tenant_id"
	}
	err = m.DB.QueryRow(r.Context(), `UPDATE agents SET last_seen=now(),version=CASE WHEN $2<>'' THEN $2 ELSE version END,platform=CASE WHEN $3<>'' THEN $3 ELSE platform END,
 container=CASE WHEN $4<>'' THEN $4 ELSE container END,image=CASE WHEN $4<>'' THEN $5 ELSE image END,transport=$6,
 mtls_seen=CASE WHEN $6='mtls' THEN now() ELSE mtls_seen END,trust_mode=CASE WHEN $7<>'' THEN $7 ELSE trust_mode END,trust_problem='',
 install=CASE WHEN $2<>'' THEN $8 ELSE install END,upgrade_note=CASE WHEN $2<>'' THEN $9 ELSE upgrade_note END,
 docker_restricted=CASE WHEN $2<>'' THEN $10 ELSE docker_restricted END,options=CASE WHEN $2<>'' THEN $11::text[] ELSE options END,profile=CASE WHEN $2='' OR $11::text[] IS NULL THEN profile WHEN 'workstation'=ANY($11::text[]) THEN 'workstation' ELSE 'server' END,
 peer_address=CASE WHEN $12::text IS NOT NULL THEN $12::inet ELSE peer_address END,peer_seen=CASE WHEN $12::text IS NOT NULL THEN now() ELSE peer_seen END,
 tenancy_policy=CASE WHEN $2<>'' THEN $13::integer ELSE tenancy_policy END WHERE id=$1 AND NOT revoked RETURNING `+returning,
		id, agentVersion, platform, container, image, transport, trust, install, note, restricted, options, peer, tenancyPolicy).Scan(&owner)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Revoked as this request arrived: nothing was recorded.
		m.seenWrites.Delete(id)
	case err != nil:
		return "", errBusy
	default:
		var t tenant.ID
		if owner != nil {
			t = tenant.ID(*owner)
		}
		m.seenWrites.Store(id, seenWrite{report: report, tenant: t, at: time.Now()})
	}
	return id, nil
}

// fullSeenWrite is how often what an agent reports is written although it
// did not change: it keeps the times that come with it (when it last used
// mutual TLS, and from where) current, and clears a reported trust problem.
// It stays well below the 60-second online window, so the agents table's
// last_seen, which task dispatch, running-task supervision and host
// scripts read, never lets that window pass while an agent is connected,
// even when Valkey loses every batched time.
const fullSeenWrite = 20 * time.Second

// seenWrite is what this Core last wrote to the agents table for an agent.
type seenWrite struct {
	report string
	tenant tenant.ID
	at     time.Time
}

// seenReport is what an agent request reports, as one comparable string.
func seenReport(version, platform, container, image, transport, trust, install, note string, restricted *bool, options []string, peer *string, tenancyPolicy *int) string {
	r, p, t := "-", "-", "-"
	if restricted != nil {
		r = strconv.FormatBool(*restricted)
	}
	if peer != nil {
		p = *peer
	}
	if tenancyPolicy != nil {
		t = strconv.Itoa(*tenancyPolicy)
	}
	o := "-"
	if options != nil {
		o = strings.Join(options, ",")
	}
	return strings.Join([]string{version, platform, container, image, transport, trust, install, note, r, o, p, t}, "\x00")
}

// seenBatched keeps a verified agent request's last-seen time in Valkey
// instead of writing the agents table, when batching is on, this Core
// wrote the agent's row less than fullSeenWrite ago and the request
// reports nothing new. It reports false when the caller must write.
func (m *Module) seenBatched(ctx context.Context, id, report string) bool {
	if !m.Perf.SeenBatching() {
		return false
	}
	v, ok := m.seenWrites.Load(id)
	if !ok {
		return false
	}
	last := v.(seenWrite)
	if last.report != report || time.Since(last.at) >= fullSeenWrite {
		return false
	}
	return m.Perf.Seen(ctx, last.tenant, id, time.Now())
}

// WriteSeen writes a batch of last-seen times kept in Valkey
// (perfcache.Layer.FlushSeen): never earlier than the row's time, never
// later than the database's clock (a time ahead of it is written as now),
// never for a revoked agent, and only for agents of the batch's tenant. It
// returns the agents it wrote. An agent it did not write (moved to another
// tenant, revoked or removed since) gets a full write at its next request.
func (m *Module) WriteSeen(ctx context.Context, p perfcache.Pending) ([]string, error) {
	rows, err := m.DB.Query(ctx, `UPDATE agents a SET last_seen=GREATEST(a.last_seen,LEAST(v.at,now())) FROM unnest($1::uuid[],$2::timestamptz[]) v(id,at)
 WHERE a.id=v.id AND a.tenant_id=$3 AND NOT a.revoked RETURNING a.id::text`, p.IDs, p.At, int64(p.Tenant))
	if err != nil {
		return nil, err
	}
	written, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	done := map[string]bool{}
	for _, id := range written {
		done[strings.ToLower(id)] = true
	}
	for _, id := range p.IDs {
		if !done[strings.ToLower(id)] {
			m.seenWrites.Delete(strings.ToLower(id))
			m.seenWrites.Delete(id)
		}
	}
	return written, nil
}

// errBusy is a verified request Core could not finish checking because its
// database did not answer (it is overloaded, or the agent gave up on the
// request): the agent is answered 503 and tries again, rather than 401,
// which would say its identity was refused.
var errBusy = errors.New("Core is busy; try again")

// refuseAgent answers an agent request that failed authentication.
func refuseAgent(w http.ResponseWriter, err error) {
	if errors.Is(err, errBusy) {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 503, err.Error())
		return
	}
	platform.Error(w, 401, err.Error())
}

// nonceCleanup is when expired nonces were last deleted: once a minute is
// enough, and deleting with every request added to the load it was under.
var nonceCleanup struct {
	sync.Mutex
	last time.Time
}

// upgradeNotePattern is a native upgrade's outcome as the agent reports it.
var upgradeNotePattern = regexp.MustCompile(`^[0-9a-f-]{36}:(rolled-back|failed)$`)

// verify checks a signed agent request: its certificate from the agent
// authority, its signature, its connection (mutual TLS when required) and
// that its nonce is fresh. It records nothing else.
func (m *Module) verify(r *http.Request, body []byte, renewal bool) (string, error) {
	invalid := errors.New("Invalid or revoked agent identity")
	timestamp, err := strconv.ParseInt(r.Header.Get("X-WMI-Time"), 10, 64)
	if err != nil || time.Since(time.Unix(timestamp, 0)) > 2*time.Minute || time.Until(time.Unix(timestamp, 0)) > 2*time.Minute {
		return "", invalid
	}
	nonce := r.Header.Get("X-WMI-Nonce")
	if len(nonce) != 32 {
		return "", invalid
	}
	der, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WMI-Certificate"))
	if err != nil {
		return "", invalid
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return "", invalid
	}
	// An expired certificate may only renew, within the grace an
	// administrator set (Settings → HTTPS → Agent Certificates), and only
	// the Server's newest one; it is checked as of just before it expired.
	expired := time.Now().After(cert.NotAfter)
	grace := 0
	if expired {
		_ = m.DB.QueryRow(r.Context(), `SELECT renew_grace_days FROM agent_trust`).Scan(&grace)
		if !renewal || grace <= 0 || time.Since(cert.NotAfter) > time.Duration(grace)*24*time.Hour {
			return "", invalid
		}
	}
	if err = m.verifyChain(cert, expired); err != nil {
		return "", invalid
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", invalid
	}
	signature, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WMI-Signature"))
	if err != nil || !ed25519.Verify(pub, agentprotocol.Message(r, body), signature) {
		return "", invalid
	}
	// With mutual TLS, the connection must belong to the agent that signed
	// the request. The handshake verified its certificate against the agent
	// authority; it may be the previous one for a while after a renewal,
	// on a connection opened before it.
	transport := Transport(r)
	if transport == "mtls" {
		peer := r.TLS.PeerCertificates[0]
		if !bytes.Equal(peer.Raw, der) && (peer.Subject.CommonName != cert.Subject.CommonName || len(r.TLS.VerifiedChains) == 0) {
			return "", invalid
		}
	}
	var id string
	var mtlsOnly bool
	// A certificate is good only for the tenant the server belongs to.
	if expired {
		err = m.DB.QueryRow(r.Context(), `SELECT a.id,false FROM agents a JOIN agent_certificates c ON c.agent_id=a.id WHERE c.serial=$1 AND a.id::text=$2 AND NOT a.revoked AND c.for_tenant IS NOT DISTINCT FROM a.for_tenant
 AND c.expires_at>now()-make_interval(days=>$3) AND c.expires_at=(SELECT max(expires_at) FROM agent_certificates WHERE agent_id=a.id)`, cert.SerialNumber.String(), cert.Subject.CommonName, grace).Scan(&id, &mtlsOnly)
	} else {
		err = m.DB.QueryRow(r.Context(), `SELECT a.id,a.require_mtls AND a.mtls_seen IS NOT NULL FROM agents a JOIN agent_certificates c ON c.agent_id=a.id WHERE c.serial=$1 AND a.id::text=$2 AND NOT a.revoked AND c.for_tenant IS NOT DISTINCT FROM a.for_tenant AND c.expires_at>now()`, cert.SerialNumber.String(), cert.Subject.CommonName).Scan(&id, &mtlsOnly)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", invalid
	}
	if err != nil {
		return "", errBusy
	}
	// An agent that has connected with its client certificate and is set to
	// require it may not fall back to TLS without one (as through a proxy
	// that strips it, or a stolen key used elsewhere).
	if mtlsOnly && transport != "mtls" {
		return "", errors.New("This server must connect with its client certificate (mutual TLS)")
	}
	// Keep replay protection across Core restarts. A nonce is consumed only after
	// the certificate and signature have been verified.
	_, err = m.DB.Exec(r.Context(), `INSERT INTO agent_nonces VALUES($1,now()+interval '5 minutes')`, nonce)
	if pe := (*pgconn.PgError)(nil); errors.As(err, &pe) && pe.Code == "23505" {
		return "", invalid // a replayed request
	}
	if err != nil {
		return "", errBusy
	}
	nonceCleanup.Lock()
	due := time.Since(nonceCleanup.last) > time.Minute
	if due {
		nonceCleanup.last = time.Now()
	}
	nonceCleanup.Unlock()
	if due {
		_, _ = m.DB.Exec(r.Context(), `DELETE FROM agent_nonces WHERE expires_at<now()`)
	}
	return id, nil
}
func (m *Module) authenticated(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// Headers first (Security 18): a request without a fresh, well-formed
	// signature from a certificate the agent authority issued is refused
	// before its body is read, so anyone reaching Core cannot make it
	// buffer large bodies.
	cert, err := m.preverify(r)
	if err != nil {
		platform.Error(w, 401, err.Error())
		return
	}
	limit := int64(512 << 10)
	large := false
	switch r.PathValue("action") {
	case "checkin":
		limit, large = 16<<20, true // snapshots of large hosts
	case "telemetry":
		limit, large = agentprotocol.MaxTelemetryBody, true
	}
	if r.PathValue("action") == "checkin" && !m.limits().checkins.allow(cert.Subject.CommonName, time.Now()) {
		w.Header().Set("Retry-After", "30")
		platform.Error(w, 429, "Too many check-ins from this server")
		return
	}
	// Large bodies are read a bounded number at a time.
	if large {
		select {
		case m.limits().bodies <- struct{}{}:
			defer func() { <-m.limits().bodies }()
		default:
			w.Header().Set("Retry-After", "5")
			platform.Error(w, 503, "Core is busy; try again")
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		platform.Error(w, 413, "Agent request too large")
		return
	}
	// An agent that cannot verify Core's certificate says so on a
	// connection it does not trust for anything else: it is verified, but
	// not recorded as seen.
	if r.PathValue("action") == "trust-problem" {
		id, err := m.verify(r, body, false)
		if err != nil {
			refuseAgent(w, err)
			return
		}
		m.trustProblem(w, r, id, body)
		return
	}
	id, err := m.authenticateFor(r, body, r.PathValue("action") == "renew")
	if err != nil {
		refuseAgent(w, err)
		return
	}
	switch r.PathValue("action") {
	case "checkin":
		m.checkin(w, r, id, body)
	case "poll":
		var in agentprotocol.Poll
		_ = json.Unmarshal(body, &in)
		in.Instance = clip(in.Instance, 64)
		// An agent that runs other collection settings than Core's gets
		// them as a task, which this poll delivers.
		m.observeCheck(id, in.Observe)
		m.keepSecretRoot(r.Context(), id, in.SecretFiles)
		// An agent holds at most a few long polls (its task slots).
		if !m.limits().pollStart(id) {
			w.Header().Set("Retry-After", "5")
			platform.Error(w, 429, "Too many open polls from this server")
			return
		}
		defer m.limits().pollEnd(id)
		m.poll(w, r, id, in)
	case "telemetry":
		m.telemetry(w, r, id, body)
	case "result":
		var result agentprotocol.Result
		if json.Unmarshal(body, &result) != nil || len(result.Body) > 256<<10 {
			platform.Error(w, 400, "Invalid result")
			return
		}
		m.result(w, r, id, result)
	case "lease":
		var in agentprotocol.Lease
		if json.Unmarshal(body, &in) != nil {
			platform.Error(w, 400, "Invalid lease")
			return
		}
		m.mu.Lock()
		p := m.tasks[in.ID]
		// Only the process the task was offered to may have it: a lease from
		// another one (it was offered again elsewhere) is refused, and that
		// process drops the task unstarted.
		valid := p != nil && p.agent == id && p.ctx.Err() == nil && p.instance == clip(in.Instance, 64)
		if valid {
			p.heardFrom()
		} else {
			m.heardLate(id, in.ID, false)
		}
		m.mu.Unlock()
		if !valid {
			platform.Error(w, 410, "Operation is no longer active")
			return
		}
		platform.JSON(w, 200, map[string]bool{"ok": true})
	case "artifact":
		m.artifact(w, id, body)
	case "renew":
		var in struct{ CSR string }
		if json.Unmarshal(body, &in) != nil {
			platform.Error(w, 400, "Invalid renewal")
			return
		}
		m.renew(w, r, id, in.CSR)
	case "trust":
		// What the agent trusts Core with: its HTTPS authority (which may
		// change, as when the local authority is rotated) and the task key,
		// which agents pin once and never replace from this answer, and
		// which authorities to trust (Agent Trust).
		// The answer is signed with the task key for this request (Security
		// 18), so an agent that pinned the key takes changes only from Core.
		answer := agentprotocol.Identity{ID: id, CoreCA: m.coreCA(r.Context()), TaskKey: m.TaskKey(), CoreTrust: m.trustSetting(r.Context()), RenewBy: m.renewBy(r.Context(), id, requestSerial(r))}
		agentprotocol.SignTrust(id, r.Header.Get("X-WMI-Nonce"), &answer, m.taskKey)
		platform.JSON(w, 200, answer)
	default:
		platform.Error(w, 404, "Unknown agent operation")
	}
}
func (m *Module) renew(w http.ResponseWriter, r *http.Request, id, csr string) {
	var owner int64
	if err := m.DB.QueryRow(r.Context(), `SELECT COALESCE(for_tenant,0) FROM agents WHERE id=$1`, id).Scan(&owner); err != nil {
		platform.Error(w, 500, "Renewal unavailable")
		return
	}
	is, err := m.issue(r.Context(), id, owner, csr)
	if errors.Is(err, ErrIssuerUnavailable) {
		w.Header().Set("Retry-After", "300")
		platform.Error(w, 503, err.Error())
		return
	}
	if err != nil {
		platform.Error(w, 400, "Invalid certificate request")
		return
	}
	cert := is.cert
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Renewal unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	var active bool
	if err = tx.QueryRow(r.Context(), `SELECT NOT revoked FROM agents WHERE id=$1 FOR UPDATE`, id).Scan(&active); err != nil || !active {
		platform.Error(w, 401, "Server revoked")
		return
	}
	// Old credentials overlap for 15 minutes so an interrupted renewal can retry.
	if _, err = tx.Exec(r.Context(), `UPDATE agent_certificates SET expires_at=LEAST(expires_at,now()+interval '15 minutes') WHERE agent_id=$1`, id); err != nil {
		platform.Error(w, 500, "Renewal unavailable")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO agent_certificates(serial,agent_id,expires_at,issuer,anchors,issued_at,for_tenant) VALUES($1,$2,$3,$4,$5,now(),NULLIF($6::bigint,0))`, is.serial, id, is.expiry, is.issuer, is.anchors, owner); err != nil {
		platform.Error(w, 500, "Renewal unavailable")
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		platform.Error(w, 500, "Renewal unavailable")
		return
	}
	answer := agentprotocol.Identity{ID: id, Certificate: cert, CoreCA: m.coreCA(r.Context()), TaskKey: m.TaskKey()}
	agentprotocol.SignTrust(id, r.Header.Get("X-WMI-Nonce"), &answer, m.taskKey)
	platform.JSON(w, 200, answer)
}
func (m *Module) poll(w http.ResponseWriter, r *http.Request, id string, in agentprotocol.Poll) {
	mode := in.Mode
	capable := in.Instance != "" && slices.Contains(in.Capabilities, agentprotocol.SafeReoffer)
	h := m.bounds()
	// Agents restarted in standard mode leave asynchronous mode.
	if mode != "async" {
		_, _ = m.DB.Exec(r.Context(), `UPDATE agents SET mode='standard',checkin_seconds=0 WHERE id=$1 AND mode<>'standard'`, id)
	}
	m.mu.Lock()
	// The first poll of an asynchronous agent that was asleep: it has just
	// woken for work, and gets the full idle time from now, however long
	// it took to start polling after its check-in.
	if m.open[id] == 0 && time.Since(m.polls[id]) > m.awakeGrace() {
		m.activity[id] = time.Now()
	}
	m.polls[id] = time.Now()
	m.open[id]++
	started := in.Instance != "" && m.started[id] != in.Instance
	if started {
		if m.started == nil {
			m.started = map[string]string{}
		}
		m.started[id] = in.Instance
	}
	m.mu.Unlock()
	if started && m.Connected != nil {
		m.Connected(id)
	}
	// slept is set when Core lets the agent sleep: it is asleep from then
	// on, not for the grace after a poll, so work queued now wakes it at
	// its next check-in instead of waiting for a poll that will not come.
	slept := false
	defer func() {
		m.mu.Lock()
		if m.open[id]--; m.open[id] <= 0 {
			delete(m.open, id)
		}
		if slept {
			delete(m.polls, id)
		} else {
			m.polls[id] = time.Now()
		}
		m.mu.Unlock()
	}()
	timeout := time.NewTimer(20 * time.Second)
	defer timeout.Stop()
	// A queued task wakes the poll at once (see queue); the tick is only a
	// fallback.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		m.mu.Lock()
		queued := m.pollWake(id)
		var task *agentprotocol.Task
		var taken *pending
		// A poll whose request is already gone (the agent gave up on it)
		// takes nothing: its answer could not reach the agent.
		for _, p := range m.tasks {
			if r.Context().Err() != nil {
				break
			}
			if p.agent == id && !p.delivered && p.ctx.Err() == nil {
				p.delivered, p.deliveredAt = true, time.Now()
				p.offers++
				p.instance, p.capable = in.Instance, capable
				t := p.task
				agentprotocol.SignTask(id, &t, m.taskKey)
				task, taken = &t, p
				break
			}
		}
		m.mu.Unlock()
		if task != nil {
			// The device may have become somebody's own since it was queued.
			if err := m.personalRefuses(r.Context(), id, taken.task, taken.assist); err != nil {
				taken.fail(err)
				continue
			}
		}
		if task != nil {
			m.busy(id)
			platform.JSON(w, 200, task)
			// The agent gave up on this poll as it was answered (its client
			// timed out, the connection dropped): the answer most likely did
			// not reach it. A task that may be offered again is offered at
			// once rather than after the hand-over timeout, and the lost
			// offer does not count (up to goneOffers of them); the next one
			// does. Any other task stays with this agent.
			if r.Context().Err() != nil {
				m.mu.Lock()
				if p := m.tasks[task.ID]; p != nil && !p.acked && p.delivered && p.instance == in.Instance && p.reofferable() && p.ctx.Err() == nil {
					if p.gone < goneOffers*h.offers {
						p.gone++
						p.offers--
					}
					if p.offers < h.offers {
						p.delivered = false
						m.notifyQueued(id)
					}
				}
				m.mu.Unlock()
			}
			return
		}
		// An awake asynchronous agent goes back to sleep once Core has been
		// idle: nothing waiting for it or running on it, and nothing ended,
		// for IdleSleep. (A task that outlasts IdleSleep must not send the
		// agent to sleep under the execution that waits for it.)
		if mode == "async" {
			m.mu.Lock()
			idle := time.Since(m.activity[id]) > m.idleSleep() && !m.working(id)
			m.mu.Unlock()
			if idle {
				slept = true
				platform.JSON(w, 200, agentprotocol.Task{Kind: agentprotocol.SleepTask})
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-timeout.C:
			w.WriteHeader(204)
			return
		case <-queued:
		case <-tick.C:
		}
	}
}

// working reports whether an execution waits for the agent (Await) or a
// task for it is queued or running. An ended task leaves m.tasks and sets
// the agent's activity under one lock, so the idle time never misses it.
// m.mu must be held.
func (m *Module) working(id string) bool {
	if m.waiting[id] > 0 {
		return true
	}
	for _, p := range m.tasks {
		if p.agent == id {
			return true
		}
	}
	return false
}

// pollWake is the channel closed when a task is queued for agent; m.mu
// must be held.
func (m *Module) pollWake(agent string) chan struct{} {
	if m.queued == nil {
		m.queued = map[string]chan struct{}{}
	}
	ch := m.queued[agent]
	if ch == nil {
		ch = make(chan struct{})
		m.queued[agent] = ch
	}
	return ch
}

// notifyQueued wakes the waiting polls of agent, and no other agent's;
// m.mu must be held.
func (m *Module) notifyQueued(agent string) {
	if ch := m.queued[agent]; ch != nil {
		close(ch)
		delete(m.queued, agent)
	}
}

// clip shortens s to at most n bytes.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// handover holds the bounds of a task's hand-over and lease (see pending).
// Agents renew a lease every 5 seconds; current agents also confirm a task
// at once, and stop a task none of whose renewals got through for their
// grace of 90 seconds, within 125 seconds of the last renewal (agents from
// before stopped within about 110 seconds, or at the first failed
// renewal). lease is longer than all of these, so Core never gives up on
// a task its agent still runs. Tests shorten them on their own Module.
type handover struct {
	// timeout is how long a poll's answer may go unacknowledged before
	// Core takes it as lost and offers the task again.
	timeout time.Duration
	// offers bounds how often a task is offered.
	offers int
	// lease is how long a running task may go without a lease or a result
	// before Core gives up on it, how long an agent that cannot be offered
	// a task again has to confirm it, and how long the same operation then
	// waits (see awaitDoubt).
	lease time.Duration
	// every is how often a task's hand-over and lease are checked.
	every time.Duration
}

// defaultHandover are the bounds Core runs with.
var defaultHandover = handover{timeout: 15 * time.Second, offers: 4, lease: 150 * time.Second, every: time.Second}

// goneOffers bounds, per allowed offer, the offers lost to polls that were
// gone as they were answered, which do not count: an agent whose polls all
// fail still ends.
const goneOffers = 3

// bounds are the hand-over bounds this Core runs with.
func (m *Module) bounds() handover {
	if m.handover.every == 0 {
		return defaultHandover
	}
	return m.handover
}

// reofferable reports whether the task may be offered again while it is
// not confirmed: its agent starts nothing before Core confirmed it, or it
// is a terminal, whose confirmation is the one WebSocket Core accepts.
func (p *pending) reofferable() bool {
	return p.capable || p.task.Kind == "terminal"
}

// unknownOutcome ends the task with its outcome unknown. Unless it only
// reads, or is a terminal (whose session ended with its connection), the
// same operation on its server then waits (awaitDoubt) until the agent
// reports on it or h.lease is over. m.mu must be held.
func (m *Module) unknownOutcome(p *pending, h handover, why string) {
	if !readOnlyTask(p.task) && p.task.Kind != "terminal" {
		if m.doubts == nil {
			m.doubts, m.doubtOf = map[string]time.Time{}, map[string]string{}
		}
		key := doubtKey(p.agent, p.task)
		m.doubts[key] = time.Now().Add(h.lease)
		m.doubtOf[p.task.ID] = key
	}
	p.fail(agentprotocol.OutcomeUnknown(why + ". Its outcome is unknown: it may have run partly, fully or not at all. Check the server before running it again"))
}

// doubtKey identifies an operation on a server: the same kind with the
// same target.
func doubtKey(agent string, t agentprotocol.Task) string {
	body := sha256.Sum256(t.Body)
	return strings.Join([]string{agent, t.Tenant, t.Kind, t.Method, t.Action, t.Project, t.Path, hex.EncodeToString(body[:])}, "\x00")
}

// sweepDoubts drops doubts whose time is over, and the task IDs that
// pointed to them. m.mu must be held.
func (m *Module) sweepDoubts() {
	now := time.Now()
	for key, until := range m.doubts {
		if !now.Before(until) {
			delete(m.doubts, key)
		}
	}
	for id, key := range m.doubtOf {
		if _, ok := m.doubts[key]; !ok {
			delete(m.doubtOf, id)
		}
	}
}

// heardLate records a lease (done false) or a final result (done true)
// for a task Core no longer has: one it gave up on still runs, so the same
// operation waits longer; one that reports its end no longer holds it up.
// m.mu must be held.
func (m *Module) heardLate(agent, task string, done bool) {
	key, ok := m.doubtOf[task]
	if !ok || !strings.HasPrefix(key, agent+"\x00") {
		return
	}
	if done {
		delete(m.doubts, key)
		delete(m.doubtOf, task)
		return
	}
	if until := time.Now().Add(m.bounds().lease); until.After(m.doubts[key]) {
		m.doubts[key] = until
	}
}

// awaitDoubt waits, before an operation is queued, while the same
// operation on that server ended with its outcome unknown and may still
// run: until its agent reported on it, or its grace is over.
func (m *Module) awaitDoubt(ctx context.Context, agent string, t agentprotocol.Task) error {
	key := doubtKey(agent, t)
	for {
		m.mu.Lock()
		until, ok := m.doubts[key]
		if ok && !time.Now().Before(until) {
			delete(m.doubts, key)
			for id, k := range m.doubtOf {
				if k == key {
					delete(m.doubtOf, id)
				}
			}
			ok = false
		}
		m.mu.Unlock()
		if !ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("An earlier run of this operation on this server ended with its outcome unknown and may still be running, so this one waited for it: %w", failed(ctx))
		case <-time.After(min(time.Until(until), time.Second)):
		}
	}
}

// duplicateRefusal is how an agent from before re-offered hand-overs
// refuses a task ID it has already accepted.
const duplicateRefusal = "task was already accepted once"

// heardFrom records a lease or a result from the task's agent: it has the
// task. m.mu must be held.
func (p *pending) heardFrom() {
	p.delivered, p.acked, p.heard = true, true, time.Now()
}

// supervise offers a task again whose hand-over was lost, and ends one
// whose agent stopped renewing its lease or never confirmed it. It ends a
// task under m.mu, so no lease is confirmed after Core gave up.
func (m *Module) supervise(p *pending, h handover) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sweepDoubts()
	if p.ctx.Err() != nil {
		return
	}
	switch {
	case p.delivered && !p.acked && p.reofferable() && time.Since(p.deliveredAt) > h.timeout:
		if p.offers >= h.offers {
			p.fail(fmt.Errorf("The server's agent did not confirm the operation after %d offers, so it did not run; the agent may be overloaded or have lost its connection to Core", p.offers))
			return
		}
		slog.Warn("Agent did not confirm a task; offering it again", "agent", p.agent, "task_id", p.task.ID, "kind", p.task.Kind)
		p.delivered = false
		m.notifyQueued(p.agent)
	case p.delivered && !p.acked && !p.reofferable() && time.Since(p.deliveredAt) > h.lease:
		m.unknownOutcome(p, h, fmt.Sprintf("The server's agent did not confirm the operation within %s, and its version cannot safely be offered an operation again (upgrading the agent avoids this)", h.lease))
	// A terminal has its own connection once handed over.
	case p.acked && p.task.Kind != "terminal" && time.Since(p.heard) > h.lease:
		m.unknownOutcome(p, h, fmt.Sprintf("The server's agent stopped reporting on this operation for %s; it may have been restarted or lost its connection to Core", h.lease))
	}
}

// offline ends a task whose server went offline or was revoked: one its
// agent never confirmed, and that could be offered again, did not run.
func (m *Module) offline(p *pending, h handover) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case p.ctx.Err() != nil:
	case !p.acked && (!p.delivered || p.reofferable()):
		p.fail(errors.New("The server went offline or was revoked before it took the operation, so it did not run"))
	default:
		m.unknownOutcome(p, h, "The server went offline or was revoked during the operation")
	}
}

// failed is why a task's context ended: the error it failed with, or the
// context's own error.
func failed(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return ctx.Err()
}

func (m *Module) result(w http.ResponseWriter, r *http.Request, id string, result agentprotocol.Result) {
	m.mu.Lock()
	p := m.tasks[result.ID]
	mine := p != nil && p.agent == id && p.instance == clip(result.Instance, 64)
	// An older agent's refusal of a task ID it already accepted (below)
	// says it has the task, except for a terminal: its confirmation is
	// its WebSocket alone.
	refusal := result.Sequence == 0 && strings.Contains(result.Error, duplicateRefusal)
	if mine && !(refusal && p.task.Kind == "terminal") {
		p.heardFrom()
	} else if !mine {
		m.heardLate(id, result.ID, result.Done || result.Error != "")
	}
	m.mu.Unlock()
	if !mine {
		platform.Error(w, 410, "Operation is no longer active")
		return
	}
	// An agent from before re-offered hand-overs refuses a task it has
	// already accepted with this error. It still has the task (or had it):
	// that is an acknowledgement, not the task's result, and the lease
	// decides what happens next.
	if refusal {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	p.resultMu.Lock()
	defer p.resultMu.Unlock()
	if result.Sequence != p.sequence {
		platform.Error(w, 409, "Unexpected result sequence")
		return
	}
	if result.Sequence == 0 && (result.Status < 100 || result.Status > 599) {
		platform.Error(w, 400, "Invalid response status")
		return
	}
	select {
	case p.results <- result:
		p.sequence++
		platform.JSON(w, 200, map[string]bool{"ok": true})
	case <-p.ctx.Done():
		platform.Error(w, 410, "Operation canceled")
	case <-r.Context().Done():
	}
}
func (m *Module) start(ctx context.Context, id string, task agentprotocol.Task) (*pending, error) {
	if m.Simulate != nil {
		return nil, errors.New("This server is simulated and runs nothing")
	}
	// A tenant's task is prepared and checked against the workload policy
	// (tenantwork.go), or refused before anything is queued. Core's own
	// bookkeeping of it then runs as the platform; the task carries the
	// tenant.
	if t, ok := tenantWork(ctx); ok {
		var err error
		if task, err = m.tenantTask(ctx, id, t, task); err != nil {
			return nil, err
		}
		ctx = asPlatform(ctx)
	} else if task.Tenant != "" {
		return nil, errors.New("Tenant tasks come only from work in that tenant")
	}
	// The agent checks a downloaded artifact against this digest, which the
	// task's signature covers. Hashed before taking the lock: archives can
	// be large.
	artifact, _ := ctx.Value(artifactKey{}).(string)
	if artifact != "" {
		sum, err := fileDigest(artifact)
		if err != nil {
			return nil, err
		}
		task.ArtifactSHA256 = sum
	}
	// The same operation, ended with its outcome unknown, may still run.
	if !readOnlyTask(task) {
		if err := m.awaitDoubt(ctx, id, task); err != nil {
			return nil, err
		}
	}
	m.controlMu.Lock()
	defer m.controlMu.Unlock()
	var online, approved bool
	var mode string
	if err := m.DB.QueryRow(ctx, `SELECT NOT revoked AND last_seen>now()-CASE WHEN mode='async' THEN make_interval(secs => checkin_seconds*2+60) ELSE interval '60 seconds' END,approved,mode FROM agents WHERE id=$1`, id).Scan(&online, &approved, &mode); err != nil || !online {
		return nil, errors.New("Server is offline or revoked")
	}
	if !approved && !readOnlyTask(task) {
		return nil, errors.New("This server is waiting for approval: an administrator approves it under Infrastructure → Servers before it receives work")
	}
	assist := ctx.Value(assistTunnelKey{}) != nil
	if err := m.personalRefuses(ctx, id, task, assist); err != nil {
		return nil, err
	}
	// Backups of large volumes take longer than other operations; the
	// execution timeout still bounds them.
	limit := 2 * time.Hour
	if task.Kind == "backup" || task.Kind == "os-update" || task.Kind == agentprotocol.HostScriptTask || task.Kind == agentprotocol.StackRelocateTask {
		limit = 24 * time.Hour
	}
	deadline := time.Now().Add(limit)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, stopDeadline := context.WithDeadline(ctx, deadline)
	ctx, cancelCause := context.WithCancelCause(ctx)
	cancel := func() { cancelCause(nil); stopDeadline() }
	task.ID = platform.ID()
	task.Deadline = deadline
	p := &pending{agent: id, task: task, ctx: ctx, cancel: cancel, results: make(chan agentprotocol.Result), artifact: artifact, assist: assist}
	p.fail = func(err error) { cancelCause(err); stopDeadline() }
	if task.Kind == "terminal" {
		p.terminal = make(chan terminalHandoff)
	}
	m.mu.Lock()
	count := 0
	for _, other := range m.tasks {
		if other.agent == id {
			count++
		}
	}
	if count >= 16 {
		m.mu.Unlock()
		cancel()
		return nil, errors.New("Server operation queue is full")
	}
	m.tasks[task.ID] = p
	m.activity[id] = time.Now()
	m.notifyQueued(id)
	m.mu.Unlock()
	// A sleeping asynchronous agent picks the task up after its next check-in.
	// (Standard agents are always connected: no write for them.)
	if mode == "async" {
		_, _ = m.DB.Exec(ctx, `UPDATE agents SET wake=true WHERE id=$1 AND mode='async'`, id)
	}
	h := m.bounds()
	go func() {
		ticker := time.NewTicker(h.every)
		defer ticker.Stop()
		defer cancel()
		checked := time.Now()
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-ticker.C:
				if m.supervise(p, h); ctx.Err() != nil {
					break
				}
				if time.Since(checked) < 10*time.Second {
					continue
				}
				checked = time.Now()
				check, stop := context.WithTimeout(ctx, 5*time.Second)
				var alive bool
				err := m.DB.QueryRow(check, `SELECT NOT revoked AND last_seen>now()-CASE WHEN mode='async' THEN make_interval(secs => checkin_seconds*2+60) ELSE interval '60 seconds' END FROM agents WHERE id=$1`, id).Scan(&alive)
				stop()
				// When Core's database does not answer in time, the server is
				// not known to be offline: the next check decides.
				if err == nil && !alive {
					m.offline(p, h)
				}
			}
		}
		m.mu.Lock()
		delete(m.tasks, task.ID)
		// Idle time counts from the end of the last task.
		m.activity[id] = time.Now()
		m.mu.Unlock()
	}()
	return p, nil
}

// readOnlyTask reports whether a task only reads from the server, which a
// server waiting for approval may still answer: Docker and Kubernetes
// reads, usage samples, host information, package checks, Fail2ban and
// CrowdSec status, and the host firewall's state. Nothing carrying
// credentials or changing the server qualifies.
func readOnlyTask(t agentprotocol.Task) bool {
	switch t.Kind {
	case "stats", "os-check", agentprotocol.Fail2banStatusTask, agentprotocol.CrowdSecStatusTask, agentprotocol.CrowdSecConfigTask, agentprotocol.FirewallStateTask, agentprotocol.FirewallWatchTask:
		return true
	case "host":
		return !hostinfo.IsChange(t.Action)
	case "terminal":
		return readOnlyFiles(t)
	case "docker", "kubernetes":
		return (t.Method == http.MethodGet || t.Method == http.MethodHead) && !t.Artifact && len(t.Body) == 0 && t.Header.Get("X-Registry-Auth") == ""
	}
	return false
}

// fileDigest is a file's SHA-256 (hex).
func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type streamBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (b *streamBody) Close() error { b.cancel(); return b.PipeReader.Close() }
func (m *Module) stream(ctx context.Context, id string, task agentprotocol.Task) (*http.Response, error) {
	if m.Simulate != nil {
		return m.Simulate(ctx, id, task)
	}
	// Until the agent's first answer; a stream's body is not counted.
	defer timing.Begin(ctx, timing.Agent).End(timing.Agent)
	// A server not offered to a tenant is not woken for it either.
	reach := ctx
	if t, ok := tenantWork(ctx); ok {
		if err := m.TenantNode(ctx, id, t); err != nil {
			return nil, err
		}
		reach = asPlatform(ctx)
	}
	if err := m.reachable(reach, id); err != nil {
		return nil, err
	}
	p, err := m.start(ctx, id, task)
	if err != nil {
		return nil, err
	}
	var first agentprotocol.Result
	select {
	case first = <-p.results:
	case <-p.ctx.Done():
		p.cancel()
		return nil, failed(p.ctx)
	}
	if first.Error != "" {
		p.cancel()
		return nil, errors.New(first.Error)
	}
	reader, writer := io.Pipe()
	go func() {
		defer p.cancel()
		defer writer.Close()
		result := first
		for {
			if result.Error != "" {
				writer.CloseWithError(errors.New(result.Error))
				return
			}
			if len(result.Body) > 0 {
				if _, err := writer.Write(result.Body); err != nil {
					return
				}
			}
			if result.Done {
				return
			}
			select {
			case result = <-p.results:
			case <-p.ctx.Done():
				writer.CloseWithError(failed(p.ctx))
				return
			}
		}
	}()
	// Closing the request also unblocks an unread pipe when the caller times out.
	go func() { <-p.ctx.Done(); writer.CloseWithError(failed(p.ctx)) }()
	return &http.Response{StatusCode: first.Status, Header: first.Header, Body: &streamBody{reader, p.cancel}, ContentLength: -1}, nil
}
func (m *Module) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	var err error
	if r.Body != nil {
		defer r.Body.Close()
		body, err = io.ReadAll(io.LimitReader(r.Body, (2<<20)+1))
		if err != nil {
			return nil, err
		}
		if len(body) > 2<<20 {
			return nil, errors.New("Agent operation body too large")
		}
	}
	if r.Method == "GET" {
		if res, ok := m.fromSnapshot(r.Context(), r.URL.Host, "docker", apiVersion.ReplaceAllString(r.URL.RequestURI(), "/")); ok {
			return res, nil
		}
	}
	headers := http.Header{}
	headers.Set("Content-Type", r.Header.Get("Content-Type"))
	if auth := r.Header.Get("X-Registry-Auth"); auth != "" {
		headers.Set("X-Registry-Auth", auth)
	}
	return m.stream(r.Context(), r.URL.Host, agentprotocol.Task{Kind: "docker", Method: r.Method, Path: r.URL.RequestURI(), Header: headers, Body: body})
}
func (m *Module) Compose(ctx context.Context, id, action, project, definition string, out io.Writer) error {
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "compose", Action: action, Project: project, Definition: definition})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

var _ http.RoundTripper = (*Module)(nil)

// Stats requests one CPU, memory and filesystem usage sample from the agent.
func (m *Module) Stats(ctx context.Context, id string) (*http.Response, error) {
	return m.stream(ctx, id, agentprotocol.Task{Kind: "stats"})
}

// Host requests read-only host information. The agent replies with a JSON body
// and an HTTP status; agents predating host management reject the task kind.
func (m *Module) Host(ctx context.Context, id, action, path string) (*http.Response, error) {
	return m.stream(ctx, id, agentprotocol.Task{Kind: "host", Action: action, Path: path})
}

// HostChange changes a file below the agent's host root (hostinfo.Change).
// content, for a write, is a local file the agent downloads from Core; it
// must stay in place until HostChange returns.
func (m *Module) HostChange(ctx context.Context, id, action, path string, change hostinfo.Change, content string) (*http.Response, error) {
	body, err := json.Marshal(change)
	if err != nil {
		return nil, err
	}
	if content != "" {
		ctx = context.WithValue(ctx, artifactKey{}, content)
	}
	return m.stream(ctx, id, agentprotocol.Task{Kind: "host", Action: action, Path: path, Body: body, Artifact: content != ""})
}

// Relay makes a plugin's HTTP request from a server, to a service only it
// can reach (the agent needs -plugin-relay). target is an absolute http or
// https URL; the body is at most 2 MiB and redirects are not followed.
func (m *Module) Relay(ctx context.Context, id, method, target string, header http.Header, body []byte) (*http.Response, error) {
	if len(body) > 2<<20 {
		return nil, errors.New("Relayed request body too large")
	}
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: "http", Method: method, Path: target, Header: header, Body: body})
	if err != nil && strings.Contains(err.Error(), "Unknown agent operation") {
		return nil, errors.New("This server's agent predates plugin relays; upgrade it and start it with -plugin-relay")
	}
	return res, err
}

// Preview relays a GET or HEAD to a website preview container on a
// server: the agent answers only for a container labelled as that preview.
func (m *Module) Preview(ctx context.Context, id, preview, container, method, path string, header http.Header) (*http.Response, error) {
	res, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.PreviewTask, Method: method, Path: path, Action: preview, Project: container, Header: header})
	if err != nil && strings.Contains(err.Error(), "Unknown agent operation") {
		return nil, errors.New("This server's agent predates website previews; upgrade it")
	}
	return res, err
}

func (m *Module) ComposeV2(ctx context.Context, id, action, project, definition string, options []byte, out io.Writer) error {
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: "compose-v2", Action: action, Project: project, Definition: definition, Body: options})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// versionPattern bounds what agents report as their version and platform.
var (
	versionPattern   = regexp.MustCompile(`^[A-Za-z0-9._+/-]{1,64}$`)
	containerPattern = regexp.MustCompile(`^([0-9a-f]{64}|none)$`)
	imagePattern     = regexp.MustCompile(`^[A-Za-z0-9._/:@+-]{1,512}$`)
)

// NativeUpgrade asks a systemd agent to replace its binary with a signed
// release (agentprotocol.NativeUpgradeTask): binary is the file the agent
// downloads, whose digest the task's signature covers. It returns once the
// agent has started its upgrade helper, with the agent's report in out.
func (m *Module) NativeUpgrade(ctx context.Context, id string, upgrade agentprotocol.NativeUpgrade, binary string, out io.Writer) error {
	body, err := json.Marshal(upgrade)
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, artifactKey{}, binary)
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.NativeUpgradeTask, Body: body, Artifact: true})
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// requestSerial is the serial of the certificate a verified agent request
// carries.
func requestSerial(r *http.Request) string {
	der, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WMI-Certificate"))
	if err != nil {
		return ""
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return ""
	}
	return c.SerialNumber.String()
}

// preverify checks what a signed agent request carries in its headers,
// before its body is read: a timestamp within the window, a nonce of the
// right length, a signature, and an Ed25519 certificate the agent
// authority issued (as of just before it expired, for renewals in the
// grace). verify then checks the signature over the body, the agent and the
// nonce.
func (m *Module) preverify(r *http.Request) (*x509.Certificate, error) {
	invalid := errors.New("Invalid or revoked agent identity")
	timestamp, err := strconv.ParseInt(r.Header.Get("X-WMI-Time"), 10, 64)
	if err != nil || time.Since(time.Unix(timestamp, 0)) > 2*time.Minute || time.Until(time.Unix(timestamp, 0)) > 2*time.Minute {
		return nil, invalid
	}
	if len(r.Header.Get("X-WMI-Nonce")) != 32 || len(r.Header.Get("X-WMI-Signature")) == 0 {
		return nil, invalid
	}
	der, err := base64.StdEncoding.DecodeString(r.Header.Get("X-WMI-Certificate"))
	if err != nil {
		return nil, invalid
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, invalid
	}
	if _, ok := cert.PublicKey.(ed25519.PublicKey); !ok {
		return nil, invalid
	}
	if m.verifyChain(cert, time.Now().After(cert.NotAfter)) != nil {
		return nil, invalid
	}
	return cert, nil
}

// ComposeV3 runs a Compose bundle with a Stack command on an agent
// (agentprotocol.ComposeV3Task). An agent predating Stack commands does
// not know the task and is refused here, never asked to run Compose.
func (m *Module) ComposeV3(ctx context.Context, id, action, project, definition string, options []byte, out io.Writer) error {
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.ComposeV3Task, Action: action, Project: project, Definition: definition, Body: options})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return errors.New("This Server's agent predates Stack commands, so the command was not run (and Compose was not run in its place). Upgrade the agent, or set this action back to Compose (Default)")
		}
		return err
	}
	defer response.Body.Close()
	_, err = io.Copy(out, response.Body)
	return err
}

// StackCommands reads a Stack's working directory on an agent for scripts
// to suggest as Stack commands, into out.
func (m *Module) StackCommands(ctx context.Context, id, directory string, out any) error {
	body, err := json.Marshal(agentprotocol.StackCommandsRequest{Directory: directory})
	if err != nil {
		return err
	}
	return m.agentJSON(ctx, id, agentprotocol.Task{Kind: agentprotocol.StackCommandsTask, Body: body}, "Stack commands", out)
}

// StackRelocate runs one step of Relocate Stack on an agent (op is one of
// agentprotocol's Relocate operations). The preview is decoded into
// preview; the other steps write their progress to out. An agent predating
// it does not know the task, so nothing was stopped or copied.
func (m *Module) StackRelocate(ctx context.Context, id, op string, in agentprotocol.RelocateRequest, preview *agentprotocol.RelocatePreview, out io.Writer) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.StackRelocateTask, Action: op, Project: in.Project, Body: body})
	if err != nil {
		return relocateError(err)
	}
	defer response.Body.Close()
	if op == agentprotocol.RelocatePreviewOp {
		raw, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
		if err != nil {
			return err
		}
		if json.Unmarshal(raw, preview) != nil {
			return errors.New("The agent answered in a form Core does not read")
		}
		return nil
	}
	_, err = io.Copy(out, response.Body)
	return err
}

// relocateError names what to do about an agent that predates Relocate
// Stack.
func relocateError(err error) error {
	if strings.Contains(err.Error(), "Unknown agent operation") {
		return errors.New("This Server's agent predates Relocate Stack, so nothing was changed. Upgrade the agent, then try again")
	}
	return err
}
