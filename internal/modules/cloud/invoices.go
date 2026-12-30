package cloud

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// A provider's invoice, imported to compare with what WeManageIt estimated
// that month: a CSV file with its columns named, or read from the provider
// where its API has invoices. It changes nothing else: the Cost page's own
// sources stay what budgets count.

const maxInvoiceLines = 20000

// InvoiceView is an imported invoice.
type InvoiceView struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerId"`
	Connection string `json:"connection"`
	Month      string `json:"month"`
	Name       string `json:"name"`
	Source     string `json:"source"`
	Currency   string `json:"currency"`
	Total      string `json:"total"`
	// Estimate is what WeManageIt counted for the connection that month.
	Estimate string `json:"estimate"`
	// Partial says the count began in the middle of the month.
	Partial    bool        `json:"partial"`
	Lines      int         `json:"lines"`
	Matched    int         `json:"matched"`
	ImportedBy string      `json:"importedBy"`
	ImportedAt time.Time   `json:"importedAt"`
	Items      []BillLine  `json:"items,omitempty"`
	Missing    []BillExtra `json:"missing,omitempty"`
}

// BillLine is one line of an invoice, with the server it names.
type BillLine struct {
	Product     string `json:"product"`
	Description string `json:"description"`
	ExternalID  string `json:"externalId"`
	Amount      string `json:"amount"`
	ServerID    string `json:"serverId"`
	ServerName  string `json:"serverName"`
	Estimate    string `json:"estimate"`
}

// BillExtra is a server WeManageIt counted that no line names.
type BillExtra struct {
	ServerID   string `json:"serverId"`
	ServerName string `json:"serverName"`
	Estimate   string `json:"estimate"`
}

// billLine is one line as read.
type billLine struct {
	product, description, external string
	amount                         int64
}

// InvoiceInput imports an invoice: from CSV, or, with it empty, from the
// provider's API. Preview answers the columns and the first lines only.
type InvoiceInput struct {
	Connection string            `json:"connection"`
	Month      string            `json:"month"`
	Name       string            `json:"name"`
	CSV        string            `json:"csv"`
	Columns    map[string]string `json:"columns"`
	Preview    bool              `json:"preview"`
}

// InvoicePreview helps to choose the columns.
type InvoicePreview struct {
	Header  []string          `json:"header"`
	Sample  [][]string        `json:"sample"`
	Columns map[string]string `json:"columns"`
	Lines   int               `json:"lines"`
}

// guesses are the header words each column is known by, best first.
var guesses = map[string][]string{
	"amount":      {"amount", "total price", "net amount", "total net", "total", "net", "price", "usd", "eur", "cost"},
	"externalId":  {"resource uuid", "resource id", "server id", "id"},
	"description": {"description", "name", "resource", "label", "text"},
	"product":     {"product", "type", "category", "service"},
}

func readCSV(text string) (header []string, rows [][]string, err error) {
	text = strings.TrimPrefix(text, "\ufeff")
	first, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	if strings.Count(first, ";") > strings.Count(first, ",") {
		r.Comma = ';'
	} else if strings.Count(first, "\t") > strings.Count(first, ",") {
		r.Comma = '\t'
	}
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	all, err := r.ReadAll()
	if err != nil || len(all) < 2 {
		return nil, nil, errors.New("The file is not a CSV with a header and at least one line")
	}
	if len(all)-1 > maxInvoiceLines {
		return nil, nil, fmt.Errorf("The file has more than %d lines", maxInvoiceLines)
	}
	for _, h := range all[0] {
		header = append(header, clip(strings.TrimSpace(h), 100))
	}
	return header, all[1:], nil
}

func guessColumns(header []string) map[string]string {
	plain := strings.NewReplacer("_", " ", "-", " ")
	out := map[string]string{}
	for column, words := range guesses {
		for _, w := range words {
			for _, h := range header {
				if strings.EqualFold(plain.Replace(h), w) && out[column] == "" {
					out[column] = h
				}
			}
		}
	}
	return out
}

var amountSign = regexp.MustCompile(`^[^\d.,-]*(-?)[^\d.,-]*([\d.,'\s]*\d)[^\d]*$`)

// billAmount reads an amount as bills write it: 1,234.56, 1.234,56, $5 or
// 5,00 EUR.
func billAmount(s string) (int64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "\u00a0", " ")
	x := amountSign.FindStringSubmatch(s)
	if x == nil {
		return 0, errors.New("not an amount")
	}
	n := strings.NewReplacer(" ", "", "'", "").Replace(x[2])
	dot, comma := strings.LastIndex(n, "."), strings.LastIndex(n, ",")
	switch {
	case comma > dot && (dot >= 0 || len(n)-comma-1 != 3):
		// The comma is the decimal sign.
		n = strings.Replace(strings.ReplaceAll(n, ".", ""), ",", ".", 1)
	default:
		n = strings.ReplaceAll(n, ",", "")
	}
	return parseMicros(x[1] + n)
}

func billLines(header []string, rows [][]string, columns map[string]string) ([]billLine, error) {
	at := map[string]int{}
	for column, name := range columns {
		if _, ok := guesses[column]; !ok {
			return nil, errors.New("The columns are amount, description, product and externalId")
		}
		if name == "" {
			continue
		}
		found := -1
		for i, h := range header {
			if h == name {
				found = i
			}
		}
		if found < 0 {
			return nil, errors.New("The file has no column " + clip(name, 60))
		}
		at[column] = found
	}
	if _, ok := at["amount"]; !ok {
		return nil, errors.New("Choose the column with the amount")
	}
	cell := func(row []string, column string) string {
		if i, ok := at[column]; ok && i < len(row) {
			return clip(strings.TrimSpace(row[i]), 300)
		}
		return ""
	}
	out := []billLine{}
	for i, row := range rows {
		raw := cell(row, "amount")
		if raw == "" {
			continue
		}
		v, err := billAmount(raw)
		if err != nil {
			return nil, fmt.Errorf("Line %d: %q is not an amount", i+2, clip(raw, 40))
		}
		out = append(out, billLine{product: cell(row, "product"), description: cell(row, "description"), external: cell(row, "externalId"), amount: v})
	}
	if len(out) == 0 {
		return nil, errors.New("No line of the file has an amount")
	}
	return out, nil
}

// biller is a provider whose API has invoices.
type biller interface {
	Invoice(ctx context.Context, month string) (name string, lines []billLine, err error)
}

// Invoice reads a month's invoice from DigitalOcean.
func (d *digitalocean) Invoice(ctx context.Context, month string) (string, []billLine, error) {
	id := ""
	if err := d.each(ctx, "/customers/my/invoices", func(raw json.RawMessage) (doLinks, error) {
		var res struct {
			doLinks
			Invoices []struct {
				ID     string `json:"invoice_uuid"`
				Period string `json:"invoice_period"`
			} `json:"invoices"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return doLinks{}, errors.New("The provider's answer is not an invoice list")
		}
		for _, x := range res.Invoices {
			if x.Period == month {
				id = x.ID
			}
		}
		return res.doLinks, nil
	}); err != nil {
		return "", nil, err
	}
	if id == "" {
		return "", nil, errors.New("DigitalOcean has no invoice for " + month + " yet; it is made at the start of the next month")
	}
	var lines []billLine
	err := d.each(ctx, "/customers/my/invoices/"+url.PathEscape(id), func(raw json.RawMessage) (doLinks, error) {
		var res struct {
			doLinks
			Items []struct {
				Product     string `json:"product"`
				ID          string `json:"resource_id"`
				UUID        string `json:"resource_uuid"`
				Description string `json:"description"`
				Amount      string `json:"amount"`
			} `json:"invoice_items"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return doLinks{}, errors.New("The provider's answer is not an invoice")
		}
		for _, x := range res.Items {
			v, err := billAmount(x.Amount)
			if err != nil {
				return doLinks{}, errors.New("The invoice has an amount that is not a number")
			}
			ext := clip(x.ID, 200)
			if ext == "" {
				ext = clip(x.UUID, 200)
			}
			lines = append(lines, billLine{product: clip(x.Product, 300), description: clip(x.Description, 300), external: ext, amount: v})
		}
		return res.doLinks, nil
	})
	if len(lines) > maxInvoiceLines {
		return "", nil, fmt.Errorf("The invoice has more than %d lines", maxInvoiceLines)
	}
	return "Invoice " + clip(id, 60), lines, err
}

func (m *Module) importInvoice(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
	var in InvoiceInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	c, err := m.connection(ctx, in.Connection)
	if err != nil {
		platform.Error(w, 404, "There is no such provider connection")
		return
	}
	month, ok := monthOf(in.Month, m.now())
	if !ok || in.Month == "" || month.After(m.now()) {
		platform.Error(w, 400, "Choose the month the invoice is for")
		return
	}
	var lines []billLine
	name, source := clip(in.Name, 120), "csv"
	if in.CSV != "" {
		header, rows, err := readCSV(in.CSV)
		if err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if len(in.Columns) == 0 {
			in.Columns = guessColumns(header)
		}
		if in.Preview {
			p := InvoicePreview{Header: header, Sample: [][]string{}, Columns: in.Columns, Lines: len(rows)}
			for _, row := range rows[:min(5, len(rows))] {
				for i := range row {
					row[i] = clip(row[i], 200)
				}
				p.Sample = append(p.Sample, row)
			}
			platform.JSON(w, 200, p)
			return
		}
		if lines, err = billLines(header, rows, in.Columns); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	} else {
		source = "api"
		p, _, err := m.provider(ctx, c.ID)
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		b, ok := p.(biller)
		if !ok {
			platform.Error(w, 400, "This provider's API has no invoices; import the CSV from its console")
			return
		}
		var n string
		if n, lines, err = b.Invoice(ctx, month.Format("2006-01")); err != nil {
			platform.Error(w, 502, clip(err.Error(), 300))
			return
		}
		name = firstNonEmpty(name, n)
	}
	id, err := m.storeInvoice(ctx, c, month, firstNonEmpty(name, "Invoice "+month.Format("2006-01")), source, u.Username, lines)
	if err != nil {
		platform.Error(w, 500, "Could not save the invoice")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.invoice.import", id, "success", nil, map[string]any{"connection": c.Name, "month": month.Format("2006-01"), "source": source, "lines": len(lines)})
	m.published(ctx)
	out, _ := m.invoice(ctx, id)
	platform.JSON(w, 201, out)
}

// storeInvoice matches each line to a server and replaces the month's
// earlier import. A line names a server by the provider's ID, or by its
// name as a whole word when only one server of that month has it.
func (m *Module) storeInvoice(ctx context.Context, c Connection, month time.Time, name, source, by string, lines []billLine) (string, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.external_id,lower(s.name),COALESCE((SELECT sum(amount) FROM cloud_cost_days d WHERE d.item_id=s.id AND d.day>=$2::date AND d.day<$3::date),0)::bigint
 FROM cloud_servers s WHERE s.provider_id::text=$1 AND s.external_id<>'' AND COALESCE(s.provider_created,s.created_at)<$3 AND (s.gone_at IS NULL OR s.gone_at>=$2)`, c.ID, month, month.AddDate(0, 1, 0))
	if err != nil {
		return "", err
	}
	type known struct {
		id       string
		estimate int64
	}
	byID, byName := map[string]known{}, map[string]known{}
	twice := map[string]bool{}
	for rows.Next() {
		var id, ext, n string
		var estimate int64
		if err := rows.Scan(&id, &ext, &n, &estimate); err != nil {
			rows.Close()
			return "", err
		}
		byID[ext] = known{id, estimate}
		if _, ok := byName[n]; ok {
			twice[n] = true
		}
		byName[n] = known{id, estimate}
	}
	rows.Close()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM cloud_invoices WHERE provider_id::text=$1 AND month=$2::date`, c.ID, month); err != nil {
		return "", err
	}
	var estimate int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(sum(amount),0)::bigint FROM cloud_cost_days WHERE provider_id::text=$1 AND day>=$2::date AND day<$3::date`, c.ID, month, month.AddDate(0, 1, 0)).Scan(&estimate); err != nil {
		return "", err
	}
	id := platform.ID()
	var total int64
	for _, l := range lines {
		total += l.amount
	}
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_invoices(id,provider_id,month,name,source,currency,total,estimate,lines,imported_by,imported_at) VALUES($1::uuid,$2::uuid,$3::date,$4,$5,$6,$7,$8,$9,$10,$11)`,
		id, c.ID, month, name, source, c.Currency, total, estimate, len(lines), by, m.now().UTC()); err != nil {
		return "", err
	}
	matched, said := 0, map[string]bool{}
	for i, l := range lines {
		k, ok := byID[l.external]
		if !ok {
			for _, w := range strings.FieldsFunc(strings.ToLower(l.description), func(r rune) bool { return strings.ContainsRune(" \t,;:()[]\"'/|", r) }) {
				if x, hit := byName[w]; hit && !twice[w] {
					k, ok = x, true
					break
				}
			}
		}
		if ok {
			matched++
			if said[k.id] {
				// The estimate is shown once, on the server's first line.
				k.estimate = 0
			}
			said[k.id] = true
		}
		if _, err = tx.Exec(ctx, `INSERT INTO cloud_invoice_lines(invoice_id,line,product,description,external_id,amount,server_id,estimate) VALUES($1::uuid,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8)`,
			id, i+1, l.product, l.description, l.external, l.amount, k.id, k.estimate); err != nil {
			return "", err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE cloud_invoices SET matched=$2 WHERE id::text=$1`, id, matched); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

const invoiceSelect = `SELECT i.id::text,i.provider_id::text,p.name,to_char(i.month,'YYYY-MM'),i.name,i.source,i.currency,i.total,i.estimate,
 COALESCE((SELECT min(day) FROM cloud_cost_days d WHERE d.provider_id=i.provider_id)>i.month,true),i.lines,i.matched,i.imported_by,i.imported_at FROM cloud_invoices i JOIN cloud_providers p ON p.id=i.provider_id`

func scanInvoice(row interface{ Scan(...any) error }) (InvoiceView, error) {
	var x InvoiceView
	var total, estimate int64
	err := row.Scan(&x.ID, &x.ProviderID, &x.Connection, &x.Month, &x.Name, &x.Source, &x.Currency, &total, &estimate, &x.Partial, &x.Lines, &x.Matched, &x.ImportedBy, &x.ImportedAt)
	x.Total, x.Estimate = formatMicros(total), formatMicros(estimate)
	return x, err
}

func (m *Module) invoice(ctx context.Context, id string) (InvoiceView, error) {
	x, err := scanInvoice(m.DB.QueryRow(ctx, invoiceSelect+` WHERE i.id::text=$1`, id))
	if err != nil {
		return x, err
	}
	x.Items, x.Missing = []BillLine{}, []BillExtra{}
	rows, err := m.DB.Query(ctx, `SELECT l.product,l.description,l.external_id,l.amount,COALESCE(s.id::text,''),COALESCE(s.name,''),l.estimate FROM cloud_invoice_lines l LEFT JOIN cloud_servers s ON s.id=l.server_id WHERE l.invoice_id::text=$1 ORDER BY abs(l.amount) DESC,l.line LIMIT 2000`, id)
	if err != nil {
		return x, err
	}
	for rows.Next() {
		var l BillLine
		var amount, estimate int64
		if err := rows.Scan(&l.Product, &l.Description, &l.ExternalID, &amount, &l.ServerID, &l.ServerName, &estimate); err != nil {
			rows.Close()
			return x, err
		}
		l.Amount = formatMicros(amount)
		if l.ServerID != "" && estimate > 0 {
			l.Estimate = formatMicros(estimate)
		}
		x.Items = append(x.Items, l)
	}
	rows.Close()
	rows, err = m.DB.Query(ctx, `SELECT s.id::text,s.name,sum(d.amount)::bigint FROM cloud_cost_days d JOIN cloud_servers s ON s.id=d.item_id JOIN cloud_invoices i ON i.provider_id=d.provider_id
 WHERE i.id::text=$1 AND d.kind='server' AND d.day>=i.month AND d.day<i.month+interval '1 month' AND NOT EXISTS(SELECT 1 FROM cloud_invoice_lines l WHERE l.invoice_id=i.id AND l.server_id=s.id) GROUP BY s.id,s.name ORDER BY 3 DESC LIMIT 500`, id)
	if err != nil {
		return x, err
	}
	defer rows.Close()
	for rows.Next() {
		var e BillExtra
		var estimate int64
		if err := rows.Scan(&e.ServerID, &e.ServerName, &estimate); err != nil {
			return x, err
		}
		e.Estimate = formatMicros(estimate)
		x.Missing = append(x.Missing, e)
	}
	return x, rows.Err()
}

func (m *Module) listInvoices(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), invoiceSelect+` ORDER BY i.month DESC,lower(p.name) LIMIT 500`)
	if err != nil {
		platform.Error(w, 500, "Could not read the invoices")
		return
	}
	defer rows.Close()
	out := []InvoiceView{}
	for rows.Next() {
		x, err := scanInvoice(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read the invoices")
			return
		}
		out = append(out, x)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getInvoice(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	x, err := m.invoice(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "There is no such invoice")
		return
	}
	platform.JSON(w, 200, x)
}

func (m *Module) removeInvoice(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var name string
	if m.DB.QueryRow(r.Context(), `DELETE FROM cloud_invoices WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name) != nil {
		platform.Error(w, 404, "There is no such invoice")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "cloud.invoice.remove", r.PathValue("id"), "success", nil, map[string]string{"name": name})
	m.published(r.Context())
	w.WriteHeader(204)
}
