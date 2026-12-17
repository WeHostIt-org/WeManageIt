package remote

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RecordingSettings are Remote Access's recording rules
// (docs/REMOTE-ACCESS.md, "Recording").
type RecordingSettings struct {
	// Mode is off, on (record; a session goes on if its recording
	// fails) or required (a session that cannot be recorded is refused or
	// ends).
	Mode string `json:"mode"`
	// AllTerminals applies Mode to every terminal, not only to sessions
	// opened from Remote Access.
	AllTerminals bool `json:"allTerminals"`
	// RecordInput stores typed input too. Off by default: typed input can
	// hold passwords.
	RecordInput   bool       `json:"recordInput"`
	RetentionDays int        `json:"retentionDays"`
	MaxSizeMB     int        `json:"maxSizeMb"`
	MaxHours      int        `json:"maxHours"`
	StorageGB     int        `json:"storageGb"`
	UpdatedBy     string     `json:"updatedBy"`
	UpdatedAt     *time.Time `json:"updatedAt"`
}

// defaultRecording is the settings before an administrator saves any.
var defaultRecording = RecordingSettings{Mode: "off", RetentionDays: 90, MaxSizeMB: 64, MaxHours: 12, StorageGB: 20}

func (s *RecordingSettings) check() error {
	switch {
	case s.Mode != "off" && s.Mode != "on" && s.Mode != "required":
		return errors.New("Choose Off, On or Required")
	case s.RetentionDays < 1 || s.RetentionDays > 3650:
		return errors.New("Keep recordings for 1 to 3650 days")
	case s.MaxSizeMB < 1 || s.MaxSizeMB > 1024:
		return errors.New("Allow 1 to 1024 MB per recording")
	case s.MaxHours < 1 || s.MaxHours > 72:
		return errors.New("Allow 1 to 72 hours per recording")
	case s.StorageGB < 1 || s.StorageGB > 4096:
		return errors.New("Allow 1 to 4096 GB of recordings in all")
	}
	return nil
}

func (m *Module) recordingSettings(ctx context.Context) (RecordingSettings, error) {
	s := defaultRecording
	var at time.Time
	err := m.DB.QueryRow(ctx, `SELECT mode,all_terminals,record_input,retention_days,max_size_mb,max_hours,storage_gb,updated_by,updated_at
 FROM remote_recording_settings WHERE tenant_id=$1`, int64(tenant.Of(ctx))).Scan(&s.Mode, &s.AllTerminals, &s.RecordInput, &s.RetentionDays, &s.MaxSizeMB, &s.MaxHours, &s.StorageGB, &s.UpdatedBy, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err == nil {
		s.UpdatedAt = &at
	}
	return s, err
}

func (m *Module) readRecordingSettings(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators manage recording settings")
		return
	}
	s, err := m.recordingSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the recording settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveRecordingSettings(w http.ResponseWriter, r *http.Request) {
	if !realAdmin(r) {
		platform.Error(w, 403, "Only administrators manage recording settings")
		return
	}
	var in RecordingSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	before, err := m.recordingSettings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the recording settings")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the recording settings")
		return
	}
	defer tx.Rollback(ctx)
	now := m.now()
	in.UpdatedBy, in.UpdatedAt = platform.CurrentUser(r).Username, &now
	if _, err = tx.Exec(ctx, `INSERT INTO remote_recording_settings(mode,all_terminals,record_input,retention_days,max_size_mb,max_hours,storage_gb,updated_by,updated_at,tenant_id)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(tenant_id) DO UPDATE SET mode=EXCLUDED.mode,all_terminals=EXCLUDED.all_terminals,
 record_input=EXCLUDED.record_input,retention_days=EXCLUDED.retention_days,max_size_mb=EXCLUDED.max_size_mb,max_hours=EXCLUDED.max_hours,
 storage_gb=EXCLUDED.storage_gb,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at`,
		in.Mode, in.AllTerminals, in.RecordInput, in.RetentionDays, in.MaxSizeMB, in.MaxHours, in.StorageGB, in.UpdatedBy, now, int64(tenant.Of(ctx))); err != nil {
		platform.Error(w, 500, "Could not save the recording settings")
		return
	}
	before.UpdatedAt, before.UpdatedBy = nil, ""
	after := in
	after.UpdatedAt, after.UpdatedBy = nil, ""
	if err = platform.AuditTx(ctx, tx, r, "remote.recording.settings", "remote-recording-settings", "success", before, after); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the recording settings")
		return
	}
	// Open sessions follow the new rules at once.
	m.applyRules(context.WithoutCancel(r.Context()))
	platform.JSON(w, 200, in)
}

// realAdmin is an administrator by their own role, not one a permission
// raised for this request.
func realAdmin(r *http.Request) bool { return person(r).Role == "admin" }
