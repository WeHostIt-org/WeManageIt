package audit

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// The chain: each finished entry gets the next sequence number and a
// digest, an HMAC (keyed from the master key) over the previous digest and
// the entry's fields. Changing, removing or reordering a sealed entry
// breaks every digest after it, and without the master key the digests
// cannot be recomputed to hide it. Entries are sealed in commit order, not
// ID order, by one sealer at a time, so a transaction that commits late
// cannot slip in behind sealed entries. Requests still running stay
// unsealed until they finish.

// digestOf computes an entry's digest from the previous one.
func digestOf(key []byte, prev string, seq int64, e Event) string {
	h := hmac.New(sha256.New, key)
	details := string(e.Details)
	if details == "null" {
		details = ""
	}
	for _, field := range []string{prev, strconv.FormatInt(seq, 10), strconv.FormatInt(e.ID, 10), e.At.UTC().Format(time.RFC3339Nano), e.Actor, e.ActorID, e.Action, e.Resource, e.Outcome, e.Category, e.Address, details} {
		h.Write([]byte(strconv.Itoa(len(field))))
		h.Write([]byte{':'})
		h.Write([]byte(field))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// anchorMAC keys the anchor, so moving it (to pass removed entries off as
// pruned by retention) needs the master key too.
func anchorMAC(key []byte, seq int64, digest string) string {
	h := hmac.New(sha256.New, key)
	h.Write([]byte("anchor:" + strconv.FormatInt(seq, 10) + ":" + digest))
	return hex.EncodeToString(h.Sum(nil))
}

// Seal chains finished entries and returns how many it sealed.
func (m *Module) Seal(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := m.sealBatch(ctx)
		total += n
		if err != nil || n < 500 {
			return total, err
		}
	}
}

func (m *Module) sealBatch(ctx context.Context) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.seal'))`); err != nil {
		return 0, err
	}
	n, err := m.sealRows(ctx, tx)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}

// sealIn seals every finished entry inside tx, which holds the seal lock.
func (m *Module) sealIn(ctx context.Context, tx pgx.Tx) (int, error) {
	total := 0
	for {
		n, err := m.sealRows(ctx, tx)
		total += n
		if err != nil || n < 500 {
			return total, err
		}
	}
}

// sealRows seals up to 500 finished entries inside tx.
func (m *Module) sealRows(ctx context.Context, tx pgx.Tx) (int, error) {
	c, err := m.chain(ctx, tx)
	if err != nil {
		return 0, err
	}
	var seq int64
	var prev string
	err = tx.QueryRow(ctx, `SELECT COALESCE((SELECT seq FROM audit WHERE seq IS NOT NULL ORDER BY seq DESC LIMIT 1),anchor_seq),
 COALESCE((SELECT digest FROM audit WHERE seq IS NOT NULL ORDER BY seq DESC LIMIT 1),anchor_digest) FROM audit_settings`).Scan(&seq, &prev)
	if err != nil {
		return 0, err
	}
	// Rows written without a category get theirs before sealing, so the
	// sealed value is the one shown.
	if _, err = tx.Exec(ctx, `UPDATE audit SET category=`+categoryExpr+` WHERE seq IS NULL AND category=''`); err != nil {
		return 0, err
	}
	rows, err := tx.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq IS NULL AND outcome<>'started' ORDER BY id LIMIT 500 FOR UPDATE`)
	if err != nil {
		return 0, err
	}
	list := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return 0, err
	}
	for _, e := range list {
		seq++
		prev = digestOf(c.key, prev, seq, e)
		if _, err = tx.Exec(ctx, `UPDATE audit SET seq=$2,digest=$3 WHERE id=$1`, e.ID, seq, prev); err != nil {
			return 0, err
		}
	}
	return len(list), nil
}

// Verification is the result of checking the chain.
type Verification struct {
	OK       bool      `json:"ok"`
	Verified int64     `json:"verified"`
	HeadSeq  int64     `json:"headSeq"`
	Head     string    `json:"head"`
	Unsealed int64     `json:"unsealed"`
	Anchor   int64     `json:"anchor"`
	Problems []Problem `json:"problems"`
	At       time.Time `json:"at"`
	// SigningKey is the Ed25519 public key (base64) that signs exported
	// chain heads (audit.head entries).
	SigningKey string `json:"signingKey"`
	// Links are the replacements of the master key the chain went through.
	Links []Link `json:"links"`
}

// Problem is a place where the chain does not hold.
type Problem struct {
	Seq    int64  `json:"seq"`
	ID     int64  `json:"id"`
	Reason string `json:"reason"`
}

// Verify recomputes every digest from the anchor. It reports missing
// sequence numbers (removed entries) and digests that do not match
// (changed entries), up to 50 problems.
func (m *Module) Verify(ctx context.Context) (Verification, error) {
	return m.verify(ctx, m.DB)
}

// querier is the pool or a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (m *Module) verify(ctx context.Context, q querier) (Verification, error) {
	v := Verification{Problems: []Problem{}, At: time.Now()}
	c, err := m.chain(ctx, q)
	if errors.Is(err, errKey) {
		// The chain says it ends under a key that was replaced: somebody
		// removed the link.
		v.Problems = append(v.Problems, Problem{Reason: "the chain ends under a master key that is not in use"})
		c.key, c.signer = m.Vault.Derive(chainPurpose), ed25519.NewKeyFromSeed(m.Vault.Derive(signerPurpose))
	} else if err != nil {
		return v, err
	}
	v.SigningKey, v.Links = public(c.signer), append([]Link{}, c.links...)
	v.Problems = append(v.Problems, c.problems()...)
	var prev, mac string
	if err := q.QueryRow(ctx, `SELECT anchor_seq,anchor_digest,anchor_mac,(SELECT count(*) FROM audit WHERE seq IS NULL) FROM audit_settings`).Scan(&v.Anchor, &prev, &mac, &v.Unsealed); err != nil {
		return v, err
	}
	if !hmac.Equal([]byte(mac), []byte(anchorMAC(c.key, v.Anchor, prev))) {
		v.Problems = append(v.Problems, Problem{Seq: v.Anchor, Reason: "the anchor was moved without the key"})
	}
	expected := v.Anchor + 1
	after := v.Anchor
	for {
		rows, err := q.Query(ctx, `SELECT `+eventColumns+` FROM audit WHERE seq>$1 ORDER BY seq LIMIT 5000`, after)
		if err != nil {
			return v, err
		}
		n := 0
		for rows.Next() {
			e, err := scanEvent(rows)
			if err != nil {
				rows.Close()
				return v, err
			}
			n++
			after = *e.Seq
			if *e.Seq != expected && len(v.Problems) < 50 {
				v.Problems = append(v.Problems, Problem{Seq: expected, ID: e.ID, Reason: strconv.FormatInt(*e.Seq-expected, 10) + " entries missing before this one"})
			}
			for _, l := range c.links {
				if l.Seq == *e.Seq && l.Digest != e.Digest && len(v.Problems) < 50 {
					v.Problems = append(v.Problems, Problem{Seq: *e.Seq, ID: e.ID, Reason: "entries before the master key was replaced were changed"})
				}
			}
			if want := digestOf(c.keyAt(*e.Seq), prev, *e.Seq, e); want != e.Digest {
				if len(v.Problems) < 50 {
					v.Problems = append(v.Problems, Problem{Seq: *e.Seq, ID: e.ID, Reason: "the entry or one before it was changed"})
				}
			} else {
				v.Verified++
			}
			// Continue from the stored digest so one change is reported
			// once, not for every entry after it.
			prev, expected = e.Digest, *e.Seq+1
			v.HeadSeq, v.Head = *e.Seq, e.Digest
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return v, err
		}
		if n < 5000 {
			break
		}
	}
	if n := len(c.links); n > 0 && max(v.HeadSeq, v.Anchor) < c.links[n-1].Seq {
		v.Problems = append(v.Problems, Problem{Seq: c.links[n-1].Seq, Reason: "the entries up to this one are missing"})
	}
	v.OK = len(v.Problems) == 0
	return v, nil
}

func (m *Module) verifyHTTP(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_, _ = m.Seal(r.Context())
	v, err := m.Verify(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not verify the audit trail")
		return
	}
	outcome := "intact"
	if !v.OK {
		outcome = "broken: " + strconv.Itoa(len(v.Problems)) + " problems"
	}
	platform.Audit(m.DB, r, "audit.verify", "audit", outcome)
	platform.JSON(w, 200, v)
}

// Prune deletes sealed entries past retention that every enabled
// destination has forwarded, and moves the anchor to the last one removed.
func (m *Module) Prune(ctx context.Context) (int64, error) {
	s, err := m.settings(ctx)
	if err != nil || s.RetentionDays == 0 {
		return 0, err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.seal'))`); err != nil {
		return 0, err
	}
	var last int64
	var digest string
	err = tx.QueryRow(ctx, `SELECT COALESCE(max(seq),0),COALESCE((array_agg(digest ORDER BY seq DESC))[1],'') FROM audit
 WHERE seq IS NOT NULL AND created_at<now()-make_interval(days=>$1) AND seq<=COALESCE((SELECT min(audit_cursor) FROM audit_destinations WHERE enabled AND 'audit'=ANY(sources)),seq)`, s.RetentionDays).Scan(&last, &digest)
	if err != nil || last == 0 {
		return 0, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM audit WHERE seq IS NOT NULL AND seq<=$1`, last)
	if err != nil {
		return 0, err
	}
	c, err := m.chain(ctx, tx)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE audit_settings SET anchor_seq=$1,anchor_digest=$2,anchor_mac=$3`, last, digest, anchorMAC(c.key, last, digest)); err != nil {
		return 0, err
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "retention", Action: "audit.prune", Resource: "audit", Outcome: "removed " + strconv.FormatInt(tag.RowsAffected(), 10) + " entries through #" + strconv.FormatInt(last, 10), Category: "change"}); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

// keepShort trims a value for an outcome.
func keepShort(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}
