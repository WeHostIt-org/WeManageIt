package business

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// ImportInput is a CSV file and whether to import it or only look.
type ImportInput struct {
	CSV string `json:"csv"`
	// Name is the file's name, for the list of past imports.
	Name string `json:"name"`
	// Apply imports the rows that are right. Without it nothing changes.
	Apply bool `json:"apply"`
}

// ImportColumn says what a column of the file is taken for.
type ImportColumn struct {
	Header string `json:"header"`
	// Field is empty for a column that is left out.
	Field string `json:"field"`
}

// ImportRow is what happens with a row.
type ImportRow struct {
	Line int    `json:"line"`
	Name string `json:"name"`
	// Action is create, update, same or error.
	Action  string `json:"action"`
	Message string `json:"message"`
}

// ImportResult is what an import did, or would do.
type ImportResult struct {
	Applied bool           `json:"applied"`
	Columns []ImportColumn `json:"columns"`
	Rows    []ImportRow    `json:"rows"`
	Create  int            `json:"create"`
	Update  int            `json:"update"`
	Same    int            `json:"same"`
	Errors  int            `json:"errors"`
}

const mostRows = 5000

// importer is one kind of file: the headers each field goes by, and how a
// row is written. A row's empty cells change nothing.
type importer struct {
	kind string
	// table is where its records are.
	table  string
	fields []field
	begin  func(ctx context.Context, m *Module, tx pgx.Tx, by string, wrote func(id string, before any)) (writer, error)
}

type field struct {
	name  string
	other []string
}

// cells are a row's values by field; an absent or empty one is "".
type cells map[string]string

func (c cells) over(v *string, name string) {
	if s := strings.TrimSpace(c[name]); s != "" {
		*v = s
	}
}

type writer struct {
	// row writes a row and says what it did: create, update or same. wrote
	// tells of a record it made (before is nil) or changed.
	row func(line int, c cells) (string, error)
	// end finishes what needs every row. done says what that came to for one
	// of them: a change, or why not.
	end func(done func(line int, message string)) error
}

// imports are the importers by what they import.
var imports map[string]importer

func init() {
	imports = map[string]importer{"company": importCompanies, "contact": importContacts, "person": importPeople}
}

func header(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(s))
}

func (m *Module) importing(kind importer) handler {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		in, ok := input[ImportInput](w, r)
		if !ok {
			return answered{}, nil
		}
		own, err := fields(r.Context(), m.DB, kind.kind)
		if err != nil {
			return nil, err
		}
		columns, rows, err := readCSV(in.CSV, append(slices.Clone(kind.fields), columns(own)...))
		if err != nil {
			return nil, err
		}
		if in.Name, err = line("The file's name", in.Name, 200); err != nil {
			return nil, err
		}
		ctx := r.Context()
		out := ImportResult{Applied: in.Apply, Columns: columns, Rows: []ImportRow{}}
		// Looking first does everything and takes it back, so what it says is
		// what importing does.
		looked := errors.New("only looking")
		err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			if err := namesLock(ctx, tx); err != nil {
				return err
			}
			if err := treeLock(ctx, tx); err != nil {
				return err
			}
			// What a record was before the import: only the first time counts.
			was, order := map[string]any{}, []string{}
			write, err := kind.begin(ctx, m, tx, who(r), func(id string, before any) {
				if _, known := was[id]; !known {
					was[id] = before
					order = append(order, id)
				}
			})
			if err != nil {
				return err
			}
			for _, x := range rows {
				one := ImportRow{Line: x.line, Name: strings.TrimSpace(x.cells["name"])}
				var no *refusal
				if one.Action, err = write.row(x.line, x.cells); errors.As(err, &no) {
					one.Action, one.Message = "error", no.message
				} else if err != nil {
					return err
				}
				out.Rows = append(out.Rows, one)
			}
			if write.end != nil {
				if err = write.end(func(line int, message string) {
					for i := range out.Rows {
						if x := &out.Rows[i]; x.Line == line {
							if x.Message = message; message == "" && x.Action == "same" {
								x.Action = "update"
							}
						}
					}
				}); err != nil {
					return err
				}
			}
			for _, x := range out.Rows {
				switch x.Action {
				case "create":
					out.Create++
				case "update":
					out.Update++
				case "same":
					out.Same++
				default:
					out.Errors++
				}
			}
			if !in.Apply {
				return looked
			}
			if err = keepImport(ctx, tx, who(r), kind, in.Name, out, order, was); err != nil {
				return err
			}
			return audit(ctx, tx, r, "business."+kind.kind+".import", kind.kind, nil, map[string]int{"create": out.Create, "update": out.Update, "same": out.Same, "errors": out.Errors})
		})
		if err != nil && !errors.Is(err, looked) {
			return nil, err
		}
		return out, nil
	}
}

type csvRow struct {
	line  int
	cells cells
}

// readCSV reads a file with a header row, separated by commas, semicolons
// or tabs.
func readCSV(text string, fields []field) ([]ImportColumn, []csvRow, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	first, _, _ := strings.Cut(text, "\n")
	c := csv.NewReader(strings.NewReader(text))
	c.FieldsPerRecord, c.TrimLeadingSpace = -1, true
	if n := strings.Count(first, ","); strings.Count(first, ";") > n {
		c.Comma = ';'
	} else if strings.Count(first, "\t") > n {
		c.Comma = '\t'
	}
	heads, err := c.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, bad("The file is empty")
	}
	if err != nil {
		return nil, nil, bad("The file could not be read as CSV: %v", err)
	}
	columns, seen := []ImportColumn{}, map[string]bool{}
	for _, h := range heads {
		if h, err = line("A column's name", h, 200); err != nil {
			return nil, nil, err
		}
		col := ImportColumn{Header: h}
		for _, f := range fields {
			hit := header(h) == header(f.name)
			for _, o := range f.other {
				hit = hit || header(h) == o
			}
			if hit && !seen[f.name] {
				col.Field, seen[f.name] = f.name, true
				break
			}
		}
		columns = append(columns, col)
	}
	if !seen["name"] {
		return nil, nil, bad("The first row needs a column called Name")
	}
	rows := []csvRow{}
	for {
		cols, err := c.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, nil, bad("The file could not be read as CSV: %v", err)
		}
		at, _ := c.FieldPos(0)
		v, some := cells{}, false
		for i, s := range cols {
			if i < len(columns) && columns[i].Field != "" {
				// What a file of ours has in front of text that a spreadsheet
				// would run.
				if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@", rune(s[1])) {
					s = s[1:]
				}
				v[columns[i].Field] = s
			}
			some = some || strings.TrimSpace(s) != ""
		}
		if !some {
			continue
		}
		if len(rows) == mostRows {
			return nil, nil, bad("A file has at most %d rows. Split it", mostRows)
		}
		rows = append(rows, csvRow{at, v})
	}
	if len(rows) == 0 {
		return nil, nil, bad("The file has no rows below its header")
	}
	return columns, rows, nil
}

func key(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// book finds records by name and address. Two with the same one are found
// by neither.
type book[T any] map[string][]*T

func (b book[T]) add(v *T, keys ...string) {
	for _, k := range keys {
		if k = key(k); k != "" {
			b[k] = append(b[k], v)
		}
	}
}

func (b book[T]) find(k string) (*T, int) {
	list := b[key(k)]
	if len(list) == 1 {
		return list[0], 1
	}
	return nil, len(list)
}

// staffBook finds people in the directory by name and address.
func (m *Module) staffBook(ctx context.Context, tx pgx.Tx) (book[Person], error) {
	people, err := m.people(ctx, tx, "")
	staff := book[Person]{}
	for i := range people {
		staff.add(&people[i], people[i].Name)
		if key(people[i].Email) != key(people[i].Name) {
			staff.add(&people[i], people[i].Email)
		}
	}
	return staff, err
}

var importCompanies = importer{kind: "company", table: "business_companies", fields: []field{
	{"name", []string{"company", "companyname", "organisation", "organization", "account", "accountname"}},
	{"kind", []string{"type", "status"}}, {"website", []string{"url", "domain", "web", "site"}}, {"email", []string{"emailaddress", "mail"}},
	{"phone", []string{"phonenumber", "telephone", "tel"}}, {"address", []string{"street", "streetaddress"}}, {"city", []string{"town"}},
	{"country", nil}, {"owner", []string{"lookedafterby", "accountmanager", "accountowner"}}, {"since", []string{"customersince", "created"}}, {"notes", []string{"note", "description"}},
	{"legal name", nil}, {"tax numbers", []string{"taxnumber", "vatnumber", "taxid"}}, {"payment terms", []string{"terms", "paymenttermsdays"}}, {"invoice email", []string{"billingemail", "invoicesgoto"}},
}, begin: func(ctx context.Context, m *Module, tx pgx.Tx, by string, wrote func(string, any)) (writer, error) {
	own, err := fields(ctx, tx, "company")
	if err != nil {
		return writer{}, err
	}
	rows, err := tx.Query(ctx, `SELECT `+companyColumns+companyFrom, owner(ctx))
	if err != nil {
		return writer{}, err
	}
	list, err := pgx.CollectRows(rows, scanCompany)
	if err != nil {
		return writer{}, err
	}
	have := book[Company]{}
	for i := range list {
		have.add(&list[i], list[i].Name)
	}
	staff, err := m.staffBook(ctx, tx)
	if err != nil {
		return writer{}, err
	}
	return writer{row: func(_ int, c cells) (string, error) {
		before, n := have.find(c["name"])
		if n > 1 {
			return "", conflict("%d companies have this name", n)
		}
		var v CompanyInput
		var was Values
		if before != nil {
			v, was = before.CompanyInput, before.Fields
		}
		for name, to := range map[string]*string{"name": &v.Name, "website": &v.Website, "email": &v.Email, "phone": &v.Phone, "address": &v.Address, "city": &v.City, "country": &v.Country, "since": &v.Since, "notes": &v.Notes} {
			c.over(to, name)
		}
		if before != nil {
			v.Name = before.Name
		}
		if s := key(c["kind"]); s != "" {
			v.Kind = strings.TrimSuffix(s, "s")
		}
		if s := c["owner"]; key(s) != "" {
			p, _ := staff.find(s)
			if p == nil {
				return "", bad("Nobody, or more than one person, in the directory is called %s", key(s))
			}
			v.OwnerID = p.ID
		}
		var err error
		if v.Fields, err = c.take(own, v.Fields, staff); err != nil {
			return "", err
		}
		if v.Fields, err = fit(ctx, tx, "company", was, v.Fields); err != nil {
			return "", err
		}
		if v.Billing, err = c.takeBilling(v.Billing); err != nil {
			return "", err
		}
		if err := v.check(); err != nil {
			return "", err
		}
		if before != nil {
			v.Billing.keepChecks(before.Billing)
		}
		if before != nil && same(v, before.CompanyInput) {
			return "same", nil
		}
		out, err := m.putCompany(ctx, tx, by, before, v)
		if err != nil {
			return "", err
		}
		if before != nil {
			wrote(before.ID, before.CompanyInput)
			*before = out
			return "update", nil
		}
		have.add(&out, out.Name)
		wrote(out.ID, nil)
		return "create", nil
	}}, nil
}}

var importContacts = importer{kind: "contact", table: "business_contacts", fields: []field{
	{"name", []string{"contact", "contactname", "fullname"}}, {"company", []string{"companyname", "organisation", "organization", "account", "accountname"}},
	{"title", []string{"role", "jobtitle", "position"}}, {"email", []string{"emailaddress", "mail"}}, {"phone", []string{"phonenumber", "telephone", "tel", "mobile"}},
	{"main", []string{"maincontact", "primary", "primarycontact"}}, {"notes", []string{"note", "description"}},
}, begin: func(ctx context.Context, m *Module, tx pgx.Tx, by string, wrote func(string, any)) (writer, error) {
	own, err := fields(ctx, tx, "contact")
	if err != nil {
		return writer{}, err
	}
	staff, err := m.staffBook(ctx, tx)
	if err != nil {
		return writer{}, err
	}
	rows, err := tx.Query(ctx, `SELECT id::text,name FROM business_companies WHERE tenant_id=$1`, owner(ctx))
	if err != nil {
		return writer{}, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	if err != nil {
		return writer{}, err
	}
	companies := book[Ref]{}
	for i := range list {
		companies.add(&list[i], list[i].Name)
	}
	return writer{row: func(_ int, c cells) (string, error) {
		if key(c["company"]) == "" {
			return "", bad("The row names no company")
		}
		company, n := companies.find(c["company"])
		if company == nil {
			if n > 1 {
				return "", conflict("%d companies are called %s", n, strings.TrimSpace(c["company"]))
			}
			return "", bad("There is no company called %s. Import companies first", strings.TrimSpace(c["company"]))
		}
		// Read again for each row: making one the main contact changes another.
		there, err := m.contacts(ctx, tx, company.ID, "")
		if err != nil {
			return "", err
		}
		var before *Contact
		fits := 0
		for i := range there {
			mail := key(c["email"])
			if mail != "" && key(there[i].Email) == mail || (mail == "" || there[i].Email == "") && key(there[i].Name) == key(c["name"]) {
				before = &there[i]
				fits++
			}
		}
		if fits > 1 {
			return "", conflict("%d contacts of %s fit this row", fits, company.Name)
		}
		var v ContactInput
		var was Values
		if before != nil {
			v, was = before.ContactInput, before.Fields
		}
		for name, to := range map[string]*string{"name": &v.Name, "title": &v.Title, "email": &v.Email, "phone": &v.Phone, "notes": &v.Notes} {
			c.over(to, name)
		}
		// An account's name and address are the account's.
		if before != nil && before.Account != "" {
			v.Name, v.Email = before.Name, before.Email
		}
		switch key(c["main"]) {
		case "":
		case "yes", "true", "1", "y", "x":
			v.Main = true
		case "no", "false", "0", "n":
			v.Main = false
		default:
			return "", bad("Main is yes or no")
		}
		if err = v.check(); err != nil {
			return "", err
		}
		if v.Fields, err = c.take(own, v.Fields, staff); err != nil {
			return "", err
		}
		if v.Fields, err = fit(ctx, tx, "contact", was, v.Fields); err != nil {
			return "", err
		}
		if before != nil && same(v, before.ContactInput) {
			return "same", nil
		}
		if v.Main {
			// The one who was the main contact changes too.
			for _, k := range there {
				if k.Main && (before == nil || k.ID != before.ID) {
					wrote(k.ID, k.ContactInput)
				}
			}
		}
		out, err := m.putContact(ctx, tx, by, company.ID, before, v)
		if err != nil {
			return "", err
		}
		if before != nil {
			wrote(before.ID, before.ContactInput)
			return "update", nil
		}
		wrote(out.ID, nil)
		return "create", nil
	}}, nil
}}

var importPeople = importer{kind: "person", table: "business_people", fields: []field{
	{"name", []string{"fullname", "employee", "employeename", "displayname"}}, {"title", []string{"role", "jobtitle", "position"}}, {"team", []string{"department", "group"}},
	{"manager", []string{"reportsto", "managername", "manageremail", "supervisor"}}, {"location", []string{"office", "site", "city"}}, {"email", []string{"emailaddress", "workemail", "mail"}},
	{"phone", []string{"phonenumber", "workphone", "telephone", "tel", "mobile"}}, {"first day", []string{"startedon", "startdate", "started", "hiredate", "start"}}, {"last day", []string{"lefton", "enddate", "terminationdate", "left", "end"}},
}, begin: func(ctx context.Context, m *Module, tx pgx.Tx, by string, wrote func(string, any)) (writer, error) {
	own, err := fields(ctx, tx, "person")
	if err != nil {
		return writer{}, err
	}
	list, err := m.people(ctx, tx, "")
	if err != nil {
		return writer{}, err
	}
	names, mails := book[Person]{}, book[Person]{}
	add := func(p *Person) {
		names.add(p, p.Name)
		mails.add(p, p.Email)
	}
	for i := range list {
		add(&list[i])
	}
	// Managers wait until everyone is there, whatever the order of the rows.
	type wait struct {
		line    int
		person  *Person
		manager string
	}
	var waiting []wait
	return writer{row: func(at int, c cells) (string, error) {
		before, fits := mails.find(c["email"])
		if before == nil && fits == 0 {
			if before, fits = names.find(c["name"]); before != nil && before.Email != "" && key(c["email"]) != "" {
				before = nil // another person of that name
			}
		}
		if fits > 1 {
			return "", conflict("%d people in the directory fit this row", fits)
		}
		var v PersonInput
		var was Values
		if before != nil {
			v, was = before.PersonInput, before.Fields
		}
		for name, to := range map[string]*string{"name": &v.Name, "title": &v.Title, "team": &v.Team, "location": &v.Location, "email": &v.Email, "phone": &v.Phone, "first day": &v.StartedOn, "last day": &v.LeftOn} {
			c.over(to, name)
		}
		if err := v.check(); err != nil {
			return "", err
		}
		var err error
		if v.Fields, err = c.take(own, v.Fields, names); err != nil {
			return "", err
		}
		if v.Fields, err = fit(ctx, tx, "person", was, v.Fields); err != nil {
			return "", err
		}
		did := "same"
		p := before
		if before == nil || !same(v, before.PersonInput) {
			out, err := m.putPerson(ctx, tx, by, before, v)
			if err != nil {
				return "", err
			}
			if did = "create"; before != nil {
				did = "update"
				wrote(before.ID, before.PersonInput)
				*before = out
			} else {
				wrote(out.ID, nil)
				p = &out
				add(p)
			}
		}
		if s := strings.TrimSpace(c["manager"]); s != "" {
			waiting = append(waiting, wait{at, p, s})
		}
		return did, nil
	}, end: func(done func(int, string)) error {
		for _, x := range waiting {
			boss, _ := mails.find(x.manager)
			if boss == nil {
				boss, _ = names.find(x.manager)
			}
			if boss == nil {
				done(x.line, "Nobody, or more than one person, is called "+x.manager+". Their manager is not set")
				continue
			}
			if boss.ID == x.person.ManagerID {
				continue
			}
			v := x.person.PersonInput
			v.ManagerID = boss.ID
			out, err := m.putPerson(ctx, tx, by, x.person, v)
			var no *refusal
			if errors.As(err, &no) {
				done(x.line, no.message+". Their manager is not set")
				continue
			}
			if err != nil {
				return err
			}
			wrote(x.person.ID, x.person.PersonInput)
			*x.person = out
			done(x.line, "")
		}
		return nil
	}}, nil
}}
