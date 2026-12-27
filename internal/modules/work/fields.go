package work

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// FieldTypes are the custom field types.
var FieldTypes = []string{"text", "longtext", "number", "date", "datetime", "select", "multiselect", "cascading", "user", "group",
	"label", "checkbox", "url", "version", "asset", "alert", "runbook", "money", "duration", "plugin", "calculated"}

// Option is a choice of a select, multi-select, checkbox or cascading
// field; a cascading field's options hold their second-level choices.
type Option struct {
	ID       string   `json:"id"`
	Value    string   `json:"value"`
	Disabled bool     `json:"disabled,omitempty"`
	Children []Option `json:"children,omitempty"`
}

// Validation narrows a field's values: numbers, money and durations
// between min and max; text at most maxLength characters.
type Validation struct {
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	MaxLength int      `json:"maxLength,omitempty"`
}

// Field is a custom field. Its context is the projects and issue types it
// applies to (empty: all). Required fields need a value when an issue they
// apply to is created; the default fills them when none is given.
// viewAccess and editAccess say who sees and changes its values: everyone
// who may browse (or edit) the issue, or project administrators only.
type Field struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Type        string          `json:"type"`
	Options     []Option        `json:"options"`
	ProjectIDs  []string        `json:"projectIds"`
	TypeIDs     []string        `json:"typeIds"`
	Default     json.RawMessage `json:"default,omitempty"`
	Required    bool            `json:"required"`
	Validation  Validation      `json:"validation"`
	ViewAccess  string          `json:"viewAccess"`
	EditAccess  string          `json:"editAccess"`
	Position    int             `json:"position"`
	Archived    bool            `json:"archived"`
	Version     int             `json:"version"`
	// PluginType names a plugin field type (plugin/type) for type plugin.
	PluginType string `json:"pluginType,omitempty"`
	// OwnerID is the project it belongs to; empty when it is shared.
	OwnerID string `json:"ownerProjectId"`
	// Formula is a calculated field's, with fields' names in braces.
	Formula string `json:"formula,omitempty"`
	// formula is Formula as stored, with fields' IDs.
	formula string
}

// FieldInput creates or changes a custom field (administrators). A field's
// type does not change once created.
type FieldInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Type        string          `json:"type"`
	Options     []Option        `json:"options"`
	ProjectIDs  []string        `json:"projectIds"`
	TypeIDs     []string        `json:"typeIds"`
	Default     json.RawMessage `json:"default"`
	Required    bool            `json:"required"`
	Validation  Validation      `json:"validation"`
	ViewAccess  string          `json:"viewAccess"`
	EditAccess  string          `json:"editAccess"`
	Position    int             `json:"position"`
	Archived    bool            `json:"archived"`
	Version     int             `json:"version"`
	// PluginType names a plugin's field type (plugin/type) for type
	// plugin; it does not change once created.
	PluginType string `json:"pluginType,omitempty"`
	// OwnerID makes the field one project's own when creating; it does not
	// change after, and projectIds then names that project alone.
	OwnerID string `json:"ownerProjectId,omitempty"`
	// Formula is a calculated field's, with fields' names in braces.
	Formula string `json:"formula,omitempty"`
}

func (f Field) appliesTo(projectID, typeID string) bool {
	return (len(f.ProjectIDs) == 0 || slices.Contains(f.ProjectIDs, projectID)) && (len(f.TypeIDs) == 0 || slices.Contains(f.TypeIDs, typeID))
}

func (f Field) visible(can Can) bool {
	return f.ViewAccess != "administer" || can["administer"]
}

func (f Field) editable(can Can) bool {
	return f.Type != "calculated" && ((f.EditAccess == "administer" && can["administer"]) || (f.EditAccess != "administer" && can["edit_fields"]))
}

// settable says whether a person may give the field a value: when
// creating, Create Issues is enough for fields anyone may edit.
func (f Field) settable(can Can, create bool) bool {
	return f.editable(can) || (create && f.Type != "calculated" && f.EditAccess != "administer" && can["create"])
}

func (m *Module) fields(ctx context.Context) ([]Field, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,name,description,type,options,COALESCE((SELECT array_agg(x::text) FROM unnest(project_ids) x),'{}'),
 COALESCE((SELECT array_agg(x::text) FROM unnest(type_ids) x),'{}'),default_value,required,validation,view_access,edit_access,position,archived,version,plugin_type,COALESCE(project_id::text,''),formula
 FROM work_field_defs WHERE tenant_id=$1 ORDER BY position,name`, tenantOf(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Field{}
	for rows.Next() {
		var f Field
		var opts, val []byte
		var def []byte
		if err := rows.Scan(&f.ID, &f.Name, &f.Description, &f.Type, &opts, &f.ProjectIDs, &f.TypeIDs, &def, &f.Required, &val, &f.ViewAccess, &f.EditAccess, &f.Position, &f.Archived, &f.Version, &f.PluginType, &f.OwnerID, &f.formula); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(opts, &f.Options)
		_ = json.Unmarshal(val, &f.Validation)
		if f.Options == nil {
			f.Options = []Option{}
		}
		if len(def) > 0 && string(def) != "null" {
			f.Default = def
		}
		out = append(out, f)
	}
	finishFields(out)
	return out, rows.Err()
}

func (m *Module) listFields(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if err := m.ensure(ctx); err != nil {
		fail(w, err, "Fields")
		return
	}
	list, err := m.fields(ctx)
	if err != nil {
		fail(w, err, "Fields")
		return
	}
	v := m.viewer(r)
	if v.Admin {
		platform.JSON(w, 200, list)
		return
	}
	cans, _, err := m.browsable(ctx, v)
	if err != nil {
		fail(w, err, "Fields")
		return
	}
	platform.JSON(w, 200, readable(list, cans))
}

// readable keeps the fields of projects the reader may browse, naming only
// those projects, and leaves out the default of a field whose values the
// reader may not see in any of them.
func readable(list []Field, cans map[string]Can) []Field {
	out := []Field{}
	for _, f := range list {
		projects := []string{}
		seen := false
		for id, can := range cans {
			if len(f.ProjectIDs) > 0 && !slices.Contains(f.ProjectIDs, id) {
				continue
			}
			if len(f.ProjectIDs) > 0 {
				projects = append(projects, id)
			}
			seen = seen || f.visible(can)
		}
		if len(f.ProjectIDs) > 0 && len(projects) == 0 {
			continue
		}
		slices.Sort(projects)
		f.ProjectIDs = projects
		if !seen {
			f.Default = nil
		}
		out = append(out, f)
	}
	return out
}

var (
	optionIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

func (m *Module) fieldInput(ctx context.Context, in FieldInput, existing *Field) (FieldInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "Name"); err != nil {
		return in, err
	}
	if in.Name == "" {
		return in, refuse(400, "Name is required")
	}
	if in.Description, err = clean(in.Description, 500, "Description"); err != nil {
		return in, err
	}
	if existing != nil {
		in.Type, in.PluginType, in.OwnerID = existing.Type, existing.PluginType, existing.OwnerID
	}
	if in.OwnerID != "" {
		in.ProjectIDs = []string{in.OwnerID}
	}
	if in.Type == "plugin" {
		// The plugin is checked when values are set, where it must be
		// granted field types in the project.
		if !pluginRef.MatchString(in.PluginType) {
			return in, refuse(400, "pluginType names a plugin's field type, such as example-plugin/serial")
		}
	} else {
		in.PluginType = ""
	}
	if !slices.Contains(FieldTypes, in.Type) {
		return in, refuse(400, "type must be one of "+strings.Join(FieldTypes, ", "))
	}
	if in.ViewAccess == "" {
		in.ViewAccess = "browse"
	}
	if in.EditAccess == "" {
		in.EditAccess = "edit"
	}
	if !slices.Contains([]string{"browse", "administer"}, in.ViewAccess) || !slices.Contains([]string{"edit", "administer"}, in.EditAccess) {
		return in, refuse(400, "viewAccess must be browse or administer; editAccess edit or administer")
	}
	if in.Type == "calculated" {
		in.Required, in.Default, in.Validation = false, nil, Validation{}
		if in.Formula, err = m.checkFormula(ctx, in); err != nil {
			return in, err
		}
	} else {
		in.Formula = ""
	}
	hasOptions := slices.Contains([]string{"select", "multiselect", "checkbox", "cascading"}, in.Type)
	if !hasOptions {
		in.Options = []Option{}
	}
	if hasOptions && len(in.Options) == 0 {
		return in, refuse(400, "A choice field needs at least one option")
	}
	if len(in.Options) > 200 {
		return in, refuse(400, "At most 200 options")
	}
	ids := map[string]bool{}
	var checkOptions func(list []Option, depth int) error
	checkOptions = func(list []Option, depth int) error {
		for i := range list {
			o := &list[i]
			if o.Value, err = line(o.Value, 100, "Option"); err != nil {
				return err
			}
			if o.Value == "" {
				return refuse(400, "An option needs a value")
			}
			if o.ID == "" {
				o.ID = slug(o.Value)
			}
			if !optionIDPattern.MatchString(o.ID) || ids[o.ID] {
				return refuse(400, "Option IDs must be unique lowercase letters, digits and hyphens")
			}
			ids[o.ID] = true
			if depth == 1 && len(o.Children) > 0 {
				return refuse(400, "Cascading fields have two levels")
			}
			if in.Type != "cascading" && len(o.Children) > 0 {
				return refuse(400, "Only cascading fields have second-level options")
			}
			if len(o.Children) > 100 {
				return refuse(400, "At most 100 options under one option")
			}
			if err := checkOptions(o.Children, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := checkOptions(in.Options, 0); err != nil {
		return in, err
	}
	// Existing option IDs stay: values name them.
	if existing != nil {
		var keep func(list []Option) error
		keep = func(list []Option) error {
			for _, o := range list {
				if !ids[o.ID] {
					return refuse(409, "Option "+o.Value+" cannot be removed; mark it disabled instead")
				}
				if err := keep(o.Children); err != nil {
					return err
				}
			}
			return nil
		}
		if err := keep(existing.Options); err != nil {
			return in, err
		}
	}
	if len(in.ProjectIDs) > 200 || len(in.TypeIDs) > 50 {
		return in, refuse(400, "Too many projects or issue types")
	}
	for _, list := range [][]string{in.ProjectIDs, in.TypeIDs} {
		for _, id := range list {
			if !uuidPattern.MatchString(id) {
				return in, refuse(400, "Projects and issue types are named by ID")
			}
		}
	}
	if in.ProjectIDs == nil {
		in.ProjectIDs = []string{}
	}
	if in.TypeIDs == nil {
		in.TypeIDs = []string{}
	}
	v := in.Validation
	if v.Min != nil && v.Max != nil && *v.Min > *v.Max {
		return in, refuse(400, "validation min is above max")
	}
	if v.MaxLength < 0 || v.MaxLength > 65536 {
		return in, refuse(400, "validation maxLength must be between 0 and 65536")
	}
	if len(in.Default) > 0 && string(in.Default) != "null" {
		f := Field{Type: in.Type, Options: in.Options, Validation: in.Validation}
		// Defaults that name other rows (people, versions, assets) would be
		// checked against one project only; they are not offered.
		if slices.Contains([]string{"user", "group", "version", "asset", "alert", "runbook", "plugin"}, in.Type) {
			return in, refuse(400, "Fields of this type have no default")
		}
		if _, err := f.normalize(in.Default); err != nil {
			return in, refuse(400, "The default is not a valid value: "+err.Error())
		}
	} else {
		in.Default = nil
	}
	return in, nil
}

func (m *Module) createField(w http.ResponseWriter, r *http.Request) {
	m.saveOwned(w, r, "Field", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in FieldInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		if err := m.mayOwn(ctx, m.viewer(r), in.OwnerID); err != nil {
			return nil, err
		}
		in, err := m.fieldInput(ctx, in, nil)
		if err != nil {
			return nil, err
		}
		if err := roomForOwned(ctx, tx, "work_field_defs", in.OwnerID); err != nil {
			return nil, err
		}
		opts, _ := json.Marshal(in.Options)
		val, _ := json.Marshal(in.Validation)
		_, err = tx.Exec(ctx, `INSERT INTO work_field_defs(tenant_id,id,name,description,type,options,project_ids,type_ids,default_value,required,validation,view_access,edit_access,position,archived,created_by,plugin_type,project_id,formula)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,NULLIF($18,'')::uuid,$19)`, tenantOf(ctx), id, in.Name, in.Description, in.Type, opts, in.ProjectIDs, in.TypeIDs,
			nullJSON(in.Default), in.Required, val, in.ViewAccess, in.EditAccess, in.Position, in.Archived, platform.ContextUser(ctx).Username, in.PluginType, in.OwnerID, in.Formula)
		return in, err
	}, "work.field.create")
}

func (m *Module) updateField(w http.ResponseWriter, r *http.Request) {
	m.saveOwned(w, r, "Field", func(ctx context.Context, tx pgx.Tx, id string) (any, error) {
		var in FieldInput
		if err := decodeInto(r, &in); err != nil {
			return nil, err
		}
		if err := m.mayChange(ctx, tx, r, "work_field_defs", id); err != nil {
			return nil, err
		}
		list, err := m.fields(ctx)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(list, func(f Field) bool { return f.ID == id })
		if i < 0 {
			return nil, errNotFound
		}
		if in, err = m.fieldInput(ctx, in, &list[i]); err != nil {
			return nil, err
		}
		opts, _ := json.Marshal(in.Options)
		val, _ := json.Marshal(in.Validation)
		tag, err := tx.Exec(ctx, `UPDATE work_field_defs SET name=$3,description=$4,options=$5,project_ids=$6,type_ids=$7,default_value=$8,required=$9,validation=$10,
 view_access=$11,edit_access=$12,position=$13,archived=$14,formula=$16,version=version+1,updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND version=$15`,
			tenantOf(ctx), id, in.Name, in.Description, opts, in.ProjectIDs, in.TypeIDs, nullJSON(in.Default), in.Required, val, in.ViewAccess, in.EditAccess, in.Position, in.Archived, in.Version, in.Formula)
		if err == nil && tag.RowsAffected() == 0 {
			return nil, refuse(409, "Someone changed this field; reload it and try again")
		}
		return in, err
	}, "work.field.update")
}

func nullJSON(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return []byte(b)
}

// stored is a field value as kept: its JSON and the typed columns that
// indexes and sorting use.
type stored struct {
	value []byte
	text  *string
	num   *float64
	date  *time.Time
	// refs are IDs the caller must be allowed to name (people, groups,
	// versions, assets, alerts, runbooks), checked by the caller.
	refs []string
}

// normalize checks a value against the field and returns it as stored; a
// JSON null or empty value is nil (no value).
func (f Field) normalize(raw json.RawMessage) (*stored, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	s := &stored{}
	text := func(v string) { s.text = &v }
	num := func(v float64) { s.num = &v }
	bounds := func(v float64) error {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return refuse(400, "not a number")
		}
		if f.Validation.Min != nil && v < *f.Validation.Min {
			return refuse(400, "below the lowest value allowed")
		}
		if f.Validation.Max != nil && v > *f.Validation.Max {
			return refuse(400, "above the highest value allowed")
		}
		return nil
	}
	var out any
	switch f.Type {
	case "plugin":
		// Text checked by its plugin when set on an issue (checkRefs):
		// the ref marks it, so paths that set values without a person
		// (automation, imports) leave it alone.
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects text")
		}
		v, err := line(v, 255, f.Name)
		if err != nil {
			return nil, err
		}
		if v == "" {
			return nil, nil
		}
		out = v
		text(v)
		s.refs = []string{"plugin"}
	case "text", "longtext", "url":
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects text")
		}
		max := 255
		if f.Type == "longtext" {
			max = 32768
		}
		if f.Type == "url" {
			max = 2000
		}
		if f.Validation.MaxLength > 0 && f.Validation.MaxLength < max {
			max = f.Validation.MaxLength
		}
		var err error
		if f.Type == "longtext" {
			v, err = clean(v, max, f.Name)
		} else {
			v, err = line(v, max, f.Name)
		}
		if err != nil {
			return nil, err
		}
		if v == "" {
			return nil, nil
		}
		if f.Type == "url" {
			u, err := url.Parse(v)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
				return nil, refuse(400, "expects an http or https address")
			}
		}
		out = v
		if utf8.RuneCountInString(v) > 255 {
			text(Cut(v, 255))
		} else {
			text(v)
		}
	case "number", "duration":
		var v float64
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects a number")
		}
		if f.Type == "duration" && (v < 0 || v != math.Trunc(v)) {
			return nil, refuse(400, "expects whole minutes")
		}
		if err := bounds(v); err != nil {
			return nil, err
		}
		out = v
		num(v)
	case "money":
		var v struct {
			Amount   float64 `json:"amount"`
			Currency string  `json:"currency"`
		}
		if json.Unmarshal(raw, &v) != nil || !currencyPattern.MatchString(v.Currency) {
			return nil, refuse(400, "expects an amount and a three-letter currency")
		}
		if err := bounds(v.Amount); err != nil {
			return nil, err
		}
		out = v
		num(v.Amount)
		text(v.Currency)
	case "date", "datetime":
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects a date")
		}
		layout := "2006-01-02"
		if f.Type == "datetime" {
			layout = time.RFC3339
		}
		t, err := time.Parse(layout, v)
		if err != nil {
			return nil, refuse(400, "expects a date as "+map[bool]string{true: "2006-01-02T15:04:05Z07:00", false: "2006-01-02"}[f.Type == "datetime"])
		}
		t = t.UTC()
		s.date = &t
		if f.Type == "date" {
			out = t.Format("2006-01-02")
		} else {
			out = t.Format(time.RFC3339)
		}
	case "select":
		var v string
		if json.Unmarshal(raw, &v) != nil || !f.hasOption(v, "") {
			return nil, refuse(400, "expects one of the field's options")
		}
		out = v
		text(v)
	case "multiselect", "checkbox":
		var v []string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects a list of the field's options")
		}
		v = unique(v)
		for _, o := range v {
			if !f.hasOption(o, "") {
				return nil, refuse(400, "expects a list of the field's options")
			}
		}
		if len(v) == 0 {
			return nil, nil
		}
		out = v
		text(strings.Join(v, ","))
	case "cascading":
		var v struct {
			Parent string `json:"parent"`
			Child  string `json:"child"`
		}
		if json.Unmarshal(raw, &v) != nil || !f.hasOption(v.Parent, "") || (v.Child != "" && !f.hasOption(v.Child, v.Parent)) {
			return nil, refuse(400, "expects an option and, optionally, one of its second-level options")
		}
		out = v
		text(v.Parent + "/" + v.Child)
	case "label":
		var v []string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects a list of labels")
		}
		v = unique(v)
		if len(v) > 20 {
			return nil, refuse(400, "at most 20 labels")
		}
		for _, l := range v {
			if !labelPattern.MatchString(l) {
				return nil, refuse(400, "labels are letters, digits and _ . : / + - without spaces")
			}
		}
		if len(v) == 0 {
			return nil, nil
		}
		out = v
		text(strings.Join(v, ","))
	case "user", "group", "version", "asset", "alert", "runbook":
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return nil, refuse(400, "expects an ID")
		}
		v = strings.TrimSpace(v)
		if v == "" {
			return nil, nil
		}
		if !refPattern.MatchString(v) {
			return nil, refuse(400, "expects an ID")
		}
		out = v
		text(v)
		s.refs = []string{v}
	default:
		return nil, refuse(400, "unknown field type")
	}
	s.value, _ = json.Marshal(out)
	return s, nil
}

func (f Field) hasOption(id, parent string) bool {
	for _, o := range f.Options {
		if parent == "" && o.ID == id {
			return !o.Disabled
		}
		if parent != "" && o.ID == parent {
			for _, c := range o.Children {
				if c.ID == id {
					return !c.Disabled
				}
			}
		}
	}
	return false
}

func unique(list []string) []string {
	out := []string{}
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 40 {
		s = strings.Trim(s[:40], "-")
	}
	if s == "" {
		return "option"
	}
	return s
}
