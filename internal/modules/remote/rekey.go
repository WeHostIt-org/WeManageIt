package remote

import (
	"context"
	"crypto/hmac"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// When the master key is replaced, recordings move to the new one: their
// chunks are sealed again and the chain is made again. Each recording moves
// in one transaction, with an audit entry that ties the new end of its chain
// to the old one, so it still agrees with the entry that ended it.

const rekeyAction = "remote.recording.rekey"

// errRekeyed is a recording that moved to a new master key while it was
// read.
var errRekeyed = errors.New("the recording moved to a new master key while it was read")

// sealers are the keys a chunk may be under, the one to write with first;
// none when Core has no master key.
func (m *Module) sealers() []*sealer {
	if m.vault == nil {
		return nil
	}
	seal, chain := m.vault.DeriveAccepted(sealPurpose), m.vault.DeriveAccepted(chainPurpose)
	out := []*sealer{}
	for i := range min(len(seal), len(chain)) {
		if s, err := newSealer(seal[i], chain[i]); err == nil {
			out = append(out, s)
		}
	}
	return out
}

// linked says whether a chunk's MAC holds under one of the keys.
func linked(keys []*sealer, id string, seq int, bind string, prev, mac, data []byte) bool {
	for _, s := range keys {
		if hmac.Equal(mac, s.link(id, seq, bind, prev, data)) {
			return true
		}
	}
	return false
}

func openChunk(keys []*sealer, id string, seq int, bind string, data []byte) ([]byte, error) {
	err := errChunk
	for _, s := range keys {
		plain, e := s.open(id, seq, bind, data)
		if e == nil {
			return plain, nil
		}
		err = e
	}
	return nil, err
}

// rekeyed says whether c is under another master key than when it was read.
func (m *Module) rekeyed(ctx context.Context, c Recording) bool {
	var id string
	err := m.DB.QueryRow(ctx, `SELECT key_id FROM remote_recordings WHERE id::text=$1 AND tenant_id=$2`, c.ID, int64(tenant.Of(ctx))).Scan(&id)
	return err == nil && id != c.keyID
}

// Rekey moves the tenant's recordings to the master key in charge
// (keyring.Module.Derived).
func (m *Module) Rekey(ctx context.Context, dry bool) (int, error) {
	if m.vault == nil {
		return 0, nil
	}
	const where = ` FROM remote_recordings WHERE tenant_id=$1 AND COALESCE(NULLIF(key_id,''),$2)<>$3`
	args := []any{int64(tenant.Of(ctx)), m.vault.FirstID(), m.vault.ID()}
	if dry {
		left := 0
		err := m.DB.QueryRow(ctx, `SELECT count(*)`+where, args...).Scan(&left)
		return left, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text`+where+` ORDER BY id`, args...)
	if err != nil {
		return 0, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	left := 0
	for _, id := range list {
		if ctx.Err() != nil {
			return left, ctx.Err()
		}
		if e := m.rekey(ctx, id); e != nil {
			left, err = left+1, e
		}
	}
	return left, err
}

func (m *Module) rekey(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The lock keeps a session that is still recorded from adding a
		// chunk meanwhile.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM remote_recordings WHERE id::text=$1 AND tenant_id=$2 FOR UPDATE`, id, int64(tenant.Of(ctx))); err != nil {
			return err
		}
		c, err := scanRecording(tx.QueryRow(ctx, `SELECT `+recordingColumns+` FROM remote_recordings r JOIN remote_sessions s ON s.id=r.session_id
 WHERE r.id::text=$2 AND r.tenant_id=$1`, int64(tenant.Of(ctx)), id))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // Removed by its retention.
		}
		if err != nil {
			return err
		}
		keys := m.sealers()
		bind := c.bind()
		// What was changed in the database must not look right afterwards:
		// from the first chunk that does not hold, MACs stay as they are.
		whole := true
		var before, after []byte
		for seq := 0; ; seq++ {
			var mac, data []byte
			err := tx.QueryRow(ctx, `SELECT mac,data FROM remote_recording_chunks WHERE recording_id=$1::uuid AND seq=$2`, id, seq).Scan(&mac, &data)
			if errors.Is(err, pgx.ErrNoRows) {
				whole = whole && seq == c.Chunks
				break
			}
			if err != nil {
				return err
			}
			whole = whole && linked(keys, id, seq, bind, before, mac, data)
			before = mac
			plain, err := openChunk(keys, id, seq, bind, data)
			if err != nil {
				whole = false
				continue
			}
			if data, err = keys[0].seal(id, seq, bind, plain); err != nil {
				return err
			}
			if whole {
				after = keys[0].link(id, seq, bind, after, data)
				mac = after
			}
			if _, err = tx.Exec(ctx, `UPDATE remote_recording_chunks SET data=$3,mac=$4 WHERE recording_id=$1::uuid AND seq=$2`, id, seq, data, mac); err != nil {
				return err
			}
		}
		head := c.head
		if whole = whole && hmac.Equal(before, c.head); whole && c.Chunks > 0 {
			head = after
			if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: rekeyAction, Resource: "remote-session:" + c.SessionID, Outcome: "success", Category: "change",
				Details: map[string]any{"recording": id, "chunks": c.Chunks, "chainHeadBefore": hex.EncodeToString(c.head), "chainHead": hex.EncodeToString(head)}}); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE remote_recordings SET key_id=$2,chain_head=$3 WHERE id=$1::uuid`, id, m.vault.ID(), head)
		return err
	})
}
