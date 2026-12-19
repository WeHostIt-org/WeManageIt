package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// Cutover (docs/RECOVERY.md#cutover): plugins that contribute cutover let
// recovery plans switch DNS records or routes and show a maintenance page.
// Core only ever names the records a plan holds; the plugin changes
// exactly those.

// CutoverProvider is one plugin connection that can switch traffic. ID is
// <plugin>|<connection>.
type CutoverProvider struct {
	ID          string `json:"id"`
	Plugin      string `json:"plugin"`
	Connection  string `json:"connection"`
	Name        string `json:"name"`
	Label       string `json:"label"`
	Maintenance bool   `json:"maintenance"`
}

// CutoverZone is a zone (or a reverse proxy's site) and its records.
type CutoverZone struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Records []CutoverRecord `json:"records"`
}

// CutoverRecord is one record or route as the plugin sees it now.
type CutoverRecord struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Name    string `json:"name"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	// Outside says public DNS shows Content as it is (a DNS record that no
	// proxy stands in front of), so the change can be checked from
	// outside.
	Outside bool `json:"outside"`
}

// CutoverChange is one record to change, only while it still holds From.
type CutoverChange struct {
	Zone string `json:"zone"`
	ID   string `json:"id"`
	Type string `json:"type"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
	TTL  int    `json:"ttl"`
}

// CutoverResult is what the plugin says about one change; Core matches it
// to the change by zone and ID.
type CutoverResult struct {
	Zone    string `json:"zone"`
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Content string `json:"content"`
	TTL     int    `json:"ttl"`
	Error   string `json:"error"`
}

// Limits on what a plugin may answer.
const (
	maxCutoverZones   = 500
	maxCutoverRecords = 10000
	maxCutoverText    = 2000
)

var errNoCutover = errors.New("That plugin connection can no longer switch traffic")

// CutoverProviders lists every configured connection of a plugin that
// contributes cutover.
func (m *Module) CutoverProviders(ctx context.Context) ([]CutoverProvider, error) {
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, err
	}
	out := []CutoverProvider{}
	for i := range list {
		p := &list[i]
		x := p.Manifest.Contributes.Cutover
		if x == nil || p.Manifest.API < 12 {
			continue
		}
		for _, c := range conns[p.ID] {
			out = append(out, CutoverProvider{ID: p.ID + "|" + c.ID, Plugin: p.ID, Connection: c.ID, Name: c.Name, Label: x.Label, Maintenance: x.Maintenance != ""})
		}
	}
	return out, nil
}

// cutoverOf finds a provider's plugin and connection.
func (m *Module) cutoverOf(ctx context.Context, provider string) (*Installed, string, error) {
	plugin, conn, ok := strings.Cut(provider, "|")
	if !ok || plugin == "" {
		return nil, "", errNoCutover
	}
	list, conns, err := m.extended(ctx)
	if err != nil {
		return nil, "", err
	}
	for i := range list {
		p := &list[i]
		if p.ID != plugin || p.Manifest.API < 12 || p.Manifest.Contributes.Cutover == nil {
			continue
		}
		for _, c := range conns[p.ID] {
			if c.ID == conn {
				return p, conn, nil
			}
		}
	}
	return nil, "", errNoCutover
}

// CutoverRecords asks a provider for its zones and records as they are
// now.
func (m *Module) CutoverRecords(ctx context.Context, provider string) ([]CutoverZone, error) {
	p, conn, err := m.cutoverOf(ctx, provider)
	if err != nil {
		return nil, err
	}
	raw, err := m.runContribution(ctx, p, conn, p.Manifest.Contributes.Cutover.Records, "cutover", map[string]any{})
	if err != nil {
		return nil, err
	}
	var out struct {
		Zones []CutoverZone `json:"zones"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errors.New(p.Manifest.Name + " did not list its records")
	}
	if len(out.Zones) > maxCutoverZones {
		return nil, errors.New(p.Manifest.Name + " listed too many zones")
	}
	n := 0
	for i := range out.Zones {
		z := &out.Zones[i]
		n += len(z.Records)
		if n > maxCutoverRecords || z.ID == "" || len(z.ID) > 200 || len(z.Name) > 300 {
			return nil, errors.New(p.Manifest.Name + " listed records Core cannot use")
		}
		for _, r := range z.Records {
			if r.ID == "" || len(r.ID) > 200 || len(r.Type) > 20 || len(r.Name) > 300 || len(r.Content) > maxCutoverText || r.TTL < 0 {
				return nil, errors.New(p.Manifest.Name + " listed records Core cannot use")
			}
		}
	}
	return out.Zones, nil
}

// CutoverApply asks a provider to make exactly these changes. key is the
// same for every try of one step, so the plugin can answer a retry once.
func (m *Module) CutoverApply(ctx context.Context, provider, key string, changes []CutoverChange) ([]CutoverResult, error) {
	p, conn, err := m.cutoverOf(ctx, provider)
	if err != nil {
		return nil, err
	}
	raw, err := m.runContribution(ctx, p, conn, p.Manifest.Contributes.Cutover.Apply, "cutover", map[string]any{"key": key, "changes": changes})
	if err != nil {
		return nil, err
	}
	var out struct {
		Results []CutoverResult `json:"results"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Results) > len(changes) {
		return nil, errors.New(p.Manifest.Name + " did not say what it changed")
	}
	for i := range out.Results {
		r := &out.Results[i]
		r.Content, r.Error = clipText(r.Content), clipText(r.Error)
	}
	return out.Results, nil
}

// CutoverMaintenance asks a provider to put a maintenance page in front of
// these records, or take it away.
func (m *Module) CutoverMaintenance(ctx context.Context, provider, key string, on bool, records []CutoverChange) error {
	p, conn, err := m.cutoverOf(ctx, provider)
	if err != nil {
		return err
	}
	h := p.Manifest.Contributes.Cutover.Maintenance
	if h == "" {
		return errors.New(p.Manifest.Name + " cannot show a maintenance page")
	}
	refs := make([]map[string]string, 0, len(records))
	for _, r := range records {
		refs = append(refs, map[string]string{"zone": r.Zone, "id": r.ID, "name": r.Name})
	}
	_, err = m.runContribution(ctx, p, conn, h, "cutover", map[string]any{"key": key, "on": on, "records": refs})
	return err
}

func clipText(s string) string {
	if len(s) > maxCutoverText {
		return s[:maxCutoverText]
	}
	return s
}
