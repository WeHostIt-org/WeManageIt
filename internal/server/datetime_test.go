package server

import (
	"encoding/json"
	"testing"
	"time"

	"wemanageit/internal/datetime"
)

// TestDateTimePreferences saves a person's own date and time choice and
// the instance default, and writes a time for them as Core's emails and
// reports do: their choice over the default, field by field.
func TestDateTimePreferences(t *testing.T) {
	f := newIncidentFixture(t)
	db := f.app.Audit.DB
	type both struct{ Own, Instance datetime.Prefs }
	var got both
	json.Unmarshal(f.call(f.viewer, "GET", "/api/me/datetime", nil, 200), &got)
	if got.Own != datetime.Auto || got.Instance != datetime.Auto {
		t.Fatalf("before %+v", got)
	}
	f.call(f.viewer, "PUT", "/api/me/datetime", map[string]string{"timeZone": "Mars/Olympus"}, 400)
	f.call(f.viewer, "PUT", "/api/me/datetime", map[string]string{"dateFormat": "yy"}, 400)
	json.Unmarshal(f.call(f.viewer, "PUT", "/api/me/datetime", map[string]string{"timeZone": "Europe/Berlin", "dateFormat": "dmy"}, 200), &got)
	if got.Own != (datetime.Prefs{TimeZone: "Europe/Berlin", DateFormat: "dmy", Clock: "auto", WeekStart: "auto"}) {
		t.Fatalf("own %+v", got.Own)
	}
	// Only administrators set the default.
	f.call(f.viewer, "PUT", "/api/settings/datetime", map[string]string{"clock": "12"}, 403)
	f.call(f.operator, "PUT", "/api/settings/datetime", map[string]string{"clock": "12"}, 403)
	f.call(f.admin, "PUT", "/api/settings/datetime", map[string]string{"clock": "13"}, 400)
	var instance datetime.Prefs
	f.call(f.admin, "PUT", "/api/settings/datetime", map[string]string{"dateFormat": "ymd", "clock": "12", "weekStart": "sunday"}, 200)
	json.Unmarshal(f.call(f.viewer, "GET", "/api/settings/datetime", nil, 200), &instance)
	if instance != (datetime.Prefs{TimeZone: "auto", DateFormat: "ymd", Clock: "12", WeekStart: "sunday"}) {
		t.Fatalf("instance %+v", instance)
	}
	json.Unmarshal(f.call(f.viewer, "GET", "/api/me/datetime", nil, 200), &got)
	if got.Own.DateFormat != "dmy" || got.Instance.Clock != "12" {
		t.Fatalf("after %+v", got)
	}
	// Another person's choice is their own.
	json.Unmarshal(f.call(f.operator, "GET", "/api/me/datetime", nil, 200), &got)
	if got.Own != datetime.Auto {
		t.Fatalf("operator %+v", got)
	}
	// The change to the default is audited.
	var audited int
	db.QueryRow(f.ctx, `SELECT count(*) FROM audit WHERE action='settings.datetime'`).Scan(&audited)
	if audited != 1 {
		t.Fatalf("audited %d", audited)
	}

	// What Core writes for the viewer: Berlin and day/month/year from
	// their own choice, the 12-hour clock from the default.
	at := time.Date(2026, 12, 8, 14, 5, 0, 0, time.UTC)
	if s := datetime.ForUser(f.ctx, db, f.ids["inc-viewer"]).Format(at); s != "08/12/2026 3:05 PM CET" {
		t.Fatalf("for the viewer %q", s)
	}
	// Someone without a choice gets the default; UTC where it says auto.
	if s := datetime.ForUser(f.ctx, db, f.ids["inc-operator"]).Format(at); s != "2026-12-08 2:05 PM UTC" {
		t.Fatalf("for the operator %q", s)
	}
}
