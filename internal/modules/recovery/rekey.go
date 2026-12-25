package recovery

import (
	"context"
	"crypto/hmac"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

// Rekey signs the tenant's published versions and run records again with the
// master key in charge (keyring.Module.Derived). What does not match its
// signature under either key stays as it is, and is still refused.
func (m *Module) Rekey(ctx context.Context, dry bool) (int, error) {
	keys := m.signKeys()
	if len(keys) < 2 {
		return 0, nil
	}
	t := int64(tenant.Of(ctx))
	left, err := m.rekeyVersions(ctx, t, keys, dry)
	if err != nil {
		return left, err
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM recovery_runs WHERE tenant_id=$1 ORDER BY id`, t)
	if err != nil {
		return left, err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return left, err
	}
	for _, id := range runs {
		var old bool
		err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
			old, err = m.rekeyRun(ctx, tx, t, id, dry)
			return err
		})
		if err != nil {
			return left + 1, err
		}
		if old && dry {
			left++
		}
	}
	return left, nil
}

func (m *Module) rekeyVersions(ctx context.Context, t int64, keys [][]byte, dry bool) (int, error) {
	rows, err := m.DB.Query(ctx, `SELECT plan_id::text,version,definition_hash,signature FROM recovery_plan_versions WHERE tenant_id=$1 AND signature<>''`, t)
	if err != nil {
		return 0, err
	}
	type version struct {
		Plan      string
		Version   int
		Hash, Sig string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[version])
	if err != nil {
		return 0, err
	}
	left := 0
	for _, v := range list {
		if !hmac.Equal([]byte(v.Sig), []byte(signVersionWith(keys[1], v.Plan, v.Version, v.Hash))) {
			continue
		}
		if dry {
			left++
			continue
		}
		if _, err = m.DB.Exec(ctx, `UPDATE recovery_plan_versions SET signature=$4 WHERE tenant_id=$1 AND plan_id::text=$2 AND version=$3 AND signature=$5`,
			t, v.Plan, v.Version, signVersionWith(keys[0], v.Plan, v.Version, v.Hash), v.Sig); err != nil {
			return left + 1, err
		}
	}
	return left, nil
}

// rekeyRun reports whether a run's record has anything under the other key,
// and signs that again unless dry.
func (m *Module) rekeyRun(ctx context.Context, tx pgx.Tx, t int64, runID string, dry bool) (bool, error) {
	var sealed int64
	var sealMac string
	// The lock keeps the engine from adding an event meanwhile.
	if err := tx.QueryRow(ctx, `SELECT sealed_seq,seal_mac FROM recovery_runs WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, t, runID).Scan(&sealed, &sealMac); err != nil {
		return false, err
	}
	keys := m.eventKeys()
	if len(keys) < 2 {
		return false, nil
	}
	rows, err := tx.Query(ctx, `SELECT id,seq,at,actor,actor_id,kind,step_id,message,mac FROM recovery_run_events WHERE tenant_id=$1 AND run_id::text=$2 ORDER BY seq,id`, t, runID)
	if err != nil {
		return false, err
	}
	type event struct {
		ID, Seq                                     int64
		At                                          time.Time
		Actor, ActorID, Kind, StepID, Message, Hash string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[event])
	if err != nil {
		return false, err
	}
	old := false
	was, is := map[int64]string{}, map[int64]string{}
	for _, e := range list {
		body := eventBody(t, runID, e.At, e.Actor, e.ActorID, e.Kind, e.StepID, e.Message)
		was[e.Seq], is[e.Seq] = e.Hash, e.Hash
		if !hmac.Equal([]byte(e.Hash), []byte(eventMAC(keys[1], e.Seq, body))) {
			continue
		}
		old = true
		is[e.Seq] = eventMAC(keys[0], e.Seq, body)
	}
	sealOld := sealed > 0 && hmac.Equal([]byte(sealMac), []byte(sealMAC(keys[1], t, runID, sealed, was[sealed])))
	if old = old || sealOld; !old || dry {
		return old, nil
	}
	// Only a record that holds gets a new seal in the audit trail; one that
	// does not still disagrees with the seal that is there.
	whole := m.verifyIn(ctx, tx, t, runID) == ""
	for _, e := range list {
		if is[e.Seq] == e.Hash {
			continue
		}
		if _, err = tx.Exec(ctx, `UPDATE recovery_run_events SET mac=$3 WHERE tenant_id=$1 AND id=$2`, t, e.ID, is[e.Seq]); err != nil {
			return old, err
		}
	}
	if sealOld {
		if _, err = tx.Exec(ctx, `UPDATE recovery_runs SET seal_mac=$3 WHERE tenant_id=$1 AND id::text=$2`, t, runID, sealMAC(keys[0], t, runID, sealed, is[sealed])); err != nil {
			return old, err
		}
	}
	if whole && sealed > 0 {
		return old, m.sealAudit(ctx, tx, runID, sealed, is[sealed], sealMAC(keys[0], t, runID, sealed, is[sealed]))
	}
	return old, nil
}
