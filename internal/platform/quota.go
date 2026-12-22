package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/platform/timing"
)

// Tenant quotas (docs/TENANCY.md, "What TN4 puts in place") are enforced by
// the database: a trigger on each metered table refuses a row that would
// take a tenant past its hard limit, with SQLSTATE QuotaCode. Whatever
// module, route, import, restore or move wrote the row, the refusal comes
// back as that statement's error. This file turns it into a clear answer:
// the pool's tracer notices the error under the request's context and
// QuotaRefusals answers 409 with the limit, whatever error the handler
// wrote for it.

// QuotaCode is the SQLSTATE of a refused row (a class of its own).
const QuotaCode = "WQ001"

// QuotaHit is a refusal: the kind (servers, members …), the tenant's hard
// limit and the database's message.
type QuotaHit struct {
	Kind    string `json:"kind"`
	Limit   int64  `json:"limit"`
	Message string `json:"message"`
}

// QuotaError reports whether err is a quota refusal, and which.
func QuotaError(err error) (QuotaHit, bool) {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != QuotaCode {
		return QuotaHit{}, false
	}
	limit, _ := strconv.ParseInt(pg.Detail, 10, 64)
	return QuotaHit{Kind: strings.TrimPrefix(pg.ConstraintName, "wmi_quota_"), Limit: limit, Message: pg.Message}, true
}

// QuotaMessage is what people read when a quota refuses a change.
func QuotaMessage(h QuotaHit) string {
	return h.Message + " Remove one, or ask the platform for a higher limit. Nothing was removed or stopped."
}

type quotaHolderKey struct{}

type quotaHolder struct {
	mu  sync.Mutex
	hit *QuotaHit
}

func noteQuota(ctx context.Context, err error) {
	if err == nil || ctx == nil {
		return
	}
	h, ok := ctx.Value(quotaHolderKey{}).(*quotaHolder)
	if !ok {
		return
	}
	if hit, ok := QuotaError(err); ok {
		h.mu.Lock()
		h.hit = &hit
		h.mu.Unlock()
	}
}

// QuotaRefused is the refusal noted for the request ctx belongs to.
func QuotaRefused(ctx context.Context) *QuotaHit {
	if h, ok := ctx.Value(quotaHolderKey{}).(*quotaHolder); ok {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.hit
	}
	return nil
}

// WithQuotaHolder lets database work under ctx note a quota refusal for
// QuotaRefused.
func WithQuotaHolder(ctx context.Context) context.Context {
	return context.WithValue(ctx, quotaHolderKey{}, &quotaHolder{})
}

// QuotaRefusals answers an API request whose database work a quota refused
// with 409 and the limit, whatever error the handler wrote for it (handlers
// report failed inserts in their own words). Reads pass through untouched.
func QuotaRefusals(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		r = r.WithContext(WithQuotaHolder(r.Context()))
		next.ServeHTTP(&quotaWriter{ResponseWriter: w, ctx: r.Context()}, r)
	})
}

type quotaWriter struct {
	http.ResponseWriter
	ctx      context.Context
	replaced bool
}

func (w *quotaWriter) WriteHeader(code int) {
	if code >= 400 && !w.replaced {
		if hit := QuotaRefused(w.ctx); hit != nil {
			w.replaced = true
			w.Header().Set("Content-Type", "application/json")
			w.Header().Del("Content-Length")
			w.ResponseWriter.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w.ResponseWriter).Encode(map[string]any{"error": QuotaMessage(*hit), "quota": hit, "request_id": w.Header().Get(RequestIDHeader)})
			return
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *quotaWriter) Write(b []byte) (int, error) {
	if w.replaced {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

func (w *quotaWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *quotaWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// quotaTracer is the pool's tracer: it notes quota refusals of queries,
// batches and copies under their context (see QuotaRefusals), and measures
// a request's database time, with the wait for a connection, for
// Server-Timing. It does nothing else.
type quotaTracer struct{}

func (quotaTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	timing.Begin(ctx, timing.Database)
	return ctx
}

func (quotaTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireEndData) {
	timing.Of(ctx).End(timing.Database)
}

func (quotaTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	timing.Begin(ctx, timing.Database)
	return ctx
}

func (quotaTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	timing.Of(ctx).End(timing.Database)
	noteQuota(ctx, data.Err)
}

func (quotaTracer) TraceBatchStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceBatchStartData) context.Context {
	timing.Begin(ctx, timing.Database)
	return ctx
}

func (quotaTracer) TraceBatchQuery(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchQueryData) {
	noteQuota(ctx, data.Err)
}

func (quotaTracer) TraceBatchEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceBatchEndData) {
	timing.Of(ctx).End(timing.Database)
	noteQuota(ctx, data.Err)
}

func (quotaTracer) TraceCopyFromStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceCopyFromStartData) context.Context {
	timing.Begin(ctx, timing.Database)
	return ctx
}

func (quotaTracer) TraceCopyFromEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceCopyFromEndData) {
	timing.Of(ctx).End(timing.Database)
	noteQuota(ctx, data.Err)
}

// QuotaTracer is the tracer OpenDatabase installs.
func QuotaTracer() pgx.QueryTracer { return quotaTracer{} }
