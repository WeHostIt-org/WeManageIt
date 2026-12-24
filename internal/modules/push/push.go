// Package push keeps the browsers people turned push notifications on in,
// and sends to them with the Web Push standard (internal/webpush). There
// is no account with anyone: Core makes its own key pair, and the browser
// vendor's push service only carries sealed messages.
//
// A device registered on the platform is also a contact method (kind
// "webpush", package incidents), so paging rules, preferences, quiet hours
// and digests treat it like any other method. A device registered inside a
// tenant has no contact method: it gets what lands in the person's inbox
// there (inbox.go).
package push

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/tenancy"
	"wemanageit/internal/webpush"
)

const (
	// MaxDevices is how many devices one person has in one tenant.
	MaxDevices = 10
	// staleAfter removes a device its browser has not opened, and nothing
	// has reached, for this long.
	staleAfter = 180 * 24 * time.Hour
	// removedTitle is the inbox entry about a device Core removed.
	removedTitle = "Push Notifications Stopped on a Device"
)

var migrations = []string{
	`CREATE TABLE push_settings(id integer PRIMARY KEY CHECK(id=1), enabled boolean NOT NULL DEFAULT true,
 contact text NOT NULL DEFAULT '', public_key text NOT NULL DEFAULT '', private_key text NOT NULL DEFAULT '',
 keys_at timestamptz, version integer NOT NULL DEFAULT 1);
INSERT INTO push_settings(id) VALUES(1);
CREATE TABLE push_devices(id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 contact_method_id uuid UNIQUE REFERENCES contact_methods(id) ON DELETE CASCADE,
 name text NOT NULL CHECK(length(name) BETWEEN 1 AND 60), subscription text NOT NULL, endpoint_digest text NOT NULL,
 detail boolean NOT NULL DEFAULT false, session_id text NOT NULL DEFAULT '', auth_epoch bigint NOT NULL DEFAULT 0, expires_at timestamptz,
 last_seen_at timestamptz NOT NULL DEFAULT now(), last_sent_at timestamptz, last_result text NOT NULL DEFAULT '',
 tested_at timestamptz, inbox_after bigint NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now());
CREATE INDEX push_devices_user ON push_devices(user_id);
CREATE INDEX push_devices_endpoint ON push_devices(endpoint_digest);`,
}

// Contacts is the incidents module's side of a platform device: its
// contact method.
type Contacts interface {
	AddDevice(ctx context.Context, tx pgx.Tx, userID, deviceID, name string) (string, error)
	RenameDevice(ctx context.Context, tx pgx.Tx, contactID, name string) error
	// RemoveDevice refuses to take away the last method of someone who is
	// on an on-call schedule.
	RemoveDevice(ctx context.Context, tx pgx.Tx, userID, contactID string) error
}

type Module struct {
	DB    *pgxpool.Pool
	Vault *platform.Vault
	// Contacts gives platform devices a contact method.
	Contacts Contacts
	// Client is the outbound client pages use: private addresses are
	// refused unless an administrator allowed the host.
	Client func(ctx context.Context) *http.Client
	// Guard refuses a push service's host on a private, loopback,
	// link-local or metadata address when a browser registers, by the same
	// rules Client applies to every connection.
	Guard func(ctx context.Context, host string) error
	// Base is the public address of the app.
	Base func(ctx context.Context) string
	// Session is the browser session a request came with, "" for an API
	// key: only a browser registers itself.
	Session func(r *http.Request) string
	// Recent asks for a recent sign-in before the keys are replaced.
	Recent func(w http.ResponseWriter, r *http.Request) bool
	Now    func() time.Time

	mu     sync.Mutex
	cached *keys
}

type keys struct {
	pair    webpush.Keys
	enabled bool
	contact string
	version int
}

// New migrates the module's tables and makes the install's key pair on
// the first start.
func New(ctx context.Context, db *pgxpool.Pool, vault *platform.Vault) (*Module, error) {
	m := &Module{DB: db, Vault: vault}
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.push.schema'))`); err != nil {
		return nil, err
	}
	for i, sql := range migrations {
		var applied bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='push' AND version=$1)`, i+1).Scan(&applied); err != nil {
			return nil, err
		}
		if applied {
			continue
		}
		if _, err = tx.Exec(ctx, sql); err != nil {
			return nil, fmt.Errorf("push migration %d: %w", i+1, err)
		}
		if _, err = tx.Exec(ctx, `INSERT INTO module_migrations VALUES('push',$1)`, i+1); err != nil {
			return nil, err
		}
	}
	if err = tenancy.Own(ctx, tx, "push_devices"); err != nil {
		return nil, err
	}
	// One browser is one device of a tenant.
	if _, err = tx.Exec(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS push_devices_browser ON push_devices(tenant_id, endpoint_digest)`); err != nil {
		return nil, err
	}
	var public string
	if err = tx.QueryRow(ctx, `SELECT public_key FROM push_settings WHERE id=1`).Scan(&public); err != nil {
		return nil, err
	}
	if public == "" {
		if err = m.makeKeys(ctx, tx); err != nil {
			return nil, err
		}
	}
	return m, tx.Commit(ctx)
}

// makeKeys stores a new key pair, the private key sealed.
func (m *Module) makeKeys(ctx context.Context, tx pgx.Tx) error {
	pair, err := webpush.NewKeys()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE push_settings SET public_key=$1,private_key=$2,keys_at=now(),version=version+1 WHERE id=1`,
		pair.Public(), m.Vault.SealFor("push.vapid", "1", pair.Private()))
	return err
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) base(ctx context.Context) string {
	if m.Base == nil {
		return ""
	}
	return strings.TrimRight(m.Base(ctx), "/")
}

func (m *Module) tx(ctx context.Context, f func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// keys are the key pair and settings in use, read again when another Core
// or an administrator changed them.
func (m *Module) keys(ctx context.Context) (keys, error) {
	ctx = tenant.AsPlatform(ctx)
	var k keys
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT enabled,contact,private_key,version FROM push_settings WHERE id=1`).Scan(&k.enabled, &k.contact, &sealed, &k.version); err != nil {
		return k, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cached != nil && m.cached.version == k.version {
		return *m.cached, nil
	}
	plain, _, err := m.Vault.OpenFor("push.vapid", "1", sealed)
	if err != nil {
		return k, errors.New("The stored push key cannot be opened")
	}
	if k.pair, err = webpush.ParseKeys(plain); err != nil {
		return k, err
	}
	m.cached = &k
	return k, nil
}

// subject is who a push service may write to about this install's
// messages: the administrator's contact, or the install's own address.
func (m *Module) subject(ctx context.Context, k keys) string {
	if k.contact != "" {
		return "mailto:" + k.contact
	}
	base := m.base(ctx)
	if strings.HasPrefix(base, "https://") {
		return base
	}
	host := "localhost.localdomain"
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return "mailto:webpush@" + host
}

// device is a stored device, ready to send to.
type device struct {
	id, user, contact, name, sealed string
	detail                          bool
	tenant                          int64
}

const deviceSelect = `SELECT d.id::text,d.user_id::text,COALESCE(d.contact_method_id::text,''),d.name,d.subscription,d.detail,d.tenant_id FROM push_devices d JOIN users u ON u.id=d.user_id AND u.status='active' AND (u.expires_at IS NULL OR u.expires_at>now()) AND NOT(` + revoked + `)`

// revoked is a device of someone who was signed out everywhere since it
// registered (each such sign-out raises their auth_epoch), unless its own
// session is still there: a lost phone gets nothing more, even if its
// session had run out before.
const revoked = `d.auth_epoch<>u.auth_epoch AND NOT EXISTS(SELECT 1 FROM sessions s WHERE s.id::text=d.session_id)`

func scanDevice(row pgx.Row) (device, error) {
	var d device
	err := row.Scan(&d.id, &d.user, &d.contact, &d.name, &d.sealed, &d.detail, &d.tenant)
	return d, err
}

// SendTo sends a notification to a person's platform device, for its
// contact method. webpush.ErrGone says the device is no longer there.
func (m *Module) SendTo(ctx context.Context, userID, deviceID string, n alerts.Notification) error {
	ctx = tenant.AsPlatform(ctx)
	d, err := scanDevice(m.DB.QueryRow(ctx, deviceSelect+` WHERE d.id::text=$1 AND d.user_id::text=$2`, deviceID, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return webpush.ErrGone
	}
	if err != nil {
		return err
	}
	return m.send(ctx, d, FromNotification(n, m.base(ctx)))
}

// send delivers one message, notes how it went, and forgets a device
// whose browser is gone.
func (m *Module) send(ctx context.Context, d device, msg Message) error {
	k, err := m.keys(ctx)
	if err != nil {
		return err
	}
	if !k.enabled {
		return errors.New("Push notifications are turned off by an administrator")
	}
	plain, _, err := m.Vault.OpenFor("push.device", d.id, d.sealed)
	if err != nil {
		return errors.New("The stored device cannot be read")
	}
	var sub webpush.Subscription
	if err = json.Unmarshal([]byte(plain), &sub); err != nil {
		return errors.New("The stored device cannot be read")
	}
	client := http.DefaultClient
	if m.Client != nil {
		client = m.Client(ctx)
	}
	err = webpush.Send(ctx, client, k.pair, m.subject(ctx, k), sub, msg.payload(d.detail), msg.options())
	if errors.Is(err, webpush.ErrGone) {
		m.forget(ctx, []device{d}, "Its browser no longer accepts push notifications from here.")
		return err
	}
	result := "sent"
	if err != nil {
		result = clip(err.Error(), 200)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE push_devices SET last_result=$2,last_sent_at=CASE WHEN $2='sent' THEN now() ELSE last_sent_at END WHERE id::text=$1`, d.id, result)
	return err
}

// forget removes devices without asking, and tells each person in the
// inbox where the device was.
func (m *Module) forget(ctx context.Context, list []device, why string) {
	ctx = tenant.AsPlatform(context.WithoutCancel(ctx))
	for _, d := range list {
		err := m.tx(ctx, func(tx pgx.Tx) error {
			tag, err := m.drop(ctx, tx, d)
			if err != nil || !tag {
				return err
			}
			if why != "" {
				if _, err = tx.Exec(ctx, `INSERT INTO user_notifications(user_id,event_id,event,title,body,link,severity,context,tenant_id) VALUES($1::uuid,0,'event',$2,$3,'','warning','Push Notifications',$4)`,
					d.user, removedTitle, d.name+": "+why+" Turn them on again on that device to keep getting them.", d.tenant); err != nil {
					return err
				}
			}
			return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: "system", Action: "push.device.removed", Resource: d.id, Outcome: "success", Details: map[string]any{"userId": d.user, "device": d.name}})
		})
		if err != nil {
			slog.WarnContext(ctx, "Push: a device was not removed", "error", err)
		}
	}
}

// drop deletes a device and its contact method.
func (m *Module) drop(ctx context.Context, tx pgx.Tx, d device) (bool, error) {
	tag, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE id::text=$1`, d.id)
	if err == nil && d.contact != "" {
		_, err = tx.Exec(ctx, `DELETE FROM contact_methods WHERE id::text=$1 AND kind='webpush'`, d.contact)
	}
	return tag.RowsAffected() > 0, err
}

func (m *Module) devices(ctx context.Context, where string, args ...any) ([]device, error) {
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.user_id::text,COALESCE(d.contact_method_id::text,''),d.name,d.subscription,d.detail,d.tenant_id FROM push_devices d WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (device, error) { return scanDevice(row) })
}

// SessionsEnded removes the devices registered in sessions someone signed
// out of or revoked, in every tenant.
func (m *Module) SessionsEnded(ctx context.Context, sessions []string) {
	ctx = tenant.AsPlatform(context.WithoutCancel(ctx))
	list, err := m.devices(ctx, `d.session_id=ANY($1) AND d.session_id<>''`, sessions)
	if err != nil {
		slog.WarnContext(ctx, "Push: devices of an ended session were not read", "error", err)
		return
	}
	m.forget(ctx, list, "")
}

// Prune forgets devices that expired, went unused for half a year, belong
// to people who are no longer active, or are in a tenant their person
// left.
func (m *Module) Prune(ctx context.Context) error {
	ctx = tenant.AsPlatform(ctx)
	now := m.now()
	for _, x := range []struct {
		where, why string
		args       []any
	}{
		{`d.expires_at IS NOT NULL AND d.expires_at<=$1`, "Its browser's permission ran out.", []any{now}},
		{`GREATEST(d.last_seen_at,COALESCE(d.last_sent_at,d.last_seen_at))<$1`, "It was not used for 180 days.", []any{now.Add(-staleAfter)}},
		{`NOT EXISTS(SELECT 1 FROM users u WHERE u.id=d.user_id AND u.status='active')`, "", nil},
		{`EXISTS(SELECT 1 FROM users u WHERE u.id=d.user_id AND ` + revoked + `)`, "", nil},
		{`d.tenant_id<>1 AND NOT EXISTS(SELECT 1 FROM tenant_members x WHERE x.user_id=d.user_id AND x.tenant_id=d.tenant_id AND x.removed_at IS NULL)`, "", nil},
	} {
		list, err := m.devices(ctx, x.where+` LIMIT 500`, x.args...)
		if err != nil {
			return err
		}
		m.forget(ctx, list, x.why)
	}
	return nil
}

// Run sends tenants' inbox entries to their devices, and prunes.
func (m *Module) Run(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			err = m.Prune(ctx)
		case <-tick.C:
			err = m.Inbox(ctx)
		}
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Push: the background work failed", "error", err)
		}
	}
}

// digest names a browser's endpoint without giving it away: a browser
// finds itself in the list of devices by it.
func digest(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))
	return hex.EncodeToString(sum[:])
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
