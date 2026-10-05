package jobs

import (
	"context"
	"testing"
)

func TestReconcileBothVersionTwoSchemas(t *testing.T) {
	for _, shape := range []string{"procedures", "leases"} {
		t.Run(shape, func(t *testing.T) {
			m, _ := fixture(t)
			ctx := context.Background()
			_, err := m.DB.Exec(ctx, `DELETE FROM module_migrations WHERE module='jobs' AND version=3`)
			if err != nil {
				t.Fatal(err)
			}
			if shape == "procedures" {
				_, err = m.DB.Exec(ctx, `DROP TABLE job_leases`)
			} else {
				_, err = m.DB.Exec(ctx, `ALTER TABLE jobs DROP COLUMN parent_id; ALTER TABLE jobs DROP COLUMN stage_index`)
			}
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if _, err = New(ctx, m.DB, m.Vault); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := m.DB.Query(ctx, `SELECT parent_id,stage_index FROM jobs`)
			if err != nil {
				t.Fatal(err)
			}
			rows.Close()
			rows, err = m.DB.Query(ctx, `SELECT resource FROM job_leases`)
			if err != nil {
				t.Fatal(err)
			}
			rows.Close()
		})
	}
}
