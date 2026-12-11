package secanalytics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Retention (phase SA6): how long Security analytics keeps each kind of
// data it makes, for administrators. Detection hits, file changes and
// closed secret findings follow the firewall event store's retention unless
// a period of their own is set; assessment score history and sent reports
// have their own periods. Open hits and open secret findings are never
// removed, and Cases keep their own setting (Case settings). Addresses are
// truncated after the full-address period whatever is chosen here.

// RetentionSettings are the periods, in days. 0 for the first three means
// "as long as security events are kept".
type RetentionSettings struct {
	// DetectionDays keeps closed detection hits (0, or 7-730).
	DetectionDays int `json:"detectionDays"`
	// FileChangeDays keeps file integrity changes (0, or 7-730).
	FileChangeDays int `json:"fileChangeDays"`
	// SecretFindingDays keeps resolved and false-positive secret findings
	// (0, or 7-730).
	SecretFindingDays int `json:"secretFindingDays"`
	// AssessmentHistoryDays keeps daily assessment scores (30-1095, 365 by
	// default).
	AssessmentHistoryDays int `json:"assessmentHistoryDays"`
	// ReportDays keeps the list of sent security reports (30-1095, 365 by
	// default).
	ReportDays int `json:"reportDays"`
	Version    int `json:"version"`
}

// RetentionView is the settings with what they follow, read only.
type RetentionView struct {
	RetentionSettings
	// EventDays is how long the firewall keeps security events, which 0
	// follows.
	EventDays int `json:"eventDays"`
	// FullAddressDays is how long addresses are kept whole.
	FullAddressDays int `json:"fullAddressDays"`
	// CaseKeepClosedDays is the Case settings' period for closed Cases (0
	// keeps them).
	CaseKeepClosedDays int `json:"caseKeepClosedDays"`
}

const retentionKey = "secanalytics.retention"

func defaultRetention() RetentionSettings {
	return RetentionSettings{AssessmentHistoryDays: 365, ReportDays: 365}
}

func (s *RetentionSettings) normalize() {
	d := defaultRetention()
	if s.AssessmentHistoryDays == 0 {
		s.AssessmentHistoryDays = d.AssessmentHistoryDays
	}
	if s.ReportDays == 0 {
		s.ReportDays = d.ReportDays
	}
}

func (s RetentionSettings) validate() error {
	follow := func(v int) bool { return v == 0 || (v >= 7 && v <= 730) }
	switch {
	case !follow(s.DetectionDays):
		return errors.New("Detection hits are kept 7-730 days, or as long as security events")
	case !follow(s.FileChangeDays):
		return errors.New("File changes are kept 7-730 days, or as long as security events")
	case !follow(s.SecretFindingDays):
		return errors.New("Closed secret findings are kept 7-730 days, or as long as security events")
	case s.AssessmentHistoryDays < 30 || s.AssessmentHistoryDays > 1095:
		return errors.New("Assessment scores are kept 30-1,095 days")
	case s.ReportDays < 30 || s.ReportDays > 1095:
		return errors.New("Sent reports are kept 30-1,095 days")
	}
	return nil
}

func (m *Module) retentionSettings(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (RetentionSettings, error) {
	s := defaultRetention()
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key=$1`, retentionKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil {
		return defaultRetention(), nil
	}
	s.normalize()
	// A stored value out of bounds (edited by hand) falls back to the
	// defaults rather than removing data early.
	if s.validate() != nil {
		v := s.Version
		s = defaultRetention()
		s.Version = v
	}
	return s, nil
}

// periods are the retention periods in effect.
type periods struct {
	detections, fileChanges, secrets, assessHistory, reports, fullIP time.Duration
}

func (m *Module) periods(ctx context.Context) (periods, error) {
	eventDays, fullIPDays := m.retention(ctx)
	s, err := m.retentionSettings(ctx, m.DB)
	if err != nil {
		return periods{}, err
	}
	or := func(v int) time.Duration {
		if v == 0 {
			v = eventDays
		}
		return time.Duration(v) * 24 * time.Hour
	}
	return periods{detections: or(s.DetectionDays), fileChanges: or(s.FileChangeDays), secrets: or(s.SecretFindingDays),
		assessHistory: time.Duration(s.AssessmentHistoryDays) * 24 * time.Hour, reports: time.Duration(s.ReportDays) * 24 * time.Hour,
		fullIP: time.Duration(fullIPDays) * 24 * time.Hour}, nil
}

func (m *Module) retentionView(ctx context.Context, s RetentionSettings) RetentionView {
	v := RetentionView{RetentionSettings: s}
	v.EventDays, v.FullAddressDays = m.retention(ctx)
	if cs, err := m.CaseSettings(ctx); err == nil {
		v.CaseKeepClosedDays = cs.KeepClosedDays
	}
	return v
}

func (m *Module) getRetention(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.retentionSettings(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not read the retention settings")
		return
	}
	platform.JSON(w, 200, m.retentionView(r.Context(), s))
}

func (m *Module) saveRetention(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in RetentionSettings
	if !decode(w, r, 4<<10, &in) {
		return
	}
	in.normalize()
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save the retention settings")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.secanalytics.retention'))`); err != nil {
		platform.Error(w, 500, "Could not save the retention settings")
		return
	}
	before, err := m.retentionSettings(ctx, tx)
	if err != nil {
		platform.Error(w, 500, "Could not save the retention settings")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "The retention settings changed since you opened them; reload and try again")
		return
	}
	in.Version++
	if _, err = tx.Exec(ctx, `INSERT INTO settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, retentionKey, mustJSON(in)); err != nil {
		platform.Error(w, 500, "Could not save the retention settings")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "security.retention", retentionKey, "success", before, in); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save the retention settings")
		return
	}
	platform.JSON(w, 200, m.retentionView(ctx, in))
}
