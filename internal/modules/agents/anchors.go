package agents

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Trust anchors are the authorities agent certificates may chain to: the
// built-in agent CA and, once the step-ca add-on is in use, its root and
// intermediate. Core trusts an authority before anything it issues is
// handed out (every live Core must have loaded it), and stops trusting one
// only when an administrator retires it, which is refused while a Server
// still holds an unexpired certificate from it. That way moving to step-ca,
// or rotating its intermediate, never disconnects a Server.

const anchorSchema = `
CREATE TABLE IF NOT EXISTS agent_trust_anchors(id uuid PRIMARY KEY, source text NOT NULL CHECK(source IN ('built-in','step-ca')),
 role text NOT NULL CHECK(role IN ('root','intermediate')), pem text NOT NULL, fingerprint text NOT NULL UNIQUE, subject text NOT NULL DEFAULT '',
 not_after timestamptz NOT NULL, state text NOT NULL DEFAULT 'active' CHECK(state IN ('active','retired')),
 added_at timestamptz NOT NULL DEFAULT now(), added_by text NOT NULL DEFAULT '', retired_at timestamptz, retired_by text NOT NULL DEFAULT '');
-- The anchor version each Core has loaded, so a new authority issues only
-- once every live Core trusts it.
CREATE TABLE IF NOT EXISTS agent_anchor_loads(core text PRIMARY KEY, version bigint NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE SEQUENCE IF NOT EXISTS agent_anchor_version;
-- Which authority issued each certificate: 'built-in' or 'step-ca', and the
-- fingerprints of the anchors it chains to.
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS issuer text NOT NULL DEFAULT 'built-in';
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS anchors text[] NOT NULL DEFAULT '{}';
ALTER TABLE agent_certificates ADD COLUMN IF NOT EXISTS issued_at timestamptz;
-- An administrator asked this Server to renew now (to move to step-ca);
-- its agent hears it through the trust answer.
ALTER TABLE agents ADD COLUMN IF NOT EXISTS renew_by timestamptz;
-- Renewal after expiry: a Server whose certificate expired up to this many
-- days ago may still renew its latest one (0: off).
ALTER TABLE agent_trust ADD COLUMN IF NOT EXISTS renew_grace_days integer NOT NULL DEFAULT 0 CHECK(renew_grace_days BETWEEN 0 AND 365);
`

// Issuer is an authority that can sign agent certificates instead of the
// built-in one: the step-ca add-on.
type Issuer interface {
	// Issuing reports whether agent certificates should come from it.
	Issuing(ctx context.Context) bool
	// Issue signs csr (DER) for the agent; the certificate's common name
	// is the agent ID.
	Issue(ctx context.Context, agentID string, csr []byte) (leaf *x509.Certificate, intermediates []*x509.Certificate, err error)
	// Revoked reports serials of certificates it issued to Servers that
	// were revoked or removed.
	Revoked(ctx context.Context, serials []string)
}

// ErrIssuerUnavailable is a renewal or enrolment that no authority could
// sign: step-ca is unreachable and the built-in authority is retired.
var ErrIssuerUnavailable = errors.New("The certificate authority is unavailable; the server will retry")

type anchorSet struct {
	roots, intermediates, client *x509.CertPool
	// active fingerprints by role, and whether the built-in CA is among them.
	active  map[string]string
	builtIn bool
	version int64
}

// Anchor is a trust anchor as Settings shows it.
type Anchor struct {
	ID          string     `json:"id"`
	Source      string     `json:"source"`
	Role        string     `json:"role"`
	Subject     string     `json:"subject"`
	Fingerprint string     `json:"fingerprint"`
	NotAfter    time.Time  `json:"notAfter"`
	State       string     `json:"state"`
	AddedAt     time.Time  `json:"addedAt"`
	AddedBy     string     `json:"addedBy"`
	RetiredAt   *time.Time `json:"retiredAt,omitempty"`
	RetiredBy   string     `json:"retiredBy,omitempty"`
	// Servers hold an unexpired certificate chaining to it.
	Servers int `json:"servers"`
}

func certFingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

func encodePEM(c *x509.Certificate) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw}))
}

// seedAnchors records the built-in CA as the first anchor.
func seedAnchors(ctx context.Context, tx pgx.Tx, ca *x509.Certificate) error {
	_, err := tx.Exec(ctx, `INSERT INTO agent_trust_anchors(id,source,role,pem,fingerprint,subject,not_after,added_by) VALUES($1,'built-in','root',$2,$3,$4,$5,'Core')
 ON CONFLICT (fingerprint) DO NOTHING`, platform.ID(), encodePEM(ca), certFingerprint(ca), ca.Subject.CommonName, ca.NotAfter)
	return err
}

func (m *Module) anchorSet() *anchorSet {
	if s := m.anchors.Load(); s != nil {
		return s
	}
	// Before the first load: the built-in authority only.
	p := x509.NewCertPool()
	p.AddCert(m.ca)
	return &anchorSet{roots: p, intermediates: x509.NewCertPool(), client: p, active: map[string]string{certFingerprint(m.ca): "root"}, builtIn: true}
}

// LoadAnchors reads the active anchors and records that this Core trusts
// them. Every Core does so at start, when anchors change (AnchorsChanged)
// and every minute (RunAnchors).
func (m *Module) LoadAnchors(ctx context.Context) error {
	version, err := m.anchorVersion(ctx)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT role,pem FROM agent_trust_anchors WHERE state='active'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	s := &anchorSet{roots: x509.NewCertPool(), intermediates: x509.NewCertPool(), client: x509.NewCertPool(), active: map[string]string{}, version: version}
	builtIn := certFingerprint(m.ca)
	for rows.Next() {
		var role, data string
		if err = rows.Scan(&role, &data); err != nil {
			return err
		}
		block, _ := pem.Decode([]byte(data))
		if block == nil {
			continue
		}
		c, e := x509.ParseCertificate(block.Bytes)
		if e != nil {
			continue
		}
		fp := certFingerprint(c)
		s.active[fp] = role
		if fp == builtIn {
			s.builtIn = true
		}
		if role == "root" {
			s.roots.AddCert(c)
		} else {
			s.intermediates.AddCert(c)
		}
		// TLS handshakes treat every pool entry as a trust anchor; older
		// agents send only their leaf, so the intermediate must be there.
		s.client.AddCert(c)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	m.anchors.Store(s)
	_, err = m.DB.Exec(ctx, `INSERT INTO agent_anchor_loads(core,version,at) VALUES($1,$2,now()) ON CONFLICT (core) DO UPDATE SET version=excluded.version,at=now()`, m.coreID(), version)
	return err
}

func (m *Module) coreID() string {
	if m.CoreID != nil {
		if id := m.CoreID(); id != "" {
			return id
		}
	}
	return "core"
}

// anchorVersion changes whenever an anchor is added, retired or restored.
func (m *Module) anchorVersion(ctx context.Context) (int64, error) {
	var v int64
	err := m.DB.QueryRow(ctx, `SELECT CASE WHEN is_called THEN last_value ELSE 0 END FROM agent_anchor_version`).Scan(&v)
	return v, err
}

func (m *Module) anchorsChanged(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT nextval('agent_anchor_version')`)
	return err
}

// RunAnchors reloads the anchors every minute until ctx ends, so a Core
// that missed a change catches up.
func (m *Module) RunAnchors(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		_ = m.LoadAnchors(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-m.anchorKick:
		}
	}
}

func (m *Module) kickAnchors() {
	if m.anchorKick == nil {
		return
	}
	select {
	case m.anchorKick <- struct{}{}:
	default:
	}
}

// AnchorsReady reports whether every live Core has loaded the current
// anchors, so a certificate from a new one verifies wherever the Server
// connects.
func (m *Module) AnchorsReady(ctx context.Context) bool {
	version, err := m.anchorVersion(ctx)
	if err != nil {
		return false
	}
	if s := m.anchors.Load(); s == nil || s.version < version {
		return false
	}
	var behind int
	err = m.DB.QueryRow(ctx, `SELECT count(*) FROM core_replicas r LEFT JOIN agent_anchor_loads l ON l.core=r.id
 WHERE r.seen_at>now()-interval '2 minutes' AND coalesce(l.version,-1)<$1`, version).Scan(&behind)
	if err != nil {
		// Without the replicas table (as in some tests), this Core decides.
		return true
	}
	return behind == 0
}

// AddAnchors trusts certificates (PEM: a root, then intermediates) from
// source. Existing ones are made active again.
func (m *Module) AddAnchors(ctx context.Context, source, roots, intermediates, actor string) error {
	type item struct {
		role string
		c    *x509.Certificate
	}
	var items []item
	for _, part := range []struct{ role, pem string }{{"root", roots}, {"intermediate", intermediates}} {
		rest := []byte(part.pem)
		for {
			var block *pem.Block
			block, rest = pem.Decode(rest)
			if block == nil {
				break
			}
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil || !c.IsCA {
				return errors.New("A trust anchor must be a CA certificate")
			}
			items = append(items, item{part.role, c})
		}
	}
	if len(items) == 0 {
		return errors.New("No certificates to trust")
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, it := range items {
		if _, err = tx.Exec(ctx, `INSERT INTO agent_trust_anchors(id,source,role,pem,fingerprint,subject,not_after,added_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT (fingerprint) DO UPDATE SET state='active',retired_at=NULL,retired_by='' WHERE agent_trust_anchors.state<>'active'`,
			platform.ID(), source, it.role, encodePEM(it.c), certFingerprint(it.c), it.c.Subject.CommonName, it.c.NotAfter, actor); err != nil {
			return err
		}
	}
	if err = m.anchorsChanged(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	err = m.LoadAnchors(ctx)
	m.kickAnchors()
	return err
}

// Anchors lists the trust anchors with the Servers using each.
func (m *Module) Anchors(ctx context.Context) ([]Anchor, error) {
	rows, err := m.DB.Query(ctx, `SELECT t.id::text,t.source,t.role,t.subject,t.fingerprint,t.not_after,t.state,t.added_at,t.added_by,t.retired_at,t.retired_by,
 (SELECT count(DISTINCT c.agent_id) FROM agent_certificates c JOIN agents a ON a.id=c.agent_id WHERE NOT a.revoked AND c.expires_at>now()
   AND (t.fingerprint=ANY(c.anchors) OR (t.source='built-in' AND c.issuer='built-in')))
 FROM agent_trust_anchors t ORDER BY t.added_at,t.role DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Anchor{}
	for rows.Next() {
		var a Anchor
		if err = rows.Scan(&a.ID, &a.Source, &a.Role, &a.Subject, &a.Fingerprint, &a.NotAfter, &a.State, &a.AddedAt, &a.AddedBy, &a.RetiredAt, &a.RetiredBy, &a.Servers); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// errAnchorInUse refuses retiring an anchor that Servers still need.
type errAnchorInUse struct{ servers []string }

func (e errAnchorInUse) Error() string {
	return "Servers still hold certificates from this authority and would lose their connection: " + strings.Join(e.servers, ", ")
}

// RetireAnchor stops trusting an anchor. It is refused while a Server that
// is not revoked holds an unexpired certificate chaining to it, and for the
// last active root. Nothing is deleted: Reactivate trusts it again.
func (m *Module) RetireAnchor(ctx context.Context, id, actor string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var source, fp, role, state string
	if err = tx.QueryRow(ctx, `SELECT source,fingerprint,role,state FROM agent_trust_anchors WHERE id::text=$1 FOR UPDATE`, id).Scan(&source, &fp, &role, &state); err != nil {
		return errNotFound
	}
	if state != "active" {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT e.name FROM agent_certificates c JOIN agents a ON a.id=c.agent_id JOIN environments e ON e.id=a.id
 WHERE NOT a.revoked AND c.expires_at>now() AND ($1=ANY(c.anchors) OR ($2='built-in' AND c.issuer='built-in')) ORDER BY e.name LIMIT 50`, fp, source)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			names = append(names, n)
		}
	}
	rows.Close()
	if len(names) > 0 {
		return errAnchorInUse{names}
	}
	var roots int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM agent_trust_anchors WHERE state='active' AND role='root' AND id::text<>$1`, id).Scan(&roots); err != nil {
		return err
	}
	if role == "root" && roots == 0 {
		return errors.New("This is the last trusted authority; Servers could not connect without it")
	}
	if _, err = tx.Exec(ctx, `UPDATE agent_trust_anchors SET state='retired',retired_at=now(),retired_by=$2 WHERE id::text=$1`, id, actor); err != nil {
		return err
	}
	if err = m.anchorsChanged(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	err = m.LoadAnchors(ctx)
	m.kickAnchors()
	return err
}

// ReactivateAnchor trusts a retired anchor again.
func (m *Module) ReactivateAnchor(ctx context.Context, id string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE agent_trust_anchors SET state='active',retired_at=NULL,retired_by='' WHERE id::text=$1 AND state='retired'`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	if err = m.anchorsChanged(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return err
	}
	err = m.LoadAnchors(ctx)
	m.kickAnchors()
	return err
}

var errNotFound = errors.New("Not found")

// BuiltInActive reports whether the built-in agent CA is still trusted
// (and so may issue).
func (m *Module) BuiltInActive() bool { return m.anchorSet().builtIn }

// Migration counts the Servers that are not revoked by the authority of
// their newest unexpired certificate.
type Migration struct {
	Servers int `json:"servers"`
	StepCA  int `json:"stepCa"`
	BuiltIn int `json:"builtIn"`
	// Requested Servers were asked to renew and have not yet.
	Requested int `json:"requested"`
}

// MigrationStatus is the move from the built-in authority to step-ca.
func (m *Module) MigrationStatus(ctx context.Context) (Migration, error) {
	var out Migration
	err := m.DB.QueryRow(ctx, `WITH latest AS (SELECT DISTINCT ON (c.agent_id) c.agent_id,c.issuer,c.issued_at FROM agent_certificates c JOIN agents a ON a.id=c.agent_id
 WHERE NOT a.revoked AND c.expires_at>now() ORDER BY c.agent_id,c.expires_at DESC)
 SELECT (SELECT count(*) FROM agents WHERE NOT revoked), count(*) FILTER (WHERE l.issuer='step-ca'), count(*) FILTER (WHERE l.issuer='built-in'),
 (SELECT count(*) FROM agents a LEFT JOIN latest x ON x.agent_id=a.id WHERE NOT a.revoked AND a.renew_by IS NOT NULL AND coalesce(x.issued_at,'-infinity')<a.renew_by)
 FROM latest l`).Scan(&out.Servers, &out.StepCA, &out.BuiltIn, &out.Requested)
	return out, err
}

// RequestRenewal asks Servers (by ID, or all with a tag, or all when both
// are empty) to renew at their next trust check, so they move to the
// authority that issues now. It returns how many were asked.
func (m *Module) RequestRenewal(ctx context.Context, ids []string, tag string) (int, error) {
	tagged, err := m.DB.Exec(ctx, `UPDATE agents a SET renew_by=now() FROM environments e WHERE e.id=a.id AND NOT a.revoked
 AND (cardinality($1::text[])=0 OR a.id::text=ANY($1)) AND ($2='' OR $2=ANY(e.tags))`, ids, tag)
	if err != nil {
		return 0, err
	}
	return int(tagged.RowsAffected()), nil
}

// renewBy is when the agent was asked to renew, if its certificate (serial)
// was issued before then.
func (m *Module) renewBy(ctx context.Context, id, serial string) *time.Time {
	var at *time.Time
	err := m.DB.QueryRow(ctx, `SELECT a.renew_by FROM agents a JOIN agent_certificates c ON c.agent_id=a.id
 WHERE a.id::text=$1 AND c.serial=$2 AND a.renew_by IS NOT NULL AND coalesce(c.issued_at,'-infinity')<a.renew_by`, id, serial).Scan(&at)
	if err != nil {
		return nil
	}
	return at
}

// issued is a signed agent certificate.
type issued struct {
	cert, serial, issuer string
	expiry               time.Time
	anchors              []string
}

// issue signs an agent's certificate request: with step-ca when it is in
// use and every Core trusts it, otherwise (or when step-ca fails) with the
// built-in authority while that is still trusted.
func (m *Module) issue(ctx context.Context, id string, owner int64, csr string) (issued, error) {
	der, err := base64.StdEncoding.DecodeString(csr)
	if err != nil {
		return issued{}, err
	}
	req, err := x509.ParseCertificateRequest(der)
	if err != nil {
		return issued{}, err
	}
	if err = req.CheckSignature(); err != nil {
		return issued{}, err
	}
	// Requests are signed with the identity key, which must be Ed25519.
	if _, ok := req.PublicKey.(ed25519.PublicKey); !ok {
		return issued{}, errors.New("Ed25519 CSR required")
	}
	set := m.anchorSet()
	if m.StepCA != nil && m.StepCA.Issuing(ctx) && m.AnchorsReady(ctx) {
		out, err := m.issueStepCA(ctx, set, id, der)
		if err == nil {
			return out, nil
		}
		if !set.builtIn {
			slog.ErrorContext(ctx, "Agent certificate: step-ca failed and the built-in authority is retired", "agent_id", id, "error", err)
			return issued{}, ErrIssuerUnavailable
		}
		slog.WarnContext(ctx, "Agent certificate: step-ca failed, issued by the built-in authority", "agent_id", id, "error", err)
		_, _ = m.DB.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('Core','agent.certificate.fallback',$1,'success')`, id)
	}
	if !set.builtIn {
		return issued{}, ErrIssuerUnavailable
	}
	cert, serial, expiry, err := m.issueBuiltIn(id, owner, der)
	return issued{cert: cert, serial: serial, expiry: expiry, issuer: "built-in", anchors: []string{certFingerprint(m.ca)}}, err
}

func (m *Module) issueStepCA(ctx context.Context, set *anchorSet, id string, csr []byte) (issued, error) {
	leaf, _, err := m.StepCA.Issue(ctx, id, csr)
	if err != nil {
		return issued{}, err
	}
	if leaf.Subject.CommonName != id {
		return issued{}, errors.New("step-ca issued a certificate for another name")
	}
	// It must verify with what every Core trusts now, through an
	// intermediate Core already trusts: an intermediate step-ca switched to
	// is trusted (step-ca add-on page) before it is used.
	chains, err := leaf.Verify(x509.VerifyOptions{Roots: set.roots, Intermediates: set.intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	if err != nil {
		return issued{}, errors.New("step-ca's certificate does not chain to a trusted authority: " + err.Error())
	}
	var anchors []string
	for _, c := range chains[0][1:] {
		anchors = append(anchors, certFingerprint(c))
	}
	return issued{cert: base64.StdEncoding.EncodeToString(leaf.Raw), serial: leaf.SerialNumber.String(), expiry: leaf.NotAfter, issuer: "step-ca", anchors: anchors}, nil
}

// verifyChain checks an agent certificate against the active anchors; an
// expired one is checked as of just before it expired (renewal after
// expiry, which verify limits).
func (m *Module) verifyChain(cert *x509.Certificate, expired bool) error {
	set := m.anchorSet()
	opts := x509.VerifyOptions{Roots: set.roots, Intermediates: set.intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	if expired {
		opts.CurrentTime = cert.NotAfter.Add(-time.Second)
	}
	_, err := cert.Verify(opts)
	return err
}

// revokedSerials reports a Server's unexpired step-ca serials to step-ca.
func (m *Module) reportRevoked(ctx context.Context, id string) {
	if m.StepCA == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT serial FROM agent_certificates WHERE agent_id::text=$1 AND issuer='step-ca' AND expires_at>now()`, id)
	if err != nil {
		return
	}
	var serials []string
	for rows.Next() {
		var s string
		if rows.Scan(&s) == nil {
			serials = append(serials, s)
		}
	}
	rows.Close()
	if len(serials) > 0 {
		m.StepCA.Revoked(ctx, serials)
	}
}

// Trust anchor routes (Settings → HTTPS → Agent Certificates).

func (m *Module) listAnchors(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.Anchors(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the trust anchors")
		return
	}
	status, err := m.MigrationStatus(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the trust anchors")
		return
	}
	var grace int
	_ = m.DB.QueryRow(r.Context(), `SELECT renew_grace_days FROM agent_trust`).Scan(&grace)
	issuer := "built-in"
	if m.StepCA != nil && m.StepCA.Issuing(r.Context()) {
		issuer = "step-ca"
		if !m.AnchorsReady(r.Context()) {
			issuer = "step-ca-pending"
		}
	}
	platform.JSON(w, 200, map[string]any{"anchors": list, "migration": status, "issuer": issuer, "renewGraceDays": grace})
}

func (m *Module) anchorAction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Changing trust anchors is unavailable")
		}
		return
	}
	id, action := r.PathValue("id"), r.PathValue("action")
	u := platform.CurrentUser(r)
	var err error
	switch action {
	case "retire":
		err = m.RetireAnchor(r.Context(), id, u.Username)
	case "reactivate":
		err = m.ReactivateAnchor(r.Context(), id)
	default:
		platform.Error(w, 404, "Unknown action")
		return
	}
	var inUse errAnchorInUse
	switch {
	case errors.Is(err, errNotFound):
		platform.Error(w, 404, "Trust anchor not found")
		return
	case errors.As(err, &inUse):
		platform.Audit(m.DB, r, "agent.trust.anchor."+action, id, "denied")
		platform.Error(w, 409, err.Error())
		return
	case err != nil:
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "agent.trust.anchor."+action, id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// renewalRequest is POST /api/agents/renewals: ask Servers to renew now.
func (m *Module) renewalRequest(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
		Tag string   `json:"tag"`
		All bool     `json:"all"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 && in.Tag == "" && !in.All {
		platform.Error(w, 400, "Choose Servers, a tag or all Servers")
		return
	}
	if in.IDs == nil {
		in.IDs = []string{}
	}
	n, err := m.RequestRenewal(r.Context(), in.IDs, strings.TrimSpace(in.Tag))
	if err != nil {
		platform.Error(w, 500, "Could not ask the Servers to renew")
		return
	}
	platform.Audit(m.DB, r, "agent.certificate.renewal-request", strings.Join(in.IDs, ",")+in.Tag, "success")
	platform.JSON(w, 200, map[string]int{"servers": n})
}

// setRenewGrace is PUT /api/agents/renew-grace {days}.
func (m *Module) setRenewGrace(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Changing agent trust is unavailable")
		}
		return
	}
	var in struct {
		Days int `json:"days"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Days < 0 || in.Days > 365 {
		platform.Error(w, 400, "Use 0 (off) to 365 days")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO agent_trust(renew_grace_days,updated_by,updated_at) VALUES($1,$2,now())
 ON CONFLICT (singleton) DO UPDATE SET renew_grace_days=excluded.renew_grace_days,updated_by=excluded.updated_by,updated_at=now()`, in.Days, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save the setting")
		return
	}
	platform.Audit(m.DB, r, "agent.trust.renew-grace", "agents", "success")
	platform.JSON(w, 200, map[string]int{"days": in.Days})
}
