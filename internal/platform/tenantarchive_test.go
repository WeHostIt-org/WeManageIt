package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/tenant"
)

type archivedRow struct {
	archived bool
	err      error
}

func (r archivedRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*dest[0].(*bool) = r.archived
	return nil
}

type archivedQuerier struct {
	row   archivedRow
	asked int
}

func (q *archivedQuerier) QueryRow(context.Context, string, ...any) pgx.Row {
	q.asked++
	return q.row
}

// TestTenantArchived: the platform is never archived (and costs no query),
// an archived tenant is, and a failed read counts as archived so work errs
// toward not running.
func TestTenantArchived(t *testing.T) {
	ctx := context.Background()
	q := &archivedQuerier{row: archivedRow{archived: true}}
	if TenantArchived(ctx, q, tenant.Platform) || TenantArchived(ctx, q, 0) || q.asked != 0 {
		t.Fatal("the platform counted as archived, or was asked about")
	}
	if !TenantArchived(ctx, q, 7) {
		t.Fatal("an archived tenant ran")
	}
	q.row = archivedRow{}
	if TenantArchived(ctx, q, 7) {
		t.Fatal("an active tenant counted as archived")
	}
	q.row = archivedRow{err: errors.New("connection lost")}
	if !TenantArchived(ctx, q, 7) {
		t.Fatal("a failed read let a tenant's work run")
	}
}
