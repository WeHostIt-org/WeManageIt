package business

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Quotes. A draft can be changed. Sending one gives it a number and keeps
// what the customer sees as it is: it is never changed after that, and a
// mistake is put right by another quote that takes its place.

// QuoteInput is what someone writes in a quote.
type QuoteInput struct {
	CompanyID string `json:"companyId"`
	// ContactID is whom it is for, or empty.
	ContactID string `json:"contactId"`
	// DealID is the deal it belongs to, or empty.
	DealID string `json:"dealId"`
	// RenewsID is the contract it renews, or empty.
	RenewsID string     `json:"renewsId"`
	Name     string     `json:"name"`
	Intro    string     `json:"intro"`
	Lines    []SoldLine `json:"lines"`
	Discount string     `json:"discount"`
	// StartsOn and Months are when the contract begins and how long it
	// runs; 0 months is until someone ends it.
	StartsOn string `json:"startsOn"`
	Months   int    `json:"months"`
	// Hours are included every month.
	Hours int `json:"hours"`
	// ValidUntil is the last day it can be accepted. Empty takes the usual
	// time when it is sent.
	ValidUntil string `json:"validUntil"`
	Revision   int    `json:"revision"`
}

// Quote is a quote and what became of it.
type Quote struct {
	ID string `json:"id"`
	// Number is given when it is sent.
	Number string `json:"number"`
	QuoteInput
	Company string `json:"company"`
	Contact string `json:"contact"`
	Email   string `json:"email"`
	Sums    Sums   `json:"sums"`
	// State is draft, asked (waits for approval), approved, sent, accepted,
	// declined, expired, withdrawn or replaced.
	State      string `json:"state"`
	CorrectsID string `json:"correctsId"`
	Corrects   string `json:"corrects"`
	// Over says that its discount needs approval, and Approver who gives it.
	Over         bool       `json:"over"`
	Approver     string     `json:"approver"`
	ApprovedBy   string     `json:"approvedBy"`
	ApprovedAt   *time.Time `json:"approvedAt"`
	ApprovalNote string     `json:"approvalNote"`
	// Digest is the fingerprint of what was sent.
	Digest       string     `json:"digest"`
	SentAt       *time.Time `json:"sentAt"`
	SentBy       string     `json:"sentBy"`
	SentTo       string     `json:"sentTo"`
	OpenedAt     *time.Time `json:"openedAt"`
	ClosedAt     *time.Time `json:"closedAt"`
	AnsweredBy   string     `json:"answeredBy"`
	AnsweredFrom string     `json:"answeredFrom"`
	OrderNumber  string     `json:"orderNumber"`
	AnswerNote   string     `json:"answerNote"`
	ContractID   string     `json:"contractId"`
	// Asking says that their last question has no answer yet.
	Asking    bool      `json:"asking"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`

	author string
}

// QuoteList are quotes, newest first.
type QuoteList struct {
	Quotes   []Quote `json:"quotes"`
	Currency string  `json:"currency"`
}

// QuotePage is a quote with what was asked about it.
type QuotePage struct {
	Quote
	// Paper is what the customer sees.
	Paper QuotePaper  `json:"paper"`
	Talk  []QuoteTalk `json:"talk"`
	// CanAnswer says that the reader may approve it.
	CanAnswer bool `json:"canAnswer"`
	CanMail   bool `json:"canMail"`
	Costs     bool `json:"costs"`
	// LeastMargin is the margin below which it is pointed out.
	LeastMargin int `json:"leastMargin"`
	// MostDiscount is the discount above which it needs approval.
	MostDiscount string `json:"mostDiscount"`
}

// QuoteTalk is a question or an answer.
type QuoteTalk struct {
	Ours bool      `json:"ours"`
	Name string    `json:"name"`
	Body string    `json:"body"`
	At   time.Time `json:"at"`
}

// QuotePaper is a quote as the customer sees it. Once sent it is kept, and
// its fingerprint is taken of it.
type QuotePaper struct {
	Number        string      `json:"number"`
	Name          string      `json:"name"`
	Sender        string      `json:"sender"`
	SenderAddress string      `json:"senderAddress"`
	Company       string      `json:"company"`
	LegalName     string      `json:"legalName"`
	Address       string      `json:"address"`
	Contact       string      `json:"contact"`
	Date          string      `json:"date"`
	ValidUntil    string      `json:"validUntil"`
	Intro         string      `json:"intro"`
	StartsOn      string      `json:"startsOn"`
	Months        int         `json:"months"`
	Hours         int         `json:"hours"`
	Lines         []PaperLine `json:"lines"`
	Discount      string      `json:"discount"`
	Month         string      `json:"month"`
	Year          string      `json:"year"`
	Once          string      `json:"once"`
	Currency      string      `json:"currency"`
	Terms         string      `json:"terms"`
	TermsBody     string      `json:"termsBody"`
	Replaces      string      `json:"replaces"`
}

// PaperLine is a line of a document. Billed is empty where it does not
// apply.
type PaperLine struct {
	Name     string `json:"name"`
	Billed   string `json:"billed"`
	Quantity string `json:"quantity"`
	Price    string `json:"price"`
	Total    string `json:"total"`
}

// AnswerInput approves something or not.
type AnswerInput struct {
	Approve bool `json:"approve"`
	// Note is why, which is needed to say no.
	Note string `json:"note"`
}

// QuoteSend sends a quote.
type QuoteSend struct {
	// Email sends the link there; empty only makes the link.
	Email   string `json:"email"`
	Message string `json:"message"`
}

// QuoteSent is a quote that was sent, with its private link, which is not
// shown again.
type QuoteSent struct {
	URL string `json:"url"`
	// Mailed says that the email went out.
	Mailed bool `json:"mailed"`
}

// QuoteClose records an answer that came another way.
type QuoteClose struct {
	// State is accepted, declined or withdrawn.
	State string `json:"state"`
	// Name is who answered, OrderNumber theirs, and Note how.
	Name        string `json:"name"`
	OrderNumber string `json:"orderNumber"`
	Note        string `json:"note"`
}

// TalkInput answers a question.
type TalkInput struct {
	Body string `json:"body"`
}

const quoteColumns = `q.id::text,COALESCE(q.number,''),q.company_id::text,COALESCE(q.contact_id::text,''),COALESCE(q.deal_id::text,''),COALESCE(q.renews_id::text,''),q.name,q.intro,q.lines,q.discount::text,COALESCE(q.starts_on::text,''),q.months,q.hours,COALESCE(q.valid_until::text,''),q.revision,
 o.name,COALESCE(k.name,''),COALESCE(NULLIF(k.email,''),o.email),CASE WHEN q.state='sent' AND q.valid_until<$2::date THEN 'expired' ELSE q.state END,COALESCE(q.corrects_id::text,''),COALESCE(z.number,''),q.approver,q.approved_by,q.approved_at,q.approval_note,q.digest,q.sent_at,q.sent_by,q.sent_to,q.opened_at,q.closed_at,q.answered_by,q.answered_from,q.order_number,q.answer_note,
 COALESCE((SELECT c.id::text FROM business_contracts c WHERE c.tenant_id=q.tenant_id AND c.quote_id=q.id LIMIT 1),''),COALESCE((SELECT NOT t.ours FROM business_quote_talk t WHERE t.quote_id=q.id ORDER BY t.at DESC,t.id DESC LIMIT 1),false),q.created_by,q.created_at,q.author_account
 FROM business_quotes q JOIN business_companies o ON o.id=q.company_id LEFT JOIN business_contacts k ON k.id=q.contact_id LEFT JOIN business_quotes z ON z.id=q.corrects_id WHERE q.tenant_id=$1 `

func (m *Module) quotes(ctx context.Context, q querier, where string, args ...any) ([]Quote, error) {
	s := SalesSettings{MostDiscount: "10.00"}
	if err := readData(ctx, q, "business_sales_settings", &s, &s.Revision); err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT `+quoteColumns+where, append([]any{owner(ctx), m.today()}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Quote, err error) {
		if err = row.Scan(&x.ID, &x.Number, &x.CompanyID, &x.ContactID, &x.DealID, &x.RenewsID, &x.Name, &x.Intro, &x.Lines, &x.Discount, &x.StartsOn, &x.Months, &x.Hours, &x.ValidUntil, &x.Revision, &x.Company, &x.Contact, &x.Email, &x.State, &x.CorrectsID, &x.Corrects,
			&x.Approver, &x.ApprovedBy, &x.ApprovedAt, &x.ApprovalNote, &x.Digest, &x.SentAt, &x.SentBy, &x.SentTo, &x.OpenedAt, &x.ClosedAt, &x.AnsweredBy, &x.AnsweredFrom, &x.OrderNumber, &x.AnswerNote, &x.ContractID, &x.Asking, &x.CreatedBy, &x.CreatedAt, &x.author); err != nil {
			return x, err
		}
		x.Sums = sumUp(x.Lines, x.Discount)
		x.Over = cash(x.Discount) > cash(s.MostDiscount)
		return x, nil
	})
	return append([]Quote{}, list...), err
}

func (m *Module) quote(ctx context.Context, q querier, id, lock string) (Quote, error) {
	list, err := m.quotes(ctx, q, `AND q.id::text=$3 `+lock, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Quote not found"}
	}
	if err != nil {
		return Quote{}, err
	}
	return list[0], nil
}

const lockQuote = `FOR UPDATE OF q`

func (m *Module) listQuotes(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := QuoteList{}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Quotes, err = m.quotes(ctx, m.DB, `AND ($3='' OR q.company_id::text=$3) ORDER BY q.created_at DESC,q.id LIMIT 2000`, r.URL.Query().Get("company"))
	if !m.may(r, ContractsManage) {
		for i := range out.Quotes {
			blind(out.Quotes[i].Lines, &out.Quotes[i].Sums)
		}
	}
	return out, err
}

func (m *Module) readQuote(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.quotePage(r, r.PathValue("quote"))
}

func (m *Module) quotePage(r *http.Request, id string) (any, error) {
	ctx := r.Context()
	x, err := m.quote(ctx, m.DB, id, "")
	if err != nil {
		return nil, err
	}
	s, err := m.salesSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	signs := false
	if x.State == "asked" {
		if signs, err = m.maySign(ctx, m.DB, r, s, x); err != nil {
			return nil, err
		}
	}
	// Whoever is asked to approve sees the quote, with what it costs.
	if !signs && !m.may(r, ContractsRead) {
		return nil, &refusal{403, "This needs the " + labels[ContractsRead] + " right"}
	}
	out := QuotePage{Quote: x, Costs: signs || m.may(r, ContractsManage), CanAnswer: signs, LeastMargin: s.LeastMargin, MostDiscount: s.MostDiscount, CanMail: m.Mail != nil && m.HasMail != nil && m.HasMail(ctx)}
	if out.Paper, err = m.paper(ctx, m.DB, x); err != nil {
		return nil, err
	}
	if out.Talk, err = m.talk(ctx, m.DB, x.ID); err != nil {
		return nil, err
	}
	if !out.Costs {
		blind(out.Lines, &out.Sums)
	}
	return out, nil
}

func (m *Module) talk(ctx context.Context, q querier, id string) ([]QuoteTalk, error) {
	rows, err := q.Query(ctx, `SELECT ours,name,body,at FROM business_quote_talk WHERE tenant_id=$1 AND quote_id=$2 ORDER BY at,id`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[QuoteTalk])
	return append([]QuoteTalk{}, list...), err
}

// paper is what a customer sees of a quote: what was kept when it was sent,
// or for a draft what it would be today.
func (m *Module) paper(ctx context.Context, q querier, x Quote) (QuotePaper, error) {
	var p QuotePaper
	var raw []byte
	if err := q.QueryRow(ctx, `SELECT paper FROM business_quotes WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID).Scan(&raw); err != nil {
		return p, err
	}
	if raw != nil {
		return p, json.Unmarshal(raw, &p)
	}
	s, err := m.salesSettings(ctx, q)
	if err != nil {
		return p, err
	}
	c, err := companyByID(ctx, q, x.CompanyID)
	if err != nil {
		return p, err
	}
	p = QuotePaper{Number: x.Number, Name: x.Name, Sender: s.Sender, SenderAddress: s.SenderAddress, Company: c.Name, LegalName: c.Billing.LegalName, Contact: x.Contact, Date: m.today(), ValidUntil: x.ValidUntil, Intro: x.Intro,
		StartsOn: x.StartsOn, Months: x.Months, Hours: x.Hours, Discount: x.Discount, Month: x.Sums.Month, Year: x.Sums.Year, Once: x.Sums.Once, Currency: s.Currency, Replaces: x.Corrects, Lines: []PaperLine{}}
	p.Address = strings.TrimSpace(c.Address + "\n" + strings.Trim(c.City+", "+c.Country, ", "))
	if p.Sender == "" {
		people, err := m.peopleSettings(ctx, q)
		if err != nil {
			return p, err
		}
		p.Sender = people.Company
	}
	if p.ValidUntil == "" {
		p.ValidUntil = dayAfter(m.today(), 0, s.ValidDays)
	}
	for _, l := range x.Lines {
		p.Lines = append(p.Lines, PaperLine{l.Name, l.Billed, plainNumber(l.Quantity), l.Price, cents(times(cash(l.Price), cash(l.Quantity)))})
	}
	if s.TermsID != "" {
		err = q.QueryRow(ctx, `SELECT title||', Version '||version,body FROM business_policies WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL`, owner(ctx), s.TermsID).Scan(&p.Terms, &p.TermsBody)
		if err == pgx.ErrNoRows {
			err = nil
		}
	}
	return p, err
}

// plainNumber leaves out decimals that say nothing: 2.00 is 2.
func plainNumber(s string) string {
	if strings.Contains(s, ".") {
		s = strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func (x *QuoteInput) check() error {
	if err := tidyAll(tidy{"The name", &x.Name, 120}); err != nil {
		return err
	}
	if x.CompanyID == "" {
		return bad("Choose a company")
	}
	if x.Name == "" {
		return bad("Say what the quote is for")
	}
	var err error
	if x.Intro, err = block("The introduction", x.Intro, 4000); err != nil {
		return err
	}
	if err = checkDay("The first day", x.StartsOn); err != nil {
		return err
	}
	if err = checkDay("The last day to accept", x.ValidUntil); err != nil {
		return err
	}
	if x.Months < 0 || x.Months > 120 {
		return bad("A contract runs for up to 120 months")
	}
	if x.Hours < 0 || x.Hours > 10_000 {
		return bad("The hours included are 0 to 10,000 a month")
	}
	if x.Discount, err = percent("The discount", x.Discount); err != nil {
		return err
	}
	if x.Lines == nil {
		x.Lines = []SoldLine{}
	}
	return checkLines(x.Lines)
}

func (m *Module) saveQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[QuoteInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("quote")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		if id != "" {
			old, err := m.quote(ctx, tx, id, lockQuote)
			if err != nil {
				return err
			}
			if err = drafted(old); err != nil {
				return err
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			before = old
		}
		c, err := companyByID(ctx, tx, in.CompanyID)
		if err != nil {
			return err
		}
		var fits bool
		if err = tx.QueryRow(ctx, `SELECT ($3='' OR EXISTS(SELECT 1 FROM business_contacts WHERE tenant_id=$1 AND company_id=$2 AND id::text=$3)) AND ($4='' OR EXISTS(SELECT 1 FROM business_deals WHERE tenant_id=$1 AND company_id=$2 AND id::text=$4)) AND ($5='' OR EXISTS(SELECT 1 FROM business_contracts WHERE tenant_id=$1 AND company_id=$2 AND id::text=$5))`,
			owner(ctx), c.ID, in.ContactID, in.DealID, in.RenewsID).Scan(&fits); err != nil {
			return err
		}
		if !fits {
			return bad("The contact, the deal and the contract have to be those of %s", c.Name)
		}
		if id == "" {
			id = platform.ID()
			_, err = tx.Exec(ctx, `INSERT INTO business_quotes(tenant_id,id,company_id,name,author_account,created_by) VALUES($1,$2::uuid,$3,$4,$5,$6)`, owner(ctx), id, c.ID, in.Name, platform.CurrentUser(r).ID, who(r))
			if err != nil {
				return err
			}
		}
		// A change takes an approval away: it was given for something else.
		if _, err = tx.Exec(ctx, `UPDATE business_quotes SET company_id=$3,contact_id=NULLIF($4,'')::uuid,deal_id=NULLIF($5,'')::uuid,renews_id=NULLIF($6,'')::uuid,name=$7,intro=$8,lines=$9,discount=$10::text::numeric,starts_on=NULLIF($11,'')::date,months=$12,hours=$13,valid_until=NULLIF($14,'')::date,
 state='draft',approver='',approved_by='',approved_at=NULL,approval_note='',updated_by=$15,updated_at=now(),revision=revision+CASE WHEN $16 THEN 1 ELSE 0 END WHERE tenant_id=$1 AND id::text=$2`,
			owner(ctx), id, c.ID, in.ContactID, in.DealID, in.RenewsID, in.Name, in.Intro, in.Lines, in.Discount, in.StartsOn, in.Months, in.Hours, in.ValidUntil, who(r), before != nil); err != nil {
			return err
		}
		out, err := m.quote(ctx, tx, id, "")
		if err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.save", c.Name+"/"+out.Name, before, out)
	})
	if err != nil {
		return nil, err
	}
	return m.quotePage(r, id)
}

func drafted(x Quote) error {
	if x.State != "draft" && x.State != "asked" && x.State != "approved" {
		return conflict("%s was sent, so it stays as it is. Make a correction instead", x.Number)
	}
	return nil
}

func (m *Module) deleteQuote(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.quote(ctx, tx, r.PathValue("quote"), lockQuote)
		if err != nil {
			return err
		}
		if x.Number != "" {
			return conflict("%s was sent, so it is kept. Withdraw it instead", x.Number)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_quotes WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.delete", x.Company+"/"+x.Name, x, nil)
	})
}

// copyQuote starts a draft from another quote. With correct, sending the
// draft takes the other's place.
func (m *Module) copyQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[QuoteCopy](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx, id := r.Context(), platform.ID()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.quote(ctx, tx, r.PathValue("quote"), "")
		if err != nil {
			return err
		}
		corrects := ""
		if in.Correct {
			if x.State != "sent" && x.State != "expired" && x.State != "declined" && x.State != "withdrawn" {
				return conflict("Only a quote that was sent and not accepted can be corrected")
			}
			corrects = x.ID
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_quotes(tenant_id,id,company_id,contact_id,deal_id,renews_id,corrects_id,name,intro,lines,discount,starts_on,months,hours,author_account,created_by,updated_by)
 SELECT tenant_id,$3::uuid,company_id,contact_id,deal_id,renews_id,NULLIF($4,'')::uuid,name,intro,lines,discount,starts_on,months,hours,$5,$6,$6 FROM business_quotes WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, id, corrects, platform.CurrentUser(r).ID, who(r)); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.copy", x.Company+"/"+x.Name, nil, map[string]string{"from": x.Number, "id": id})
	})
	if err != nil {
		return nil, err
	}
	return m.quotePage(r, id)
}

// QuoteCopy starts a draft from another quote.
type QuoteCopy struct {
	Correct bool `json:"correct"`
}

// maySign says whether the reader may approve a quote's discount.
func (m *Module) maySign(ctx context.Context, q querier, r *http.Request, s SalesSettings, x Quote) (bool, error) {
	person := ""
	if p, err := m.self(ctx, q, x.author); err != nil {
		return false, err
	} else if p != nil {
		person = p.ID
	}
	ok, _, err := m.approves(ctx, q, r, s.ApproverID, person, x.author, ContractsManage)
	return ok, err
}

// askQuote asks for approval of a discount.
func (m *Module) askQuote(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("quote")
	var to []string
	var x Quote
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
		if x, err = m.quote(ctx, tx, id, lockQuote); err != nil {
			return err
		}
		if x.State != "draft" {
			return conflict("Only a draft can be sent for approval")
		}
		if !x.Over {
			return conflict("This discount needs no approval. Send the quote")
		}
		s, err := m.salesSettings(ctx, tx)
		if err != nil {
			return err
		}
		u := platform.CurrentUser(r)
		// Whoever asks answers for the quote from here on.
		self, err := m.self(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		name := ""
		if to, name, err = m.approvers(ctx, tx, s.ApproverID, self, u.ID, ContractsManage); err != nil {
			return err
		}
		if len(to) == 0 {
			if _, err = tx.Exec(ctx, `UPDATE business_quotes SET state='approved',approver='',approved_by=$3,approved_at=$4,approval_note='Nobody else could be asked',author_account=$5 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, who(r), m.now(), u.ID); err != nil {
				return err
			}
			return audit(ctx, tx, r, "business.quote.approve", x.Company+"/"+x.Name, nil, map[string]string{"discount": x.Discount, "note": "Nobody else could be asked"})
		}
		if _, err = tx.Exec(ctx, `UPDATE business_quotes SET state='asked',approver=$3,approval_note='',author_account=$4 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, name, u.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.ask", x.Company+"/"+x.Name, nil, map[string]string{"discount": x.Discount, "to": name})
	})
	if err != nil {
		return nil, err
	}
	m.tellAll(ctx, to, Note{"business.quote", "Approve a discount of " + plainNumber(x.Discount) + "% for " + x.Company, x.Name + ", asked by " + who(r) + ".", "/#Business%20quotes?quote=" + x.ID})
	return m.quotePage(r, id)
}

func (m *Module) answerQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[AnswerInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("quote")
	var x Quote
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
		if x, err = m.quote(ctx, tx, id, lockQuote); err != nil {
			return err
		}
		if x.State != "asked" {
			return conflict("This quote does not wait for approval")
		}
		s, err := m.salesSettings(ctx, tx)
		if err != nil {
			return err
		}
		if may, err := m.maySign(ctx, tx, r, s, x); err != nil || !may {
			if err == nil {
				err = &refusal{403, "Someone else has to approve this quote"}
			}
			return err
		}
		state, action := "draft", "business.quote.refuse"
		if in.Approve {
			state, action = "approved", "business.quote.approve"
		}
		if _, err = tx.Exec(ctx, `UPDATE business_quotes SET state=$3,approver='',approved_by=CASE WHEN $4 THEN $5 ELSE '' END,approved_at=CASE WHEN $4 THEN $6::timestamptz END,approval_note=$7 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, state, in.Approve, who(r), m.now(), in.Note); err != nil {
			return err
		}
		return audit(ctx, tx, r, action, x.Company+"/"+x.Name, nil, map[string]string{"discount": x.Discount, "note": in.Note})
	})
	if err != nil {
		return nil, err
	}
	title := "The discount for " + x.Company + " was approved"
	if !in.Approve {
		title = "The discount for " + x.Company + " was not approved"
	}
	m.tellAll(ctx, []string{x.author}, Note{"business.quote", title, strings.TrimSpace(x.Name + ". " + in.Note), "/#Business%20quotes?quote=" + x.ID})
	return nil, nil
}

func (a *AnswerInput) check() (err error) {
	if a.Note, err = block("The note", a.Note, 1000); err == nil && !a.Approve && a.Note == "" {
		err = bad("Say why not")
	}
	return err
}

// privateKey makes the key of a private link. Only its digest is kept.
func privateKey() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// sendQuote gives a quote its number, keeps what the customer sees, and
// makes its private link. A quote that was sent gets a new link, which ends
// the one before.
func (m *Module) sendQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[QuoteSend](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The email address", &in.Email, 254}); err != nil {
		return nil, err
	}
	if err := checkEmail(in.Email); err != nil {
		return nil, err
	}
	var err error
	if in.Message, err = block("The message", in.Message, 4000); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("quote")
	if in.Email != "" && (m.Mail == nil || m.HasMail == nil || !m.HasMail(ctx)) {
		return nil, conflict("WeManageIt cannot send email yet. Leave the address empty and share the link yourself")
	}
	key, err := privateKey()
	if err != nil {
		return nil, err
	}
	var p QuotePaper
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.quote(ctx, tx, id, lockQuote)
		if err != nil {
			return err
		}
		again := x.State == "sent"
		if !again {
			if err = drafted(x); err != nil {
				return err
			}
			if x.Over && x.State != "approved" {
				return conflict("A discount of %s%% needs approval first", plainNumber(x.Discount))
			}
			if len(x.Lines) == 0 {
				return bad("Add at least one service")
			}
			if x.StartsOn == "" {
				return bad("Choose the first day of the contract")
			}
			if x.ValidUntil != "" && x.ValidUntil < m.today() {
				return bad("The last day to accept is over")
			}
		}
		if p, err = m.paper(ctx, tx, x); err != nil {
			return err
		}
		if !again {
			if p.Sender == "" {
				return bad("Write your company's name under Numbers and Terms first")
			}
			if p.Number, err = m.giveNumber(ctx, tx, "quote"); err != nil {
				return err
			}
			raw, err := json.Marshal(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			if _, err = tx.Exec(ctx, `UPDATE business_quotes SET state='sent',number=$3,paper=$4,digest=$5,valid_until=$6::date WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, p.Number, json.RawMessage(raw), hex.EncodeToString(sum[:]), p.ValidUntil); err != nil {
				return err
			}
			if x.CorrectsID != "" {
				tag, err := tx.Exec(ctx, `UPDATE business_quotes SET state='replaced',closed_at=COALESCE(closed_at,$3) WHERE tenant_id=$1 AND id=$2 AND state<>'accepted'`, owner(ctx), x.CorrectsID, m.now())
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					return conflict("%s was accepted meanwhile, so it cannot be corrected", x.Corrects)
				}
			}
			if x.DealID != "" {
				if _, err = tx.Exec(ctx, `UPDATE business_deals SET stage='quote',reached=CASE WHEN 'quote'=ANY(reached) THEN reached ELSE reached||'quote'::text END,updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND stage IN ('new','talking')`, owner(ctx), x.DealID, who(r)); err != nil {
					return err
				}
			}
		}
		if _, err = tx.Exec(ctx, `UPDATE business_quotes SET link=$3,sent_at=$4,sent_by=$5,sent_to=$6,revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, digestOf(key), m.now(), who(r), in.Email); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.send", x.Company+"/"+p.Number, nil, map[string]string{"to": in.Email})
	})
	if err != nil {
		return nil, err
	}
	out := QuoteSent{URL: m.address(r, "/public/quote/"+key)}
	if in.Email != "" {
		message := in.Message
		if message == "" {
			message = "Here is our quote."
		}
		file, name, e := p.file()
		if e == nil {
			e = m.Mail(ctx, in.Email, "Quote "+p.Number+" From "+p.Sender, message+"\n\nRead it, ask a question or accept it here, until "+longDay(p.ValidUntil)+":\n"+out.URL+"\n\n"+p.Sender+"\n", name, file)
		}
		out.Mailed = e == nil
	}
	return out, nil
}

// closeQuote withdraws a quote, or records an answer that came by phone or
// on paper.
func (m *Module) closeQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[QuoteClose](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The name", &in.Name, 120}, tidy{"The order number", &in.OrderNumber, 60}); err != nil {
		return nil, err
	}
	var err error
	if in.Note, err = block("The note", in.Note, 1000); err != nil {
		return nil, err
	}
	if in.State != "accepted" && in.State != "declined" && in.State != "withdrawn" {
		return nil, bad("state is accepted, declined or withdrawn")
	}
	if in.State == "accepted" && (in.Name == "" || in.Note == "") {
		return nil, bad("Write who accepted it, and how")
	}
	ctx, id := r.Context(), r.PathValue("quote")
	var done func()
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.quote(ctx, tx, id, lockQuote)
		if err != nil {
			return err
		}
		if x.State != "sent" && x.State != "expired" {
			return conflict("Only a quote that was sent and has no answer can be closed")
		}
		if done, err = m.settleQuote(ctx, tx, x, in, who(r), ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote."+in.State, x.Company+"/"+x.Number, nil, in)
	})
	if err != nil {
		return nil, err
	}
	done()
	return m.quotePage(r, id)
}

// settleQuote closes a quote. An accepted one makes the contract, agrees the
// deal, and makes a prospect a customer; done is what follows once all of
// that is saved.
func (m *Module) settleQuote(ctx context.Context, tx pgx.Tx, x Quote, in QuoteClose, by, from string) (done func(), err error) {
	done = func() {}
	if _, err = tx.Exec(ctx, `UPDATE business_quotes SET state=$3,closed_at=$4,answered_by=$5,answered_from=$6,order_number=$7,answer_note=$8,revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, in.State, m.now(), in.Name, from, in.OrderNumber, in.Note); err != nil {
		return done, err
	}
	if in.State != "accepted" {
		return done, nil
	}
	p, err := m.paper(ctx, tx, x)
	if err != nil {
		return done, err
	}
	c := ContractInput{CompanyID: x.CompanyID, Name: x.Name, StartsOn: x.StartsOn, Lines: x.Lines, Discount: x.Discount, Hours: x.Hours, Covered: []string{}}
	if x.Months > 0 {
		c.EndsOn = dayAfter(x.StartsOn, x.Months, -1)
	}
	if x.RenewsID != "" {
		old, err := m.contract(ctx, tx, x.RenewsID)
		if err != nil {
			return done, err
		}
		// What was promised and covered goes on, and the contract before it
		// ends the day before.
		c.Uptime, c.ReplyUrgent, c.ReplyNormal, c.Covered = old.Uptime, old.ReplyUrgent, old.ReplyNormal, old.Covered
		before := dayAfter(x.StartsOn, 0, -1)
		if (old.EndsOn == "" || old.EndsOn > before) && before >= old.StartsOn {
			if _, err = tx.Exec(ctx, `UPDATE business_contracts SET ends_on=$3::date,updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2`, owner(ctx), old.ID, before, by); err != nil {
				return done, err
			}
		}
	}
	id, err := m.newContract(ctx, tx, by, c, x.ID, x.RenewsID)
	if err != nil {
		return done, err
	}
	// The quote with its terms goes with the contract as a file.
	if file, name, err := p.file(); err != nil {
		return done, err
	} else if err = m.putFile(ctx, tx, "contract_id", id, by, FileInput{Name: name, File: file}); err != nil {
		return done, err
	}
	if x.DealID != "" {
		if _, err = tx.Exec(ctx, `UPDATE business_deals SET stage='agreed',closed_at=$3,reached=CASE WHEN 'agreed'=ANY(reached) THEN reached ELSE reached||'agreed'::text END,updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND stage<>'agreed'`, owner(ctx), x.DealID, m.now(), by); err != nil {
			return done, err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE business_companies SET kind='customer',since=COALESCE(since,$3::date),updated_by=$4,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND kind='prospect'`, owner(ctx), x.CompanyID, m.today(), by)
	if err == nil && tag.RowsAffected() > 0 {
		done = func() { m.fire(ctx, EventCustomer, x.CompanyID, "", nil) }
	}
	return done, err
}

// replyQuote answers a question about a quote. It shows on the customer's
// page, and goes to where the quote was sent.
func (m *Module) replyQuote(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[TalkInput](w, r)
	if !ok {
		return answered{}, nil
	}
	var err error
	if in.Body, err = block("The answer", in.Body, 4000); err == nil && in.Body == "" {
		err = bad("Write an answer")
	}
	if err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("quote")
	var x Quote
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) (err error) {
		if x, err = m.quote(ctx, tx, id, lockQuote); err != nil {
			return err
		}
		if x.Number == "" {
			return conflict("The customer has not seen this quote yet")
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_quote_talk(tenant_id,id,quote_id,ours,name,body,at) VALUES($1,$2,$3,true,$4,$5,$6)`, owner(ctx), platform.ID(), x.ID, m.nameOf(ctx, tx, r), in.Body, m.now()); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quote.reply", x.Company+"/"+x.Number, nil, nil)
	})
	if err != nil {
		return nil, err
	}
	if x.SentTo != "" && m.Mail != nil && m.HasMail != nil && m.HasMail(ctx) {
		if p, err := m.paper(ctx, m.DB, x); err == nil {
			_ = m.Mail(ctx, x.SentTo, "An Answer About Quote "+x.Number, in.Body+"\n\nYou can still accept the quote with the link in our earlier email.\n\n"+p.Sender+"\n", "", nil)
		}
	}
	return m.quotePage(r, id)
}

// nameOf is the reader's name as customers and suppliers see it.
func (m *Module) nameOf(ctx context.Context, q querier, r *http.Request) string {
	if p, err := m.self(ctx, q, platform.CurrentUser(r).ID); err == nil && p != nil {
		return p.Name
	}
	return who(r)
}

func (m *Module) quotePDF(w http.ResponseWriter, r *http.Request) (any, error) {
	x, err := m.quote(r.Context(), m.DB, r.PathValue("quote"), "")
	if err != nil {
		return nil, err
	}
	p, err := m.paper(r.Context(), m.DB, x)
	if err != nil {
		return nil, err
	}
	file, name, err := p.file()
	if err != nil {
		return nil, err
	}
	return sendFile(w, plainName(name), "application/pdf", file)
}
