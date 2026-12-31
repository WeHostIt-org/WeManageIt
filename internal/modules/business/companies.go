package business

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Kinds are what a company is to you.
var Kinds = []string{"customer", "prospect", "supplier", "partner"}

// CompanyInput is what someone writes about a company.
type CompanyInput struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Website string `json:"website"`
	Email   string `json:"email"`
	Phone   string `json:"phone"`
	Address string `json:"address"`
	City    string `json:"city"`
	Country string `json:"country"`
	// OwnerID is the person who looks after it, empty for nobody.
	OwnerID string `json:"ownerId"`
	// Since is the day it became one, as 2027-01-31, or empty.
	Since string `json:"since"`
	Notes string `json:"notes"`
	// Fields are the workspace's own fields. Left out, they stay.
	Fields Values `json:"fields"`
	// Billing is what quotes and invoices need. Left out, it stays.
	Billing *Billing `json:"billing"`
	// Revision is the one a change was made from; 0 for a new company.
	Revision int `json:"revision"`
}

// Company is a company you work with.
type Company struct {
	ID string `json:"id"`
	CompanyInput
	Owner string `json:"owner"`
	// OrgID is its organisation in Work, whose members share requests.
	OrgID     string    `json:"orgId"`
	Archived  bool      `json:"archived"`
	Contacts  int       `json:"contacts"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CompanyList is a page of companies, by name.
type CompanyList struct {
	Companies []Company `json:"companies"`
	// Total counts every company that fits, on all pages.
	Total int `json:"total"`
}

// CompanyPage is a company with its contacts.
type CompanyPage struct {
	Company
	People []Contact `json:"people"`
}

// ArchiveInput archives a company or brings it back.
type ArchiveInput struct {
	Archived bool `json:"archived"`
}

const companyColumns = `c.id::text,c.name,c.kind,c.website,c.email,c.phone,c.address,c.city,c.country,COALESCE(c.owner_id::text,''),COALESCE(p.name,''),
 COALESCE(c.since::text,''),c.notes,COALESCE(c.org_id::text,''),c.archived_at IS NOT NULL,(SELECT count(*) FROM business_contacts x WHERE x.company_id=c.id),c.revision,c.updated_by,c.updated_at,c.fields,c.billing`
const companyFrom = ` FROM business_companies c LEFT JOIN business_people p ON p.id=c.owner_id WHERE c.tenant_id=$1`

func scanCompany(row pgx.CollectableRow) (Company, error) {
	c := Company{CompanyInput: CompanyInput{Billing: usualBilling()}}
	return c, row.Scan(&c.ID, &c.Name, &c.Kind, &c.Website, &c.Email, &c.Phone, &c.Address, &c.City, &c.Country, &c.OwnerID, &c.Owner,
		&c.Since, &c.Notes, &c.OrgID, &c.Archived, &c.Contacts, &c.Revision, &c.UpdatedBy, &c.UpdatedAt, &c.Fields, c.Billing)
}

func companyByID(ctx context.Context, q querier, id string) (Company, error) {
	rows, err := q.Query(ctx, `SELECT `+companyColumns+companyFrom+` AND c.id::text=$2`, owner(ctx), id)
	if err != nil {
		return Company{}, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanCompany)
	if err == pgx.ErrNoRows {
		err = &refusal{404, "Company not found"}
	}
	return c, err
}

func (m *Module) listCompanies(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	limit, err := number(r, "limit", 100, 1, 500)
	if err != nil {
		return nil, err
	}
	offset, err := number(r, "offset", 0, 0, 1_000_000)
	if err != nil {
		return nil, err
	}
	q, err := companyQuestion(ctx, m.DB, r.URL.Query())
	if err != nil {
		return nil, err
	}
	var out CompanyList
	if out.Total, err = q.count(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Companies, err = q.read(ctx, m.DB, limit, offset)
	return out, err
}

func (m *Module) readCompany(_ http.ResponseWriter, r *http.Request) (any, error) {
	c, err := companyByID(r.Context(), m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	people, err := m.contacts(r.Context(), m.DB, c.ID, "")
	return CompanyPage{Company: c, People: people}, err
}

func (c *CompanyInput) check() error {
	if err := tidyAll(tidy{"The name", &c.Name, 120}, tidy{"The website", &c.Website, 300}, tidy{"The email address", &c.Email, 254}, tidy{"The phone number", &c.Phone, 60},
		tidy{"The city", &c.City, 120}, tidy{"The country", &c.Country, 120}, tidy{"The day", &c.Since, 20}); err != nil {
		return err
	}
	var err error
	if c.Name == "" {
		return bad("Give the company a name")
	}
	if c.Kind == "" {
		c.Kind = "customer"
	}
	if !slices.Contains(Kinds, c.Kind) {
		return bad("A company is a customer, prospect, supplier or partner")
	}
	if c.Website, err = checkSite(c.Website); err != nil {
		return err
	}
	if err = checkEmail(c.Email); err != nil {
		return err
	}
	if err = checkDay("Since", c.Since); err != nil {
		return err
	}
	if c.Address, err = block("The address", c.Address, 500); err != nil {
		return err
	}
	if c.Notes, err = block("Notes", c.Notes, 10_000); err != nil || c.Billing == nil {
		return err
	}
	return c.Billing.check()
}

// namesLock keeps two people from adding the same name at once.
func namesLock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.business.names'),$1::bigint::int)`, owner(ctx))
	return err
}

func (m *Module) saveCompany(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[CompanyInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("id")
	var out Company
	var before *Company
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		if id != "" {
			old, err := companyByID(ctx, tx, id)
			if err != nil {
				return err
			}
			before = &old
		}
		err := filled(ctx, tx, "company", in.Fields)
		if err != nil {
			return err
		}
		if out, err = m.putCompany(ctx, tx, who(r), before, in); err != nil {
			return err
		}
		if before == nil {
			return audit(ctx, tx, r, "business.company.create", out.Name, nil, out)
		}
		return audit(ctx, tx, r, "business.company.update", out.Name, before, out)
	})
	if err == nil {
		m.becameCustomer(ctx, before, out)
	}
	return out, err
}

// putCompany writes a checked company; before is nil for a new one.
func (m *Module) putCompany(ctx context.Context, tx pgx.Tx, by string, before *Company, in CompanyInput) (Company, error) {
	if in.OwnerID != "" && (before == nil || before.OwnerID != in.OwnerID) {
		var there bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_people WHERE tenant_id=$1 AND id::text=$2)`, owner(ctx), in.OwnerID).Scan(&there); err != nil {
			return Company{}, err
		}
		if !there {
			return Company{}, bad("The person who looks after it was not found")
		}
	}
	id := platform.ID()
	if before != nil {
		id = before.ID
		if before.Revision != in.Revision {
			return Company{}, errChanged
		}
	}
	// Organisations of the same name can already exist in Work, so names are
	// only compared when someone writes one.
	if before == nil || before.Name != in.Name {
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_companies WHERE tenant_id=$1 AND lower(name)=lower($2) AND id<>$3)`, owner(ctx), in.Name, id).Scan(&taken); err != nil {
			return Company{}, err
		}
		if taken {
			return Company{}, conflict("There is already a company named %s", in.Name)
		}
	}
	was, bill := Values(nil), usualBilling()
	if before != nil {
		was, bill = before.Fields, before.Billing
	}
	var err error
	if in.Fields, err = fit(ctx, tx, "company", was, in.Fields); err != nil {
		return Company{}, err
	}
	if in.Billing == nil {
		in.Billing = bill
	} else {
		in.Billing = in.Billing.copy()
		in.Billing.keepChecks(bill)
	}
	if before == nil {
		_, err = tx.Exec(ctx, `INSERT INTO business_companies(tenant_id,id,name,kind,website,email,phone,address,city,country,owner_id,since,notes,created_by,updated_by,fields,billing)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NULLIF($11,'')::uuid,NULLIF($12,'')::date,$13,$14,$14,$15,$16)`, owner(ctx), id, in.Name, in.Kind, in.Website, in.Email, in.Phone, in.Address, in.City, in.Country, in.OwnerID, in.Since, in.Notes, by, in.Fields, in.Billing)
	} else {
		tag, e := tx.Exec(ctx, `UPDATE business_companies SET name=$4,kind=$5,website=$6,email=$7,phone=$8,address=$9,city=$10,country=$11,owner_id=NULLIF($12,'')::uuid,since=NULLIF($13,'')::date,notes=$14,fields=$16,billing=$17,
 updated_by=$15,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`, owner(ctx), id, in.Revision, in.Name, in.Kind, in.Website, in.Email, in.Phone, in.Address, in.City, in.Country, in.OwnerID, in.Since, in.Notes, by, in.Fields, in.Billing)
		if err = e; err == nil && tag.RowsAffected() == 0 {
			err = errChanged
		}
		// One name for the company and its organisation in Work.
		if err == nil && m.work && before.OrgID != "" && before.Name != in.Name {
			_, err = tx.Exec(ctx, `UPDATE work_orgs SET name=$3 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), before.OrgID, in.Name)
		}
	}
	if err != nil {
		return Company{}, err
	}
	return companyByID(ctx, tx, id)
}

func (m *Module) archiveCompany(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ArchiveInput](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	var out Company
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		out = c
		if c.Archived == in.Archived {
			return nil
		}
		if _, err = tx.Exec(ctx, `UPDATE business_companies SET archived_at=CASE WHEN $3 THEN now() END,updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID, in.Archived, who(r)); err != nil {
			return err
		}
		if out, err = companyByID(ctx, tx, c.ID); err != nil {
			return err
		}
		action := "business.company.restore"
		if in.Archived {
			action = "business.company.archive"
		}
		return audit(ctx, tx, r, action, c.Name, nil, nil)
	})
	return out, err
}

func (m *Module) deleteCompany(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if c.OrgID != "" && m.work {
			return conflict("%s is an organisation in Work, with requests that name it. Archive it instead", c.Name)
		}
		var trade bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_contracts WHERE company_id=$1) OR EXISTS(SELECT 1 FROM business_invoices WHERE company_id=$1) OR EXISTS(SELECT 1 FROM business_quotes WHERE company_id=$1) OR EXISTS(SELECT 1 FROM business_orders WHERE supplier_id=$1) OR EXISTS(SELECT 1 FROM business_bills WHERE supplier_id=$1)`, c.ID).Scan(&trade); err != nil {
			return err
		}
		if trade {
			return conflict("%s has contracts, quotes, purchases or bills, which are kept. Archive it instead", c.Name)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_companies WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.company.delete", c.Name, c, nil)
	})
}

// Adopt makes a company of every organisation in Work that is not one yet,
// and a contact of every member. It runs when Core starts and after each
// change to organisations, and changes nothing that is here already.
func (m *Module) Adopt(ctx context.Context) error {
	// The workspace is the platform's own; tenants have none.
	if !m.work || tenant.Of(ctx) != tenant.Platform {
		return nil
	}
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := namesLock(ctx, tx); err != nil {
			return err
		}
		t := owner(ctx)
		// A company of the same name that has no organisation is the same one,
		// when neither name is there twice.
		if _, err := tx.Exec(ctx, `UPDATE business_companies c SET org_id=o.id,name=o.name,revision=c.revision+1,updated_at=now(),updated_by=$2 FROM work_orgs o
 WHERE c.tenant_id=$1 AND o.tenant_id=$1 AND c.org_id IS NULL AND lower(c.name)=lower(o.name) AND NOT EXISTS(SELECT 1 FROM business_companies x WHERE x.tenant_id=$1 AND x.org_id=o.id)
 AND (SELECT count(*) FROM work_orgs x WHERE x.tenant_id=$1 AND lower(x.name)=lower(o.name))=1
 AND (SELECT count(*) FROM business_companies x WHERE x.tenant_id=$1 AND lower(x.name)=lower(o.name))=1`, t, HiddenBy); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO business_companies(tenant_id,id,name,org_id,created_by,updated_by)
 SELECT $1,gen_random_uuid(),o.name,o.id,$2,$2 FROM work_orgs o WHERE o.tenant_id=$1 AND NOT EXISTS(SELECT 1 FROM business_companies c WHERE c.tenant_id=$1 AND c.org_id=o.id)`, t, HiddenBy); err != nil {
			return err
		}
		// A contact with the member's address is the member.
		if _, err := tx.Exec(ctx, `UPDATE business_contacts k SET user_id=u.id::text,revision=k.revision+1,updated_at=now(),updated_by=$2
 FROM business_companies c, work_org_members x, users u WHERE k.tenant_id=$1 AND c.id=k.company_id AND x.tenant_id=$1 AND x.org_id=c.org_id AND u.id::text=x.user_id
 AND k.user_id IS NULL AND k.email<>'' AND lower(k.email)=lower(to_jsonb(u)->>'email') AND NOT EXISTS(SELECT 1 FROM business_contacts y WHERE y.company_id=c.id AND y.user_id=x.user_id)
 AND (SELECT count(*) FROM business_contacts y WHERE y.company_id=c.id AND lower(y.email)=lower(k.email))=1
 AND (SELECT count(*) FROM work_org_members z JOIN users v ON v.id::text=z.user_id WHERE z.tenant_id=$1 AND z.org_id=c.org_id AND lower(to_jsonb(v)->>'email')=lower(k.email))=1`, t, HiddenBy); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO business_contacts(tenant_id,id,company_id,user_id,name,email,created_by,updated_by)
 SELECT $1,gen_random_uuid(),c.id,x.user_id,COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username),COALESCE(to_jsonb(u)->>'email',''),$2,$2
 FROM work_org_members x JOIN business_companies c ON c.tenant_id=$1 AND c.org_id=x.org_id JOIN users u ON u.id::text=x.user_id
 WHERE x.tenant_id=$1 AND u.status<>'deleted' AND NOT EXISTS(SELECT 1 FROM business_contacts k WHERE k.company_id=c.id AND k.user_id=x.user_id)`, t, HiddenBy)
		return err
	})
}

// OrgsChanged is Adopt after a change in Work, which has already happened.
func (m *Module) OrgsChanged(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := m.Adopt(ctx); err != nil {
		slog.ErrorContext(ctx, "Business: organisations of Work were not taken over; the next start tries again", "error", err)
	}
}
