package tenancy

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Billing links (phase TN7, docs/TENANCY.md "What TN7 puts in place" and
// docs/BILLING-INTEGRATION.md). Core holds no prices, invoices, payment data
// or totals: billing is an outside system's. What Core keeps is the link
// between a tenant and that system, read out and written back only in
// these ways:
//
//   - A billing link per tenant: an opaque link ID Core makes (the only
//     name a signal can give a tenant) and the outside system's customer
//     and subscription references, which only platform staff with the
//     tenants.billing right set. Nothing a signal says can change them.
//   - A usage export per period (ids and numbers only), for the outside
//     system to invoice from.
//   - Signed billing signals coming back (signal.go): current or overdue.
//     Overdue starts a grace period; when automatic suspension is on (off
//     by default) the tenant is suspended, which is the existing read-only
//     suspension (its servers keep running), once the grace period has
//     passed, by the usage loop on the active Core, never by the signal
//     itself. A current signal resumes a tenant only when billing suspended
//     it. Nothing is ever deleted for billing.
//   - Platform staff override at once: hold automatic suspension for a
//     tenant, mark it current, or resume it as always.

// schemaV7 is phase TN7. Platform-global like the other tenancy tables:
// only the tenancy module reads and writes them, always naming the tenant.
// Links and settings rows are changed, never deleted; signals are kept 400
// days, as daily usage is.
const schemaV7 = `
CREATE TABLE tenant_billing_settings(
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 signals boolean NOT NULL DEFAULT false,
 auto_suspend boolean NOT NULL DEFAULT false,
 grace_days integer NOT NULL DEFAULT 14 CHECK(grace_days BETWEEN 1 AND 90),
 secret text NOT NULL DEFAULT '',
 secret_set_at timestamptz,
 previous_secret text NOT NULL DEFAULT '',
 previous_until timestamptz,
 auto_since timestamptz,
 brake_at timestamptz,
 refused bigint NOT NULL DEFAULT 0,
 last_refused_at timestamptz,
 last_refused_reason text NOT NULL DEFAULT '' CHECK(length(last_refused_reason)<=100),
 version integer NOT NULL DEFAULT 1,
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
INSERT INTO tenant_billing_settings(singleton) VALUES(true);
CREATE TABLE tenant_billing_links(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE RESTRICT CHECK(tenant_id<>1),
 link text NOT NULL UNIQUE CHECK(link ~ '^wmibl_[a-z2-7]{26}$'),
 customer_ref text NOT NULL DEFAULT '' CHECK(customer_ref ~ '^[A-Za-z0-9._:-]{0,100}$'),
 subscription_ref text NOT NULL DEFAULT '' CHECK(subscription_ref ~ '^[A-Za-z0-9._:-]{0,100}$'),
 status text NOT NULL DEFAULT 'current' CHECK(status IN ('current','overdue','cancelled')),
 overdue_since timestamptz,
 last_occurred_at timestamptz,
 last_signal_at timestamptz,
 hold_until timestamptz,
 hold_reason text NOT NULL DEFAULT '' CHECK(length(hold_reason)<=500),
 billing_suspended boolean NOT NULL DEFAULT false,
 acted_for timestamptz,
 auto_suspended_at timestamptz,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 updated_by text NOT NULL DEFAULT '');
CREATE UNIQUE INDEX tenant_billing_links_ref ON tenant_billing_links(customer_ref,subscription_ref) WHERE customer_ref<>'';
CREATE TABLE tenant_billing_signals(
 id bigserial PRIMARY KEY,
 signal_id text NOT NULL UNIQUE CHECK(signal_id ~ '^[A-Za-z0-9._:-]{8,100}$'),
 digest text NOT NULL CHECK(length(digest)=64),
 tenant_id bigint REFERENCES tenants(id) ON DELETE RESTRICT,
 status text NOT NULL DEFAULT '' CHECK(status IN ('','current','overdue','cancelled')),
 occurred_at timestamptz,
 received_at timestamptz NOT NULL DEFAULT now(),
 outcome text NOT NULL CHECK(outcome IN ('applied','unchanged','ignored','refused')),
 detail text NOT NULL DEFAULT '' CHECK(length(detail)<=300));
CREATE INDEX tenant_billing_signals_tenant ON tenant_billing_signals(tenant_id,received_at DESC) WHERE tenant_id IS NOT NULL;
CREATE INDEX tenant_billing_signals_received ON tenant_billing_signals(received_at);
INSERT INTO module_migrations VALUES('tenancy',7);`

// billingStatuses lets a database made before stage 8 take the cancelled
// status: the status CHECKs of links and signals are replaced when they
// do not name it yet (billingCancelled), so an up-to-date start takes no
// lock for it.
const billingStatuses = `
ALTER TABLE tenant_billing_links DROP CONSTRAINT IF EXISTS tenant_billing_links_status_check,
 ADD CONSTRAINT tenant_billing_links_status_check CHECK(status IN ('current','overdue','cancelled'));
ALTER TABLE tenant_billing_signals DROP CONSTRAINT IF EXISTS tenant_billing_signals_status_check,
 ADD CONSTRAINT tenant_billing_signals_status_check CHECK(status IN ('','current','overdue','cancelled'));`

// billingCancelled reports whether both status CHECKs already allow
// cancelled. CASE keeps pg_get_constraintdef to this schema's tables: AND
// has no order, PostgreSQL runs the cheaper condition first, and reading a
// constraint of the same name in a schema that is being dropped fails with
// "could not open relation with OID".
const billingCancelled = `SELECT count(*)=2 FROM pg_constraint c WHERE c.conname IN ('tenant_billing_links_status_check','tenant_billing_signals_status_check')
 AND CASE WHEN c.conrelid IN (to_regclass('tenant_billing_links'),to_regclass('tenant_billing_signals')) THEN pg_get_constraintdef(c.oid) LIKE '%cancelled%' ELSE false END`

// billingColumns adds the columns of the TN7 security review (the grace
// period restarting when automatic suspension is turned on, and the daily
// brake) to a database that ran an earlier build of version 7.
const billingColumns = `
ALTER TABLE tenant_billing_settings ADD COLUMN IF NOT EXISTS auto_since timestamptz, ADD COLUMN IF NOT EXISTS brake_at timestamptz;
ALTER TABLE tenant_billing_links ADD COLUMN IF NOT EXISTS auto_suspended_at timestamptz;
ALTER TABLE tenant_billing_settings ADD COLUMN IF NOT EXISTS brake_limit integer NOT NULL DEFAULT 10 CHECK(brake_limit BETWEEN 1 AND 1000),
 ADD COLUMN IF NOT EXISTS signal_sources text[] NOT NULL DEFAULT '{}' CHECK(cardinality(signal_sources)<=50);
ALTER TABLE tenant_billing_settings ADD COLUMN IF NOT EXISTS review_days integer NOT NULL DEFAULT 0 CHECK(review_days BETWEEN 0 AND 365);
ALTER TABLE tenant_billing_links ADD COLUMN IF NOT EXISTS review_told timestamptz;`

// billingReview is when a tenant billing suspended is due for a decision:
// review_days after its suspension. Platform staff are told then, once.
// Nothing is archived or deleted by itself, ever.
const billingReview = `CASE WHEN s.review_days>0 AND l.billing_suspended AND l.auto_suspended_at IS NOT NULL AND t.status='suspended' THEN l.auto_suspended_at+make_interval(days=>s.review_days) END`

// The brake on automatic suspension (brake_limit, a setting since stage 8,
// 10 by default, 1 to 1000): at most this many tenants are suspended
// automatically in any 24 hours. A billing system that wrongly marks every
// tenant overdue (a bug, or a stolen secret) cannot suspend more; the rest
// wait, and platform staff get an alert to check the billing system first.
const (
	defaultBrake = 10
	maxBrake     = 1000
	// maxSources is how many addresses and ranges the signal source
	// allow-list holds.
	maxSources = 50
)

// billingDeadline is when an overdue link's grace period ends: grace days
// after it became overdue or after automatic suspension was last turned on
// or its grace period shortened, whichever is later, so changing the
// settings never suspends a tenant at once.
const billingDeadline = `GREATEST(l.overdue_since,s.auto_since)+make_interval(days=>s.grace_days)`

// billingRight is the platform-only right for everything here.
const billingRight = "tenants.billing"

// billingStaff is platformStaff for the tenants.billing right.
func (m *Module) billingStaff(w http.ResponseWriter, r *http.Request) bool {
	return m.platformStaff(w, r, billingRight)
}

// refPattern is an outside system's customer or subscription reference:
// an identifier, never a name or an address (no spaces, no @), so the
// usage export carries ids and numbers only.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{0,100}$`)

// newLinkID is a billing link's opaque ID: 128 random bits in lower-case
// base32. It is the only way a signal names a tenant, so a tenant's ID or
// slug, which can be guessed, never selects one.
func newLinkID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "wmibl_" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

// newBillingSecret is the signing secret: 256 random bits.
func newBillingSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "wmibs_" + base64.RawURLEncoding.EncodeToString(b)
}

// BillingSettings is the platform's billing integration as staff see it.
// The secret is never returned after it is made.
type BillingSettings struct {
	Signals           bool       `json:"signals"`
	AutoSuspend       bool       `json:"autoSuspend"`
	GraceDays         int        `json:"graceDays"`
	SecretSet         bool       `json:"secretSet"`
	SecretSetAt       *time.Time `json:"secretSetAt,omitempty"`
	PreviousUntil     *time.Time `json:"previousUntil,omitempty"`
	Refused           int64      `json:"refused"`
	LastRefusedAt     *time.Time `json:"lastRefusedAt,omitempty"`
	LastRefusedReason string     `json:"lastRefusedReason"`
	Endpoint          string     `json:"endpoint"`
	// BrakeLimit is how many tenants automatic suspension suspends in any
	// 24 hours at most.
	BrakeLimit int `json:"brakeLimit"`
	// ReviewDays is how long after a billing suspension platform staff are
	// reminded to decide about the tenant, 0 for never.
	ReviewDays int `json:"reviewDays"`
	// SignalSources are the addresses and ranges (CIDR) signals are
	// accepted from; empty accepts any address.
	SignalSources []string `json:"signalSources"`
	// Webhook is the outbound webhook (webhooks.go).
	Webhook   WebhookState `json:"webhook"`
	Version   int          `json:"version"`
	UpdatedAt time.Time    `json:"updatedAt"`
	UpdatedBy string       `json:"updatedBy"`
}

// SignalPath is where signed billing signals are sent.
const SignalPath = "/api/tenancy/billing/signal"

func (m *Module) billingSettings(ctx context.Context, q querier) (BillingSettings, error) {
	var s BillingSettings
	err := q.QueryRow(ctx, `SELECT signals,auto_suspend,grace_days,secret<>'',secret_set_at,CASE WHEN previous_until>now() THEN previous_until END,
 refused,last_refused_at,last_refused_reason,brake_limit,review_days,signal_sources,version,updated_at,updated_by FROM tenant_billing_settings`).Scan(
		&s.Signals, &s.AutoSuspend, &s.GraceDays, &s.SecretSet, &s.SecretSetAt, &s.PreviousUntil,
		&s.Refused, &s.LastRefusedAt, &s.LastRefusedReason, &s.BrakeLimit, &s.ReviewDays, &s.SignalSources, &s.Version, &s.UpdatedAt, &s.UpdatedBy)
	if s.SignalSources == nil {
		s.SignalSources = []string{}
	}
	if err == nil {
		s.Webhook, err = webhookState(ctx, q)
	}
	s.Endpoint = SignalPath
	return s, err
}

func (m *Module) GetBillingSettings(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) {
		return
	}
	s, err := m.billingSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not load billing settings")
		return
	}
	platform.JSON(w, 200, s)
}

// BillingSettingsInput changes the billing integration. Signals,
// AutoSuspend and GraceDays are always set; BrakeLimit, ReviewDays and SignalSources
// keep their values when left out. Version is the current version.
type BillingSettingsInput struct {
	Signals       bool      `json:"signals"`
	AutoSuspend   bool      `json:"autoSuspend"`
	GraceDays     int       `json:"graceDays"`
	BrakeLimit    *int      `json:"brakeLimit"`
	ReviewDays    *int      `json:"reviewDays"`
	SignalSources *[]string `json:"signalSources"`
	Version       int       `json:"version"`
}

// cleanSources checks and normalises the signal source allow-list: each
// entry an IPv4 or IPv6 address or a range in CIDR form, written as its
// network (192.0.2.7/24 is 192.0.2.0/24), without repeats, at most
// maxSources.
func cleanSources(in []string) ([]string, string) {
	if len(in) > maxSources {
		return nil, "The allow-list holds at most " + strconv.Itoa(maxSources) + " addresses and ranges"
	}
	out := []string{}
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		var p netip.Prefix
		var err error
		if strings.Contains(v, "/") {
			p, err = netip.ParsePrefix(v)
		} else {
			var a netip.Addr
			if a, err = netip.ParseAddr(v); err == nil {
				if a.Zone() != "" {
					err = errors.New("zone")
				}
				p = netip.PrefixFrom(a, a.BitLen())
			}
		}
		if err != nil || !p.IsValid() {
			return nil, "Each allowed source is an IP address or a range such as 192.0.2.0/24; " + strconv.Quote(clip(v, 60)) + " is not"
		}
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		p = p.Masked()
		if !seen[p.String()] {
			seen[p.String()] = true
			out = append(out, p.String())
		}
	}
	return out, ""
}

// clip cuts s to at most n bytes for a message.
func clip(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// sourceAllowed reports whether address may send signals under the
// allow-list; an empty list allows any.
func sourceAllowed(list []string, address string) bool {
	if len(list) == 0 {
		return true
	}
	a, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	a = a.Unmap().WithZone("")
	for _, v := range list {
		if p, err := netip.ParsePrefix(v); err == nil && p.Contains(a) {
			return true
		}
	}
	return false
}

// PutBillingSettings turns signals and automatic suspension on or off and
// sets the grace period. These are security controls, so they need a
// browser session with a recent sign-in, never an API key.
func (m *Module) PutBillingSettings(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) || !m.stepUp(w, r, true) {
		return
	}
	var in BillingSettingsInput
	if !decodeSmall(w, r, &in) {
		return
	}
	if in.GraceDays < 1 || in.GraceDays > 90 {
		platform.Error(w, 400, "The grace period is 1 to 90 days")
		return
	}
	if in.BrakeLimit != nil && (*in.BrakeLimit < 1 || *in.BrakeLimit > maxBrake) {
		platform.Error(w, 400, "The brake is 1 to "+strconv.Itoa(maxBrake)+" tenants in 24 hours")
		return
	}
	if in.ReviewDays != nil && (*in.ReviewDays < 0 || *in.ReviewDays > 365) {
		platform.Error(w, 400, "The reminder comes 1 to 365 days after a suspension, or 0 for never")
		return
	}
	var sources []string
	if in.SignalSources != nil {
		var problem string
		if sources, problem = cleanSources(*in.SignalSources); problem != "" {
			platform.Error(w, 400, problem)
			return
		}
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.billingSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save billing settings")
		return
	}
	if in.Signals && !before.SecretSet {
		platform.Error(w, 409, "Create the signing secret before turning signals on")
		return
	}
	brake := before.BrakeLimit
	if in.BrakeLimit != nil {
		brake = *in.BrakeLimit
	}
	review := before.ReviewDays
	if in.ReviewDays != nil {
		review = *in.ReviewDays
	}
	if in.SignalSources == nil {
		sources = before.SignalSources
	}
	// Turning automatic suspension on, or shortening the grace period while
	// it is on, restarts every grace period from now (billingDeadline): a
	// tenant overdue for months is not suspended the moment it is turned on.
	// Turning signals off ends the overlap of the secret before a rotation.
	tag, err := tx.Exec(ctx, `UPDATE tenant_billing_settings SET signals=$1,auto_suspend=$2,grace_days=$3,
 auto_since=CASE WHEN $2 AND (NOT auto_suspend OR $3<grace_days) THEN now() ELSE auto_since END,
 previous_secret=CASE WHEN $1 THEN previous_secret ELSE '' END,previous_until=CASE WHEN $1 THEN previous_until END,
 brake_limit=$6,signal_sources=$7,review_days=$8,version=version+1,updated_at=now(),updated_by=$4 WHERE version=$5`,
		in.Signals, in.AutoSuspend, in.GraceDays, platform.CurrentUser(r).Username, in.Version, brake, sources, review)
	if err != nil {
		platform.Error(w, 500, "Could not save billing settings")
		return
	}
	if tag.RowsAffected() != 1 {
		platform.Error(w, 409, "Billing settings changed since you opened them; reload and try again")
		return
	}
	if err := entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.billing.settings", "billing", "success", map[string]any{
		"before": map[string]any{"signals": before.Signals, "autoSuspend": before.AutoSuspend, "graceDays": before.GraceDays, "brakeLimit": before.BrakeLimit, "reviewDays": before.ReviewDays, "signalSources": before.SignalSources},
		"after":  map[string]any{"signals": in.Signals, "autoSuspend": in.AutoSuspend, "graceDays": in.GraceDays, "brakeLimit": brake, "reviewDays": review, "signalSources": sources}})); err != nil {
		platform.Error(w, 500, "Could not save billing settings")
		return
	}
	s, err := m.billingSettings(ctx, tx)
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save billing settings")
		return
	}
	platform.JSON(w, 200, s)
}

// NewSecret is a signing secret, shown this once.
type NewSecret struct {
	Secret        string          `json:"secret"`
	PreviousUntil *time.Time      `json:"previousUntil,omitempty"`
	Settings      BillingSettings `json:"settings"`
}

// previousOverlap is how long the secret before a rotation is still
// accepted, so the outside system can change over without losing signals.
const previousOverlap = 24 * time.Hour

// RotateBillingSecret makes a new signing secret and shows it once; the
// one before is accepted for another 24 hours. Browser session with a
// recent sign-in only.
func (m *Module) RotateBillingSecret(w http.ResponseWriter, r *http.Request) {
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
	secret := newBillingSecret()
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
	if err := tx.QueryRow(ctx, `SELECT secret<>'' FROM tenant_billing_settings FOR UPDATE`).Scan(&had); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	// The secret before stays valid for the overlap only while signals are
	// on: a secret made while they are off replaces it at once, so turning
	// signals off and making a new secret cuts off a leaked one.
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_settings SET previous_secret=CASE WHEN secret<>'' AND signals THEN secret ELSE '' END,
 previous_until=CASE WHEN secret<>'' AND signals THEN now()+make_interval(secs=>$3) END,
 secret=$1,secret_set_at=now(),version=version+1,updated_at=now(),updated_by=$2`, sealed, platform.CurrentUser(r).Username, previousOverlap.Seconds()); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	outcome := "created"
	if had {
		outcome = "rotated"
	}
	if err := entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.billing.secret", "billing", outcome, nil)); err != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	s, err := m.billingSettings(ctx, tx)
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not make the secret")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	platform.JSON(w, 201, NewSecret{Secret: secret, PreviousUntil: s.PreviousUntil, Settings: s})
}

// BillingLink is a tenant's billing link as platform staff see it.
type BillingLink struct {
	TenantID     int64  `json:"tenantId"`
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	TenantStatus string `json:"tenantStatus"`
	// Linked is false for a tenant that has no link yet.
	Linked          bool       `json:"linked"`
	Link            string     `json:"link"`
	CustomerRef     string     `json:"customerRef"`
	SubscriptionRef string     `json:"subscriptionRef"`
	Status          string     `json:"status"`
	OverdueSince    *time.Time `json:"overdueSince,omitempty"`
	// SuspendsAt is when automatic suspension would make the tenant
	// read-only: set only while it is overdue, automatic suspension is on,
	// no hold applies and billing has not suspended it already.
	SuspendsAt *time.Time `json:"suspendsAt,omitempty"`
	// ReviewAt is when platform staff are reminded to decide about a
	// tenant billing suspended (billingReview).
	ReviewAt         *time.Time `json:"reviewAt,omitempty"`
	LastSignalAt     *time.Time `json:"lastSignalAt,omitempty"`
	HoldUntil        *time.Time `json:"holdUntil,omitempty"`
	HoldReason       string     `json:"holdReason"`
	BillingSuspended bool       `json:"billingSuspended"`
	PlanID           *int64     `json:"planId"`
	PlanName         string     `json:"planName"`
	Version          int        `json:"version"`
	UpdatedAt        *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy        string     `json:"updatedBy"`
}

const linkColumns = `t.id,t.slug,t.name,t.status,l.tenant_id IS NOT NULL,COALESCE(l.link,''),COALESCE(l.customer_ref,''),COALESCE(l.subscription_ref,''),
 COALESCE(l.status,'current'),l.overdue_since,
 CASE WHEN l.status IN ('overdue','cancelled') AND s.auto_suspend AND NOT l.billing_suspended AND (l.hold_until IS NULL OR l.hold_until<=now()) AND l.acted_for IS DISTINCT FROM l.overdue_since
  THEN ` + billingDeadline + ` END,` + billingReview + `,
 l.last_signal_at,CASE WHEN l.hold_until>now() THEN l.hold_until END,COALESCE(l.hold_reason,''),COALESCE(l.billing_suspended,false),
 q.plan_id,COALESCE(p.name,''),COALESCE(l.version,0),l.updated_at,COALESCE(l.updated_by,'')`

const linkFrom = ` FROM tenants t CROSS JOIN tenant_billing_settings s LEFT JOIN tenant_billing_links l ON l.tenant_id=t.id
 LEFT JOIN tenant_quotas q ON q.tenant_id=t.id LEFT JOIN tenant_plans p ON p.id=q.plan_id`

func scanLink(row pgx.Row) (BillingLink, error) {
	var l BillingLink
	err := row.Scan(&l.TenantID, &l.Slug, &l.Name, &l.TenantStatus, &l.Linked, &l.Link, &l.CustomerRef, &l.SubscriptionRef,
		&l.Status, &l.OverdueSince, &l.SuspendsAt, &l.ReviewAt, &l.LastSignalAt, &l.HoldUntil, &l.HoldReason, &l.BillingSuspended,
		&l.PlanID, &l.PlanName, &l.Version, &l.UpdatedAt, &l.UpdatedBy)
	if !l.Linked {
		l.Status = "none"
	}
	return l, err
}

func (m *Module) linkOf(ctx context.Context, q querier, id tenant.ID) (BillingLink, error) {
	return scanLink(q.QueryRow(ctx, `SELECT `+linkColumns+linkFrom+` WHERE t.id=$1 AND t.id<>1`, int64(id)))
}

// ListBillingLinks lists every tenant with its billing link, archived ones
// last. Tenants without a link are listed too, with status none.
func (m *Module) ListBillingLinks(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+linkColumns+linkFrom+` WHERE t.id<>1 ORDER BY t.status='archived', lower(t.name), t.id`)
	if err != nil {
		platform.Error(w, 500, "Could not load billing links")
		return
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (BillingLink, error) { return scanLink(row) })
	if err != nil {
		platform.Error(w, 500, "Could not load billing links")
		return
	}
	if out == nil {
		out = []BillingLink{}
	}
	platform.JSON(w, 200, out)
}

// BillingSignal is one received signal as platform staff see it.
type BillingSignal struct {
	SignalID   string     `json:"signalId"`
	Status     string     `json:"status"`
	OccurredAt *time.Time `json:"occurredAt,omitempty"`
	ReceivedAt time.Time  `json:"receivedAt"`
	Outcome    string     `json:"outcome"`
	Detail     string     `json:"detail"`
}

// TenantBilling is a tenant's link with its 20 latest signals.
type TenantBilling struct {
	BillingLink
	Signals []BillingSignal `json:"signals"`
}

func (m *Module) GetTenantBilling(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	m.answerTenantBilling(w, r, id, 200)
}

func (m *Module) answerTenantBilling(w http.ResponseWriter, r *http.Request, id tenant.ID, status int) {
	ctx := r.Context()
	l, err := m.linkOf(ctx, m.DB, id)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the billing link")
		return
	}
	out := TenantBilling{BillingLink: l, Signals: []BillingSignal{}}
	rows, err := m.DB.Query(ctx, `SELECT signal_id,status,occurred_at,received_at,outcome,detail FROM tenant_billing_signals WHERE tenant_id=$1 AND tenant_id<>1 ORDER BY received_at DESC,id DESC LIMIT 20`, int64(id))
	if err == nil {
		out.Signals, err = pgx.CollectRows(rows, pgx.RowToStructByPos[BillingSignal])
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the billing link")
		return
	}
	if out.Signals == nil {
		out.Signals = []BillingSignal{}
	}
	platform.JSON(w, status, out)
}

// BillingLinkInput sets a tenant's references. Version is the link's
// version, 0 when the tenant has none yet.
type BillingLinkInput struct {
	CustomerRef     string `json:"customerRef"`
	SubscriptionRef string `json:"subscriptionRef"`
	Version         int    `json:"version"`
}

// PutTenantBilling creates or changes a tenant's billing link. Only
// platform staff with tenants.billing set the references (an API key of
// theirs may, for the platform's own automation); a signal never can. The
// link ID is made once and never changes.
func (m *Module) PutTenantBilling(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) || !m.stepUp(w, r, false) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in BillingLinkInput
	if !decodeSmall(w, r, &in) {
		return
	}
	in.CustomerRef, in.SubscriptionRef = strings.TrimSpace(in.CustomerRef), strings.TrimSpace(in.SubscriptionRef)
	if !refPattern.MatchString(in.CustomerRef) || !refPattern.MatchString(in.SubscriptionRef) {
		platform.Error(w, 400, "References are up to 100 letters, digits, dots, colons, underscores and hyphens: an identifier, not a name or an address")
		return
	}
	if in.CustomerRef == "" && in.SubscriptionRef != "" {
		platform.Error(w, 400, "Set the customer reference with the subscription reference")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	before, err := m.linkOf(ctx, tx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Tenant not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the billing link")
		return
	}
	if before.TenantStatus == "archived" {
		platform.Error(w, 409, "This tenant is archived")
		return
	}
	by := platform.CurrentUser(r).Username
	var n int64
	if in.Version == 0 {
		tag, err := tx.Exec(ctx, `INSERT INTO tenant_billing_links(tenant_id,link,customer_ref,subscription_ref,updated_by) VALUES($1,$2,$3,$4,$5) ON CONFLICT(tenant_id) DO NOTHING`,
			int64(id), newLinkID(), in.CustomerRef, in.SubscriptionRef, by)
		if uniqueViolation(err) {
			platform.Error(w, 409, "Another tenant has these references")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not save the billing link")
			return
		}
		n = tag.RowsAffected()
	} else {
		tag, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET customer_ref=$2,subscription_ref=$3,updated_by=$4,updated_at=now(),version=version+1 WHERE tenant_id=$1 AND version=$5`,
			int64(id), in.CustomerRef, in.SubscriptionRef, by, in.Version)
		if uniqueViolation(err) {
			platform.Error(w, 409, "Another tenant has these references")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not save the billing link")
			return
		}
		n = tag.RowsAffected()
	}
	if n != 1 {
		platform.Error(w, 409, "This billing link changed since you opened it; reload and try again")
		return
	}
	// The tenant's Activity says that its link changed, never the references.
	if err := entry(ctx, tx, tenant.Platform, platform.Entry(r, "tenancy.billing.link", id.String(), "success", map[string]any{
		"before": map[string]any{"customerRef": before.CustomerRef, "subscriptionRef": before.SubscriptionRef},
		"after":  map[string]any{"customerRef": in.CustomerRef, "subscriptionRef": in.SubscriptionRef}})); err != nil {
		platform.Error(w, 500, "Could not save the billing link")
		return
	}
	if err := entry(ctx, tx, id, platform.Entry(r, "tenancy.billing.link", id.String(), "success", nil)); err != nil {
		platform.Error(w, 500, "Could not save the billing link")
		return
	}
	if err := tx.Commit(ctx); err != nil {
		platform.Error(w, 500, "Could not save the billing link")
		return
	}
	m.answerTenantBilling(w, r, id, 200)
}

// OverrideInput is a manual override of billing for one tenant.
//
//   - hold: automatic suspension does not apply for Days (1 to 90); a
//     tenant billing suspended is resumed at once.
//   - release: the hold ends now.
//   - current: the tenant is marked paid up (for a payment the outside
//     system does not know of); a tenant billing suspended is resumed.
type OverrideInput struct {
	Action string `json:"action"`
	Days   int    `json:"days"`
	Reason string `json:"reason"`
}

// OverrideBilling applies a manual override at once. Browser session with
// a recent sign-in only: it is a human decision about one customer.
func (m *Module) OverrideBilling(w http.ResponseWriter, r *http.Request) {
	if !m.billingStaff(w, r) || !m.stepUp(w, r, true) {
		return
	}
	id, ok := pathTenant(w, r)
	if !ok {
		return
	}
	var in OverrideInput
	if !decodeSmall(w, r, &in) {
		return
	}
	reason, okText := cleanText(in.Reason, 500)
	if !okText || len(reason) < 5 {
		platform.Error(w, 400, "Give a reason of 5 to 500 characters on one line")
		return
	}
	switch in.Action {
	case "hold":
		if in.Days < 1 || in.Days > 90 {
			platform.Error(w, 400, "Hold for 1 to 90 days")
			return
		}
	case "release", "current":
	default:
		platform.Error(w, 400, "action is hold, release or current")
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Database unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var tenantStatus string
	var suspended bool
	err = tx.QueryRow(ctx, `SELECT t.status,l.billing_suspended FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id WHERE l.tenant_id=$1 AND l.tenant_id<>1 FOR UPDATE OF l`, int64(id)).Scan(&tenantStatus, &suspended)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "This tenant has no billing link")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not apply the override")
		return
	}
	if tenantStatus == "archived" {
		platform.Error(w, 409, "This tenant is archived")
		return
	}
	by := platform.CurrentUser(r).Username
	switch in.Action {
	case "hold":
		// A hold postpones automatic suspension: once it ends, a tenant
		// still overdue is suspended again (acted_for is cleared).
		_, err = tx.Exec(ctx, `UPDATE tenant_billing_links SET hold_until=now()+make_interval(days=>$2),hold_reason=$3,acted_for=NULL,updated_by=$4,updated_at=now(),version=version+1 WHERE tenant_id=$1`, int64(id), in.Days, reason, by)
	case "release":
		_, err = tx.Exec(ctx, `UPDATE tenant_billing_links SET hold_until=NULL,hold_reason='',updated_by=$2,updated_at=now(),version=version+1 WHERE tenant_id=$1`, int64(id), by)
	case "current":
		_, err = tx.Exec(ctx, `UPDATE tenant_billing_links SET status='current',overdue_since=NULL,updated_by=$2,updated_at=now(),version=version+1 WHERE tenant_id=$1`, int64(id), by)
	}
	resumed := false
	if err == nil && in.Action != "release" && suspended {
		resumed, err = billingResume(ctx, tx, id, by)
	}
	details := map[string]any{"action": in.Action, "reason": reason, "resumed": resumed}
	if in.Action == "hold" {
		details["days"] = in.Days
	}
	if err == nil {
		err = both(ctx, tx, id, platform.Entry(r, "tenancy.billing.override", id.String(), "success", details))
	}
	// The billing system hears of a status it did not set (webhooks.go).
	if err == nil && (in.Action == "current" || resumed) {
		err = queueStatus(ctx, tx, id, "override")
	}
	if err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not apply the override")
		return
	}
	if resumed {
		m.refreshDomains(ctx)
	}
	m.deliverSoon(ctx)
	m.answerTenantBilling(w, r, id, 200)
}

// billingResume ends a suspension that billing made: the tenant becomes
// active again only when it is suspended and billing suspended it, so a
// suspension platform staff made for another reason is never lifted by
// billing. It reports whether the tenant was resumed.
func billingResume(ctx context.Context, tx pgx.Tx, id tenant.ID, by string) (bool, error) {
	tag, err := tx.Exec(ctx, `UPDATE tenants SET status='active',status_reason='',status_changed_at=now(),status_changed_by=$2,version=version+1,updated_at=now()
 WHERE id=$1 AND id<>1 AND status='suspended' AND EXISTS(SELECT 1 FROM tenant_billing_links WHERE tenant_id=$1 AND billing_suspended)`, int64(id), by)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET billing_suspended=false WHERE tenant_id=$1`, int64(id)); err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// clearBillingSuspension forgets that billing suspended a tenant once
// platform staff resume it themselves (ResumeTenant): the overdue period
// that led to it is then not acted on again, so a manual resume is an
// override that holds until the tenant next becomes overdue.
func clearBillingSuspension(ctx context.Context, tx pgx.Tx, id tenant.ID) error {
	_, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET billing_suspended=false WHERE tenant_id=$1 AND billing_suspended`, int64(id))
	return err
}

// BillingOnce suspends, once their grace period has passed, the tenants
// that are overdue, when automatic suspension is on. It acts once per
// overdue period (acted_for), so platform staff resuming the tenant, or
// holding it, overrides it until the tenant is next overdue. It also keeps
// 400 days of signals. The active Core runs it with the usage meter.
func (m *Module) BillingOnce(ctx context.Context, now time.Time) error {
	var auto bool
	var grace, brake int
	if err := m.DB.QueryRow(ctx, `SELECT auto_suspend,grace_days,brake_limit FROM tenant_billing_settings`).Scan(&auto, &grace, &brake); err != nil {
		return err
	}
	if auto {
		// Longest overdue first, so the brake holds back the newest.
		rows, err := m.DB.Query(ctx, `SELECT l.tenant_id FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id CROSS JOIN tenant_billing_settings s
 WHERE l.status IN ('overdue','cancelled') AND t.status='active' AND t.id<>1 AND NOT l.billing_suspended AND `+billingDeadline+`<=$1
 AND (l.hold_until IS NULL OR l.hold_until<=$1) AND l.acted_for IS DISTINCT FROM l.overdue_since ORDER BY `+billingDeadline+`,l.tenant_id`, now)
		if err != nil {
			return err
		}
		due, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		var recent int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM tenant_billing_links WHERE auto_suspended_at>$1`, now.Add(-24*time.Hour)).Scan(&recent); err != nil {
			return err
		}
		held := 0
		for i, id := range due {
			if recent >= brake {
				held = len(due) - i
				break
			}
			done, err := m.autoSuspend(ctx, tenant.ID(id), grace, now)
			if err != nil {
				slog.WarnContext(ctx, "Tenancy: an overdue tenant was not suspended this round", "tenant", id, "error", err)
			}
			if done {
				recent++
			}
		}
		if held > 0 {
			m.billingBrake(ctx, held, brake, now)
		}
	}
	if err := m.billingReviews(ctx, now); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `DELETE FROM tenant_billing_signals WHERE id IN (SELECT id FROM tenant_billing_signals WHERE received_at<$1 LIMIT 5000)`, now.AddDate(0, 0, -usageRetention))
	return err
}

// billingReviews reminds platform staff, once for each suspension, of the
// tenants that have been suspended for billing for review_days.
func (m *Module) billingReviews(ctx context.Context, now time.Time) error {
	if m.Notify == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `UPDATE tenant_billing_links x SET review_told=$1 FROM (SELECT l.tenant_id,t.slug,t.name,l.auto_suspended_at AS since FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id CROSS JOIN tenant_billing_settings s
 WHERE `+billingReview+`<=$1 AND (l.review_told IS NULL OR l.review_told<l.auto_suspended_at) ORDER BY 1 LIMIT 100 FOR UPDATE OF l SKIP LOCKED) d WHERE x.tenant_id=d.tenant_id RETURNING d.tenant_id,d.slug,d.name,d.since`, now)
	if err != nil {
		return err
	}
	type due struct {
		ID         int64
		Slug, Name string
		Since      time.Time
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[due])
	if err != nil {
		return err
	}
	for _, d := range all {
		id := strconv.FormatInt(d.ID, 10)
		msg := "Tenant " + d.Name + " (" + d.Slug + ") has been suspended for billing since " + d.Since.UTC().Format(time.DateOnly) +
			". Decide what happens to it: archive it, which starts the time its data is kept, or hold billing. Nothing is archived or deleted by itself."
		if err := m.Notify(ctx, "tenant-billing-review:"+id, "warning", "Decide About an Overdue Tenant", msg, map[string]string{"tenantId": id, "tenant": d.Slug}); err != nil {
			slog.WarnContext(ctx, "Tenancy: platform staff were not reminded of an overdue tenant", "tenant", d.ID, "error", err)
		}
	}
	return nil
}

// autoActor names automatic billing in status and audit records.
const autoActor = "Billing (automatic)"

// autoSuspend suspends one overdue tenant, checking every condition again
// under the link's row lock. It reports whether it suspended the tenant.
func (m *Module) autoSuspend(ctx context.Context, id tenant.ID, grace int, now time.Time) (bool, error) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var since time.Time
	var status string
	err = tx.QueryRow(ctx, `SELECT l.overdue_since,l.status FROM tenant_billing_links l JOIN tenants t ON t.id=l.tenant_id CROSS JOIN tenant_billing_settings s
 WHERE l.tenant_id=$1 AND s.auto_suspend AND l.status IN ('overdue','cancelled') AND t.status='active' AND NOT l.billing_suspended AND `+billingDeadline+`<=$2
 AND (l.hold_until IS NULL OR l.hold_until<=$2) AND l.acted_for IS DISTINCT FROM l.overdue_since FOR UPDATE OF l`, int64(id), now).Scan(&since, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	reason := "Payment overdue since " + since.UTC().Format(time.DateOnly)
	if status == "cancelled" {
		reason = "Subscription cancelled or unpaid since " + since.UTC().Format(time.DateOnly)
	}
	tag, err := tx.Exec(ctx, `UPDATE tenants SET status='suspended',status_reason=$2,status_changed_at=now(),status_changed_by=$3,version=version+1,updated_at=now() WHERE id=$1 AND status='active'`,
		int64(id), reason, autoActor)
	if err != nil || tag.RowsAffected() != 1 {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE tenant_billing_links SET billing_suspended=true,acted_for=overdue_since,auto_suspended_at=$2 WHERE tenant_id=$1`, int64(id), now); err != nil {
		return false, err
	}
	e := platform.AuditEntry{Actor: autoActor, Action: "tenancy.billing.suspend", Resource: id.String(), Outcome: "success",
		Details: map[string]any{"overdueSince": since.UTC().Format(time.RFC3339), "graceDays": grace}}
	if err := both(ctx, tx, id, e); err != nil {
		return false, err
	}
	if err := queueStatus(ctx, tx, id, "automatic"); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	m.deliverSoon(ctx)
	if m.Notify != nil {
		var slug, name string
		_ = m.DB.QueryRow(ctx, `SELECT slug,name FROM tenants WHERE id=$1`, int64(id)).Scan(&slug, &name)
		msg := "Tenant " + name + " (" + slug + ") was suspended automatically: " + reason + ", and the grace period of " + strconv.Itoa(grace) +
			" days has passed. Its members can read but not change anything; its servers keep running. Resume it or hold billing on the Tenants page."
		if err := m.Notify(ctx, "tenant-billing:"+id.String(), "warning", "Tenant Suspended for Billing", msg,
			map[string]string{"tenantId": id.String(), "tenant": slug}); err != nil {
			slog.WarnContext(ctx, "Tenancy: platform staff were not told about a billing suspension", "tenant", int64(id), "error", err)
		}
	}
	return true, nil
}

// billingBrake tells platform staff, at most once a day, that the brake
// held back held overdue tenants this round.
func (m *Module) billingBrake(ctx context.Context, held, brake int, now time.Time) {
	slog.WarnContext(ctx, "Tenancy: automatic suspension reached its daily limit; overdue tenants wait", "held", held, "limit", brake)
	tag, err := m.DB.Exec(ctx, `UPDATE tenant_billing_settings SET brake_at=$1 WHERE brake_at IS NULL OR brake_at<=$2`, now, now.Add(-24*time.Hour))
	if err != nil || tag.RowsAffected() != 1 || m.Notify == nil {
		return
	}
	msg := strconv.Itoa(held) + " overdue tenants were not suspended: automatic suspension stops after " + strconv.Itoa(brake) +
		" tenants in 24 hours, in case the billing system is sending wrong signals. Check the billing system first. Hold or mark current the tenants that are paid up; the others are suspended as the 24 hours pass."
	if err := m.Notify(ctx, "tenant-billing:brake", "critical", "Automatic Suspension Held Back", msg, map[string]string{"held": strconv.Itoa(held)}); err != nil {
		slog.WarnContext(ctx, "Tenancy: platform staff were not told about the billing brake", "error", err)
	}
}

// OwnBilling is a tenant's billing as its Owners, Admins and Billing
// members see it, read-only: its plan's name, whether the platform's
// billing considers it paid up or overdue, and from when it would become
// read-only. Never the references, the link or another tenant's anything.
type OwnBilling struct {
	Plan                string     `json:"plan"`
	Status              string     `json:"status"`
	OverdueSince        *time.Time `json:"overdueSince,omitempty"`
	ReadOnlyFrom        *time.Time `json:"readOnlyFrom,omitempty"`
	SuspendedForBilling bool       `json:"suspendedForBilling"`
	// ReviewAt is when the platform decides about a tenant suspended for
	// billing.
	ReviewAt *time.Time `json:"reviewAt,omitempty"`
}

func (m *Module) GetOwnBilling(w http.ResponseWriter, r *http.Request) {
	a, ok := inTenant(w, r)
	if !ok {
		return
	}
	if !seesUsage(a.Role) {
		platform.Error(w, 403, "Only Tenant Owners, Tenant Admins and Billing members can see billing")
		return
	}
	l, err := m.linkOf(r.Context(), m.DB, a.Tenant)
	if err != nil {
		platform.Error(w, 500, "Could not load billing")
		return
	}
	out := OwnBilling{Plan: l.PlanName, Status: l.Status, SuspendedForBilling: l.BillingSuspended && l.TenantStatus == "suspended", ReviewAt: l.ReviewAt}
	if l.Status == "overdue" || l.Status == "cancelled" {
		out.OverdueSince, out.ReadOnlyFrom = l.OverdueSince, l.SuspendsAt
	}
	platform.JSON(w, 200, out)
}

// decodeSmall decodes a JSON body of at most 16 KB.
func decodeSmall(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	return platform.Decode(w, r, v)
}
