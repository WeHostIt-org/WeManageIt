package business

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Rights for what is sold and what is bought. Each Manage right includes
// its Read right.
const (
	ContractsRead    = "business.contracts.read"
	ContractsManage  = "business.contracts.manage"
	PurchasingRead   = "business.purchasing.read"
	PurchasingManage = "business.purchasing.manage"
)

// Amounts are exact: cents in whole numbers, and hundredths for quantities.
// A price has at most 9 digits before the point and a quantity 6, so that a
// line, and the sum of all lines, fits.
const mostLines = 100

const moneySchema = `
CREATE TABLE IF NOT EXISTS business_sales_settings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), data jsonb NOT NULL DEFAULT '{}', revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_spending_settings(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), data jsonb NOT NULL DEFAULT '{}', revision integer NOT NULL DEFAULT 1, updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_series(
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(), kind text NOT NULL CHECK(kind IN ('quote','order','prices')), prefix text NOT NULL, next integer NOT NULL DEFAULT 1 CHECK(next>0));
CREATE TABLE IF NOT EXISTS business_services(
 id uuid PRIMARY KEY, name text NOT NULL, description text NOT NULL DEFAULT '', billed text NOT NULL CHECK(billed IN ('month','year','hour','once')), price numeric(11,2) NOT NULL DEFAULT 0 CHECK(price>=0), cost numeric(11,2) NOT NULL DEFAULT 0 CHECK(cost>=0),
 servers boolean NOT NULL DEFAULT false, archived_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_contracts(
 id uuid PRIMARY KEY, company_id uuid NOT NULL REFERENCES business_companies(id), name text NOT NULL, starts_on date NOT NULL, ends_on date, lines jsonb NOT NULL DEFAULT '[]', discount numeric(5,2) NOT NULL DEFAULT 0,
 hours integer NOT NULL DEFAULT 0, uptime text NOT NULL DEFAULT '', reply_urgent text NOT NULL DEFAULT '', reply_normal text NOT NULL DEFAULT '', covered uuid[] NOT NULL DEFAULT '{}', notes text NOT NULL DEFAULT '',
 quote_id uuid, renews_id uuid REFERENCES business_contracts(id) ON DELETE SET NULL, reminded_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now(), CHECK(ends_on IS NULL OR ends_on>=starts_on));
CREATE TABLE IF NOT EXISTS business_quotes(
 id uuid PRIMARY KEY, number text, company_id uuid NOT NULL REFERENCES business_companies(id), contact_id uuid REFERENCES business_contacts(id) ON DELETE SET NULL, deal_id uuid REFERENCES business_deals(id) ON DELETE SET NULL,
 renews_id uuid REFERENCES business_contracts(id) ON DELETE SET NULL, corrects_id uuid REFERENCES business_quotes(id) ON DELETE SET NULL, name text NOT NULL, intro text NOT NULL DEFAULT '', lines jsonb NOT NULL DEFAULT '[]', discount numeric(5,2) NOT NULL DEFAULT 0,
 starts_on date, months integer NOT NULL DEFAULT 12, hours integer NOT NULL DEFAULT 0, valid_until date,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN ('draft','asked','approved','sent','accepted','declined','withdrawn','replaced')),
 author_account text NOT NULL DEFAULT '', approver text NOT NULL DEFAULT '', approved_by text NOT NULL DEFAULT '', approved_at timestamptz, approval_note text NOT NULL DEFAULT '',
 paper jsonb, digest text NOT NULL DEFAULT '', link text UNIQUE, sent_at timestamptz, sent_by text NOT NULL DEFAULT '', sent_to text NOT NULL DEFAULT '', opened_at timestamptz,
 closed_at timestamptz, answered_by text NOT NULL DEFAULT '', answered_from text NOT NULL DEFAULT '', order_number text NOT NULL DEFAULT '', answer_note text NOT NULL DEFAULT '', revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_quote_talk(
 id uuid PRIMARY KEY, quote_id uuid NOT NULL REFERENCES business_quotes(id) ON DELETE CASCADE, ours boolean NOT NULL, name text NOT NULL, body text NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_parts(
 id uuid PRIMARY KEY, name text NOT NULL, place text NOT NULL DEFAULT '', count integer NOT NULL DEFAULT 0 CHECK(count>=0), keep integer NOT NULL DEFAULT 0 CHECK(keep>=0), price numeric(11,2) NOT NULL DEFAULT 0 CHECK(price>=0),
 supplier_id uuid REFERENCES business_companies(id) ON DELETE SET NULL, archived_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_orders(
 id uuid PRIMARY KEY, number text, supplier_id uuid REFERENCES business_companies(id), why text NOT NULL, lines jsonb NOT NULL DEFAULT '[]', total numeric(14,2) NOT NULL DEFAULT 0,
 state text NOT NULL CHECK(state IN ('asked','approved','declined','ordered','received','cancelled')), person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, by_account text NOT NULL, by_name text NOT NULL,
 approver text NOT NULL DEFAULT '', decided_by text NOT NULL DEFAULT '', decided_at timestamptz, answer text NOT NULL DEFAULT '', ordered_on date, expected_on date, received_on date, revision integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_part_log(
 id uuid PRIMARY KEY, part_id uuid NOT NULL REFERENCES business_parts(id) ON DELETE CASCADE, what text NOT NULL CHECK(what IN ('added','received','used','counted')), change integer NOT NULL, price numeric(11,2) NOT NULL DEFAULT 0,
 asset_id uuid, asset text NOT NULL DEFAULT '', company_id uuid REFERENCES business_companies(id) ON DELETE SET NULL, order_id uuid REFERENCES business_orders(id) ON DELETE SET NULL, note text NOT NULL DEFAULT '', by_name text NOT NULL, at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_bills(
 id uuid PRIMARY KEY, supplier_id uuid NOT NULL REFERENCES business_companies(id), order_id uuid REFERENCES business_orders(id), number text NOT NULL, amount numeric(11,2) NOT NULL, tax numeric(11,2) NOT NULL DEFAULT 0, billed_on date NOT NULL, pay_by date,
 state text NOT NULL DEFAULT 'new' CHECK(state IN ('new','approved','rejected','aside')), reason text NOT NULL DEFAULT '', decided_by text NOT NULL DEFAULT '', decided_at timestamptz, revision integer NOT NULL DEFAULT 1,
 created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_by text NOT NULL DEFAULT '', updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_price_requests(
 id uuid PRIMARY KEY, number text NOT NULL, lines jsonb NOT NULL, note text NOT NULL DEFAULT '', answer_by date NOT NULL, state text NOT NULL DEFAULT 'open' CHECK(state IN ('open','ordered','closed')), order_id uuid REFERENCES business_orders(id) ON DELETE SET NULL,
 by_account text NOT NULL DEFAULT '', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_price_answers(
 id uuid PRIMARY KEY, request_id uuid NOT NULL REFERENCES business_price_requests(id) ON DELETE CASCADE, supplier_id uuid NOT NULL REFERENCES business_companies(id) ON DELETE CASCADE, email text NOT NULL DEFAULT '', link text UNIQUE,
 prices jsonb NOT NULL DEFAULT '[]', days integer, valid_until date, note text NOT NULL DEFAULT '', answered_at timestamptz, answered_by text NOT NULL DEFAULT '', UNIQUE(request_id,supplier_id));
CREATE TABLE IF NOT EXISTS business_expenses(
 id uuid PRIMARY KEY, person_id uuid REFERENCES business_people(id) ON DELETE SET NULL, by_name text NOT NULL, category text NOT NULL, about text NOT NULL, amount numeric(11,2) NOT NULL CHECK(amount>0), spent_on date NOT NULL, people integer NOT NULL DEFAULT 1 CHECK(people BETWEEN 1 AND 1000),
 company_id uuid REFERENCES business_companies(id) ON DELETE SET NULL, over numeric(11,2) NOT NULL DEFAULT 0, state text NOT NULL DEFAULT 'asked' CHECK(state IN ('asked','approved','declined','paid')),
 decided_by text NOT NULL DEFAULT '', decided_for text NOT NULL DEFAULT '', decided_at timestamptz, answer text NOT NULL DEFAULT '', paid_on date, revision integer NOT NULL DEFAULT 1, created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS business_files(
 id uuid PRIMARY KEY, contract_id uuid REFERENCES business_contracts(id) ON DELETE CASCADE, bill_id uuid REFERENCES business_bills(id) ON DELETE CASCADE, expense_id uuid REFERENCES business_expenses(id) ON DELETE CASCADE,
 name text NOT NULL, file_type text NOT NULL, size integer NOT NULL, digest text NOT NULL, body bytea NOT NULL, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(), CHECK(num_nonnulls(contract_id,bill_id,expense_id)=1));
`

const moneyIndexes = `
CREATE UNIQUE INDEX IF NOT EXISTS business_sales_settings_one ON business_sales_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_spending_settings_one ON business_spending_settings(tenant_id);
CREATE UNIQUE INDEX IF NOT EXISTS business_series_kind ON business_series(tenant_id,kind);
CREATE UNIQUE INDEX IF NOT EXISTS business_services_name ON business_services(tenant_id,lower(name)) WHERE archived_at IS NULL;
CREATE INDEX IF NOT EXISTS business_contracts_company ON business_contracts(company_id);
CREATE INDEX IF NOT EXISTS business_contracts_ends ON business_contracts(tenant_id,ends_on);
CREATE UNIQUE INDEX IF NOT EXISTS business_quotes_number ON business_quotes(tenant_id,number) WHERE number IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_quotes_company ON business_quotes(company_id);
CREATE INDEX IF NOT EXISTS business_quotes_at ON business_quotes(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_quote_talk_quote ON business_quote_talk(quote_id,at);
CREATE UNIQUE INDEX IF NOT EXISTS business_parts_name ON business_parts(tenant_id,lower(name),lower(place)) WHERE archived_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS business_orders_number ON business_orders(tenant_id,number) WHERE number IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_orders_at ON business_orders(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_orders_supplier ON business_orders(supplier_id);
CREATE INDEX IF NOT EXISTS business_part_log_part ON business_part_log(part_id,at DESC);
CREATE INDEX IF NOT EXISTS business_bills_supplier ON business_bills(supplier_id,lower(number));
CREATE INDEX IF NOT EXISTS business_bills_at ON business_bills(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_price_requests_at ON business_price_requests(tenant_id,created_at DESC);
CREATE INDEX IF NOT EXISTS business_expenses_person ON business_expenses(person_id,spent_on DESC);
CREATE INDEX IF NOT EXISTS business_expenses_state ON business_expenses(tenant_id,state);
CREATE INDEX IF NOT EXISTS business_files_contract ON business_files(contract_id) WHERE contract_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_files_bill ON business_files(bill_id) WHERE bill_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS business_files_expense ON business_files(expense_id) WHERE expense_id IS NOT NULL;
`

// hundredths reads a number with at most two decimals and so many digits
// before the point.
func hundredths(label, s string, digits int) (int64, error) {
	s = strings.TrimSpace(s)
	whole, part, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > digits || len(part) > 2 || strings.HasSuffix(s, ".") || strings.Trim(whole+part, "0123456789") != "" {
		return 0, bad("%s is a number such as 1250 or 1250.50, with at most %d digits before the point", label, digits)
	}
	n, err := strconv.ParseInt(whole+part+strings.Repeat("0", 2-len(part)), 10, 64)
	return n, err
}

func amount(label string, s *string) (int64, error) {
	if strings.TrimSpace(*s) == "" {
		*s = "0"
	}
	n, err := hundredths(label, *s, 9)
	if err == nil {
		*s = cents(n)
	}
	return n, err
}

// cents writes an amount, such as 1250.50.
func cents(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	return fmt.Sprintf("%s%d.%02d", sign, n/100, n%100)
}

// known reads an amount that was checked when it was saved.
func cash(s string) int64 {
	n, _ := hundredths("", s, 14)
	return n
}

// money writes an amount for people, with its currency.
func money(currency string, n int64) string {
	s := cents(n)
	whole, part, _ := strings.Cut(strings.TrimPrefix(s, "-"), ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if n < 0 {
		whole = "-" + whole
	}
	return currency + " " + whole + "." + part
}

// times is a price for a quantity in hundredths, to the nearest cent.
func times(price, quantity int64) int64 { return (price*quantity + 50) / 100 }

// off is what a discount in hundredths of a percent takes from an amount.
func off(n, discount int64) int64 { return (n/10000)*discount + (n%10000*discount+5000)/10000 }

func (m *Module) currency(ctx context.Context, q querier) (string, error) {
	s, err := settings(ctx, q)
	return s.Currency, err
}

// Series is how documents of a kind are numbered.
type Series struct {
	Prefix string `json:"prefix"`
	// Next is the number the next one gets. It can be raised, never lowered.
	Next int `json:"next"`
}

var seriesPrefix = map[string]string{"quote": "Q-", "order": "PO-", "prices": "PR-"}

func (m *Module) seriesOf(ctx context.Context, q querier, kind string) (Series, error) {
	s := Series{seriesPrefix[kind], 1}
	err := q.QueryRow(ctx, `SELECT prefix,next FROM business_series WHERE tenant_id=$1 AND kind=$2`, owner(ctx), kind).Scan(&s.Prefix, &s.Next)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return s, err
}

// saveSeries takes a new beginning. Numbers never go back, so none is given
// twice.
func (m *Module) saveSeries(ctx context.Context, tx pgx.Tx, kind string, in Series) error {
	if err := tidyAll(tidy{"What numbers begin with", &in.Prefix, 12}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO business_series(tenant_id,kind,prefix) VALUES($1,$2,$3) ON CONFLICT(tenant_id,kind) DO NOTHING`, owner(ctx), kind, seriesPrefix[kind]); err != nil {
		return err
	}
	var before Series
	if err := tx.QueryRow(ctx, `SELECT prefix,next FROM business_series WHERE tenant_id=$1 AND kind=$2 FOR UPDATE`, owner(ctx), kind).Scan(&before.Prefix, &before.Next); err != nil {
		return err
	}
	if in.Next < before.Next || in.Next > 99_999_999 {
		return bad("The next number is %d or higher, so that none is given twice", before.Next)
	}
	_, err := tx.Exec(ctx, `UPDATE business_series SET prefix=$3,next=$4 WHERE tenant_id=$1 AND kind=$2`, owner(ctx), kind, in.Prefix, in.Next)
	return err
}

// giveNumber takes the next number. It is given together with what gets it:
// when that fails, the number is not used up, so there are no gaps.
func (m *Module) giveNumber(ctx context.Context, tx pgx.Tx, kind string) (string, error) {
	var prefix string
	var n int
	err := tx.QueryRow(ctx, `INSERT INTO business_series AS s(tenant_id,kind,prefix,next) VALUES($1,$2,$3,2) ON CONFLICT(tenant_id,kind) DO UPDATE SET next=s.next+1 RETURNING prefix,next-1`, owner(ctx), kind, seriesPrefix[kind]).Scan(&prefix, &n)
	return prefix + strconv.Itoa(n), err
}

// approvers are the accounts that something goes to for approval, and their
// name: the person the rules name, else the nearest manager who works here
// or their stand-in, else everyone who holds right. Without anyone else it
// needs no approval.
func (m *Module) approvers(ctx context.Context, q querier, named string, asker *Person, account, right string) ([]string, string, error) {
	if p, err := m.namedApprover(ctx, q, named, account); err != nil || p != nil {
		if err != nil {
			return nil, "", err
		}
		return []string{p.UserID}, p.Name, nil
	}
	if asker != nil {
		return m.asksFor(ctx, q, *asker, right)
	}
	list, err := m.holders(ctx, right)
	if err != nil {
		return nil, "", err
	}
	if list = slices.DeleteFunc(list, func(a string) bool { return a == account }); len(list) == 0 {
		return nil, "", nil
	}
	return list, wholeTeam[right], nil
}

// namedApprover is whom the rules name, when they still work here and did
// not ask themselves.
func (m *Module) namedApprover(ctx context.Context, q querier, named, account string) (*Person, error) {
	if named == "" {
		return nil, nil
	}
	p, err := m.personByID(ctx, q, named)
	var no *refusal
	if errors.As(err, &no) {
		return nil, nil
	}
	if err != nil || p.UserID == "" || p.UserID == account || p.State != "working" && p.State != "leaving" {
		return nil, err
	}
	return &p, nil
}

// wholeTeam names everyone who holds a right.
var wholeTeam = map[string]string{PeopleManage: "HR", ContractsManage: "Whoever Manages Contracts", PurchasingManage: "Whoever Manages Purchasing", MoneyManage: "Whoever Manages Money"}

// approves says whether the reader may answer what someone else asked for,
// and in whose place.
func (m *Module) approves(ctx context.Context, q querier, r *http.Request, named, person, account, right string) (bool, string, error) {
	u := platform.CurrentUser(r)
	if u.ID == account {
		return false, "", nil
	}
	if p, err := m.namedApprover(ctx, q, named, account); err != nil || p != nil {
		return err == nil && (p.UserID == u.ID || m.may(r, right)), "", err
	}
	if person != "" {
		return m.answersFor(ctx, q, r, person, right)
	}
	return m.may(r, right), "", nil
}

func (m *Module) tellAll(ctx context.Context, accounts []string, n Note) {
	if m.Tell == nil {
		return
	}
	for _, a := range accounts {
		_ = m.Tell(context.WithoutCancel(ctx), a, n)
	}
}

// FileInput adds a file to a contract, a bill or an expense.
type FileInput struct {
	Name string `json:"name"`
	File []byte `json:"file"`
}

// File is a file without what is in it.
type File struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	Size   int       `json:"size"`
	Digest string    `json:"digest"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

// Files are the files of one record.
type Files struct {
	Files []File `json:"files"`
}

const filePurpose = "business.file"

func (f *FileInput) check() (string, error) {
	if err := tidyAll(tidy{"The name of the file", &f.Name, 200}); err != nil {
		return "", err
	}
	if len(f.File) == 0 {
		return "", bad("Choose a file")
	}
	if len(f.File) > mostDocument {
		return "", bad("A file is at most 10 MB")
	}
	f.Name = path.Base(strings.ReplaceAll(f.Name, `\`, "/"))
	kind := fileTypes[strings.ToLower(path.Ext(f.Name))]
	if kind == "" {
		return "", bad("A file is a PDF, a picture, text, or a Word, Excel or OpenDocument file")
	}
	return kind, nil
}

// putFile keeps a file with a record; column is contract_id, bill_id or
// expense_id.
func (m *Module) putFile(ctx context.Context, tx pgx.Tx, column, record, by string, in FileInput) error {
	kind, err := in.check()
	if err != nil {
		return err
	}
	if m.Vault == nil {
		return fmt.Errorf("business: no vault")
	}
	var n int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_files WHERE tenant_id=$1 AND `+column+`::text=$2`, owner(ctx), record).Scan(&n); err != nil {
		return err
	}
	if n >= 50 {
		return conflict("It has 50 files already")
	}
	id, sum := platform.ID(), sha256.Sum256(in.File)
	_, err = tx.Exec(ctx, `INSERT INTO business_files(tenant_id,id,`+column+`,name,file_type,size,digest,body,created_by) VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9)`,
		owner(ctx), id, record, in.Name, kind, len(in.File), hex.EncodeToString(sum[:]), []byte(m.Vault.SealBytesFor(filePurpose, id, in.File)), by)
	return err
}

func (m *Module) files(ctx context.Context, q querier, column, record string) ([]File, error) {
	rows, err := q.Query(ctx, `SELECT id::text,name,file_type,size,digest,created_by,created_at FROM business_files WHERE tenant_id=$1 AND `+column+`::text=$2 ORDER BY created_at,id`, owner(ctx), record)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[File])
	return append([]File{}, list...), err
}

// fileRecord finds a file with what it belongs to, when the reader may see
// it.
func (m *Module) fileRecord(ctx context.Context, q querier, r *http.Request, id string, change bool) (f File, column, record string, err error) {
	if !uuidText.MatchString(id) {
		return f, "", "", pgx.ErrNoRows
	}
	var contract, bill, expense string
	if err = q.QueryRow(ctx, `SELECT id::text,name,file_type,size,digest,created_by,created_at,COALESCE(contract_id::text,''),COALESCE(bill_id::text,''),COALESCE(expense_id::text,'') FROM business_files WHERE tenant_id=$1 AND id=$2`, owner(ctx), id).
		Scan(&f.ID, &f.Name, &f.Type, &f.Size, &f.Digest, &f.By, &f.At, &contract, &bill, &expense); err != nil {
		return f, "", "", err
	}
	read, manage := ContractsRead, ContractsManage
	switch column, record = "contract_id", contract; {
	case bill != "":
		column, record, read, manage = "bill_id", bill, PurchasingRead, PurchasingManage
	case expense != "":
		column, record = "expense_id", expense
		var x Expense
		if x, err = m.expenseFor(ctx, q, r, expense); err != nil {
			return f, "", "", err
		}
		if change && (!x.Mine || x.State != "asked" && x.State != "declined") {
			err = conflict("Only the person who sent it can change it, and not after it was approved")
		}
		return f, column, record, err
	}
	if change {
		read = manage
	}
	if !m.may(r, read) {
		return f, "", "", pgx.ErrNoRows
	}
	return f, column, record, nil
}

func (m *Module) sendRecordFile(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	f, _, _, err := m.fileRecord(ctx, m.DB, r, r.PathValue("file"), false)
	if err != nil {
		return nil, err
	}
	var sealed []byte
	if err = m.DB.QueryRow(ctx, `SELECT body FROM business_files WHERE tenant_id=$1 AND id=$2`, owner(ctx), f.ID).Scan(&sealed); err != nil {
		return nil, err
	}
	b, err := m.Vault.OpenBytesFor(filePurpose, f.ID, string(sealed))
	if err != nil {
		return nil, err
	}
	return sendFile(w, plainName(f.Name), f.Type, b)
}

func (m *Module) deleteRecordFile(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		f, _, _, err := m.fileRecord(ctx, tx, r, r.PathValue("file"), true)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM business_files WHERE tenant_id=$1 AND id=$2`, owner(ctx), f.ID); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.file.delete", f.Name, f, nil)
	})
}

// addRecordFile answers for one kind of record.
func (m *Module) addRecordFile(column, value string, there func(context.Context, pgx.Tx, *http.Request, string) (string, error)) handler {
	return func(w http.ResponseWriter, r *http.Request) (any, error) {
		var in FileInput
		if !platform.DecodeLimit(w, r, &in, mostDocument*4/3+64<<10) {
			return answered{}, nil
		}
		ctx, id := r.Context(), r.PathValue(value)
		var out Files
		return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			name, err := there(ctx, tx, r, id)
			if err != nil {
				return err
			}
			if err = m.putFile(ctx, tx, column, id, who(r), in); err != nil {
				return err
			}
			if out.Files, err = m.files(ctx, tx, column, id); err != nil {
				return err
			}
			return audit(ctx, tx, r, "business.file.add", name, nil, map[string]string{"file": in.Name})
		})
	}
}

// readData and writeData keep the settings of a table with one row.
func readData(ctx context.Context, q querier, table string, to any, revision *int) error {
	var raw []byte
	err := q.QueryRow(ctx, `SELECT data,revision FROM `+table+` WHERE tenant_id=$1`, owner(ctx)).Scan(&raw, revision)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	rev := *revision
	err = json.Unmarshal(raw, to)
	*revision = rev
	return err
}

func writeData(ctx context.Context, tx pgx.Tx, table, by string, v any, revision int) error {
	tag, err := tx.Exec(ctx, `INSERT INTO `+table+` AS s(tenant_id,data,revision,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(tenant_id) DO UPDATE SET data=excluded.data,revision=excluded.revision,updated_by=excluded.updated_by,updated_at=now() WHERE s.revision=$3-1`, owner(ctx), v, revision, by)
	if err == nil && tag.RowsAffected() == 0 {
		err = errChanged
	}
	return err
}
