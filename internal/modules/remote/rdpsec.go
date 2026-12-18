package remote

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RDP security: how guacd talks to a desktop. NLA (the default) has the
// desktop check the Credential before it draws anything; TLS-only lets it
// show its sign-in screen first. The desktop's certificate is checked by
// guacd (verify, the default), matched against fingerprints (pin), trusted
// the first time Core sees it and pinned from then on (tofu), or not
// checked at all (ignore: administrators only, audited).
const maxFingerprints = 5

// checkRDPSecurity checks and normalises a connection's RDP security.
func checkRDPSecurity(in *ConnectionInput) error {
	in.RDPSecurity = strings.ToLower(strings.TrimSpace(in.RDPSecurity))
	in.Certificate = strings.ToLower(strings.TrimSpace(in.Certificate))
	if in.Protocol != "rdp" {
		if in.RDPSecurity != "" || in.Certificate != "" || len(in.Fingerprints) > 0 {
			return errors.New("Security and certificate settings are for RDP connections only")
		}
		in.Fingerprints = []string{}
		return nil
	}
	if in.RDPSecurity == "" {
		in.RDPSecurity = "nla"
	}
	if in.RDPSecurity != "nla" && in.RDPSecurity != "tls" {
		return errors.New("Choose NLA or TLS for the RDP security")
	}
	if in.Certificate == "" {
		in.Certificate = "verify"
	}
	switch in.Certificate {
	case "verify", "pin", "tofu", "ignore":
	default:
		return errors.New("Choose how the desktop's certificate is checked: verify, pin, trust on first use or ignore")
	}
	out := []string{}
	for _, f := range in.Fingerprints {
		if strings.TrimSpace(f) == "" {
			continue
		}
		n, ok := normalFingerprint(f)
		if !ok {
			return errors.New("Enter each certificate fingerprint as its SHA-256 in hex: 64 hex digits, with or without colons")
		}
		if !contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) > maxFingerprints {
		return errors.New("Pin at most 5 certificate fingerprints")
	}
	if in.Certificate == "pin" && len(out) == 0 {
		return errors.New("Enter the fingerprint of the desktop's certificate to pin it")
	}
	if in.Certificate == "verify" || in.Certificate == "ignore" {
		out = []string{}
	}
	in.Fingerprints = out
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// normalFingerprint is a SHA-256 fingerprint as lowercase hex pairs joined
// by colons, the form FreeRDP reports.
func normalFingerprint(s string) (string, bool) {
	s = strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(strings.TrimSpace(s)))
	s = strings.TrimPrefix(s, "sha256")
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size {
		return "", false
	}
	return fingerprintOf(b), true
}

func fingerprintOf(sum []byte) string {
	parts := make([]string, len(sum))
	for i, x := range sum {
		parts[i] = hex.EncodeToString([]byte{x})
	}
	return strings.Join(parts, ":")
}

// rdpCertificate reads a desktop's certificate over conn: an RDP
// connection request asking for TLS or NLA, then a TLS handshake, which
// is ended as soon as the certificate is in. Nothing is signed in.
func rdpCertificate(ctx context.Context, conn net.Conn) (string, error) {
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	// TPKT, X.224 connection request, RDP negotiation request for TLS and
	// CredSSP (PROTOCOL_SSL | PROTOCOL_HYBRID).
	req := []byte{0x03, 0x00, 0x00, 0x13, 0x0e, 0xe0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x03, 0x00, 0x00, 0x00}
	if _, err := conn.Write(req); err != nil {
		return "", errors.New("the desktop did not answer")
	}
	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil || head[0] != 0x03 {
		return "", errors.New("the desktop did not answer as an RDP server")
	}
	size := int(head[2])<<8 | int(head[3])
	if size < 11 || size > 64 {
		return "", errors.New("the desktop did not answer as an RDP server")
	}
	rest := make([]byte, size-4)
	if _, err := io.ReadFull(conn, rest); err != nil {
		return "", errors.New("the desktop did not answer as an RDP server")
	}
	// The negotiation response (type 2); a failure (type 3) means the
	// desktop offers neither TLS nor NLA.
	if len(rest) >= 15 && rest[7] == 0x03 {
		return "", errors.New("the desktop offers neither TLS nor NLA")
	}
	if len(rest) < 15 || rest[7] != 0x02 {
		return "", errors.New("the desktop offers neither TLS nor NLA")
	}
	var leaf []byte
	tc := tls.Client(conn, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, // #nosec G402 -- only to read the certificate
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) > 0 {
				leaf = cs.PeerCertificates[0].Raw
			}
			return nil
		}})
	_ = tc.HandshakeContext(ctx)
	if leaf == nil {
		return "", errors.New("the desktop sent no certificate")
	}
	sum := sha256.Sum256(leaf)
	return fingerprintOf(sum[:]), nil
}

// pinFirst trusts a tofu connection's first certificate: Core reads it
// through the agent's jump, pins it to the connection and audits that.
// Later sessions check against it like pin.
func (m *Module) pinFirst(ctx context.Context, c *Connection, agentID string) error {
	conn, err := m.Jump(ctx, agentID, c.Host, c.Port)
	if err != nil {
		return errors.New("Could not reach the desktop to read its certificate")
	}
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	fp, err := rdpCertificate(pctx, conn)
	if err != nil {
		return errors.New("Could not read the desktop's certificate: " + err.Error())
	}
	tag, err := m.DB.Exec(ctx, `UPDATE remote_connections SET certificate='pin',fingerprints=ARRAY[$3],updated_at=now()
 WHERE id::text=$1 AND tenant_id=$2 AND certificate='tofu' AND cardinality(fingerprints)=0`, c.ID, int64(tenant.Of(ctx)), fp)
	if err != nil {
		return errors.New("Could not pin the desktop's certificate")
	}
	if tag.RowsAffected() == 1 {
		u := personOf(ctx)
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "remote.connection.certificate.pin",
			Resource: "remote-connection:" + c.ID, Outcome: "success", Details: map[string]any{"fingerprint": fp, "trust": "first use"}})
		c.Certificate, c.Fingerprints = "pin", []string{fp}
		return nil
	}
	// Another session pinned one first: use what is stored.
	fresh, err := m.one(ctx, c.ID)
	if err != nil {
		return errors.New("Could not read the pinned certificate")
	}
	c.Certificate, c.Fingerprints = fresh.Certificate, fresh.Fingerprints
	return nil
}
