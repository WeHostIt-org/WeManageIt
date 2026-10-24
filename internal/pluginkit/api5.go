package pluginkit

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// Plugin API 5 adds what the NetBird and authentik plugins worked around:
// multi-select, repeatable, code and file fields, fields shown only for
// some values and started at a row's values, results that open blocks or
// show a secret once, tables paged and searched by their source, tabs and
// sections that depend on what the connected service offers, link
// columns and alert levels read from an event. See
// docs/design/plugin-api-5.md.

// SearchMode is a table's search: "" (none), "local" (written true: Core
// filters the loaded rows) or "server" (the source gets query, API 5).
type SearchMode string

const (
	SearchLocal  SearchMode = "local"
	SearchServer SearchMode = "server"
)

// UnmarshalJSON takes true and false as API 1 to 4 wrote them, or a mode.
func (s *SearchMode) UnmarshalJSON(b []byte) error {
	switch string(b) {
	case "true":
		*s = SearchLocal
	case "false", "null":
		*s = ""
	default:
		var v string
		if json.Unmarshal(b, &v) != nil {
			return errors.New(`search is true or "server"`)
		}
		*s = SearchMode(v)
	}
	return nil
}

// MarshalJSON writes local search as true, so manifests from before API 5
// keep their digest.
func (s SearchMode) MarshalJSON() ([]byte, error) {
	if s == SearchLocal {
		return []byte("true"), nil
	}
	return json.Marshal(string(s))
}

// Match is the values a field's when accepts for another field: one value
// or a list, compared as text (booleans as "true" and "false").
type Match []string

func (x *Match) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	list, isList := v.([]any)
	if !isList {
		list = []any{v}
	}
	out := Match{}
	for _, e := range list {
		s, ok := matchText(e)
		if !ok {
			return errors.New("when values are text, numbers, true or false, or a list of them")
		}
		out = append(out, s)
	}
	*x = out
	return nil
}

func matchText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// CodeLanguages are the languages of code fields.
var CodeLanguages = []string{"python", "yaml", "json", "javascript", "shell", "sql", "text", "hujson"}

// Thens are what follows a table action (API 5) or a block action.
var Thens = []string{"refresh", "open", "replace", "none"}

// MaxFileField bounds a file field: it travels as base64 inside a call's
// 2 MiB request.
const MaxFileField = 1 << 20

// fieldTypes5 are the field types API 5 adds.
var fieldTypes5 = map[string]bool{"list": true, "code": true, "file": true}

// LevelFor is the level of the alert an event raises, read from its data
// with LevelFrom (API 5); "" means the event raises none.
func (a EventAlert) LevelFor(data json.RawMessage) string {
	if a.LevelFrom == "" {
		return a.Level
	}
	fallback := a.Level
	if fallback == "" {
		fallback = "warning"
	}
	var d map[string]any
	_ = json.Unmarshal(data, &d)
	v, _ := matchText(d[a.LevelFrom])
	if l, ok := a.Map[v]; ok {
		if l == "none" {
			return ""
		}
		return l
	}
	if contains(AlertLevels, v) {
		return v
	}
	return fallback
}

// fieldProblems5 checks a field's API 5 types and properties. where is the
// field list's place (connection, a filter, a Flow step input, a form or a
// dialog) and earlier the fields before it in its list, which when may
// name.
func (m *Manifest) fieldProblems5(where, w string, f Field, earlier map[string]Field, handler func(where, name, mode string), fields func(string, []Field) map[string]Field, bad func(string, ...any)) {
	if !fieldTypes5[f.Type] && !f.Multiple && !f.Search && f.OptionsArgs == nil && f.When == nil && f.Fields == nil &&
		f.Min == 0 && f.Max == 0 && f.Language == "" && f.Accept == "" && f.MaxBytes == 0 {
		return
	}
	if m.API < 5 {
		bad("%s: list, code and file fields, and multiple, search, optionsArgs, when, fields, min, max, language, accept and maxBytes, need api 5", w)
		return
	}
	if where == "connection" {
		// API 6 allows lists, multiple selects and when (api6.go).
		m.connectionFieldProblems6(w, f, earlier, bad)
		return
	}
	filter, step := strings.HasSuffix(where, " filter"), strings.Contains(where, "flow step")
	if (f.Multiple && f.Type != "select" && f.Type != "cidr") || (f.Search && f.Type != "select") {
		bad("%s: multiple and search are for select fields (and multiple for cidr fields)", w)
	}
	if f.Search && f.OptionsFrom == "" {
		bad("%s: search needs optionsFrom: the handler gets the query", w)
	}
	if f.OptionsArgs != nil && f.OptionsFrom == "" {
		bad("%s: optionsArgs are the optionsFrom handler's input", w)
	}
	if f.Multiple && f.Default != nil {
		if _, ok := f.Default.([]any); !ok {
			bad("%s: a multiple select's default is a list of values", w)
		}
	}
	if len(f.When) > 5 {
		bad("%s: when names up to 5 fields", w)
	}
	for id, values := range f.When {
		o, ok := earlier[id]
		switch {
		case !ok || id == f.ID:
			bad("%s: when names a field earlier in the same list, not %q", w, id)
		case o.Type == "list" || o.Type == "file":
			bad("%s: when cannot depend on the list or file field %q", w, id)
		case len(values) == 0 || len(values) > 20:
			bad("%s: when gives 1-20 values for %q", w, id)
		}
	}
	if f.Type != "list" && (f.Fields != nil || f.Min != 0 || f.Max != 0) {
		bad("%s: fields, min and max are for list fields", w)
	}
	if f.Type != "code" && f.Language != "" {
		bad("%s: language is for code fields", w)
	}
	if f.Type != "file" && (f.Accept != "" || f.MaxBytes != 0) {
		bad("%s: accept and maxBytes are for file fields", w)
	}
	switch f.Type {
	case "list":
		if filter {
			bad("%s: a list cannot be a table filter", w)
		}
		if len(f.Fields) == 0 || len(f.Fields) > 20 {
			bad("%s: a list has 1-20 fields per item", w)
		}
		nested := false
		for _, x := range f.Fields {
			nested = nested || x.Type == "list" || x.Type == "file"
		}
		if nested {
			bad("%s: a list's items cannot hold lists or files", w)
		} else {
			fields(where+" list "+strconv.Quote(f.ID), f.Fields)
		}
		if f.Min < 0 || f.Max < 0 || f.Max > 100 || (f.Max > 0 && f.Min > f.Max) {
			bad("%s: min and max are 0-100, with min up to max", w)
		}
	case "code":
		if f.Language != "" && !contains(CodeLanguages, f.Language) {
			bad("%s: language is one of %s", w, strings.Join(CodeLanguages, ", "))
		}
		if f.Language == "hujson" && m.API < 6 {
			bad("%s: language hujson needs api 6", w)
		}
	case "file":
		if filter || step {
			bad("%s: file fields are for action dialogs and forms", w)
		}
		if f.MaxBytes < 0 || f.MaxBytes > MaxFileField {
			bad("%s: maxBytes is up to %d (1 MiB)", w, MaxFileField)
		}
		if len(f.Accept) > 200 {
			bad("%s: accept is up to 200 characters", w)
		}
	}
}

// viewProblems5 checks a section's API 5 properties.
func (m *Manifest) viewProblems5(w string, v View, handler func(where, name, mode string), bad func(string, ...any)) {
	m.requiresProblems(w, v.Requires, bad)
	switch v.Search {
	case "", SearchLocal:
	case SearchServer:
		if v.Type != "table" || m.API < 5 {
			bad(`%s: search "server" is for tables, with api 5`, w)
		}
	default:
		bad(`%s: search is true or "server"`, w)
	}
	if v.Paging != "" && (v.Type != "table" || v.Paging != "server" || m.API < 5) {
		bad(`%s: paging is "server", for tables, with api 5`, w)
	}
	if v.PageSize != 0 && (v.Paging == "" || v.PageSize < 10 || v.PageSize > 500) {
		bad("%s: pageSize is 10-500, for paged tables", w)
	}
	if v.Values != "" {
		handler(w+" values", v.Values, "read")
		if v.Type != "form" || m.API < 5 {
			bad("%s: values is a form's read handler, with api 5", w)
		}
	}
	if v.Danger || v.Confirm != "" {
		if v.Type != "form" || m.API < 5 {
			bad("%s: danger and confirm are for forms (as for actions), with api 5", w)
		}
		if len(v.Confirm) > 300 {
			bad("%s: confirm is up to 300 characters", w)
		}
	}
	for _, c := range append(append([]Column{}, v.Columns...), v.Items...) {
		if c.Format == "link" && m.API < 5 {
			bad("%s column %q: format link needs api 5", w, c.Key)
		}
	}
}

// requiresProblems checks a tab's or section's capability flag.
func (m *Manifest) requiresProblems(w, flag string, bad func(string, ...any)) {
	if flag == "" {
		return
	}
	if m.API < 5 || m.Page == nil || m.Page.Capabilities == "" {
		bad("%s: requires needs the page's capabilities handler, with api 5", w)
	}
	if !namePattern.MatchString(strings.TrimPrefix(flag, "!")) {
		bad("%s: requires is a capability flag, or !flag, of letters, digits and _", w)
	}
}

// actionProblems5 checks a table action's then and values. row is false
// for toolbar actions, which have no row to start from; fields are the
// action's own.
func (m *Manifest) actionProblems5(w string, a Action, row bool, fields map[string]Field, bad func(string, ...any)) {
	if a.Then == "" && a.Values == nil {
		return
	}
	if m.API < 5 {
		bad("%s: then and values need api 5", w)
		return
	}
	if a.Then != "" && !contains(Thens, a.Then) {
		bad("%s: then is %s", w, strings.Join(Thens, ", "))
	}
	if a.Values != nil && !row {
		bad("%s: values are for row actions: they start its fields at the row's values", w)
	}
	for id, key := range a.Values {
		f, ok := fields[id]
		switch {
		case !ok || key == "":
			bad("%s: values maps the action's field ids to row keys", w)
		case f.Type == "file" || f.Type == "secret":
			bad("%s field %q: a %s field cannot start at a row value", w, id, f.Type)
		}
	}
}

// alertProblems checks an event's alert: a level, or (API 5) a level read
// from its data.
func (m *Manifest) alertProblems(w string, a *EventAlert, data []Output, bad func(string, ...any)) {
	if a.LevelFrom == "" && a.Map == nil {
		if !contains(AlertLevels, a.Level) {
			bad("%s: alert level is info, warning or critical", w)
		}
		return
	}
	if m.API < 5 {
		bad("%s: alert levelFrom and map need api 5", w)
	}
	if a.Level != "" && !contains(AlertLevels, a.Level) {
		bad("%s: alert level, the fallback, is info, warning or critical", w)
	}
	if !namePattern.MatchString(a.LevelFrom) {
		bad("%s: alert levelFrom names a key of the event's data", w)
	}
	if len(data) > 0 {
		found := false
		for _, o := range data {
			found = found || o.Key == a.LevelFrom
		}
		if !found {
			bad("%s: alert levelFrom %q is not one of the event's fields", w, a.LevelFrom)
		}
	}
	if len(a.Map) > 20 {
		bad("%s: alert map has up to 20 values", w)
	}
	for k, l := range a.Map {
		if len(k) > 60 || (l != "none" && !contains(AlertLevels, l)) {
			bad("%s: alert map turns values (up to 60 characters) into info, warning, critical or none", w)
		}
	}
}

// Describe names the level an event's alert has, or where it comes from,
// for reviews.
func (a EventAlert) Describe() string {
	if a.LevelFrom == "" {
		return a.Level
	}
	return "level from " + a.LevelFrom
}
