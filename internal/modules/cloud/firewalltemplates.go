package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// FirewallTemplate is a set of rules that becomes a firewall at any
// provider. A change of a template reaches servers created after it:
// firewalls already made from it stay as they are.
type FirewallTemplate struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Rules     []FirewallRule `json:"rules"`
	Version   int            `json:"version"`
	UpdatedBy string         `json:"updatedBy"`
	UpdatedAt time.Time      `json:"updatedAt"`
}

// TemplateInput adds or changes a template.
type TemplateInput struct {
	Name    string         `json:"name"`
	Rules   []FirewallRule `json:"rules"`
	Version int            `json:"version"`
}

var portsRE = regexp.MustCompile(`^[0-9]{1,5}(-[0-9]{1,5})?$`)

func (in *TemplateInput) check() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 || !nameRE.MatchString(in.Name) {
		return errors.New("The name is 1 to 60 letters, digits, spaces and simple punctuation")
	}
	if len(in.Rules) == 0 || len(in.Rules) > 30 {
		return errors.New("A template lets in 1 to 30 things")
	}
	for i := range in.Rules {
		r := &in.Rules[i]
		r.Description = clip(r.Description, 60)
		if r.Description != "" && !nameRE.MatchString(r.Description) {
			return errors.New("A rule's note has letters, digits, spaces and simple punctuation")
		}
		switch r.Protocol {
		case "tcp", "udp":
			if r.Ports != "" {
				a, b := portRange(r.Ports)
				if !portsRE.MatchString(r.Ports) || a < 1 || b > 65535 || a > b {
					return errors.New("Ports are one port or a range, such as 443 or 27000-27100")
				}
			}
		case "icmp":
			r.Ports = ""
		default:
			return errors.New("A rule is for TCP, UDP or ICMP")
		}
		if len(r.Sources) > 20 {
			return errors.New("A rule has at most 20 sources")
		}
		clean := []string{}
		for _, s := range r.Sources {
			s = strings.TrimSpace(s)
			if a, err := netip.ParseAddr(s); err == nil && a.Zone() == "" {
				clean = append(clean, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()).String())
				continue
			}
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return errors.New("A source is an address or a network, such as 203.0.113.0/24")
			}
			// Providers refuse a network written with host bits.
			clean = append(clean, p.Masked().String())
		}
		r.Sources = clean
	}
	return nil
}

func scanTemplate(row pgx.Row) (FirewallTemplate, error) {
	var t FirewallTemplate
	var rules []byte
	err := row.Scan(&t.ID, &t.Name, &rules, &t.Version, &t.UpdatedBy, &t.UpdatedAt)
	t.Rules = []FirewallRule{}
	_ = json.Unmarshal(rules, &t.Rules)
	return t, err
}

const templateSelect = `SELECT id::text,name,rules,version,updated_by,updated_at FROM cloud_firewall_templates WHERE archived_at IS NULL`

func (m *Module) firewallTemplate(ctx context.Context, id string) (FirewallTemplate, error) {
	return scanTemplate(m.DB.QueryRow(ctx, templateSelect+` AND id::text=$1`, id))
}

// templateRules are a template's rules, or nil when there is none.
func (m *Module) templateRules(ctx context.Context, id string) []FirewallRule {
	if id == "" {
		return nil
	}
	t, err := m.firewallTemplate(ctx, id)
	if err != nil {
		return nil
	}
	return t.Rules
}

func (m *Module) listTemplates(w http.ResponseWriter, r *http.Request) {
	if _, ok := m.viewerOf(w, r); !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), templateSelect+` ORDER BY lower(name)`)
	if err != nil {
		platform.Error(w, 500, "Could not read the firewall templates")
		return
	}
	defer rows.Close()
	out := []FirewallTemplate{}
	for rows.Next() {
		t, err := scanTemplate(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read the firewall templates")
			return
		}
		out = append(out, t)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) addTemplate(w http.ResponseWriter, r *http.Request) { m.saveTemplate(w, r, "") }

func (m *Module) changeTemplate(w http.ResponseWriter, r *http.Request) {
	m.saveTemplate(w, r, r.PathValue("id"))
}

func (m *Module) saveTemplate(w http.ResponseWriter, r *http.Request, id string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in TemplateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	rules, _ := json.Marshal(in.Rules)
	const failed = "Could not save the firewall template"
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, failed)
		return
	}
	defer tx.Rollback(ctx)
	code, action := 200, "cloud.firewall_template.change"
	if id == "" {
		id, code, action = platform.ID(), 201, "cloud.firewall_template.add"
		_, err = tx.Exec(ctx, `INSERT INTO cloud_firewall_templates(id,name,rules,updated_by,updated_at) VALUES($1::uuid,$2,$3,$4,$5)`, id, in.Name, rules, u.Username, m.now().UTC())
	} else {
		tag, e := tx.Exec(ctx, `UPDATE cloud_firewall_templates SET name=$2,rules=$3,updated_by=$4,updated_at=$5,version=version+1 WHERE id::text=$1 AND version=$6 AND archived_at IS NULL`, id, in.Name, rules, u.Username, m.now().UTC(), in.Version)
		if err = e; err == nil && tag.RowsAffected() == 0 {
			platform.Error(w, 409, "The template changed since you opened it; reload and try again")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "cloud_firewall_templates_name") {
			platform.Error(w, 409, "Another template has this name")
			return
		}
		platform.Error(w, 500, failed)
		return
	}
	if err = platform.AuditTx(ctx, tx, r, action, id, "success", nil, map[string]any{"name": in.Name, "rules": in.Rules}); err != nil {
		platform.Error(w, 500, failed)
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, failed)
		return
	}
	t, _ := m.firewallTemplate(ctx, id)
	platform.JSON(w, code, t)
}

func (m *Module) archiveTemplate(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var used string
	if m.DB.QueryRow(ctx, `SELECT name FROM cloud_pools WHERE archived_at IS NULL AND policy->>'firewallTemplate'=$1 LIMIT 1`, id).Scan(&used) == nil {
		platform.Error(w, 409, "The pool "+used+" uses this template")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_firewall_templates SET archived_at=$2 WHERE id::text=$1 AND archived_at IS NULL`, id, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "There is no such firewall template")
		return
	}
	platform.Audit(m.DB, r, "cloud.firewall_template.archive", id, "success")
	_ = live.Publish(ctx, m.DB, "/cloud")
	w.WriteHeader(204)
}

var notName = regexp.MustCompile(`[^a-z0-9]+`)

// firewallName names a template's firewall at the provider: one per
// version, so a changed template makes a new one.
func firewallName(t FirewallTemplate) string {
	slug := strings.Trim(notName.ReplaceAllString(strings.ToLower(t.Name), "-"), "-")
	if len(slug) > 30 {
		slug = strings.Trim(slug[:30], "-")
	}
	return "wmi-" + firstNonEmpty(slug, "firewall") + "-" + t.ID[:8] + "-v" + itoa(t.Version)
}

// ensureFirewall answers the provider's ID of a template's firewall,
// making it when the account has none yet.
func (m *Module) ensureFirewall(ctx context.Context, p Provider, connection, location, template string) (string, error) {
	t, err := m.firewallTemplate(ctx, template)
	if err != nil {
		return "", errors.New("the firewall template is gone")
	}
	name, purpose := firewallName(t), "template:"+t.ID+":"+itoa(t.Version)
	list, err := p.Resources(fresh(ctx))
	if err != nil {
		return "", err
	}
	for _, r := range list {
		if r.Kind != "firewall" || r.Name != name || r.Location != "" && r.Location != location {
			continue
		}
		// One of the same name that WeManageIt did not make may let in
		// anything.
		var ours bool
		_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM cloud_resources WHERE provider_id::text=$1 AND kind='firewall' AND external_id=$2 AND origin='created' AND purpose=$3)`, connection, r.ID, purpose).Scan(&ours)
		if !ours {
			return "", errors.New("the account already has a firewall named " + name + " that WeManageIt has no record of")
		}
		return r.ID, nil
	}
	_, installation, err := m.settings(ctx)
	if err != nil {
		return "", err
	}
	r, err := p.CreateResource(ctx, ResourceRequest{Kind: "firewall", Name: name, Location: location, Rules: t.Rules, Tags: map[string]string{tagInstall: installation}})
	if r.ID != "" && err != nil {
		// Made without all its rules: taken back, so the next try starts
		// afresh.
		_ = p.DeleteResource(ctx, "firewall", r.ID)
	}
	if err != nil {
		return "", err
	}
	m.keepCreated(ctx, resourceRow{provider: connection, request: map[string]string{"purpose": purpose}}, r)
	return r.ID, nil
}
