package business

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Purchasing: anyone in the directory asks for what they need, whoever the
// spending rules name approves it, and those who manage purchasing order
// and receive it.

// SpendingSettings are the rules for purchases and expenses.
type SpendingSettings struct {
	Orders Series `json:"orders"`
	Prices Series `json:"prices"`
	// Over is the amount above which a purchase needs approval, and
	// ApproverID who gives it, or empty for whoever they report to.
	Over       string `json:"over"`
	ApproverID string `json:"approverId"`
	// Limits are for expenses, one for each category.
	Limits []ExpenseLimit `json:"limits"`
	// ReceiptFrom is the amount from which a claim needs a receipt.
	ReceiptFrom string `json:"receiptFrom"`
	Currency    string `json:"currency"`
	Revision    int    `json:"revision"`
}

// ExpenseLimit is a category of expenses.
type ExpenseLimit struct {
	Category string `json:"category"`
	// Most is the most for a claim, or for each person; 0 is no limit.
	Most   string `json:"most"`
	Person bool   `json:"person"`
}

func (m *Module) spending(ctx context.Context, q querier) (SpendingSettings, error) {
	s := SpendingSettings{Over: "500.00", ReceiptFrom: "25.00", Limits: []ExpenseLimit{{"Travel", "300.00", false}, {"Meals", "60.00", true}, {"Training", "500.00", false}, {"Other", "100.00", false}}}
	saved := s
	saved.Limits = nil
	if err := readData(ctx, q, "business_spending_settings", &saved, &saved.Revision); err != nil {
		return s, err
	}
	if saved.Revision > 0 {
		s = saved
	}
	var err error
	if s.Orders, err = m.seriesOf(ctx, q, "order"); err != nil {
		return s, err
	}
	if s.Prices, err = m.seriesOf(ctx, q, "prices"); err != nil {
		return s, err
	}
	s.Currency, err = m.currency(ctx, q)
	return s, err
}

// spender is whoever may ask for a purchase or claim an expense: people in
// the directory, and those who manage purchasing.
func (m *Module) spender(ctx context.Context, q querier, r *http.Request) (*Person, error) {
	p, err := m.self(ctx, q, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	if p != nil && p.State == "left" {
		p = nil
	}
	if p == nil && !m.may(r, PurchasingRead) {
		return nil, &refusal{404, "Your account is not in the directory yet. Someone who manages people can add it"}
	}
	return p, nil
}

func (m *Module) readSpending(_ http.ResponseWriter, r *http.Request) (any, error) {
	if _, err := m.spender(r.Context(), m.DB, r); err != nil {
		return nil, err
	}
	return m.spending(r.Context(), m.DB)
}

func (m *Module) saveSpending(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[SpendingSettings](w, r)
	if !ok {
		return answered{}, nil
	}
	if _, err := amount("The amount", &in.Over); err != nil {
		return nil, err
	}
	if _, err := amount("The amount for a receipt", &in.ReceiptFrom); err != nil {
		return nil, err
	}
	if len(in.Limits) == 0 || len(in.Limits) > 30 {
		return nil, bad("Keep between 1 and 30 categories")
	}
	names := map[string]bool{}
	for i := range in.Limits {
		l := &in.Limits[i]
		if err := tidyAll(tidy{"The category", &l.Category, 60}); err != nil {
			return nil, err
		}
		if l.Category == "" || names[strings.ToLower(l.Category)] {
			return nil, bad("Give every category a name of its own")
		}
		names[strings.ToLower(l.Category)] = true
		if _, err := amount("The limit for "+l.Category, &l.Most); err != nil {
			return nil, err
		}
	}
	ctx := r.Context()
	var out SpendingSettings
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		before, err := m.spending(ctx, tx)
		if err != nil {
			return err
		}
		if before.Revision != in.Revision {
			return errChanged
		}
		if in.ApproverID != "" {
			if _, err = m.personByID(ctx, tx, in.ApproverID); err != nil {
				return err
			}
		}
		if err = m.saveSeries(ctx, tx, "order", in.Orders); err != nil {
			return err
		}
		if err = m.saveSeries(ctx, tx, "prices", in.Prices); err != nil {
			return err
		}
		if err = writeData(ctx, tx, "business_spending_settings", who(r), in, in.Revision+1); err != nil {
			return err
		}
		if out, err = m.spending(ctx, tx); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.spending.settings", "Purchasing", before, out)
	})
}

// OrderLine is something to buy.
type OrderLine struct {
	// PartID is the part in stock it is, or empty.
	PartID   string `json:"partId"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
	// Price is for one, before tax.
	Price string `json:"price"`
	// Received is how many arrived.
	Received int `json:"received"`
}

// OrderInput asks for a purchase.
type OrderInput struct {
	// SupplierID can be left out until it is ordered.
	SupplierID string      `json:"supplierId"`
	Why        string      `json:"why"`
	Lines      []OrderLine `json:"lines"`
	// ProjectID and CentreID say what it is for, or are empty.
	ProjectID string `json:"projectId"`
	CentreID  string `json:"centreId"`
	Revision  int    `json:"revision"`
}

// Order is a purchase and how far it is.
type Order struct {
	ID string `json:"id"`
	// Number is given when it is ordered.
	Number string `json:"number"`
	OrderInput
	Supplier string `json:"supplier"`
	Total    string `json:"total"`
	// State is asked, approved, declined, ordered, received or cancelled.
	State    string `json:"state"`
	PersonID string `json:"personId"`
	By       string `json:"by"`
	// Approver is whom it waits for.
	Approver   string `json:"approver"`
	DecidedBy  string `json:"decidedBy"`
	Answer     string `json:"answer"`
	AskedOn    string `json:"askedOn"`
	OrderedOn  string `json:"orderedOn"`
	ExpectedOn string `json:"expectedOn"`
	ReceivedOn string `json:"receivedOn"`
	// Mine says that the reader asked for it, and CanAnswer that they may
	// approve it.
	Mine      bool `json:"mine"`
	CanAnswer bool `json:"canAnswer"`
	// Bill is what became of its bills: none, new or approved.
	Bill string `json:"bill"`
	// OverBudget are the budgets it goes over, for whoever may approve it.
	OverBudget []string `json:"overBudget"`

	account string
}

// OrderList are purchases, newest first.
type OrderList struct {
	Orders []Order `json:"orders"`
	// Suppliers are companies to buy from, and Parts what is kept in stock.
	Suppliers []Ref `json:"suppliers"`
	Parts     []Ref `json:"parts"`
	// Projects and Centres are what a purchase can be for.
	Projects []Ref  `json:"projects"`
	Centres  []Ref  `json:"centres"`
	Currency string `json:"currency"`
	// Over is the amount above which a purchase needs approval, and Approver
	// who gives it for the reader; empty says that nobody has to.
	Over     string `json:"over"`
	Approver string `json:"approver"`
}

// PlaceInput orders a purchase.
type PlaceInput struct {
	SupplierID string `json:"supplierId"`
	ExpectedOn string `json:"expectedOn"`
}

// ReceiveInput takes in what arrived: how many of each line.
type ReceiveInput struct {
	Received []int `json:"received"`
}

func (m *Module) orders(ctx context.Context, q querier, where string, args ...any) ([]Order, error) {
	rows, err := q.Query(ctx, `SELECT o.id::text,COALESCE(o.number,''),COALESCE(o.supplier_id::text,''),COALESCE(s.name,''),o.why,o.lines,o.total::text,o.state,COALESCE(o.person_id::text,''),o.by_name,o.by_account,o.approver,o.decided_by,o.answer,(o.created_at AT TIME ZONE 'UTC')::date::text,COALESCE(o.ordered_on::text,''),COALESCE(o.expected_on::text,''),COALESCE(o.received_on::text,''),o.project_id,COALESCE(o.centre_id::text,''),o.revision,
 COALESCE((SELECT CASE WHEN bool_or(b.state='approved') THEN 'approved' ELSE 'new' END FROM business_bills b WHERE b.order_id=o.id AND b.state IN ('new','approved')),'none')
 FROM business_orders o LEFT JOIN business_companies s ON s.id=o.supplier_id WHERE o.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (o Order, err error) {
		return o, row.Scan(&o.ID, &o.Number, &o.SupplierID, &o.Supplier, &o.Why, &o.Lines, &o.Total, &o.State, &o.PersonID, &o.By, &o.account, &o.Approver, &o.DecidedBy, &o.Answer, &o.AskedOn, &o.OrderedOn, &o.ExpectedOn, &o.ReceivedOn, &o.ProjectID, &o.CentreID, &o.Revision, &o.Bill)
	})
	return append([]Order{}, list...), err
}

func (m *Module) order(ctx context.Context, tx pgx.Tx, id string) (Order, error) {
	list, err := m.orders(ctx, tx, `AND o.id::text=$2 FOR UPDATE OF o`, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Purchase not found"}
	}
	if err != nil {
		return Order{}, err
	}
	return list[0], nil
}

// orderTo finds out who the reader is to some purchases.
func (m *Module) orderTo(ctx context.Context, q querier, r *http.Request, named string, list []Order) error {
	u := platform.CurrentUser(r)
	for i := range list {
		o := &list[i]
		if o.Mine = o.account == u.ID; o.Mine || o.State != "asked" {
			continue
		}
		var err error
		if o.CanAnswer, _, err = m.approves(ctx, q, r, named, o.PersonID, o.account, PurchasingManage); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) listOrders(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.spender(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	s, err := m.spending(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := OrderList{Currency: s.Currency, Over: s.Over}
	if out.Orders, err = m.orders(ctx, m.DB, `ORDER BY o.created_at DESC,o.id LIMIT 2000`); err != nil {
		return nil, err
	}
	if err = m.orderTo(ctx, m.DB, r, s.ApproverID, out.Orders); err != nil {
		return nil, err
	}
	for i := range out.Orders {
		o := &out.Orders[i]
		if o.OverBudget = []string{}; o.CanAnswer {
			if o.OverBudget, err = m.overBudget(ctx, m.DB, "purchases", o.PersonID, o.ProjectID, o.CentreID, "", cash(o.Total)); err != nil {
				return nil, err
			}
		}
	}
	if out.Projects, out.Centres, err = m.purposes(ctx, m.DB); err != nil {
		return nil, err
	}
	if !m.may(r, PurchasingRead) {
		out.Orders = slices.DeleteFunc(out.Orders, func(o Order) bool { return !o.Mine && !o.CanAnswer })
	}
	if _, out.Approver, err = m.approvers(ctx, m.DB, s.ApproverID, p, platform.CurrentUser(r).ID, PurchasingManage); err != nil {
		return nil, err
	}
	if out.Suppliers, err = refs(ctx, m.DB, `SELECT id::text,name FROM business_companies WHERE tenant_id=$1 AND kind='supplier' AND archived_at IS NULL ORDER BY lower(name),id LIMIT 5000`); err != nil {
		return nil, err
	}
	out.Parts, err = refs(ctx, m.DB, `SELECT id::text,name||CASE WHEN place='' THEN '' ELSE ', '||place END FROM business_parts WHERE tenant_id=$1 AND archived_at IS NULL ORDER BY lower(name),id LIMIT 5000`)
	return out, err
}

func refs(ctx context.Context, q querier, sql string) ([]Ref, error) {
	rows, err := q.Query(ctx, sql, owner(ctx))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	return append([]Ref{}, list...), err
}

func checkOrderLines(lines []OrderLine) (total int64, err error) {
	if len(lines) == 0 || len(lines) > mostLines {
		return 0, bad("Write 1 to %d things to buy", mostLines)
	}
	for i := range lines {
		l := &lines[i]
		if err = tidyAll(tidy{"What you need", &l.Name, 160}); err != nil {
			return 0, err
		}
		if l.Name == "" {
			return 0, bad("Write what you need")
		}
		if l.PartID != "" && !uuidText.MatchString(l.PartID) {
			return 0, bad("A part was not found")
		}
		if l.Quantity < 1 || l.Quantity > 100_000 {
			return 0, bad("The quantity of %s is 1 to 100,000", l.Name)
		}
		n, err := amount("The price of "+l.Name, &l.Price)
		if err != nil {
			return 0, err
		}
		l.Received = 0
		total += n * int64(l.Quantity)
	}
	if total > 99_999_999_999 {
		return 0, bad("That is more than one purchase can be")
	}
	return total, nil
}

// supplies says that a company is a supplier that can be bought from.
func supplies(ctx context.Context, q querier, id string) (Company, error) {
	c, err := companyByID(ctx, q, id)
	if err == nil && (c.Kind != "supplier" || c.Archived) {
		err = bad("%s is not one of your suppliers", c.Name)
	}
	return c, err
}

func (m *Module) saveOrder(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[OrderInput](w, r)
	if !ok {
		return answered{}, nil
	}
	var err error
	if in.Why, err = block("Why you need it", in.Why, 2000); err != nil {
		return nil, err
	}
	if in.Why == "" {
		return nil, bad("Say why you need it")
	}
	total, err := checkOrderLines(in.Lines)
	if err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("order")
	var out Order
	var tell []string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		if id != "" {
			old, err := m.order(ctx, tx, id)
			if err != nil {
				return err
			}
			u := platform.CurrentUser(r)
			if old.account != u.ID && !m.may(r, PurchasingManage) {
				return &refusal{404, "Purchase not found"}
			}
			if old.State != "asked" && old.State != "approved" && old.State != "declined" {
				return conflict("It was ordered, so it stays as it is")
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			before = old
		}
		var err error
		if id, tell, err = m.putOrder(ctx, tx, r, id, in, total); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, id); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.order.save", first(out.Why, 80), before, out)
	})
	if err == nil {
		m.tellOrder(ctx, tell, out)
		out.Mine = out.account == platform.CurrentUser(r).ID
	}
	return out, err
}

func (m *Module) tellOrder(ctx context.Context, tell []string, o Order) {
	currency, err := m.currency(ctx, m.DB)
	if err == nil && len(tell) > 0 {
		about := first(o.Why, 200)
		if over, err := m.overBudget(ctx, m.DB, "purchases", o.PersonID, o.ProjectID, o.CentreID, "", cash(o.Total)); err == nil && len(over) > 0 {
			about += "\nGoes over the budget " + strings.Join(over, ", ")
		}
		m.tellAll(ctx, tell, Note{"business.order", o.By + " wants to buy for " + money(currency, cash(o.Total)), about, "/#Business%20purchasing?order=" + o.ID})
	}
}

// putOrder writes a checked purchase, and says who has to be asked about
// it. A change asks again, unless the total did not go up.
func (m *Module) putOrder(ctx context.Context, tx pgx.Tx, r *http.Request, id string, in OrderInput, total int64) (string, []string, error) {
	u := platform.CurrentUser(r)
	p, err := m.spender(ctx, tx, r)
	if err != nil {
		return "", nil, err
	}
	if in.SupplierID != "" {
		if _, err = supplies(ctx, tx, in.SupplierID); err != nil {
			return "", nil, err
		}
	}
	if err = m.purpose(ctx, tx, in.ProjectID, in.CentreID); err != nil {
		return "", nil, err
	}
	for _, l := range in.Lines {
		if l.PartID == "" {
			continue
		}
		var there bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_parts WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL)`, owner(ctx), l.PartID).Scan(&there); err != nil {
			return "", nil, err
		}
		if !there {
			return "", nil, bad("%s is not in stock any more", l.Name)
		}
	}
	account, person := u.ID, ""
	if p != nil {
		person = p.ID
	}
	granted := false
	if id != "" {
		old, err := m.order(ctx, tx, id)
		if err != nil {
			return "", nil, err
		}
		// Someone who manages purchasing puts a request right; it stays that
		// of whoever asked.
		account, person, p = old.account, old.PersonID, nil
		if person != "" {
			x, err := m.personByID(ctx, tx, person)
			if err != nil {
				return "", nil, err
			}
			p = &x
		}
		granted = old.State == "approved" && total <= cash(old.Total)
	}
	s, err := m.spending(ctx, tx)
	if err != nil {
		return "", nil, err
	}
	state, name, answer := "approved", "", ""
	var tell []string
	if total > cash(s.Over) && !granted {
		if tell, name, err = m.approvers(ctx, tx, s.ApproverID, p, account, PurchasingManage); err != nil {
			return "", nil, err
		}
		if state = "asked"; len(tell) == 0 {
			state, answer = "approved", "Nobody else could be asked"
		}
	}
	if id == "" {
		id = platform.ID()
		if _, err = tx.Exec(ctx, `INSERT INTO business_orders(tenant_id,id,why,state,person_id,by_account,by_name) VALUES($1,$2::uuid,$3,$4,NULLIF($5,'')::uuid,$6,$7)`, owner(ctx), id, in.Why, state, person, u.ID, m.nameOf(ctx, tx, r)); err != nil {
			return "", nil, err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE business_orders SET supplier_id=NULLIF($3,'')::uuid,why=$4,lines=$5,total=$6::text::numeric,state=$7,approver=$8,decided_by=CASE WHEN $9 THEN decided_by ELSE '' END,answer=CASE WHEN $9 THEN answer ELSE $10 END,updated_by=$11,project_id=$12,centre_id=NULLIF($13,'')::uuid,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`,
		owner(ctx), id, in.SupplierID, in.Why, in.Lines, cents(total), state, name, granted, answer, who(r), in.ProjectID, in.CentreID)
	return id, tell, err
}

func (m *Module) answerOrder(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AnswerInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Order
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		o, err := m.order(ctx, tx, r.PathValue("order"))
		if err != nil {
			return err
		}
		s, err := m.spending(ctx, tx)
		if err != nil {
			return err
		}
		may, _, err := m.approves(ctx, tx, r, s.ApproverID, o.PersonID, o.account, PurchasingManage)
		if err != nil {
			return err
		}
		if !may {
			return &refusal{403, "Someone else has to approve this purchase"}
		}
		if o.State != "asked" {
			return conflict("This purchase does not wait for approval")
		}
		state, action := "declined", "business.order.decline"
		if in.Approve {
			state, action = "approved", "business.order.approve"
		}
		if _, err = tx.Exec(ctx, `UPDATE business_orders SET state=$3,approver='',decided_by=$4,decided_at=$5,answer=$6,updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), o.ID, state, who(r), m.now(), in.Note); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, o.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, first(o.Why, 80), nil, map[string]string{"total": o.Total, "note": in.Note})
	})
	if err == nil {
		title := "Your purchase was approved"
		if !in.Approve {
			title = "Your purchase was declined"
		}
		m.tellAll(ctx, []string{out.account}, Note{"business.order", title, strings.TrimSpace(first(out.Why, 120) + "\n" + in.Note), "/#Business%20purchasing?order=" + out.ID})
		if in.Approve {
			m.tellHolders(ctx, PurchasingManage, platform.CurrentUser(r).ID, Note{"business.order", "Ready to order: " + first(out.Why, 120), "Asked for by " + out.By + ".", "/#Business%20purchasing?order=" + out.ID})
		}
	}
	return out, err
}

// placeOrder gives an approved purchase its number.
func (m *Module) placeOrder(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PlaceInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := checkDay("The day it arrives", in.ExpectedOn); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Order
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		o, err := m.order(ctx, tx, r.PathValue("order"))
		if err != nil {
			return err
		}
		if o.State != "approved" {
			return conflict("Only an approved purchase can be ordered")
		}
		supplier := in.SupplierID
		if supplier == "" {
			supplier = o.SupplierID
		}
		if supplier == "" {
			return bad("Choose a supplier")
		}
		if _, err = supplies(ctx, tx, supplier); err != nil {
			return err
		}
		number, err := m.giveNumber(ctx, tx, "order")
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_orders SET state='ordered',number=$3,supplier_id=$4::uuid,ordered_on=$5::date,expected_on=NULLIF($6,'')::date,updated_by=$7,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), o.ID, number, supplier, m.today(), in.ExpectedOn, who(r)); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, o.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.order.place", number, nil, out)
	})
	if err == nil && out.account != platform.CurrentUser(r).ID {
		m.tellAll(ctx, []string{out.account}, Note{"business.order", out.Number + " was ordered", first(out.Why, 200), "/#Business%20purchasing?order=" + out.ID})
	}
	return out, err
}

// receiveOrder takes in what arrived. Parts go into stock at what they
// cost.
func (m *Module) receiveOrder(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ReceiveInput](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	var out Order
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		o, err := m.order(ctx, tx, r.PathValue("order"))
		if err != nil {
			return err
		}
		if o.State != "ordered" {
			return conflict("Only something that was ordered can arrive")
		}
		if len(in.Received) != len(o.Lines) {
			return errChanged
		}
		some, all := false, true
		for i := range o.Lines {
			l, n := &o.Lines[i], in.Received[i]
			if n < 0 || n > l.Quantity-l.Received {
				return bad("At most %d of %s can still arrive", l.Quantity-l.Received, l.Name)
			}
			l.Received += n
			some, all = some || n > 0, all && l.Received == l.Quantity
			if l.PartID != "" && n > 0 {
				if err = m.move(ctx, tx, l.PartID, n, partMove{what: "received", price: l.Price, order: o.ID, by: who(r)}); err != nil {
					return err
				}
			}
		}
		if !some {
			return bad("Write how many arrived")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_orders SET lines=$3,state=CASE WHEN $4 THEN 'received' ELSE state END,received_on=CASE WHEN $4 THEN $5::date END,updated_by=$6,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), o.ID, o.Lines, all, m.today(), who(r)); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, o.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.order.receive", o.Number, nil, in)
	})
	if err == nil && out.State == "received" && out.account != platform.CurrentUser(r).ID {
		m.tellAll(ctx, []string{out.account}, Note{"business.order", out.Number + " arrived", first(out.Why, 200), "/#Business%20purchasing?order=" + out.ID})
	}
	return out, err
}

// cancelOrder stops a purchase. One that was ordered keeps its number.
func (m *Module) cancelOrder(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	var out Order
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		o, err := m.order(ctx, tx, r.PathValue("order"))
		if err != nil {
			return err
		}
		mine := o.account == platform.CurrentUser(r).ID
		if !m.may(r, PurchasingManage) && (!mine || o.State == "ordered") {
			return &refusal{404, "Purchase not found"}
		}
		if o.State == "received" || o.State == "cancelled" || slices.ContainsFunc(o.Lines, func(l OrderLine) bool { return l.Received > 0 }) {
			return conflict("Something of it arrived already, or it was cancelled")
		}
		if o.Bill == "approved" {
			return conflict("Its bill was approved already")
		}
		if _, err = tx.Exec(ctx, `UPDATE business_orders SET state='cancelled',approver='',updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), o.ID, who(r)); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, o.ID); err != nil {
			return err
		}
		out.Mine = mine
		return audit(ctx, tx, r, "business.order.cancel", first(o.Number+" "+o.Why, 80), nil, nil)
	})
}

func (m *Module) orderPDF(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.orders(ctx, m.DB, `AND o.id::text=$2 AND o.number IS NOT NULL`, r.PathValue("order"))
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, &refusal{404, "It has no number yet: order it first"}
	}
	o := list[0]
	c, err := companyByID(ctx, m.DB, o.SupplierID)
	if err != nil {
		return nil, err
	}
	s, err := m.salesSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	if s.Sender == "" {
		people, err := m.peopleSettings(ctx, m.DB)
		if err != nil {
			return nil, err
		}
		s.Sender = people.Company
	}
	d := sheet{title: "Purchase Order " + o.Number, date: o.OrderedOn, from: lines(s.Sender, s.SenderAddress), to: lines(c.Name, c.Address, strings.Trim(c.City+", "+c.Country, ", ")), facts: [][2]string{{"Date", longDay(o.OrderedOn)}}, head: []string{"Item", "Quantity", "Price", "Amount"},
		totals: [][2]string{{"Total, Before Tax", money(s.Currency, cash(o.Total))}}, notes: []string{"Please write " + o.Number + " on your bill."}, foot: strings.TrimSpace(s.Sender + "  " + o.Number)}
	if o.ExpectedOn != "" {
		d.facts = append(d.facts, [2]string{"Expected", longDay(o.ExpectedOn)})
	}
	for _, l := range o.Lines {
		d.rows = append(d.rows, []string{l.Name, strconv.Itoa(l.Quantity), l.Price, cents(cash(l.Price) * int64(l.Quantity))})
	}
	b, err := d.file()
	if err != nil {
		return nil, err
	}
	return sendFile(w, plainName("Purchase Order "+o.Number+".pdf"), "application/pdf", b)
}

// Supplier is a company you buy from.
type Supplier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Terms are the days you have to pay.
	Terms int `json:"terms"`
	// Days is how long delivery took on average, or 0 when nothing arrived
	// yet.
	Days int `json:"days"`
	// Orders and Ordered are the last 12 months.
	Orders  int    `json:"orders"`
	Ordered string `json:"ordered"`
	Notes   string `json:"notes"`
}

// SupplierList are companies you buy from.
type SupplierList struct {
	Suppliers []Supplier `json:"suppliers"`
	Currency  string     `json:"currency"`
}

func (m *Module) listSuppliers(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := SupplierList{}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id::text,c.name,COALESCE((c.billing->>'terms')::int,$3),COALESCE(round(avg(o.received_on-o.ordered_on) FILTER(WHERE o.received_on IS NOT NULL)),0)::int,
 (count(o.id) FILTER(WHERE o.ordered_on>$2::date-365))::int,COALESCE(sum(o.total) FILTER(WHERE o.ordered_on>$2::date-365),0)::numeric(14,2)::text,c.notes
 FROM business_companies c LEFT JOIN business_orders o ON o.supplier_id=c.id AND o.state IN ('ordered','received') WHERE c.tenant_id=$1 AND c.kind='supplier' AND c.archived_at IS NULL GROUP BY c.id ORDER BY lower(c.name),c.id LIMIT 5000`, owner(ctx), m.today(), usualTerms)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Supplier])
	out.Suppliers = append([]Supplier{}, list...)
	return out, err
}
