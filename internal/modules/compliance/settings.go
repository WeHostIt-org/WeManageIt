package compliance

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"wemanageit/internal/platform"
)

// Settings are the module's instance-wide settings.
type Settings struct {
	// Hours between scheduled benchmark scans, TLS checks and drift checks
	// of each asset; the background loop runs whatever is due.
	ScanHours    int `json:"scanHours"`
	TLSHours     int `json:"tlsHours"`
	DriftMinutes int `json:"driftMinutes"`
	// Retention in days.
	ResultDays    int               `json:"resultDays"`
	ScoreDays     int               `json:"scoreDays"`
	AdmissionDays int               `json:"admissionDays"`
	Waivers       WaiverSettings    `json:"waivers"`
	Alerts        AlertSettings     `json:"alerts"`
	Admission     AdmissionSettings `json:"admission"`
	Remediation   PlanSettings      `json:"remediation"`
	TLS           TLSSettings       `json:"tls"`
	// DriftSeverity is the finding severity per drift detector (stack,
	// container, gitops, kube-git, helm, fleet, host); medium by default.
	DriftSeverity map[string]string `json:"driftSeverity"`
	// GitStacks tunes Git Stack drift (gitdrift.go).
	GitStacks GitStackSettings `json:"gitStacks"`
	// KubeBenchImage is the pinned kube-bench image (with its digest).
	KubeBenchImage string `json:"kubeBenchImage"`
	// ExcludedEndpoints are discovered endpoints (host:port) not checked.
	ExcludedEndpoints []string `json:"excludedEndpoints"`
	Version           int      `json:"version"`
}

// WaiverSettings limit waivers (decision Q4: at most 365 days, 90 for
// critical findings, approvals for high and critical).
type WaiverSettings struct {
	MaxDays          int      `json:"maxDays"`
	MaxCriticalDays  int      `json:"maxCriticalDays"`
	ApprovalFor      []string `json:"approvalFor"`
	Roles            []string `json:"roles"`
	DisallowSelf     bool     `json:"disallowSelf"`
	ReminderDays     []int    `json:"reminderDays"`
	ApprovalTimeoutH int      `json:"approvalTimeoutHours"`
}

// AlertSettings choose which findings raise compliance alerts (the
// Incidents design turns alerts into incidents through its rules).
type AlertSettings struct {
	Enabled     bool     `json:"enabled"`
	MinSeverity string   `json:"minSeverity"`
	Stages      []string `json:"stages"`
	Tags        []string `json:"tags"`
	// OnBlocked raises an alert for each blocked admission.
	OnBlocked bool `json:"onBlocked"`
}

// AdmissionSettings: where instance policies' approvals go, and whether
// clean passes are logged.
type AdmissionSettings struct {
	ApprovalWorkspace string `json:"approvalWorkspace"`
	LogPasses         bool   `json:"logPasses"`
}

// PlanSettings: who approves remediation plans.
type PlanSettings struct {
	Roles        []string `json:"roles"`
	DisallowSelf bool     `json:"disallowSelf"`
}

// TLSSettings: the Mozilla profile and certificate thresholds.
type TLSSettings struct {
	Profile  string `json:"profile"`
	FailDays int    `json:"failDays"`
	WarnDays int    `json:"warnDays"`
}

// GitStackSettings: GraceMinutes is how long a Git Stack's drift must last
// before it opens a finding, so deploys and quick edits pass unnoticed;
// BehindAlertHours raises "behind origin" to medium once a Stack has been
// behind that long (0: never).
type GitStackSettings struct {
	GraceMinutes     int `json:"graceMinutes"`
	BehindAlertHours int `json:"behindAlertHours"`
}

// DefaultKubeBench is the kube-bench image WeManageIt runs. Administrators
// should pin it by digest in the settings (image@sha256:…); the settings
// refuse an image without a tag or digest.
const DefaultKubeBench = "docker.io/aquasec/kube-bench:v0.10.7"

func defaults() Settings {
	return Settings{ScanHours: 24, TLSHours: 6, DriftMinutes: 60, ResultDays: 90, ScoreDays: 730, AdmissionDays: 365,
		Waivers:       WaiverSettings{MaxDays: 365, MaxCriticalDays: 90, ApprovalFor: []string{"critical", "high"}, Roles: []string{"admin"}, DisallowSelf: true, ReminderDays: []int{14, 1}, ApprovalTimeoutH: 168},
		Alerts:        AlertSettings{Enabled: true, MinSeverity: "critical", Stages: []string{"production", "prod"}, Tags: []string{"prod"}},
		Remediation:   PlanSettings{Roles: []string{"admin"}, DisallowSelf: true},
		TLS:           TLSSettings{Profile: "intermediate", FailDays: 14, WarnDays: 30},
		GitStacks:     GitStackSettings{GraceMinutes: 10},
		DriftSeverity: map[string]string{}, KubeBenchImage: DefaultKubeBench, ExcludedEndpoints: []string{}}
}

// normalize fills defaults and checks ranges.
func (s *Settings) normalize() error {
	d := defaults()
	pick := func(v *int, def, lo, hi int) error {
		if *v == 0 {
			*v = def
		}
		if *v < lo || *v > hi {
			return errors.New("A setting is out of range")
		}
		return nil
	}
	for _, c := range []struct {
		v           *int
		def, lo, hi int
	}{{&s.ScanHours, d.ScanHours, 1, 24 * 31}, {&s.TLSHours, d.TLSHours, 1, 24 * 7}, {&s.DriftMinutes, d.DriftMinutes, 5, 24 * 60},
		{&s.ResultDays, d.ResultDays, 7, 3650}, {&s.ScoreDays, d.ScoreDays, 30, 3650}, {&s.AdmissionDays, d.AdmissionDays, 30, 3650},
		{&s.Waivers.MaxDays, 365, 1, 365}, {&s.Waivers.MaxCriticalDays, 90, 1, 365}, {&s.Waivers.ApprovalTimeoutH, 168, 1, 24 * 30},
		{&s.TLS.FailDays, 14, 1, 365}, {&s.TLS.WarnDays, 30, 1, 365}} {
		if err := pick(c.v, c.def, c.lo, c.hi); err != nil {
			return err
		}
	}
	if s.Waivers.MaxCriticalDays > s.Waivers.MaxDays {
		return errors.New("Critical waivers cannot last longer than other waivers")
	}
	if s.Waivers.ApprovalFor == nil {
		s.Waivers.ApprovalFor = []string{}
	}
	for _, sev := range s.Waivers.ApprovalFor {
		if !slices.Contains(severities, sev) {
			return errors.New("Unknown severity in waiver approvals")
		}
	}
	if len(s.Waivers.Roles) == 0 {
		s.Waivers.Roles = []string{"admin"}
	}
	if s.Waivers.ReminderDays == nil {
		s.Waivers.ReminderDays = []int{14, 1}
	}
	if s.Alerts.MinSeverity == "" {
		s.Alerts.MinSeverity = "critical"
	}
	if !slices.Contains(severities, s.Alerts.MinSeverity) {
		return errors.New("Unknown minimum alert severity")
	}
	if s.Alerts.Stages == nil {
		s.Alerts.Stages = []string{}
	}
	if s.Alerts.Tags == nil {
		s.Alerts.Tags = []string{}
	}
	if len(s.Remediation.Roles) == 0 {
		s.Remediation.Roles = []string{"admin"}
	}
	if s.TLS.Profile == "" {
		s.TLS.Profile = "intermediate"
	}
	if !slices.Contains([]string{"modern", "intermediate", "old"}, s.TLS.Profile) {
		return errors.New("The TLS profile is modern, intermediate or old")
	}
	if s.DriftSeverity == nil {
		s.DriftSeverity = map[string]string{}
	}
	for k, v := range s.DriftSeverity {
		if !(slices.Contains(detectors, k) || slices.Contains(gitStackCategories, k)) || !slices.Contains(severities, v) {
			return errors.New("Drift severities name a detector and a severity")
		}
	}
	if s.GitStacks.GraceMinutes < 0 || s.GitStacks.GraceMinutes > 24*60 || s.GitStacks.BehindAlertHours < 0 || s.GitStacks.BehindAlertHours > 24*90 {
		return errors.New("The Git Stack grace period is 0–1440 minutes, and behind alerts 0–2160 hours")
	}
	if s.KubeBenchImage == "" {
		s.KubeBenchImage = DefaultKubeBench
	}
	if s.ExcludedEndpoints == nil {
		s.ExcludedEndpoints = []string{}
	}
	return nil
}

var severities = []string{"critical", "high", "medium", "low", "info"}

var severityRank = map[string]int{"critical": 5, "high": 4, "medium": 3, "low": 2, "info": 1}

var detectors = []string{"stack", "git-stack", "container", "gitops", "kube-git", "helm", "fleet", "host", "policy-object"}

// Settings reads the module's settings.
func (m *Module) Settings(ctx context.Context) (Settings, error) {
	var raw []byte
	var version int
	if err := m.DB.QueryRow(ctx, `SELECT settings,version FROM compliance_settings`).Scan(&raw, &version); err != nil {
		return Settings{}, err
	}
	s := defaults()
	_ = json.Unmarshal(raw, &s)
	s.Version = version
	if err := s.normalize(); err != nil {
		d := defaults()
		d.Version = version
		return d, nil
	}
	return s, nil
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	s, err := m.Settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load compliance settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.normalize(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	u := platform.CurrentUser(r)
	version := in.Version
	in.Version = 0
	tag, err := m.DB.Exec(r.Context(), `UPDATE compliance_settings SET settings=$1,version=version+1,updated_at=now(),updated_by=$2 WHERE version=$3`, jsonb(in), u.Username, version)
	if err != nil {
		platform.Error(w, 500, "Could not save compliance settings")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The settings changed since they were loaded; reload and try again")
		return
	}
	platform.Audit(m.DB, r, "compliance.settings.save", "compliance", "success")
	s, _ := m.Settings(r.Context())
	platform.JSON(w, 200, s)
}
