package work

// Plugin extension points beyond issue panels (plugin API 16, WMI-1891):
// custom field types, board card badges, dashboard gadgets and
// request-type forms. Each follows the issue panel model: an
// administrator grants a plugin each kind in Work Settings, and a
// project shows plugin extensions only when its switch is on (by default,
// only when everyone signed in may browse it). Handlers run for the
// person using them and get only what each kind names: never
// descriptions, comments or other fields.

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// PluginGrants are the plugins an administrator granted each Work
// extension kind.
type PluginGrants struct {
	FieldTypes   []string `json:"fieldTypes"`
	CardBadges   []string `json:"cardBadges"`
	Gadgets      []string `json:"gadgets"`
	RequestForms []string `json:"requestForms"`
	// CustomerContext may read who a service desk's customers are (plugin
	// API 24, customercontext.go).
	CustomerContext []string `json:"customerContext"`
}

// clean checks and deduplicates the grants.
func (g PluginGrants) clean() (PluginGrants, error) {
	out := PluginGrants{}
	for _, l := range []struct {
		in  []string
		out *[]string
	}{{g.FieldTypes, &out.FieldTypes}, {g.CardBadges, &out.CardBadges}, {g.Gadgets, &out.Gadgets}, {g.RequestForms, &out.RequestForms}, {g.CustomerContext, &out.CustomerContext}} {
		*l.out = []string{}
		for _, id := range l.in {
			if !pluginIDPattern.MatchString(id) {
				return out, refuse(400, "pluginGrants holds a plugin ID that is not valid")
			}
			if !slices.Contains(*l.out, id) {
				*l.out = append(*l.out, id)
			}
		}
		if len(*l.out) > 50 {
			return out, refuse(400, "At most 50 plugins for each kind of extension")
		}
	}
	return out, nil
}

// granted names the plugins granted kind (fieldTypes, cardBadges,
// gadgets, requestForms, customerContext).
func (g PluginGrants) granted(kind string) []string {
	switch kind {
	case "fieldTypes":
		return g.FieldTypes
	case "cardBadges":
		return g.CardBadges
	case "gadgets":
		return g.Gadgets
	case "requestForms":
		return g.RequestForms
	case "customerContext":
		return g.CustomerContext
	}
	return nil
}

// extensionsFor are the plugins granted kind in a project that shows
// plugin extensions.
func (m *Module) extensionsFor(ctx context.Context, p projectRow, kind string) []string {
	if p.rules == nil {
		// Rows read for the portal carry no rules; the switch needs them.
		if rules, err := m.rules(ctx, m.DB, p.ID); err == nil {
			p.rules = rules[p.ID]
		}
	}
	if _, on := m.panelsOn(ctx, p); !on {
		return []string{}
	}
	s, err := m.settings(ctx)
	if err != nil {
		return []string{}
	}
	if list := s.PluginGrants.granted(kind); list != nil {
		return list
	}
	return []string{}
}

// pluginRef is plugin/id, as field types, gadgets and forms are named.
var pluginRef = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{1,99}/[a-z0-9][a-z0-9-]{0,39}$`)

func splitRef(ref string) (string, string) {
	plugin, id, _ := strings.Cut(ref, "/")
	return plugin, id
}

// errExtensionOff answers a use of an extension not allowed here.
var errExtensionOff = refuse(409, "This plugin extension is not allowed in this project; an administrator grants it in Work Settings and the project shows plugin extensions")

// Field types.

// pluginFieldValue asks a field type's plugin whether a value is valid,
// for a person setting it on an issue of p.
func (m *Module) pluginFieldValue(ctx context.Context, r *http.Request, p projectRow, f Field, value string) error {
	plugin, id := splitRef(f.PluginType)
	if m.PluginCall == nil || !slices.Contains(m.extensionsFor(ctx, p, "fieldTypes"), plugin) {
		return errExtensionOff
	}
	if err := m.allow(ctx, platform.CurrentUser(r).ID, "plugin-field:"+plugin, pluginCallsPerMinute); err != nil {
		return err
	}
	raw, err := m.PluginCall(ctx, r, plugin, "fieldType", id, map[string]any{"value": value, "field": f.Name, "projectKey": p.Key})
	if err != nil {
		return refuse(409, Cut(f.Name+": its plugin could not check the value: "+err.Error(), 300))
	}
	var res struct {
		Valid   bool   `json:"valid"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &res) != nil || !res.Valid {
		msg := strings.TrimSpace(Cut(strings.ToValidUTF8(res.Message, ""), 200))
		if msg == "" {
			msg = "not a valid value"
		}
		return refuse(400, f.Name+": "+msg)
	}
	return nil
}

// pluginCallsPerMinute bounds the runs of one plugin's Work extension a
// person starts.
const pluginCallsPerMinute = 60

// portalFormsPerMinute bounds one customer's plugin form checks.
const portalFormsPerMinute = 10

// Card badges.

// CardBadgesInput names the cards of a project to label.
type CardBadgesInput struct {
	Keys []string `json:"keys"`
}

// CardBadge is one plugin's label on a card.
type CardBadge struct {
	Plugin string `json:"plugin"`
	Text   string `json:"text"`
	Tone   string `json:"tone"`
}

// CardBadges are the badges of each card, by issue key.
type CardBadges struct {
	Badges map[string][]CardBadge `json:"badges"`
	// Problems names plugins whose badges could not be read.
	Problems []string `json:"problems"`
}

var badgeTones = []string{"neutral", "info", "success", "warning", "danger"}

// badgeDeadline bounds asking every plugin for a board's badges; it is a
// variable so tests can shorten it.
var badgeDeadline = 10 * time.Second

// cardBadges asks every plugin granted card badges in a project to label
// cards the caller may browse there (up to 200).
func (m *Module) cardBadges(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	p, _, err := m.project(ctx, v, r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return
	}
	var in CardBadgesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.Keys) > 200 {
		platform.Error(w, 400, "At most 200 cards at a time")
		return
	}
	out := CardBadges{Badges: map[string][]CardBadge{}, Problems: []string{}}
	plugins := m.extensionsFor(ctx, p, "cardBadges")
	if len(plugins) == 0 || len(in.Keys) == 0 || m.PluginCall == nil {
		platform.JSON(w, 200, out)
		return
	}
	keys := []string{}
	for _, k := range in.Keys {
		if k = strings.ToUpper(strings.TrimSpace(k)); issueKeyPat.MatchString(k) && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	// Only the project's issues the caller may see, out of the trash.
	rows, err := m.DB.Query(ctx, `SELECT i.key,t.name,s.name,i.labels,i.summary FROM work_issues i JOIN work_issue_types t ON t.id=i.type_id AND t.tenant_id=i.tenant_id
 JOIN work_statuses s ON s.id=i.status_id AND s.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.project_id=$2::uuid AND i.key=ANY($3) AND i.deleted_at IS NULL AND `+v.sees("i"), tenantOf(ctx), p.ID, keys)
	if err != nil {
		fail(w, err, "Board")
		return
	}
	cards := []map[string]any{}
	known := map[string]bool{}
	for rows.Next() {
		var key, typ, status, summary string
		var labels []string
		if rows.Scan(&key, &typ, &status, &labels, &summary) == nil {
			cards = append(cards, map[string]any{"issueKey": key, "type": typ, "status": status, "labels": labels, "summary": summary})
			known[key] = true
		}
	}
	rows.Close()
	// Every plugin is asked at once, under one overall deadline; a plugin
	// still running when it passes is named in problems.
	type answer struct {
		raw json.RawMessage
		err error
	}
	answers := make([]chan answer, len(plugins))
	dctx, cancel := context.WithTimeout(ctx, badgeDeadline)
	defer cancel()
	for i, plugin := range plugins {
		if len(cards) == 0 {
			break
		}
		if err := m.allow(ctx, v.UserID, "card-badges:"+plugin, pluginCallsPerMinute); err != nil {
			out.Problems = append(out.Problems, plugin+": too many requests")
			continue
		}
		ch := make(chan answer, 1)
		answers[i] = ch
		go func() {
			raw, err := m.PluginCall(dctx, r, plugin, "cardBadges", "", map[string]any{"projectKey": p.Key, "cards": cards})
			ch <- answer{raw, err}
		}()
	}
	for i, plugin := range plugins {
		if answers[i] == nil {
			continue
		}
		var a answer
		select {
		case a = <-answers[i]:
		case <-dctx.Done():
			a = answer{err: dctx.Err()}
		}
		if a.err != nil {
			out.Problems = append(out.Problems, plugin)
			continue
		}
		var res struct {
			Badges map[string]struct {
				Text string `json:"text"`
				Tone string `json:"tone"`
			} `json:"badges"`
		}
		if json.Unmarshal(a.raw, &res) != nil {
			out.Problems = append(out.Problems, plugin)
			continue
		}
		for key, b := range res.Badges {
			// Only cards that were asked about, with short plain text.
			text := strings.TrimSpace(Cut(strings.Join(strings.Fields(strings.ToValidUTF8(b.Text, "")), " "), 20))
			if !known[key] || text == "" {
				continue
			}
			tone := b.Tone
			if !slices.Contains(badgeTones, tone) {
				tone = "neutral"
			}
			out.Badges[key] = append(out.Badges[key], CardBadge{Plugin: plugin, Text: text, Tone: tone})
		}
	}
	platform.JSON(w, 200, out)
}

// Gadgets.

// pluginGadget draws a dashboard's plugin gadget for the person looking:
// they must see the dashboard and browse the gadget's project, where the
// plugin is granted gadgets and extensions show.
func (m *Module) pluginGadget(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	d, err := m.dashboard(ctx, v, r.PathValue("id"))
	if err != nil {
		fail(w, err, "Dashboard")
		return
	}
	i := slices.IndexFunc(d.Gadgets, func(g Gadget) bool { return g.ID == r.PathValue("gadget") && g.Kind == "plugin" })
	if i < 0 {
		platform.Error(w, 404, "Gadget not found")
		return
	}
	g := d.Gadgets[i]
	p, _, err := m.project(ctx, v, g.Project)
	if err != nil {
		platform.Error(w, 404, "This gadget's project is not available to you")
		return
	}
	plugin, id := splitRef(g.Plugin)
	if m.PluginView == nil || !slices.Contains(m.extensionsFor(ctx, p, "gadgets"), plugin) {
		fail(w, errExtensionOff, "Gadget")
		return
	}
	if err := m.allow(ctx, v.UserID, "gadget-plugin:"+plugin, pluginCallsPerMinute); err != nil {
		fail(w, err, "Gadget")
		return
	}
	m.PluginView(w, r, plugin, "gadget", id, map[string]any{"projectKey": p.Key})
}

// Request forms.

// PortalPluginForm is a plugin's form on a request type, as customers see
// it: fields the portal asks for, in the plugin's own field format.
type PortalPluginForm struct {
	Label  string          `json:"label"`
	Fields json.RawMessage `json:"fields"`
}

// requestForm reads a request type's plugin form, when the plugin is
// granted request forms and the desk's project shows extensions.
func (m *Module) requestForm(ctx context.Context, p projectRow, ref string) (*PortalPluginForm, error) {
	if ref == "" {
		return nil, nil
	}
	plugin, id := splitRef(ref)
	if m.PluginForm == nil || !slices.Contains(m.extensionsFor(ctx, p, "requestForms"), plugin) {
		return nil, errExtensionOff
	}
	label, fields, err := m.PluginForm(ctx, plugin, id)
	if err != nil {
		return nil, errExtensionOff
	}
	return &PortalPluginForm{Label: label, Fields: fields}, nil
}

// pluginFormText checks a request's plugin form values with the plugin
// (run for Core, not the customer) and answers them as text for the
// description: "Label: value" lines.
func (m *Module) pluginFormText(ctx context.Context, p projectRow, rt RequestType, values map[string]any) (string, error) {
	form, err := m.requestForm(ctx, p, rt.PluginForm)
	if err != nil || form == nil {
		return "", err
	}
	var fields []struct {
		Name     string `json:"id"`
		Label    string `json:"label"`
		Required bool   `json:"required"`
	}
	_ = json.Unmarshal(form.Fields, &fields)
	kept := map[string]any{}
	var b strings.Builder
	for _, f := range fields {
		v, ok := values[f.Name]
		text := ""
		switch x := v.(type) {
		case string:
			text = x
		case float64, bool:
			b, _ := json.Marshal(x)
			text = string(b)
		case nil:
		default:
			return "", refuse(400, f.Label+": give text, a number or yes or no")
		}
		text = strings.TrimSpace(Cut(strings.ToValidUTF8(text, ""), 2000))
		if text == "" {
			if f.Required {
				return "", refuse(400, nonEmpty(f.Label, f.Name)+" is required")
			}
			continue
		}
		if ok {
			kept[f.Name] = v
		}
		b.WriteString(Cut(nonEmpty(f.Label, f.Name), 80) + ": " + text + "\n")
	}
	plugin, id := splitRef(rt.PluginForm)
	raw, err := m.PluginCall(ctx, nil, plugin, "requestForm", id, map[string]any{"values": kept, "requestType": rt.Name, "projectKey": p.Key})
	if err != nil {
		return "", refuse(409, "The form could not be checked; try again later")
	}
	var res struct {
		Valid   bool   `json:"valid"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &res) != nil || !res.Valid {
		msg := strings.TrimSpace(Cut(strings.ToValidUTF8(res.Message, ""), 200))
		return "", refuse(400, nonEmpty(msg, "The form is not complete"))
	}
	return b.String(), nil
}
