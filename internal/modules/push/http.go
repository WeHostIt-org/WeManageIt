package push

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/webpush"
)

// Everything a browser gives is a secret: whoever has it can be sent to.
var _ = platform.AuditSecrets("POST /api/me/push/devices", "endpoint", "keys.*")

// Register adds the module's routes. The /api/me ones are everyone's own
// and are open inside tenants (internal/tenancy/open.go).
func (m *Module) Register(private *http.ServeMux) {
	private.HandleFunc("GET /api/me/push", m.mine)
	private.HandleFunc("POST /api/me/push/devices", m.add)
	private.HandleFunc("PATCH /api/me/push/devices/{id}", m.change)
	private.HandleFunc("DELETE /api/me/push/devices/{id}", m.remove)
	private.HandleFunc("POST /api/me/push/devices/{id}/test", m.test)
	private.HandleFunc("GET /api/web-push/settings", m.getSettings)
	private.HandleFunc("PUT /api/web-push/settings", m.putSettings)
	private.HandleFunc("POST /api/web-push/settings/keys", m.replaceKeys)
}

// State is what a browser needs to turn push notifications on, and the
// person's devices.
type State struct {
	Enabled bool `json:"enabled"`
	// PublicKey is the application server key to subscribe with.
	PublicKey  string   `json:"publicKey"`
	Devices    []Device `json:"devices"`
	MaxDevices int      `json:"maxDevices"`
}

// Device is one browser push notifications are on in.
type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Fingerprint is the SHA-256 of the browser's push address, which a
	// browser compares with its own to find itself.
	Fingerprint string `json:"fingerprint"`
	// Detail shows titles and text on the device; off, it says only what
	// kind of notification waits.
	Detail bool `json:"detail"`
	// ContactMethodID is the contact method paging rules and preferences
	// use; empty inside a tenant.
	ContactMethodID string     `json:"contactMethodId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	LastSeenAt      time.Time  `json:"lastSeenAt"`
	LastSentAt      *time.Time `json:"lastSentAt"`
	LastResult      string     `json:"lastResult"`
	ExpiresAt       *time.Time `json:"expiresAt"`
}

const publicColumns = `id::text,name,endpoint_digest,detail,COALESCE(contact_method_id::text,''),created_at,last_seen_at,last_sent_at,last_result,expires_at`

func scanPublic(row pgx.Row) (Device, error) {
	var d Device
	err := row.Scan(&d.ID, &d.Name, &d.Fingerprint, &d.Detail, &d.ContactMethodID, &d.CreatedAt, &d.LastSeenAt, &d.LastSentAt, &d.LastResult, &d.ExpiresAt)
	return d, err
}

// here is the tenant a request acts in: every query names it, besides the
// database's own policies.
func here(r *http.Request) int64 { return int64(tenant.Of(r.Context())) }

// record audits a change once it is made. The audit trail is the
// platform's, whichever tenant the request acts in.
func (m *Module) record(r *http.Request, action, id string, before, after any) {
	ctx := tenant.AsPlatform(context.WithoutCancel(r.Context()))
	details := map[string]any{"tenant": tenant.Of(r.Context()).String()}
	if before != nil {
		details["before"] = before
	}
	if after != nil {
		details["after"] = after
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, action, id, "success", details)); err != nil {
		slog.ErrorContext(ctx, "Push: a change was not audited", "action", action, "error", err)
	}
}

func mustJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (m *Module) mine(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := State{Devices: []Device{}, MaxDevices: MaxDevices}
	if err := m.DB.QueryRow(ctx, `SELECT enabled,public_key FROM push_settings WHERE id=1`).Scan(&out.Enabled, &out.PublicKey); err != nil {
		platform.Error(w, 500, "Could not load your devices")
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT `+publicColumns+` FROM push_devices WHERE user_id::text=$1 AND tenant_id=$2 ORDER BY created_at,id`, platform.CurrentUser(r).ID, here(r))
	if err != nil {
		platform.Error(w, 500, "Could not load your devices")
		return
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanPublic(rows)
		if err != nil {
			platform.Error(w, 500, "Could not load your devices")
			return
		}
		out.Devices = append(out.Devices, d)
	}
	platform.JSON(w, 200, out)
}

// DeviceInput is a browser's subscription, as PushSubscription.toJSON
// gives it, with a name and whether to show details. Name and Detail are
// kept as they were when a browser registers itself again without them.
type DeviceInput struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
	// ExpirationTime is in milliseconds since 1970, or null.
	ExpirationTime *int64 `json:"expirationTime"`
	Name           string `json:"name"`
	Detail         *bool  `json:"detail"`
}

type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

func fail(w http.ResponseWriter, err error, message string) {
	var he httpError
	if errors.As(err, &he) {
		platform.Error(w, he.status, he.message)
		return
	}
	// A module's own refusal carries its status.
	var other interface{ Status() int }
	if errors.As(err, &other) {
		platform.Error(w, other.Status(), err.Error())
		return
	}
	platform.Error(w, 500, message)
}

// add registers the browser the request came from, or refreshes it: the
// app does so on every start, so a renewed subscription is never lost.
func (m *Module) add(w http.ResponseWriter, r *http.Request) {
	var in DeviceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	session := ""
	if m.Session != nil {
		session = m.Session(r)
	}
	if session == "" {
		platform.Error(w, 403, "Turn push notifications on in the browser that is to get them, signed in there")
		return
	}
	sub := webpush.Subscription{Endpoint: in.Endpoint, P256dh: in.Keys.P256dh, Auth: in.Keys.Auth}
	if err := sub.Validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) > 60 {
		platform.Error(w, 400, "A device's name is up to 60 characters")
		return
	}
	ctx := r.Context()
	u, home := platform.CurrentUser(r), here(r)
	k, err := m.keys(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not turn push notifications on")
		return
	}
	if !k.enabled {
		platform.Error(w, 409, "Push notifications are turned off by an administrator")
		return
	}
	if m.Guard != nil {
		if err := m.Guard(tenant.AsPlatform(ctx), sub.Host()); err != nil {
			platform.Error(w, 400, "The browser's push service cannot be used: "+err.Error())
			return
		}
	}
	var expires *time.Time
	if in.ExpirationTime != nil && *in.ExpirationTime > 0 {
		at := time.UnixMilli(*in.ExpirationTime)
		expires = &at
	}
	sum := digest(in.Endpoint)
	// A browser that someone else used before is theirs no longer,
	// wherever they registered it: the next person must not get their
	// messages. Both belong to the platform, not to this tenant.
	wide := tenant.AsPlatform(ctx)
	earlier, err := m.devices(wide, `d.endpoint_digest=$1 AND d.user_id::text<>$2`, sum, u.ID)
	if err != nil {
		platform.Error(w, 500, "Could not turn push notifications on")
		return
	}
	m.forget(wide, earlier, "")
	// A new device starts with what comes next, not with the backlog.
	var after, epoch int64
	if err = m.DB.QueryRow(wide, `SELECT COALESCE((SELECT max(id) FROM user_notifications WHERE user_id::text=$1 AND tenant_id=$2),0),(SELECT auth_epoch FROM users WHERE id::text=$1)`, u.ID, home).Scan(&after, &epoch); err != nil {
		platform.Error(w, 500, "Could not turn push notifications on")
		return
	}
	id, created := "", false
	err = m.tx(ctx, func(tx pgx.Tx) error {
		// One registration at a time per person, so the limit holds.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.push:' || $1))`, u.ID); err != nil {
			return err
		}
		var contact, name string
		err := tx.QueryRow(ctx, `SELECT id::text,COALESCE(contact_method_id::text,''),name FROM push_devices WHERE endpoint_digest=$1 AND user_id::text=$2 AND tenant_id=$3`, sum, u.ID, home).Scan(&id, &contact, &name)
		if err == nil {
			if in.Name == "" {
				in.Name = name
			}
			_, err = tx.Exec(ctx, `UPDATE push_devices SET name=$2,subscription=$3,session_id=$4,expires_at=$5,detail=COALESCE($6,detail),auth_epoch=$7,last_seen_at=now() WHERE id::text=$1`,
				id, in.Name, m.seal(id, sub), session, expires, in.Detail, epoch)
			if err == nil && contact != "" && m.Contacts != nil && in.Name != name {
				err = m.Contacts.RenameDevice(ctx, tx, contact, in.Name)
			}
			return err
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var n int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM push_devices WHERE user_id::text=$1 AND tenant_id=$2`, u.ID, home).Scan(&n); err != nil {
			return err
		}
		if n >= MaxDevices {
			return httpError{409, "You have push notifications on 10 devices; remove one first"}
		}
		if in.Name == "" {
			in.Name = "Browser"
		}
		id, created = platform.ID(), true
		var method any
		if home == int64(tenant.Platform) && m.Contacts != nil {
			contact, err := m.Contacts.AddDevice(ctx, tx, u.ID, id, in.Name)
			if err != nil {
				return err
			}
			method = contact
		}
		_, err = tx.Exec(ctx, `INSERT INTO push_devices(id,user_id,contact_method_id,name,subscription,endpoint_digest,detail,session_id,expires_at,inbox_after,tenant_id,auth_epoch)
 VALUES($1,$2,$3,$4,$5,$6,COALESCE($7,false),$8,$9,$10,$11,$12)`,
			id, u.ID, method, in.Name, m.seal(id, sub), sum, in.Detail, session, expires, after, home, epoch)
		return err
	})
	if err != nil {
		fail(w, err, "Could not turn push notifications on")
		return
	}
	d, err := scanPublic(m.DB.QueryRow(ctx, `SELECT `+publicColumns+` FROM push_devices WHERE id::text=$1`, id))
	if err != nil {
		platform.Error(w, 500, "Could not read the device")
		return
	}
	status := 200
	if created {
		status = 201
		m.record(r, "push.device.add", id, nil, map[string]any{"name": d.Name, "detail": d.Detail})
	}
	platform.JSON(w, status, d)
}

func (m *Module) seal(id string, s webpush.Subscription) string {
	return m.Vault.SealFor("push.device", id, mustJSON(s))
}

// own reads one of the caller's devices in this tenant.
func (m *Module) own(w http.ResponseWriter, r *http.Request) (device, bool) {
	list, err := m.devices(r.Context(), `d.id::text=$1 AND d.user_id::text=$2 AND d.tenant_id=$3`, r.PathValue("id"), platform.CurrentUser(r).ID, here(r))
	if err != nil {
		platform.Error(w, 500, "Could not read the device")
		return device{}, false
	}
	if len(list) == 0 {
		platform.Error(w, 404, "Device not found")
		return device{}, false
	}
	return list[0], true
}

// DevicePatch changes a device's name or whether it shows details.
type DevicePatch struct {
	Name   *string `json:"name"`
	Detail *bool   `json:"detail"`
}

func (m *Module) change(w http.ResponseWriter, r *http.Request) {
	d, ok := m.own(w, r)
	if !ok {
		return
	}
	var in DevicePatch
	if !platform.Decode(w, r, &in) {
		return
	}
	name, detail := d.name, d.detail
	if in.Name != nil {
		name = strings.TrimSpace(*in.Name)
		if name == "" || len([]rune(name)) > 60 {
			platform.Error(w, 400, "A device's name is 1–60 characters")
			return
		}
	}
	if in.Detail != nil {
		detail = *in.Detail
	}
	ctx := r.Context()
	var out Device
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var err error
		if out, err = scanPublic(tx.QueryRow(ctx, `UPDATE push_devices SET name=$2,detail=$3 WHERE id::text=$1 RETURNING `+publicColumns, d.id, name, detail)); err != nil {
			return err
		}
		if d.contact != "" && m.Contacts != nil && name != d.name {
			return m.Contacts.RenameDevice(ctx, tx, d.contact, name)
		}
		return nil
	})
	if err != nil {
		fail(w, err, "Could not change the device")
		return
	}
	m.record(r, "push.device.update", d.id, map[string]any{"name": d.name, "detail": d.detail}, map[string]any{"name": name, "detail": detail})
	platform.JSON(w, 200, out)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	d, ok := m.own(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if d.contact != "" && m.Contacts != nil {
			if err := m.Contacts.RemoveDevice(ctx, tx, d.user, d.contact); err != nil {
				return err
			}
		}
		// The device went with its contact method; a tenant's has none.
		_, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE id::text=$1`, d.id)
		return err
	})
	if err != nil {
		fail(w, err, "Could not remove the device")
		return
	}
	m.record(r, "push.device.remove", d.id, map[string]any{"name": d.name}, nil)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// TestResult is how a test notification went.
type TestResult struct {
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// Removed says the browser no longer accepts messages, so the device
	// was taken off the list.
	Removed bool `json:"removed"`
}

func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	d, ok := m.own(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tag, err := m.DB.Exec(ctx, `UPDATE push_devices SET tested_at=now() WHERE id::text=$1 AND (tested_at IS NULL OR tested_at<now()-interval '10 seconds')`, d.id)
	if err != nil {
		platform.Error(w, 500, "Could not send a test")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 429, "Wait 10 seconds between tests")
		return
	}
	// Sending reads the private key and forgets a dead device: the
	// platform's work, not the tenant's.
	err = m.send(tenant.AsPlatform(ctx), d, FromNotification(alerts.Notification{Event: "test"}, m.base(ctx)))
	out := TestResult{OK: err == nil, Message: "Sent", Removed: errors.Is(err, webpush.ErrGone)}
	if err != nil {
		out.Message = clip(err.Error(), 200)
	}
	m.record(r, "push.device.test", d.id, nil, map[string]any{"ok": out.OK})
	platform.JSON(w, 200, out)
}

// Settings are the install's push settings. The private key is never
// shown.
type Settings struct {
	Enabled bool `json:"enabled"`
	// Contact is an email address push services may write to about this
	// install; empty uses the install's own address.
	Contact   string     `json:"contact"`
	PublicKey string     `json:"publicKey"`
	KeysAt    *time.Time `json:"keysAt"`
	Devices   int        `json:"devices"`
	Version   int        `json:"version"`
}

func (m *Module) settings(r *http.Request) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(r.Context(), `SELECT enabled,contact,public_key,keys_at,version,(SELECT count(*) FROM push_devices) FROM push_settings WHERE id=1`).
		Scan(&s.Enabled, &s.Contact, &s.PublicKey, &s.KeysAt, &s.Version, &s.Devices)
	return s, err
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the push settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Contact = strings.TrimSpace(in.Contact)
	if in.Contact != "" {
		if a, err := mail.ParseAddress(in.Contact); err != nil || a.Address != in.Contact || len(in.Contact) > 200 {
			platform.Error(w, 400, "The contact is one email address, or empty")
			return
		}
	}
	before, err := m.settings(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the push settings")
		return
	}
	ctx := r.Context()
	err = m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE push_settings SET enabled=$1,contact=$2,version=version+1 WHERE id=1 AND version=$3`, in.Enabled, in.Contact, in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpError{409, "The settings changed since you loaded them"}
		}
		return platform.AuditTx(ctx, tx, r, "push.settings", "", "success", map[string]any{"enabled": before.Enabled, "contact": before.Contact}, map[string]any{"enabled": in.Enabled, "contact": in.Contact})
	})
	if err != nil {
		fail(w, err, "Could not save the push settings")
		return
	}
	m.getSettings(w, r)
}

// replaceKeys makes a new key pair. Browsers are tied to the key they
// subscribed with, so every device is forgotten and each person turns push
// notifications on again.
func (m *Module) replaceKeys(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || (m.Recent != nil && !m.Recent(w, r)) {
		return
	}
	ctx := r.Context()
	list, err := m.devices(ctx, `true`)
	if err != nil {
		platform.Error(w, 500, "Could not replace the push keys")
		return
	}
	err = m.tx(ctx, func(tx pgx.Tx) error {
		if err := m.makeKeys(ctx, tx); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "push.keys.replace", "", "success", nil, map[string]any{"devices": len(list)})
	})
	if err != nil {
		platform.Error(w, 500, "Could not replace the push keys")
		return
	}
	m.forget(ctx, list, "An administrator replaced this install's push keys.")
	m.getSettings(w, r)
}
