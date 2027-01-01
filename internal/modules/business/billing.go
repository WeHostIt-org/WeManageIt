package business

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/netguard"
)

// Billing is what a company's quotes and invoices need.
type Billing struct {
	// LegalName is the name on invoices, when it is another one.
	LegalName  string      `json:"legalName"`
	TaxNumbers []TaxNumber `json:"taxNumbers"`
	// Exempt says it pays no tax, with why and the last day of its
	// certificate.
	Exempt       bool   `json:"exempt"`
	ExemptReason string `json:"exemptReason"`
	ExemptUntil  string `json:"exemptUntil"`
	// Terms are the days it has to pay an invoice; 0 is at once.
	Terms int `json:"terms"`
	// OrderNumber says that every invoice needs one.
	OrderNumber bool `json:"orderNumber"`
	// Email is where invoices go.
	Email string `json:"email"`
	// Tax is one of the taxes in Accounting, or empty for the usual one.
	Tax string `json:"tax"`
	// NoReminders keeps reminders about late invoices from going out by
	// themselves.
	NoReminders bool `json:"noReminders"`
}

// TaxNumber is a company's number at one tax office.
type TaxNumber struct {
	// Scheme is ca-gst, ca-qst, gb-vat, us-ein, other, or eu- with the
	// country's letters at VIES, such as eu-de.
	Scheme string `json:"scheme"`
	Number string `json:"number"`
	// CheckedAt is when the EU was asked about it, and Registered what it
	// said. A number that is changed loses both.
	CheckedAt  *time.Time `json:"checkedAt"`
	Registered bool       `json:"registered"`
}

const usualTerms = 30

func usualBilling() *Billing { return &Billing{TaxNumbers: []TaxNumber{}, Terms: usualTerms} }

func (b *Billing) copy() *Billing {
	if b == nil {
		return usualBilling()
	}
	c := *b
	c.TaxNumbers = append([]TaxNumber{}, b.TaxNumbers...)
	return &c
}

// euNumbers are how VAT numbers are written, without the country's letters,
// for every country VIES answers for.
var euNumbers = map[string]*regexp.Regexp{}

func init() {
	for country, form := range map[string]string{
		"at": `U\d{8}`, "be": `[01]\d{9}`, "bg": `\d{9,10}`, "cy": `\d{8}[A-Z]`, "cz": `\d{8,10}`, "de": `\d{9}`, "dk": `\d{8}`, "ee": `\d{9}`, "el": `\d{9}`,
		"es": `[0-9A-Z]\d{7}[0-9A-Z]`, "fi": `\d{8}`, "fr": `[0-9A-HJ-NP-Z]{2}\d{9}`, "hr": `\d{11}`, "hu": `\d{8}`, "ie": `(\d{7}[A-Z]{1,2}|\d[A-Z+*]\d{5}[A-Z])`, "it": `\d{11}`,
		"lt": `(\d{9}|\d{12})`, "lu": `\d{8}`, "lv": `\d{11}`, "mt": `\d{8}`, "nl": `[0-9A-Z+*]{10}\d{2}`, "pl": `\d{10}`, "pt": `\d{9}`, "ro": `\d{2,10}`, "se": `\d{10}01`,
		"si": `\d{8}`, "sk": `\d{10}`, "xi": `(\d{9}|\d{12}|GD\d{3}|HA\d{3})`,
	} {
		euNumbers[country] = regexp.MustCompile(`^` + form + `$`)
	}
}

var (
	gstForm = regexp.MustCompile(`^\d{9}RT\d{4}$`)
	qstForm = regexp.MustCompile(`^\d{10}TQ\d{4}$`)
	gbForm  = regexp.MustCompile(`^(\d{9}|\d{12})$`)
	einForm = regexp.MustCompile(`^\d{9}$`)
)

// luhn is the check digit of a Canadian business number.
func luhn(digits string) bool {
	sum := 0
	for i := range digits {
		n := int(digits[len(digits)-1-i] - '0')
		if i%2 == 1 {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}

// ukVAT checks the last two digits of a British VAT number: the old way,
// and the one for numbers given out since 2010.
func ukVAT(s string) bool {
	sum := int(s[7]-'0')*10 + int(s[8]-'0')
	for i := range 7 {
		sum += int(s[i]-'0') * (8 - i)
	}
	return sum%97 == 0 || (sum+55)%97 == 0
}

// written makes a tax number the one way, and refuses one that cannot be
// right.
func (n *TaxNumber) written() error {
	n.Scheme = strings.ToLower(strings.TrimSpace(n.Scheme))
	if n.Scheme == "other" {
		var err error
		if n.Number, err = line("A tax number", n.Number, 60); err == nil && n.Number == "" {
			err = bad("Write the tax number")
		}
		return err
	}
	s := strings.NewReplacer(" ", "", ".", "", "-", "", "/", "").Replace(strings.ToUpper(strings.TrimSpace(n.Number)))
	ok, like := false, ""
	switch n.Scheme {
	case "ca-gst":
		ok, like = gstForm.MatchString(s) && luhn(s[:9]), "Canadian GST/HST number, such as 123456782 RT0001"
	case "ca-qst":
		ok, like = qstForm.MatchString(s), "Quebec QST number, such as 1234567890 TQ0001"
	case "gb-vat":
		s = strings.TrimPrefix(s, "GB")
		ok, like = gbForm.MatchString(s) && ukVAT(s), "British VAT number, such as GB 980 7806 84"
	case "us-ein":
		if ok, like = einForm.MatchString(s), "American EIN, such as 12-3456789"; ok {
			s = s[:2] + "-" + s[2:]
		}
	default:
		country, eu := strings.CutPrefix(n.Scheme, "eu-")
		form := euNumbers[country]
		if !eu || form == nil {
			return bad("%s is not a kind of tax number", n.Scheme)
		}
		s = strings.TrimPrefix(s, strings.ToUpper(country))
		ok, like = form.MatchString(s), "VAT number of "+strings.ToUpper(country)
	}
	if !ok {
		return bad("%s is not a %s. Check it for a typo", strings.TrimSpace(n.Number), like)
	}
	n.Number = s
	return nil
}

func (b *Billing) check() error {
	if err := tidyAll(tidy{"The legal name", &b.LegalName, 200}, tidy{"The reason", &b.ExemptReason, 300}, tidy{"The certificate's last day", &b.ExemptUntil, 20}, tidy{"The email address", &b.Email, 254}, tidy{"The tax", &b.Tax, 60}); err != nil {
		return err
	}
	if err := checkEmail(b.Email); err != nil {
		return err
	}
	if err := checkDay("The certificate's last day", b.ExemptUntil); err != nil {
		return err
	}
	if !b.Exempt {
		b.ExemptReason, b.ExemptUntil = "", ""
	} else if b.ExemptReason == "" {
		return bad("Write why it pays no tax")
	}
	if b.Terms < 0 || b.Terms > 365 {
		return bad("Payment terms are 0 to 365 days")
	}
	if len(b.TaxNumbers) > 20 {
		return bad("A company has at most 20 tax numbers")
	}
	if b.TaxNumbers == nil {
		b.TaxNumbers = []TaxNumber{}
	}
	seen := map[string]bool{}
	for i := range b.TaxNumbers {
		n := &b.TaxNumbers[i]
		if err := n.written(); err != nil {
			return err
		}
		if id := n.Scheme + " " + n.Number; n.Scheme != "other" && seen[n.Scheme] || seen[id] {
			return bad("A company has one tax number of a kind")
		} else {
			seen[n.Scheme], seen[id] = true, true
		}
	}
	return nil
}

// keepChecks carries over what the EU said about numbers that stay, and
// nothing a caller says it said.
func (b *Billing) keepChecks(was *Billing) {
	for i := range b.TaxNumbers {
		n := &b.TaxNumbers[i]
		n.CheckedAt, n.Registered = nil, false
		if was != nil {
			for _, o := range was.TaxNumbers {
				if o.Scheme == n.Scheme && o.Number == n.Number {
					n.CheckedAt, n.Registered = o.CheckedAt, o.Registered
				}
			}
		}
	}
}

// TaxCheckInput names the company's tax number to ask about.
type TaxCheckInput struct {
	Scheme string `json:"scheme"`
}

// viesURL is the EU's own service, which needs no key.
const viesURL = "https://ec.europa.eu/taxation_customs/vies/rest-api/check-vat-number"

// checkTax asks the EU whether a company's VAT number is registered. Only
// the number is sent.
func (m *Module) checkTax(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[TaxCheckInput](w, r)
	if !ok {
		return answered{}, nil
	}
	ctx := r.Context()
	c, err := companyByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	country, eu := strings.CutPrefix(in.Scheme, "eu-")
	i := slices.IndexFunc(c.Billing.TaxNumbers, func(n TaxNumber) bool { return n.Scheme == in.Scheme })
	if !eu || i < 0 {
		return nil, bad("The company has no such EU VAT number")
	}
	number := c.Billing.TaxNumbers[i].Number
	valid, err := m.askEU(ctx, strings.ToUpper(country), number)
	if err != nil {
		return nil, err
	}
	var out Company
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		now, err := companyByID(ctx, tx, c.ID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(now.Billing.TaxNumbers, func(n TaxNumber) bool { return n.Scheme == in.Scheme && n.Number == number })
		if i < 0 {
			return errChanged
		}
		at := m.now().UTC().Truncate(time.Second)
		now.Billing.TaxNumbers[i].CheckedAt, now.Billing.TaxNumbers[i].Registered = &at, valid
		tag, err := tx.Exec(ctx, `UPDATE business_companies SET billing=$4,updated_by=$5,updated_at=now(),revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND revision=$3`, owner(ctx), c.ID, now.Revision, now.Billing, who(r))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
		}
		if out, err = companyByID(ctx, tx, c.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.company.tax_check", c.Name, nil, map[string]any{"scheme": in.Scheme, "registered": valid})
	})
	return out, err
}

func (m *Module) askEU(ctx context.Context, country, number string) (bool, error) {
	address, client := m.TaxURL, m.TaxClient
	if address == "" {
		address = viesURL
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{DialContext: netguard.GuardedDialer(false, 10*time.Second).DialContext, TLSHandshakeTimeout: 10 * time.Second},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		defer client.CloseIdleConnections()
	}
	silent := &refusal{503, "The EU's service does not answer for " + country + " right now. Try again later"}
	body, _ := json.Marshal(map[string]string{"countryCode": country, "vatNumber": number})
	req, err := http.NewRequestWithContext(ctx, "POST", address, bytes.NewReader(body))
	if err != nil {
		return false, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		slog.WarnContext(ctx, "Business: the EU's VAT service could not be reached", "error", err)
		return false, silent
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var said struct {
		Valid     *bool  `json:"valid"`
		UserError string `json:"userError"`
	}
	if err != nil || res.StatusCode != 200 || json.Unmarshal(raw, &said) != nil || said.Valid == nil {
		slog.WarnContext(ctx, "Business: the EU's VAT service gave no answer", "status", res.StatusCode)
		return false, silent
	}
	// A country whose own office is down also says that a number is not
	// valid, with why.
	if !*said.Valid && said.UserError != "" && said.UserError != "INVALID" && said.UserError != "INVALID_INPUT" && said.UserError != "VALID" {
		return false, silent
	}
	return *said.Valid, nil
}

// exemptDays is how long before a certificate ends its company's owner
// hears of it.
const exemptDays = 30

// remindExempt tells whoever looks after a company that its tax
// certificate ends soon, once for each last day.
func (m *Module) remindExempt(ctx context.Context) error {
	if m.Tell == nil {
		return nil
	}
	const until = `COALESCE(c.billing->>'exemptUntil','')`
	if _, err := m.DB.Exec(ctx, `DELETE FROM business_states s USING business_companies c WHERE s.tenant_id=$1 AND c.id=s.company_id AND s.state LIKE 'exempt:%' AND s.state<>'exempt:'||`+until, owner(ctx)); err != nil {
		return err
	}
	last := m.now().UTC().AddDate(0, 0, exemptDays).Format(time.DateOnly)
	rows, err := m.DB.Query(ctx, `WITH due AS (INSERT INTO business_states(tenant_id,company_id,state) SELECT $1,c.id,'exempt:'||`+until+` FROM business_companies c JOIN business_people p ON p.id=c.owner_id AND p.user_id IS NOT NULL
 WHERE c.tenant_id=$1 AND c.archived_at IS NULL AND `+until+`<>'' AND `+until+`<=$2 ON CONFLICT DO NOTHING RETURNING company_id)
 SELECT c.id::text,c.name,`+until+`,p.user_id FROM due JOIN business_companies c ON c.id=due.company_id JOIN business_people p ON p.id=c.owner_id`, owner(ctx), last)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x [4]string, err error) {
		return x, row.Scan(&x[0], &x[1], &x[2], &x[3])
	})
	for _, x := range list {
		ends := "ends on "
		if x[2] < m.today() {
			ends = "ended on "
		}
		err = errors.Join(err, m.Tell(ctx, x[3], Note{Type: "business.exempt", Title: "A Tax Certificate Ends Soon: " + x[1], Body: "The certificate that says " + x[1] + " pays no tax " + ends + x[2] + ". Ask for a new one.", Link: "#Business%20companies?company=" + x[0]}))
	}
	return err
}

// taxText is tax numbers as one cell of a file, and readTax reads it again.
func taxText(list []TaxNumber) string {
	out := []string{}
	for _, n := range list {
		out = append(out, n.Scheme+" "+n.Number)
	}
	return strings.Join(out, "; ")
}

func readTax(s string) []TaxNumber {
	out := []TaxNumber{}
	for _, x := range strings.Split(s, ";") {
		if scheme, number, _ := strings.Cut(strings.TrimSpace(x), " "); scheme != "" {
			out = append(out, TaxNumber{Scheme: scheme, Number: number})
		}
	}
	return out
}

// takeBilling reads billing details from a row of a file.
func (c cells) takeBilling(was *Billing) (*Billing, error) {
	b := was.copy()
	c.over(&b.LegalName, "legal name")
	c.over(&b.Email, "invoice email")
	if s := strings.TrimSpace(c["tax numbers"]); s != "" {
		b.TaxNumbers = readTax(s)
	}
	if s := strings.TrimSpace(c["payment terms"]); s != "" {
		n, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(key(s), "days")))
		if err != nil {
			return nil, bad("Payment terms are a number of days, such as 30")
		}
		b.Terms = n
	}
	return b, nil
}
