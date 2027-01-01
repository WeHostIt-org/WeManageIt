package business

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Letters are documents that are written from a template, such as a
// contract or a proof of employment. Fields in double braces are filled in.

// LetterInput is a template.
type LetterInput struct {
	Name string `json:"name"`
	Body string `json:"body"`
}

// Letter is a template that was saved.
type Letter struct {
	ID string `json:"id"`
	LetterInput
	Used int `json:"used"`
}

// Letters are the templates, and the fields they can use.
type Letters struct {
	Letters []Letter `json:"letters"`
	Fields  []string `json:"fields"`
}

// LetterText is a letter as it would be, before it is a document.
type LetterText struct {
	Name string `json:"name"`
	Body string `json:"body"`
	// Empty are fields nothing is known for.
	Empty []string `json:"empty"`
}

// LetterWrite makes a document of a letter.
type LetterWrite struct {
	// LetterID is the template it came from, or empty.
	LetterID string `json:"letterId"`
	Name     string `json:"name"`
	Body     string `json:"body"`
	Visible  bool   `json:"visible"`
	Signing  bool   `json:"signing"`
}

var letterFields = []string{"name", "role", "team", "manager", "location", "first day", "last day", "today", "company", "pay"}

var braces = regexp.MustCompile(`\{\{\s*([a-zA-Z ]+?)\s*\}\}`)

func (m *Module) letters(ctx context.Context, q querier, id string) ([]Letter, error) {
	rows, err := q.Query(ctx, `SELECT id::text,name,body,used FROM business_letters WHERE tenant_id=$1 AND ($2='' OR id::text=$2) ORDER BY lower(name),id`, owner(ctx), id)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (l Letter, err error) {
		return l, row.Scan(&l.ID, &l.Name, &l.Body, &l.Used)
	})
	if err == nil && id != "" && len(list) == 0 {
		err = pgx.ErrNoRows
	}
	return append([]Letter{}, list...), err
}

func (m *Module) listLetters(_ http.ResponseWriter, r *http.Request) (any, error) {
	list, err := m.letters(r.Context(), m.DB, "")
	return Letters{list, letterFields}, err
}

func (l *LetterInput) check() (err error) {
	if err = tidyAll(tidy{"The name", &l.Name, 160}); err != nil {
		return err
	}
	if l.Body, err = block("The text", l.Body, 50000); err != nil {
		return err
	}
	if l.Name == "" || l.Body == "" {
		return bad("Give the letter a name and a text")
	}
	return nil
}

func (m *Module) saveLetter(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LetterInput](w, r)
	if !ok {
		return answered{}, nil
	}
	if err := in.check(); err != nil {
		return nil, err
	}
	for _, f := range braces.FindAllStringSubmatch(in.Body, -1) {
		known := false
		for _, x := range letterFields {
			known = known || strings.EqualFold(x, f[1])
		}
		if !known {
			return nil, bad("{{%s}} is not a field. There are: %s", f[1], strings.Join(letterFields, ", "))
		}
	}
	ctx, id := r.Context(), r.PathValue("letter")
	var out Letter
	return &out, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		sql := `UPDATE business_letters SET name=$3,body=$4,updated_by=$5,updated_at=now() WHERE tenant_id=$1 AND id::text=$2`
		if id == "" {
			id, sql = platform.ID(), `INSERT INTO business_letters(tenant_id,id,name,body,updated_by) VALUES($1,$2::uuid,$3,$4,$5)`
		}
		if _, err := tx.Exec(ctx, sql, owner(ctx), id, in.Name, in.Body, who(r)); err != nil {
			return err
		}
		list, err := m.letters(ctx, tx, id)
		if err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.letter.save", out.Name, nil, out)
	})
}

func (m *Module) deleteLetter(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `DELETE FROM business_letters WHERE tenant_id=$1 AND id::text=$2 RETURNING name`, owner(ctx), r.PathValue("letter")).Scan(&name); err != nil {
			return err
		}
		return audit(ctx, tx, r, "business.letter.delete", name, nil, nil)
	})
}

func longDay(s string) string {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return ""
	}
	return t.Format("January 2, 2006")
}

func (m *Module) previewLetter(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	list, err := m.letters(ctx, m.DB, r.PathValue("letter"))
	if err != nil {
		return nil, err
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	know := map[string]string{"name": p.Name, "role": p.Title, "team": p.Team, "manager": p.Manager, "location": p.Location, "first day": longDay(p.StartedOn), "last day": longDay(p.LeftOn), "today": longDay(m.today()), "company": s.Company}
	if strings.Contains(strings.ToLower(list[0].Body), "pay") {
		if know["pay"], err = m.payNow(r, p); err != nil {
			return nil, err
		}
	}
	out := LetterText{Name: list[0].Name, Empty: []string{}}
	out.Body = braces.ReplaceAllStringFunc(list[0].Body, func(s string) string {
		f := strings.ToLower(braces.FindStringSubmatch(s)[1])
		if know[f] == "" {
			out.Empty = append(out.Empty, f)
			return "________"
		}
		return know[f]
	})
	return out, nil
}

// payNow is what someone's main job pays, for a letter. Reading it is
// written down like every other opening.
func (m *Module) payNow(r *http.Request, p Person) (string, error) {
	ctx := r.Context()
	list, err := m.jobs(ctx, m.DB, p)
	if err != nil {
		return "", err
	}
	d, err := m.readPrivate(ctx, m.DB, p.ID)
	if err != nil {
		return "", err
	}
	for _, j := range list {
		pay, ok := d.Pay[j.ID]
		if j.Kind == "second" || j.State != "now" || !ok {
			continue
		}
		return pay.Currency + " " + pay.Amount + " per " + pay.Per, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			return m.viewed(ctx, tx, r, p, "To write a letter")
		})
	}
	return "", nil
}

func (m *Module) writeLetter(w http.ResponseWriter, r *http.Request) (any, error) {
	in, ok := input[LetterWrite](w, r)
	if !ok {
		return answered{}, nil
	}
	text := LetterInput{in.Name, in.Body}
	if err := text.check(); err != nil {
		return nil, err
	}
	ctx := r.Context()
	p, err := m.personByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	doc := DocumentInput{Name: text.Name, Visible: in.Visible || in.Signing, Signing: in.Signing}
	if doc.File, doc.FileName, err = letterFile(text.Name, text.Body, m.now()); err != nil {
		return nil, err
	}
	if err = doc.check(true); err != nil {
		return nil, err
	}
	var out Document
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		id := platform.ID()
		if err := m.putDocument(ctx, tx, id, p.ID, who(r), doc, true); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE business_letters SET used=used+1 WHERE tenant_id=$1 AND id::text=$2`, owner(ctx), in.LetterID); err != nil {
			return err
		}
		list, err := m.documents(ctx, tx, `AND d.id=$2`, id)
		if err != nil {
			return err
		}
		out = list[0]
		return audit(ctx, tx, r, "business.document.add", p.Name, nil, out)
	})
	if err == nil && in.Signing {
		m.askToSign(ctx, out)
	}
	return out, err
}

// letterFile is a letter as a PDF. The fonts of a PDF know Western
// European letters only: with others the letter is a text file, which
// loses nothing.
func letterFile(name, body string, at time.Time) ([]byte, string, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	for _, c := range name + body {
		if c > 126 && tr(string(c)) == "." {
			return []byte(name + "\n\n" + body + "\n"), name + ".txt", nil
		}
	}
	pdf.SetCreationDate(at)
	pdf.SetModificationDate(at)
	pdf.SetTitle(name, true)
	pdf.SetMargins(25, 25, 25)
	pdf.SetAutoPageBreak(true, 25)
	pdf.AddPage()
	pdf.SetFont("Helvetica", "B", 16)
	pdf.MultiCell(0, 8, tr(name), "", "L", false)
	pdf.Ln(4)
	pdf.SetFont("Helvetica", "", 11)
	pdf.MultiCell(0, 6, tr(body), "", "L", false)
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		return nil, "", err
	}
	return b.Bytes(), name + ".pdf", nil
}
