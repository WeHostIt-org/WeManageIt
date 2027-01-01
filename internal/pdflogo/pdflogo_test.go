package pdflogo

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"

	"wemanageit/internal/edition"
)

// TestLogosAreTheWebAppsOwn keeps the embedded files equal to the ones the
// web app shows, one for each edition, under its product name.
func TestLogosAreTheWebAppsOwn(t *testing.T) {
	all, err := logos()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != len(edition.IDs()) {
		t.Fatalf("%d logos for %d editions", len(all), len(edition.IDs()))
	}
	for _, id := range edition.IDs() {
		e, err := edition.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join("..", "..", "web", "public", "icons")
		if id != edition.Full {
			dir = filepath.Join(dir, id)
		}
		web, err := os.ReadFile(filepath.Join(dir, "logo-light.svg"))
		if err != nil {
			t.Fatal(err)
		}
		mine, err := files.ReadFile("logos/" + id + ".svg")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(web, mine) {
			t.Errorf("%s: the report's logo is not the web app's; copy %s", id, filepath.Join(dir, "logo-light.svg"))
		}
		l, ok := all[e.Product]
		if !ok || l.height != 64 || l.width < 312 || len(l.shapes) < 8 {
			t.Errorf("%s: %q %gx%g, %d shapes", id, l.product, l.width, l.height, len(l.shapes))
		}
		for _, s := range l.shapes {
			for _, o := range s.outlines {
				for _, p := range o {
					if p.x < 0 || p.y < 0 || p.x > l.width || p.y > l.height {
						t.Fatalf("%s draws outside itself at %v", id, p)
					}
				}
			}
		}
	}
}

func page(t *testing.T, draw bool) []byte {
	t.Helper()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetCatalogSort(true)
	pdf.SetCreationDate(at)
	pdf.SetModificationDate(at)
	pdf.AddPage()
	pdf.SetFillColor(235, 235, 235)
	x, y := pdf.GetXY()
	if draw {
		Draw(pdf)
		if nx, ny := pdf.GetXY(); nx != x || ny != y+Height+4 {
			t.Errorf("the text goes on at %g, %g", nx, ny)
		}
		if r, g, b := pdf.GetFillColor(); r != 235 || g != 235 || b != 235 {
			t.Errorf("the fill colour is left at %d %d %d", r, g, b)
		}
	}
	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// TestDraw draws each edition's own logo, the same bytes every time, for a
// few kilobytes; a name without a logo gets the family's.
func TestDraw(t *testing.T) {
	full, _ := edition.Get(edition.Full)
	defer edition.SetRunning(full)
	empty := len(page(t, false))
	seen := map[string]string{}
	for _, id := range edition.IDs() {
		e, _ := edition.Get(id)
		edition.SetRunning(e)
		out := page(t, true)
		if !bytes.Equal(out, page(t, true)) {
			t.Errorf("%s: two pages differ", id)
		}
		if added := len(out) - empty; added < 500 || added > 6000 {
			t.Errorf("%s adds %d bytes", id, added)
		}
		if other, dup := seen[string(out)]; dup {
			t.Errorf("%s has %s's logo", id, other)
		}
		seen[string(out)] = id
	}
	edition.SetRunning(edition.Edition{ID: edition.Full, Product: "Another"})
	if id := seen[string(page(t, true))]; id != edition.Full {
		t.Errorf("an unknown name has %q's logo", id)
	}
}

// TestParseRefuses what the drawing would get wrong without saying so.
func TestParseRefuses(t *testing.T) {
	head := `<svg viewBox="0 0 312 64" aria-label="X">`
	for _, svg := range []string{
		"", "<svg/>",
		head + `<path fill="#000000" d="M0 0L4 4V0z"/></svg>`,
		head + `<path fill="#000000" d="M0 0H4V4"/></svg>`,
		head + `<path fill="red" d="M0 0H4V4z"/></svg>`,
		head + `<g transform="rotate(4)"><path fill="#000000" d="M0 0H4V4z"/></g></svg>`,
		head + `<text>X</text></svg>`,
	} {
		if _, err := parse(svg); err == nil {
			t.Errorf("read %s", svg)
		}
	}
}

// Letters, quotes and purchase orders are not reports: a company sends them to
// its own people, customers and suppliers in its own name.
var companyPapers = []string{
	filepath.Join("..", "modules", "business", "letters.go"),
	filepath.Join("..", "modules", "business", "paper.go"),
}

// TestEveryReportHasTheLogo looks at the modules' own code: a file that
// starts a PDF draws the logo in it.
func TestEveryReportHasTheLogo(t *testing.T) {
	reports := 0
	err := filepath.WalkDir(filepath.Join("..", "modules"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return err
		}
		code, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if n := bytes.Count(code, []byte("fpdf.New(")); n > 0 && !slices.Contains(companyPapers, name) {
			reports += n
			if bytes.Count(code, []byte("pdflogo.Draw(")) < n {
				t.Errorf("%s makes a PDF without the logo", name)
			}
		}
		return nil
	})
	if err != nil || reports < 5 {
		t.Fatalf("%d reports: %v", reports, err)
	}
}
