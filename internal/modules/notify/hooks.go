package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// MaxBody is the largest payload a source accepts.
const MaxBody = 1 << 20

// SeenWindow is how long delivery IDs are remembered against replays.
const SeenWindow = 24 * time.Hour

// Failure alerting: this many rejected requests within failureWindow raise
// a notify_source warning alert, resolved by the next accepted request.
const (
	failureCount  = 10
	failureWindow = 15 * time.Minute
)

// Alerter raises and resolves the alert for a failing source (the alerts
// module).
type Alerter interface {
	Raise(ctx context.Context, e alerts.Event) error
	Resolve(ctx context.Context, key, message string) error
}

// RegisterPublic adds the webhook endpoints, which senders reach without
// signing in.
func (m *Module) RegisterPublic(public *http.ServeMux) {
	public.HandleFunc("POST /hooks/notify/{slug}", m.hook)
	public.HandleFunc("POST /hooks/notify/{slug}/{token}", m.hook)
	public.HandleFunc("GET /u/{token}", m.unsubscribePage)
	public.HandleFunc("POST /u/{token}", m.unsubscribe)
}

// HookResult answers an accepted request: accepted (eventId set), duplicate
// (the delivery ID was seen), dropped (Drop When matched) or failed (the
// mapping failed; the source's last error says why).
type HookResult struct {
	Status  string `json:"status"`
	EventID int64  `json:"eventId,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (m *Module) hook(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	ctx := r.Context()
	token := r.PathValue("token")
	s, err := m.scanSource(ctx, m.DB.QueryRow(ctx, `SELECT `+sourceColumns+` FROM notify_sources WHERE slug=$1 AND mode='webhook' AND deleted_at IS NULL`, r.PathValue("slug")))
	if err != nil || (token != "" && s.Verification.Method != "path") {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 503, "Try again later")
			return
		}
		platform.Error(w, 404, "Unknown source")
		return
	}
	addr := platform.ClientAddress(r)
	now := m.now()
	// The rate limit comes first, so refusals below cost at most the
	// source's rate in recorded rejects.
	ok, wait, record := m.limits.allow(s.ID, s.RatePerMin, now)
	if !ok {
		if record {
			m.reject(ctx, s, addr, fmt.Sprintf("over the limit of %d requests a minute", s.RatePerMin), true)
		}
		h.Set("Retry-After", retryAfter(wait))
		platform.Error(w, 429, "Too many requests")
		return
	}
	if !s.Enabled {
		m.reject(ctx, s, addr, "the source is paused", false)
		platform.Error(w, 403, "This source is paused")
		return
	}
	if len(s.AllowCIDRs) > 0 && !allowedAddress(addr, s.AllowCIDRs) {
		m.reject(ctx, s, addr, "the address "+addr+" is not allowed", true)
		platform.Error(w, 403, "This address may not send to this source")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			m.reject(ctx, s, addr, "the body is larger than 1 MiB", true)
			platform.Error(w, 413, "The body is larger than 1 MiB")
			return
		}
		platform.Error(w, 400, "Could not read the body")
		return
	}
	if err = s.Verification.check(r, raw, token, m.secrets(ctx, s.ID), now); err != nil {
		m.reject(ctx, s, addr, err.Error(), true)
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: "webhook:" + s.Slug, Action: "notify.hook.reject", Resource: s.ID,
			Outcome: "denied", Category: "authentication", Address: addr, Details: map[string]any{"source": s.Name, "reason": err.Error()}})
		platform.Error(w, 401, "The request could not be verified")
		return
	}
	d := delivery{body: parseBody(r.Header.Get("Content-Type"), raw), headers: headerMap(r.Header), query: flatten(r.URL.Query()), capture: true}
	if s.Verification.DeliveryHeader != "" {
		if id := strings.TrimSpace(r.Header.Get(s.Verification.DeliveryHeader)); deliveryID.MatchString(id) {
			d.id = id
		}
	}
	res, err := m.ingest(context.WithoutCancel(ctx), s, d)
	if err != nil {
		slog.ErrorContext(r.Context(), "Notifications: source ingest failed", "source", s.Slug, "error", err, "request_id", platform.RequestID(r.Context()))
		platform.Error(w, 503, "Try again later")
		return
	}
	if res.Status == "failed" {
		res.Error = "The payload could not be mapped to an event; the source's last error in WeManageIt says why"
	}
	platform.JSON(w, 200, res)
}

func allowedAddress(addr string, list []string) bool {
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	for _, c := range list {
		if _, n, err := net.ParseCIDR(c); err == nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

// delivery is one payload to record.
type delivery struct {
	body           any
	headers, query map[string]any
	// id is the sender's delivery ID, remembered against replays.
	id string
	// capture stores the payload as a sample (requests from senders);
	// sampleID names the stored sample a test replays.
	capture  bool
	sampleID *int64
}

// ingest maps a payload and records the event. The delivery ID, sample and
// event are written together, so a failure leaves nothing half-recorded
// and a retry is processed again.
func (m *Module) ingest(ctx context.Context, s Source, d delivery) (HookResult, error) {
	var res HookResult
	var mapErr error
	// A plugin's webhook handler, when its source has one, maps the
	// request instead of the mapping (plugin API 8). It runs before the
	// transaction, since it may take a while.
	var handled []Mapped
	var handledErr error
	byHandler := false
	if p, ok := m.preset(ctx, s.Kind); ok && p.Plugin != "" && p.handler != "" {
		byHandler = true
		_, handled, handledErr = m.runSourceHandler(ctx, s, p, map[string]any{"body": d.body, "headers": d.headers, "query": d.query})
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		res, mapErr = HookResult{}, nil
		now := m.now()
		if d.id != "" {
			tag, err := tx.Exec(ctx, `INSERT INTO notify_seen(source_id,delivery_id,seen_at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, s.ID, d.id, now)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				res.Status = "duplicate"
				return nil
			}
		}
		sampleID := d.sampleID
		if d.capture {
			var id int64
			if err := tx.QueryRow(ctx, `INSERT INTO notify_source_samples(source_id,received_at,headers,body) VALUES($1,$2,$3,$4) RETURNING id`,
				s.ID, now, redactHeaders(d.headers, s.Verification), redact(d.body)).Scan(&id); err != nil {
				return err
			}
			sampleID = &id
			if _, err := tx.Exec(ctx, `DELETE FROM notify_source_samples WHERE source_id=$1 AND id NOT IN (SELECT id FROM notify_source_samples WHERE source_id=$1 ORDER BY id DESC LIMIT 5)`, s.ID); err != nil {
				return err
			}
		}
		var e Mapped
		dropped := false
		var err error
		if byHandler {
			err, dropped = handledErr, len(handled) == 0
			if err == nil && !dropped {
				e = handled[0]
				for _, more := range handled[1:] {
					if _, err := m.record(ctx, tx, s, more, now, sampleID); err != nil {
						return err
					}
				}
			}
		} else {
			var c *compiled
			if c, err = s.Mapping.compile(); err == nil {
				e, dropped, err = c.run(templateData(d.body, d.headers, d.query, s.Slug, s.Name))
			}
		}
		if err != nil {
			mapErr = err
			res.Status = "failed"
			_, err = tx.Exec(ctx, `UPDATE notify_sources SET last_error=$2 WHERE id=$1`, s.ID, clip(err.Error(), 500))
			return err
		}
		if dropped {
			res.Status = "dropped"
			_, err = tx.Exec(ctx, `UPDATE notify_sources SET last_error='' WHERE id=$1`, s.ID)
			return err
		}
		id, err := m.record(ctx, tx, s, e, now, sampleID)
		if err != nil {
			return err
		}
		res.EventID, res.Status = id, "accepted"
		return nil
	})
	if err != nil {
		return HookResult{}, err
	}
	if mapErr != nil {
		res.Error = mapErr.Error()
	}
	if res.Status == "accepted" {
		m.signal()
	}
	if res.Status != "duplicate" && m.Alerts != nil {
		if err := m.Alerts.Resolve(ctx, failureKey(s.ID), "The source accepted a request again"); err != nil {
			slog.ErrorContext(ctx, "Notifications: resolving the source alert failed", "source", s.Slug, "error", err)
		}
	}
	return res, nil
}

// record writes one mapped event from a source, learning its type when
// new.
func (m *Module) record(ctx context.Context, tx pgx.Tx, s Source, e Mapped, now time.Time, sampleID *int64) (int64, error) {
	if e.Severity == "" {
		e.Severity = "info"
		if err := tx.QueryRow(ctx, `SELECT default_severity FROM notify_event_types WHERE key=$1`, e.Type).Scan(&e.Severity); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
	}
	// Types a source sends for the first time are learned, for an
	// operator to confirm.
	if _, err := tx.Exec(ctx, `INSERT INTO notify_event_types(key,label,source_id,origin,default_severity,confirmed) VALUES($1,$2,$3,'learned',$4,false) ON CONFLICT(key) DO NOTHING`,
		e.Type, titleOf(e.Type), s.ID, e.Severity); err != nil {
		return 0, err
	}
	action := "event"
	switch {
	case e.Resolve:
		action = "resolve"
	case e.DedupKey != "":
		var last string
		err := tx.QueryRow(ctx, `SELECT action FROM notify_events WHERE source_id=$1 AND dedup_key=$2 ORDER BY id DESC LIMIT 1`, s.ID, e.DedupKey).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return 0, err
		}
		action = "open"
		if err == nil && last != "resolve" && last != "event" {
			action = "update"
		}
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO notify_events(type,source_id,severity,action,title,body,link,subject,fields,dedup_key,received_at,payload_sample_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`,
		e.Type, s.ID, e.Severity, action, e.Title, e.Body, e.Link, e.Subject, e.Fields, e.DedupKey, now, sampleID).Scan(&id); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx, `UPDATE notify_sources SET last_event_at=$2,last_error='' WHERE id=$1`, s.ID, now)
	return id, err
}

func failureKey(id string) string { return alerts.NotifySource + ":" + id }

// reject records a refused request: its reason and address, never the
// body. Sources keep their last 50. When counts is set, repeated refusals
// raise the source's failure alert.
func (m *Module) reject(ctx context.Context, s Source, addr, reason string, counts bool) {
	ctx = context.WithoutCancel(ctx)
	var address any
	if net.ParseIP(addr) != nil {
		address = addr
	}
	var recent int
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO notify_source_rejects(source_id,at,reason,address) VALUES($1,$2,$3,$4::inet)`, s.ID, m.now(), reason, address); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM notify_source_rejects WHERE source_id=$1 AND id NOT IN (SELECT id FROM notify_source_rejects WHERE source_id=$1 ORDER BY id DESC LIMIT 50)`, s.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE notify_sources SET rejected_count=rejected_count+1,last_error=$2 WHERE id=$1`, s.ID, "Rejected a request: "+reason); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM notify_source_rejects WHERE source_id=$1 AND at>$2`, s.ID, m.now().Add(-failureWindow)).Scan(&recent)
	})
	if err != nil {
		slog.ErrorContext(ctx, "Notifications: recording a rejected request failed", "source", s.Slug, "error", err)
		return
	}
	if counts && recent >= failureCount && m.Alerts != nil {
		err = m.Alerts.Raise(ctx, alerts.Event{Key: failureKey(s.ID), Type: alerts.NotifySource, Level: "warning", ResourceName: s.Name,
			Title:   "Notification source " + s.Name + " is rejecting requests",
			Message: fmt.Sprintf("%d requests to %s were rejected in the last 15 minutes. The latest: %s.", recent, s.Name, reason),
			Details: map[string]string{"source": s.Name, "slug": s.Slug, "reason": reason, "address": addr}})
		if err != nil {
			slog.ErrorContext(ctx, "Notifications: raising the source alert failed", "source", s.Slug, "error", err)
		}
	}
}
