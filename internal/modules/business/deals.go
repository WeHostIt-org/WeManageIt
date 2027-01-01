package business

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// DealStages are where a deal can be; agreed and lost close it.
var DealStages = []string{"new", "talking", "quote", "agreed", "lost"}

// amountText is money as people write it, kept exact: no floats.
var amountText = regexp.MustCompile(`^[0-9]{1,12}(\.[0-9]{1,2})?$`)

// DealInput is something you are selling.
type DealInput struct {
	CompanyID string `json:"companyId"`
	Name      string `json:"name"`
	// Stage is new, talking, quote, agreed or lost.
	Stage string `json:"stage"`
	// Value is an exact amount, such as 1250.00, in the workspace's currency.
	Value string `json:"value"`
	// Per is month, year or once.
	Per      string `json:"per"`
	NextStep string `json:"nextStep"`
	OwnerID  string `json:"ownerId"`
	// ExpectedOn is the day it may be agreed, as 2027-01-31, or empty.
	ExpectedOn string `json:"expectedOn"`
	Notes      string `json:"notes"`
	// Fields are the workspace's own fields. Left out, they stay.
	Fields   Values `json:"fields"`
	Revision int    `json:"revision"`
}

// Deal is a deal with the company it is for.
type Deal struct {
	ID string `json:"id"`
	DealInput
	Company   string     `json:"company"`
	Owner     string     `json:"owner"`
	ClosedAt  *time.Time `json:"closedAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// DealList is every open deal, and those closed in the last 90 days.
type DealList struct {
	Deals    []Deal `json:"deals"`
	Currency string `json:"currency"`
	// Chances are what the forecast counts each stage for, and Suggested
	// what your own closed deals say, once there are 20 of them.
	Chances   Chances  `json:"chances"`
	Suggested *Chances `json:"suggested"`
}

const dealSelect = `SELECT d.id::text,d.company_id::text,d.name,d.stage,d.value::text,d.per,d.next_step,COALESCE(d.owner_id::text,''),COALESCE(d.expected_on::text,''),d.notes,d.revision,c.name,COALESCE(p.name,''),d.closed_at,d.updated_at,d.fields
 FROM business_deals d JOIN business_companies c ON c.id=d.company_id LEFT JOIN business_people p ON p.id=d.owner_id WHERE d.tenant_id=$1`

func scanDeal(row pgx.CollectableRow) (Deal, error) {
	var d Deal
	return d, row.Scan(&d.ID, &d.CompanyID, &d.Name, &d.Stage, &d.Value, &d.Per, &d.NextStep, &d.OwnerID, &d.ExpectedOn, &d.Notes, &d.Revision, &d.Company, &d.Owner, &d.ClosedAt, &d.UpdatedAt, &d.Fields)
}

func dealByID(ctx context.Context, q querier, id string) (Deal, error) {
	rows, err := q.Query(ctx, dealSelect+` AND d.id::text=$2`, owner(ctx), id)
	if err != nil {
		return Deal{}, err
	}
	d, err := pgx.CollectExactlyOneRow(rows, scanDeal)
	if err == pgx.ErrNoRows {
		err = &refusal{404, "Deal not found"}
	}
	return d, err
}

func (m *Module) listDeals(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	set, err := settings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, dealSelect+` AND ($2='' OR d.company_id::text=$2) AND (d.closed_at IS NULL OR d.closed_at>$3) ORDER BY d.updated_at DESC,d.id LIMIT 2000`,
		owner(ctx), r.URL.Query().Get("company"), m.now().AddDate(0, 0, -90))
	if err != nil {
		return nil, err
	}
	out := DealList{Deals: []Deal{}, Currency: set.Currency, Chances: set.Chances}
	list, err := pgx.CollectRows(rows, scanDeal)
	if list != nil {
		out.Deals = list
	}
	if err == nil {
		out.Suggested, err = m.suggest(ctx)
	}
	return out, err
}

// enoughDeals is how many closed deals say something about the next one.
const enoughDeals = 20

// suggest works the chances out from what became of the deals that reached
// each stage. A stage few reached keeps its usual chance.
func (m *Module) suggest(ctx context.Context) (*Chances, error) {
	var closed int
	var n [3]int
	var won [3]int
	if err := m.DB.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE 'new'=ANY(reached)),count(*) FILTER(WHERE 'talking'=ANY(reached)),count(*) FILTER(WHERE 'quote'=ANY(reached)),
 count(*) FILTER(WHERE 'new'=ANY(reached) AND stage='agreed'),count(*) FILTER(WHERE 'talking'=ANY(reached) AND stage='agreed'),count(*) FILTER(WHERE 'quote'=ANY(reached) AND stage='agreed')
 FROM business_deals WHERE tenant_id=$1 AND stage IN ('agreed','lost')`, owner(ctx)).Scan(&closed, &n[0], &n[1], &n[2], &won[0], &won[1], &won[2]); err != nil || closed < enoughDeals {
		return nil, err
	}
	out := usualChances
	for i, to := range []*int{&out.New, &out.Talking, &out.Quote} {
		if n[i] >= enoughDeals/2 {
			*to = (100*won[i] + n[i]/2) / n[i]
		}
	}
	return &out, nil
}

func (d *DealInput) check() error {
	if err := tidyAll(tidy{"The name", &d.Name, 120}, tidy{"The next step", &d.NextStep, 200}); err != nil {
		return err
	}
	if d.Name == "" {
		return bad("Write what they want")
	}
	if d.CompanyID == "" {
		return bad("Choose a company")
	}
	if d.Stage == "" {
		d.Stage = "new"
	}
	if !slices.Contains(DealStages, d.Stage) {
		return bad("stage is new, talking, quote, agreed or lost")
	}
	if d.Per == "" {
		d.Per = "month"
	}
	if d.Per != "month" && d.Per != "year" && d.Per != "once" {
		return bad("per is month, year or once")
	}
	if d.Value = strings.TrimSpace(d.Value); d.Value == "" {
		d.Value = "0"
	}
	if !amountText.MatchString(d.Value) {
		return bad("The value is an amount such as 1250 or 1250.50")
	}
	if _, err := time.Parse(time.DateOnly, d.ExpectedOn); d.ExpectedOn != "" && err != nil {
		return bad("The day it may be agreed is written as 2027-01-31")
	}
	var err error
	d.Notes, err = block("The notes", d.Notes, 10_000)
	return err
}

func (m *Module) saveDeal(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[DealInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("deal")
	var out Deal
	prospect := false
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before *Deal
		if id != "" {
			old, err := dealByID(ctx, tx, id)
			if err != nil {
				return err
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			before = &old
		}
		c, err := companyByID(ctx, tx, in.CompanyID)
		if err != nil {
			return err
		}
		if in.OwnerID != "" && (before == nil || before.OwnerID != in.OwnerID) {
			var there bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_people WHERE tenant_id=$1 AND id::text=$2)`, owner(ctx), in.OwnerID).Scan(&there); err != nil {
				return err
			}
			if !there {
				return bad("The person who looks after it was not found")
			}
		}
		if err = filled(ctx, tx, "deal", in.Fields); err != nil {
			return err
		}
		var was Values
		if before != nil {
			was = before.Fields
		}
		if in.Fields, err = fit(ctx, tx, "deal", was, in.Fields); err != nil {
			return err
		}
		closed := in.Stage == "agreed" || in.Stage == "lost"
		if before == nil {
			id, err = newDeal(ctx, tx, who(r), c.ID, in)
		} else {
			tag, e := tx.Exec(ctx, `UPDATE business_deals SET company_id=$4,name=$5,closed_at=CASE WHEN NOT $12 THEN NULL WHEN stage=$6 THEN closed_at ELSE now() END,stage=$6,value=$7::text::numeric,per=$8,next_step=$9,
 owner_id=NULLIF($10,'')::uuid,notes=$11,expected_on=NULLIF($14,'')::date,reached=CASE WHEN $6=ANY(reached) THEN reached ELSE reached||$6::text END,fields=$15,updated_by=$13,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`,
				owner(ctx), id, in.Revision, c.ID, in.Name, in.Stage, in.Value, in.Per, in.NextStep, in.OwnerID, in.Notes, closed, who(r), in.ExpectedOn, in.Fields)
			if err = e; err == nil && tag.RowsAffected() == 0 {
				err = errChanged
			}
		}
		if err != nil {
			return err
		}
		// Whoever agrees to a deal is a customer.
		if prospect = in.Stage == "agreed" && c.Kind == "prospect"; prospect {
			if _, err = tx.Exec(ctx, `UPDATE business_companies SET kind='customer',since=COALESCE(since,$3::date),updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID, m.today(), who(r)); err != nil {
				return err
			}
			if err = audit(ctx, tx, r, "business.company.update", c.Name, map[string]string{"kind": "prospect"}, map[string]string{"kind": "customer"}); err != nil {
				return err
			}
		}
		if out, err = dealByID(ctx, tx, id); err != nil {
			return err
		}
		if before == nil {
			return audit(ctx, tx, r, "business.deal.create", out.Company+"/"+out.Name, nil, out)
		}
		return audit(ctx, tx, r, "business.deal.update", out.Company+"/"+out.Name, before, out)
	})
	if err == nil && prospect {
		m.fire(ctx, EventCustomer, out.CompanyID, "", nil)
	}
	return out, err
}

// newDeal stores a checked deal.
func newDeal(ctx context.Context, tx pgx.Tx, by, company string, in DealInput) (string, error) {
	id := platform.ID()
	if in.Fields == nil {
		in.Fields = Values{}
	}
	_, err := tx.Exec(ctx, `INSERT INTO business_deals(tenant_id,id,company_id,name,stage,value,per,next_step,owner_id,notes,closed_at,created_by,updated_by,expected_on,reached,fields)
 VALUES($1,$2,$3,$4,$5,$6::text::numeric,$7,$8,NULLIF($9,'')::uuid,$10,CASE WHEN $11 THEN now() END,$12,$12,NULLIF($13,'')::date,ARRAY[$5::text],$14)`,
		owner(ctx), id, company, in.Name, in.Stage, in.Value, in.Per, in.NextStep, in.OwnerID, in.Notes, in.Stage == "agreed" || in.Stage == "lost", by, in.ExpectedOn, in.Fields)
	return id, err
}

func (m *Module) deleteDeal(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		d, err := dealByID(ctx, tx, r.PathValue("deal"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_deals WHERE tenant_id=$1 AND id=$2`, owner(ctx), d.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.deal.delete", d.Company+"/"+d.Name, d, nil)
	})
}
