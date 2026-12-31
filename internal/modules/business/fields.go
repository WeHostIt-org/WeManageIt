package business

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Values are what a record says in the workspace's own fields, by the
// field's ID. A choice is its ID, several are joined with commas, yes is
// "true", a person is their ID in the directory. An empty field is absent.
type Values map[string]string

// Choice is one of a field's choices.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FieldInput is a field someone adds to the workspace's records.
type FieldInput struct {
	// Target is company, contact, deal or person, and stays.
	Target string `json:"target"`
	Name   string `json:"name"`
	// Kind is text, number, date, yesno, one, many, link or person, and
	// stays.
	Kind string `json:"kind"`
	// Choices are for one and many. A new one has no ID.
	Choices []Choice `json:"choices"`
	// InTable shows it as a column.
	InTable bool `json:"inTable"`
	// Required asks for it whenever someone saves the record's form.
	Required bool `json:"required"`
	Revision int  `json:"revision"`
}

// Field is a field with how many records say something in it.
type Field struct {
	ID string `json:"id"`
	FieldInput
	Used int `json:"used"`
}

// FieldList is every field the caller may see.
type FieldList struct {
	Fields []Field `json:"fields"`
}

const (
	mostFields  = 50
	mostChoices = 200
)

// fieldTables are where the values of each target are.
var fieldTables = map[string]string{"company": "business_companies", "contact": "business_contacts", "deal": "business_deals", "person": "business_people"}

var fieldKinds = []string{"text", "number", "date", "yesno", "one", "many", "link", "person"}

var numberText = regexp.MustCompile(`^-?[0-9]{1,15}(\.[0-9]{1,6})?$`)

// fields are a target's, in the order they were added; "" is every one.
func fields(ctx context.Context, q querier, target string) ([]Field, error) {
	rows, err := q.Query(ctx, `SELECT id::text,target,name,kind,choices,in_table,required,revision FROM business_fields WHERE tenant_id=$1 AND ($2='' OR target=$2) ORDER BY created_at,id`, owner(ctx), target)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Field, error) {
		var f Field
		return f, row.Scan(&f.ID, &f.Target, &f.Name, &f.Kind, &f.Choices, &f.InTable, &f.Required, &f.Revision)
	})
}

// fieldRight is what someone needs to read or change a target's fields.
func fieldRight(target string, change bool) string {
	switch {
	case target == "person" && change:
		return PeopleManage
	case target == "person":
		return PeopleRead
	case change:
		return CustomersManage
	}
	return CustomersRead
}

func (m *Module) listFields(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := fields(ctx, m.DB, "")
	if err != nil {
		return nil, err
	}
	used := map[string]int{}
	for _, table := range fieldTables {
		rows, err := m.DB.Query(ctx, `SELECT k,count(*)::int FROM `+table+`,jsonb_object_keys(fields) k WHERE tenant_id=$1 GROUP BY k`, owner(ctx))
		if err != nil {
			return nil, err
		}
		var id string
		var n int
		if _, err = pgx.ForEachRow(rows, []any{&id, &n}, func() error { used[id] = n; return nil }); err != nil {
			return nil, err
		}
	}
	out := FieldList{Fields: []Field{}}
	for _, f := range list {
		if m.may(r, fieldRight(f.Target, false)) {
			f.Used = used[f.ID]
			out.Fields = append(out.Fields, f)
		}
	}
	return out, nil
}

func (f *FieldInput) check() error {
	if err := tidyAll(tidy{"The name", &f.Name, 60}); err != nil {
		return err
	}
	if f.Name == "" {
		return bad("Give the field a name")
	}
	if fieldTables[f.Target] == "" {
		return bad("A field is for a company, contact, deal or person")
	}
	if !slices.Contains(fieldKinds, f.Kind) {
		return bad("kind is text, number, date, yesno, one, many, link or person")
	}
	if f.Kind != "one" && f.Kind != "many" {
		f.Choices = []Choice{}
		return nil
	}
	if len(f.Choices) == 0 || len(f.Choices) > mostChoices {
		return bad("A list has 1 to %d choices", mostChoices)
	}
	seen := map[string]bool{}
	for i := range f.Choices {
		c := &f.Choices[i]
		if err := tidyAll(tidy{"A choice", &c.Name, 80}); err != nil {
			return err
		}
		if c.Name == "" || seen[key(c.Name)] || c.ID != "" && seen["#"+c.ID] {
			return bad("Each choice needs a name of its own")
		}
		seen[key(c.Name)], seen["#"+c.ID] = true, true
	}
	return nil
}

func (m *Module) saveField(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[FieldInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("field")
	if !m.may(r, fieldRight(in.Target, true)) {
		return nil, &refusal{403, "This needs the " + labels[fieldRight(in.Target, true)] + " right"}
	}
	var out Field
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		all, err := fields(ctx, tx, in.Target)
		if err != nil {
			return err
		}
		var before *Field
		for i := range all {
			if all[i].ID == id {
				before = &all[i]
			} else if key(all[i].Name) == key(in.Name) {
				return conflict("There is already a field called %s", in.Name)
			}
		}
		// An import finds a column by its name, so a field cannot have the
		// name of one that is there already.
		for _, f := range imports[in.Target].fields {
			if header(f.name) == header(in.Name) || slices.Contains(f.other, header(in.Name)) {
				return conflict("%s is taken by a field that every %s has", in.Name, in.Target)
			}
		}
		if header(in.Name) == "" && in.Target != "deal" {
			return bad("The name needs a letter from a to z or a digit, so that imports can find it")
		}
		gone := []string{}
		switch {
		case id != "" && before == nil:
			return &refusal{404, "Field not found"}
		case before == nil && len(all) >= mostFields:
			return conflict("There are at most %d fields of a kind of record", mostFields)
		case before != nil && before.Revision != in.Revision:
			return errChanged
		case before != nil && before.Kind != in.Kind:
			return conflict("A field keeps its kind")
		case before != nil:
			for _, c := range before.Choices {
				if !slices.ContainsFunc(in.Choices, func(x Choice) bool { return x.ID == c.ID }) {
					gone = append(gone, c.ID)
				}
			}
		}
		for i := range in.Choices {
			c := &in.Choices[i]
			if c.ID == "" {
				c.ID = platform.ID()[:8]
			} else if before == nil || !slices.ContainsFunc(before.Choices, func(x Choice) bool { return x.ID == c.ID }) {
				return bad("The choice %s was not found", c.Name)
			}
		}
		action := "business.field.update"
		if before == nil {
			id, action = platform.ID(), "business.field.create"
			_, err = tx.Exec(ctx, `INSERT INTO business_fields(tenant_id,id,target,name,kind,choices,in_table,required,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$9)`,
				owner(ctx), id, in.Target, in.Name, in.Kind, in.Choices, in.InTable, in.Required, who(r))
		} else {
			_, err = tx.Exec(ctx, `UPDATE business_fields SET name=$3,choices=$4,in_table=$5,required=$6,updated_by=$7,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`,
				owner(ctx), id, in.Name, in.Choices, in.InTable, in.Required, who(r))
		}
		if err != nil {
			return err
		}
		if len(gone) > 0 {
			if err = dropChoices(ctx, tx, fieldTables[in.Target], id, gone); err != nil {
				return err
			}
			if err = dropFilters(ctx, tx, id, gone); err != nil {
				return err
			}
		}
		if all, err = fields(ctx, tx, in.Target); err != nil {
			return err
		}
		out = all[slices.IndexFunc(all, func(f Field) bool { return f.ID == id })]
		if err = tx.QueryRow(ctx, `SELECT count(*)::int FROM `+fieldTables[in.Target]+` WHERE tenant_id=$1 AND fields->>$2 IS NOT NULL`, owner(ctx), id).Scan(&out.Used); err != nil {
			return err
		}
		if before == nil {
			return audit(ctx, tx, r, action, out.Name, nil, out)
		}
		return audit(ctx, tx, r, action, out.Name, before, out)
	})
}

// dropChoices takes choices that are gone out of the records that had them.
func dropChoices(ctx context.Context, tx pgx.Tx, table, field string, gone []string) error {
	if _, err := tx.Exec(ctx, `UPDATE `+table+` SET fields=jsonb_set(fields,ARRAY[$2::text],to_jsonb(array_to_string(ARRAY(SELECT x FROM unnest(string_to_array(fields->>$2,',')) x WHERE x<>ALL($3)),',')))
 WHERE tenant_id=$1 AND string_to_array(fields->>$2,',') && $3`, owner(ctx), field, gone); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE `+table+` SET fields=fields-$2::text WHERE tenant_id=$1 AND fields->>$2=''`, owner(ctx), field)
	return err
}

func (m *Module) deleteField(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("field")
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		all, err := fields(ctx, tx, "")
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(f Field) bool { return f.ID == id })
		if i < 0 || !m.may(r, fieldRight(all[i].Target, true)) {
			return &refusal{404, "Field not found"}
		}
		if _, err = tx.Exec(ctx, `UPDATE `+fieldTables[all[i].Target]+` SET fields=fields-$2::text WHERE tenant_id=$1 AND fields->>$2 IS NOT NULL`, owner(ctx), id); err != nil {
			return err
		}
		if err = dropFilters(ctx, tx, id, nil); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_fields WHERE tenant_id=$1 AND id=$2`, owner(ctx), id); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.field.delete", all[i].Name, all[i], nil)
	})
}

// fit makes in what a record keeps: values that are right, of fields that
// exist. nil leaves what was there, and a value that did not change stays
// as it is.
func fit(ctx context.Context, q querier, target string, was, in Values) (Values, error) {
	out := Values{}
	if in == nil {
		for id, v := range was {
			out[id] = v
		}
		return out, nil
	}
	if len(in) == 0 {
		return out, nil
	}
	list, err := fields(ctx, q, target)
	if err != nil {
		return nil, err
	}
	for _, f := range list {
		v := strings.TrimSpace(in[f.ID])
		if v == "" {
			continue
		}
		if v != was[f.ID] {
			if v, err = f.right(ctx, q, v); err != nil {
				return nil, err
			}
		}
		if v != "" {
			out[f.ID] = v
		}
	}
	return out, nil
}

// right checks a value of a field, and writes it the one way.
func (f Field) right(ctx context.Context, q querier, v string) (string, error) {
	switch f.Kind {
	case "number":
		if v = strings.ReplaceAll(v, " ", ""); !numberText.MatchString(v) {
			return "", bad("%s is a number such as 12 or 12.5", f.Name)
		}
	case "date":
		return v, checkDay(f.Name, v)
	case "yesno":
		switch key(v) {
		case "yes", "true", "1", "y", "x":
			return "true", nil
		case "no", "false", "0", "n":
			return "", nil
		}
		return "", bad("%s is yes or no", f.Name)
	case "one", "many":
		chosen := strings.Split(v, ",")
		if f.Kind == "one" {
			chosen = []string{v}
		}
		hit := map[string]bool{}
		for _, x := range chosen {
			i := slices.IndexFunc(f.Choices, func(c Choice) bool { return c.ID == strings.TrimSpace(x) })
			if i < 0 {
				return "", bad("%s has no choice %s", f.Name, strings.TrimSpace(x))
			}
			hit[f.Choices[i].ID] = true
		}
		// In the order of the choices, so that the same ones look the same.
		in := []string{}
		for _, c := range f.Choices {
			if hit[c.ID] {
				in = append(in, c.ID)
			}
		}
		return strings.Join(in, ","), nil
	case "link":
		if s, err := checkSite(v); err != nil || len(s) > 500 {
			return "", bad("%s is an address such as https://example.com", f.Name)
		} else {
			return s, nil
		}
	case "person":
		var there bool
		if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_people WHERE tenant_id=$1 AND id::text=$2)`, owner(ctx), v).Scan(&there); err != nil {
			return "", err
		}
		if !there {
			return "", bad("%s: that person was not found", f.Name)
		}
	default:
		return line(f.Name, v, 500)
	}
	return v, nil
}

// filled refuses a form that leaves out what has to be filled in. A form
// that knows nothing of own fields sends none, and is let through.
func filled(ctx context.Context, q querier, target string, in Values) error {
	if in == nil {
		return nil
	}
	list, err := fields(ctx, q, target)
	for _, f := range list {
		if f.Required && f.Kind != "yesno" && strings.TrimSpace(in[f.ID]) == "" {
			return bad("Fill in %s", f.Name)
		}
	}
	return err
}

// known leaves only the values that still fit, for a record put back as it
// was before a field or a choice went.
func known(ctx context.Context, q querier, target string, in Values) (Values, error) {
	if in == nil {
		return nil, nil
	}
	list, err := fields(ctx, q, target)
	if err != nil {
		return nil, err
	}
	out := Values{}
	for _, f := range list {
		var keep []string
		for _, v := range strings.Split(in[f.ID], ",") {
			if f.Kind != "one" && f.Kind != "many" || slices.ContainsFunc(f.Choices, func(c Choice) bool { return c.ID == v }) {
				keep = append(keep, v)
			}
		}
		if v := strings.Join(keep, ","); v != "" {
			var no *refusal
			if v, err = f.right(ctx, q, v); errors.As(err, &no) {
				continue
			} else if err != nil {
				return nil, err
			}
			out[f.ID] = v
		}
	}
	return out, nil
}

// forget takes someone who is deleted out of the fields that name them.
func forget(ctx context.Context, tx pgx.Tx, person string) error {
	list, err := fields(ctx, tx, "")
	for _, f := range list {
		if err == nil && f.Kind == "person" {
			_, err = tx.Exec(ctx, `UPDATE `+fieldTables[f.Target]+` SET fields=fields-$2::text WHERE tenant_id=$1 AND fields->>$2=$3`, owner(ctx), f.ID, person)
		}
	}
	return err
}

// same says that two inputs are the same, whatever they point at.
func same[T any](a, b T) bool { return reflect.DeepEqual(a, b) }

// columns are a target's own fields as columns of a file.
func columns(list []Field) []field {
	out := make([]field, len(list))
	for i, f := range list {
		out[i] = field{name: "field " + f.ID, other: []string{header(f.Name)}}
	}
	return out
}

// take reads own fields from a row of a file: choices and people by name.
// Empty cells change nothing.
func (c cells) take(list []Field, was Values, people book[Person]) (Values, error) {
	out := Values{}
	for id, v := range was {
		out[id] = v
	}
	for _, f := range list {
		s := strings.TrimSpace(c["field "+f.ID])
		if s == "" {
			continue
		}
		switch f.Kind {
		case "one", "many":
			ids := []string{}
			parts := []string{s}
			if f.Kind == "many" {
				parts = strings.Split(s, ";")
			}
			for _, p := range parts {
				i := slices.IndexFunc(f.Choices, func(x Choice) bool { return key(x.Name) == key(p) })
				if i < 0 {
					return nil, bad("%s has no choice %s", f.Name, strings.TrimSpace(p))
				}
				ids = append(ids, f.Choices[i].ID)
			}
			s = strings.Join(ids, ",")
		case "person":
			p, _ := people.find(s)
			if p == nil {
				return nil, bad("%s: nobody, or more than one person, is called %s", f.Name, s)
			}
			s = p.ID
		}
		out[f.ID] = s
	}
	return out, nil
}

// shown is a value as people read it; names are the people it can name.
func (f Field) shown(v string, names map[string]string) string {
	switch {
	case f.Kind == "yesno" && v == "true":
		return "Yes"
	case f.Kind == "yesno":
		return "No"
	case f.Kind == "person":
		return names[v]
	case f.Kind == "one" || f.Kind == "many":
		out := []string{}
		for _, c := range f.Choices {
			if slices.Contains(strings.Split(v, ","), c.ID) {
				out = append(out, c.Name)
			}
		}
		return strings.Join(out, "; ")
	}
	return v
}

// where adds a filter by this field to a question about companies. A value
// of "-" finds records that say nothing; numbers and days can be a range,
// such as 2026-01-01..2026-06-30, with either end left out.
func (f Field) where(v string, arg func(any) string) (string, error) {
	at := `c.fields->>(` + arg(f.ID) + `::text)`
	if v == "-" {
		return at + ` IS NULL`, nil
	}
	switch f.Kind {
	case "yesno":
		if v == "true" {
			return at + `='true'`, nil
		}
		return at + ` IS NULL`, nil
	case "many":
		return `string_to_array(` + at + `,',') @> ARRAY[` + arg(v) + `::text]`, nil
	case "text", "link":
		return at + ` ILIKE ` + arg(pattern(v)), nil
	case "number", "date":
		low, high, ranged := strings.Cut(v, "..")
		if !ranged {
			high = low
		}
		cast := "::numeric"
		if f.Kind == "date" {
			cast = "::date"
		}
		out := []string{}
		for i, x := range []string{low, high} {
			if x = strings.TrimSpace(x); x == "" {
				continue
			}
			if f.Kind == "number" && !numberText.MatchString(x) || f.Kind == "date" && checkDay(f.Name, x) != nil {
				return "", bad("The filter for %s is not a %s", f.Name, map[string]string{"number": "number", "date": "day such as 2027-01-31"}[f.Kind])
			}
			out = append(out, `(`+at+`)`+cast+[]string{">=", "<="}[i]+arg(x)+`::text`+cast)
		}
		if len(out) == 0 {
			return at + ` IS NOT NULL`, nil
		}
		return strings.Join(out, " AND "), nil
	}
	return at + `=` + arg(v), nil
}

// dropFilters takes a field that is gone, or some of its choices, out of
// the saved lists.
func dropFilters(ctx context.Context, tx pgx.Tx, field string, gone []string) error {
	rows, err := tx.Query(ctx, `SELECT id::text,query FROM business_lists WHERE tenant_id=$1 AND query LIKE '%'||$2||'%'`, owner(ctx), field)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	if err != nil {
		return err
	}
	for _, l := range list {
		q, _ := url.ParseQuery(l.Name)
		if gone != nil && !slices.Contains(gone, q.Get("field."+field)) {
			continue
		}
		q.Del("field." + field)
		if q.Get("sort") == "field."+field {
			q.Del("sort")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_lists SET query=$3,revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), l.ID, q.Encode()); err != nil {
			return err
		}
	}
	return nil
}
