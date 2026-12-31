package business

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// PersonInput is what someone writes about a person who works here.
type PersonInput struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Team  string `json:"team"`
	// ManagerID is the person they report to, empty for nobody.
	ManagerID string `json:"managerId"`
	Location  string `json:"location"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	// StartedOn and LeftOn are their first and last day, as 2027-01-31.
	StartedOn string `json:"startedOn"`
	LeftOn    string `json:"leftOn"`
	// UserID is their account, empty for none.
	UserID string `json:"userId"`
	// Fields are the workspace's own fields. Left out, they stay.
	Fields Values `json:"fields"`
	// Revision is the one a change was made from; 0 for a new person.
	Revision int `json:"revision"`
}

// Person is someone who works here, has worked here or is about to.
type Person struct {
	ID string `json:"id"`
	PersonInput
	Manager string `json:"manager"`
	// Account is the username of their account, empty without one.
	Account string `json:"account"`
	// State is starting, working, leaving or left.
	State string `json:"state"`
}

// People is the directory.
type People struct {
	People []Person `json:"people"`
}

// AccountsInput names accounts to add to the directory.
type AccountsInput struct {
	IDs []string `json:"ids"`
}

// AccountsAdded says how many people were added.
type AccountsAdded struct {
	Added int `json:"added"`
}

const mostPeople = 5000

// people are everyone, or the one with id.
func (m *Module) people(ctx context.Context, q querier, id string) ([]Person, error) {
	rows, err := q.Query(ctx, `SELECT p.id::text,p.name,p.title,p.team,COALESCE(p.manager_id::text,''),COALESCE(b.name,''),p.location,p.email,p.phone,COALESCE(p.started_on::text,''),COALESCE(p.left_on::text,''),
 COALESCE(u.id::text,''),COALESCE(u.username,''),p.revision,CASE WHEN p.left_on<$2::date THEN 'left' WHEN p.started_on>$2::date THEN 'starting' WHEN p.left_on IS NOT NULL THEN 'leaving' ELSE 'working' END,p.fields
 FROM business_people p LEFT JOIN business_people b ON b.id=p.manager_id LEFT JOIN users u ON u.id::text=p.user_id AND u.status<>'deleted'
 WHERE p.tenant_id=$1 AND ($3='' OR p.id::text=$3) ORDER BY lower(p.name),p.id`, owner(ctx), m.today(), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Person, error) {
		var p Person
		return p, row.Scan(&p.ID, &p.Name, &p.Title, &p.Team, &p.ManagerID, &p.Manager, &p.Location, &p.Email, &p.Phone, &p.StartedOn, &p.LeftOn, &p.UserID, &p.Account, &p.Revision, &p.State, &p.Fields)
	})
	if list == nil {
		list = []Person{}
	}
	return list, err
}

func (m *Module) personByID(ctx context.Context, q querier, id string) (Person, error) {
	if !uuidText.MatchString(id) {
		return Person{}, &refusal{404, "Person not found"}
	}
	list, err := m.people(ctx, q, id)
	if err == nil && len(list) != 1 {
		err = &refusal{404, "Person not found"}
	}
	if err != nil {
		return Person{}, err
	}
	return list[0], nil
}

func (m *Module) listPeople(_ http.ResponseWriter, r *http.Request) (any, error) {
	list, err := m.people(r.Context(), m.DB, "")
	return People{People: list}, err
}

func (p *PersonInput) check() error {
	if err := tidyAll(tidy{"The name", &p.Name, 120}, tidy{"The role", &p.Title, 120}, tidy{"The team", &p.Team, 120}, tidy{"The location", &p.Location, 120},
		tidy{"The email address", &p.Email, 254}, tidy{"The phone number", &p.Phone, 60}, tidy{"The first day", &p.StartedOn, 20}, tidy{"The last day", &p.LeftOn, 20}); err != nil {
		return err
	}
	if p.Name == "" {
		return bad("Give the person a name")
	}
	if err := checkEmail(p.Email); err != nil {
		return err
	}
	if err := checkDay("The first day", p.StartedOn); err != nil {
		return err
	}
	if err := checkDay("The last day", p.LeftOn); err != nil {
		return err
	}
	if p.StartedOn != "" && p.LeftOn != "" && p.LeftOn < p.StartedOn {
		return bad("The last day is before the first")
	}
	return nil
}

// treeLock keeps two changes from making people report to each other.
func treeLock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.business.people'),$1::bigint::int)`, owner(ctx))
	return err
}

func (m *Module) savePerson(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PersonInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("id")
	staff, err := m.staff(ctx)
	if err != nil {
		return nil, err
	}
	var out Person
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		var before *Person
		if id != "" {
			old, err := m.personByID(ctx, tx, id)
			if err != nil {
				return err
			}
			before = &old
		}
		if in.UserID != "" && (before == nil || before.UserID != in.UserID) && !slices.ContainsFunc(staff, func(a Account) bool { return a.ID == in.UserID }) {
			return bad("That account was not found")
		}
		err := filled(ctx, tx, "person", in.Fields)
		if err != nil {
			return err
		}
		if out, err = m.putPerson(ctx, tx, who(r), before, in); err != nil {
			return err
		}
		if before == nil {
			return audit(ctx, tx, r, "business.person.create", out.Name, nil, out)
		}
		return audit(ctx, tx, r, "business.person.update", out.Name, before, out)
	})
	return out, err
}

// putPerson writes a checked person; before is nil for a new one.
func (m *Module) putPerson(ctx context.Context, tx pgx.Tx, by string, before *Person, in PersonInput) (Person, error) {
	id := platform.ID()
	if before != nil {
		id = before.ID
		if before.Revision != in.Revision {
			return Person{}, errChanged
		}
	} else {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM business_people WHERE tenant_id=$1`, owner(ctx)).Scan(&n); err != nil {
			return Person{}, err
		}
		if n >= mostPeople {
			return Person{}, conflict("The directory holds at most %d people", mostPeople)
		}
	}
	if in.ManagerID != "" && (before == nil || before.ManagerID != in.ManagerID) {
		if err := managerFits(ctx, tx, id, in.ManagerID); err != nil {
			return Person{}, err
		}
	}
	if in.UserID != "" {
		var other string
		err := tx.QueryRow(ctx, `SELECT name FROM business_people WHERE tenant_id=$1 AND user_id=$2 AND id<>$3`, owner(ctx), in.UserID, id).Scan(&other)
		if err == nil {
			return Person{}, conflict("That account belongs to %s", other)
		}
		if err != pgx.ErrNoRows {
			return Person{}, err
		}
	}
	var was Values
	if before != nil {
		was = before.Fields
	}
	var err error
	if in.Fields, err = fit(ctx, tx, "person", was, in.Fields); err != nil {
		return Person{}, err
	}
	if before == nil {
		if _, err := tx.Exec(ctx, `INSERT INTO business_people(tenant_id,id,name,title,team,manager_id,location,email,phone,started_on,left_on,user_id,created_by,updated_by,fields)
 VALUES($1,$2,$3,$4,$5,NULLIF($6,'')::uuid,$7,$8,$9,NULLIF($10,'')::date,NULLIF($11,'')::date,NULLIF($12,''),$13,$13,$14)`, owner(ctx), id, in.Name, in.Title, in.Team, in.ManagerID, in.Location, in.Email, in.Phone, in.StartedOn, in.LeftOn, in.UserID, by, in.Fields); err != nil {
			return Person{}, err
		}
		return m.personByID(ctx, tx, id)
	}
	tag, err := tx.Exec(ctx, `UPDATE business_people SET name=$4,title=$5,team=$6,manager_id=NULLIF($7,'')::uuid,location=$8,email=$9,phone=$10,started_on=NULLIF($11,'')::date,left_on=NULLIF($12,'')::date,user_id=NULLIF($13,''),fields=$15,
 updated_by=$14,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`, owner(ctx), id, in.Revision, in.Name, in.Title, in.Team, in.ManagerID, in.Location, in.Email, in.Phone, in.StartedOn, in.LeftOn, in.UserID, by, in.Fields)
	if err != nil {
		return Person{}, err
	}
	if tag.RowsAffected() == 0 {
		return Person{}, errChanged
	}
	if err = m.recorded(ctx, tx, *before, in, by); err != nil {
		return Person{}, err
	}
	return m.personByID(ctx, tx, id)
}

// managerFits refuses a manager who is not here, or who reports to the
// person, however far down.
func managerFits(ctx context.Context, tx pgx.Tx, id, manager string) error {
	if !uuidText.MatchString(manager) {
		return bad("The manager was not found")
	}
	var there, below bool
	err := tx.QueryRow(ctx, `WITH RECURSIVE up(id,manager_id) AS (SELECT id,manager_id FROM business_people WHERE tenant_id=$1 AND id=$2::uuid
 UNION SELECT p.id,p.manager_id FROM business_people p JOIN up ON p.id=up.manager_id WHERE p.tenant_id=$1)
 SELECT EXISTS(SELECT 1 FROM up),EXISTS(SELECT 1 FROM up WHERE id=$3::uuid)`, owner(ctx), manager, id).Scan(&there, &below)
	switch {
	case err != nil:
		return err
	case !there:
		return bad("The manager was not found")
	case below:
		return conflict("That would make them report to themselves, directly or through others")
	}
	return nil
}

func (m *Module) deletePerson(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		p, err := m.personByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_people WHERE tenant_id=$1 AND id=$2`, owner(ctx), p.ID); err != nil {
			return err
		}
		if err = forget(ctx, tx, p.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.person.delete", p.Name, p, nil)
	})
}

func (m *Module) staff(ctx context.Context) ([]Account, error) {
	if m.Staff == nil {
		return []Account{}, nil
	}
	return m.Staff(ctx)
}

// listAccounts are the accounts nobody in the directory has yet.
func (m *Module) listAccounts(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.freeAccounts(r.Context(), m.DB)
}

func (m *Module) freeAccounts(ctx context.Context, q querier) ([]Account, error) {
	staff, err := m.staff(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT user_id FROM business_people WHERE tenant_id=$1 AND user_id IS NOT NULL`, owner(ctx))
	if err != nil {
		return nil, err
	}
	used, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, id := range used {
		taken[id] = true
	}
	out := []Account{}
	for _, a := range staff {
		if !taken[a.ID] {
			out = append(out, a)
		}
	}
	return out, nil
}

// addAccounts puts the chosen accounts in the directory. Someone who is
// there without an account, with the same address, gets theirs.
func (m *Module) addAccounts(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AccountsInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if len(in.IDs) == 0 {
		return nil, bad("Choose at least one account")
	}
	ctx := r.Context()
	var out AccountsAdded
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := treeLock(ctx, tx); err != nil {
			return err
		}
		free, err := m.freeAccounts(ctx, tx)
		if err != nil {
			return err
		}
		all, err := m.people(ctx, tx, "")
		if err != nil {
			return err
		}
		names := []string{}
		for _, a := range free {
			if !slices.Contains(in.IDs, a.ID) {
				continue
			}
			p := PersonInput{Name: a.Name, Email: a.Email, UserID: a.ID}
			if p.Name == "" {
				p.Name = a.Username
			}
			if p.check() != nil {
				p.Name, p.Email = a.Username, ""
			}
			var before *Person
			same := 0
			for i := range all {
				if p.Email != "" && strings.EqualFold(all[i].Email, p.Email) {
					before = &all[i]
					same++
				}
			}
			if same == 1 && before.UserID == "" {
				p = before.PersonInput
				p.UserID = a.ID
			} else {
				before = nil
			}
			if _, err = m.putPerson(ctx, tx, who(r), before, p); err != nil {
				return err
			}
			names = append(names, a.Username)
		}
		if out.Added = len(names); out.Added == 0 {
			return conflict("Those accounts are in the directory already")
		}
		return audit(ctx, tx, r, "business.person.accounts", strings.Join(names[:min(len(names), 20)], ", "), nil, out)
	})
	return out, err
}
