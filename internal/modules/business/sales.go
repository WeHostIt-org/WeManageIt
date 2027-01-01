package business

import (
	"context"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// What is sold: the service catalogue, and contracts, which say what a
// customer pays for and until when.

// SalesSettings are how quotes are made.
type SalesSettings struct {
	// Sender and SenderAddress stand on quotes and orders. Without a sender
	// it is the company's name from the people settings.
	Sender        string `json:"sender"`
	SenderAddress string `json:"senderAddress"`
	Series        Series `json:"series"`
	// TermsID is the policy whose text goes with every quote, or empty.
	TermsID string `json:"termsId"`
	// ValidDays is how long a quote can be accepted.
	ValidDays int `json:"validDays"`
	// MostDiscount is the discount in percent above which a quote needs
	// approval, and LeastMargin the margin below which it is pointed out.
	MostDiscount string `json:"mostDiscount"`
	LeastMargin  int    `json:"leastMargin"`
	// ApproverID is who approves, or empty for whoever the author reports to.
	ApproverID string `json:"approverId"`
	Currency   string `json:"currency"`
	// Terms are the policies to choose from.
	Terms    []Ref `json:"terms"`
	Revision int   `json:"revision"`
}

func (m *Module) salesSettings(ctx context.Context, q querier) (SalesSettings, error) {
	s := SalesSettings{ValidDays: 30, MostDiscount: "10.00", LeastMargin: 40}
	if err := readData(ctx, q, "business_sales_settings", &s, &s.Revision); err != nil {
		return s, err
	}
	var err error
	if s.Series, err = m.seriesOf(ctx, q, "quote"); err != nil {
		return s, err
	}
	if s.Currency, err = m.currency(ctx, q); err != nil {
		return s, err
	}
	rows, err := q.Query(ctx, `SELECT id::text,title||', Version '||version FROM business_policies WHERE tenant_id=$1 AND archived_at IS NULL ORDER BY lower(title),id`, owner(ctx))
	if err != nil {
		return s, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Ref])
	s.Terms = append([]Ref{}, list...)
	return s, err
}

func (m *Module) readSalesSettings(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.salesSettings(r.Context(), m.DB)
}

func (m *Module) saveSalesSettings(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[SalesSettings](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := tidyAll(tidy{"The sender", &in.Sender, 120}); err != nil {
		return nil, err
	}
	var err error
	if in.SenderAddress, err = block("The address", in.SenderAddress, 500); err != nil {
		return nil, err
	}
	if in.ValidDays < 1 || in.ValidDays > 365 {
		return nil, bad("A quote is valid for 1 to 365 days")
	}
	if in.MostDiscount, err = percent("The discount", in.MostDiscount); err != nil {
		return nil, err
	}
	if in.LeastMargin < 0 || in.LeastMargin > 100 {
		return nil, bad("The margin is 0 to 100 percent")
	}
	ctx := r.Context()
	var out SalesSettings
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		before, err := m.salesSettings(ctx, tx)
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
		if in.TermsID != "" && !slices.ContainsFunc(before.Terms, func(t Ref) bool { return t.ID == in.TermsID }) {
			return bad("Those terms are not among the policies")
		}
		if err = m.saveSeries(ctx, tx, "quote", in.Series); err != nil {
			return err
		}
		in.Terms = nil
		if err = writeData(ctx, tx, "business_sales_settings", who(r), in, in.Revision+1); err != nil {
			return err
		}
		if out, err = m.salesSettings(ctx, tx); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.quotes.settings", "Quotes", before, out)
	})
}

// percent reads 0 to 100 with at most two decimals.
func percent(label, s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		s = "0"
	}
	n, err := hundredths(label, s, 3)
	if err != nil || n > 10000 {
		return "", bad("%s is 0 to 100 percent", label)
	}
	return cents(n), nil
}

// ServiceInput is something you sell.
type ServiceInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Billed is month, year, hour or once.
	Billed string `json:"billed"`
	Price  string `json:"price"`
	// Cost is what it costs you, which only those who manage contracts see.
	Cost string `json:"cost"`
	// Servers says that each one covers a server.
	Servers  bool `json:"servers"`
	Revision int  `json:"revision"`
}

// Service is a service of the catalogue.
type Service struct {
	ID string `json:"id"`
	ServiceInput
	// Sold is how many are in contracts that run.
	Sold     string `json:"sold"`
	Archived bool   `json:"archived"`
}

// ServiceList is the catalogue.
type ServiceList struct {
	Services []Service `json:"services"`
	Currency string    `json:"currency"`
	// Costs says that the reader sees what services cost.
	Costs bool `json:"costs"`
}

func (m *Module) services(ctx context.Context, q querier, id string) ([]Service, error) {
	rows, err := q.Query(ctx, `WITH sold AS (SELECT l->>'serviceId' id,sum((l->>'quantity')::numeric) n FROM business_contracts c,jsonb_array_elements(c.lines) l WHERE c.tenant_id=$1 AND c.starts_on<=$3 AND (c.ends_on IS NULL OR c.ends_on>=$3) AND l->>'billed'<>'once' GROUP BY 1)
 SELECT s.id::text,s.name,s.description,s.billed,s.price::text,s.cost::text,s.servers,s.revision,COALESCE(sold.n,0)::numeric(12,2)::text,s.archived_at IS NOT NULL FROM business_services s LEFT JOIN sold ON sold.id=s.id::text
 WHERE s.tenant_id=$1 AND CASE WHEN $2='' THEN s.archived_at IS NULL ELSE s.id::text=$2 END ORDER BY lower(s.name),s.id`, owner(ctx), id, m.today())
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (s Service, err error) {
		return s, row.Scan(&s.ID, &s.Name, &s.Description, &s.Billed, &s.Price, &s.Cost, &s.Servers, &s.Revision, &s.Sold, &s.Archived)
	})
	if err == nil && id != "" && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	return append([]Service{}, list...), err
}

func (m *Module) listServices(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	out := ServiceList{Costs: m.may(r, ContractsManage)}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	out.Services, err = m.services(ctx, m.DB, "")
	for i := range out.Services {
		if !out.Costs {
			out.Services[i].Cost = ""
		}
	}
	return out, err
}

var billedText = []string{"month", "year", "hour", "once"}

func (s *ServiceInput) check() error {
	if err := tidyAll(tidy{"The name", &s.Name, 120}); err != nil {
		return err
	}
	if s.Name == "" {
		return bad("Give the service a name")
	}
	var err error
	if s.Description, err = block("The description", s.Description, 1000); err != nil {
		return err
	}
	if !slices.Contains(billedText, s.Billed) {
		return bad("billed is month, year, hour or once")
	}
	if _, err = amount("The price", &s.Price); err != nil {
		return err
	}
	_, err = amount("The cost", &s.Cost)
	return err
}

func (m *Module) saveService(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ServiceInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("service")
	var out Service
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		if id != "" {
			list, err := m.services(ctx, tx, id)
			if err != nil {
				return err
			}
			before = list[0]
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM business_services WHERE tenant_id=$1 AND archived_at IS NULL AND lower(name)=lower($2) AND id::text<>$3)`, owner(ctx), in.Name, id).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return conflict("There is already a service named %s", in.Name)
		}
		if id == "" {
			id = platform.ID()
			if _, err := tx.Exec(ctx, `INSERT INTO business_services(tenant_id,id,name,description,billed,price,cost,servers,created_by,updated_by) VALUES($1,$2::uuid,$3,$4,$5,$6::text::numeric,$7::text::numeric,$8,$9,$9)`, owner(ctx), id, in.Name, in.Description, in.Billed, in.Price, in.Cost, in.Servers, who(r)); err != nil {
				return err
			}
		} else {
			tag, err := tx.Exec(ctx, `UPDATE business_services SET name=$4,description=$5,billed=$6,price=$7::text::numeric,cost=$8::text::numeric,servers=$9,updated_by=$10,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2 AND revision=$3`, owner(ctx), id, in.Revision, in.Name, in.Description, in.Billed, in.Price, in.Cost, in.Servers, who(r))
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return errChanged
			}
		}
		list, err := m.services(ctx, tx, id)
		if err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.service.save", out.Name, before, out)
	})
}

// archiveService takes a service off the catalogue. Quotes and contracts
// have their own copy of what they sold.
func (m *Module) archiveService(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `UPDATE business_services SET archived_at=now(),updated_by=$3,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2 AND archived_at IS NULL RETURNING name`, owner(ctx), r.PathValue("service"), who(r)).Scan(&name); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.service.archive", name, nil, nil)
	})
}

// SoldLine is a service in a quote or a contract, as it was when it was
// added.
type SoldLine struct {
	// ServiceID is the service it came from, or empty.
	ServiceID string `json:"serviceId"`
	Name      string `json:"name"`
	// Billed is month, year, hour or once.
	Billed   string `json:"billed"`
	Quantity string `json:"quantity"`
	Price    string `json:"price"`
	// Cost is what one costs you, only for those who manage contracts.
	Cost    string `json:"cost"`
	Servers bool   `json:"servers"`
}

// Sums are what lines come to, before tax and after the discount. Work by
// the hour is billed as it is used, so it is in none of them.
type Sums struct {
	Month string `json:"month"`
	Year  string `json:"year"`
	Once  string `json:"once"`
	// MonthCost, YearCost and OnceCost are your cost, and Margin what is
	// left in percent. They are empty for those who may not see costs.
	MonthCost string `json:"monthCost"`
	YearCost  string `json:"yearCost"`
	OnceCost  string `json:"onceCost"`
	Margin    string `json:"margin"`
}

func checkLines(lines []SoldLine) error {
	if len(lines) > mostLines {
		return bad("At most %d services", mostLines)
	}
	for i := range lines {
		l := &lines[i]
		if err := tidyAll(tidy{"The name of a service", &l.Name, 120}); err != nil {
			return err
		}
		if l.Name == "" {
			return bad("Give every service a name")
		}
		if l.ServiceID != "" && !uuidText.MatchString(l.ServiceID) {
			return bad("A service was not found")
		}
		if !slices.Contains(billedText, l.Billed) {
			return bad("billed is month, year, hour or once")
		}
		n, err := hundredths("The quantity of "+l.Name, l.Quantity, 6)
		if err != nil {
			return err
		}
		l.Quantity = cents(n)
		if _, err = amount("The price of "+l.Name, &l.Price); err != nil {
			return err
		}
		if _, err = amount("The cost of "+l.Name, &l.Cost); err != nil {
			return err
		}
	}
	return nil
}

func sumUp(lines []SoldLine, discount string) Sums {
	price, cost := map[string]int64{}, map[string]int64{}
	for _, l := range lines {
		n := cash(l.Quantity)
		price[l.Billed] += times(cash(l.Price), n)
		cost[l.Billed] += times(cash(l.Cost), n)
	}
	d := cash(discount)
	left := func(k string) int64 { return price[k] - off(price[k], d) }
	s := Sums{Month: cents(left("month")), Year: cents(left("year")), Once: cents(left("once")), MonthCost: cents(cost["month"]), YearCost: cents(cost["year"]), OnceCost: cents(cost["once"])}
	// The margin is that of what repeats, or else of what is paid once.
	in, out := left("month")*12+left("year"), cost["month"]*12+cost["year"]
	if in == 0 {
		in, out = left("once"), cost["once"]
	}
	if in > 0 {
		s.Margin = cents(int64(math.Round(float64(in-out) / float64(in) * 10000)))
	}
	return s
}

// blind takes your costs away from those who may not see them.
func blind(lines []SoldLine, s *Sums) {
	for i := range lines {
		lines[i].Cost = ""
	}
	s.MonthCost, s.YearCost, s.OnceCost, s.Margin = "", "", "", ""
}

// ContractInput is what a customer pays for.
type ContractInput struct {
	CompanyID string `json:"companyId"`
	Name      string `json:"name"`
	StartsOn  string `json:"startsOn"`
	// EndsOn is its last day, or empty while it runs until someone ends it.
	EndsOn   string     `json:"endsOn"`
	Lines    []SoldLine `json:"lines"`
	Discount string     `json:"discount"`
	// Hours are included every month.
	Hours int `json:"hours"`
	// Uptime is what was promised in percent, such as 99.9, or empty.
	Uptime      string `json:"uptime"`
	ReplyUrgent string `json:"replyUrgent"`
	ReplyNormal string `json:"replyNormal"`
	// Covered are the company's assets it covers.
	Covered  []string `json:"covered"`
	Notes    string   `json:"notes"`
	Revision int      `json:"revision"`
}

// Contract is a contract and how it is going.
type Contract struct {
	ID string `json:"id"`
	ContractInput
	Company string `json:"company"`
	Sums    Sums   `json:"sums"`
	// Monthly is what it brings each month, a twelfth of yearly services
	// included.
	Monthly string `json:"monthly"`
	// State is starting, active, renewal (it ends within 60 days) or ended.
	State string `json:"state"`
	// UsedMinutes were logged for the company this month; nil when Work is
	// not here.
	UsedMinutes *int `json:"usedMinutes"`
	// Quote is the number of the quote it was made of, with its ID.
	QuoteID  string `json:"quoteId"`
	Quote    string `json:"quote"`
	RenewsID string `json:"renewsId"`
	// Paid are the servers that are paid for.
	Paid string `json:"paid"`
}

// ContractList are contracts, those that end first at the top.
type ContractList struct {
	Contracts []Contract `json:"contracts"`
	Currency  string     `json:"currency"`
}

// ContractPage is a contract with its files and measures.
type ContractPage struct {
	Contract
	Currency string `json:"currency"`
	Files    []File `json:"files"`
	// Measured is the uptime of 30 days in percent, or empty.
	Measured string `json:"measured"`
	// ReplyMet and ReplyMissed count first replies in 30 days.
	Met    int `json:"met"`
	Missed int `json:"missed"`
	// Next is the contract that follows it, or empty.
	Next string `json:"next"`
}

// renewalDays is how long before its end a contract is due for renewal.
const renewalDays = 60

func (m *Module) contracts(ctx context.Context, q querier, where string, args ...any) ([]Contract, error) {
	rows, err := q.Query(ctx, `SELECT c.id::text,c.company_id::text,o.name,c.name,c.starts_on::text,COALESCE(c.ends_on::text,''),c.lines,c.discount::text,c.hours,c.uptime,c.reply_urgent,c.reply_normal,c.covered::text[],c.notes,c.revision,
 CASE WHEN c.ends_on<$2::date THEN 'ended' WHEN c.starts_on>$2::date THEN 'starting' WHEN c.ends_on<$2::date+$3::int AND NOT EXISTS(SELECT 1 FROM business_contracts n WHERE n.renews_id=c.id) THEN 'renewal' ELSE 'active' END,COALESCE(c.quote_id::text,''),COALESCE(x.number,''),COALESCE(c.renews_id::text,'')
 FROM business_contracts c JOIN business_companies o ON o.id=c.company_id LEFT JOIN business_quotes x ON x.id=c.quote_id WHERE c.tenant_id=$1 `+where, append([]any{owner(ctx), m.today(), renewalDays}, args...)...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (c Contract, err error) {
		if err = row.Scan(&c.ID, &c.CompanyID, &c.Company, &c.Name, &c.StartsOn, &c.EndsOn, &c.Lines, &c.Discount, &c.Hours, &c.Uptime, &c.ReplyUrgent, &c.ReplyNormal, &c.Covered, &c.Notes, &c.Revision, &c.State, &c.QuoteID, &c.Quote, &c.RenewsID); err != nil {
			return c, err
		}
		c.Sums = sumUp(c.Lines, c.Discount)
		c.Monthly = cents(cash(c.Sums.Month) + (cash(c.Sums.Year)+6)/12)
		var paid int64
		for _, l := range c.Lines {
			if l.Servers {
				paid += cash(l.Quantity)
			}
		}
		c.Paid = cents(paid)
		return c, nil
	})
	return append([]Contract{}, list...), err
}

func (m *Module) contract(ctx context.Context, q querier, id string) (Contract, error) {
	list, err := m.contracts(ctx, q, `AND c.id::text=$4`, id)
	if err == nil && len(list) == 0 {
		err = &refusal{404, "Contract not found"}
	}
	if err != nil {
		return Contract{}, err
	}
	return list[0], nil
}

// usedHours fills in the time logged this month for the companies of contracts
// that include hours.
func (m *Module) usedHours(ctx context.Context, list []Contract) error {
	if m.Worked == nil {
		return nil
	}
	ids := []string{}
	for _, c := range list {
		if c.State == "active" || c.State == "renewal" {
			ids = append(ids, c.CompanyID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	n, err := m.Worked(ctx, ids, m.today()[:7]+"-01", m.today())
	if err != nil {
		return err
	}
	for i := range list {
		if slices.Contains(ids, list[i].CompanyID) && list[i].State != "ended" && list[i].State != "starting" {
			x := n[list[i].CompanyID]
			list[i].UsedMinutes = &x
		}
	}
	return nil
}

func (m *Module) listContracts(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, q := r.Context(), r.URL.Query()
	out := ContractList{}
	var err error
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Contracts, err = m.contracts(ctx, m.DB, `AND ($4='' OR c.company_id::text=$4) AND ($5 OR c.ends_on IS NULL OR c.ends_on>=$2::date) ORDER BY c.ends_on<$2::date,c.ends_on NULLS LAST,lower(o.name),c.id LIMIT 5000`, q.Get("company"), q.Get("ended") == "true" || q.Get("company") != ""); err != nil {
		return nil, err
	}
	if err = m.usedHours(ctx, out.Contracts); err != nil {
		return nil, err
	}
	if !m.may(r, ContractsManage) {
		for i := range out.Contracts {
			blind(out.Contracts[i].Lines, &out.Contracts[i].Sums)
		}
	}
	return out, nil
}

func (m *Module) readContract(_ http.ResponseWriter, r *http.Request) (any, error) {
	return m.contractPage(r, r.PathValue("contract"))
}

func (m *Module) contractPage(r *http.Request, id string) (any, error) {
	ctx := r.Context()
	c, err := m.contract(ctx, m.DB, id)
	if err != nil {
		return nil, err
	}
	one := []Contract{c}
	if err = m.usedHours(ctx, one); err != nil {
		return nil, err
	}
	out := ContractPage{Contract: one[0]}
	if out.Currency, err = m.currency(ctx, m.DB); err != nil {
		return nil, err
	}
	if out.Files, err = m.files(ctx, m.DB, "contract_id", c.ID); err != nil {
		return nil, err
	}
	if err = m.DB.QueryRow(ctx, `SELECT COALESCE((SELECT id::text FROM business_contracts WHERE tenant_id=$1 AND renews_id=$2 ORDER BY created_at DESC LIMIT 1),'')`, owner(ctx), c.ID).Scan(&out.Next); err != nil {
		return nil, err
	}
	if m.Signals != nil {
		all, err := m.Signals(ctx, []string{c.CompanyID})
		if err != nil {
			return nil, err
		}
		s := all[c.CompanyID]
		if s.Up+s.Down > 0 {
			out.Measured = cents(s.Up * 10000 / (s.Up + s.Down))
		}
		out.Met, out.Missed = s.Met, s.Missed
	}
	if !m.may(r, ContractsManage) {
		blind(out.Lines, &out.Sums)
	}
	return out, nil
}

func (c *ContractInput) check() error {
	if err := tidyAll(tidy{"The name", &c.Name, 120}, tidy{"The first reply", &c.ReplyUrgent, 60}, tidy{"The first reply", &c.ReplyNormal, 60}, tidy{"The uptime", &c.Uptime, 8}); err != nil {
		return err
	}
	if c.Name == "" {
		return bad("Give the contract a name")
	}
	if c.StartsOn == "" {
		return bad("Choose its first day")
	}
	if err := checkDay("The first day", c.StartsOn); err != nil {
		return err
	}
	if err := checkDay("The last day", c.EndsOn); err != nil {
		return err
	}
	if c.EndsOn != "" && c.EndsOn < c.StartsOn {
		return bad("The last day is before the first")
	}
	if c.Hours < 0 || c.Hours > 10_000 {
		return bad("The hours included are 0 to 10,000 a month")
	}
	whole, part, _ := strings.Cut(c.Uptime, ".")
	if c.Uptime != "" && (len(whole) == 0 || len(whole) > 3 || len(part) > 3 || strings.Trim(whole+part, "0123456789") != "" || len(whole) == 3 && (whole != "100" || strings.Trim(part, "0") != "")) {
		return bad("The uptime promised is a percentage such as 99.9")
	}
	if len(c.Covered) > 5000 {
		return bad("A contract covers at most 5,000 servers")
	}
	for _, id := range c.Covered {
		if !uuidText.MatchString(id) {
			return bad("A server was not found")
		}
	}
	if c.Covered == nil {
		c.Covered = []string{}
	}
	if c.Lines == nil {
		c.Lines = []SoldLine{}
	}
	var err error
	if c.Discount, err = percent("The discount", c.Discount); err != nil {
		return err
	}
	if c.Notes, err = block("The notes", c.Notes, 10_000); err != nil {
		return err
	}
	return checkLines(c.Lines)
}

func (m *Module) saveContract(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[ContractInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	ctx, id := r.Context(), r.PathValue("contract")
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var before any
		company, err := companyByID(ctx, tx, in.CompanyID)
		if err != nil {
			return err
		}
		if id != "" {
			old, err := m.contract(ctx, tx, id)
			if err != nil {
				return err
			}
			if old.Revision != in.Revision {
				return errChanged
			}
			if old.CompanyID != company.ID {
				return conflict("A contract stays with its company")
			}
			before = old
		}
		// Only assets that are linked to the company can be covered.
		if len(in.Covered) > 0 {
			var n int
			if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_links WHERE tenant_id=$1 AND company_id=$2 AND asset_id=ANY($3::uuid[])`, owner(ctx), company.ID, in.Covered).Scan(&n); err != nil {
				return err
			}
			slices.Sort(in.Covered)
			if in.Covered = slices.Compact(in.Covered); n != len(in.Covered) {
				return bad("Only servers that are linked to %s can be covered", company.Name)
			}
		}
		if before == nil {
			id, err = m.newContract(ctx, tx, who(r), in, "", "")
		} else {
			tag, e := tx.Exec(ctx, `UPDATE business_contracts SET name=$4,starts_on=$5::date,reminded_at=CASE WHEN ends_on IS DISTINCT FROM NULLIF($6,'')::date THEN NULL ELSE reminded_at END,ends_on=NULLIF($6,'')::date,lines=$7,discount=$8::text::numeric,hours=$9,uptime=$10,reply_urgent=$11,reply_normal=$12,covered=$13::uuid[],notes=$14,updated_by=$15,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id::text=$2 AND revision=$3`,
				owner(ctx), id, in.Revision, in.Name, in.StartsOn, in.EndsOn, in.Lines, in.Discount, in.Hours, in.Uptime, in.ReplyUrgent, in.ReplyNormal, in.Covered, in.Notes, who(r))
			if err = e; err == nil && tag.RowsAffected() == 0 {
				err = errChanged
			}
		}
		if err != nil {
			return err
		}
		out, err := m.contract(ctx, tx, id)
		if err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.contract.save", company.Name+"/"+out.Name, before, out)
	})
	if err != nil {
		return nil, err
	}
	return m.contractPage(r, id)
}

// newContract stores a checked contract.
func (m *Module) newContract(ctx context.Context, tx pgx.Tx, by string, in ContractInput, quote, renews string) (string, error) {
	id := platform.ID()
	_, err := tx.Exec(ctx, `INSERT INTO business_contracts(tenant_id,id,company_id,name,starts_on,ends_on,lines,discount,hours,uptime,reply_urgent,reply_normal,covered,notes,quote_id,renews_id,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5::date,NULLIF($6,'')::date,$7,$8::text::numeric,$9,$10,$11,$12,$13::uuid[],$14,NULLIF($15,'')::uuid,NULLIF($16,'')::uuid,$17,$17)`, owner(ctx), id, in.CompanyID, in.Name, in.StartsOn, in.EndsOn, in.Lines, in.Discount, in.Hours, in.Uptime, in.ReplyUrgent, in.ReplyNormal, in.Covered, in.Notes, quote, renews, by)
	return id, err
}

// deleteContract removes one that was added by mistake. One that a
// customer accepted is ended instead.
func (m *Module) deleteContract(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := m.contract(ctx, tx, r.PathValue("contract"))
		if err != nil {
			return err
		}
		if c.QuoteID != "" {
			return conflict("%s accepted this contract, so it stays. Set its last day instead", c.Company)
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_contracts WHERE tenant_id=$1 AND id=$2`, owner(ctx), c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.contract.delete", c.Company+"/"+c.Name, c, nil)
	})
}

// remindRenewals tells whoever looks after a customer, once, that a
// contract ends soon.
func (m *Module) remindRenewals(ctx context.Context) error {
	list, err := m.contracts(ctx, m.DB, `AND c.reminded_at IS NULL AND c.ends_on>=$2::date AND c.ends_on<$2::date+$3::int AND c.starts_on<=$2::date AND NOT EXISTS(SELECT 1 FROM business_contracts n WHERE n.renews_id=c.id) LIMIT 200`)
	if err != nil {
		return err
	}
	for _, c := range list {
		tag, err := m.DB.Exec(ctx, `UPDATE business_contracts SET reminded_at=$3 WHERE tenant_id=$1 AND id=$2 AND reminded_at IS NULL`, owner(ctx), c.ID, m.now())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		note := Note{"business.contract", "The contract of " + c.Company + " ends on " + longDay(c.EndsOn), c.Name + ". Quote the renewal before then.", "/#Business%20contracts?contract=" + c.ID}
		var account string
		if err = m.DB.QueryRow(ctx, `SELECT COALESCE(p.user_id,'') FROM business_companies o LEFT JOIN business_people p ON p.id=o.owner_id AND (p.left_on IS NULL OR p.left_on>=$3::date) WHERE o.tenant_id=$1 AND o.id=$2`, owner(ctx), c.CompanyID, m.today()).Scan(&account); err != nil {
			return err
		}
		if account != "" {
			m.tellAll(ctx, []string{account}, note)
			continue
		}
		m.tellHolders(ctx, ContractsManage, "", note)
	}
	return nil
}

func dayAfter(day string, months, days int) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return addMonths(t, months).AddDate(0, 0, days).Format(time.DateOnly)
}

// addMonths stays in the month: a month after January 31 is February 28.
func addMonths(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), last)-1)
}
