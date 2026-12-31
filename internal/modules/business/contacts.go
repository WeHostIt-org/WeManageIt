package business

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// ContactInput is what someone writes about a contact.
type ContactInput struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Email string `json:"email"`
	Phone string `json:"phone"`
	// Main is the one to ask first; a company has at most one.
	Main  bool   `json:"main"`
	Notes string `json:"notes"`
	// Fields are the workspace's own fields. Left out, they stay.
	Fields Values `json:"fields"`
	// Revision is the one a change was made from; 0 for a new contact.
	Revision int `json:"revision"`
}

// Contact is a person at a company. They need no account.
type Contact struct {
	ID        string `json:"id"`
	CompanyID string `json:"companyId"`
	Company   string `json:"company"`
	ContactInput
	// Account is the username of their customer account; their name and
	// address are the account's then.
	Account string `json:"account"`
	// Member says they are in the company's organisation in Work.
	Member bool `json:"member"`
	// NewsAt is when they agreed to news and offers by email, or null.
	NewsAt *time.Time `json:"newsAt"`
}

// liveAccount is the contact's account while it exists.
const liveAccount = ` LEFT JOIN users u ON u.id::text=k.user_id AND u.status<>'deleted'`

func (m *Module) contactColumns() string {
	member := `false`
	if m.work {
		member = `EXISTS(SELECT 1 FROM work_org_members x WHERE x.tenant_id=k.tenant_id AND x.org_id=c.org_id AND x.user_id=k.user_id)`
	}
	return `k.id::text,c.id::text,c.name,` + contactName + `,k.title,` + contactEmail + `,k.phone,k.main,k.notes,k.revision,COALESCE(u.username,''),` + member + `,k.news_at,k.fields`
}

const (
	contactName  = `COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username,k.name)`
	contactEmail = `COALESCE(NULLIF(to_jsonb(u)->>'email',''),k.email)`
	contactFrom  = ` FROM business_contacts k JOIN business_companies c ON c.id=k.company_id` + liveAccount + ` WHERE k.tenant_id=$1`
)

func scanContact(row pgx.CollectableRow) (Contact, error) {
	var k Contact
	return k, row.Scan(&k.ID, &k.CompanyID, &k.Company, &k.Name, &k.Title, &k.Email, &k.Phone, &k.Main, &k.Notes, &k.Revision, &k.Account, &k.Member, &k.NewsAt, &k.Fields)
}

// contacts are a company's, or the one with id; the main one is first.
func (m *Module) contacts(ctx context.Context, q querier, company, id string) ([]Contact, error) {
	rows, err := q.Query(ctx, `SELECT `+m.contactColumns()+contactFrom+` AND ($2='' OR k.company_id::text=$2) AND ($3='' OR k.id::text=$3) ORDER BY k.main DESC,lower(`+contactName+`),k.id LIMIT 2000`, owner(ctx), company, id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanContact)
	if list == nil {
		list = []Contact{}
	}
	return list, err
}

func (m *Module) contactByID(ctx context.Context, q querier, id string) (Contact, error) {
	if !uuidText.MatchString(id) {
		return Contact{}, &refusal{404, "Contact not found"}
	}
	list, err := m.contacts(ctx, q, "", id)
	if err == nil && len(list) != 1 {
		err = &refusal{404, "Contact not found"}
	}
	if err != nil {
		return Contact{}, err
	}
	return list[0], nil
}

func (k *ContactInput) check() error {
	if err := tidyAll(tidy{"The name", &k.Name, 120}, tidy{"The role", &k.Title, 120}, tidy{"The email address", &k.Email, 254}, tidy{"The phone number", &k.Phone, 60}); err != nil {
		return err
	}
	if k.Name == "" {
		return bad("Give the contact a name")
	}
	if err := checkEmail(k.Email); err != nil {
		return err
	}
	var err error
	k.Notes, err = block("Notes", k.Notes, 5000)
	return err
}

func (m *Module) saveContact(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ContactInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("contact")
	var out Contact
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		company, action := r.PathValue("id"), "business.contact.create"
		var before *Contact
		if id != "" {
			old, err := m.contactByID(ctx, tx, id)
			if err != nil {
				return err
			}
			before, company, action = &old, old.CompanyID, "business.contact.update"
		}
		c, err := companyByID(ctx, tx, company)
		if err != nil {
			return err
		}
		if err = filled(ctx, tx, "contact", in.Fields); err != nil {
			return err
		}
		if out, err = m.putContact(ctx, tx, who(r), c.ID, before, in); err != nil {
			return err
		}
		if before == nil {
			return audit(ctx, tx, r, action, c.Name+"/"+out.Name, nil, out)
		}
		return audit(ctx, tx, r, action, c.Name+"/"+out.Name, before, out)
	})
	return out, err
}

// putContact writes a checked contact; before is nil for a new one.
func (m *Module) putContact(ctx context.Context, tx pgx.Tx, by, company string, before *Contact, in ContactInput) (Contact, error) {
	id := platform.ID()
	if before != nil {
		id = before.ID
		if before.Revision != in.Revision {
			return Contact{}, errChanged
		}
	}
	var was Values
	if before != nil {
		was = before.Fields
	}
	var err error
	if in.Fields, err = fit(ctx, tx, "contact", was, in.Fields); err != nil {
		return Contact{}, err
	}
	if in.Main {
		if _, err := tx.Exec(ctx, `UPDATE business_contacts SET main=false,revision=revision+1 WHERE tenant_id=$1 AND company_id=$2 AND main AND id<>$3`, owner(ctx), company, id); err != nil {
			return Contact{}, err
		}
	}
	if before == nil {
		if _, err := tx.Exec(ctx, `INSERT INTO business_contacts(tenant_id,id,company_id,name,title,email,phone,main,notes,created_by,updated_by,fields) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10,$11)`,
			owner(ctx), id, company, in.Name, in.Title, in.Email, in.Phone, in.Main, in.Notes, by, in.Fields); err != nil {
			return Contact{}, err
		}
		return m.contactByID(ctx, tx, id)
	}
	tag, err := tx.Exec(ctx, `UPDATE business_contacts SET name=$4,title=$5,email=$6,phone=$7,main=$8,notes=$9,fields=$11,updated_by=$10,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`,
		owner(ctx), id, in.Revision, in.Name, in.Title, in.Email, in.Phone, in.Main, in.Notes, by, in.Fields)
	if err != nil {
		return Contact{}, err
	}
	if tag.RowsAffected() == 0 {
		return Contact{}, errChanged
	}
	return m.contactByID(ctx, tx, id)
}

func (m *Module) deleteContact(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		k, err := m.contactByID(ctx, tx, r.PathValue("contact"))
		if err != nil {
			return err
		}
		if k.Member {
			return conflict("%s is a member of %s in Work. Take them out of the organisation there first", k.Name, k.Company)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_contacts WHERE tenant_id=$1 AND id=$2`, owner(ctx), k.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.contact.delete", k.Company+"/"+k.Name, k, nil)
	})
}
