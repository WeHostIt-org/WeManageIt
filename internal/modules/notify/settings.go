package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Settings are the workspace's own settings (docs/NOTIFICATIONS.md#settings):
// how long events, sent messages and delivery records are kept, the window
// new Digest steps start with, when daily digests go out, the request limit
// new sources start with, and the name external subscribers see.
type Settings struct {
	// EventDays keeps events, their route runs and traces (7–90).
	EventDays int `json:"eventDays"`
	// MessageDays keeps each delivery's rendered message (1–30).
	MessageDays int `json:"messageDays"`
	// DeliveryDays keeps the records of deliveries to events' Channels and
	// subscribers (30–365). Deliveries of alerts' direct rules go with
	// their alert, as before.
	DeliveryDays int `json:"deliveryDays"`
	// DigestSeconds is the window a newly added Digest step has.
	DigestSeconds int `json:"digestSeconds"`
	// DailyDigestAt is when daily digests go out, "HH:MM" in each
	// subscriber's own time zone.
	DailyDigestAt string `json:"dailyDigestAt"`
	// SourceRatePerMin is the request limit a newly added source has.
	SourceRatePerMin int `json:"sourceRatePerMin"`
	// SenderName is the name external subscribers see: their email's From
	// name and the Unsubscribe page. Empty is "WeManageIt".
	SenderName string     `json:"senderName"`
	Version    int        `json:"version"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy  string     `json:"updatedBy,omitempty"`
}

// DefaultSettings are the settings before anyone changes them.
func DefaultSettings() Settings {
	return Settings{EventDays: 30, MessageDays: 7, DeliveryDays: 90, DigestSeconds: 3600, DailyDigestAt: "08:00", SourceRatePerMin: 60}
}

// digestWindows are the windows a Digest step may have, in seconds.
var digestWindows = []int{300, 900, 1800, 3600, 14400, 43200, 86400}

// schemaSettings (version 7) holds the settings, one row.
const schemaSettings = `CREATE TABLE notify_settings(id boolean PRIMARY KEY DEFAULT true CHECK(id),data jsonb NOT NULL,
 version integer NOT NULL DEFAULT 1,updated_at timestamptz NOT NULL DEFAULT now(),updated_by text NOT NULL DEFAULT '');
INSERT INTO module_migrations VALUES('notify',7);`

func (m *Module) registerSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notify/settings", m.getSettings)
	mux.HandleFunc("PUT /api/notify/settings", m.putSettings)
}

// Settings reads the settings, with defaults for anything unset.
func (m *Module) Settings(ctx context.Context) Settings {
	s := DefaultSettings()
	if m == nil || m.DB == nil {
		return s
	}
	var raw []byte
	var at time.Time
	var by string
	var version int
	err := m.DB.QueryRow(ctx, `SELECT data,version,updated_at,updated_by FROM notify_settings`).Scan(&raw, &version, &at, &by)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(raw, &s)
	s.Version, s.UpdatedAt, s.UpdatedBy = version, &at, by
	if checkSettings(&s) != nil {
		d := DefaultSettings()
		d.Version, d.UpdatedAt, d.UpdatedBy = s.Version, s.UpdatedAt, s.UpdatedBy
		return d
	}
	return s
}

func checkSettings(s *Settings) error {
	s.SenderName = strings.TrimSpace(s.SenderName)
	switch {
	case s.EventDays < 7 || s.EventDays > 90:
		return inputError("Keep events for 7 to 90 days")
	case s.MessageDays < 1 || s.MessageDays > 30:
		return inputError("Keep sent messages for 1 to 30 days")
	case s.DeliveryDays < 30 || s.DeliveryDays > 365:
		return inputError("Keep delivery records for 30 to 365 days")
	case !containsInt(digestWindows, s.DigestSeconds):
		return inputError("The digest window must be 5 minutes, 15 minutes, 30 minutes, 1, 4, 12 or 24 hours")
	case s.SourceRatePerMin < 1 || s.SourceRatePerMin > 6000:
		return inputError("New sources accept 1 to 6000 requests a minute")
	case len(s.SenderName) > 80 || strings.ContainsAny(s.SenderName, "\r\n<>\"@"):
		return inputError("The sender name is up to 80 characters, without quotes, angle brackets or @")
	}
	if _, err := time.Parse("15:04", s.DailyDigestAt); err != nil || len(s.DailyDigestAt) != 5 {
		return inputError("Daily digests go out at a time such as 08:00")
	}
	return nil
}

func containsInt(list []int, v int) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// senderName is the name external subscribers see.
func (m *Module) senderName(ctx context.Context) string {
	if n := m.Settings(ctx).SenderName; n != "" {
		return n
	}
	return "WeManageIt"
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !allowed(w, r) {
		return
	}
	platform.JSON(w, 200, m.Settings(r.Context()))
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !manager(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := checkSettings(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	data, _ := json.Marshal(Settings{EventDays: in.EventDays, MessageDays: in.MessageDays, DeliveryDays: in.DeliveryDays, DigestSeconds: in.DigestSeconds,
		DailyDigestAt: in.DailyDigestAt, SourceRatePerMin: in.SourceRatePerMin, SenderName: in.SenderName})
	user := platform.CurrentUser(r)
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var tag interface{ RowsAffected() int64 }
		var err error
		if in.Version == 0 {
			tag, err = tx.Exec(ctx, `INSERT INTO notify_settings(data,updated_by) VALUES($1,$2) ON CONFLICT DO NOTHING`, data, user.Username)
		} else {
			tag, err = tx.Exec(ctx, `UPDATE notify_settings SET data=$1,updated_by=$2,updated_at=now(),version=version+1 WHERE version=$3`, data, user.Username, in.Version)
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errConflict
		}
		return platform.AuditTx(ctx, tx, r, "notify.settings.update", "", "success", nil, nil)
	})
	if errors.Is(err, errConflict) {
		platform.Error(w, 409, "Someone else changed the settings. Reload to see their changes.")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	platform.JSON(w, 200, m.Settings(ctx))
}
