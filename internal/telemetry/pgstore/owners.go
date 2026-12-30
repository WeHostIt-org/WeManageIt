package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/model"
)

// What a tenant's containers send carries their owner (model.Owner), so it
// can be limited, kept shorter, counted and deleted on its own
// (docs/TENANCY.md, "Logs and metrics per tenant").

// ownerSeries is an owner's active series and the most it may have.
type ownerSeries struct {
	most, now int64
	refused   int64
	// told are series refused lately, so each is looked up in the
	// database once, not with every sample.
	told map[string]time.Time
}

// SetOwnerLimits replaces the owners' series limits, with how many active
// series each has now.
func (s *Store) SetOwnerLimits(most, now map[string]int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := map[string]*ownerSeries{}
	for o, m := range most {
		x := &ownerSeries{most: m, now: now[o], told: map[string]time.Time{}}
		if old := s.owners[o]; old != nil {
			x.refused = old.refused
			if old.most == m {
				x.told = old.told
			}
		}
		next[o] = x
	}
	s.owners = next
}

// TakeRefused returns and clears how many new series of each owner were
// refused since the last call.
func (s *Store) TakeRefused() map[string]int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int64{}
	for o, x := range s.owners {
		if x.refused > 0 {
			out[o], x.refused = x.refused, 0
		}
	}
	return out
}

// ownerRefuses reports whether the series with key k, which this Core has
// not cached, would pass its owner's limit. A series that is stored already
// always goes on.
func (s *Store) ownerRefuses(ctx context.Context, ls model.Labels, k string) (bool, error) {
	owner := ls.Get(model.Owner)
	if owner == "" {
		return false, nil
	}
	s.mu.Lock()
	x := s.owners[owner]
	if x == nil || x.now < x.most {
		if x != nil {
			x.now++
		}
		s.mu.Unlock()
		return false, nil
	}
	if at, ok := x.told[k]; ok && s.now().Sub(at) < 10*time.Minute {
		s.mu.Unlock()
		return true, nil
	}
	s.mu.Unlock()
	var stored bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM obs_series WHERE labels_hash=$1 AND last_seen>now()-interval '2 hours')`, ls.Hash()).Scan(&stored); err != nil {
		return false, err
	}
	if stored {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(x.told) < 50_000 {
		x.told[k] = s.now()
	}
	x.refused++
	return true, nil
}

// OwnerSeriesNow counts the active series of every owner.
func (s *Store) OwnerSeriesNow(ctx context.Context) (map[string]int64, error) {
	rows, err := s.DB.Query(ctx, `SELECT labels->>'`+model.Owner+`',count(*) FROM obs_series WHERE last_seen>now()-interval '2 hours' AND labels ? '`+model.Owner+`' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var o string
		var n int64
		if err := rows.Scan(&o, &n); err != nil {
			return nil, err
		}
		out[o] = n
	}
	return out, rows.Err()
}

// MetricCount is a metric's name with its number of series.
type MetricCount struct {
	Metric string `json:"metric"`
	Series int64  `json:"series"`
}

// OwnerTopMetrics are the metrics with most active series of an owner.
func (s *Store) OwnerTopMetrics(ctx context.Context, owner string, limit int) ([]MetricCount, error) {
	rows, err := s.DB.Query(ctx, `SELECT metric,count(*) FROM obs_series WHERE labels @> $1 AND last_seen>now()-interval '2 hours' GROUP BY 1 ORDER BY 2 DESC,1 LIMIT $2`, ownerLabel(owner, nil), limit)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[MetricCount])
	if out == nil {
		out = []MetricCount{}
	}
	return out, err
}

// ownerLabel is the labels an owner's rows contain, with more of them.
func ownerLabel(owner string, more map[string]string) []byte {
	l := map[string]string{model.Owner: owner}
	for k, v := range more {
		if v != "" {
			l[k] = v
		}
	}
	b, _ := json.Marshal(l)
	return b
}

// Erase chooses what DeleteOwner deletes.
type Erase struct {
	Logs, Metrics bool
	// Environment and Container narrow it to one server or container.
	Environment, Container string
	// Before keeps what is newer; zero deletes everything.
	Before time.Time
	// Series also forgets which series and streams there were.
	Series bool
}

// DeleteOwner deletes an owner's lines and samples and returns how many
// lines, and how many chunks of samples, are gone. Other owners' and the
// platform's data has other streams and series, so it is never touched.
func (s *Store) DeleteOwner(ctx context.Context, owner string, e Erase) (lines, chunks int64, err error) {
	if owner == "" {
		return 0, 0, errors.New("no owner named")
	}
	if e.Logs {
		ids, err := s.ownerIDs(ctx, "obs_log_streams", ownerLabel(owner, map[string]string{model.Environment: e.Environment, "container": e.Container}))
		if err != nil {
			return lines, chunks, err
		}
		n, err := s.deleteRows(ctx, `DELETE FROM obs_logs WHERE stream_id=ANY($1)`, `ts_ns`, ids, e.Before.UnixNano(), e.Before.IsZero())
		lines += n
		if err != nil {
			return lines, chunks, err
		}
		if e.Series {
			if _, err := s.DB.Exec(ctx, `DELETE FROM obs_log_streams WHERE id=ANY($1)`, ids); err != nil {
				return lines, chunks, err
			}
		}
	}
	if e.Metrics {
		// Samples still in memory are written first, so they go too.
		if err := s.Flush(ctx); err != nil {
			return lines, chunks, err
		}
		ids, err := s.ownerIDs(ctx, "obs_series", ownerLabel(owner, map[string]string{model.Environment: e.Environment, "name": e.Container}))
		if err != nil {
			return lines, chunks, err
		}
		for _, t := range [][2]string{{"obs_chunks", "start_ms"}, {"obs_rollups", "start_ms"}, {"obs_samples_head", "ts_ms"}, {"obs_exemplars", "ts_ms"}} {
			n, err := s.deleteRows(ctx, `DELETE FROM `+t[0]+` WHERE series_id=ANY($1)`, t[1], ids, e.Before.UnixMilli(), e.Before.IsZero())
			chunks += n
			if err != nil {
				return lines, chunks, err
			}
		}
		if e.Series {
			if _, err := s.DB.Exec(ctx, `DELETE FROM obs_series WHERE id=ANY($1)`, ids); err != nil {
				return lines, chunks, err
			}
		}
	}
	if e.Series {
		s.mu.Lock()
		s.series = map[string]int64{}
		s.mu.Unlock()
	}
	return lines, chunks, nil
}

func (s *Store) ownerIDs(ctx context.Context, table string, labels []byte) ([]int64, error) {
	rows, err := s.DB.Query(ctx, `SELECT id FROM `+table+` WHERE labels @> $1`, labels)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// deleteRows runs sql for the IDs a thousand at a time, so no statement
// holds many rows, only before the cutoff unless all.
func (s *Store) deleteRows(ctx context.Context, sql, column string, ids []int64, cutoff int64, all bool) (int64, error) {
	var total int64
	for len(ids) > 0 {
		n := min(len(ids), 1000)
		args, q := []any{ids[:n]}, sql
		if !all {
			args, q = append(args, cutoff), sql+` AND `+column+`<$2`
		}
		tag, err := s.DB.Exec(ctx, q, args...)
		total += tag.RowsAffected()
		if err != nil {
			return total, err
		}
		ids = ids[n:]
	}
	return total, nil
}

// Forget empties the cache of known series and streams, as a restart does.
func (s *Store) Forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.series, s.perSrc = map[string]int64{}, map[string]int{}
}
