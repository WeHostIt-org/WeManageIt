package tenancy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Outbound billing webhooks (stage 8, docs/BILLING-INTEGRATION.md
// "Webhooks"). When platform staff turn them on, Core tells the billing
// system, by a signed POST to one address of theirs:
//
//   - billing.status: a tenant's billing status (current, overdue,
//     cancelled) or its own status (active, suspended, archived) changed,
//     with its link and references, so the billing system learns of
//     overrides, suspensions and resumptions it did not cause.
//   - usage.period: a calendar month closed; one event per tenant with
//     usage in it, holding what the usage export gives for that month.
//
// Events are queued in tenant_billing_events, in the transaction of the
// change, and sent at once and then with each usage round until the
// receiver answers 2xx, with growing waits, for at most webhookAttempts
// tries. Each is signed like an inbound signal (X-WMI-Billing-Timestamp
// and X-WMI-Billing-Signature, HMAC-SHA256 of "<timestamp>.<body>") under
// a secret of its own, made by Core, shown once and kept sealed. Requests
// go through the outbound address guard (netguard.GuardedDialer): never to
// loopback, private, link-local or metadata addresses, whatever the name
// resolves to, and never following a redirect. Bodies hold ids, statuses
// and numbers: no names, addresses, prices or totals.

const webhookColumns = `
ALTER TABLE tenant_billing_settings ADD COLUMN IF NOT EXISTS webhook_on boolean NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS webhook_url text NOT NULL DEFAULT '' CHECK(length(webhook_url)<=500),
 ADD COLUMN IF NOT EXISTS webhook_secret text NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS webhook_secret_set_at timestamptz,
 ADD COLUMN IF NOT EXISTS webhook_period text NOT NULL DEFAULT '' CHECK(webhook_period ~ '^([0-9]{4}-[0-9]{2})?$');
CREATE TABLE IF NOT EXISTS tenant_billing_events(
 id bigserial PRIMARY KEY,
 kind text NOT NULL CHECK(kind IN ('billing.status','usage.period')),
 tenant_id bigint NOT NULL REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 body text NOT NULL CHECK(length(body)<=65536),
 created_at timestamptz NOT NULL DEFAULT now(),
 attempts integer NOT NULL DEFAULT 0,
 next_at timestamptz NOT NULL DEFAULT now(),
 delivered_at timestamptz,
 failed_at timestamptz,
 last_status integer NOT NULL DEFAULT 0,
 last_error text NOT NULL DEFAULT '' CHECK(length(last_error)<=300));
CREATE INDEX IF NOT EXISTS tenant_billing_events_due ON tenant_billing_events(next_at) WHERE delivered_at IS NULL AND failed_at IS NULL;
CREATE INDEX IF NOT EXISTS tenant_billing_events_created ON tenant_billing_events(created_at);`

// Webhook limits.
const (
	// webhookAttempts is how many times an event is sent at most.
	webhookAttempts = 10
	// webhookBatch is how many events one round sends at most.
	webhookBatch = 200
	// webhookTimeout bounds one request.
	webhookTimeout = 10 * time.Second
	// EventHeader carries an event's ID.
	EventHeader = "X-WMI-Billing-Event"
)

// webhookClient sends events through the outbound address guard; tests
// replace it.
var webhookClient = &http.Client{
	Timeout: webhookTimeout,
	Transport: &http.Transport{
		DialContext:           netguard.GuardedDialer(false, webhookTimeout).DialContext,
		TLSHandshakeTimeout:   webhookTimeout,
		ResponseHeaderTimeout: webhookTimeout,
		MaxIdleConnsPerHost:   2,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// cleanWebhookURL checks the receiver's address: https, a host name or
// public address, no user or password, at most 500 characters. Where it
// resolves to is checked again on every request by the guard.
func cleanWebhookURL(v string) (string, string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", ""
	}
	u, err := url.Parse(v)
	switch {
	case err != nil || len(v) > 500:
		return "", "The webhook address is an https address of at most 500 characters"
	case u.Scheme != "https" || u.Host == "" || u.Opaque != "":
		return "", "The webhook address must start with https://"
	case u.User != nil:
		return "", "The webhook address cannot hold a user name or password"
	case u.Fragment != "":
		return "", "The webhook address cannot hold a #fragment"
	}
	return u.String(), ""
}

// StatusEvent is the body of a billing.status event.
type StatusEvent struct {
	ID               string    `json:"id"`
	Type             string    `json:"type"`
	OccurredAt       time.Time `json:"occurredAt"`
	TenantID         int64     `json:"tenantId"`
	Link             string    `json:"link"`
	CustomerRef      string    `json:"customerRef"`
	SubscriptionRef  string    `json:"subscriptionRef"`
	BillingStatus    string    `json:"billingStatus"`
	TenantStatus     string    `json:"tenantStatus"`
	BillingSuspended bool      `json:"billingSuspended"`
	// Cause is what changed it: signal, override, automatic or staff.
	Cause string `json:"cause"`
}

// PeriodEvent is the body of a usage.period event.
type PeriodEvent struct {
	ID         string       `json:"id"`
	Type       string       `json:"type"`
	OccurredAt time.Time    `json:"occurredAt"`
	Period     string       `json:"period"`
	From       string       `json:"from"`
	To         string       `json:"to"`
	Tenant     ExportTenant `json:"tenant"`
}

// webhookQueueMax is how many undelivered events are kept: beyond it new
// events are dropped, so a receiver that is down for weeks cannot fill the
// database. A drop is logged and counted, and platform staff are told
// (tellWebhookDropped); a closed month is not marked sent while any of its
// events was dropped. A variable for tests.
var webhookQueueMax int64 = 100000

// webhookDropped counts events dropped since platform staff were last told.
var webhookDropped atomic.Int64

// queueEvent stores one event of tenant t in tx, when webhooks are on. The
// event's ID is its row's, made before the body so the body can carry it.
func queueEvent(ctx context.Context, tx pgx.Tx, kind string, t int64, body func(id string) any) error {
	_, err := queueEventOrDrop(ctx, tx, kind, t, body)
	return err
}

// queueEventOrDrop is queueEvent, reporting whether the event was dropped
// because the queue is full.
func queueEventOrDrop(ctx context.Context, tx pgx.Tx, kind string, t int64, body func(id string) any) (bool, error) {
	var on bool
	var queued int64
	if err := tx.QueryRow(ctx, `SELECT s.webhook_on AND s.webhook_url<>'' AND s.webhook_secret<>'',
 (SELECT count(*) FROM (SELECT 1 FROM tenant_billing_events WHERE delivered_at IS NULL AND failed_at IS NULL LIMIT $1) q) FROM tenant_billing_settings s`, webhookQueueMax).Scan(&on, &queued); err != nil {
		return false, err
	}
	if !on {
		return false, nil
	}
	if queued >= webhookQueueMax {
		webhookDropped.Add(1)
		slog.WarnContext(ctx, "Tenancy: the billing webhook queue is full; an event was dropped", "kind", kind, "tenant", t)
		return true, nil
	}
	var id int64
	if err := tx.QueryRow(ctx, `SELECT nextval(pg_get_serial_sequence('tenant_billing_events','id'))`).Scan(&id); err != nil {
		return false, err
	}
	b, err := json.Marshal(body("wmibe_" + strconv.FormatInt(id, 10)))
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO tenant_billing_events(id,kind,tenant_id,body) VALUES($1,$2,$3,$4)`, id, kind, t, string(b))
	return false, err
}

// queueStatus queues a billing.status event for tenant t with its link
// and statuses as they are in tx. A tenant without a link sends nothing:
// the billing system does not know it.
func queueStatus(ctx context.Context, tx pgx.Tx, t tenant.ID, cause string) error {
	var e StatusEvent
	err := tx.QueryRow(ctx, `SELECT l.tenant_id,l.link,l.customer_ref,l.subscription_ref,l.status,t.status,l.billing_suspended
 FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id WHERE l.tenant_id=$1 AND l.tenant_id<>1`, int64(t)).Scan(
		&e.TenantID, &e.Link, &e.CustomerRef, &e.SubscriptionRef, &e.BillingStatus, &e.TenantStatus, &e.BillingSuspended)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	e.Type, e.Cause, e.OccurredAt = "billing.status", cause, time.Now().UTC()
	return queueEvent(ctx, tx, e.Type, e.TenantID, func(id string) any { e.ID = id; return e })
}

// QueuePeriods queues the usage.period events of every calendar month
// that closed since the last one sent, at most the month before now's:
// webhook_period remembers the last. Turning webhooks on sets it to the
// month before, so nothing earlier is sent. A month is sent from 01:00
// UTC on the next month's first day, after the meter's last round of it.
func (m *Module) QueuePeriods(ctx context.Context, now time.Time) error {
	now = now.UTC()
	if now.Day() == 1 && now.Hour() < 1 {
		return nil
	}
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	period := month.Format("2006-01")
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var on bool
	var last string
	if err := tx.QueryRow(ctx, `SELECT webhook_on AND webhook_url<>'',webhook_period FROM tenant_billing_settings FOR UPDATE`).Scan(&on, &last); err != nil {
		return err
	}
	if !on || last >= period {
		return nil
	}
	from, to := month, month.AddDate(0, 1, -1)
	var after int64
	for {
		page, err := m.usageExport(ctx, from, to, 0, after, exportPageMax)
		if err != nil {
			return err
		}
		for _, et := range page.Tenants {
			e := PeriodEvent{Type: "usage.period", OccurredAt: now, Period: period, From: page.From, To: page.To, Tenant: et}
			dropped, err := queueEventOrDrop(ctx, tx, e.Type, et.TenantID, func(id string) any { e.ID = id; return e })
			if err != nil {
				return err
			}
			if dropped {
				// The month is not marked sent: nothing of it is queued
				// now, and the whole month is queued again once the queue
				// has room.
				m.tellWebhookDropped(ctx)
				return nil
			}
		}
		if page.Next == nil {
			break
		}
		after = *page.Next
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_settings SET webhook_period=$1`, period); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// webhookBackoff is the wait before attempt n+1 after n failed: 15 minutes,
// doubling, at most 6 hours.
func webhookBackoff(n int) time.Duration {
	d := 15 * time.Minute
	for i := 1; i < n && d < 6*time.Hour; i++ {
		d *= 2
	}
	return min(d, 6*time.Hour)
}

// deliverMu keeps one delivery run per Core at a time; across Cores the
// claim (FOR UPDATE SKIP LOCKED) keeps each event to one sender.
var deliverMu sync.Mutex

// DeliverEvents sends due events, at most webhookBatch.
func (m *Module) DeliverEvents(ctx context.Context, now time.Time) error {
	if !deliverMu.TryLock() {
		return nil
	}
	defer deliverMu.Unlock()
	if webhookDropped.Load() > 0 {
		m.tellWebhookDropped(ctx)
	}
	var on bool
	var target, sealed string
	if err := m.DB.QueryRow(ctx, `SELECT webhook_on,webhook_url,webhook_secret FROM tenant_billing_settings`).Scan(&on, &target, &sealed); err != nil {
		return err
	}
	if !on || target == "" || sealed == "" || m.Open == nil {
		return nil
	}
	secret, err := m.Open(sealed)
	if err != nil || secret == "" {
		return errors.New("the webhook secret could not be opened")
	}
	// Claim the due events for the length of a run, so another Core skips
	// them.
	rows, err := m.DB.Query(ctx, `UPDATE tenant_billing_events SET next_at=$2 WHERE id IN (SELECT id FROM tenant_billing_events
 WHERE delivered_at IS NULL AND failed_at IS NULL AND next_at<=$1 ORDER BY next_at,id LIMIT $3 FOR UPDATE SKIP LOCKED) RETURNING id,body,attempts`,
		now, now.Add(30*time.Minute), webhookBatch)
	if err != nil {
		return err
	}
	type due struct {
		ID       int64
		Body     string
		Attempts int
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	failed := 0
	for i, d := range list {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status, problem := sendEvent(ctx, target, secret, "wmibe_"+strconv.FormatInt(d.ID, 10), []byte(d.Body))
		if problem == "" {
			_, err = m.DB.Exec(ctx, `UPDATE tenant_billing_events SET delivered_at=now(),attempts=attempts+1,last_status=$2,last_error='' WHERE id=$1`, d.ID, status)
		} else {
			failed++
			n := d.Attempts + 1
			if n >= webhookAttempts {
				_, err = m.DB.Exec(ctx, `UPDATE tenant_billing_events SET failed_at=now(),attempts=$2,last_status=$3,last_error=$4 WHERE id=$1`, d.ID, n, status, problem)
				m.tellWebhookFailed(ctx, problem)
			} else {
				_, err = m.DB.Exec(ctx, `UPDATE tenant_billing_events SET next_at=$5,attempts=$2,last_status=$3,last_error=$4 WHERE id=$1`, d.ID, n, status, problem, now.Add(webhookBackoff(n)))
			}
			// A receiver that is down fails the rest the same way: leave
			// them for the next round rather than wait on each.
			if failed >= 3 && i < len(list)-1 {
				_, _ = m.DB.Exec(ctx, `UPDATE tenant_billing_events SET next_at=$2 WHERE id=ANY($1)`, idsOf(list[i+1:], func(x due) int64 { return x.ID }), now)
				break
			}
		}
		if err != nil {
			return err
		}
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM tenant_billing_events WHERE id IN (SELECT id FROM tenant_billing_events WHERE created_at<$1 AND (delivered_at IS NOT NULL OR failed_at IS NOT NULL) LIMIT 5000)`,
		now.AddDate(0, 0, -usageRetention))
	return err
}

func idsOf[T any](list []T, id func(T) int64) []int64 {
	out := make([]int64, 0, len(list))
	for _, x := range list {
		out = append(out, id(x))
	}
	return out
}

// sendEvent posts one event. It returns the answer's status and, when it
// was not 2xx, a short problem without the secret or the answer's body.
func sendEvent(ctx context.Context, target, secret, id string, body []byte) (int, string) {
	ctx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return 0, "The webhook address is not valid"
	}
	ts := time.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WeManageIt-Billing/1")
	req.Header.Set(TimestampHeader, strconv.FormatInt(ts, 10))
	req.Header.Set(SignatureHeader, SignBilling(secret, ts, body))
	req.Header.Set(EventHeader, id)
	resp, err := webhookClient.Do(req)
	if err != nil {
		// The cause without the address, which the settings show anyway.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return 0, "The webhook could not be sent: " + clip(err.Error(), 200)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, "The receiver answered " + strconv.Itoa(resp.StatusCode)
	}
	return resp.StatusCode, ""
}

// tellWebhookFailed tells platform staff, at most once a day (the notice
// key), that an event was given up on.
func (m *Module) tellWebhookFailed(ctx context.Context, problem string) {
	if m.Notify == nil {
		return
	}
	msg := "A billing webhook event was not delivered after " + strconv.Itoa(webhookAttempts) + " tries (" + problem +
		"). Check the receiver and the webhook address on the Billing tab of the Tenants page; the billing system can read what it missed from the usage export."
	if err := m.Notify(ctx, "tenant-billing:webhook", "warning", "Billing Webhook Failing", msg, nil); err != nil {
		slog.WarnContext(ctx, "Tenancy: platform staff were not told about a failing billing webhook", "error", err)
	}
}

// tellWebhookDropped tells platform staff, at most once a day (the notice
// key), that events were dropped because the queue was full.
func (m *Module) tellWebhookDropped(ctx context.Context) {
	n := webhookDropped.Swap(0)
	if m.Notify == nil {
		return
	}
	msg := "The billing webhook queue is full (" + strconv.FormatInt(webhookQueueMax, 10) + " events not yet delivered), so new events were dropped"
	if n > 0 {
		msg += " (" + strconv.FormatInt(n, 10) + " since the last notice)"
	}
	msg += ". Check the receiver and the webhook address on the Billing tab of the Tenants page; the billing system can read what it missed from the usage export, and a closed month is sent again once the queue has room."
	if err := m.Notify(ctx, "tenant-billing:webhook-full", "warning", "Billing Webhook Queue Full", msg, nil); err != nil {
		webhookDropped.Add(n)
		slog.WarnContext(ctx, "Tenancy: platform staff were not told about a full billing webhook queue", "error", err)
	}
}

// deliverSoon sends due events now, in the background, after a change
// that queued one.
func (m *Module) deliverSoon(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := m.DeliverEvents(ctx, time.Now()); err != nil {
			slog.WarnContext(ctx, "Tenancy: billing webhook events were not sent", "error", err)
		}
	}()
}

// WebhookState is the webhook part of the billing settings.
type WebhookState struct {
	On        bool       `json:"on"`
	URL       string     `json:"url"`
	SecretSet bool       `json:"secretSet"`
	SecretAt  *time.Time `json:"secretSetAt,omitempty"`
	Pending   int64      `json:"pending"`
	Failed    int64      `json:"failed"`
	// LastError is the last failure of an event still waiting or given up.
	LastError     string     `json:"lastError"`
	LastDelivered *time.Time `json:"lastDelivered,omitempty"`
}

func webhookState(ctx context.Context, q querier) (WebhookState, error) {
	var s WebhookState
	err := q.QueryRow(ctx, `SELECT webhook_on,webhook_url,webhook_secret<>'',webhook_secret_set_at,
 (SELECT count(*) FROM tenant_billing_events WHERE delivered_at IS NULL AND failed_at IS NULL),
 (SELECT count(*) FROM tenant_billing_events WHERE failed_at>now()-interval '30 days'),
 COALESCE((SELECT last_error FROM tenant_billing_events WHERE delivered_at IS NULL AND last_error<>'' ORDER BY id DESC LIMIT 1),''),
 (SELECT max(delivered_at) FROM tenant_billing_events)
 FROM tenant_billing_settings`).Scan(&s.On, &s.URL, &s.SecretSet, &s.SecretAt, &s.Pending, &s.Failed, &s.LastError, &s.LastDelivered)
	return s, err
}

// WebhookInput changes the webhook: on, the receiver's https address and
// the settings version read.
type WebhookInput struct {
	On      bool   `json:"on"`
	URL     string `json:"url"`
	Version int    `json:"version"`
}

// PutBillingWebhook turns the webhook on or off and sets its address.
// Browser session with a recent sign-in only, like the other billing
// settings.
func (m *Module) PutBillingWebhook(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) || !m.stepUp(w, r, true) {
		return
	}
	var in WebhookInput
	if !decodeSmall(w, r, &in) {
		return
	}
	target, problem := cleanWebhookURL(in.URL)
	if problem != "" {
		platform.Error(w, 400, problem)
		return
	}
	if in.On && target == "" {
		platform.Error(w, 400, "Give the webhook address before turning the webhook on")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := webhookState(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the webhook")
		return
	}
	if in.On && !before.SecretSet {
		platform.Error(w, 409, "Make the webhook secret before turning the webhook on")
		return
	}
	// Turning it on starts with the month in progress: earlier months are
	// not sent.
	tag, err := tx.Exec(ctx, `UPDATE tenant_billing_settings SET webhook_on=$1,webhook_url=$2,
 webhook_period=CASE WHEN $1 AND NOT webhook_on THEN to_char(date_trunc('month',now() AT TIME ZONE 'UTC')-interval '1 month','YYYY-MM') ELSE webhook_period END,
 version=version+1,updated_at=now(),updated_by=$3 WHERE version=$4`, in.On, target, platform.CurrentUser(r).Username, in.Version)
	if err != nil {
		platform.Error(w, 500, "Could not save the webhook")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Billing settings changed since you opened them; reload and try again")
		return
	}
	if err := entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.billing.webhook", "billing", "success", map[string]any{
		"before": map[string]any{"on": before.On, "host": hostOf(before.URL)}, "after": map[string]any{"on": in.On, "host": hostOf(target)}})); err != nil {
		platform.Error(w, 500, "Could not save the webhook")
		return
	}
	s, err := m.billingSettings(ctx, tx)
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the webhook")
		return
	}
	platform.JSON(w, 200, s)
}

// RotateWebhookSecret makes the webhook's signing secret and shows it
// once. The receiver must take the new one at once: events are signed
// with one secret only. Browser session with a recent sign-in only.
func (m *Module) RotateWebhookSecret(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) || !m.stepUp(w, r, true) {
		return
	}
	if r.ContentLength != 0 {
		var in struct{}
		if !decodeSmall(w, r, &in) {
			return
		}
	}
	if m.Seal == nil || m.Open == nil {
		platform.Error(w, 503, "The platform's vault is not available")
		return
	}
	ctx := r.Context()
	secret := "wmiws_" + strings.TrimPrefix(newBillingSecret(), "wmibs_")
	sealed := m.Seal(secret)
	if sealed == "" || sealed == secret {
		platform.Error(w, 503, "The platform's vault is not available")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var had bool
	if err := tx.QueryRow(ctx, `SELECT webhook_secret<>'' FROM tenant_billing_settings FOR UPDATE`).Scan(&had); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_settings SET webhook_secret=$1,webhook_secret_set_at=now(),version=version+1,updated_at=now(),updated_by=$2`,
		sealed, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	outcome := "created"
	if had {
		outcome = "rotated"
	}
	if err := entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.billing.webhook_secret", "billing", outcome, nil)); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	s, err := m.billingSettings(ctx, tx)
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, NewSecret{Secret: secret, Settings: s})
}

// The webhook address may carry the receiver's token in its path or
// query, so the request audit records the body without it.
var _ = platform.AuditSecrets("PUT /api/tenancy/billing/webhook", "url")

// hostOf is an address's host for the audit trail: its path and query
// may hold the receiver's own token.
func hostOf(v string) string {
	if u, err := url.Parse(v); err == nil {
		return u.Host
	}
	return ""
}
