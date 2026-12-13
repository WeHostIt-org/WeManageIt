package versions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

type countRow struct {
	n   int
	err error
}

func (r countRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*dest[0].(*int) = r.n
	return nil
}

type countDB struct {
	row   countRow
	query string
}

func (d *countDB) QueryRow(_ context.Context, query string, _ ...any) pgx.Row {
	d.query = query
	return d.row
}

// TestRemediationRuns counts the remediation runs whose execution is
// pending or running, which refuse a Core upgrade, and never refuses one
// it cannot judge (no Vulnerabilities module).
func TestRemediationRuns(t *testing.T) {
	db := &countDB{row: countRow{n: 2}}
	if n := remediationRuns(context.Background(), db); n != 2 || !strings.Contains(db.query, "r.status IN ('queued','running')") || !strings.Contains(db.query, "j.state IN ('pending','running')") {
		t.Fatalf("%d %s", n, db.query)
	}
	if n := remediationRuns(context.Background(), &countDB{row: countRow{err: errors.New(`relation "vuln_runs" does not exist`)}}); n != 0 {
		t.Fatalf("without the module %d", n)
	}
}
