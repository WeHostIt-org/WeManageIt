package business

import (
	"context"
	"net/http"
	"slices"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Bills of suppliers are checked against what was ordered before anyone
// pays them. Paying happens in your accounting system.

// BillInput is a bill from a supplier.
type BillInput struct {
	SupplierID string `json:"supplierId"`
	// OrderID is the purchase it is for, or empty.
	OrderID string `json:"orderId"`
	// Number is the supplier's own.
	Number string `json:"number"`
	// Amount is before tax.
	Amount   string `json:"amount"`
	Tax      string `json:"tax"`
	BilledOn string `json:"billedOn"`
	// PayBy is the last day to pay it. Empty takes the supplier's terms.
	PayBy    string `json:"payBy"`
	Revision int    `json:"revision"`
	// File is the bill itself, only for a new one; after that, add files.
	File *FileInput `json:"file"`
}

// Bill is a bill and what was found when it was checked.
type Bill struct {
	ID string `json:"id"`
	BillInput
	Supplier string `json:"supplier"`
	Order    string `json:"order"`
	// State is new, approved, rejected or aside.
	State string `json:"state"`
	// Check is match, more (than was ordered), early (not everything
	// arrived), copy (of another bill) or none (no order). A bill can fail
	// in more than one way; the worst is named.
	Check string `json:"check"`
	// Ordered is the order's total, and Before what other bills for it came
	// to that were not turned down.
	Ordered string `json:"ordered"`
	Before  string `json:"before"`
	// More is how much it is over the order, or empty.
	More string `json:"more"`
	// CopyOf is the day the other bill was dated.
	CopyOf    string `json:"copyOf"`
	Reason    string `json:"reason"`
	DecidedBy string `json:"decidedBy"`
	Files     []File `json:"files"`
	AddedOn   string `json:"addedOn"`
	AddedBy   string `json:"addedBy"`
}

// BillList are bills, those that wait for an answer first.
type BillList struct {
	Bills    []Bill `json:"bills"`
	Currency string `json:"currency"`
}

// BillAnswer approves a bill, rejects it, or sets a copy aside.
type BillAnswer struct {
	// State is approved, rejected or aside.
	State  string `json:"state"`
	Reason string `json:"reason"`
}

func (m *Module) bills(ctx context.Context, q querier, where string, args ...any) ([]Bill, error) {
	rows, err := q.Query(ctx, `SELECT b.id::text,b.supplier_id::text,COALESCE(b.order_id::text,''),b.number,b.amount::text,b.tax::text,b.billed_on::text,COALESCE(b.pay_by::text,''),b.revision,s.name,COALESCE(o.number,''),b.state,COALESCE(o.total::text,''),COALESCE(o.state,''),
 (SELECT COALESCE(sum(x.amount),0)::numeric(14,2)::text FROM business_bills x WHERE x.order_id=b.order_id AND x.id<>b.id AND x.state IN ('new','approved') AND (x.created_at,x.id)<(b.created_at,b.id)),
 COALESCE((SELECT x.billed_on::text FROM business_bills x WHERE x.tenant_id=b.tenant_id AND x.supplier_id=b.supplier_id AND lower(regexp_replace(x.number,'[^[:alnum:]]','','g'))=lower(regexp_replace(b.number,'[^[:alnum:]]','','g')) AND x.id<>b.id AND x.state IN ('new','approved') AND (x.created_at,x.id)<(b.created_at,b.id) ORDER BY x.created_at LIMIT 1),''),
 b.reason,b.decided_by,(b.created_at AT TIME ZONE 'UTC')::date::text,b.created_by FROM business_bills b JOIN business_companies s ON s.id=b.supplier_id LEFT JOIN business_orders o ON o.id=b.order_id WHERE b.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (b Bill, err error) {
		var state string
		b.Files = []File{}
		if err = row.Scan(&b.ID, &b.SupplierID, &b.OrderID, &b.Number, &b.Amount, &b.Tax, &b.BilledOn, &b.PayBy, &b.Revision, &b.Supplier, &b.Order, &b.State, &b.Ordered, &state, &b.Before, &b.CopyOf, &b.Reason, &b.DecidedBy, &b.AddedOn, &b.AddedBy); err != nil {
			return b, err
		}
		over := int64(0)
		if b.OrderID != "" {
			over = cash(b.Before) + cash(b.Amount) - cash(b.Ordered)
		}
		if over > 0 {
			b.More = cents(over)
		}
		switch {
		case b.CopyOf != "":
			b.Check = "copy"
		case b.OrderID == "":
			b.Check = "none"
		case over > 0:
			b.Check = "more"
		case state != "received":
			b.Check = "early"
		default:
			b.Check = "match"
		}
		return b, nil
	})
	return append([]Bill{}, list...), err
}

func (m *Module) bill(ctx context.Context, q querier, id, lock string) (Bill, error) {
	list, err := m.bills(ctx, q, `AND b.id::text=$2 `+lock, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Bill not found"}
	}
	if err != nil {
		return Bill{}, err
	}
	b := list[0]
	b.Files, err = m.files(ctx, q, "bill_id", b.ID)
	return b, err
}

func (m *Module) listBills(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := BillList{}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Bills, err = m.bills(ctx, m.DB, `ORDER BY b.state<>'new',b.created_at DESC,b.id LIMIT 2000`); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT bill_id::text,id::text,name,file_type,size,digest,created_by,created_at FROM business_files WHERE tenant_id=$1 AND bill_id IS NOT NULL ORDER BY created_at,id`, owner(ctx))
	if err != nil {
		return nil, err
	}
	var bill string
	var f File
	of := map[string][]File{}
	if _, err = pgx.ForEachRow(rows, []any{&bill, &f.ID, &f.Name, &f.Type, &f.Size, &f.Digest, &f.By, &f.At}, func() error { of[bill] = append(of[bill], f); return nil }); err != nil {
		return nil, err
	}
	for i := range out.Bills {
		if x := of[out.Bills[i].ID]; x != nil {
			out.Bills[i].Files = x
		}
	}
	return out, nil
}

func (b *BillInput) check() error {
	if err := tidyAll(tidy{"The bill's number", &b.Number, 60}); err != nil {
		return err
	}
	if b.SupplierID == "" {
		return bad("Choose a supplier")
	}
	if b.Number == "" {
		return bad("Write the number on the bill")
	}
	if n, err := amount("The amount", &b.Amount); err != nil || n == 0 {
		if err == nil {
			err = bad("Write the amount before tax")
		}
		return err
	}
	if _, err := amount("The tax", &b.Tax); err != nil {
		return err
	}
	if b.BilledOn == "" {
		return bad("Write the day on the bill")
	}
	if err := checkDay("The day on the bill", b.BilledOn); err != nil {
		return err
	}
	return checkDay("The day to pay by", b.PayBy)
}

func (m *Module) saveBill(w http.ResponseWriter, r *http.Request) (any, error) {
	var in BillInput
	if !platform.DecodeLimit(w, r, &in, mostDocument*4/3+64<<10) {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("bill")
	var out Bill
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		if id != "" {
			old, err := m.bill(ctx, tx, id, `FOR UPDATE OF b`)
			if err != nil {
				return err
			}
			if old.State != "new" {
				return conflict("This bill was answered. Open it again first")
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			before = old
		}
		c, err := supplies(ctx, tx, in.SupplierID)
		if err != nil {
			return err
		}
		if in.OrderID != "" {
			var fits bool
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_orders WHERE tenant_id=$1 AND id::text=$2 AND supplier_id=$3 AND state IN ('ordered','received'))`, owner(ctx), in.OrderID, c.ID).Scan(&fits); err != nil {
				return err
			}
			if !fits {
				return bad("That order is not one %s has", c.Name)
			}
		}
		if in.PayBy == "" {
			in.PayBy = dayAfter(in.BilledOn, 0, c.Billing.Terms)
		}
		if id == "" {
			id = platform.ID()
			if _, err = tx.Exec(ctx, `INSERT INTO business_bills(tenant_id,id,supplier_id,number,amount,billed_on,created_by) VALUES($1,$2::uuid,$3,$4,$5::text::numeric,$6::date,$7)`, owner(ctx), id, c.ID, in.Number, in.Amount, in.BilledOn, who(r)); err != nil {
				return err
			}
			if in.File != nil {
				if err = m.putFile(ctx, tx, "bill_id", id, who(r), *in.File); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_bills SET supplier_id=$3,order_id=NULLIF($4,'')::uuid,number=$5,amount=$6::text::numeric,tax=$7::text::numeric,billed_on=$8::date,pay_by=$9::date,updated_by=$10,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`,
			owner(ctx), id, c.ID, in.OrderID, in.Number, in.Amount, in.Tax, in.BilledOn, in.PayBy, who(r)); err != nil {
			return err
		}
		if out, err = m.bill(ctx, tx, id, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.bill.save", c.Name+"/"+out.Number, before, out)
	})
}

// answerBill decides about a bill. Approving one that is more than was
// ordered needs a reason, and a second copy cannot be approved.
func (m *Module) answerBill(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[BillAnswer](w, r)
	if !ok {
		return answered{}, nil
	}
	var err error
	if in.Reason, err = block("The reason", in.Reason, 1000); err != nil {
		return nil, err
	}
	if !slices.Contains([]string{"new", "approved", "rejected", "aside"}, in.State) {
		return nil, bad("state is approved, rejected, aside, or new to open it again")
	}
	ctx := r.Context()
	var out Bill
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// Two bills for one order are answered one after the other.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':wmi.business.bills'),$1::bigint::int)`, owner(ctx)); err != nil {
			return err
		}
		b, err := m.bill(ctx, tx, r.PathValue("bill"), `FOR UPDATE OF b`)
		if err != nil {
			return err
		}
		if (b.State == "new") == (in.State == "new") {
			return conflict("This bill was answered meanwhile. Load the page again")
		}
		switch {
		case in.State == "approved" && b.Check == "copy":
			return conflict("This is the same bill as the one of %s. Paying both pays twice", longDay(b.CopyOf))
		case in.State == "approved" && b.Check == "more" && in.Reason == "":
			return bad("It is %s more than was ordered. Write why you approve it", b.More)
		case in.State == "rejected" && in.Reason == "":
			return bad("Write why you reject it")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_bills SET state=$3,reason=$4,decided_by=CASE WHEN $3='new' THEN '' ELSE $5 END,decided_at=CASE WHEN $3='new' THEN NULL ELSE $6::timestamptz END,updated_by=$5,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), b.ID, in.State, in.Reason, who(r), m.now()); err != nil {
			return err
		}
		if out, err = m.bill(ctx, tx, b.ID, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.bill."+in.State, b.Supplier+"/"+b.Number, nil, map[string]string{"reason": in.Reason, "check": b.Check})
	})
}
