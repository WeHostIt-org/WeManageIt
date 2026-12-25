package work

import (
	"archive/zip"
	"encoding/xml"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// xlsxCell is a cell of a spreadsheet: text, or a number when num is set.
type xlsxCell struct {
	text string
	num  *float64
}

func cellText(s string) xlsxCell { return xlsxCell{text: s} }

// writeXLSX writes one sheet as an Office Open XML workbook: a bold, fixed
// heading row, then the rows. Text is written as text, so no cell is ever
// read as a formula.
func writeXLSX(w io.Writer, sheet string, head []string, rows [][]xlsxCell) error {
	z := zip.NewWriter(w)
	const x = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	esc := func(s string) string {
		s = strings.Map(func(r rune) rune {
			if r < 0x20 && r != '\n' && r != '\t' || r == utf8.RuneError {
				return -1
			}
			return r
		}, s)
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	for _, f := range [][2]string{
		{"[Content_Types].xml", x + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
		{"_rels/.rels", x + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", x + `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="` + esc(sheet) + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", x + `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", x + `<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf/></cellStyleXfs><cellXfs count="2"><xf fontId="0"/><xf fontId="1" applyFont="1"/></cellXfs></styleSheet>`},
	} {
		p, err := z.Create(f[0])
		if err != nil {
			return err
		}
		if _, err := io.WriteString(p, f[1]); err != nil {
			return err
		}
	}
	p, err := z.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString(x + `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews><sheetData>`)
	row := func(n int, style string, cells []xlsxCell) error {
		b.WriteString(`<row r="` + strconv.Itoa(n) + `">`)
		for i, c := range cells {
			ref := xlsxColumn(i) + strconv.Itoa(n)
			if c.num != nil {
				b.WriteString(`<c r="` + ref + `"><v>` + strconv.FormatFloat(*c.num, 'f', -1, 64) + `</v></c>`)
			} else if c.text != "" {
				// A cell holds at most 32,767 characters.
				b.WriteString(`<c r="` + ref + `" t="inlineStr"` + style + `><is><t xml:space="preserve">` + esc(Cut(c.text, 32000)) + `</t></is></c>`)
			}
		}
		b.WriteString(`</row>`)
		if b.Len() < 1<<20 {
			return nil
		}
		_, err := io.WriteString(p, b.String())
		b.Reset()
		return err
	}
	cells := make([]xlsxCell, len(head))
	for i, h := range head {
		cells[i] = cellText(h)
	}
	if err := row(1, ` s="1"`, cells); err != nil {
		return err
	}
	for i, r := range rows {
		if err := row(i+2, "", r); err != nil {
			return err
		}
	}
	b.WriteString(`</sheetData></worksheet>`)
	if _, err := io.WriteString(p, b.String()); err != nil {
		return err
	}
	return z.Close()
}

// xlsxColumn names a column: 0 is A, 26 is AA.
func xlsxColumn(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}
