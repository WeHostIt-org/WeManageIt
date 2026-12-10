package observability

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
)

// A Grafana instance that answers every request in full cannot make a
// migration read without end: the whole read is bounded, and the plan
// says where it stopped.
func TestMigrationReadIsBounded(t *testing.T) {
	m, db := testModule(t)
	was := migrationReadLimit
	migrationReadLimit = 3 << 20
	defer func() { migrationReadLimit = was }()
	var dashboards atomic.Int64
	big := `{"dashboard":{"title":"x","panels":[],"pad":"` + strings.Repeat("a", 512<<10) + `"}}`
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/search":
			hits := make([]map[string]string, 500)
			for i := range hits {
				hits[i] = map[string]string{"uid": fmt.Sprintf("d%d", i), "title": "D"}
			}
			_ = json.NewEncoder(w).Encode(hits)
		case strings.HasPrefix(r.URL.Path, "/api/dashboards/uid/"):
			dashboards.Add(1)
			_, _ = w.Write([]byte(big))
		default:
			_, _ = w.Write([]byte("[]"))
		}
	}))
	defer fake.Close()
	id := uuid.NewString()
	if _, err := db.Exec(context.Background(), `INSERT INTO obs_migrations(id, source_url, state, created_by) VALUES($1,$2,'reading','t')`, id, fake.URL); err != nil {
		t.Fatal(err)
	}
	m.readGrafana(context.Background(), id, fake.URL, "token", true)
	if n := dashboards.Load(); n > 8 {
		t.Fatalf("read %d dashboards of 512 KiB past a 3 MiB limit", n)
	}
	var raw []byte
	if err := db.QueryRow(context.Background(), `SELECT plan FROM obs_migrations WHERE id=$1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plan MigrationPlan
	_ = json.Unmarshal(raw, &plan)
	if len(plan.Dashboards) == 0 || !strings.Contains(strings.Join(plan.Errors, " "), "256 MiB") {
		t.Fatalf("plan: %d dashboards, errors %v", len(plan.Dashboards), plan.Errors)
	}
}
