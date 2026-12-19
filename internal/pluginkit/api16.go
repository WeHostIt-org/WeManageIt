package pluginkit

import "strconv"

// Plugin API 16 adds Work extension points beyond issue panels: custom
// field types, board card badges, dashboard gadgets and request-type
// forms. Each is used only where an administrator grants the plugin that
// kind of extension in Work Settings and the project shows plugin
// extensions; every handler is a read handler that runs for the person
// using it and is given only what its kind names below.

// WorkFieldType is a custom field type. Validate, a read handler, gets
// {value, field, projectKey} and answers {valid, message}: Work keeps the
// value as text (up to 255 characters) only when it is valid.
type WorkFieldType struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Validate string `json:"validate"`
}

// WorkCardBadges labels board cards. Source, a read handler, gets
// {projectKey, cards: [{issueKey, type, status, labels, summary}]} (up to
// 200 cards) and answers {badges: {issueKey: {text, tone}}}, text up to
// 20 characters and tone neutral, info, success, warning or danger.
type WorkCardBadges struct {
	Label  string `json:"label"`
	Source string `json:"source"`
}

// WorkGadget is a dashboard gadget drawn from a read handler's blocks,
// as panels are, given {projectKey}.
type WorkGadget struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Source string `json:"source"`
}

// WorkRequestForm is a form a service desk request type can use on the
// support portal: its Fields are asked for and Validate, a read handler,
// gets {values, requestType, projectKey} and answers {valid, message}.
// The values are added to the request's description as text.
type WorkRequestForm struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Fields   []Field `json:"fields"`
	Validate string  `json:"validate"`
}

// requestFormTypes are the field types a request form may ask for.
var requestFormTypes = map[string]bool{"text": true, "textarea": true, "number": true, "select": true, "boolean": true, "email": true, "url": true}

// WorkTones are the tones a card badge may take.
var WorkTones = map[string]bool{"neutral": true, "info": true, "success": true, "warning": true, "danger": true}

// api16Problems checks what API 16 adds.
func (m *Manifest) api16Problems(handler func(where, name, mode string), fields func(where string, list []Field) map[string]Field, bad func(string, ...any)) {
	c := m.Contributes
	if c == nil {
		return
	}
	if (len(c.WorkFieldTypes) > 0 || c.WorkCardBadges != nil || len(c.WorkGadgets) > 0 || len(c.WorkRequestForms) > 0) && m.API < 16 {
		bad("contributes.workFieldTypes, workCardBadges, workGadgets and workRequestForms need api 16")
	}
	if len(c.WorkFieldTypes) > 10 || len(c.WorkGadgets) > 10 || len(c.WorkRequestForms) > 10 {
		bad("contributes: up to 10 Work field types, gadgets and request forms each")
	}
	label := func(where, l string) {
		if l == "" || len(l) > 40 {
			bad("%s: label is required, up to 40 characters", where)
		}
	}
	ids := map[string]bool{}
	for _, f := range c.WorkFieldTypes {
		w := "work field type " + strconv.Quote(f.ID)
		if !tabPattern.MatchString(f.ID) || ids[f.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		ids[f.ID] = true
		label(w, f.Label)
		handler(w+" validate", f.Validate, "read")
	}
	if b := c.WorkCardBadges; b != nil {
		label("contributes.workCardBadges", b.Label)
		handler("contributes.workCardBadges", b.Source, "read")
	}
	ids = map[string]bool{}
	for _, g := range c.WorkGadgets {
		w := "work gadget " + strconv.Quote(g.ID)
		if !tabPattern.MatchString(g.ID) || ids[g.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		ids[g.ID] = true
		label(w, g.Label)
		handler(w, g.Source, "read")
	}
	ids = map[string]bool{}
	for _, f := range c.WorkRequestForms {
		w := "work request form " + strconv.Quote(f.ID)
		if !tabPattern.MatchString(f.ID) || ids[f.ID] {
			bad("%s: ids are unique lowercase letters, digits and hyphens", w)
		}
		ids[f.ID] = true
		label(w, f.Label)
		if len(f.Fields) == 0 || len(f.Fields) > 20 {
			bad("%s: 1 to 20 fields", w)
		}
		fields(w, f.Fields)
		for _, x := range f.Fields {
			// Customers fill these in on the portal: plain answers only,
			// no secrets, files or handlers run for them.
			if !requestFormTypes[x.Type] || x.OptionsFrom != "" || len(x.Fields) > 0 {
				bad("%s: field %q is text, textarea, number, select, boolean, email or url, without optionsFrom", w, x.ID)
			}
		}
		handler(w+" validate", f.Validate, "read")
	}
}

// grants16 lists the Work places API 16 adds for consent, one key each:
// work-field-type:<id>, work-card-badges, work-gadget:<id> and
// work-request-form:<id>. Each is still used only where an administrator
// grants it in Work Settings. The web's Marketplace lists the same
// (grants.ts, grants.parity.json).
func (m *Manifest) grants16() []string {
	out := []string{}
	c := m.Contributes
	if c == nil || m.API < 16 {
		return out
	}
	for _, f := range c.WorkFieldTypes {
		out = append(out, "work-field-type:"+f.ID)
	}
	if c.WorkCardBadges != nil {
		out = append(out, "work-card-badges")
	}
	for _, g := range c.WorkGadgets {
		out = append(out, "work-gadget:"+g.ID)
	}
	for _, f := range c.WorkRequestForms {
		out = append(out, "work-request-form:"+f.ID)
	}
	return out
}
