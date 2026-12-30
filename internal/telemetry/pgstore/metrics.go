package pgstore

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/chunk"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Retention sets how long each kind of data is kept.
type Retention struct {
	Raw      time.Duration `json:"raw"`     // samples at full resolution
	FiveMin  time.Duration `json:"fiveMin"` // 5-minute rollups
	Hour     time.Duration `json:"hour"`    // 1-hour rollups
	Logs     time.Duration `json:"logs"`
	Traces   time.Duration `json:"traces"`
	Exemplar time.Duration `json:"exemplars"`
}

// DefaultRetention is decision 2 of the design.
var DefaultRetention = Retention{
	Raw: 15 * 24 * time.Hour, FiveMin: 90 * 24 * time.Hour, Hour: 400 * 24 * time.Hour,
	Logs: 7 * 24 * time.Hour, Traces: 3 * 24 * time.Hour, Exemplar: 3 * 24 * time.Hour,
}

// chunkSpan is the width of a raw chunk.
const chunkSpan = 2 * time.Hour

// Stats are the store's counters since start.
type Stats struct {
	SamplesWritten  atomic.Int64
	SamplesDropped  atomic.Int64 // late (behind compaction) or over limits
	SeriesCreated   atomic.Int64
	SeriesRefused   atomic.Int64
	LinesWritten    atomic.Int64
	SpansWritten    atomic.Int64
	FlushErrors     atomic.Int64
	LastFlushMillis atomic.Int64
}

// Store is the Postgres telemetry store.
type Store struct {
	DB  *Conn
	Now func() time.Time
	// MaxSeriesPerSender caps new series per sender source (0: 20 000).
	MaxSeriesPerSender int

	Stats Stats

	mu      sync.Mutex
	series  map[string]int64        // hex(labels hash) -> id
	perSrc  map[string]int          // active series created per sender source
	owners  map[string]*ownerSeries // the tenants with a series limit
	head    []headSample
	exemp   []exemplarRow
	through atomic.Int64 // compaction watermark (ms); older samples are refused
	// OnLogs sees every written batch of lines (the live tail hub).
	OnLogs   func([]model.LogLine)
	ensuredH map[string]bool
}

type headSample struct {
	id int64
	t  int64
	v  float64
}

type exemplarRow struct {
	id     int64
	t      int64
	v      float64
	labels []byte
}

// New makes a store; call Migrate first.
func New(db *Conn) *Store {
	return &Store{DB: db, Now: time.Now, series: map[string]int64{}, perSrc: map[string]int{}, ensuredH: map[string]bool{}}
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Load reads the compaction watermark; call before writing.
func (s *Store) Load(ctx context.Context) error {
	var t int64
	err := s.DB.QueryRow(ctx, `SELECT through_ms FROM obs_compaction WHERE signal='metrics'`).Scan(&t)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	s.through.Store(t)
	now := s.now()
	return s.EnsurePartitions(ctx, now)
}

// EnsurePartitions creates the partitions for the hours and days around now.
func (s *Store) EnsurePartitions(ctx context.Context, now time.Time) error {
	for _, step := range []struct {
		p        partitioned
		from, to time.Time
	}{
		{headParts, now.Add(-3 * time.Hour), now.Add(3 * time.Hour)},
		{exemplarParts, now.Add(-24 * time.Hour), now.Add(48 * time.Hour)},
		{chunkParts, now.Add(-48 * time.Hour), now.Add(48 * time.Hour)},
		{rollupParts, now.AddDate(0, -1, 0), now.AddDate(0, 1, 0)},
		{logParts, now.Add(-24 * time.Hour), now.Add(48 * time.Hour)},
		{spanParts, now.Add(-24 * time.Hour), now.Add(48 * time.Hour)},
		{traceParts, now.Add(-24 * time.Hour), now.Add(48 * time.Hour)},
	} {
		if err := ensure(ctx, s.DB, step.p, step.from, step.to); err != nil {
			return err
		}
	}
	return nil
}

func seriesKey(ls model.Labels) string { return hex.EncodeToString(ls.Hash()) }

// seriesID returns (and creates) the ID of a label set.
func (s *Store) seriesID(ctx context.Context, ls model.Labels, source string) (int64, bool, error) {
	k := seriesKey(ls)
	s.mu.Lock()
	id, ok := s.series[k]
	s.mu.Unlock()
	if ok {
		return id, true, nil
	}
	labels, _ := json.Marshal(ls.Map())
	var created bool
	err := s.DB.QueryRow(ctx, `INSERT INTO obs_series(metric, labels, labels_hash, environment_id, tenant) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (labels_hash) DO UPDATE SET last_seen=now() RETURNING id, (xmax = 0)`,
		ls.Get(model.MetricName), labels, ls.Hash(), ls.Get(model.Environment), ls.Get(model.Tenant)).Scan(&id, &created)
	if err != nil {
		return 0, false, err
	}
	s.mu.Lock()
	s.series[k] = id
	if created {
		s.perSrc[source]++
		s.Stats.SeriesCreated.Add(1)
	}
	s.mu.Unlock()
	return id, true, nil
}

// AppendSeries buffers samples; Flush writes them.
func (s *Store) AppendSeries(ctx context.Context, source string, ss []model.Series, exemplars map[int][]model.Exemplar) error {
	limit := s.MaxSeriesPerSender
	if limit <= 0 {
		limit = 20000
	}
	watermark := s.through.Load()
	for i, sr := range ss {
		if len(sr.Samples) == 0 || sr.Labels.Get(model.MetricName) == "" {
			continue
		}
		k := seriesKey(sr.Labels)
		s.mu.Lock()
		_, known := s.series[k]
		over := !known && s.perSrc[source] >= limit
		s.mu.Unlock()
		if over {
			s.Stats.SeriesRefused.Add(1)
			s.Stats.SamplesDropped.Add(int64(len(sr.Samples)))
			continue
		}
		if !known {
			refused, err := s.ownerRefuses(ctx, sr.Labels, k)
			if err != nil {
				return err
			}
			if refused {
				s.Stats.SeriesRefused.Add(1)
				s.Stats.SamplesDropped.Add(int64(len(sr.Samples)))
				continue
			}
		}
		id, _, err := s.seriesID(ctx, sr.Labels, source)
		if err != nil {
			return err
		}
		s.mu.Lock()
		for _, p := range sr.Samples {
			if p.T < watermark {
				s.Stats.SamplesDropped.Add(1)
				continue
			}
			s.head = append(s.head, headSample{id, p.T, p.V})
		}
		for _, e := range exemplars[i] {
			b, _ := json.Marshal(e.Labels.Map())
			s.exemp = append(s.exemp, exemplarRow{id, e.T, e.V, b})
		}
		over = len(s.head) > 2_000_000
		s.mu.Unlock()
		if over {
			// A burst larger than the buffer is written at once.
			if err := s.Flush(ctx); err != nil {
				return err
			}
		}
	}
	return nil
}

// SaveMetadata records metric types, units and help.
func (s *Store) SaveMetadata(ctx context.Context, metric, typ, unit, help string) error {
	_, err := s.DB.Exec(ctx, `INSERT INTO obs_metric_meta VALUES($1,$2,$3,$4) ON CONFLICT (metric) DO UPDATE SET
		type=CASE WHEN excluded.type<>'' THEN excluded.type ELSE obs_metric_meta.type END,
		unit=CASE WHEN excluded.unit<>'' THEN excluded.unit ELSE obs_metric_meta.unit END,
		help=CASE WHEN excluded.help<>'' THEN excluded.help ELSE obs_metric_meta.help END`, metric, typ, unit, help)
	return err
}

// Flush writes buffered samples with COPY.
func (s *Store) Flush(ctx context.Context) error {
	s.mu.Lock()
	head, ex := s.head, s.exemp
	s.head, s.exemp = nil, nil
	s.mu.Unlock()
	if len(head) == 0 && len(ex) == 0 {
		return nil
	}
	start := time.Now()
	// Make sure every hour the samples fall in has a partition.
	hours := map[int64]bool{}
	for _, h := range head {
		hours[h.t/3600000] = true
	}
	for hr := range hours {
		t := time.UnixMilli(hr * 3600000)
		name, _, _ := headParts.bounds(t)
		s.mu.Lock()
		done := s.ensuredH[name]
		s.mu.Unlock()
		if !done {
			if err := ensure(ctx, s.DB, headParts, t, t); err != nil {
				s.requeue(head, ex)
				return err
			}
			s.mu.Lock()
			s.ensuredH[name] = true
			s.mu.Unlock()
		}
	}
	rows := make([][]any, len(head))
	for i, h := range head {
		rows[i] = []any{h.id, h.t, h.v}
	}
	if _, err := s.DB.CopyFrom(ctx, pgx.Identifier{"obs_samples_head"}, []string{"series_id", "ts_ms", "value"}, pgx.CopyFromRows(rows)); err != nil {
		s.Stats.FlushErrors.Add(1)
		s.requeue(head, ex)
		return err
	}
	if len(ex) > 0 {
		days := map[int64]bool{}
		for _, e := range ex {
			days[e.t/86400000] = true
		}
		for d := range days {
			t := time.UnixMilli(d * 86400000)
			_ = ensure(ctx, s.DB, exemplarParts, t, t)
		}
		erows := make([][]any, len(ex))
		for i, e := range ex {
			erows[i] = []any{e.id, e.t, e.v, e.labels}
		}
		_, _ = s.DB.CopyFrom(ctx, pgx.Identifier{"obs_exemplars"}, []string{"series_id", "ts_ms", "value", "labels"}, pgx.CopyFromRows(erows))
	}
	s.Stats.SamplesWritten.Add(int64(len(head)))
	s.Stats.LastFlushMillis.Store(time.Since(start).Milliseconds())
	return nil
}

func (s *Store) requeue(head []headSample, ex []exemplarRow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Keep at most the newest 2M samples when Postgres is unavailable.
	s.head = append(head, s.head...)
	if len(s.head) > 2_000_000 {
		drop := len(s.head) - 2_000_000
		s.Stats.SamplesDropped.Add(int64(drop))
		s.head = s.head[drop:]
	}
	s.exemp = append(ex, s.exemp...)
}

// SeriesRow is one stored series.
type SeriesRow struct {
	ID     int64
	Labels model.Labels
}

// FindSeries returns the series matching ms, using the metric name or
// equality matchers to narrow the scan.
func (s *Store) FindSeries(ctx context.Context, ms []*promql.Matcher, since time.Time) ([]SeriesRow, error) {
	var metric string
	contains := map[string]string{}
	for _, m := range ms {
		if m.Type != promql.MatchEqual || m.Value == "" {
			continue
		}
		if m.Name == model.MetricName {
			metric = m.Value
		} else {
			contains[m.Name] = m.Value
		}
	}
	q := `SELECT id, labels FROM obs_series WHERE last_seen >= $1`
	args := []any{since}
	if metric != "" {
		args = append(args, metric)
		q += fmt.Sprintf(` AND metric = $%d`, len(args))
	}
	if len(contains) > 0 {
		b, _ := json.Marshal(contains)
		args = append(args, b)
		q += fmt.Sprintf(` AND labels @> $%d`, len(args))
	}
	q += ` LIMIT 200001`
	rows, err := s.DB.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SeriesRow
	for rows.Next() {
		var id int64
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		ls := model.FromMap(m)
		if promql.MatchLabels(ms, ls) {
			out = append(out, SeriesRow{id, ls})
		}
	}
	if len(out) > 200000 {
		return nil, errors.New("selector matches more than 200 000 series; add label filters")
	}
	return out, rows.Err()
}

// Select implements promql.Querier over raw samples (head, buffer and
// chunks), or over rollups when the range starts before raw retention.
func (s *Store) Select(ctx context.Context, mint, maxt int64, ms []*promql.Matcher) ([]model.Series, error) {
	return s.SelectWith(ctx, mint, maxt, ms, DefaultRetention, 0)
}

// SelectWith reads with an explicit retention and step: steps of 5 minutes
// or more over ranges longer than two days read rollups.
func (s *Store) SelectWith(ctx context.Context, mint, maxt int64, ms []*promql.Matcher, ret Retention, step time.Duration) ([]model.Series, error) {
	return s.SelectAggWith(ctx, mint, maxt, ms, ret, step, "")
}

// SelectAggWith is SelectWith reading a bucket aggregate from rollups
// (promql.AggMin, AggMax, AggSum or AggCount; "" for the last value). The
// newest part, still raw, keeps its values, except for AggCount, where
// each raw sample counts 1 (stale markers not at all).
func (s *Store) SelectAggWith(ctx context.Context, mint, maxt int64, ms []*promql.Matcher, ret Retention, step time.Duration, agg string) ([]model.Series, error) {
	switch agg {
	case "", promql.AggMin, promql.AggMax, promql.AggSum, promql.AggCount:
	default:
		return nil, fmt.Errorf("unknown rollup aggregate %q", agg)
	}
	// Series seen since the range start (a day of slack for sparse ones).
	since := time.UnixMilli(mint).Add(-24 * time.Hour)
	found, err := s.FindSeries(ctx, ms, since)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(found))
	byID := make(map[int64]*model.Series, len(found))
	out := make([]model.Series, len(found))
	for i, f := range found {
		ids[i] = f.ID
		out[i] = model.Series{Labels: f.Labels}
		byID[f.ID] = &out[i]
	}
	now := s.now()
	rawEdge := now.Add(-ret.Raw).UnixMilli()
	useRollup := ""
	switch {
	case mint < now.Add(-ret.FiveMin).UnixMilli():
		useRollup = "1h"
	case mint < rawEdge || (step >= 5*time.Minute && maxt-mint > 2*24*3600*1000):
		useRollup = "5m"
	}
	if useRollup != "" {
		if err := s.readRollups(ctx, ids, byID, useRollup, agg, mint, maxt); err != nil {
			return nil, err
		}
		// The newest part, not yet rolled up, comes from raw data.
		var newest int64 = math.MinInt64
		for _, sr := range out {
			if n := len(sr.Samples); n > 0 && sr.Samples[n-1].T > newest {
				newest = sr.Samples[n-1].T
			}
		}
		if newest > mint {
			mint = newest + 1
		}
	}
	if err := s.readChunks(ctx, ids, byID, mint, maxt); err != nil {
		return nil, err
	}
	if err := s.readHead(ctx, ids, byID, mint, maxt); err != nil {
		return nil, err
	}
	// Unflushed samples.
	s.mu.Lock()
	for _, h := range s.head {
		if h.t >= mint && h.t <= maxt {
			if sr := byID[h.id]; sr != nil {
				sr.Samples = append(sr.Samples, model.Sample{T: h.t, V: h.v})
			}
		}
	}
	s.mu.Unlock()
	res := out[:0]
	for _, sr := range out {
		if len(sr.Samples) == 0 {
			continue
		}
		sortDedupe(&sr)
		if agg == promql.AggCount {
			// Rollup samples (before mint) are counts already; raw ones count once.
			kept := sr.Samples[:0]
			for _, p := range sr.Samples {
				if p.T >= mint {
					if model.IsStale(p.V) {
						continue
					}
					p.V = 1
				}
				kept = append(kept, p)
			}
			if sr.Samples = kept; len(kept) == 0 {
				continue
			}
		}
		res = append(res, sr)
	}
	return res, nil
}

func sortDedupe(sr *model.Series) {
	sort.SliceStable(sr.Samples, func(i, j int) bool { return sr.Samples[i].T < sr.Samples[j].T })
	w := 0
	for i, p := range sr.Samples {
		if i > 0 && p.T == sr.Samples[w-1].T {
			sr.Samples[w-1] = p
			continue
		}
		sr.Samples[w] = p
		w++
	}
	sr.Samples = sr.Samples[:w]
}

func (s *Store) readHead(ctx context.Context, ids []int64, byID map[int64]*model.Series, mint, maxt int64) error {
	rows, err := s.DB.Query(ctx, `SELECT series_id, ts_ms, value FROM obs_samples_head WHERE series_id = ANY($1) AND ts_ms BETWEEN $2 AND $3`, ids, mint, maxt)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, t int64
		var v float64
		if err := rows.Scan(&id, &t, &v); err != nil {
			return err
		}
		if sr := byID[id]; sr != nil {
			sr.Samples = append(sr.Samples, model.Sample{T: t, V: v})
		}
	}
	return rows.Err()
}

func (s *Store) readChunks(ctx context.Context, ids []int64, byID map[int64]*model.Series, mint, maxt int64) error {
	rows, err := s.DB.Query(ctx, `SELECT series_id, data FROM obs_chunks WHERE series_id = ANY($1) AND start_ms <= $3 AND end_ms >= $2 AND start_ms >= $2::bigint - $4::bigint`,
		ids, mint, maxt, chunkSpan.Milliseconds())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		pts, err := chunk.DecodeRange(data, mint, maxt)
		if err != nil {
			continue
		}
		if sr := byID[id]; sr != nil {
			sr.Samples = append(sr.Samples, pts...)
		}
	}
	return rows.Err()
}

// readRollups reads one aggregate of a resolution's rollups ("" is last).
func (s *Store) readRollups(ctx context.Context, ids []int64, byID map[int64]*model.Series, res, agg string, mint, maxt int64) error {
	span := int64(86400000)
	if res == "1h" {
		span = 31 * 86400000
	}
	if agg == "" {
		agg = "last"
	}
	rows, err := s.DB.Query(ctx, `SELECT series_id, data FROM obs_rollups WHERE series_id = ANY($1) AND res=$2 AND agg=$6 AND start_ms <= $4 AND start_ms >= $3::bigint - $5::bigint`,
		ids, res, mint, maxt, span, agg)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return err
		}
		pts, err := chunk.DecodeRange(data, mint, maxt)
		if err != nil {
			continue
		}
		if sr := byID[id]; sr != nil {
			sr.Samples = append(sr.Samples, pts...)
		}
	}
	return rows.Err()
}

// Compact packs closed two-hour windows of the head into chunks and
// rollups, then drops head partitions it no longer needs. It runs on the
// active Core only.
func (s *Store) Compact(ctx context.Context) (int, error) {
	now := s.now()
	through := s.through.Load()
	// Windows end at least 10 minutes in the past, so late samples land.
	limit := now.Add(-10 * time.Minute).UnixMilli()
	span := chunkSpan.Milliseconds()
	start := through
	if start == 0 {
		var min *int64
		if err := s.DB.QueryRow(ctx, `SELECT min(ts_ms) FROM obs_samples_head`).Scan(&min); err != nil {
			return 0, err
		}
		if min == nil {
			return 0, nil
		}
		start = *min / span * span
	}
	packed := 0
	for start+span <= limit {
		if err := ctx.Err(); err != nil {
			return packed, err
		}
		end := start + span
		n, err := s.packWindow(ctx, start, end)
		if err != nil {
			return packed, err
		}
		packed += n
		if _, err := s.DB.Exec(ctx, `INSERT INTO obs_compaction VALUES('metrics',$1) ON CONFLICT (signal) DO UPDATE SET through_ms=excluded.through_ms`, end); err != nil {
			return packed, err
		}
		s.through.Store(end)
		start = end
	}
	// Head partitions wholly before the watermark are no longer read.
	if _, err := dropBefore(ctx, s.DB, "obs_samples_head", s.through.Load()); err != nil {
		return packed, err
	}
	return packed, nil
}

func (s *Store) packWindow(ctx context.Context, start, end int64) (int, error) {
	if err := ensure(ctx, s.DB, chunkParts, time.UnixMilli(start), time.UnixMilli(start)); err != nil {
		return 0, err
	}
	rows, err := s.DB.Query(ctx, `SELECT series_id, ts_ms, value FROM obs_samples_head WHERE ts_ms >= $1 AND ts_ms < $2 ORDER BY series_id, ts_ms`, start, end)
	if err != nil {
		return 0, err
	}
	var all []seriesSamples
	var cur *seriesSamples
	for rows.Next() {
		var id, t int64
		var v float64
		if err := rows.Scan(&id, &t, &v); err != nil {
			rows.Close()
			return 0, err
		}
		if cur == nil || cur.id != id {
			all = append(all, seriesSamples{id: id})
			cur = &all[len(all)-1]
		}
		if n := len(cur.samples); n > 0 && cur.samples[n-1].T == t {
			cur.samples[n-1].V = v
			continue
		}
		cur.samples = append(cur.samples, model.Sample{T: t, V: v})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	batch := &pgx.Batch{}
	for _, p := range all {
		for off := 0; off < len(p.samples); off += 65535 {
			part := p.samples[off:min(off+65535, len(p.samples))]
			data, err := chunk.Encode(part)
			if err != nil {
				continue
			}
			batch.Queue(`INSERT INTO obs_chunks VALUES($1,$2,$3,$4,$5) ON CONFLICT (series_id, start_ms) DO NOTHING`,
				p.id, part[0].T, part[len(part)-1].T, len(part), data)
		}
		if batch.Len() >= 500 {
			if err := s.DB.SendBatch(ctx, batch).Close(); err != nil {
				return 0, err
			}
			batch = &pgx.Batch{}
		}
	}
	if batch.Len() > 0 {
		if err := s.DB.SendBatch(ctx, batch).Close(); err != nil {
			return 0, err
		}
	}
	if err := s.rollup(ctx, start, end, all); err != nil {
		return 0, err
	}
	return len(all), nil
}

type seriesSamples struct {
	id      int64
	samples []model.Sample
}

// rollup adds the window's 5-minute and 1-hour buckets (last value per
// bucket, plus min, max, sum and count) to each series' rollup chunks.
// Rollup chunks are stored per series per day (5m) or month (1h); a
// window appends to them by rewriting the chunk.
func (s *Store) rollup(ctx context.Context, start, end int64, all []seriesSamples) error {
	for _, res := range []struct {
		name   string
		bucket int64
	}{{"5m", 300000}, {"1h", 3600000}} {
		chunkStart := func(t int64) int64 {
			tt := time.UnixMilli(t).UTC()
			if res.name == "5m" {
				return tt.Truncate(24 * time.Hour).UnixMilli()
			}
			return time.Date(tt.Year(), tt.Month(), 1, 0, 0, 0, 0, time.UTC).UnixMilli()
		}
		if err := ensure(ctx, s.DB, rollupParts, time.UnixMilli(start), time.UnixMilli(start)); err != nil {
			return err
		}
		for _, sr := range all {
			aggs := map[string][]model.Sample{}
			var cur int64 = -1
			var mn, mx, sum, cnt, last float64
			var lastT int64
			emit := func() {
				if cur < 0 {
					return
				}
				// Bucket values are stamped at the last sample's time, so
				// counters stay monotonic for rate().
				aggs["last"] = append(aggs["last"], model.Sample{T: lastT, V: last})
				aggs["min"] = append(aggs["min"], model.Sample{T: lastT, V: mn})
				aggs["max"] = append(aggs["max"], model.Sample{T: lastT, V: mx})
				aggs["sum"] = append(aggs["sum"], model.Sample{T: lastT, V: sum})
				aggs["count"] = append(aggs["count"], model.Sample{T: lastT, V: cnt})
			}
			for _, p := range sr.samples {
				if model.IsStale(p.V) {
					continue
				}
				b := p.T / res.bucket
				if b != cur {
					emit()
					cur, mn, mx, sum, cnt = b, p.V, p.V, 0, 0
				}
				mn, mx = math.Min(mn, p.V), math.Max(mx, p.V)
				sum += p.V
				cnt++
				last, lastT = p.V, p.T
			}
			emit()
			if len(aggs["last"]) == 0 {
				continue
			}
			cs := chunkStart(start)
			for agg, pts := range aggs {
				if err := s.appendRollup(ctx, sr.id, res.name, agg, cs, pts); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *Store) appendRollup(ctx context.Context, id int64, res, agg string, cs int64, pts []model.Sample) error {
	var old []byte
	err := s.DB.QueryRow(ctx, `SELECT data FROM obs_rollups WHERE series_id=$1 AND res=$2 AND agg=$3 AND start_ms=$4`, id, res, agg, cs).Scan(&old)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var merged []model.Sample
	if old != nil {
		if merged, err = chunk.Decode(old); err != nil {
			merged = nil
		}
	}
	// A 1h bucket may span two windows; the later write replaces it.
	for _, p := range pts {
		for len(merged) > 0 && merged[len(merged)-1].T >= p.T {
			merged = merged[:len(merged)-1]
		}
		merged = append(merged, p)
	}
	if len(merged) > 65535 {
		merged = merged[len(merged)-65535:]
	}
	data, err := chunk.Encode(merged)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(ctx, `INSERT INTO obs_rollups VALUES($1,$2,$3,$4,$5) ON CONFLICT (series_id, res, agg, start_ms) DO UPDATE SET data=excluded.data`, id, res, agg, cs, data)
	return err
}

// Expire drops partitions past retention and forgets idle series.
func (s *Store) Expire(ctx context.Context, ret Retention) error {
	now := s.now()
	steps := []struct {
		table  string
		cutoff int64
	}{
		{"obs_chunks", now.Add(-ret.Raw).UnixMilli()},
		{"obs_exemplars", now.Add(-ret.Exemplar).UnixMilli()},
		{"obs_logs", now.Add(-ret.Logs).UnixNano()},
		{"obs_spans", now.Add(-ret.Traces).UnixNano()},
		{"obs_traces", now.Add(-ret.Traces).UnixMilli()},
	}
	for _, st := range steps {
		if _, err := dropBefore(ctx, s.DB, st.table, st.cutoff); err != nil {
			return err
		}
	}
	// Rollup partitions are monthly and hold both resolutions: drop by the
	// longer one, and prune 5-minute chunks older than their retention.
	if _, err := dropBefore(ctx, s.DB, "obs_rollups", now.Add(-ret.Hour).UnixMilli()); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `DELETE FROM obs_rollups WHERE res='5m' AND start_ms < $1`, now.Add(-ret.FiveMin).UnixMilli()); err != nil {
		return err
	}
	// Series not written for longer than the longest retention are removed.
	horizon := now.Add(-ret.Hour)
	if _, err := s.DB.Exec(ctx, `DELETE FROM obs_series WHERE last_seen < $1`, horizon); err != nil {
		return err
	}
	if _, err := s.DB.Exec(ctx, `DELETE FROM obs_log_streams WHERE last_seen < $1`, now.Add(-ret.Logs)); err != nil {
		return err
	}
	s.mu.Lock()
	s.series = map[string]int64{}
	s.perSrc = map[string]int{}
	s.mu.Unlock()
	return nil
}

// TouchSeries marks every cached series as seen, so active series are not
// expired; it runs hourly.
func (s *Store) TouchSeries(ctx context.Context) error {
	s.mu.Lock()
	ids := make([]int64, 0, len(s.series))
	for _, id := range s.series {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	_, err := s.DB.Exec(ctx, `UPDATE obs_series SET last_seen=now() WHERE id = ANY($1)`, ids)
	return err
}

// Usage reports sizes for the Storage page.
type Usage struct {
	ActiveSeries int64            `json:"activeSeries"`
	LogStreams   int64            `json:"logStreams"`
	Bytes        map[string]int64 `json:"bytes"`
}

// Usage measures the store.
func (s *Store) Usage(ctx context.Context) (Usage, error) {
	u := Usage{Bytes: map[string]int64{}}
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM obs_series WHERE last_seen > now() - interval '1 hour'`).Scan(&u.ActiveSeries); err != nil {
		return u, err
	}
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FROM obs_log_streams`).Scan(&u.LogStreams); err != nil {
		return u, err
	}
	for signal, tables := range map[string][]string{
		"metrics": {"obs_samples_head", "obs_chunks", "obs_rollups", "obs_series", "obs_exemplars"},
		"logs":    {"obs_logs", "obs_log_streams"},
		"traces":  {"obs_spans", "obs_traces"},
	} {
		var total int64
		for _, t := range tables {
			var n *int64
			if err := s.DB.QueryRow(ctx, `SELECT sum(pg_total_relation_size(c.oid))::bigint FROM pg_class c
				WHERE c.relname=$1 OR c.oid IN (SELECT inhrelid FROM pg_inherits i JOIN pg_class p ON p.oid=i.inhparent WHERE p.relname=$1)`, t).Scan(&n); err != nil {
				return u, err
			}
			if n != nil {
				total += *n
			}
		}
		u.Bytes[signal] = total
	}
	return u, nil
}
