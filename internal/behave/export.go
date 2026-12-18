package behave

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// CSVHeader is the first row of a CSV export. Columns are only ever added
// at the end; schema_version says which set a file has.
var CSVHeader = []string{"schema_version", "detector", "title", "technique", "severity", "capped", "corroborated", "score", "host", "subject", "peer", "from", "to", "count", "summary"}

// EvidenceHeader is the first row of a finding's evidence as CSV.
var EvidenceHeader = []string{"schema_version", "detector", "at", "kind", "field", "value"}

// csvSafe keeps a spreadsheet from reading a cell as a formula.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteJSON writes a result as indented JSON.
func WriteJSON(w io.Writer, res Result) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(res)
}

// WriteCSV writes one row a finding.
func WriteCSV(w io.Writer, findings []Finding) error {
	c := csv.NewWriter(w)
	if err := c.Write(CSVHeader); err != nil {
		return err
	}
	for _, f := range findings {
		row := []string{strconv.Itoa(SchemaVersion), f.Detector, f.Title, f.Technique, f.Severity, strconv.FormatBool(f.Capped), strings.Join(f.Corroborated, " "),
			strconv.FormatFloat(f.Score, 'f', 2, 64), f.Host, f.Subject, f.Peer, f.From.UTC().Format(time.RFC3339), f.To.UTC().Format(time.RFC3339), strconv.Itoa(f.Count), f.Summary}
		for i := range row {
			row[i] = csvSafe(row[i])
		}
		if err := c.Write(row); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}

// WriteEvidenceCSV writes a finding's evidence, one row a field.
func WriteEvidenceCSV(w io.Writer, f Finding) error {
	c := csv.NewWriter(w)
	if err := c.Write(EvidenceHeader); err != nil {
		return err
	}
	for _, e := range f.Evidence {
		keys := make([]string, 0, len(e.Fields))
		for k := range e.Fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := c.Write([]string{strconv.Itoa(SchemaVersion), f.Detector, e.At.UTC().Format(time.RFC3339), e.Kind, csvSafe(k), csvSafe(e.Fields[k])}); err != nil {
				return err
			}
		}
	}
	c.Flush()
	return c.Error()
}

// WriteText writes a result for a terminal.
func WriteText(w io.Writer, res Result, sources []Source) {
	for _, s := range sources {
		line := fmt.Sprintf("Read %s: %s, %d records", s.Path, s.Format, s.Records)
		if s.Skipped > 0 {
			line += fmt.Sprintf(", %d lines skipped", s.Skipped)
		}
		if s.Error != "" {
			line += " (" + s.Error + ")"
		}
		fmt.Fprintln(w, line)
	}
	if !res.From.IsZero() {
		fmt.Fprintf(w, "Window %s to %s\n", res.From.UTC().Format(time.RFC3339), res.To.UTC().Format(time.RFC3339))
	}
	for _, d := range res.Detectors {
		if d.State == "warming" {
			fmt.Fprintf(w, "%s: learning, no findings yet (the logs hold too few days before the window)\n", d.Detector)
		}
	}
	if res.Truncated {
		fmt.Fprintln(w, "Some input was left out: it passed a bound on records or distinct values.")
	}
	if len(res.Findings) == 0 {
		fmt.Fprintln(w, "No findings.")
		return
	}
	fmt.Fprintf(w, "%d findings. These are leads, not verdicts.\n", len(res.Findings))
	for _, f := range res.Findings {
		fmt.Fprintf(w, "\n[%s] %s: %s\n", strings.ToUpper(f.Severity), f.Title, f.Summary)
		fmt.Fprintf(w, "  Host %s, subject %s", orDash(f.Host), orDash(f.Subject))
		if f.Peer != "" {
			fmt.Fprintf(w, ", peer %s", f.Peer)
		}
		fmt.Fprintf(w, "\n  %s\n", f.Explanation)
		if f.Capped {
			fmt.Fprintln(w, "  Timing or volume alone: medium at most unless other evidence agrees.")
		}
		if len(f.Corroborated) > 0 {
			fmt.Fprintf(w, "  Also seen: %s\n", strings.Join(f.Corroborated, ", "))
		}
		for _, h := range f.Hints {
			fmt.Fprintf(w, "  Could also be: %s\n", h)
		}
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

var htmlPage = template.Must(template.New("hunt").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>WeManageIt offline hunt</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{font-family:system-ui,sans-serif;margin:2rem;max-width:70rem}table{border-collapse:collapse;width:100%}td,th{border-bottom:1px solid #ccc;padding:.4rem;text-align:left;vertical-align:top}code{overflow-wrap:anywhere}</style>
</head><body>
<h1>Offline Hunt</h1>
<p>Schema version {{.Result.SchemaVersion}}. Window {{.From}} to {{.To}}. These are leads, not verdicts.</p>
{{if .Result.Truncated}}<p>Some input was left out: it passed a bound on records or distinct values.</p>{{end}}
<h2>Sources</h2><ul>{{range .Sources}}<li><code>{{.Path}}</code>: {{.Format}}, {{.Records}} records{{if .Error}} ({{.Error}}){{end}}</li>{{end}}</ul>
<h2>Findings</h2>
{{if not .Result.Findings}}<p>No findings.</p>{{end}}
{{range .Result.Findings}}<section><h3>{{.Severity}}: {{.Title}}</h3><p>{{.Summary}}</p>
<p>Host <code>{{.Host}}</code>, subject <code>{{.Subject}}</code>{{if .Peer}}, peer <code>{{.Peer}}</code>{{end}}. {{.Explanation}}</p>
{{if .Capped}}<p>Timing or volume alone: medium at most unless other evidence agrees.</p>{{end}}
<ul>{{range .Hints}}<li>Could also be: {{.}}</li>{{end}}</ul>
<table><thead><tr><th>Time</th><th>Kind</th><th>Fields</th></tr></thead><tbody>
{{range .Evidence}}<tr><td>{{.At.Format "2006-01-02T15:04:05Z07:00"}}</td><td>{{.Kind}}</td><td>{{range $k, $v := .Fields}}<code>{{$k}}={{$v}}</code> {{end}}</td></tr>{{end}}
</tbody></table></section>{{end}}
</body></html>
`))

// WriteHTML writes a self-contained report page; every value is escaped.
func WriteHTML(w io.Writer, res Result, sources []Source) error {
	return htmlPage.Execute(w, map[string]any{"Result": res, "Sources": sources,
		"From": res.From.UTC().Format(time.RFC3339), "To": res.To.UTC().Format(time.RFC3339)})
}
