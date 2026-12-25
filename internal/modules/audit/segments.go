package audit

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// When the master key is replaced, the chain goes on under the new one. A
// link closes the segment before it: it names the last entry and its digest,
// the old and the new key, and carries the signatures of both keys that
// sign heads and a MAC under the new key that also covers the link before.
//
// Whoever has an old master key can compute digests of an old segment. They
// can change nothing with them: the link fixes the digest a segment ends
// with, every digest covers the one before, and the link itself needs the
// new key. The entries after a link need the new key as well. A retired key
// is only ever used to check its own segments.

// segmentSchema is migration 3.
const segmentSchema = `
CREATE TABLE audit_links(
 seq bigint PRIMARY KEY, digest text NOT NULL, from_key text NOT NULL, to_key text NOT NULL, intact boolean NOT NULL, at timestamptz NOT NULL,
 old_public text NOT NULL, new_public text NOT NULL, old_signature text NOT NULL, new_signature text NOT NULL, mac text NOT NULL);
INSERT INTO module_migrations VALUES('audit',3);`

const (
	chainPurpose  = "audit-chain"
	signerPurpose = "audit-head-signing"
)

// Link closes one segment of the chain and opens the next.
type Link struct {
	Seq    int64  `json:"seq"`
	Digest string `json:"digest"`
	// From and To are the IDs of the master keys, never keys.
	From string `json:"from"`
	To   string `json:"to"`
	// Intact is whether everything before held when the segment closed.
	Intact       bool      `json:"intact"`
	At           time.Time `json:"at"`
	OldPublic    string    `json:"oldPublicKey"`
	NewPublic    string    `json:"newPublicKey"`
	OldSignature string    `json:"oldSignature"`
	NewSignature string    `json:"newSignature"`
	mac          string
}

// LinkMessage is what both signatures of a link cover.
func LinkMessage(l Link) []byte {
	return []byte("wemanageit-audit-link\n" + strconv.FormatInt(l.Seq, 10) + "\n" + l.Digest + "\n" + l.From + "\n" + l.To + "\n" +
		strconv.FormatBool(l.Intact) + "\n" + l.At.UTC().Format(time.RFC3339Nano) + "\n" + l.OldPublic + "\n" + l.NewPublic)
}

// linkMAC keys a link with its new chain key, over the link before it.
func linkMAC(key []byte, before string, l Link) string {
	h := hmac.New(sha256.New, key)
	raw, _ := json.Marshal([]string{"link", before, string(LinkMessage(l)), l.OldSignature, l.NewSignature})
	h.Write(raw)
	return hex.EncodeToString(h.Sum(nil))
}

func signedBy(public, signature string, message []byte) bool {
	key, err := base64.StdEncoding.DecodeString(public)
	sig, err2 := base64.StdEncoding.DecodeString(signature)
	return err == nil && err2 == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(ed25519.PublicKey(key), message, sig)
}

// chain is what is needed to seal and check: the links, and the key in use.
type chain struct {
	vault *platform.Vault
	links []Link
	// id names the master key that seals now.
	id     string
	key    []byte
	signer ed25519.PrivateKey
}

func signer(v *platform.Vault, id string) (ed25519.PrivateKey, error) {
	seed, ok := v.DeriveFor(id, signerPurpose)
	if !ok {
		return nil, errKey
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

func public(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

var errKey = errors.New("this Core does not have the key of the audit chain")

// chain reads the state of the chain. Until a replacement of the master key
// is committed the chain stays with the old key. Afterwards no old key is
// accepted for new entries, whatever the database says.
func (m *Module) chain(ctx context.Context, q querier) (c chain, err error) {
	c = chain{vault: m.Vault, id: m.Vault.FirstID()}
	rows, err := q.Query(ctx, `SELECT seq,digest,from_key,to_key,intact,at,old_public,new_public,old_signature,new_signature,mac FROM audit_links ORDER BY seq`)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var l Link
		if err = rows.Scan(&l.Seq, &l.Digest, &l.From, &l.To, &l.Intact, &l.At, &l.OldPublic, &l.NewPublic, &l.OldSignature, &l.NewSignature, &l.mac); err != nil {
			return c, err
		}
		c.links = append(c.links, l)
		c.id = l.To
	}
	if err = rows.Err(); err != nil {
		return c, err
	}
	ok := false
	for _, id := range m.Vault.AcceptedIDs() {
		ok = ok || id == c.id
	}
	if !ok {
		return c, errKey
	}
	c.key, _ = m.Vault.DeriveFor(c.id, chainPurpose)
	c.signer, err = signer(m.Vault, c.id)
	return c, err
}

// keyAt is the key that sealed entry seq.
func (c chain) keyAt(seq int64) []byte {
	for _, l := range c.links {
		if seq <= l.Seq {
			key, _ := c.vault.DeriveFor(l.From, chainPurpose)
			return key // Without it no digest matches, which is reported.
		}
	}
	return c.key
}

// problems checks the links themselves; verify checks the entries they
// name.
func (c chain) problems() []Problem {
	out := []Problem{}
	before, from := "", c.vault.FirstID()
	for _, l := range c.links {
		key, ok := c.vault.DeriveFor(l.To, chainPurpose)
		message := LinkMessage(l)
		if !ok || l.From != from || !hmac.Equal([]byte(l.mac), []byte(linkMAC(key, before, l))) ||
			!signedBy(l.OldPublic, l.OldSignature, message) || !signedBy(l.NewPublic, l.NewSignature, message) {
			out = append(out, Problem{Seq: l.Seq, Reason: "the link to the next master key was changed"})
		}
		before, from = l.mac, l.To
	}
	return out
}

// Relink closes the chain's segment and goes on under the new master key.
// It runs in the transaction that commits the replacement
// (keyring.Module.Committing).
func (m *Module) Relink(ctx context.Context, tx pgx.Tx, from, to string) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.seal'))`); err != nil {
		return err
	}
	c, err := m.chain(ctx, tx)
	if err != nil {
		return err
	}
	if c.id != from {
		return errKey
	}
	if _, err = m.sealIn(ctx, tx); err != nil {
		return err
	}
	v, err := m.verify(ctx, tx)
	if err != nil {
		return err
	}
	l := Link{Seq: v.HeadSeq, Digest: v.Head, From: from, To: to, Intact: v.OK, At: time.Now().UTC().Truncate(time.Microsecond)}
	var anchor, anchorMac string
	var anchorSeq int64
	if err = tx.QueryRow(ctx, `SELECT anchor_seq,anchor_digest,anchor_mac FROM audit_settings FOR UPDATE`).Scan(&anchorSeq, &anchor, &anchorMac); err != nil {
		return err
	}
	if l.Seq == 0 {
		l.Seq, l.Digest = anchorSeq, anchor
	}
	key, ok := m.Vault.DeriveFor(to, chainPurpose)
	next, err := signer(m.Vault, to)
	if !ok || err != nil {
		return errKey
	}
	before := ""
	if n := len(c.links); n > 0 {
		before = c.links[n-1].mac
	}
	l.OldPublic, l.NewPublic = public(c.signer), public(next)
	l.sign(c.signer, next)
	l.mac = linkMAC(key, before, l)
	if _, err = tx.Exec(ctx, `INSERT INTO audit_links(seq,digest,from_key,to_key,intact,at,old_public,new_public,old_signature,new_signature,mac) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		l.Seq, l.Digest, l.From, l.To, l.Intact, l.At, l.OldPublic, l.NewPublic, l.OldSignature, l.NewSignature, l.mac); err != nil {
		return err
	}
	// An anchor moved without the key stays wrong.
	if hmac.Equal([]byte(anchorMac), []byte(anchorMAC(c.key, anchorSeq, anchor))) {
		if _, err = tx.Exec(ctx, `UPDATE audit_settings SET anchor_mac=$1`, anchorMAC(key, anchorSeq, anchor)); err != nil {
			return err
		}
	}
	// Forwarded like every head, so collectors learn the new public key
	// from the old one.
	return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "audit", Action: "audit.head", Resource: "audit", Outcome: "#" + strconv.FormatInt(l.Seq, 10) + ", new key", Category: "change", Details: l})
}

func (l *Link) sign(old, next ed25519.PrivateKey) {
	message := LinkMessage(*l)
	l.OldSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(old, message))
	l.NewSignature = base64.StdEncoding.EncodeToString(ed25519.Sign(next, message))
}

// relinkFrom writes the links again after entries before them were sealed
// again (Reredact): digests are the new ones, by sequence number.
func (c chain) relinkFrom(ctx context.Context, tx pgx.Tx, digests map[int64]string) error {
	before := ""
	for _, l := range c.links {
		if d, ok := digests[l.Seq]; ok {
			l.Digest = d
			old, err := signer(c.vault, l.From)
			next, err2 := signer(c.vault, l.To)
			if err != nil || err2 != nil {
				return errKey
			}
			l.sign(old, next)
		}
		key, ok := c.vault.DeriveFor(l.To, chainPurpose)
		if !ok {
			return errKey
		}
		l.mac = linkMAC(key, before, l)
		if _, err := tx.Exec(ctx, `UPDATE audit_links SET digest=$2,old_signature=$3,new_signature=$4,mac=$5 WHERE seq=$1`, l.Seq, l.Digest, l.OldSignature, l.NewSignature, l.mac); err != nil {
			return err
		}
		before = l.mac
	}
	return nil
}
