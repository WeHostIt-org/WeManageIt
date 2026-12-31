package business

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"golang.org/x/image/font/sfnt"
)

// Documents for customers and suppliers, as PDF files.

//go:embed fonts/DejaVuSansCondensed.ttf
var plainFont []byte

//go:embed fonts/DejaVuSansCondensed-Bold.ttf
var boldFont []byte

// sheet is a document: who sends it, who gets it, a table and its totals.
type sheet struct {
	title, name string
	date        string
	from, to    []string
	facts       [][2]string
	intro       string
	head        []string
	rows        [][]string
	totals      [][2]string
	notes       []string
	// termsName and terms begin on a page of their own.
	termsName, terms string
	foot             string
}

// unwritten says whether the fonts lack a letter of a text.
func unwritten(s string) bool {
	f, err := sfnt.Parse(plainFont)
	if err != nil {
		return true
	}
	var b sfnt.Buffer
	for _, c := range s {
		if c < 32 {
			continue
		}
		if i, err := f.GlyphIndex(&b, c); err != nil || i == 0 {
			return true
		}
	}
	return false
}

func (d *sheet) file() ([]byte, error) {
	at, err := time.Parse(time.DateOnly, d.date)
	if err != nil {
		return nil, err
	}
	if all := fmt.Sprint(d.title, d.from, d.to, d.facts, d.intro, d.rows, d.notes, d.terms); unwritten(all) {
		d.notes = append(d.notes, "Some letters cannot be written in this file. The page this document came from shows them all.")
	}
	const left, wide = 20.0, 170.0
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetCreationDate(at)
	pdf.SetModificationDate(at)
	pdf.AddUTF8FontFromBytes("d", "", plainFont)
	pdf.AddUTF8FontFromBytes("d", "B", boldFont)
	pdf.SetTitle(d.title, true)
	pdf.SetMargins(left, 20, left)
	pdf.SetAutoPageBreak(true, 22)
	pdf.SetFooterFunc(func() {
		pdf.SetY(-14)
		pdf.SetFont("d", "", 8)
		pdf.SetTextColor(90, 90, 90)
		pdf.CellFormat(wide-25, 5, d.foot, "", 0, "L", false, 0, "")
		pdf.CellFormat(25, 5, fmt.Sprintf("Page %d", pdf.PageNo()), "", 0, "R", false, 0, "")
		pdf.SetTextColor(0, 0, 0)
	})
	pdf.AddPage()
	text := func(size float64, style, s string) {
		pdf.SetFont("d", style, size)
		pdf.MultiCell(wide, size*0.5, s, "", "L", false)
	}
	column := func(x float64, lines []string) float64 {
		y := pdf.GetY()
		for i, l := range lines {
			pdf.SetXY(x, y)
			style := ""
			if i == 0 {
				style = "B"
			}
			pdf.SetFont("d", style, 10)
			pdf.MultiCell(80, 5, l, "", "L", false)
			y = pdf.GetY()
		}
		return y
	}
	text(20, "B", d.title)
	pdf.Ln(6)
	top := pdf.GetY()
	end := column(left, d.from)
	pdf.SetY(top)
	end = max(end, column(left+90, d.to))
	pdf.SetXY(left, end+5)
	for _, f := range d.facts {
		pdf.SetFont("d", "", 10)
		pdf.CellFormat(45, 5.5, f[0], "", 0, "L", false, 0, "")
		pdf.SetFont("d", "B", 10)
		pdf.MultiCell(wide-45, 5.5, f[1], "", "L", false)
	}
	if d.intro != "" {
		pdf.Ln(4)
		text(10, "", d.intro)
	}
	pdf.Ln(6)
	// The first column takes what the others leave.
	const each = 32.0
	first := wide - each*float64(len(d.head)-1)
	row := func(style, border string, cells []string) {
		pdf.SetFont("d", style, 10)
		lines := pdf.SplitText(cells[0], first-2)
		high := 6*float64(max(len(lines), 1)) + 1
		if pdf.GetY()+high > 297-22 {
			pdf.AddPage()
			pdf.SetFont("d", style, 10)
		}
		x, y := pdf.GetXY()
		pdf.MultiCell(first, 6, strings.Join(lines, "\n"), "", "L", false)
		for i, c := range cells[1:] {
			pdf.SetXY(x+first+each*float64(i), y)
			pdf.CellFormat(each, 6, c, "", 0, "R", false, 0, "")
		}
		pdf.SetXY(x, y+high)
		if border != "" {
			pdf.SetDrawColor(120, 120, 120)
			pdf.Line(x, y+high, x+wide, y+high)
			pdf.SetXY(x, y+high+1)
		}
	}
	row("B", "B", d.head)
	for i, r := range d.rows {
		border := ""
		if i == len(d.rows)-1 {
			border = "B"
		}
		row("", border, r)
	}
	for _, t := range d.totals {
		pdf.SetFont("d", "B", 10)
		pdf.CellFormat(wide-50, 7, t[0], "", 0, "R", false, 0, "")
		pdf.CellFormat(50, 7, t[1], "", 1, "R", false, 0, "")
	}
	for _, n := range d.notes {
		pdf.Ln(4)
		text(9, "", n)
	}
	if d.terms != "" {
		pdf.AddPage()
		text(14, "B", d.termsName)
		pdf.Ln(4)
		text(9, "", d.terms)
	}
	var b bytes.Buffer
	err = pdf.Output(&b)
	return b.Bytes(), err
}

var billedLabels = map[string]string{"month": "Each Month", "year": "Each Year", "hour": "Each Hour Used", "once": "Once"}

func lines(list ...string) []string {
	out := []string{}
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// term says when a contract begins and ends.
func (p *QuotePaper) term() string {
	switch {
	case p.StartsOn == "":
		return ""
	case p.Months == 0:
		return "From " + longDay(p.StartsOn) + ", until one of us ends it"
	case p.Months == 1:
		return "1 month from " + longDay(p.StartsOn)
	}
	return fmt.Sprintf("%d months from %s", p.Months, longDay(p.StartsOn))
}

func (p *QuotePaper) file() ([]byte, string, error) {
	title := "Quote " + p.Number
	if p.Number == "" {
		title = "Quote, Draft"
	}
	d := sheet{title: title, date: p.Date, from: lines(p.Sender, p.SenderAddress), to: lines(p.Company, p.LegalName, p.Contact, p.Address), intro: p.Intro,
		facts: [][2]string{{"For", p.Name}, {"Date", longDay(p.Date)}, {"Valid Until", longDay(p.ValidUntil)}}, head: []string{"Service", "Quantity", "Price", "Amount"},
		notes: []string{"All amounts are in " + p.Currency + ", before tax."}, termsName: p.Terms, terms: p.TermsBody, foot: strings.TrimSpace(p.Sender + "  " + title)}
	if t := p.term(); t != "" {
		d.facts = append(d.facts, [2]string{"Contract", t})
	}
	if p.Hours > 0 {
		d.facts = append(d.facts, [2]string{"Hours Included", fmt.Sprintf("%d a month", p.Hours)})
	}
	if p.Replaces != "" {
		d.facts = append(d.facts, [2]string{"Replaces", p.Replaces})
	}
	for _, l := range p.Lines {
		total, quantity := l.Total, l.Quantity
		if l.Billed == "hour" {
			total, quantity = "As Used", ""
		}
		d.rows = append(d.rows, []string{l.Name + "\n" + billedLabels[l.Billed], quantity, l.Price, total})
	}
	if cash(p.Discount) > 0 {
		d.totals = append(d.totals, [2]string{"Discount", plainNumber(p.Discount) + "%"})
	}
	for _, t := range [][2]string{{"Each Month", p.Month}, {"Each Year", p.Year}, {"Once", p.Once}} {
		if cash(t[1]) > 0 {
			d.totals = append(d.totals, [2]string{t[0], money(p.Currency, cash(t[1]))})
		}
	}
	if p.Terms != "" {
		d.notes = append(d.notes, p.Terms+" is part of this quote and follows on the next page.")
	}
	b, err := d.file()
	return b, strings.ReplaceAll(title, ",", "") + ".pdf", err
}
