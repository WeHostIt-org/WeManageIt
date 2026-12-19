package tenancy

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Inbound billing signals (phase TN7, docs/BILLING-INTEGRATION.md). An
// outside billing system tells Core that a tenant is paid up (current) or
// overdue. Nobody signs in for this route, so every signal must prove
// itself before anything is read from the database for it:
//
//  1. At most 60 signals a minute from one address and 300 from all, per
//     Core (429 beyond), and a body of at most 8 KB (413).
//  2. Signals must be on (404 otherwise, as if the route did not exist).
//  3. One X-WMI-Billing-Timestamp header, Unix seconds as plain digits (no
//     sign, space or fraction), within five minutes of Core's clock (401).
//  4. One X-WMI-Billing-Signature header: v1=<64 hex digits of HMAC-SHA256
//     of "<timestamp>.<body>"> under the signing secret Core made (or, for
//     24 hours after a rotation, the one before),
//     compared in constant time (401).
//  5. A JSON body with exactly the fields below; an unknown field or a
//     field named twice is refused (400).
//  6. The link must exist and its customer and subscription references
//     must be the ones platform staff set (404 "Unknown billing reference"
//     otherwise, whichever part is wrong): a signal names a tenant only
//     through the opaque link Core made, and cannot move it to another
//     customer, since nothing in a signal changes a reference.
//  7. The signal ID is used once: the same ID again answers as it did the
//     first time and changes nothing (idempotent); the same ID with
//     another body is refused (409). A replayed request is refused by its
//     timestamp after five minutes and by its ID before.
//
// A signal changes only the link's billing status. Overdue starts the
// grace period; suspension, when automatic suspension is on, is the usage
// loop's (BillingOnce), never the signal's. Current resumes a tenant only
// when billing suspended it. Every signal that passes the signature is
// recorded and audited; refusals before it are counted only, so a flood
// cannot fill the database.

// SignalBody is a billing signal.
type SignalBody struct {
	ID           string    `json:"id"`
	Link         string    `json:"link"`
	Customer     string    `json:"customer"`
	Subscription string    `json:"subscription"`
	Status       string    `json:"status"`
	OccurredAt   time.Time `json:"occurredAt"`
}

// Signal limits.
const (
	signalMaxBody   = 8 << 10
	signalSkew      = 5 * time.Minute
	signalPerSource = 60
	signalPerCore   = 300
	// TimestampHeader and SignatureHeader carry a signal's proof.
	TimestampHeader = "X-WMI-Billing-Timestamp"
	SignatureHeader = "X-WMI-Billing-Signature"
)

var signalIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,100}$`)

// SignBilling is the signature of a signal: the header value for body
// sent at ts under secret. The outside system computes the same.
func SignBilling(secret string, ts int64, body []byte) string {
	return "v1=" + hex.EncodeToString(signalMAC(secret, ts, body))
}

// signalMAC is the HMAC-SHA256 of "<ts>.<body>" under secret.
func signalMAC(secret string, ts int64, body []byte) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return mac.Sum(nil)
}

// signalTimestampPattern is a timestamp header: Unix seconds as plain
// digits, no sign, space, fraction or leading zero, at most 11 digits.
var signalTimestampPattern = regexp.MustCompile(`^[1-9][0-9]{0,10}$`)

// signalTimestamp reads the one timestamp header. Two headers, or one in
// any other form than signalTimestampPattern, is no timestamp: the value
// signed is exactly the value sent.
func signalTimestamp(h http.Header) (int64, bool) {
	v := h.Values(TimestampHeader)
	if len(v) != 1 || !signalTimestampPattern.MatchString(v[0]) {
		return 0, false
	}
	ts, err := strconv.ParseInt(v[0], 10, 64)
	return ts, err == nil
}

// signalSignature reads the one signature header: "v1=" and 64 hex digits
// (either case). Two headers, or a list of signatures, is no signature.
func signalSignature(h http.Header) ([]byte, bool) {
	v := h.Values(SignatureHeader)
	if len(v) != 1 || len(v[0]) != 3+2*sha256.Size || !strings.HasPrefix(v[0], "v1=") {
		return nil, false
	}
	b, err := hex.DecodeString(v[0][3:])
	return b, err == nil
}

// signalLimiter counts signals per address and in all, per calendar
// minute, on this Core.
type signalLimiter struct {
	mu     sync.Mutex
	minute int64
	all    int
	from   map[string]int
}

// allow counts one signal from source at now.
func (l *signalLimiter) allow(source string, now time.Time) bool {
	minute := now.Unix() / 60
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.from == nil || l.minute != minute {
		l.minute, l.all, l.from = minute, 0, map[string]int{}
	}
	l.all++
	if l.all > signalPerCore {
		return false
	}
	l.from[source]++
	return l.from[source] <= signalPerSource
}

// BillingSignal receives one billing signal (public route).
func (m *Module) BillingSignal(w http.ResponseWriter, r *http.Request) {
	ctx := tenant.AsPlatform(r.Context())
	source, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		source = r.RemoteAddr
	}
	if m.LimitKey != nil {
		source = m.LimitKey(r)
	}
	if !m.signals.allow(source, time.Now()) || m.Limits.Over(ctx, tenant.Platform, perfcache.LimitWebhook, "billing:"+source, 1) {
		w.Header().Set("Retry-After", strconv.Itoa(int(60-time.Now().Unix()%60)))
		platform.Error(w, 429, "Too many billing signals; try again shortly")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, signalMaxBody)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			m.refuseSignal(ctx, "size")
			platform.Error(w, 413, "A billing signal is at most 8 KB")
			return
		}
		platform.Error(w, 400, "Invalid request body")
		return
	}
	var on bool
	var sealed, previous string
	var previousOK bool
	var sources []string
	if err := m.DB.QueryRow(ctx, `SELECT signals,secret,previous_secret,COALESCE(previous_until>now(),false),signal_sources FROM tenant_billing_settings`).Scan(&on, &sealed, &previous, &previousOK, &sources); err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	if !on || sealed == "" || m.Open == nil {
		platform.Error(w, 404, "Not found")
		return
	}
	// The source allow-list (stage 8): the client address as Core reads it
	// behind its trusted proxies, which LimitKey refreshed above.
	if !sourceAllowed(sources, platform.ClientIP(r)) {
		m.refuseSignal(ctx, "source")
		platform.Error(w, 403, "This address may not send billing signals")
		return
	}
	ts, tsOK := signalTimestamp(r.Header)
	if d := time.Since(time.Unix(ts, 0)); !tsOK || d > signalSkew || d < -signalSkew {
		m.refuseSignal(ctx, "timestamp")
		platform.Error(w, 401, "The signal's timestamp is missing, stale or in the future")
		return
	}
	got, sigOK := signalSignature(r.Header)
	ok := false
	if secret, err := m.Open(sealed); sigOK && err == nil && secret != "" {
		ok = hmac.Equal(got, signalMAC(secret, ts, body))
	}
	if sigOK && !ok && previousOK && previous != "" {
		if secret, err := m.Open(previous); err == nil && secret != "" {
			ok = hmac.Equal(got, signalMAC(secret, ts, body))
		}
	}
	if !ok {
		m.refuseSignal(ctx, "signature")
		platform.Error(w, 401, "The signal's signature is not valid")
		return
	}
	// Signed: from here on the sender holds the secret.
	var in SignalBody
	if platform.DuplicateKeys(body) {
		platform.Error(w, 400, "Request body names a field more than once")
		return
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil || d.More() {
		platform.Error(w, 400, "Invalid signal: it has the fields id, link, customer, subscription, status and occurredAt, and no others")
		return
	}
	switch {
	case !signalIDPattern.MatchString(in.ID):
		platform.Error(w, 400, "id is 8 to 100 letters, digits, dots, colons, underscores and hyphens")
		return
	case in.Status != "current" && in.Status != "overdue" && in.Status != "cancelled":
		platform.Error(w, 400, "status is current, overdue or cancelled")
		return
	case in.OccurredAt.IsZero() || in.OccurredAt.After(time.Now().Add(signalSkew)) || in.OccurredAt.Before(time.Now().AddDate(0, 0, -usageRetention)):
		platform.Error(w, 400, "occurredAt is a time (RFC 3339) within the last 400 days")
		return
	}
	sum := sha256.Sum256(body)
	out, status, err := m.applySignal(ctx, in, hex.EncodeToString(sum[:]))
	if err != nil {
		platform.Error(w, 500, "Could not record the signal")
		return
	}
	platform.JSON(w, status, out)
}

// refuseSignal counts a refused signal for the settings page.
func (m *Module) refuseSignal(ctx context.Context, reason string) {
	_, _ = m.DB.Exec(ctx, `UPDATE tenant_billing_settings SET refused=refused+1,last_refused_at=now(),last_refused_reason=$1`, reason)
}

// SignalResult is the answer to a signal.
type SignalResult struct {
	// Outcome is applied (the status changed), unchanged (it already was),
	// ignored (older than one applied before, or the tenant is archived),
	// refused (unknown reference) or duplicate (this ID was received
	// before; Original is what it got then).
	Outcome  string `json:"outcome"`
	Original string `json:"original,omitempty"`
	Status   string `json:"status,omitempty"`
	Error    string `json:"error,omitempty"`
}

const unknownReference = "Unknown billing reference"

// applySignal records a verified signal and applies it, once.
func (m *Module) applySignal(ctx context.Context, in SignalBody, digest string) (SignalResult, int, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return SignalResult{}, 0, err
	}
	defer tx.Rollback(ctx)
	var id int64
	var customer, subscription, current, tenantStatus string
	var last *time.Time
	err = tx.QueryRow(ctx, `SELECT l.tenant_id,l.customer_ref,l.subscription_ref,l.status,l.last_occurred_at,t.status FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id
 WHERE l.link=$1 AND l.tenant_id<>1 FOR UPDATE OF l`, in.Link).Scan(&id, &customer, &subscription, &current, &last, &tenantStatus)
	known := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return SignalResult{}, 0, err
	}
	// The references must be the ones the platform set, all of them; an
	// empty customer reference is no link at all.
	if known && (customer == "" || !hmac.Equal([]byte(customer), []byte(in.Customer)) || !hmac.Equal([]byte(subscription), []byte(in.Subscription))) {
		known = false
	}
	outcome, detail := "refused", "unknown reference"
	var tenantID *int64
	switch {
	case !known:
	case tenantStatus == "archived":
		outcome, detail, tenantID = "ignored", "tenant archived", &id
	case last != nil && in.OccurredAt.Before(*last):
		outcome, detail, tenantID = "ignored", "older than a signal applied before", &id
	case in.Status == current:
		outcome, detail, tenantID = "unchanged", "", &id
	default:
		outcome, detail, tenantID = "applied", "", &id
	}
	var row int64
	err = tx.QueryRow(ctx, `INSERT INTO tenant_billing_signals(signal_id,digest,tenant_id,status,occurred_at,outcome,detail) VALUES($1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT(signal_id) DO NOTHING RETURNING id`, in.ID, digest, tenantID, in.Status, in.OccurredAt, outcome, detail).Scan(&row)
	if errors.Is(err, pgx.ErrNoRows) {
		// Seen before: answer as then, change nothing.
		_ = tx.Rollback(ctx)
		var was, wasDigest string
		if err := m.DB.QueryRow(ctx, `SELECT outcome,digest FROM tenant_billing_signals WHERE signal_id=$1`, in.ID).Scan(&was, &wasDigest); err != nil {
			return SignalResult{}, 0, err
		}
		if wasDigest != digest {
			return SignalResult{Outcome: "refused", Error: "This signal ID was used for another signal"}, 409, nil
		}
		if was == "refused" {
			return SignalResult{Outcome: "duplicate", Original: was, Error: unknownReference}, 404, nil
		}
		return SignalResult{Outcome: "duplicate", Original: was}, 200, nil
	}
	if err != nil {
		return SignalResult{}, 0, err
	}
	details := map[string]any{"status": in.Status, "occurredAt": in.OccurredAt.UTC().Format(time.RFC3339), "detail": detail}
	e := platform.AuditEntry{Actor: "Billing signal", Action: "tenancy.billing.signal", Resource: in.ID, Outcome: outcome, Category: "identity", Details: details}
	if !known {
		if err := entry(ctx, tx, tenant.Platform, e); err != nil {
			return SignalResult{}, 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return SignalResult{}, 0, err
		}
		return SignalResult{Outcome: "refused", Error: unknownReference}, 404, nil
	}
	t := tenant.ID(id)
	e.Resource = t.String()
	details["signal"] = in.ID
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET last_signal_at=now() WHERE tenant_id=$1`, id); err != nil {
		return SignalResult{}, 0, err
	}
	resumed := false
	if outcome == "applied" || outcome == "unchanged" {
		if _, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET last_occurred_at=GREATEST(last_occurred_at,$2) WHERE tenant_id=$1`, id, in.OccurredAt); err != nil {
			return SignalResult{}, 0, err
		}
	}
	if outcome == "applied" {
		switch in.Status {
		case "overdue", "cancelled":
			// The grace period starts when Core hears of it, whatever the
			// sender says, so a signal cannot shorten it. Cancelled is
			// treated as overdue (stage 8): the same grace period, then the
			// same read-only suspension, never a deletion; going between
			// the two keeps the period running from when it began.
			_, err = tx.Exec(ctx, `UPDATE tenant_billing_links SET status=$2,overdue_since=COALESCE(overdue_since,now()),version=version+1,updated_at=now(),updated_by='Billing signal' WHERE tenant_id=$1`, id, in.Status)
		case "current":
			_, err = tx.Exec(ctx, `UPDATE tenant_billing_links SET status='current',overdue_since=NULL,version=version+1,updated_at=now(),updated_by='Billing signal' WHERE tenant_id=$1`, id)
			if err == nil {
				resumed, err = billingResume(ctx, tx, t, "Billing signal")
			}
		}
		if err != nil {
			return SignalResult{}, 0, err
		}
	}
	details["resumed"] = resumed
	// The tenant reads in its Activity that billing reported a status; the
	// signal's ID and references stay in the platform's trail.
	if err := entry(ctx, tx, tenant.Platform, e); err != nil {
		return SignalResult{}, 0, err
	}
	if outcome == "applied" {
		te := e
		te.Resource = t.String()
		te.Details = map[string]any{"status": in.Status, "resumed": resumed}
		if err := entry(ctx, tx, t, te); err != nil {
			return SignalResult{}, 0, err
		}
		if err := queueStatus(ctx, tx, t, "signal"); err != nil {
			return SignalResult{}, 0, err
		}
	}
	var now string
	if err := tx.QueryRow(ctx, `SELECT status FROM tenant_billing_links WHERE tenant_id=$1`, id).Scan(&now); err != nil {
		return SignalResult{}, 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SignalResult{}, 0, err
	}
	if resumed {
		m.refreshDomains(ctx)
	}
	if outcome == "applied" {
		m.deliverSoon(ctx)
	}
	return SignalResult{Outcome: outcome, Status: now}, 200, nil
}
