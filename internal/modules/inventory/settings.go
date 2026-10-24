package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"wemanageit/internal/platform"
)

// Settings are the inventory's instance settings (§5.5).
type Settings struct {
	// CollectSeconds is how often Core sources are collected (60–3600).
	CollectSeconds int `json:"collectSeconds"`
	// Inference suggests edges from environment variables; network
	// inference stays off unless turned on (decision 8).
	Inference        bool `json:"inference"`
	NetworkInference bool `json:"networkInference"`
	// DNSEnrichment resolves domains to find the servers they point to,
	// through the probe guard's resolver (decision 10).
	DNSEnrichment bool `json:"dnsEnrichment"`
	// WarrantyAlertDays raise warranty alerts this many days before the
	// end (each 1–730, up to 4 values).
	WarrantyAlertDays []int `json:"warrantyAlertDays"`
	// RequireOwnerFor lists unowned assets at or above this criticality
	// as needing attention (0: never).
	RequireOwnerFor int          `json:"requireOwnerFor"`
	ImpactPolicy    ImpactPolicy `json:"impactPolicy"`
}

// ImpactPolicy adds friction before disruptive operations (§7.5). Every
// rule is off by default (decision 4).
type ImpactPolicy struct {
	// TypedConfirmation at or above this effective criticality (0: off).
	TypedConfirmation int `json:"typedConfirmation"`
	// BlockUnattended refuses unattended runs whose recomputed impact is
	// worse than the approved snapshot.
	BlockUnattended bool `json:"blockUnattended"`
	// RequireReason when anything of criticality 1 goes down.
	RequireReason bool `json:"requireReason"`
}

func defaultSettings() Settings {
	return Settings{CollectSeconds: 300, Inference: true, DNSEnrichment: true, WarrantyAlertDays: []int{90, 30}}
}

func (m *Module) settings(ctx context.Context) Settings {
	s := defaultSettings()
	if m.DB == nil {
		return s
	}
	var days []int32
	var policy []byte
	var owner *int16
	err := m.DB.QueryRow(ctx, `SELECT collect_seconds,inference,network_inference,dns_enrichment,warranty_alert_days,impact_policy,require_owner_for FROM inventory_settings`).
		Scan(&s.CollectSeconds, &s.Inference, &s.NetworkInference, &s.DNSEnrichment, &days, &policy, &owner)
	if err != nil {
		return defaultSettings()
	}
	s.WarrantyAlertDays = make([]int, 0, len(days))
	for _, d := range days {
		s.WarrantyAlertDays = append(s.WarrantyAlertDays, int(d))
	}
	_ = json.Unmarshal(policy, &s.ImpactPolicy)
	if owner != nil {
		s.RequireOwnerFor = int(*owner)
	}
	return s
}

func (s *Settings) validate() error {
	if s.CollectSeconds < 60 || s.CollectSeconds > 3600 {
		return errors.New("Collect every 60 to 3600 seconds")
	}
	if len(s.WarrantyAlertDays) > 4 {
		return errors.New("Use up to four warranty alert days")
	}
	for _, d := range s.WarrantyAlertDays {
		if d < 1 || d > 730 {
			return errors.New("Warranty alert days are 1 to 730")
		}
	}
	slices.Sort(s.WarrantyAlertDays)
	s.WarrantyAlertDays = slices.Compact(s.WarrantyAlertDays)
	if s.RequireOwnerFor < 0 || s.RequireOwnerFor > 4 {
		return errors.New("requireOwnerFor is a criticality from 1 to 4, or 0")
	}
	if s.ImpactPolicy.TypedConfirmation < 0 || s.ImpactPolicy.TypedConfirmation > 4 {
		return errors.New("typedConfirmation is a criticality from 1 to 4, or 0")
	}
	return nil
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, 200, m.settings(r.Context()))
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.WarrantyAlertDays == nil {
		in.WarrantyAlertDays = []int{}
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	old := m.settings(r.Context())
	var owner any
	if in.RequireOwnerFor > 0 {
		owner = in.RequireOwnerFor
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE inventory_settings SET collect_seconds=$1,inference=$2,network_inference=$3,dns_enrichment=$4,warranty_alert_days=$5,impact_policy=$6,require_owner_for=$7`,
		in.CollectSeconds, in.Inference, in.NetworkInference, in.DNSEnrichment, in.WarrantyAlertDays, jsonOf(in.ImpactPolicy), owner); err != nil {
		platform.Error(w, 500, "Could not save the inventory settings")
		return
	}
	m.audit(r, "inventory.settings", "inventory", map[string]any{"before": old, "after": in})
	m.Touch("")
	platform.JSON(w, 200, m.settings(r.Context()))
}

// audit records a change in the audit trail.
func (m *Module) audit(r *http.Request, action, resource string, details map[string]any) {
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, action, resource, "success", details))
}
