// Package parity holds WeManageIt Observe's Grafana parity: the feature
// matrix (features.yaml), the query checks that compare WeManageIt's query
// results with Prometheus' (cases.yaml, run by Compare), and the report
// generated from both, docs/GRAFANA-PARITY.md.
package parity

import (
	"bytes"
	"embed"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed features.yaml cases.yaml
var files embed.FS

// Feature is one Grafana feature and how WeManageIt covers it.
type Feature struct {
	Feature   string `yaml:"feature"`
	Verdict   string `yaml:"verdict"`
	Qualifier string `yaml:"qualifier"`
	How       string `yaml:"how"`
	Phases    string `yaml:"phases"`
}

// Area groups features.
type Area struct {
	Area     string    `yaml:"area"`
	Features []Feature `yaml:"features"`
}

// Matrix is the whole feature matrix.
type Matrix struct {
	Areas []Area `yaml:"areas"`
}

// Case is one query check.
type Case struct {
	ID        string  `yaml:"id"`
	Title     string  `yaml:"title"`
	Query     string  `yaml:"query"`
	Feature   string  `yaml:"feature"`
	Tolerance float64 `yaml:"tolerance"`
}

// Verdicts are the verdicts a feature can have, in report order.
var Verdicts = []string{"Match", "Partial", "Replaced", "Managed", "Planned", "Defer", "Skip", "Hand-off", "n/a"}

// Load reads and checks the embedded matrix and cases.
func Load() (Matrix, []Case, error) {
	var m Matrix
	if err := decode("features.yaml", &m); err != nil {
		return m, nil, err
	}
	var c struct {
		Cases []Case `yaml:"cases"`
	}
	if err := decode("cases.yaml", &c); err != nil {
		return m, nil, err
	}
	names := map[string]bool{}
	for _, a := range m.Areas {
		if a.Area == "" || len(a.Features) == 0 {
			return m, nil, fmt.Errorf("features.yaml: an area needs a name and features")
		}
		for _, f := range a.Features {
			if f.Feature == "" {
				return m, nil, fmt.Errorf("features.yaml: %s: a feature has no name", a.Area)
			}
			if !slices.Contains(Verdicts, f.Verdict) {
				return m, nil, fmt.Errorf("features.yaml: %s: unknown verdict %q", f.Feature, f.Verdict)
			}
			names[f.Feature] = true
		}
	}
	ids := map[string]bool{}
	for _, k := range c.Cases {
		switch {
		case k.ID == "" || k.Query == "" || k.Title == "":
			return m, nil, fmt.Errorf("cases.yaml: a case needs an id, a title and a query")
		case ids[k.ID]:
			return m, nil, fmt.Errorf("cases.yaml: %s appears twice", k.ID)
		case !names[k.Feature]:
			return m, nil, fmt.Errorf("cases.yaml: %s: no feature %q in features.yaml", k.ID, k.Feature)
		case k.Tolerance < 0:
			return m, nil, fmt.Errorf("cases.yaml: %s: tolerance below zero", k.ID)
		}
		ids[k.ID] = true
	}
	return m, c.Cases, nil
}

func decode(name string, v any) error {
	b, err := files.ReadFile(name)
	if err != nil {
		return err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// Report is docs/GRAFANA-PARITY.md.
func Report(m Matrix, cases []Case) string {
	var b strings.Builder
	b.WriteString("<!-- Generated from internal/parity by go run ./cmd/parity -write docs/GRAFANA-PARITY.md. Edit internal/parity/features.yaml and cases.yaml, not this file. -->\n\n")
	b.WriteString("# Grafana Feature Parity\n\n")
	b.WriteString("How WeManageIt Observe covers what Grafana does, feature by feature, and the query checks that compare its results with Prometheus. ")
	b.WriteString("**Match** means built to Grafana's level for the common cases. **Partial** means the useful core is built and named gaps are left. ")
	b.WriteString("**Replaced** and **Managed** mean another part of the Grafana stack is covered by WeManageIt's own store or collector. ")
	b.WriteString("**Defer** means sensible but not built yet. **Skip** means not built, for the reason given. Phases refer to the [design](design/observability-workspace.md).\n\n")

	b.WriteString("## Summary\n\n| Area | Features |")
	counted := []string{}
	totals := map[string]int{}
	for _, a := range m.Areas {
		for _, f := range a.Features {
			totals[f.Verdict]++
		}
	}
	for _, v := range Verdicts {
		if totals[v] > 0 {
			counted = append(counted, v)
			b.WriteString(" " + v + " |")
		}
	}
	b.WriteString("\n|---|---|" + strings.Repeat("---|", len(counted)) + "\n")
	all := 0
	for _, a := range m.Areas {
		n := map[string]int{}
		for _, f := range a.Features {
			n[f.Verdict]++
		}
		all += len(a.Features)
		fmt.Fprintf(&b, "| [%s](#%s) | %d |", a.Area, anchor(a.Area), len(a.Features))
		for _, v := range counted {
			fmt.Fprintf(&b, " %s |", count(n[v]))
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "| **All** | **%d** |", all)
	for _, v := range counted {
		fmt.Fprintf(&b, " **%d** |", totals[v])
	}
	b.WriteString("\n\n")

	b.WriteString("## Query Checks\n\n")
	b.WriteString("Each check writes the same generated series to Prometheus and to WeManageIt, runs the query over the same range on both, and compares the results series by series and point by point. ")
	b.WriteString("The `grafana-parity` CI job runs them on a schedule or by hand (`go run ./cmd/parity compare`, see [Observability](OBSERVABILITY.md#grafana-parity)); its results are a job artifact.\n\n")
	b.WriteString("| Check | Query | Feature |\n|---|---|---|\n")
	for _, c := range cases {
		fmt.Fprintf(&b, "| %s | `%s` | %s |\n", c.Title, strings.ReplaceAll(c.Query, "|", `\|`), c.Feature)
	}
	b.WriteString("\n")

	for _, a := range m.Areas {
		fmt.Fprintf(&b, "## %s\n\n| Grafana feature | Verdict | How / why | Phase |\n|---|---|---|---|\n", a.Area)
		for _, f := range a.Features {
			verdict := "**" + f.Verdict + "**"
			if f.Qualifier != "" {
				verdict += " " + f.Qualifier
			}
			phases := f.Phases
			if phases == "" {
				phases = "-"
			}
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", f.Feature, verdict, f.How, phases)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func count(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprint(n)
}

// anchor is GitLab's and GitHub's heading anchor for a plain title.
func anchor(title string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('-')
		}
	}
	return b.String()
}
