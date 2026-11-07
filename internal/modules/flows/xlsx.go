package flows

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// A small XLSX (Office Open XML spreadsheet) reader and writer for Convert
// to File and Extract from File: cell values only, no styles, formulas'
// cached values, one sheet at a time.

// xlsxWrite writes rows (the first may be a header) as one sheet.
func xlsxWrite(sheet string, rows [][]any) ([]byte, error) {
	if sheet == "" {
		sheet = "Sheet1"
	}
	if len(sheet) > 31 || strings.ContainsAny(sheet, `[]:*?/\`) {
		return nil, errors.New("a sheet name is up to 31 characters, without [ ] : * ? / or \\")
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, body string) error {
		w, err := z.Create(name)
		if err == nil {
			_, err = io.WriteString(w, xml.Header+body)
		}
		return err
	}
	esc := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	var sb strings.Builder
	sb.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for r, row := range rows {
		fmt.Fprintf(&sb, `<row r="%d">`, r+1)
		for c, v := range row {
			ref := xlsxCol(c) + strconv.Itoa(r+1)
			switch x := v.(type) {
			case nil:
			case bool:
				b := 0
				if x {
					b = 1
				}
				fmt.Fprintf(&sb, `<c r="%s" t="b"><v>%d</v></c>`, ref, b)
			case float64, int, int64:
				fmt.Fprintf(&sb, `<c r="%s"><v>%v</v></c>`, ref, x)
			default:
				s := cellText(v)
				if len(s) > 32767 {
					return nil, fmt.Errorf("cell %s is over the 32,767 characters a spreadsheet cell holds", ref)
				}
				fmt.Fprintf(&sb, `<c r="%s" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, esc(s))
			}
		}
		sb.WriteString(`</row>`)
	}
	sb.WriteString(`</sheetData></worksheet>`)
	for _, p := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="` + esc(sheet) + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", sb.String()},
	} {
		if err := add(p[0], p[1]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// xlsxCol is a column's letters: 0 is A, 26 is AA.
func xlsxCol(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

// xlsxRef splits a cell reference such as B12 into its column and row
// (both from 0).
func xlsxRef(ref string) (col, row int, ok bool) {
	i := 0
	for i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z' {
		col = col*26 + int(ref[i]-'A'+1)
		i++
	}
	if i == 0 || i == len(ref) || col > 16384 {
		return 0, 0, false
	}
	r, err := strconv.Atoi(ref[i:])
	if err != nil || r < 1 || r > 1048576 {
		return 0, 0, false
	}
	return col - 1, r - 1, true
}

// xlsxRange is a range such as A1:D20, from 0 and inclusive.
type xlsxRange struct{ c0, r0, c1, r1 int }

func parseXlsxRange(s string) (*xlsxRange, error) {
	s = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), "$", ""))
	if s == "" {
		return nil, nil
	}
	a, b, ok := strings.Cut(s, ":")
	c0, r0, ok0 := xlsxRef(a)
	c1, r1, ok1 := c0, r0, ok0
	if ok {
		c1, r1, ok1 = xlsxRef(b)
	}
	if !ok0 || !ok1 || c1 < c0 || r1 < r0 {
		return nil, fmt.Errorf("give a range such as A1:D20, not %q", s)
	}
	return &xlsxRange{c0, r0, c1, r1}, nil
}

// xlsxRead reads a sheet's cells (the first sheet when sheet is empty) as
// rows, within rng when set. Every part it reads is capped, so a small
// workbook cannot expand into a large one.
func xlsxRead(data []byte, sheet string, rng *xlsxRange) ([][]any, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("the file is not an XLSX workbook")
	}
	var budget int64 = maxParseBytes
	read := func(name string) ([]byte, error) {
		for _, f := range z.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				b, err := io.ReadAll(io.LimitReader(rc, budget+1))
				if err != nil {
					return nil, err
				}
				if budget -= int64(len(b)); budget < 0 {
					return nil, &limitError{fmt.Sprintf("the workbook expands to over the %s a node reads into memory", mib(maxParseBytes))}
				}
				return b, nil
			}
		}
		return nil, nil
	}
	wb, err := read("xl/workbook.xml")
	if err != nil || wb == nil {
		return nil, errors.New("the file is not an XLSX workbook")
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := xml.Unmarshal(wb, &book); err != nil || len(book.Sheets) == 0 {
		return nil, errors.New("the workbook has no sheets")
	}
	rid := book.Sheets[0].ID
	if sheet != "" {
		rid = ""
		names := []string{}
		for _, s := range book.Sheets {
			names = append(names, s.Name)
			if s.Name == sheet {
				rid = s.ID
			}
		}
		if rid == "" {
			return nil, fmt.Errorf("the workbook has no sheet %q; its sheets are %s", sheet, strings.Join(names, ", "))
		}
	}
	target := "worksheets/sheet1.xml"
	if rels, _ := read("xl/_rels/workbook.xml.rels"); rels != nil {
		var r struct {
			Rel []struct {
				ID     string `xml:"Id,attr"`
				Target string `xml:"Target,attr"`
			} `xml:"Relationship"`
		}
		if xml.Unmarshal(rels, &r) == nil {
			for _, x := range r.Rel {
				if x.ID == rid {
					target = x.Target
				}
			}
		}
	}
	name := path.Clean(path.Join("xl", target))
	if strings.HasPrefix(target, "/") {
		name = strings.TrimPrefix(path.Clean(target), "/")
	}
	var shared []string
	if ss, err := read("xl/sharedStrings.xml"); err != nil {
		return nil, err
	} else if ss != nil {
		var sst struct {
			SI []struct {
				T string `xml:"t"`
				R []struct {
					T string `xml:"t"`
				} `xml:"r"`
			} `xml:"si"`
		}
		if xml.Unmarshal(ss, &sst) != nil {
			return nil, errors.New("the workbook's shared strings cannot be read")
		}
		for _, si := range sst.SI {
			s := si.T
			for _, r := range si.R {
				s += r.T
			}
			shared = append(shared, s)
		}
	}
	raw, err := read(name)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, errors.New("the workbook's sheet is missing")
	}
	var ws struct {
		Rows []struct {
			R     int `xml:"r,attr"`
			Cells []struct {
				R  string `xml:"r,attr"`
				T  string `xml:"t,attr"`
				V  string `xml:"v"`
				IS struct {
					T string `xml:"t"`
					R []struct {
						T string `xml:"t"`
					} `xml:"r"`
				} `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := xml.Unmarshal(raw, &ws); err != nil {
		return nil, errors.New("the workbook's sheet cannot be read")
	}
	var rows [][]any
	for ri, row := range ws.Rows {
		r := ri
		if row.R > 0 {
			r = row.R - 1
		}
		if rng != nil && (r < rng.r0 || r > rng.r1) {
			continue
		}
		var cells []any
		next := 0
		for _, c := range row.Cells {
			col := next
			if cc, _, ok := xlsxRef(c.R); ok {
				col = cc
			}
			next = col + 1
			if rng != nil {
				if col < rng.c0 || col > rng.c1 {
					continue
				}
				col -= rng.c0
			}
			if col > 16384 {
				continue
			}
			var v any
			switch c.T {
			case "s":
				if i, err := strconv.Atoi(c.V); err == nil && i >= 0 && i < len(shared) {
					v = shared[i]
				}
			case "inlineStr":
				s := c.IS.T
				for _, x := range c.IS.R {
					s += x.T
				}
				v = s
			case "b":
				v = c.V == "1"
			case "str", "e":
				v = c.V
			default:
				if c.V == "" {
					v = nil
				} else if f, err := strconv.ParseFloat(c.V, 64); err == nil {
					v = f
				} else {
					v = c.V
				}
			}
			for len(cells) < col {
				cells = append(cells, nil)
			}
			cells = append(cells, v)
		}
		if rng == nil {
			for len(rows) < r {
				rows = append(rows, nil)
			}
		} else {
			for len(rows) < r-rng.r0 {
				rows = append(rows, nil)
			}
		}
		rows = append(rows, cells)
		if len(rows) > maxNodeItems+1 {
			return nil, fmt.Errorf("the sheet has over %d rows, more than a node outputs", maxNodeItems)
		}
	}
	return rows, nil
}
