package audit

import (
	"context"
	"strconv"

	"wemanageit/internal/platform"
)

// BlankTenant takes the words out of the Activity of tenant t, which is
// being erased: who, what, from where, and the details. The entries keep
// their place, time and action, because they are links of the sealed chain
// the platform's own trail is in. As when stored entries are redacted
// (Reredact), a chain that verifies is sealed again from the first entry
// that changed, and an audit.erase entry records the head it replaces; one
// that does not keeps its digests, so that nothing hides what broke it. It
// returns how many entries it changed.
func (m *Module) BlankTenant(ctx context.Context, t int64) (int64, error) {
	if t <= 1 {
		return 0, nil
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout=0`); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.audit.seal'))`); err != nil {
		return 0, err
	}
	if _, err = m.sealIn(ctx, tx); err != nil {
		return 0, err
	}
	const words = `tenant_id=$1 AND (actor IS DISTINCT FROM 'erased' OR actor_id<>'' OR resource<>'' OR address<>'' OR details IS NOT NULL OR outcome<>split_part(outcome,':',1))`
	var first *int64
	var n int64
	if err = tx.QueryRow(ctx, `SELECT min(seq),count(*) FROM audit WHERE `+words, t).Scan(&first, &n); err != nil || n == 0 {
		return 0, err
	}
	v, err := m.verify(ctx, tx)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `UPDATE audit SET actor='erased',actor_id='',resource='',address='',details=NULL,outcome=split_part(outcome,':',1) WHERE `+words, t); err != nil {
		return 0, err
	}
	details := map[string]any{"tenant": t, "entries": n}
	outcome := "success: " + strconv.FormatInt(n, 10) + " entries blanked"
	switch {
	case first == nil:
	case v.OK:
		details["previousHead"] = map[string]any{"seq": v.HeadSeq, "digest": v.Head}
		details["resealedFrom"] = *first
		seq, digest, err := m.reseal(ctx, tx, *first)
		if err != nil {
			return 0, err
		}
		details["head"] = map[string]any{"seq": seq, "digest": digest}
	default:
		details["reason"] = "the chain did not verify, so the entries keep their digests"
		outcome += "; the chain did not verify, so they keep their digests"
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "audit", Action: "audit.erase", Resource: "audit", Outcome: outcome, Category: "change", Details: details}); err != nil {
		return 0, err
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, err
	}
	// Collectors get the new head next to the entry that explains it.
	_, err = m.Checkpoint(ctx)
	return n, err
}
