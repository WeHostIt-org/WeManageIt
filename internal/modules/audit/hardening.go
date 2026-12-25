package audit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// RedactionVersion names the redaction rules stored entries have been
// through. Raise it when the rules widen (platform.Redact or a module's
// platform.AuditSecrets) so the next start redacts stored entries again.
//
//	1: write-only fields declared per operation; webhook and Apprise
//	   addresses, header values, connection strings, SNMP keys and
//	   integration keys by name.
//	2: every field of a contact method (Apprise and webhook addresses,
//	   Apprise URLs, tokens, email addresses and numbers).
//	3: connection resources' password-format fields by type, paging
//	   providers' destination fields, cluster credentials (GKE service
//	   account keys) and more key names (audit 2026-11 M-3).
//	4: environment values, commands, arguments, Compose files and
//	   variables of every route that deploys or runs a workload.
const RedactionVersion = 4

// Reredact applies the current redaction rules to stored entries, once
// per RedactionVersion.
//
// Entries are sealed, so changing one breaks every digest after it. When
// the chain verifies, the changed entries and every entry after the first
// of them are sealed again from the unchanged digest before it, and an
// audit.redact entry records the head being replaced (its sequence number
// and digest) and the new one: a head exported earlier (audit.head) that
// no longer matches is explained by that entry, and nothing else can
// produce new digests without the master key. When the chain does not
// verify, sealing again would hide whatever broke it, so the entries are
// redacted but keep their digests, and audit.redact lists them: Verify
// then reports each as changed, explained by that entry.
//
// Copies already forwarded to destinations are not changed; rotate the
// secrets they carried.
func (m *Module) Reredact(ctx context.Context) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.seal'))`); err != nil {
		return 0, err
	}
	var version int
	if err = tx.QueryRow(ctx, `SELECT redaction_version FROM audit_settings FOR UPDATE`).Scan(&version); err != nil {
		return 0, err
	}
	if version >= RedactionVersion {
		return 0, nil
	}
	// Seal what is finished first, so every stored digest is checked.
	if _, err = m.sealIn(ctx, tx); err != nil {
		return 0, err
	}
	v, err := m.verify(ctx, tx)
	if err != nil {
		return 0, err
	}
	type change struct {
		id      int64
		seq     *int64
		details string
	}
	changes := []change{}
	var after int64
	for {
		rows, err := tx.Query(ctx, `SELECT id,seq,details::text FROM audit WHERE id>$1 AND details IS NOT NULL ORDER BY id LIMIT 5000`, after)
		if err != nil {
			return 0, err
		}
		n := 0
		for rows.Next() {
			var c change
			if err = rows.Scan(&c.id, &c.seq, &c.details); err != nil {
				rows.Close()
				return 0, err
			}
			n++
			after = c.id
			if redacted, changed := redactStored(c.details); changed {
				c.details = redacted
				changes = append(changes, c)
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return 0, err
		}
		if n < 5000 {
			break
		}
	}
	var first int64
	sealed := []int64{}
	for _, c := range changes {
		if _, err = tx.Exec(ctx, `UPDATE audit SET details=$2::jsonb WHERE id=$1`, c.id, c.details); err != nil {
			return 0, err
		}
		if c.seq != nil {
			sealed = append(sealed, *c.seq)
			if first == 0 || *c.seq < first {
				first = *c.seq
			}
		}
	}
	details := map[string]any{"rules": RedactionVersion, "redacted": len(changes), "sealed": len(sealed)}
	outcome := "success: " + strconv.Itoa(len(changes)) + " entries redacted"
	switch {
	case first == 0:
	case v.OK:
		details["previousHead"] = map[string]any{"seq": v.HeadSeq, "digest": v.Head}
		details["resealedFrom"] = first
		seq, digest, err := m.reseal(ctx, tx, first)
		if err != nil {
			return 0, err
		}
		details["head"] = map[string]any{"seq": seq, "digest": digest}
		outcome += ", sealed again from #" + strconv.FormatInt(first, 10)
	default:
		if len(sealed) > 1000 {
			sealed = sealed[:1000]
		}
		details["unsealed"] = sealed
		details["reason"] = "the chain did not verify, so the redacted entries keep their digests"
		outcome += "; the chain did not verify, so they keep their digests"
	}
	if _, err = tx.Exec(ctx, `UPDATE audit_settings SET redaction_version=$1`, RedactionVersion); err != nil {
		return 0, err
	}
	if len(changes) > 0 {
		if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "audit", Action: "audit.redact", Resource: "audit", Outcome: outcome, Category: "change", Details: details}); err != nil {
			return 0, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	if len(changes) > 0 {
		slog.InfoContext(ctx, "Audit: stored entries redacted", "outcome", outcome)
		// Export the new head at once, so collectors hold it next to the
		// audit.redact entry that explains it.
		if _, err = m.Checkpoint(ctx); err != nil {
			slog.ErrorContext(ctx, "Audit: the chain head was not exported", "error", err)
		}
	}
	return len(changes), nil
}

// redactStored applies the redaction rules to stored details: a recorded
// request's body by its operation's declared write-only fields, then
// everything by key name. It returns the new JSON and whether it changed.
func redactStored(raw string) (string, bool) {
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return raw, false
	}
	before, err := json.Marshal(v)
	if err != nil {
		return raw, false
	}
	if d, ok := v.(map[string]any); ok {
		if route, ok := d["route"].(string); ok && d["body"] != nil {
			copied := make(map[string]any, len(d))
			for k, x := range d {
				copied[k] = x
			}
			copied["body"] = platform.RedactRoute(route, d["body"])
			v = copied
		}
	}
	after, err := json.Marshal(platform.Redact(v))
	if err != nil || bytes.Equal(before, after) {
		return raw, false
	}
	return string(after), true
}

// reseal recomputes the digests of sealed entries from seq on, continuing
// from the stored digest before it, and returns the new head.
func (m *Module) reseal(ctx context.Context, tx pgx.Tx, from int64) (int64, string, error) {
	c, err := m.chain(ctx, tx)
	if err != nil {
		return 0, "", err
	}
	digests := map[int64]string{}
	var prev string
	err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT digest FROM audit WHERE seq=$1),(SELECT anchor_digest FROM audit_settings WHERE anchor_seq=$1))`, from-1).Scan(&prev)
	if err != nil {
		return 0, "", errors.New("the entry before #" + strconv.FormatInt(from, 10) + " is missing")
	}
	after, head := from-1, from-1
	for {
		rows, err := tx.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq>$1 ORDER BY seq LIMIT 5000`, after)
		if err != nil {
			return 0, "", err
		}
		list := []Event{}
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				rows.Close()
				return 0, "", err
			}
			list = append(list, e)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return 0, "", err
		}
		for _, e := range list {
			prev = digestOf(c.keyAt(*e.Seq), prev, *e.Seq, e)
			for _, l := range c.links {
				if l.Seq == *e.Seq {
					digests[l.Seq] = prev
				}
			}
			if _, err = tx.Exec(ctx, `UPDATE audit SET digest=$2 WHERE id=$1`, e.ID, prev); err != nil {
				return 0, "", err
			}
			after, head = *e.Seq, *e.Seq
		}
		if len(list) < 5000 {
			return head, prev, c.relinkFrom(ctx, tx, digests)
		}
	}
}

// Head is a signed chain head: the last sealed entry's sequence number and
// digest. Collectors that keep them can later show that history up to that
// point was not changed or cut, even by someone holding the database.
type Head struct {
	Seq    int64     `json:"seq"`
	Digest string    `json:"digest"`
	At     time.Time `json:"at"`
	// Signature is Ed25519 (base64) over HeadMessage, by PublicKey.
	Signature string `json:"signature"`
	PublicKey string `json:"publicKey"`
}

// HeadMessage is what a head's signature covers.
func HeadMessage(seq int64, digest string, at time.Time) []byte {
	return []byte("wemanageit-audit-head\n" + strconv.FormatInt(seq, 10) + "\n" + digest + "\n" + at.UTC().Format(time.RFC3339Nano))
}

// VerifyHead checks a head's signature against its public key.
func VerifyHead(h Head) bool {
	key, err := base64.StdEncoding.DecodeString(h.PublicKey)
	sig, err2 := base64.StdEncoding.DecodeString(h.Signature)
	if err != nil || err2 != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key), HeadMessage(h.Seq, h.Digest, h.At), sig)
}

// Checkpoint signs the current chain head and records it as an audit.head
// entry, which is forwarded to every destination of the trail whatever its
// categories, and writes it to the service log. Nothing is written when
// the head is already a checkpoint.
func (m *Module) Checkpoint(ctx context.Context) (Head, error) {
	if _, err := m.Seal(ctx); err != nil {
		return Head{}, err
	}
	var h Head
	var action string
	err := m.DB.QueryRow(ctx, `SELECT seq,digest,action FROM audit WHERE seq IS NOT NULL ORDER BY seq DESC LIMIT 1`).Scan(&h.Seq, &h.Digest, &action)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && action == "audit.head" {
		return Head{}, nil
	}
	if err != nil {
		return Head{}, err
	}
	c, err := m.chain(ctx, m.DB)
	if err != nil {
		return Head{}, err
	}
	h.At = time.Now().UTC()
	h.PublicKey = public(c.signer)
	h.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(c.signer, HeadMessage(h.Seq, h.Digest, h.At)))
	if err = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "audit", Action: "audit.head", Resource: "audit", Outcome: "#" + strconv.FormatInt(h.Seq, 10), Category: "change", Details: h}); err != nil {
		return Head{}, err
	}
	slog.InfoContext(ctx, "Audit: chain head", "seq", h.Seq, "digest", h.Digest, "at", h.At.Format(time.RFC3339Nano), "signature", h.Signature, "public_key", h.PublicKey)
	m.nudge()
	return h, nil
}

// Interrupt marks requests recorded as started more than a day ago as
// interrupted, so entries a stopped replica left behind are sealed. A
// stream still open after a day keeps running; its entry no longer
// changes when it ends.
func (m *Module) Interrupt(ctx context.Context) (int64, error) {
	tag, err := m.DB.Exec(ctx, `UPDATE audit SET outcome='interrupted',details=COALESCE(details,'{}'::jsonb)||'{"interrupted":"no outcome after 24 hours"}'::jsonb
 WHERE outcome='started' AND created_at<now()-interval '24 hours'`)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		m.nudge()
	}
	return tag.RowsAffected(), nil
}
