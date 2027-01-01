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

// Expenses are what people paid for work and want back. Whoever they
// report to answers; paying happens in payroll or accounting.

// ExpenseInput is a claim.
type ExpenseInput struct {
	// Category is one of the spending rules.
	Category string `json:"category"`
	About    string `json:"about"`
	// Amount is what was paid, tax included.
	Amount  string `json:"amount"`
	SpentOn string `json:"spentOn"`
	// People share it, where the limit is for each person.
	People int `json:"people"`
	// CompanyID is the customer it is charged to, or empty.
	CompanyID string `json:"companyId"`
	// ProjectID and CentreID say what it is for, or are empty.
	ProjectID string `json:"projectId"`
	CentreID  string `json:"centreId"`
	Revision  int    `json:"revision"`
	// Receipt is a file, needed from an amount the rules set.
	Receipt *FileInput `json:"receipt"`
}

// Expense is a claim and its answer.
type Expense struct {
	ID string `json:"id"`
	ExpenseInput
	PersonID string `json:"personId"`
	Person   string `json:"person"`
	Company  string `json:"company"`
	// Over is how much it was above the limit when it was sent.
	Over string `json:"over"`
	// State is asked, approved, declined or paid.
	State      string `json:"state"`
	DecidedBy  string `json:"decidedBy"`
	DecidedFor string `json:"decidedFor"`
	Answer     string `json:"answer"`
	PaidOn     string `json:"paidOn"`
	Files      []File `json:"files"`
	Mine       bool   `json:"mine"`
	CanAnswer  bool   `json:"canAnswer"`
}

// ExpenseList are claims the reader may see, those that wait first.
type ExpenseList struct {
	Expenses []Expense `json:"expenses"`
	Currency string    `json:"currency"`
	// Limits and ReceiptFrom are the rules, and Approver who answers the
	// reader's own claims.
	Limits      []ExpenseLimit `json:"limits"`
	ReceiptFrom string         `json:"receiptFrom"`
	Approver    string         `json:"approver"`
	// Claims says that the reader can claim: they are in the directory.
	Claims bool `json:"claims"`
	// ToPay is what is approved and not paid yet.
	ToPay string `json:"toPay"`
	// Projects and Centres are what a claim can be for.
	Projects []Ref `json:"projects"`
	Centres  []Ref `json:"centres"`
}

// ExpensesPaid marks approved claims as paid.
type ExpensesPaid struct {
	IDs    []string `json:"ids"`
	PaidOn string   `json:"paidOn"`
}

func (m *Module) expenses(ctx context.Context, q querier, where string, args ...any) ([]Expense, error) {
	rows, err := q.Query(ctx, `SELECT e.id::text,e.category,e.about,e.amount::text,e.spent_on::text,e.people,COALESCE(e.company_id::text,''),e.project_id,COALESCE(e.centre_id::text,''),e.revision,COALESCE(e.person_id::text,''),COALESCE(p.name,e.by_name),COALESCE(c.name,''),e.over::text,e.state,e.decided_by,e.decided_for,e.answer,COALESCE(e.paid_on::text,'')
 FROM business_expenses e LEFT JOIN business_people p ON p.id=e.person_id LEFT JOIN business_companies c ON c.id=e.company_id WHERE e.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (e Expense, err error) {
		e.Files = []File{}
		return e, row.Scan(&e.ID, &e.Category, &e.About, &e.Amount, &e.SpentOn, &e.People, &e.CompanyID, &e.ProjectID, &e.CentreID, &e.Revision, &e.PersonID, &e.Person, &e.Company, &e.Over, &e.State, &e.DecidedBy, &e.DecidedFor, &e.Answer, &e.PaidOn)
	})
	if err != nil || len(list) == 0 {
		return []Expense{}, err
	}
	ids := make([]string, len(list))
	for i := range list {
		ids[i] = list[i].ID
	}
	rows, err = q.Query(ctx, `SELECT expense_id::text,id::text,name,file_type,size,digest,created_by,created_at FROM business_files WHERE tenant_id=$1 AND expense_id::text=ANY($2) ORDER BY created_at,id`, owner(ctx), ids)
	if err != nil {
		return nil, err
	}
	var id string
	var f File
	of := map[string][]File{}
	if _, err = pgx.ForEachRow(rows, []any{&id, &f.ID, &f.Name, &f.Type, &f.Size, &f.Digest, &f.By, &f.At}, func() error { of[id] = append(of[id], f); return nil }); err != nil {
		return nil, err
	}
	for i := range list {
		if x := of[list[i].ID]; x != nil {
			list[i].Files = x
		}
	}
	return list, nil
}

// expenseFor is a claim the reader may see: their own, one they may answer
// or once answered, or any for those who read purchasing.
func (m *Module) expenseFor(ctx context.Context, q querier, r *http.Request, id string) (Expense, error) {
	list, err := m.expenses(ctx, q, `AND e.id::text=$2`, id)
	if err != nil {
		return Expense{}, err
	}
	if list, err = m.expenseSeen(ctx, q, r, list); err != nil {
		return Expense{}, err
	}
	if len(list) == 0 {
		return Expense{}, &refusal{404, "Expense not found"}
	}
	return list[0], nil
}

func (m *Module) expenseSeen(ctx context.Context, q querier, r *http.Request, list []Expense) ([]Expense, error) {
	self, err := m.self(ctx, q, platform.CurrentUser(r).ID)
	if err != nil {
		return nil, err
	}
	all := m.may(r, PurchasingRead)
	may := map[string]bool{}
	out := []Expense{}
	for _, e := range list {
		e.Mine = self != nil && e.PersonID == self.ID
		if e.PersonID != "" && !e.Mine {
			ok, known := may[e.PersonID]
			if !known {
				if ok, _, err = m.answersFor(ctx, q, r, e.PersonID, PurchasingManage); err != nil {
					return nil, err
				}
				may[e.PersonID] = ok
			}
			e.CanAnswer = ok
		}
		if e.Mine || e.CanAnswer || all {
			e.CanAnswer = e.CanAnswer && e.State == "asked"
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Module) listExpenses(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.spender(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	s, err := m.spending(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := ExpenseList{Currency: s.Currency, Limits: s.Limits, ReceiptFrom: s.ReceiptFrom, Claims: p != nil}
	list, err := m.expenses(ctx, m.DB, `ORDER BY e.state<>'asked',e.spent_on DESC,e.id LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	if out.Expenses, err = m.expenseSeen(ctx, m.DB, r, list); err != nil {
		return nil, err
	}
	var pay int64
	for _, e := range out.Expenses {
		if e.State == "approved" {
			pay += cash(e.Amount)
		}
	}
	out.ToPay = cents(pay)
	if out.Projects, out.Centres, err = m.purposes(ctx, m.DB); err != nil {
		return nil, err
	}
	if p != nil {
		_, out.Approver, err = m.asksFor(ctx, m.DB, *p, PurchasingManage)
	}
	return out, err
}

func (e *ExpenseInput) check(today string) (int64, error) {
	if err := tidyAll(tidy{"What it was for", &e.About, 300}); err != nil {
		return 0, err
	}
	if e.About == "" {
		return 0, bad("Write what it was for")
	}
	n, err := amount("The amount", &e.Amount)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, bad("Write the amount")
	}
	if e.SpentOn == "" || checkDay("The day", e.SpentOn) != nil || e.SpentOn > dayAfter(today, 0, 1) {
		return 0, bad("Choose the day you paid, not a later one")
	}
	if e.People == 0 {
		e.People = 1
	}
	if e.People < 1 || e.People > 1000 {
		return 0, bad("1 to 1,000 people share an expense")
	}
	return n, nil
}

func (m *Module) saveExpense(w http.ResponseWriter, r *http.Request) (any, error) {
	var in ExpenseInput
	if !platform.DecodeLimit(w, r, &in, mostDocument*4/3+64<<10) {
		return answered{}, nil
	}
	n, err := in.check(m.today())
	if err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("expense")
	var p Person
	var tell []string
	var out Expense
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var err error
		if p, err = m.myself(ctx, tx, r); err != nil {
			return err
		}
		if p.State == "left" {
			return &refusal{403, "Your last day is over. Ask someone who manages purchasing"}
		}
		s, err := m.spending(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(s.Limits, func(l ExpenseLimit) bool { return l.Category == in.Category })
		if i < 0 {
			return bad("Choose a category")
		}
		files := 0
		if id != "" {
			if _, err = tx.Exec(ctx, `SELECT 1 FROM business_expenses WHERE tenant_id=$1 AND id::text=$2 FOR UPDATE`, owner(ctx), id); err != nil {
				return err
			}
			old, err := m.expenseFor(ctx, tx, r, id)
			if err != nil {
				return err
			}
			if !old.Mine || old.State != "asked" && old.State != "declined" {
				return conflict("Only the person who sent it can change it, and not after it was approved")
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			files = len(old.Files)
		}
		if from := cash(s.ReceiptFrom); n >= from && files == 0 && in.Receipt == nil {
			return bad("From %s on, a claim needs a receipt", money(s.Currency, from))
		}
		if in.CompanyID != "" {
			if _, err = companyByID(ctx, tx, in.CompanyID); err != nil {
				return err
			}
		}
		if err = m.purpose(ctx, tx, in.ProjectID, in.CentreID); err != nil {
			return err
		}
		over := int64(0)
		if most := cash(s.Limits[i].Most); most > 0 {
			if s.Limits[i].Person {
				most *= int64(in.People)
			}
			over = max(0, n-most)
		}
		state, answer := "asked", ""
		if tell, _, err = m.asksFor(ctx, tx, p, PurchasingManage); err != nil {
			return err
		}
		if len(tell) == 0 {
			state, answer = "approved", "Nobody else could be asked"
		}
		if id == "" {
			id = platform.ID()
			if _, err = tx.Exec(ctx, `INSERT INTO business_expenses(tenant_id,id,person_id,by_name,category,about,amount,spent_on) VALUES($1,$2::uuid,$3,$4,$5,$6,$7::text::numeric,$8::date)`, owner(ctx), id, p.ID, p.Name, in.Category, in.About, in.Amount, in.SpentOn); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_expenses SET category=$3,about=$4,amount=$5::text::numeric,spent_on=$6::date,people=$7,company_id=NULLIF($8,'')::uuid,over=$9::text::numeric,state=$10,answer=$11,decided_by='',decided_for='',decided_at=NULL,project_id=$12,centre_id=NULLIF($13,'')::uuid,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2`,
			owner(ctx), id, in.Category, in.About, in.Amount, in.SpentOn, in.People, in.CompanyID, cents(over), state, answer, in.ProjectID, in.CentreID); err != nil {
			return err
		}
		if in.Receipt != nil {
			if err = m.putFile(ctx, tx, "expense_id", id, who(r), *in.Receipt); err != nil {
				return err
			}
		}
		if out, err = m.expenseFor(ctx, tx, r, id); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.expense.save", p.Name, nil, out)
	})
	if err == nil {
		currency, _ := m.currency(ctx, m.DB)
		about := out.About
		if cash(out.Over) > 0 {
			about += ". " + money(currency, cash(out.Over)) + " above the limit for " + out.Category + "."
		}
		if over, err := m.overBudget(ctx, m.DB, "expenses", out.PersonID, out.ProjectID, out.CentreID, out.Category, cash(out.Amount)); err == nil && len(over) > 0 && len(tell) > 0 {
			about += "\nGoes over the budget " + strings.Join(over, ", ")
		}
		m.tellAll(ctx, tell, Note{"business.expense", p.Name + " claims " + money(currency, cash(out.Amount)), about, "/#Business%20expenses?expense=" + out.ID})
	}
	return out, err
}

func (m *Module) deleteExpense(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		e, err := m.expenseFor(ctx, tx, r, r.PathValue("expense"))
		if err != nil {
			return err
		}
		if !e.Mine {
			return &refusal{403, "Only the person who sent it can take it back"}
		}
		tag, err := tx.Exec(ctx, `DELETE FROM business_expenses WHERE tenant_id=$1 AND id=$2 AND state IN ('asked','declined')`, owner(ctx), e.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return conflict("It was approved already, so it stays")
		}
		return audit(ctx, tx, r, "business.expense.delete", e.Person, e, nil)
	})
}

func (m *Module) answerExpense(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AnswerInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	var out Expense
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		e, err := m.expenseFor(ctx, tx, r, r.PathValue("expense"))
		if err != nil {
			return err
		}
		may, place := false, ""
		if e.PersonID != "" {
			if may, place, err = m.answersFor(ctx, tx, r, e.PersonID, PurchasingManage); err != nil {
				return err
			}
		}
		if !may {
			return &refusal{403, "Someone else has to answer this claim"}
		}
		state, action := "declined", "business.expense.decline"
		if in.Approve {
			state, action = "approved", "business.expense.approve"
		}
		// The revision says that it is still what the reader saw.
		tag, err := tx.Exec(ctx, `UPDATE business_expenses SET state=$3,decided_by=$4,decided_for=$5,decided_at=$6,answer=$7,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND state='asked' AND revision=$8`, owner(ctx), e.ID, state, who(r), place, m.now(), in.Note, e.Revision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return conflict("This claim was answered meanwhile. Load the page again")
		}
		if out, err = m.expenseFor(ctx, tx, r, e.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, e.Person, nil, map[string]string{"about": e.About, "amount": e.Amount, "note": in.Note})
	})
	if err == nil {
		title := "Your expense was approved"
		if !in.Approve {
			title = "Your expense was declined"
		}
		_ = m.tellPerson(ctx, m.DB, out.PersonID, Note{"business.expense", title, strings.TrimSpace(out.About + "\n" + in.Note), "/#Business%20expenses?expense=" + out.ID})
	}
	return out, err
}

func (m *Module) payExpenses(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ExpensesPaid](w, r)
	if !ok {
		return answered{}, nil
	}
	if in.PaidOn == "" {
		in.PaidOn = m.today()
	}
	if err := checkDay("The day", in.PaidOn); err != nil {
		return nil, err
	}
	slices.Sort(in.IDs)
	if in.IDs = slices.Compact(in.IDs); len(in.IDs) == 0 || len(in.IDs) > 2000 {
		return nil, bad("Choose 1 to 2,000 claims")
	}
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE business_expenses SET state='paid',paid_on=$3::date,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=ANY($2) AND state='approved'`, owner(ctx), in.IDs, in.PaidOn)
		if err != nil {
			return err
		}
		if int(tag.RowsAffected()) != len(in.IDs) {
			return conflict("Some of them are not approved, or were paid meanwhile. Load the page again")
		}
		return audit(ctx, tx, r, "business.expense.pay", strconv.Itoa(len(in.IDs))+" expenses", nil, in)
	})
}

// csvExpenses are approved claims, for payroll or accounting.
func (m *Module) csvExpenses(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	list, err := m.expenses(ctx, m.DB, `AND e.state='approved' ORDER BY lower(COALESCE(p.name,e.by_name)),e.spent_on,e.id`)
	if err != nil {
		return nil, err
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := [][]string{{"Name", "Day", "Category", "What For", "Charge To", "Amount", "Currency", "Approved By"}}
	for _, e := range list {
		out = append(out, []string{e.Person, e.SpentOn, e.Category, e.About, e.Company, e.Amount, currency, e.DecidedBy})
	}
	if err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return audit(ctx, tx, r, "business.expense.export", strconv.Itoa(len(list))+" expenses", nil, nil)
	}); err != nil {
		return nil, err
	}
	return sendFile(w, "expenses-"+m.today()+".csv", "text/csv; charset=utf-8", csvFile(out))
}
