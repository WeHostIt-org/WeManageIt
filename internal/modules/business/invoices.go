package business

import (
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Invoices. A draft is worked out from contracts, hours, projects and
// expenses every time it is read, so it is never out of date. It is kept
// once someone changes it, skips it or sends it.

// InvoiceLine is something to pay. A discount has a price below nothing.
type InvoiceLine struct {
	// Kind is month, year, once, hours, project, expense, discount or
	// other (added by hand).
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Quantity string `json:"quantity"`
	Price    string `json:"price"`
	Amount   string `json:"amount"`
}

// Invoice is a draft, or what the accounting system made of it.
type Invoice struct {
	// ID is empty while nobody changed the draft.
	ID        string        `json:"id"`
	CompanyID string        `json:"companyId"`
	Company   string        `json:"company"`
	Month     string        `json:"month"`
	Lines     []InvoiceLine `json:"lines"`
	// Services, Extra and Total are before tax: what contracts bring, what
	// comes on top, and both. Tax is the draft's, WithTax the sum.
	Services string `json:"services"`
	Extra    string `json:"extra"`
	Total    string `json:"total"`
	TaxName  string `json:"taxName"`
	Tax      string `json:"tax"`
	WithTax  string `json:"withTax"`
	// Included and Used are the hours of the month, in minutes.
	Included int `json:"included"`
	Used     int `json:"used"`
	// Check says what to look at first: hours, order (the customer needs
	// an order number), month (it is not over) or empty.
	Check       string `json:"check"`
	OrderNumber string `json:"orderNumber"`
	// State is draft, skipped, sending, failed, sent or void.
	State    string `json:"state"`
	Message  string `json:"message"`
	Provider string `json:"provider"`
	Number   string `json:"number"`
	URL      string `json:"url"`
	BilledOn string `json:"billedOn"`
	PayBy    string `json:"payBy"`
	// Amount is the invoice's total with tax, and Open what is left to pay.
	Amount string `json:"amount"`
	Open   string `json:"open"`
	PaidOn string `json:"paidOn"`
	// Late are the days since PayBy, while something is open.
	Late int `json:"late"`
	// Reminders were sent, the last on RemindedOn.
	Reminders  int        `json:"reminders"`
	RemindedOn string     `json:"remindedOn"`
	SentBy     string     `json:"sentBy"`
	SentAt     *time.Time `json:"sentAt"`
	// Digest is what the draft is, so that only what was read is sent.
	Digest   string `json:"digest"`
	Revision int    `json:"revision"`

	remote, org string
	refused     int
}

// InvoiceList is a month's drafts, or everything that was sent.
type InvoiceList struct {
	Month    string    `json:"month"`
	Invoices []Invoice `json:"invoices"`
	Currency string    `json:"currency"`
	Provider string    `json:"provider"`
	// State and Message are those of the accounting system, and ReadAt
	// when payments were read.
	State   string     `json:"state"`
	Message string     `json:"message"`
	ReadAt  *time.Time `json:"readAt"`
	Mail    bool       `json:"mail"`
}

// InvoiceInput changes a draft.
type InvoiceInput struct {
	CompanyID string        `json:"companyId"`
	Month     string        `json:"month"`
	Lines     []InvoiceLine `json:"lines"`
	// OrderNumber is the customer's, or empty.
	OrderNumber string `json:"orderNumber"`
	Skip        bool   `json:"skip"`
	Revision    int    `json:"revision"`
}

// InvoiceSend sends drafts to the accounting system.
type InvoiceSend struct {
	Month    string       `json:"month"`
	Invoices []InvoiceRef `json:"invoices"`
}

// InvoiceRef is a draft as it was read.
type InvoiceRef struct {
	CompanyID string `json:"companyId"`
	Digest    string `json:"digest"`
}

// InvoicePaid says by hand what the accounting system would.
type InvoicePaid struct {
	Number string `json:"number"`
	PayBy  string `json:"payBy"`
	// Amount is the total with tax, and Open what is left.
	Amount   string `json:"amount"`
	Open     string `json:"open"`
	PaidOn   string `json:"paidOn"`
	Revision int    `json:"revision"`
}

// ReminderInput reminds a customer.
type ReminderInput struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// InvoicePage is the private page where a customer sees their invoices.
type InvoicePage struct {
	URL      string     `json:"url"`
	OpenedAt *time.Time `json:"openedAt"`
}

func signed(s string) int64 {
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		return -cash(rest)
	}
	return cash(s)
}

func lineOf(kind, name string, quantity, price int64) InvoiceLine {
	n := times(max(price, -price), quantity)
	if price < 0 {
		n = -n
	}
	return InvoiceLine{kind, name, cents(quantity), cents(price), cents(n)}
}

// monthOf reads a month such as 2027-01.
func (m *Module) monthOf(s string) (time.Time, error) {
	if s == "" {
		s = m.today()[:7]
	}
	t, err := time.Parse("2006-01", s)
	if err != nil || t.Year() < 2000 || t.Year() > 2200 {
		return t, bad("month is a month such as 2027-01")
	}
	return t, nil
}

func lastDay(month time.Time) time.Time { return month.AddDate(0, 1, -1) }

// contractLines are what a contract bills for the services of a month. A
// month it did not run for whole counts by its days, a year is billed in the
// month it starts again, and what is paid once in the first month. With
// spread, a twelfth of a year counts in every month.
func contractLines(c Contract, month time.Time, spread bool) []InvoiceLine {
	first, last := month.Format(time.DateOnly), lastDay(month).Format(time.DateOnly)
	starts, err := time.Parse(time.DateOnly, c.StartsOn)
	if err != nil || c.StartsOn > last || c.EndsOn != "" && c.EndsOn < first {
		return nil
	}
	days, all, note := int64(lastDay(month).Day()), int64(lastDay(month).Day()), ""
	if c.StartsOn > first {
		days -= int64(starts.Day() - 1)
	}
	if c.EndsOn != "" && c.EndsOn < last {
		if e, err := time.Parse(time.DateOnly, c.EndsOn); err == nil {
			days -= all - int64(e.Day())
		}
	}
	if days < all {
		note = ", " + strconv.FormatInt(days, 10) + " of " + strconv.FormatInt(all, 10) + " days"
	}
	out, sum := []InvoiceLine{}, int64(0)
	for _, l := range c.Lines {
		quantity, name, price, billed := cash(l.Quantity), l.Name, cash(l.Price), l.Billed
		if billed == "year" && spread {
			billed, price = "month", (price+6)/12
		}
		switch billed {
		case "month":
			if quantity = (quantity*days + all/2) / all; note != "" {
				name += note
			}
		case "year":
			// A contract from February 29 starts again in February.
			if starts.Month() != month.Month() {
				continue
			}
			// The anniversary has to be a day it still runs.
			if again := dayAfter(c.StartsOn, 12*(month.Year()-starts.Year()), 0); c.EndsOn != "" && c.EndsOn < again {
				continue
			}
		case "once":
			if c.StartsOn < first {
				continue
			}
		default:
			continue
		}
		if quantity == 0 {
			continue
		}
		x := lineOf(billed, name, quantity, price)
		sum += signed(x.Amount)
		out = append(out, x)
	}
	if n := off(sum, cash(c.Discount)); n > 0 {
		out = append(out, lineOf("discount", "Discount of "+plainNumber(c.Discount)+"%", 100, -n))
	}
	return out
}

func (x *Invoice) sum(tax TaxRate) {
	var services, extra int64
	for _, l := range x.Lines {
		switch l.Kind {
		case "month", "year", "once", "discount":
			services += signed(l.Amount)
		default:
			extra += signed(l.Amount)
		}
	}
	total := services + extra
	x.Services, x.Extra, x.Total = cents(services), cents(extra), cents(total)
	x.TaxName, x.Tax = tax.Name, tax.Percent
	x.WithTax = cents(total + off(max(total, 0), cash(tax.Percent)))
	b, _ := json.Marshal([]any{x.Lines, x.OrderNumber, x.TaxName, x.Tax})
	x.Digest = digestOf(string(b))[:16]
}

// taxFor is the tax a customer pays: none, their own, or the usual one.
func (s MoneySettings) taxFor(b *Billing) TaxRate {
	if b != nil && b.Exempt {
		return TaxRate{Name: "No Tax", Percent: "0.00", Code: s.NoTax}
	}
	if b != nil && b.Tax != "" {
		for _, t := range s.Taxes {
			if t.Name == b.Tax {
				return t
			}
		}
	}
	if len(s.Taxes) > 0 {
		return s.Taxes[0]
	}
	return TaxRate{Name: "", Percent: "0.00", Code: s.NoTax}
}

// billable works out what a month brings, for every company or for one:
// the services of served, and the hours, projects and expenses of month.
func (m *Module) billable(ctx context.Context, q querier, month, served time.Time, only string, spread bool) (map[string]*Invoice, []string, error) {
	first, last := month.Format(time.DateOnly), lastDay(month).Format(time.DateOnly)
	contracts, err := m.contracts(ctx, q, `AND ($4='' OR c.company_id::text=$4) AND c.starts_on<=$5::date AND (c.ends_on IS NULL OR c.ends_on>=$6::date) ORDER BY c.starts_on,c.id`, only, lastDay(served).Format(time.DateOnly), first)
	if err != nil {
		return nil, nil, err
	}
	of := map[string]*Invoice{}
	order := []string{}
	get := func(id string) *Invoice {
		x := of[id]
		if x == nil {
			x = &Invoice{CompanyID: id, Month: month.Format("2006-01"), Lines: []InvoiceLine{}, State: "draft"}
			of[id], order = x, append(order, id)
		}
		return x
	}
	// hourly is what an hour over the contract costs; without a price of
	// its own it is the usual rate of whoever worked.
	hourly, timed := map[string]*SoldLine{}, map[string]bool{}
	for _, c := range contracts {
		x := get(c.CompanyID)
		x.Lines = append(x.Lines, contractLines(c, served, spread)...)
		if c.StartsOn > last {
			continue
		}
		x.Included += c.Hours * 60
		timed[c.CompanyID] = timed[c.CompanyID] || c.Hours > 0
		for _, l := range c.Lines {
			if l.Billed == "hour" && hourly[c.CompanyID] == nil {
				hourly[c.CompanyID], timed[c.CompanyID] = &l, true
			}
		}
	}
	e, err := m.effort(ctx, q, first, last, nil)
	if err != nil {
		return nil, nil, err
	}
	projects, err := m.projects(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	names := map[string]Project{}
	for _, p := range projects {
		names[p.ID] = p
	}
	// Hours of a project that is billed on its own are not the contract's.
	spent := map[string]map[int64]int{}
	projectHours := map[string]map[int64]int{}
	for _, w := range e {
		if p, ok := names[w.Project]; ok && p.CompanyID != "" && p.Billing != "none" {
			if p.Billing == "hours" && (only == "" || only == p.CompanyID) {
				if projectHours[p.ID] == nil {
					projectHours[p.ID] = map[int64]int{}
				}
				projectHours[p.ID][w.price] += w.Minutes
			}
			continue
		}
		if w.Company == "" || !timed[w.Company] {
			continue
		}
		if spent[w.Company] == nil {
			spent[w.Company] = map[int64]int{}
		}
		spent[w.Company][w.price] += w.Minutes
	}
	for id, by := range spent {
		x := get(id)
		for _, n := range by {
			x.Used += n
		}
		over := x.Used - x.Included
		if over <= 0 {
			continue
		}
		name, price := "Hours", int64(0)
		if l := hourly[id]; l != nil {
			name, price = l.Name, cash(l.Price)
		} else {
			// Without a price in the contract, the average of the rates.
			var sum int64
			for p, n := range by {
				sum += p * int64(n)
			}
			price = (sum + int64(x.Used)/2) / int64(x.Used)
		}
		if x.Included > 0 {
			name += ", over the " + strconv.Itoa(x.Included/60) + " included"
		}
		x.Lines = append(x.Lines, lineOf("hours", name, hoursOf(over), price))
		x.Check = "hours"
	}
	for _, p := range projects {
		if p.CompanyID == "" || only != "" && only != p.CompanyID {
			continue
		}
		if p.Billing == "fixed" && p.BillOn >= first && p.BillOn <= last {
			x := get(p.CompanyID)
			x.Lines = append(x.Lines, lineOf("project", p.Name, 100, cash(p.Price)))
		}
		by := projectHours[p.ID]
		prices := []int64{}
		for price := range by {
			prices = append(prices, price)
		}
		slices.Sort(prices)
		for _, price := range prices {
			x := get(p.CompanyID)
			x.Lines = append(x.Lines, lineOf("project", p.Name+", hours", hoursOf(by[price]), price))
		}
	}
	rows, err := q.Query(ctx, `SELECT company_id::text,about,amount::text FROM business_expenses WHERE tenant_id=$1 AND company_id IS NOT NULL AND ($2='' OR company_id::text=$2) AND state IN ('approved','paid') AND (COALESCE(decided_at,created_at) AT TIME ZONE 'UTC')::date BETWEEN $3::date AND $4::date ORDER BY spent_on,id`, owner(ctx), only, first, last)
	if err != nil {
		return nil, nil, err
	}
	var id, about, sum string
	if _, err = pgx.ForEachRow(rows, []any{&id, &about, &sum}, func() error {
		x := get(id)
		x.Lines = append(x.Lines, lineOf("expense", "Expense: "+about, 100, cash(sum)))
		return nil
	}); err != nil {
		return nil, nil, err
	}
	return of, order, nil
}

// drafts are a month's invoices. What was kept already wins.
func (m *Module) drafts(ctx context.Context, q querier, month time.Time, only string) ([]Invoice, error) {
	s, err := m.moneySettings(ctx, q)
	if err != nil {
		return nil, err
	}
	first, last := month.Format(time.DateOnly), lastDay(month).Format(time.DateOnly)
	served := month
	if s.Ahead {
		served = month.AddDate(0, 1, 0)
	}
	of, order, err := m.billable(ctx, q, month, served, only, false)
	if err != nil {
		return nil, err
	}
	kept, err := m.invoices(ctx, q, `AND i.month=$3::date AND ($4='' OR i.company_id::text=$4) AND i.state<>'void'`, first, only)
	if err != nil {
		return nil, err
	}
	out := []Invoice{}
	for _, k := range kept {
		if x := of[k.CompanyID]; x != nil {
			k.Included, k.Used = x.Included, x.Used
			if k.State == "skipped" {
				k.Lines = x.Lines
			}
			delete(of, k.CompanyID)
		}
		of[k.CompanyID] = nil
		if k.State == "draft" || k.State == "skipped" {
			c, err := companyByID(ctx, q, k.CompanyID)
			if err != nil {
				return nil, err
			}
			k.sum(s.taxFor(c.Billing))
			if c.Billing.OrderNumber && k.OrderNumber == "" {
				k.Check = "order"
			}
		} else {
			k.sum(TaxRate{Name: k.TaxName, Percent: k.Tax})
		}
		out = append(out, k)
	}
	for _, id := range order {
		x := of[id]
		if x == nil || len(x.Lines) == 0 {
			continue
		}
		c, err := companyByID(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if x.Company = c.Name; c.Billing.OrderNumber {
			x.Check = "order"
		}
		if x.Check == "" && last >= m.today() && m.today() < last && !s.Ahead {
			x.Check = "month"
		}
		x.sum(s.taxFor(c.Billing))
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b Invoice) int { return strings.Compare(strings.ToLower(a.Company), strings.ToLower(b.Company)) })
	return out, nil
}

// hoursOf are minutes as hours, in hundredths.
func hoursOf(minutes int) int64 { return (int64(minutes)*100 + 30) / 60 }

func (m *Module) invoices(ctx context.Context, q querier, where string, args ...any) ([]Invoice, error) {
	rows, err := q.Query(ctx, `SELECT i.id::text,i.company_id::text,c.name,to_char(i.month,'YYYY-MM'),i.lines,i.tax_name,i.tax::text,i.order_number,i.minutes,i.state,i.message,i.provider,i.org_id,i.remote_id,i.number,i.url,COALESCE(i.billed_on::text,''),COALESCE(i.pay_by::text,''),i.amount::text,i.open::text,COALESCE(i.paid_on::text,''),
 CASE WHEN i.state='sent' AND i.open>0 AND i.pay_by<$2::date THEN $2::date-i.pay_by ELSE 0 END,(SELECT count(*) FROM business_invoice_reminders r WHERE r.invoice_id=i.id)::int,COALESCE((SELECT (max(r.at) AT TIME ZONE 'UTC')::date::text FROM business_invoice_reminders r WHERE r.invoice_id=i.id),''),i.sent_by,i.sent_at,i.revision,i.refused
 FROM business_invoices i JOIN business_companies c ON c.id=i.company_id WHERE i.tenant_id=$1 `+where, append([]any{owner(ctx), m.today()}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Invoice, err error) {
		if err = row.Scan(&x.ID, &x.CompanyID, &x.Company, &x.Month, &x.Lines, &x.TaxName, &x.Tax, &x.OrderNumber, &x.Used, &x.State, &x.Message, &x.Provider, &x.org, &x.remote, &x.Number, &x.URL, &x.BilledOn, &x.PayBy, &x.Amount, &x.Open, &x.PaidOn,
			&x.Late, &x.Reminders, &x.RemindedOn, &x.SentBy, &x.SentAt, &x.Revision, &x.refused); err == nil {
			x.sum(TaxRate{Name: x.TaxName, Percent: x.Tax})
		}
		return x, err
	})
	return append([]Invoice{}, list...), err
}

func (m *Module) invoice(ctx context.Context, q querier, id, lock string) (Invoice, error) {
	list, err := m.invoices(ctx, q, `AND i.id::text=$3 `+lock, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Invoice not found"}
	}
	if err != nil {
		return Invoice{}, err
	}
	return list[0], nil
}

const lockInvoice = `FOR UPDATE OF i`

func (m *Module) invoiceList(ctx context.Context) (InvoiceList, error) {
	out := InvoiceList{Invoices: []Invoice{}}
	b, err := m.books(ctx)
	out.Currency, out.Provider, out.State, out.Message, out.ReadAt, out.Mail = b.Currency, b.Settings.Provider, b.State, b.Message, b.ReadAt, b.Mail
	return out, err
}

func (m *Module) listDrafts(_ http.ResponseWriter, r *http.Request) (any, error) {
	month, err := m.monthOf(r.URL.Query().Get("month"))
	if err != nil {
		return nil, err
	}
	out, err := m.invoiceList(r.Context())
	if err != nil {
		return nil, err
	}
	out.Month = month.Format("2006-01")
	out.Invoices, err = m.drafts(r.Context(), m.DB, month, "")
	return out, err
}

func (m *Module) listInvoices(_ http.ResponseWriter, r *http.Request) (any, error) {
	out, err := m.invoiceList(r.Context())
	if err != nil {
		return nil, err
	}
	out.Invoices, err = m.invoices(r.Context(), m.DB, `AND i.state IN ('sent','void') AND ($3='' OR i.company_id::text=$3) AND (NOT $4 OR i.open>0 AND i.state='sent') ORDER BY i.billed_on DESC NULLS LAST,i.month DESC,lower(c.name),i.id LIMIT 5000`, r.URL.Query().Get("company"), r.URL.Query().Get("open") == "true")
	return out, err
}

var invoiceKinds = []string{"month", "year", "once", "hours", "project", "expense", "discount", "other"}

// saveDraft keeps a draft that someone changed or skipped.
func (m *Module) saveDraft(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[InvoiceInput](w, r)
	if !ok {
		return answered{}, nil
	}
	month, err := m.monthOf(in.Month)
	if err != nil {
		return nil, err
	}
	if len(in.Lines) > mostLines {
		return nil, bad("At most %d lines", mostLines)
	}
	if err = tidyAll(tidy{"The order number", &in.OrderNumber, 60}); err != nil {
		return nil, err
	}
	for i := range in.Lines {
		l := &in.Lines[i]
		if err = tidyAll(tidy{"The text of a line", &l.Name, 300}); err != nil {
			return nil, err
		}
		if l.Name == "" || !slices.Contains(invoiceKinds, l.Kind) {
			return nil, bad("Every line needs a text and a kind")
		}
		quantity, err := hundredths("The quantity of "+l.Name, l.Quantity, 6)
		if err != nil {
			return nil, err
		}
		text, below := strings.CutPrefix(strings.TrimSpace(l.Price), "-")
		price, err := hundredths("The price of "+l.Name, text, 9)
		if err != nil {
			return nil, err
		}
		if below {
			price = -price
		}
		*l = lineOf(l.Kind, l.Name, quantity, price)
	}
	if in.Lines == nil {
		in.Lines = []InvoiceLine{}
	}
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, in.CompanyID)
		if err != nil {
			return err
		}
		x, err := m.keepDraft(ctx, tx, in.CompanyID, month, who(r))
		if err != nil {
			return err
		}
		if x.State == "failed" {
			return conflict("The accounting system has not taken this invoice. Reset it first")
		}
		if x.State != "draft" && x.State != "skipped" {
			return conflict("This invoice was sent already")
		}
		// 0 is a draft nobody had changed when it was read.
		if in.Revision != x.Revision-1 {
			return errChanged
		}
		state := "draft"
		if in.Skip {
			state = "skipped"
		}
		if _, err = tx.Exec(ctx, `UPDATE business_invoices SET lines=$3,order_number=$4,state=$5,updated_by=$6,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, in.Lines, in.OrderNumber, state, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoice.draft", c.Name+"/"+month.Format("2006-01"), x.Lines, in)
	})
	if err != nil {
		return nil, err
	}
	return m.oneDraft(ctx, month, in.CompanyID)
}

func (m *Module) oneDraft(ctx context.Context, month time.Time, company string) (any, error) {
	list, err := m.drafts(ctx, m.DB, month, company)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "There is nothing to bill"}
	}
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// keepDraft locks the row of a company's month, making it if needed. Its
// revision goes up by one.
func (m *Module) keepDraft(ctx context.Context, tx pgx.Tx, company string, month time.Time, by string) (Invoice, error) {
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO business_invoices AS i(tenant_id,id,company_id,month,state,created_by,updated_by) VALUES($1,$2,$3,$4::date,'draft',$5,$5)
 ON CONFLICT(tenant_id,company_id,month) WHERE state<>'void' DO UPDATE SET revision=i.revision+1 RETURNING id::text`, owner(ctx), platform.ID(), company, month.Format(time.DateOnly), by).Scan(&id); err != nil {
		return Invoice{}, err
	}
	return m.invoice(ctx, tx, id, lockInvoice)
}

// resetDraft forgets changes, and an invoice that the accounting system
// refused or voided, so that the draft is worked out again.
func (m *Module) resetDraft(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.invoice(ctx, tx, r.PathValue("invoice"), lockInvoice)
		if err != nil {
			return err
		}
		if x.State == "sending" || x.State == "sent" && x.Provider != "file" {
			return conflict("This invoice is in the accounting system. Void it there, and read payments again")
		}
		if x.State == "failed" && x.Message == unsureText {
			return conflict("It is not known whether the accounting system made this invoice. Send it again: it is not made twice")
		}
		if x.State == "void" {
			return conflict("A voided invoice stays. Its month can be drafted again")
		}
		if x.PaidOn != "" || x.State == "sent" && x.Open != x.Amount {
			return conflict("Something was paid on this invoice, so it stays")
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_invoices WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoice.reset", x.Company+"/"+x.Month, x, nil)
	})
}

const unsureText = "It is not known whether the accounting system made this invoice. Send it again: it is not made twice."

// InvoiceSent says what became of each invoice.
type InvoiceSent struct {
	Invoices []Invoice `json:"invoices"`
}

// sendInvoices sends drafts, one after the other. One that is refused does
// not stop the others.
func (m *Module) sendInvoices(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[InvoiceSend](w, r)
	if !ok {
		return answered{}, nil
	}
	month, err := m.monthOf(in.Month)
	if err != nil {
		return nil, err
	}
	if len(in.Invoices) == 0 || len(in.Invoices) > 50 {
		return nil, bad("Send 1 to 50 invoices at a time")
	}
	ctx := r.Context()
	s, err := m.moneySettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	var books booksSession
	if s.Provider != "file" {
		if s.Services == "" || s.Hours == "" || s.Other == "" {
			return nil, conflict("Choose in Accounting where income goes first")
		}
		if books, err = m.openBooks(ctx); err != nil {
			return nil, booksAnswer(err)
		}
	}
	out := InvoiceSent{Invoices: []Invoice{}}
	for _, ref := range in.Invoices {
		x, c, err := m.claimInvoice(ctx, r, s, books, month, ref)
		if err != nil {
			if len(out.Invoices) == 0 {
				return nil, err
			}
			break
		}
		if s.Provider != "file" {
			// The answer is kept even when the reader goes away.
			if x, err = m.placeInvoice(context.WithoutCancel(ctx), s, books, x, c, who(r)); err != nil {
				return nil, err
			}
		}
		out.Invoices = append(out.Invoices, x)
	}
	return out, nil
}

// claimInvoice freezes a draft as it was read. For a file that is all.
func (m *Module) claimInvoice(ctx context.Context, r *http.Request, s MoneySettings, books booksSession, month time.Time, ref InvoiceRef) (x Invoice, c Company, err error) {
	return x, c, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if c, err = companyByID(ctx, tx, ref.CompanyID); err != nil {
			return err
		}
		if _, err = m.keepLock(ctx, tx, ref.CompanyID, month); err != nil {
			return err
		}
		list, err := m.drafts(ctx, tx, month, ref.CompanyID)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return &refusal{404, "There is nothing to bill to " + c.Name}
		}
		d := list[0]
		switch {
		case d.State == "sent" || d.State == "sending" && d.SentAt != nil && m.now().Sub(*d.SentAt) < 10*time.Minute:
			return conflict("The invoice for %s was sent already", c.Name)
		case d.State == "skipped":
			return conflict("The invoice for %s is skipped", c.Name)
		case d.State == "draft" && d.Digest != ref.Digest:
			return conflict("The draft for %s changed. Read it again before you send it", c.Name)
		case signed(d.Total) < 0:
			return conflict("The invoice for %s comes to less than nothing", c.Name)
		case c.Billing.OrderNumber && d.OrderNumber == "":
			return conflict("%s needs an order number on invoices", c.Name)
		case (d.State == "sending" || d.State == "failed") && d.org != books.org:
			return conflict("The invoice for %s was tried in another accounting system. Reset it first", c.Name)
		}
		if d.ID == "" {
			k, err := m.keepDraft(ctx, tx, ref.CompanyID, month, who(r))
			if err != nil {
				return err
			}
			d.ID = k.ID
		}
		state, amount := "sending", int64(0)
		if s.Provider == "file" {
			state, amount = "sent", cash(d.WithTax)
		}
		if _, err = tx.Exec(ctx, `UPDATE business_invoices SET state=$3,message='',lines=$4,total=$5::text::numeric,tax_name=$6,tax=$7::text::numeric,minutes=$8,provider=$9,org_id=$10,billed_on=COALESCE(billed_on,$11::date),pay_by=COALESCE(pay_by,$11::date+$12::int),amount=$13::text::numeric,open=$13::text::numeric,sent_by=$14,sent_at=$15,order_number=$16,revision=revision+1,updated_by=$14,updated_at=now() WHERE tenant_id=$1 AND id=$2`,
			owner(ctx), d.ID, state, d.Lines, d.Total, d.TaxName, d.Tax, d.Used, s.Provider, books.org, m.today(), c.Billing.Terms, cents(amount), who(r), m.now(), d.OrderNumber); err != nil {
			return err
		}
		if x, err = m.invoice(ctx, tx, d.ID, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoice.send", c.Name+"/"+x.Month, nil, x)
	})
}

// keepLock makes two people who send the same month wait for each other.
func (m *Module) keepLock(ctx context.Context, tx pgx.Tx, company string, month time.Time) (bool, error) {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema()||':business.invoice:'||$1||$2))`, company, month.Format("2006-01"))
	return true, err
}

func (s MoneySettings) account(kind string) string {
	switch kind {
	case "hours", "project":
		return s.Hours
	case "expense", "other":
		return s.Other
	}
	return s.Services
}

// placeInvoice makes a claimed invoice in the accounting system and keeps
// what it answered.
func (m *Module) placeInvoice(ctx context.Context, s MoneySettings, books booksSession, x Invoice, c Company, by string) (Invoice, error) {
	name := c.Billing.LegalName
	if name == "" {
		name = c.Name
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return x, err
	}
	tax := s.taxFor(c.Billing)
	// The same key never makes an invoice twice. After a plain no it is a
	// new try, which may say something else.
	key := x.ID
	if x.refused > 0 {
		key += "-" + strconv.Itoa(x.refused)
	}
	p := booksPaper{key: key, reference: "WMI " + x.Month + " " + x.ID[:8], number: x.OrderNumber, billedOn: x.BilledOn, payBy: x.PayBy, tax: tax.Code, taxed: cash(tax.Percent) > 0, currency: currency, party: booksParty{name: name, email: c.Billing.Email}}
	if err = m.DB.QueryRow(ctx, `SELECT remote_id FROM business_books_refs WHERE tenant_id=$1 AND company_id=$2 AND org_id=$3 AND kind='customer'`, owner(ctx), c.ID, books.org).Scan(&p.party.remote); err != nil && err != pgx.ErrNoRows {
		return x, err
	}
	for _, l := range x.Lines {
		p.lines = append(p.lines, booksLine{l.Name, l.Quantity, l.Price, l.Amount, s.account(l.Kind)})
	}
	made, err := books.keeper.invoice(ctx, books, p)
	if err != nil {
		message, no := err.Error(), &booksError{}
		if !errors.As(err, &no) && !errors.Is(err, errBooksSignIn) {
			slog.ErrorContext(ctx, "Business: an invoice was not sent", "error", err)
		}
		sure := errors.Is(err, errBooksSignIn) || errors.As(err, &no) && no.sure
		if !sure {
			message = unsureText
		}
		if _, err = m.DB.Exec(ctx, `UPDATE business_invoices SET state='failed',message=$3,refused=refused+CASE WHEN $4 THEN 1 ELSE 0 END WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, sentence(message), sure); err != nil {
			return x, err
		}
		return m.invoice(ctx, m.DB, x.ID, "")
	}
	if remoteID.MatchString(made.party) {
		if _, err = m.DB.Exec(ctx, `INSERT INTO business_books_refs(tenant_id,company_id,org_id,kind,remote_id) VALUES($1,$2,$3,'customer',$4) ON CONFLICT(company_id,org_id,kind) DO UPDATE SET remote_id=excluded.remote_id`, owner(ctx), c.ID, books.org, made.party); err != nil {
			return x, err
		}
	}
	if _, err = m.DB.Exec(ctx, `UPDATE business_invoices SET state='sent',message='',remote_id=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, made.id); err != nil {
		return x, err
	}
	if err = m.keepRead(ctx, x.ID, made); err != nil {
		return x, err
	}
	return m.invoice(ctx, m.DB, x.ID, "")
}

// keepRead keeps what the accounting system says about an invoice.
func (m *Module) keepRead(ctx context.Context, id string, x booksInvoice) error {
	state := "sent"
	if x.void {
		state = "void"
	}
	_, err := m.DB.Exec(ctx, `UPDATE business_invoices SET state=$3,number=$4,url=CASE WHEN $5='' THEN url ELSE $5 END,billed_on=COALESCE(NULLIF($6,'')::date,billed_on),pay_by=COALESCE(NULLIF($7,'')::date,pay_by),amount=$8::text::numeric,open=$9::text::numeric,
 paid_on=CASE WHEN $9::text::numeric>0 OR $3='void' THEN NULL ELSE COALESCE(NULLIF($10,'')::date,paid_on,$11::date) END,message='',read_at=$12 WHERE tenant_id=$1 AND id=$2`,
		owner(ctx), id, state, x.number, x.url, x.billedOn, x.payBy, cents(x.amount), cents(max(x.open, 0)), x.paidOn, m.today(), m.now())
	return err
}

// readPayments asks the accounting system about every invoice that is open.
func (m *Module) readPayments(ctx context.Context) error {
	s, err := m.moneySettings(ctx, m.DB)
	if err != nil || s.Provider == "file" {
		return err
	}
	books, err := m.openBooks(ctx)
	if err != nil {
		return err
	}
	// A paid one is read for another 60 days: payments are taken back too.
	list, err := m.invoices(ctx, m.DB, `AND i.state='sent' AND i.remote_id<>'' AND i.org_id=$3 AND (i.open>0 OR i.paid_on IS NULL OR i.paid_on>$2::date-60) ORDER BY i.read_at NULLS FIRST,i.id LIMIT 2000`, books.org)
	if err != nil {
		return err
	}
	for part := range slices.Chunk(list, 40) {
		ids, by := []string{}, map[string]Invoice{}
		for _, x := range part {
			ids, by[x.remote] = append(ids, x.remote), x
		}
		found, err := books.keeper.read(ctx, books, ids)
		if err != nil {
			return m.noteBooks(ctx, err)
		}
		for _, f := range found {
			if x, ok := by[f.id]; ok {
				if err = m.keepRead(ctx, x.ID, f); err != nil {
					return err
				}
				delete(by, f.id)
			}
		}
		for _, x := range by {
			if _, err = m.DB.Exec(ctx, `UPDATE business_invoices SET state='void',message='It was deleted in the accounting system',read_at=$3 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, m.now()); err != nil {
				return err
			}
		}
	}
	if err = m.sendBills(ctx, s, books); err != nil {
		return m.noteBooks(ctx, err)
	}
	_, err = m.DB.Exec(ctx, `UPDATE business_books SET message='',read_at=$2 WHERE tenant_id=$1`, owner(ctx), m.now())
	return err
}

// noteBooks keeps why the accounting system could not be read, for the
// page.
func (m *Module) noteBooks(ctx context.Context, err error) error {
	var no *booksError
	if errors.Is(err, errBooksSignIn) {
		_, e := m.DB.Exec(ctx, `UPDATE business_books SET state='signin',message='The sign-in is no longer valid' WHERE tenant_id=$1`, owner(ctx))
		return errors.Join(errBooksOff, e)
	}
	if errors.As(err, &no) {
		_, e := m.DB.Exec(ctx, `UPDATE business_books SET message=$2 WHERE tenant_id=$1`, owner(ctx), no.Error())
		return errors.Join(err, e)
	}
	return err
}

// followMoney is the hour's work: payments, reminders and budgets. One that
// fails does not stop the others.
func (m *Module) followMoney(ctx context.Context) error {
	err := m.readPayments(ctx)
	if errors.Is(err, errBooksOff) {
		// The page says that someone has to sign in again.
		err = nil
	}
	return errors.Join(err, m.remindLate(ctx), m.watchBudgets(ctx))
}

func (m *Module) readNow(_ http.ResponseWriter, r *http.Request) (any, error) {
	if err := m.readPayments(r.Context()); err != nil {
		return nil, booksAnswer(err)
	}
	return m.invoiceList(r.Context())
}

// sendBills sends approved bills, each once.
func (m *Module) sendBills(ctx context.Context, s MoneySettings, books booksSession) error {
	if !s.SendBills || s.Bills == "" {
		return nil
	}
	list, err := m.bills(ctx, m.DB, `AND b.state='approved' AND (b.decided_at AT TIME ZONE 'UTC')::date>=$2::date AND NOT EXISTS(SELECT 1 FROM business_books_bills x WHERE x.bill_id=b.id AND (x.remote_id<>'' OR x.tries>=5)) ORDER BY b.decided_at LIMIT 50`, s.BillsFrom)
	if err != nil {
		return err
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return err
	}
	for _, b := range list {
		c, err := companyByID(ctx, m.DB, b.SupplierID)
		if err != nil {
			return err
		}
		name := c.Billing.LegalName
		if name == "" {
			name = c.Name
		}
		about := "Bill " + b.Number
		if b.Order != "" {
			about += " for " + b.Order
		}
		tax := s.taxFor(nil)
		if cash(b.Tax) == 0 {
			tax.Code = s.NoTax
		}
		p := booksPaper{key: b.ID, reference: "WMI " + b.ID[:8], number: b.Number, billedOn: b.BilledOn, payBy: b.PayBy, tax: tax.Code, currency: currency, party: booksParty{name: name, email: c.Billing.Email}, lines: []booksLine{{about, "1.00", b.Amount, b.Amount, s.Bills}}}
		if err = m.DB.QueryRow(ctx, `SELECT remote_id FROM business_books_refs WHERE tenant_id=$1 AND company_id=$2 AND org_id=$3 AND kind='supplier'`, owner(ctx), c.ID, books.org).Scan(&p.party.remote); err != nil && err != pgx.ErrNoRows {
			return err
		}
		made, err := books.keeper.bill(ctx, books, p)
		message := ""
		if err != nil {
			var no *booksError
			if !errors.As(err, &no) || !no.sure {
				// Not reachable: the next hour tries again, and finds out.
				return err
			}
			message = no.Error()
		}
		if _, err = m.DB.Exec(ctx, `INSERT INTO business_books_bills AS x(tenant_id,bill_id,org_id,remote_id,message,tries,at) VALUES($1,$2,$3,$4,$5,1,$6) ON CONFLICT(bill_id) DO UPDATE SET org_id=excluded.org_id,remote_id=excluded.remote_id,message=excluded.message,tries=x.tries+1,at=excluded.at`, owner(ctx), b.ID, books.org, made.id, message, m.now()); err != nil {
			return err
		}
		if remoteID.MatchString(made.party) {
			if _, err = m.DB.Exec(ctx, `INSERT INTO business_books_refs(tenant_id,company_id,org_id,kind,remote_id) VALUES($1,$2,$3,'supplier',$4) ON CONFLICT(company_id,org_id,kind) DO UPDATE SET remote_id=excluded.remote_id`, owner(ctx), c.ID, books.org, made.party); err != nil {
				return err
			}
		}
	}
	return nil
}

// csvInvoices is a file for an accounting system that is not connected: one
// row for each line.
func (m *Module) csvInvoices(w http.ResponseWriter, r *http.Request) (any, error) {
	month, err := m.monthOf(r.URL.Query().Get("month"))
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	list, err := m.invoices(ctx, m.DB, `AND i.state='sent' AND i.month=$3::date ORDER BY lower(c.name),i.id`, month.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	rows := [][]string{{"reference", "customer", "legal_name", "email", "invoice_date", "due_date", "order_number", "currency", "line", "quantity", "price", "amount", "tax", "tax_percent"}}
	for _, x := range list {
		c, err := companyByID(ctx, m.DB, x.CompanyID)
		if err != nil {
			return nil, err
		}
		for _, l := range x.Lines {
			rows = append(rows, []string{"WMI " + x.Month + " " + x.ID[:8], x.Company, c.Billing.LegalName, c.Billing.Email, x.BilledOn, x.PayBy, x.OrderNumber, currency, l.Name, l.Quantity, l.Price, l.Amount, x.TaxName, x.Tax})
		}
	}
	return sendFile(w, "invoices-"+month.Format("2006-01")+".csv", "text/csv; charset=utf-8", csvFile(rows))
}

// markInvoice keeps by hand what an accounting system that is not connected
// says.
func (m *Module) markInvoice(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[InvoicePaid](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The number", &in.Number, 60}); err != nil {
		return nil, err
	}
	for label, d := range map[string]string{"The date to pay": in.PayBy, "The day it was paid": in.PaidOn} {
		if err := checkDay(label, d); err != nil {
			return nil, err
		}
	}
	if in.PayBy == "" {
		return nil, bad("Choose the date to pay")
	}
	total, err := amount("The total", &in.Amount)
	if err != nil {
		return nil, err
	}
	open, err := amount("What is left to pay", &in.Open)
	if err != nil {
		return nil, err
	}
	if open > total {
		return nil, bad("More is left to pay than the invoice comes to")
	}
	if open > 0 {
		in.PaidOn = ""
	} else if in.PaidOn == "" {
		in.PaidOn = m.today()
	}
	ctx := r.Context()
	var out Invoice
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.invoice(ctx, tx, r.PathValue("invoice"), lockInvoice)
		if err != nil {
			return err
		}
		if x.State != "sent" || x.Provider != "file" {
			return conflict("The accounting system says what was paid on this invoice")
		}
		if x.Revision != in.Revision {
			return errChanged
		}
		if _, err = tx.Exec(ctx, `UPDATE business_invoices SET number=$3,pay_by=$4::date,amount=$5::text::numeric,open=$6::text::numeric,paid_on=NULLIF($7,'')::date,updated_by=$8,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, in.Number, in.PayBy, in.Amount, in.Open, in.PaidOn, who(r)); err != nil {
			return err
		}
		if out, err = m.invoice(ctx, tx, x.ID, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoice.paid", x.Company+"/"+x.Month, x, out)
	})
}

// --- Reminders ----------------------------------------------------------

func (x Invoice) called() string {
	if x.Number != "" {
		return x.Number
	}
	return "for " + x.Month
}

// fill puts an invoice's own words into a reminder.
func (s ReminderStep) fill(x Invoice, currency string) (subject, body string) {
	r := strings.NewReplacer("{company}", x.Company, "{invoice}", x.called(), "{amount}", money(currency, cash(x.Open)), "{date}", longDay(x.PayBy), "{days}", strconv.Itoa(x.Late))
	return r.Replace(s.Subject), r.Replace(s.Body)
}

// stepFor is the reminder that is due for an invoice, or -1.
func stepFor(steps []ReminderStep, late int) int {
	at := -1
	for i, s := range steps {
		if s.Days <= late {
			at = i
		}
	}
	return at
}

// readReminder is what a reminder would say now.
func (m *Module) readReminder(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	x, err := m.invoice(ctx, m.DB, r.PathValue("invoice"), "")
	if err != nil {
		return nil, err
	}
	s, err := m.moneySettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	c, err := companyByID(ctx, m.DB, x.CompanyID)
	if err != nil {
		return nil, err
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	step := usualReminders[0]
	if len(s.Reminders) > 0 {
		step = s.Reminders[max(0, stepFor(s.Reminders, x.Late))]
	}
	out := ReminderInput{To: c.Billing.Email}
	if out.To == "" {
		out.To = c.Email
	}
	out.Subject, out.Body = step.fill(x, currency)
	return out, nil
}

func (m *Module) sendReminder(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ReminderInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The email address", &in.To, 254}, tidy{"The subject", &in.Subject, 200}); err != nil {
		return nil, err
	}
	var err error
	if in.Body, err = block("The message", in.Body, 4000); err != nil {
		return nil, err
	}
	if in.To == "" || in.Subject == "" || in.Body == "" {
		return nil, bad("Write an address, a subject and a message")
	}
	if err = checkEmail(in.To); err != nil {
		return nil, err
	}
	ctx := r.Context()
	if m.HasMail == nil || !m.HasMail(ctx) {
		return nil, conflict("Set up email first, in Settings")
	}
	x, err := m.invoice(ctx, m.DB, r.PathValue("invoice"), "")
	if err != nil {
		return nil, err
	}
	if x.State != "sent" || cash(x.Open) == 0 {
		return nil, conflict("Nothing is open on this invoice")
	}
	if err = m.remindOf(ctx, x, in, nil, who(r)); err != nil {
		return nil, err
	}
	platform.Audit(m.DB, r, "business.invoice.remind", x.Company+"/"+x.called(), "success")
	return m.invoice(ctx, m.DB, x.ID, "")
}

// remindOf notes the reminder first and sends it then: one too few is
// better than the same one twice.
func (m *Module) remindOf(ctx context.Context, x Invoice, in ReminderInput, step *int, by string) error {
	id := platform.ID()
	tag, err := m.DB.Exec(ctx, `INSERT INTO business_invoice_reminders(tenant_id,id,invoice_id,step,sent_to,by_name,at) SELECT $1,$2,$3,$4,$5,$6,$7 WHERE $4::int IS NULL OR NOT EXISTS(SELECT 1 FROM business_invoice_reminders WHERE tenant_id=$1 AND invoice_id=$3 AND step>=$4)`, owner(ctx), id, x.ID, step, in.To, by, m.now())
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if link, err := m.invoicePageURL(ctx, x.CompanyID); err != nil {
		return err
	} else if link != "" {
		in.Body += "\n\nYour invoices: " + link
	}
	if err = m.Mail(ctx, in.To, in.Subject, in.Body, "", nil); err != nil {
		_, e := m.DB.Exec(ctx, `DELETE FROM business_invoice_reminders WHERE tenant_id=$1 AND id=$2`, owner(ctx), id)
		slog.WarnContext(ctx, "Business: a reminder was not sent", "error", err)
		return errors.Join(&refusal{502, "The email was not sent. Check the email settings"}, e)
	}
	return nil
}

// remindLate sends the reminders that are due, on working days, and only on
// payments that were read in the last day.
func (m *Module) remindLate(ctx context.Context) error {
	s, err := m.moneySettings(ctx, m.DB)
	if err != nil || !s.Remind || len(s.Reminders) == 0 || m.HasMail == nil || !m.HasMail(ctx) {
		return err
	}
	if d := m.now().UTC(); d.Weekday() == time.Saturday || d.Weekday() == time.Sunday || d.Hour() < 8 || d.Hour() > 20 {
		return nil
	}
	list, err := m.invoices(ctx, m.DB, `AND i.state='sent' AND i.open>0 AND i.pay_by<$2::date AND (i.provider='file' OR i.read_at>$3) ORDER BY i.pay_by,i.id LIMIT 500`, m.now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		return err
	}
	for _, x := range list {
		i := stepFor(s.Reminders, x.Late)
		if i < 0 {
			continue
		}
		c, err := companyByID(ctx, m.DB, x.CompanyID)
		if err != nil {
			return err
		}
		if c.Billing.NoReminders || c.Billing.Email == "" {
			continue
		}
		in := ReminderInput{To: c.Billing.Email}
		in.Subject, in.Body = s.Reminders[i].fill(x, currency)
		before := x.Reminders
		if err = m.remindOf(ctx, x, in, &s.Reminders[i].Days, "WeManageIt"); err != nil {
			return err
		}
		if x, err = m.invoice(ctx, m.DB, x.ID, ""); err != nil {
			return err
		}
		if x.Reminders > before && i == len(s.Reminders)-1 {
			if account, err := accountOf(ctx, m.DB, c.OwnerID); err == nil && account != "" {
				m.tellAll(ctx, []string{account}, Note{"business.invoice", c.Name + " did not pay " + x.called(), "The last reminder went out. " + strconv.Itoa(x.Late) + " days late.", "/#Business%20invoices?view=owed"})
			}
		}
	}
	return nil
}

// --- The customer's page -------------------------------------------------

const invoicePagePurpose = "business.invoices.page"

// invoicePageURL is a customer's page, or empty.
func (m *Module) invoicePageURL(ctx context.Context, company string) (string, error) {
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT sealed FROM business_invoice_pages WHERE tenant_id=$1 AND company_id::text=$2`, owner(ctx), company).Scan(&sealed)
	if err == pgx.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	key, err := m.Vault.OpenBytesFor(invoicePagePurpose, company, sealed)
	if err != nil || m.Base == nil {
		return "", err
	}
	base := strings.TrimRight(m.Base(ctx), "/")
	if base == "" {
		return "", nil
	}
	return base + "/public/invoices/" + string(key), nil
}

func (m *Module) readInvoicePage(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("id")
	var out InvoicePage
	err := m.DB.QueryRow(ctx, `SELECT opened_at FROM business_invoice_pages WHERE tenant_id=$1 AND company_id::text=$2`, owner(ctx), id).Scan(&out.OpenedAt)
	if err == pgx.ErrNoRows {
		return out, nil
	}
	if err == nil {
		out.URL, err = m.invoicePageURL(ctx, id)
	}
	return out, err
}

func (m *Module) makeInvoicePage(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	if m.Base == nil || m.Base(ctx) == "" {
		return nil, conflict("Set WeManageIt's public address first, in Identity & Access")
	}
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		key := random()
		if _, err = tx.Exec(ctx, `INSERT INTO business_invoice_pages(tenant_id,company_id,link,sealed,created_by) VALUES($1,$2,$3,$4,$5) ON CONFLICT(company_id) DO UPDATE SET link=excluded.link,sealed=excluded.sealed,created_by=excluded.created_by,created_at=now(),opened_at=NULL`, owner(ctx), c.ID, digestOf(key), m.Vault.SealBytesFor(invoicePagePurpose, c.ID, []byte(key)), who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoices.page", c.Name, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	return m.readInvoicePage(w, r)
}

func (m *Module) endInvoicePage(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_invoice_pages WHERE tenant_id=$1 AND company_id=$2`, owner(ctx), c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.invoices.page.end", c.Name, nil, nil)
	})
}

var invoicePages = template.Must(template.New("invoices").Funcs(template.FuncMap{"day": longDay, "money": func(c, s string) string { return money(c, cash(s)) }, "some": func(s string) bool { return cash(s) > 0 }}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>{{.Title}}</title>` + paperStyle + `</head>
<body><main><h1>{{.Title}}</h1>{{if .Closed}}<p>{{.Closed}}</p>{{else}}<p>{{.Company}}{{if .Sender}}, from <b>{{.Sender}}</b>{{end}}</p>
<div class="two"><div>To Pay<div><b>{{money .Currency .Open}}</b></div></div>{{if some .Late}}<div>Late<div><b>{{money .Currency .Late}}</b></div></div>{{end}}</div>
{{if .Invoices}}<table><thead><tr><th scope="col">Invoice</th><th scope="col">Pay By</th><th scope="col" class="n">Total</th><th scope="col" class="n">Left to Pay</th></tr></thead><tbody>
{{range .Invoices}}<tr><td>{{if .Number}}{{.Number}}{{else}}{{.Month}}{{end}}{{if .URL}}<small><a href="{{.URL}}" rel="noopener noreferrer">Open Invoice</a></small>{{end}}</td><td>{{if .PayBy}}{{day .PayBy}}{{end}}{{if .Late}}<small>{{.Late}} days late</small>{{end}}</td><td class="n price">{{money $.Currency .Amount}}</td><td class="n">{{if some .Open}}{{money $.Currency .Open}}{{else}}Paid{{end}}</td></tr>{{end}}</tbody></table>{{else}}<p>There are no invoices yet.</p>{{end}}
<p><small>{{if .Read}}Payments were read on {{.Read}}. {{end}}This link is private. Anyone who has it can see these invoices.</small></p>{{end}}</main></body></html>`))

type invoicesView struct {
	Title, Closed, Company, Sender, Currency, Open, Late, Read string
	Invoices                                                   []Invoice
}

func (m *Module) invoicesOpen(w http.ResponseWriter, r *http.Request) {
	show := func(status int, v invoicesView) {
		showPrivate(w, status, func() { _ = invoicePages.Execute(w, v) })
	}
	ctx, ok := m.private(r, "invoices", readsPerMinute)
	if !ok {
		w.Header().Set("Retry-After", "60")
		show(429, invoicesView{Title: "Please Wait a Minute", Closed: slowDown})
		return
	}
	key, company := r.PathValue("key"), ""
	err := pgx.ErrNoRows
	if len(key) == 43 {
		err = m.DB.QueryRow(ctx, `UPDATE business_invoice_pages SET opened_at=COALESCE(opened_at,$2) WHERE link=$1 RETURNING company_id::text`, digestOf(key), m.now()).Scan(&company)
	}
	if err == pgx.ErrNoRows {
		show(404, invoicesView{Title: "This Link Does Not Work", Closed: "A newer link may have been made. Ask whoever sent it to you."})
		return
	}
	v := invoicesView{Title: "Your Invoices"}
	var c Company
	if err == nil {
		c, err = companyByID(ctx, m.DB, company)
	}
	if err == nil {
		var s SalesSettings
		if s, err = m.salesSettings(ctx, m.DB); err == nil {
			v.Sender, v.Currency = s.Sender, s.Currency
		}
	}
	if err == nil {
		v.Invoices, err = m.invoices(ctx, m.DB, `AND i.state='sent' AND i.company_id::text=$3 AND i.amount>0 ORDER BY i.open=0,i.pay_by DESC,i.id LIMIT 200`, company)
	}
	if err == nil {
		var at *time.Time
		if err = m.DB.QueryRow(ctx, `SELECT (SELECT read_at FROM business_books WHERE tenant_id=$1 AND state='connected')`, owner(ctx)).Scan(&at); err == nil && at != nil {
			v.Read = at.UTC().Format("January 2, 2006")
		}
	}
	if err != nil {
		slog.ErrorContext(ctx, "Business: a page of invoices failed", "error", err)
		show(500, invoicesView{Title: "Something Went Wrong", Closed: "Try again in a minute."})
		return
	}
	var open, late int64
	for _, x := range v.Invoices {
		if open += cash(x.Open); x.Late > 0 {
			late += cash(x.Open)
		}
	}
	v.Company, v.Open, v.Late = c.Name, cents(open), cents(late)
	show(200, v)
}
