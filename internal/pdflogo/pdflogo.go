// Package pdflogo draws the product's official logo at the head of a PDF
// report: the one of the edition this process serves, in its colours for a
// light background, as shapes, so it is sharp at any size and adds a few
// kilobytes. The files in logos/ are the web app's own
// (web/public/icons/logo-light.svg and each edition's), which a Core without
// the web files beside it cannot read; the test keeps them equal.
package pdflogo

import (
	"embed"
	"encoding/xml"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/go-pdf/fpdf"

	"wemanageit/internal/edition"
)

//go:embed logos/*.svg
var files embed.FS

// Height is the logo's height on the page, in millimetres.
const Height = 10.0

type point struct{ x, y float64 }

// shape is one filled path: closed outlines, in the file's units. An outline
// inside another one runs the other way round where it is a hole.
type shape struct {
	r, g, b  int
	outlines [][]point
}

type logo struct {
	product       string
	width, height float64
	shapes        []shape
}

// logos reads the files once; they are part of the program, so a file it
// cannot read is a fault the test finds.
var logos = sync.OnceValues(func() (map[string]logo, error) {
	names, err := fs.Glob(files, "logos/*.svg")
	if err != nil {
		return nil, err
	}
	all := map[string]logo{}
	for _, name := range names {
		data, err := files.ReadFile(name)
		if err != nil {
			return nil, err
		}
		l, err := parse(string(data))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path.Base(name), err)
		}
		all[l.product] = l
	}
	return all, nil
})

// Draw puts the logo at the current position and moves to the line under it.
// Call it on a new page, before the title.
func Draw(pdf *fpdf.Fpdf) {
	all, err := logos()
	if err != nil {
		pdf.SetError(err)
		return
	}
	l, ok := all[edition.Product()]
	if !ok {
		l = all[edition.Family]
	}
	left, top := pdf.GetXY()
	scale := Height / l.height
	r, g, b := pdf.GetFillColor()
	for _, s := range l.shapes {
		pdf.SetFillColor(s.r, s.g, s.b)
		for _, o := range s.outlines {
			pdf.MoveTo(left+o[0].x*scale, top+o[0].y*scale)
			for _, p := range o[1:] {
				pdf.LineTo(left+p.x*scale, top+p.y*scale)
			}
			pdf.ClosePath()
		}
		pdf.DrawPath("F")
	}
	pdf.SetFillColor(r, g, b)
	pdf.SetXY(left, top+Height+4)
}

var transform = regexp.MustCompile(`^translate\((\d+) (\d+)\) scale\((\d+)\)$`)

// parse reads what the logo files hold: paths of straight lines, and groups
// that move and enlarge them.
func parse(svg string) (logo, error) {
	var l logo
	type frame struct{ x, y, scale float64 }
	at := []frame{{scale: 1}}
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		token, err := d.Token()
		if token == nil {
			if l.width == 0 || l.height == 0 || l.product == "" || len(l.shapes) == 0 {
				return l, fmt.Errorf("not a logo: %v", err)
			}
			return l, nil
		}
		if end, ok := token.(xml.EndElement); ok && end.Name.Local == "g" {
			at = at[:len(at)-1]
		}
		el, ok := token.(xml.StartElement)
		if !ok {
			continue
		}
		attr := map[string]string{}
		for _, a := range el.Attr {
			attr[a.Name.Local] = a.Value
		}
		switch el.Name.Local {
		case "svg":
			l.product = attr["aria-label"]
			if _, err := fmt.Sscanf(attr["viewBox"], "0 0 %g %g", &l.width, &l.height); err != nil {
				return l, fmt.Errorf("viewBox: %w", err)
			}
		case "g":
			m := transform.FindStringSubmatch(attr["transform"])
			if m == nil {
				return l, fmt.Errorf("transform %q", attr["transform"])
			}
			x, _ := strconv.ParseFloat(m[1], 64)
			y, _ := strconv.ParseFloat(m[2], 64)
			k, _ := strconv.ParseFloat(m[3], 64)
			top := at[len(at)-1]
			at = append(at, frame{top.x + x*top.scale, top.y + y*top.scale, top.scale * k})
		case "path":
			var s shape
			if _, err := fmt.Sscanf(attr["fill"], "#%02x%02x%02x", &s.r, &s.g, &s.b); err != nil {
				return l, fmt.Errorf("fill %q", attr["fill"])
			}
			if s.outlines, err = outlines(attr["d"]); err != nil {
				return l, err
			}
			f := at[len(at)-1]
			for _, o := range s.outlines {
				for i := range o {
					o[i] = point{f.x + o[i].x*f.scale, f.y + o[i].y*f.scale}
				}
			}
			l.shapes = append(l.shapes, s)
		case "title":
		default:
			return l, fmt.Errorf("unexpected <%s>", el.Name.Local)
		}
	}
}

var command = regexp.MustCompile(`([A-Za-z])([^A-Za-z]*)`)

// outlines reads a path of M, H, V and z, the only commands the files use.
func outlines(d string) ([][]point, error) {
	var out [][]point
	var open []point
	var p point
	for _, m := range command.FindAllStringSubmatch(d, -1) {
		var n []float64
		for _, f := range strings.Fields(m[2]) {
			v, err := strconv.ParseFloat(f, 64)
			if err != nil {
				return nil, fmt.Errorf("path: %w", err)
			}
			n = append(n, v)
		}
		switch {
		case m[1] == "M" && len(n) == 2 && open == nil:
			p = point{n[0], n[1]}
		case m[1] == "H" && len(n) == 1 && open != nil:
			p.x = n[0]
		case m[1] == "V" && len(n) == 1 && open != nil:
			p.y = n[0]
		case m[1] == "z" && len(n) == 0 && len(open) > 2:
			out, open = append(out, open), nil
			continue
		default:
			return nil, fmt.Errorf("path: unexpected %q", m[0])
		}
		open = append(open, p)
	}
	if open != nil || out == nil {
		return nil, fmt.Errorf("path: not closed")
	}
	return out, nil
}
