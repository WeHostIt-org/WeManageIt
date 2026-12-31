package business

import (
	"context"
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

// Price requests ask several suppliers what the same things cost. Each gets
// a private page to fill in; prices that came another way are typed in.

// PriceAsk is what suppliers are asked for.
type PriceAsk struct {
	Lines []PriceLine `json:"lines"`
	Note  string      `json:"note"`
	// AnswerBy is the last day to answer.
	AnswerBy string `json:"answerBy"`
	// Suppliers are asked; Emails is where, by supplier. One without an
	// address is not written to.
	Suppliers []string          `json:"suppliers"`
	Emails    map[string]string `json:"emails"`
}

// PriceLine is something with its quantity.
type PriceLine struct {
	PartID   string `json:"partId"`
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

// PriceRequest is a request and what suppliers answered.
type PriceRequest struct {
	ID       string        `json:"id"`
	Number   string        `json:"number"`
	Lines    []PriceLine   `json:"lines"`
	Note     string        `json:"note"`
	AnswerBy string        `json:"answerBy"`
	State    string        `json:"state"`
	OrderID  string        `json:"orderId"`
	By       string        `json:"by"`
	AskedOn  string        `json:"askedOn"`
	Answers  []PriceAnswer `json:"answers"`

	account string
}

// PriceAnswer is one supplier's answer.
type PriceAnswer struct {
	SupplierID string `json:"supplierId"`
	Supplier   string `json:"supplier"`
	Email      string `json:"email"`
	// Prices are for one of each line, empty where they have none.
	Prices []string `json:"prices"`
	// Total is empty until every line has a price.
	Total string `json:"total"`
	// Days is how long delivery takes.
	Days       *int       `json:"days"`
	ValidUntil string     `json:"validUntil"`
	Note       string     `json:"note"`
	AnsweredAt *time.Time `json:"answeredAt"`
	// AnsweredBy is who typed it in, or empty when the supplier did.
	AnsweredBy string `json:"answeredBy"`
	Lowest     bool   `json:"lowest"`

	id string
}

// PriceRequests are requests, newest first.
type PriceRequests struct {
	Requests []PriceRequest `json:"requests"`
	Currency string         `json:"currency"`
	CanMail  bool           `json:"canMail"`
}

// PriceInput are a supplier's prices.
type PriceInput struct {
	SupplierID string   `json:"supplierId"`
	Prices     []string `json:"prices"`
	Days       *int     `json:"days"`
	ValidUntil string   `json:"validUntil"`
	Note       string   `json:"note"`
}

// PriceAsked is a request that was sent, with the private links, which are
// not shown again.
type PriceAsked struct {
	Request PriceRequest `json:"request"`
	Links   []PriceLink  `json:"links"`
}

// PriceLink is a supplier's private page.
type PriceLink struct {
	SupplierID string `json:"supplierId"`
	Supplier   string `json:"supplier"`
	URL        string `json:"url"`
	Mailed     bool   `json:"mailed"`
}

// PriceChoice names a supplier.
type PriceChoice struct {
	SupplierID string `json:"supplierId"`
}

func (m *Module) priceRequests(ctx context.Context, q querier, where string, args ...any) ([]PriceRequest, error) {
	rows, err := q.Query(ctx, `SELECT q.id::text,q.number,q.lines,q.note,q.answer_by::text,q.state,COALESCE(q.order_id::text,''),q.created_by,(q.created_at AT TIME ZONE 'UTC')::date::text,q.by_account FROM business_price_requests q WHERE q.tenant_id=$1 `+where, append([]any{owner(ctx)}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x PriceRequest, err error) {
		x.Answers = []PriceAnswer{}
		return x, row.Scan(&x.ID, &x.Number, &x.Lines, &x.Note, &x.AnswerBy, &x.State, &x.OrderID, &x.By, &x.AskedOn, &x.account)
	})
	if err != nil || len(list) == 0 {
		return []PriceRequest{}, err
	}
	at, ids := map[string]*PriceRequest{}, []string{}
	for i := range list {
		at[list[i].ID] = &list[i]
		ids = append(ids, list[i].ID)
	}
	rows, err = q.Query(ctx, `SELECT a.request_id::text,a.id::text,a.supplier_id::text,s.name,a.email,a.prices,a.days,COALESCE(a.valid_until::text,''),a.note,a.answered_at,a.answered_by FROM business_price_answers a JOIN business_companies s ON s.id=a.supplier_id WHERE a.tenant_id=$1 AND a.request_id::text=ANY($2) ORDER BY lower(s.name),a.id`, owner(ctx), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var a PriceAnswer
		if err = rows.Scan(&id, &a.id, &a.SupplierID, &a.Supplier, &a.Email, &a.Prices, &a.Days, &a.ValidUntil, &a.Note, &a.AnsweredAt, &a.AnsweredBy); err != nil {
			return nil, err
		}
		x := at[id]
		total, all := int64(0), len(a.Prices) == len(x.Lines)
		for i, p := range a.Prices {
			if p == "" || i >= len(x.Lines) {
				all = false
				continue
			}
			total += cash(p) * int64(x.Lines[i].Quantity)
		}
		if all {
			a.Total = cents(total)
		}
		x.Answers = append(x.Answers, a)
	}
	for _, x := range at {
		least := int64(-1)
		for _, a := range x.Answers {
			if n := cash(a.Total); a.Total != "" && (least < 0 || n < least) {
				least = n
			}
		}
		for i := range x.Answers {
			x.Answers[i].Lowest = x.Answers[i].Total != "" && cash(x.Answers[i].Total) == least
		}
	}
	return list, rows.Err()
}

func (m *Module) priceRequest(ctx context.Context, q querier, id, lock string) (PriceRequest, error) {
	list, err := m.priceRequests(ctx, q, `AND q.id::text=$2 `+lock, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Price request not found"}
	}
	if err != nil {
		return PriceRequest{}, err
	}
	return list[0], nil
}

func (m *Module) listPriceRequests(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := PriceRequests{CanMail: m.canMail(ctx)}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Requests, err = m.priceRequests(ctx, m.DB, `ORDER BY q.state<>'open',q.created_at DESC,q.id LIMIT 500`)
	return out, err
}

func (m *Module) canMail(ctx context.Context) bool {
	return m.Mail != nil && m.HasMail != nil && m.HasMail(ctx)
}

func (m *Module) askPrices(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PriceAsk](w, r)
	if !ok {
		return answered{}, nil
	}
	var err error
	if in.Note, err = block("The note", in.Note, 2000); err != nil {
		return nil, err
	}
	if len(in.Lines) == 0 || len(in.Lines) > 50 {
		return nil, bad("Write 1 to 50 things you need")
	}
	for i := range in.Lines {
		l := &in.Lines[i]
		if err = tidyAll(tidy{"What you need", &l.Name, 160}); err != nil {
			return nil, err
		}
		if l.Name == "" || l.Quantity < 1 || l.Quantity > 100_000 {
			return nil, bad("Write each thing with a quantity of 1 to 100,000")
		}
		if l.PartID != "" && !uuidText.MatchString(l.PartID) {
			return nil, bad("A part was not found")
		}
	}
	if in.AnswerBy == "" || checkDay("The last day", in.AnswerBy) != nil || in.AnswerBy < m.today() || in.AnswerBy > dayAfter(m.today(), 0, 180) {
		return nil, bad("Choose a last day to answer within 180 days")
	}
	slices.Sort(in.Suppliers)
	if in.Suppliers = slices.Compact(in.Suppliers); len(in.Suppliers) == 0 || len(in.Suppliers) > 20 {
		return nil, bad("Choose 1 to 20 suppliers")
	}
	ctx, id := r.Context(), platform.ID()
	mail := m.canMail(ctx)
	var out PriceAsked
	var emails []string
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var asked []Company
		for _, s := range in.Suppliers {
			c, err := supplies(ctx, tx, s)
			if err != nil {
				return err
			}
			asked = append(asked, c)
		}
		number, err := m.giveNumber(ctx, tx, "prices")
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO business_price_requests(tenant_id,id,number,lines,note,answer_by,by_account,created_by) VALUES($1,$2,$3,$4,$5,$6::date,$7,$8)`, owner(ctx), id, number, in.Lines, in.Note, in.AnswerBy, platform.CurrentUser(r).ID, who(r)); err != nil {
			return err
		}
		for _, c := range asked {
			email := strings.TrimSpace(in.Emails[c.ID])
			if err = checkEmail(email); err != nil {
				return err
			}
			if !mail {
				email = ""
			}
			key, err := privateKey()
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO business_price_answers(tenant_id,id,request_id,supplier_id,email,link) VALUES($1,$2,$3,$4,$5,$6)`, owner(ctx), platform.ID(), id, c.ID, email, digestOf(key)); err != nil {
				return err
			}
			out.Links = append(out.Links, PriceLink{c.ID, c.Name, m.address(r, "/public/prices/"+key), false})
			emails = append(emails, email)
		}
		if out.Request, err = m.priceRequest(ctx, tx, id, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.prices.ask", number, nil, out.Request)
	})
	if err != nil {
		return nil, err
	}
	sender := m.sender(ctx)
	for i, to := range emails {
		if to == "" {
			continue
		}
		l := &out.Links[i]
		l.Mailed = m.Mail(ctx, to, "Price Request "+out.Request.Number+" From "+sender, "We would like your prices for "+strconv.Itoa(len(in.Lines))+" "+plural(len(in.Lines), "item", "items")+". Fill them in here until "+longDay(in.AnswerBy)+":\n"+l.URL+"\n\nThis page is private to you.\n\n"+sender+"\n", "", nil) == nil
	}
	return out, nil
}

func plural(n int, one, more string) string {
	if n == 1 {
		return one
	}
	return more
}

// sender is the name on what goes to customers and suppliers.
func (m *Module) sender(ctx context.Context) string {
	s, err := m.salesSettings(ctx, m.DB)
	if err == nil && s.Sender != "" {
		return s.Sender
	}
	if people, err := m.peopleSettings(ctx, m.DB); err == nil && people.Company != "" {
		return people.Company
	}
	return "WeManageIt"
}

func (in *PriceInput) check(lines []PriceLine, today string) error {
	if len(in.Prices) != len(lines) {
		return errChanged
	}
	some := false
	for i, p := range in.Prices {
		if in.Prices[i] = strings.TrimSpace(p); in.Prices[i] == "" {
			continue
		}
		some = true
		if _, err := amount("The price of "+lines[i].Name, &in.Prices[i]); err != nil {
			return err
		}
	}
	if !some {
		return bad("Write at least one price")
	}
	if in.Days != nil && (*in.Days < 0 || *in.Days > 1000) {
		return bad("Delivery takes 0 to 1,000 days")
	}
	if err := checkDay("Valid until", in.ValidUntil); err != nil {
		return err
	}
	if in.ValidUntil != "" && in.ValidUntil < today {
		return bad("The last day the prices are valid is over")
	}
	var err error
	in.Note, err = block("The note", in.Note, 1000)
	return err
}

func (m *Module) putPrices(ctx context.Context, tx pgx.Tx, answer string, in PriceInput, by string) error {
	_, err := tx.Exec(ctx, `UPDATE business_price_answers SET prices=$3,days=$4,valid_until=NULLIF($5,'')::date,note=$6,answered_at=$7,answered_by=$8 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), answer, in.Prices, in.Days, in.ValidUntil, in.Note, m.now(), by)
	return err
}

// typePrices keeps prices that a supplier sent another way.
func (m *Module) typePrices(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PriceInput](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	var out PriceRequest
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.priceRequest(ctx, tx, r.PathValue("request"), `FOR UPDATE OF q`)
		if err != nil {
			return err
		}
		if x.State != "open" {
			return conflict("This price request is closed")
		}
		i := slices.IndexFunc(x.Answers, func(a PriceAnswer) bool { return a.SupplierID == in.SupplierID })
		if i < 0 {
			return bad("That supplier was not asked")
		}
		if err = in.check(x.Lines, m.today()); err != nil {
			return err
		}
		if err = m.putPrices(ctx, tx, x.Answers[i].id, in, who(r)); err != nil {
			return err
		}
		if out, err = m.priceRequest(ctx, tx, x.ID, ""); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.prices.type", x.Number+"/"+x.Answers[i].Supplier, nil, in)
	})
}

// orderPrices makes a purchase from one supplier's prices. The spending
// rules hold for it as for any other.
func (m *Module) orderPrices(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[PriceChoice](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	var out Order
	var tell []string
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		x, err := m.priceRequest(ctx, tx, r.PathValue("request"), `FOR UPDATE OF q`)
		if err != nil {
			return err
		}
		if x.State != "open" {
			return conflict("This price request is closed")
		}
		i := slices.IndexFunc(x.Answers, func(a PriceAnswer) bool { return a.SupplierID == in.SupplierID })
		if i < 0 || x.Answers[i].Total == "" {
			return bad("That supplier has not priced everything")
		}
		a := x.Answers[i]
		if a.ValidUntil != "" && a.ValidUntil < m.today() {
			return conflict("The prices of %s were valid until %s. Ask again", a.Supplier, longDay(a.ValidUntil))
		}
		order := OrderInput{SupplierID: a.SupplierID, Why: "Price request " + x.Number}
		for n, l := range x.Lines {
			part := l.PartID
			if part != "" {
				var there bool
				if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_parts WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL)`, owner(ctx), part).Scan(&there); err != nil {
					return err
				}
				if !there {
					part = ""
				}
			}
			order.Lines = append(order.Lines, OrderLine{PartID: part, Name: l.Name, Quantity: l.Quantity, Price: a.Prices[n]})
		}
		total, err := checkOrderLines(order.Lines)
		if err != nil {
			return err
		}
		id := ""
		if id, tell, err = m.putOrder(ctx, tx, r, "", order, total); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE business_price_requests SET state='ordered',order_id=$3::uuid,updated_at=now() WHERE tenant_id=$1 AND id=$2`, owner(ctx), x.ID, id); err != nil {
			return err
		}
		if out, err = m.order(ctx, tx, id); err != nil {
			return err
		}
		out.Mine = true
		return audit(ctx, tx, r, "business.prices.order", x.Number+"/"+a.Supplier, nil, out)
	})
	if err == nil {
		m.tellOrder(ctx, tell, out)
	}
	return out, err
}

func (m *Module) closePrices(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var number string
		if err := tx.QueryRow(ctx, `UPDATE business_price_requests SET state='closed',updated_at=now() WHERE tenant_id=$1 AND id::text=$2 AND state='open' RETURNING number`, owner(ctx), r.PathValue("request")).Scan(&number); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.prices.close", number, nil, nil)
	})
}

// The page where a supplier fills in its prices. It never shows what
// others answered.
var pricePages = template.Must(template.New("prices").Funcs(template.FuncMap{"day": longDay}).Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>{{.Title}}</title>` + paperStyle + `</head>
<body><main><h1>{{.Title}}</h1>{{if .Closed}}<p>{{.Closed}}</p>{{else}}
<p>{{.Sender}} asks {{.Supplier}} for prices, until <b>{{day .AnswerBy}}</b>. Prices are for one, in {{.Currency}}, before tax.</p>{{if .Note}}<p class="pre">{{.Note}}</p>{{end}}
{{if .Error}}<p class="no" role="alert">{{.Error}}</p>{{end}}{{if .Done}}<p class="yes" role="status">{{.Done}}</p>{{end}}
<form method="post">{{range .Lines}}<label>{{.Name}}<small>Quantity: {{.Quantity}}. Leave it empty if you do not have it.</small><input name="price" inputmode="decimal" maxlength="12" value="{{.Price}}"></label>{{end}}
<label>Delivery Time in Days<input name="days" type="number" min="0" max="1000" value="{{.Days}}"></label><label>Prices Are Valid Until<input name="valid" type="date" value="{{.ValidUntil}}"></label><label>Note<small>Optional</small><textarea name="note" rows="3" maxlength="1000">{{.Reply}}</textarea></label>
<button type="submit">Send Prices</button></form><p><small>This link is yours alone. You can change your prices until {{day .AnswerBy}}.</small></p>{{end}}</main></body></html>`))

type priceView struct {
	Title, Closed, Sender, Supplier, AnswerBy, Currency, Note, Error, Done, Days, ValidUntil, Reply string
	Lines                                                                                           []pricedLine
}

type pricedLine struct {
	Name, Price string
	Quantity    int
}

func (m *Module) pricePage(w http.ResponseWriter, r *http.Request) {
	show := func(status int, v priceView) { showPrivate(w, status, func() { _ = pricePages.Execute(w, v) }) }
	most := readsPerMinute
	what := "prices"
	if r.Method == http.MethodPost {
		what, most = "prices send", 20
	}
	ctx, ok := m.private(r, what, most)
	if !ok {
		w.Header().Set("Retry-After", "60")
		show(429, priceView{Title: "Please Wait a Minute", Closed: slowDown})
		return
	}
	var request, answer string
	err := pgx.ErrNoRows
	if key := r.PathValue("key"); len(key) == 43 {
		err = m.DB.QueryRow(ctx, `SELECT request_id::text,id::text FROM business_price_answers WHERE link=$1`, digestOf(key)).Scan(&request, &answer)
	}
	var x PriceRequest
	if err == nil {
		x, err = m.priceRequest(ctx, m.DB, request, "")
	}
	if err != nil {
		if err != pgx.ErrNoRows {
			slog.ErrorContext(ctx, "Business: a price request's page failed", "error", err)
		}
		show(404, priceView{Title: "This Link Does Not Work", Closed: "Ask whoever sent it to you."})
		return
	}
	if x.State != "open" || x.AnswerBy < m.today() {
		show(410, priceView{Title: "Price Request " + x.Number, Closed: "This price request is closed. Thank you."})
		return
	}
	a := x.Answers[slices.IndexFunc(x.Answers, func(a PriceAnswer) bool { return a.id == answer })]
	in := PriceInput{SupplierID: a.SupplierID, Prices: a.Prices, Days: a.Days, ValidUntil: a.ValidUntil, Note: a.Note}
	status, problem, done := 200, "", ""
	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err = r.ParseForm(); err == nil {
			in.Prices, in.ValidUntil, in.Note, in.Days = r.PostForm["price"], r.PostForm.Get("valid"), r.PostForm.Get("note"), nil
			if s := strings.TrimSpace(r.PostForm.Get("days")); s != "" {
				n, e := strconv.Atoi(s)
				if e != nil {
					n = -1
				}
				in.Days = &n
			}
			err = in.check(x.Lines, m.today())
		} else {
			err = bad("That was too long, or could not be read")
		}
		if err == nil {
			err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
				now, err := m.priceRequest(ctx, tx, x.ID, `FOR UPDATE OF q`)
				if err != nil {
					return err
				}
				if now.State != "open" {
					return conflict("This price request was closed meanwhile")
				}
				if err = m.putPrices(ctx, tx, a.id, in, ""); err != nil {
					return err
				}
				return platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: a.Supplier + " (private link)", Action: "business.prices.answer", Resource: x.Number, Outcome: "success", Address: platform.ClientIP(r)})
			})
		}
		var no *refusal
		switch {
		case errors.As(err, &no):
			status, problem = no.status, no.message+"."
		case err != nil:
			slog.ErrorContext(ctx, "Business: prices were not kept", "error", err)
			status, problem = 500, "Something went wrong here. Try again in a minute."
		default:
			done = "Thank you. Your prices were sent."
			if a.AnsweredAt == nil {
				m.tellAll(ctx, []string{x.account}, Note{"business.prices", a.Supplier + " answered " + x.Number, "Compare the prices, then order.", "/#Business%20purchasing?view=prices"})
			}
		}
	}
	currency, err := m.currency(ctx, m.DB)
	if err != nil {
		show(500, priceView{Title: "Something Went Wrong", Closed: "Try again in a minute."})
		return
	}
	v := priceView{Title: "Price Request " + x.Number, Sender: m.sender(ctx), Supplier: a.Supplier, AnswerBy: x.AnswerBy, Currency: currency, Note: x.Note, Error: problem, Done: done, ValidUntil: in.ValidUntil, Reply: in.Note}
	if in.Days != nil {
		v.Days = strconv.Itoa(*in.Days)
	}
	for i, l := range x.Lines {
		p := pricedLine{l.Name, "", l.Quantity}
		if i < len(in.Prices) {
			p.Price = in.Prices[i]
		}
		v.Lines = append(v.Lines, p)
	}
	show(status, v)
}
