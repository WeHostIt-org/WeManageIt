package incidents

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
)

// AssetSettings are an inventory asset's incident settings.
type AssetSettings struct {
	AssetID            string    `json:"assetId"`
	EscalationPolicyID string    `json:"escalationPolicyId,omitempty"`
	DefaultSeverity    int       `json:"defaultSeverity,omitempty"`
	Runbooks           []Runbook `json:"runbooks"`
	Version            int       `json:"version"`
	UpdatedAt          time.Time `json:"updatedAt,omitempty"`
}

// RunbookList replaces an asset's runbooks.
type RunbookList struct {
	Runbooks []Runbook `json:"runbooks"`
}

// IncidentRef is an open incident about an asset, for the service map.
type IncidentRef struct {
	ID       string `json:"id"`
	Number   int64  `json:"number"`
	Title    string `json:"title"`
	Severity int    `json:"severity"`
	State    string `json:"state"`
	URL      string `json:"url"`
}

func (m *Module) registerAssets(private *http.ServeMux) {
	private.HandleFunc("GET /api/incident-assets/{asset}", m.getAsset)
	private.HandleFunc("PUT /api/incident-assets/{asset}", m.putAsset)
	private.HandleFunc("GET /api/incident-assets/{asset}/runbooks", m.getRunbooks)
	private.HandleFunc("PUT /api/incident-assets/{asset}/runbooks", m.putRunbooks)
}

// Incidents lists open incidents per inventory asset (the service map's
// adapter); it does not filter by viewer.
func (m *Module) Incidents(ctx context.Context, assetIDs []string) (map[string][]IncidentRef, error) {
	out := map[string][]IncidentRef{}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT r.asset_id::text,i.id::text,i.number,i.title,i.severity,i.state FROM incident_resources r JOIN incidents i ON i.id=r.incident_id
 WHERE r.asset_id::text=ANY($1) AND i.state<>'resolved' ORDER BY i.number DESC`, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var asset string
		var ref IncidentRef
		if err = rows.Scan(&asset, &ref.ID, &ref.Number, &ref.Title, &ref.Severity, &ref.State); err != nil {
			return nil, err
		}
		ref.URL = m.URL(ctx, ref.Number)
		out[asset] = append(out[asset], ref)
	}
	return out, rows.Err()
}

func (m *Module) assetSettings(ctx context.Context, asset string) (AssetSettings, error) {
	s := AssetSettings{AssetID: asset, Runbooks: []Runbook{}}
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(escalation_policy_id::text,''),COALESCE(default_severity,0),version,updated_at FROM incident_asset_settings WHERE asset_id::text=$1`, asset).
		Scan(&s.EscalationPolicyID, &s.DefaultSeverity, &s.Version, &s.UpdatedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return s, err
	}
	s.Runbooks, err = m.runbooks(ctx, []string{asset})
	return s, err
}

func (m *Module) runbooks(ctx context.Context, assets []string) ([]Runbook, error) {
	out := []Runbook{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,asset_id::text,position,title,kind,url,ref_id,alert_types FROM asset_runbooks WHERE asset_id::text=ANY($1) ORDER BY asset_id,position`, assets)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var b Runbook
		if err = rows.Scan(&b.ID, &b.AssetID, &b.Position, &b.Title, &b.Kind, &b.URL, &b.RefID, &b.AlertTypes); err != nil {
			return out, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// runbooksFor are the runbooks of an incident's assets, those whose alert
// types match its signals first.
func (m *Module) runbooksFor(ctx context.Context, i *Incident) []Runbook {
	assets := []string{}
	for _, r := range i.Resources {
		if r.AssetID != "" {
			assets = append(assets, r.AssetID)
		}
	}
	if len(assets) == 0 {
		return []Runbook{}
	}
	list, _ := m.runbooks(ctx, uniq(assets))
	var types []string
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT a.type FROM incident_signals s JOIN alerts a ON a.id=s.alert_id WHERE s.incident_id::text=$1`, i.ID)
	if err == nil {
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				types = append(types, t)
			}
		}
		rows.Close()
	}
	matched, rest := []Runbook{}, []Runbook{}
	for _, b := range list {
		switch {
		case len(b.AlertTypes) == 0:
			rest = append(rest, b)
		case anyIn(b.AlertTypes, types):
			matched = append(matched, b)
		}
	}
	return append(matched, rest...)
}

// assetTeam is the inventory owner group of an asset.
func (m *Module) assetTeam(ctx context.Context, asset string) string {
	if m.AssetsByID == nil {
		return ""
	}
	found, err := m.AssetsByID(ctx, []string{asset})
	if err != nil {
		return ""
	}
	return found[asset].OwnerGroup
}

func (m *Module) getAsset(w http.ResponseWriter, r *http.Request) {
	s, err := m.assetSettings(r.Context(), r.PathValue("asset"))
	if err != nil {
		platform.Error(w, 500, "Could not load the asset's settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) putAsset(w http.ResponseWriter, r *http.Request) {
	asset := r.PathValue("asset")
	ctx := r.Context()
	if !m.viewerOf(r).mayManage(m.assetTeam(ctx, asset)) {
		platform.Error(w, 403, "Only the asset's owner team managers, Incident management and administrators change this")
		return
	}
	var in AssetSettings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.DefaultSeverity < 0 || in.DefaultSeverity > 4 {
		platform.Error(w, 400, "defaultSeverity must be 1–4, or 0 for none")
		return
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		var version int
		_ = tx.QueryRow(ctx, `SELECT version FROM incident_asset_settings WHERE asset_id::text=$1`, asset).Scan(&version)
		if version != in.Version {
			return httpError{409, "The settings changed since you loaded them"}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO incident_asset_settings(asset_id,escalation_policy_id,default_severity) VALUES($1,$2,$3)
 ON CONFLICT(asset_id) DO UPDATE SET escalation_policy_id=$2,default_severity=$3,version=incident_asset_settings.version+1,updated_at=now()`,
			asset, nullID(in.EscalationPolicyID), nullSeverity(in.DefaultSeverity)); err != nil {
			return httpError{400, "Unknown escalation policy"}
		}
		return platform.AuditTx(ctx, tx, r, "incident.asset.save", asset, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	m.getAsset(w, r)
}

func (m *Module) getRunbooks(w http.ResponseWriter, r *http.Request) {
	list, err := m.runbooks(r.Context(), []string{r.PathValue("asset")})
	if err != nil {
		platform.Error(w, 500, "Could not load runbooks")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) validRunbook(ctx context.Context, b *Runbook) error {
	b.Title = strings.TrimSpace(b.Title)
	if b.Title == "" || len(b.Title) > 120 {
		return errors.New("each runbook needs a title of up to 120 characters")
	}
	switch b.Kind {
	case "url":
		u, err := url.Parse(b.URL)
		base := m.base(ctx)
		if err != nil || !(u.Scheme == "https" && u.Host != "" || (base != "" && strings.HasPrefix(b.URL, base+"/"))) {
			return errors.New("runbook links are https:// addresses or pages of this instance")
		}
	case "wiki", "action", "flow", "procedure", "runbook":
		if b.RefID == "" || len(b.RefID) > 100 {
			return errors.New("name the " + b.Kind)
		}
		b.URL = ""
	default:
		return errors.New("kind must be url, wiki, action, flow, procedure or runbook")
	}
	if b.AlertTypes == nil {
		b.AlertTypes = []string{}
	}
	b.AlertTypes = alerts.CurrentTypes("", b.AlertTypes)
	return nil
}

func (m *Module) putRunbooks(w http.ResponseWriter, r *http.Request) {
	asset := r.PathValue("asset")
	ctx := r.Context()
	if !m.viewerOf(r).mayManage(m.assetTeam(ctx, asset)) {
		platform.Error(w, 403, "Only the asset's owner team managers, Incident management and administrators change its runbooks")
		return
	}
	var in RunbookList
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Runbooks) > 30 {
		platform.Error(w, 400, "At most 30 runbooks")
		return
	}
	for i := range in.Runbooks {
		if err := m.validRunbook(ctx, &in.Runbooks[i]); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	err := m.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM asset_runbooks WHERE asset_id::text=$1`, asset); err != nil {
			return err
		}
		for i, b := range in.Runbooks {
			if _, err := tx.Exec(ctx, `INSERT INTO asset_runbooks(id,asset_id,position,title,kind,url,ref_id,alert_types) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
				newID(), asset, i+1, b.Title, b.Kind, b.URL, b.RefID, b.AlertTypes); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "incident.runbooks.save", asset, "success", nil, in)
	})
	if err != nil {
		m.writeErr(w, err)
		return
	}
	m.getRunbooks(w, r)
}

var _ = slices.Contains[[]string]
