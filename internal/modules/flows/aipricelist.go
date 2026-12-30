package flows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Fetched model prices (docs/FLOWS-AI.md, "Prices From a List"): once an
// instance administrator turns it on, Core reads a public price list each
// day and prices the providers' models from it. An administrator's own
// price still wins, and calls already counted keep their cost.

const schemaPriceList = `
CREATE TABLE IF NOT EXISTS ai_price_list (
 provider text NOT NULL, model text NOT NULL, input double precision NOT NULL, output double precision NOT NULL,
 cache_read double precision NOT NULL DEFAULT 0, cache_write double precision NOT NULL DEFAULT 0, long_above bigint NOT NULL DEFAULT 0,
 long_input double precision NOT NULL DEFAULT 0, long_output double precision NOT NULL DEFAULT 0,
 long_cache_read double precision NOT NULL DEFAULT 0, long_cache_write double precision NOT NULL DEFAULT 0,
 source text NOT NULL DEFAULT '', changed_at timestamptz NOT NULL DEFAULT now(), checked_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(provider, model)
);
`

const (
	priceListMax   = 48 << 20
	priceListEvery = 24 * time.Hour
	priceListRetry = time.Hour
)

// AIPriceSource says whether prices are fetched, from where, and how the
// last fetch went.
type AIPriceSource struct {
	Enabled bool `json:"enabled"`
	// URL is a list in LiteLLM's format; empty is LiteLLM's own.
	URL string `json:"url"`
	// DefaultURL is the list an empty URL means.
	DefaultURL string `json:"defaultUrl"`
	// CheckedAt is the last try, UpdatedAt the last that worked.
	CheckedAt *time.Time `json:"checkedAt"`
	UpdatedAt *time.Time `json:"updatedAt"`
	Models    int        `json:"models"`
	Changed   int        `json:"changed"`
	Error     string     `json:"error"`
}

// AIPriceSourceInput turns fetching on or off and names the list.
type AIPriceSourceInput struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

type priceStatus struct {
	CheckedAt *time.Time `json:"checkedAt"`
	UpdatedAt *time.Time `json:"updatedAt"`
	Models    int        `json:"models"`
	Changed   int        `json:"changed"`
	Error     string     `json:"error"`
}

func (m *Module) priceSource(ctx context.Context) (AIPriceSource, error) {
	out := AIPriceSource{DefaultURL: llm.DefaultPriceList}
	rows, err := m.DB.Query(ctx, `SELECT key,value FROM settings WHERE key IN ('ai_price_source','ai_price_status')`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return out, err
		}
		if key == "ai_price_source" {
			var in AIPriceSourceInput
			_ = json.Unmarshal(raw, &in)
			out.Enabled, out.URL = in.Enabled, in.URL
			continue
		}
		var s priceStatus
		_ = json.Unmarshal(raw, &s)
		out.CheckedAt, out.UpdatedAt, out.Models, out.Changed, out.Error = s.CheckedAt, s.UpdatedAt, s.Models, s.Changed, s.Error
	}
	return out, rows.Err()
}

// RunPriceList fetches prices daily while it is turned on, and an hour
// after a fetch that failed, until ctx ends.
func (m *Module) RunPriceList(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		if s, err := m.priceSource(ctx); err == nil && s.due(time.Now()) {
			if _, err := m.fetchPrices(ctx, s); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "AI model prices were not updated", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s AIPriceSource) due(now time.Time) bool {
	if !s.Enabled {
		return false
	}
	wait := priceListEvery
	if s.Error != "" {
		wait = priceListRetry
	}
	return s.CheckedAt == nil || now.Sub(*s.CheckedAt) >= wait
}

// fetchPrices reads the list and keeps its prices, and how that went.
func (m *Module) fetchPrices(ctx context.Context, s AIPriceSource) (AIPriceSource, error) {
	from := s.URL
	if from == "" {
		from = llm.DefaultPriceList
	}
	now := time.Now().UTC()
	s.CheckedAt, s.Error = &now, ""
	prices, err := m.readPriceList(ctx, from)
	if err == nil {
		s.Changed, err = m.keepPrices(ctx, prices, from, now)
	}
	if err != nil {
		s.Error = err.Error()
	} else {
		s.UpdatedAt, s.Models = &now, len(prices)
	}
	raw, _ := json.Marshal(priceStatus{CheckedAt: s.CheckedAt, UpdatedAt: s.UpdatedAt, Models: s.Models, Changed: s.Changed, Error: s.Error})
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, serr := m.DB.Exec(saveCtx, `INSERT INTO settings(key,value) VALUES('ai_price_status',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw); serr != nil && err == nil {
		err = serr
	}
	_ = live.Publish(saveCtx, m.DB, "/flows/ai/prices")
	return s, err
}

func (m *Module) readPriceList(ctx context.Context, from string) ([]llm.ListedPrice, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, from, nil)
	if err != nil {
		return nil, errors.New("the price list's address is not a URL")
	}
	req.Header.Set("Accept", "application/json")
	res, err := m.egressClient(ctx, time.Minute).Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("could not reach %s: %w", req.URL.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", req.URL.Host, res.Status)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, priceListMax+1))
	if err != nil {
		return nil, fmt.Errorf("could not read the price list: %w", err)
	}
	if len(raw) > priceListMax {
		return nil, errors.New("the price list is over 48 MB")
	}
	return llm.ParsePriceList(raw)
}

// keepPrices stores a list's prices and says how many are new or changed.
// A model the list no longer names keeps its last price.
func (m *Module) keepPrices(ctx context.Context, prices []llm.ListedPrice, from string, now time.Time) (int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	batch := &pgx.Batch{}
	changed := 0
	for _, p := range prices {
		batch.Queue(`WITH old AS (SELECT (input,output,cache_read,cache_write,long_above,long_input,long_output,long_cache_read,long_cache_write)
   IS DISTINCT FROM ($3::float8,$4::float8,$5::float8,$6::float8,$7::bigint,$8::float8,$9::float8,$10::float8,$11::float8) AS differs FROM ai_price_list WHERE provider=$1 AND model=$2)
 INSERT INTO ai_price_list(provider,model,input,output,cache_read,cache_write,long_above,long_input,long_output,long_cache_read,long_cache_write,source,changed_at,checked_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$13)
 ON CONFLICT(provider,model) DO UPDATE SET input=EXCLUDED.input,output=EXCLUDED.output,cache_read=EXCLUDED.cache_read,cache_write=EXCLUDED.cache_write,
 long_above=EXCLUDED.long_above,long_input=EXCLUDED.long_input,long_output=EXCLUDED.long_output,long_cache_read=EXCLUDED.long_cache_read,long_cache_write=EXCLUDED.long_cache_write,
 source=EXCLUDED.source,checked_at=EXCLUDED.checked_at,changed_at=CASE WHEN (SELECT differs FROM old) THEN EXCLUDED.changed_at ELSE ai_price_list.changed_at END
 RETURNING changed_at=$13`, p.Provider, p.Model, p.Input, p.Output, p.CacheRead, p.CacheWrite, p.LongAbove, p.LongInput, p.LongOutput, p.LongCacheRead, p.LongCacheWrite, from, now).
			QueryRow(func(row pgx.Row) error {
				var fresh bool
				if err := row.Scan(&fresh); err != nil {
					return err
				}
				if fresh {
					changed++
				}
				return nil
			})
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return 0, fmt.Errorf("could not save the prices: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("could not save the prices: %w", err)
	}
	return changed, nil
}

// pricesAdmin says whether the caller may see and change where prices come
// from: instance administrators only.
func (m *Module) pricesAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !platform.RequireRole(w, r, "admin") {
		return false
	}
	if !instanceAdmin(r) {
		platform.Error(w, 403, "Only instance administrators price models")
		return false
	}
	return true
}

func (m *Module) aiPriceSource(w http.ResponseWriter, r *http.Request) {
	if !m.pricesAdmin(w, r) {
		return
	}
	s, err := m.priceSource(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read where prices come from")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putAIPriceSource(w http.ResponseWriter, r *http.Request) {
	if !m.pricesAdmin(w, r) {
		return
	}
	var in AIPriceSourceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.URL = strings.TrimSpace(in.URL)
	if in.URL == llm.DefaultPriceList {
		in.URL = ""
	}
	if in.URL != "" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(in.URL) > 2000 {
			platform.Error(w, 400, "Give the price list's address as an https URL without a user name")
			return
		}
	}
	raw, _ := json.Marshal(in)
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save where prices come from")
		return
	}
	defer tx.Rollback(r.Context())
	_, err = tx.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('ai_price_source',$1) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, raw)
	if err == nil {
		err = platform.AuditTx(r.Context(), tx, r, "ai.prices.source", "ai/prices", "success", nil, map[string]any{"enabled": in.Enabled, "url": in.URL})
	}
	if err == nil {
		err = tx.Commit(r.Context())
	}
	if err != nil {
		platform.Error(w, 500, "Could not save where prices come from")
		return
	}
	s, err := m.priceSource(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read where prices come from")
		return
	}
	platform.JSON(w, 200, s)
}

// fetchAIPrices answers POST /api/flows/ai/prices/fetch: Update Now.
func (m *Module) fetchAIPrices(w http.ResponseWriter, r *http.Request) {
	if !m.pricesAdmin(w, r) {
		return
	}
	s, err := m.priceSource(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not read where prices come from")
		return
	}
	if !s.Enabled {
		platform.Error(w, 409, "Turn on Update Prices Automatically first")
		return
	}
	s, err = m.fetchPrices(r.Context(), s)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.AuditEntry{Actor: platform.CurrentUser(r).Username, ActorID: platform.CurrentUser(r).ID, Action: "ai.prices.fetch",
		Resource: "ai/prices", Outcome: outcome, Details: map[string]any{"models": s.Models, "changed": s.Changed, "error": s.Error}})
	if err != nil {
		platform.Error(w, 502, "Could not update prices: "+err.Error())
		return
	}
	platform.JSON(w, 200, s)
}

// listedPrices adds the fetched prices to the prices a page lists.
func (m *Module) listedPrices(ctx context.Context) ([]AIPrice, error) {
	rows, err := m.DB.Query(ctx, `SELECT provider,model,input,output,cache_read,cache_write,long_above,long_input,long_output,long_cache_read,long_cache_write,source,changed_at,checked_at FROM ai_price_list`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AIPrice
	for rows.Next() {
		p := AIPrice{Source: "list"}
		var from string
		var changed, checked time.Time
		if err := rows.Scan(&p.Provider, &p.Model, &p.Input, &p.Output, &p.CacheRead, &p.CacheWrite, &p.LongAbove, &p.LongInput, &p.LongOutput, &p.LongCacheRead, &p.LongCacheWrite, &from, &changed, &checked); err != nil {
			return nil, err
		}
		if u, err := url.Parse(from); err == nil {
			p.From = u.Host
		}
		if from == llm.DefaultPriceList {
			p.From = "LiteLLM"
		}
		p.UpdatedAt, p.CheckedAt = &changed, &checked
		_, p.BuiltIn = llm.BuiltinPrice(p.Model)
		out = append(out, p)
	}
	return out, rows.Err()
}

func sortPrices(out []AIPrice) {
	slices.SortFunc(out, func(a, b AIPrice) int {
		if c := strings.Compare(a.Model, b.Model); c != 0 {
			return c
		}
		return strings.Compare(a.Provider, b.Provider)
	})
}
