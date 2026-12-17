package server

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
)

// coreEngineIDs returns the IDs of the Docker engines on Core's own host:
// those of Servers reached over a local socket. Infrastructure as code
// refuses a runner with one of these IDs, so a Server that reaches Core's
// engine another way (an agent on Core's host) is refused too. The answer
// is kept for ten minutes.
func coreEngineIDs(db *pgxpool.Pool, open func(context.Context, string) (*containers.Engine, error)) func(context.Context) []string {
	var mu sync.Mutex
	var ids []string
	var at time.Time
	return func(ctx context.Context) []string {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(at) < 10*time.Minute {
			return ids
		}
		var found []string
		rows, err := db.Query(ctx, `SELECT id::text FROM environments WHERE endpoint LIKE 'unix:%' LIMIT 5`)
		if err != nil {
			return ids
		}
		var envs []string
		for rows.Next() {
			var id string
			if rows.Scan(&id) == nil {
				envs = append(envs, id)
			}
		}
		rows.Close()
		for _, id := range envs {
			ask, cancel := context.WithTimeout(ctx, 10*time.Second)
			e, err := open(ask, id)
			if err == nil {
				var info struct{ ID string }
				if b, err := e.Call(ask, "GET", "/info", nil); err == nil && json.Unmarshal(b, &info) == nil && info.ID != "" {
					found = append(found, info.ID)
				}
				e.Close()
			}
			cancel()
		}
		ids, at = found, time.Now()
		return ids
	}
}
