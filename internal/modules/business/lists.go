package business

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// List is a question about companies with a name: its filters and order,
// not the companies.
type List struct {
	ID string `json:"id"`
	ListInput
	// Mine says the caller may change it.
	Mine bool   `json:"mine"`
	By   string `json:"by"`
	// Total is how many companies fit now.
	Total int `json:"total"`
}

// ListInput is what someone saves.
type ListInput struct {
	Name string `json:"name"`
	// Query is what GET /api/business/companies takes, such as
	// kind=customer&health=risk&sort=-since.
	Query string `json:"query"`
	// Shared shows it to everyone who sees companies.
	Shared   bool `json:"shared"`
	Revision int  `json:"revision"`
}

// Lists are the saved lists the caller sees, by name.
type Lists struct {
	Lists []List `json:"lists"`
	// AtRisk is how many customers have a score below 60.
	AtRisk int `json:"atRisk"`
	All    int `json:"all"`
}

const mostLists = 100

// question is a question about companies, ready for the database.
type question struct {
	where, order string
	args         []any
}

func (q *question) arg(v any) string {
	q.args = append(q.args, v)
	return "$" + strconv.Itoa(len(q.args))
}

// latest is a customer's newest score; one is kept every hour.
const latest = `(SELECT h.score FROM business_health h WHERE h.company_id=c.id ORDER BY h.day DESC LIMIT 1)`

// companyQuestion reads a list's filters and order.
func companyQuestion(ctx context.Context, db querier, v url.Values) (question, error) {
	q := question{args: []any{owner(ctx)}}
	list, err := fields(ctx, db, "company")
	if err != nil {
		return q, err
	}
	if v.Get("archived") == "true" {
		q.where = ` AND c.archived_at IS NOT NULL`
	} else {
		q.where = ` AND c.archived_at IS NULL`
	}
	for _, name := range slices.Sorted(keysOf(v)) {
		x := strings.TrimSpace(v.Get(name))
		if x == "" {
			continue
		}
		switch name {
		case "kind":
			if !slices.Contains(Kinds, x) {
				return q, bad("kind is customer, prospect, supplier or partner")
			}
			q.where += ` AND c.kind=` + q.arg(x)
		case "owner":
			if x == "-" {
				q.where += ` AND c.owner_id IS NULL`
			} else {
				q.where += ` AND c.owner_id::text=` + q.arg(x)
			}
		case "q":
			p := q.arg(pattern(x))
			q.where += ` AND (c.name ILIKE ` + p + ` OR c.website ILIKE ` + p + ` OR c.email ILIKE ` + p + ` OR c.city ILIKE ` + p +
				` OR EXISTS(SELECT 1 FROM business_contacts x WHERE x.company_id=c.id AND (x.name ILIKE ` + p + ` OR x.email ILIKE ` + p + `)))`
		case "health":
			between := map[string]string{"risk": `<60`, "watch": ` BETWEEN 60 AND 79`, "good": `>=80`}[x]
			if between == "" {
				return q, bad("health is risk, watch or good")
			}
			q.where += ` AND c.kind='customer' AND ` + latest + between
		default:
			id, own := strings.CutPrefix(name, "field.")
			if !own {
				continue
			}
			i := slices.IndexFunc(list, func(f Field) bool { return f.ID == id })
			if i < 0 {
				return q, bad("This list filters by a field that is gone")
			}
			s, err := list[i].where(x, q.arg)
			if err != nil {
				return q, err
			}
			q.where += ` AND ` + s
		}
	}
	by, down := strings.CutPrefix(v.Get("sort"), "-")
	q.order = map[string]string{"": "", "name": "", "since": "c.since", "health": latest, "owner": "lower(p.name)", "city": "lower(NULLIF(c.city,''))", "updated": "c.updated_at"}[by]
	if id, own := strings.CutPrefix(by, "field."); own {
		i := slices.IndexFunc(list, func(f Field) bool { return f.ID == id })
		if i < 0 {
			return q, bad("This list is in the order of a field that is gone")
		}
		q.order = `c.fields->>(` + q.arg(id) + `::text)`
		switch list[i].Kind {
		case "number":
			q.order = `(` + q.order + `)::numeric`
		case "text", "link":
			q.order = `lower(` + q.order + `)`
		case "one", "many":
			// In the order of the choices.
			ids := []string{}
			for _, c := range list[i].Choices {
				ids = append(ids, c.ID)
			}
			q.order = `array_position(` + q.arg(ids) + `::text[],split_part(` + q.order + `,',',1))`
		case "person":
			q.order = `(SELECT lower(o.name) FROM business_people o WHERE o.id::text=` + q.order + `)`
		}
	} else if q.order == "" && by != "" && by != "name" {
		return q, bad("sort is name, since, health, owner, city, updated or field. and a field's ID, with - in front for the other way round")
	}
	way := ""
	if down {
		way = " DESC"
	}
	if q.order == "" {
		q.order = `lower(c.name)` + way + `,c.id`
	} else {
		q.order += way + ` NULLS LAST,lower(c.name),c.id`
	}
	return q, nil
}

func keysOf(v url.Values) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range v {
			if !yield(k) {
				return
			}
		}
	}
}

func (q question) count(ctx context.Context, db querier) (int, error) {
	// An order by a field has arguments the count has no use for.
	var n int
	return n, db.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1`+companyFrom+q.where+` ORDER BY `+q.order+`) x`, q.args...).Scan(&n)
}

// read finds the companies: most of them after skip, or all when most is 0.
func (q question) read(ctx context.Context, db querier, most, skip int) ([]Company, error) {
	s := `SELECT ` + companyColumns + companyFrom + q.where + ` ORDER BY ` + q.order
	if most > 0 {
		s += ` LIMIT ` + strconv.Itoa(most) + ` OFFSET ` + strconv.Itoa(skip)
	}
	rows, err := db.Query(ctx, s, q.args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanCompany)
	if list == nil {
		list = []Company{}
	}
	return list, err
}

func (m *Module) listLists(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, me := r.Context(), platform.CurrentUser(r).ID
	list, err := lists(ctx, m.DB, me, "")
	if err != nil {
		return nil, err
	}
	out := Lists{Lists: []List{}}
	for _, l := range list {
		l.Mine = m.mine(r, l)
		v, _ := url.ParseQuery(l.Query)
		q, err := companyQuestion(ctx, m.DB, v)
		if err == nil {
			l.Total, err = q.count(ctx, m.DB)
		}
		var no *refusal
		if err != nil && !errors.As(err, &no) {
			return nil, err
		}
		out.Lists = append(out.Lists, l)
	}
	for query, to := range map[string]*int{"": &out.All, "health=risk": &out.AtRisk} {
		v, _ := url.ParseQuery(query)
		q, err := companyQuestion(ctx, m.DB, v)
		if err != nil {
			return nil, err
		}
		if *to, err = q.count(ctx, m.DB); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lists are the shared ones and an account's own, or the one with id.
func lists(ctx context.Context, q querier, account, id string) ([]List, error) {
	rows, err := q.Query(ctx, `SELECT id::text,name,query,owner='',created_by,revision FROM business_lists WHERE tenant_id=$1 AND owner IN ('',$2) AND ($3='' OR id::text=$3) ORDER BY lower(name),id`, owner(ctx), account, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (l List, err error) {
		return l, row.Scan(&l.ID, &l.Name, &l.Query, &l.Shared, &l.By, &l.Revision)
	})
}

// mine says someone may change a list: their own, and a shared one when
// they manage customers.
func (m *Module) mine(r *http.Request, l List) bool { return !l.Shared || m.may(r, CustomersManage) }

func (m *Module) saveList(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ListInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The name", &in.Name, 60}); err != nil {
		return nil, err
	}
	if in.Name == "" {
		return nil, bad("Give the list a name")
	}
	v, err := url.ParseQuery(in.Query)
	if err != nil || len(in.Query) > 4000 {
		return nil, bad("query is what the list of companies takes, such as kind=customer")
	}
	for _, k := range []string{"limit", "offset"} {
		v.Del(k)
	}
	for k := range v {
		if v.Get(k) == "" {
			v.Del(k)
		}
	}
	in.Query = v.Encode()
	ctx, me, id := r.Context(), platform.CurrentUser(r).ID, r.PathValue("list")
	if in.Shared && !m.may(r, CustomersManage) {
		return nil, &refusal{403, "A list for everyone needs the " + labels[CustomersManage] + " right"}
	}
	q, err := companyQuestion(ctx, m.DB, v)
	if err != nil {
		return nil, err
	}
	var out List
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		all, err := lists(ctx, tx, me, "")
		if err != nil {
			return err
		}
		var before *List
		for i := range all {
			if all[i].ID == id {
				before = &all[i]
			} else if key(all[i].Name) == key(in.Name) {
				return conflict("There is already a list called %s", in.Name)
			}
		}
		belongs := me
		if in.Shared {
			belongs = ""
		}
		switch {
		case id != "" && (before == nil || !m.mine(r, *before)):
			return &refusal{404, "List not found"}
		case before == nil && len(all) >= mostLists:
			return conflict("There are at most %d lists", mostLists)
		case before == nil:
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_lists(tenant_id,id,name,query,owner,created_by) VALUES($1,$2,$3,$4,$5,$6)`, owner(ctx), id, in.Name, in.Query, belongs, who(r))
		case before.Revision != in.Revision:
			return errChanged
		default:
			_, err = tx.Exec(ctx, `UPDATE business_lists SET name=$3,query=$4,owner=$5,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), id, in.Name, in.Query, belongs)
		}
		if err != nil {
			return err
		}
		if all, err = lists(ctx, tx, me, id); err != nil {
			return err
		}
		out = all[0]
		out.Mine = true
		if out.Total, err = q.count(ctx, tx); err != nil {
			return err
		}
		// What someone keeps for themselves is their own.
		if !in.Shared && (before == nil || !before.Shared) {
			return nil
		}
		if before == nil {
			return audit(ctx, tx, r, "business.list.create", out.Name, nil, out.ListInput)
		}
		return audit(ctx, tx, r, "business.list.update", out.Name, before.ListInput, out.ListInput)
	})
}

func (m *Module) deleteList(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		all, err := lists(ctx, tx, platform.CurrentUser(r).ID, r.PathValue("list"))
		if err != nil {
			return err
		}
		if len(all) != 1 || r.PathValue("list") == "" || !m.mine(r, all[0]) {
			return &refusal{404, "List not found"}
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_lists WHERE tenant_id=$1 AND id=$2`, owner(ctx), all[0].ID); err != nil || !all[0].Shared {
			return err
		}
		return audit(ctx, tx, r, "business.list.delete", all[0].Name, all[0].ListInput, nil)
	})
}

// BulkInput changes one thing of many companies.
type BulkInput struct {
	IDs []string `json:"ids"`
	// Field is owner, kind, since, terms, archived or an own field's ID.
	Field string `json:"field"`
	// Value is written as in a company: a person's ID, a day, a number of
	// days, true or false, or what the field takes. Empty empties it.
	Value string `json:"value"`
	// Apply changes them. Without it nothing changes.
	Apply bool `json:"apply"`
}

// BulkRow is what happens with one company.
type BulkRow struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Before string `json:"before"`
	After  string `json:"after"`
	// Action is change, same or error.
	Action  string `json:"action"`
	Message string `json:"message"`
}

// BulkResult is what a change of many companies did, or would do.
type BulkResult struct {
	Applied bool      `json:"applied"`
	Rows    []BulkRow `json:"rows"`
	Change  int       `json:"change"`
	Same    int       `json:"same"`
	Errors  int       `json:"errors"`
}

const mostBulk = 500

func (m *Module) bulkCompanies(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[BulkInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if len(in.IDs) == 0 || len(in.IDs) > mostBulk {
		return nil, bad("Choose 1 to %d companies", mostBulk)
	}
	ctx := r.Context()
	names := map[string]string{"owner": "Looked After By", "kind": "Kind", "since": "Since", "terms": "Payment Terms", "archived": "Archived"}
	name := names[in.Field]
	if name == "" {
		list, err := fields(ctx, m.DB, "company")
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(list, func(f Field) bool { return f.ID == in.Field })
		if i < 0 {
			return nil, bad("field is owner, kind, since, terms, archived or the ID of an own field")
		}
		if name = list[i].Name; list[i].Required && in.Value == "" {
			return nil, bad("%s has to be filled in", name)
		}
	}
	out := BulkResult{Applied: in.Apply, Rows: []BulkRow{}}
	type pair struct {
		before *Company
		after  Company
	}
	var done []pair
	looked := errors.New("only looking")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT `+companyColumns+companyFrom+` AND c.id::text=ANY($2) ORDER BY lower(c.name),c.id`, owner(ctx), in.IDs)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, scanCompany)
		if err != nil {
			return err
		}
		was, order := map[string]any{}, []string{}
		for _, c := range list {
			row := BulkRow{ID: c.ID, Name: c.Name, Action: "change"}
			row.Before = c.bulk(in.Field)
			v := c.CompanyInput
			v.Billing = c.Billing.copy()
			switch in.Field {
			case "owner":
				v.OwnerID = in.Value
			case "kind":
				v.Kind = in.Value
			case "since":
				v.Since = in.Value
			case "terms":
				n, err := strconv.Atoi(in.Value)
				if err != nil {
					return bad("Payment terms are a number of days, such as 30")
				}
				v.Billing.Terms = n
			case "archived":
			default:
				v.Fields = Values{}
				for id, x := range c.Fields {
					v.Fields[id] = x
				}
				v.Fields[in.Field] = in.Value
				if v.Fields, err = fit(ctx, tx, "company", c.Fields, v.Fields); err != nil {
					return err
				}
			}
			if err = v.check(); err != nil {
				return err
			}
			after := c
			if in.Field == "archived" {
				if after.Archived = in.Value == "true"; after.Archived != c.Archived {
					if _, err = tx.Exec(ctx, `UPDATE business_companies SET archived_at=CASE WHEN $3 THEN now() END,updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID, after.Archived, who(r)); err != nil {
						return err
					}
				}
			} else if !same(v, c.CompanyInput) {
				if after, err = m.putCompany(ctx, tx, who(r), &c, v); err != nil {
					return err
				}
			}
			if row.After = after.bulk(in.Field); row.After == row.Before {
				row.Action = "same"
				out.Same++
			} else {
				out.Change++
				was[c.ID], order = c.CompanyInput, append(order, c.ID)
				done = append(done, pair{&c, after})
			}
			out.Rows = append(out.Rows, row)
		}
		if !in.Apply {
			return looked
		}
		if out.Change == 0 {
			return nil
		}
		// Archived companies are restored, not undone.
		if in.Field != "archived" {
			if err = keepImport(ctx, tx, who(r), importCompanies, "Changed "+name, ImportResult{Update: out.Change}, order, was); err != nil {
				return err
			}
		}
		changed := []string{}
		for _, x := range out.Rows {
			if x.Action == "change" && len(changed) < 50 {
				changed = append(changed, x.Name)
			}
		}
		return audit(ctx, tx, r, "business.company.bulk", name, nil, map[string]any{"field": name, "value": in.Value, "changed": out.Change, "companies": changed})
	})
	if err != nil && !errors.Is(err, looked) {
		return nil, err
	}
	if in.Apply {
		for _, x := range done {
			m.becameCustomer(ctx, x.before, x.after)
		}
	}
	return out, nil
}

// bulk is one thing about a company, as BulkInput writes it.
func (c Company) bulk(field string) string {
	switch field {
	case "owner":
		return c.OwnerID
	case "kind":
		return c.Kind
	case "since":
		return c.Since
	case "terms":
		return strconv.Itoa(c.Billing.Terms)
	case "archived":
		return strconv.FormatBool(c.Archived)
	}
	return c.Fields[field]
}
