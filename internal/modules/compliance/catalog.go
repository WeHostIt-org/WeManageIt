package compliance

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"
)

//go:embed catalog/*.yaml
var catalogFS embed.FS

// Check is one testable statement about an asset kind.
type Check struct {
	ID        string         `json:"id" yaml:"id"`
	Source    string         `json:"source" yaml:"source"`
	Asset     string         `json:"assetKind" yaml:"asset"`
	Severity  string         `json:"severity" yaml:"severity"`
	Title     string         `json:"title" yaml:"title"`
	Rationale string         `json:"rationale" yaml:"rationale"`
	Level     string         `json:"level,omitempty" yaml:"level"`
	Facts     []string       `json:"facts,omitempty" yaml:"facts"`
	Applies   string         `json:"applies,omitempty" yaml:"applies"`
	Expr      string         `json:"expr,omitempty" yaml:"expr"`
	Evidence  string         `json:"evidence,omitempty" yaml:"evidence"`
	Fix       Fix            `json:"fix" yaml:"fix"`
	Controls  []ControlRef   `json:"controls" yaml:"-"`
	Mappings  []string       `json:"-" yaml:"controls"`
	Version   int            `json:"version" yaml:"-"`
	Extra     map[string]any `json:"-" yaml:"-"`
}

// Fix is what a person (or a remediation binding) does about a failure.
type Fix struct {
	Text      string `json:"text" yaml:"text"`
	Procedure string `json:"procedure,omitempty" yaml:"procedure"`
	Action    string `json:"action,omitempty" yaml:"action"`
	Reconcile string `json:"reconcile,omitempty" yaml:"reconcile"`
}

// ControlRef maps a check or policy to a framework control.
type ControlRef struct {
	Framework string `json:"framework" yaml:"framework"`
	Control   string `json:"control" yaml:"control"`
	Strength  string `json:"strength" yaml:"strength"`
}

// Framework is a catalog of controls.
type Framework struct {
	ID          string    `json:"id" yaml:"id"`
	Name        string    `json:"name" yaml:"name"`
	Version     string    `json:"version" yaml:"version"`
	Origin      string    `json:"origin" yaml:"-"`
	Description string    `json:"description" yaml:"description"`
	Controls    []Control `json:"controls" yaml:"controls"`
}

// Control is one control of a framework, with its state over the visible
// assets when read through the API.
type Control struct {
	Control  string   `json:"control" yaml:"control"`
	Title    string   `json:"title" yaml:"title"`
	Parent   string   `json:"parent,omitempty" yaml:"parent"`
	Manual   bool     `json:"manual" yaml:"manual"`
	State    string   `json:"state,omitempty" yaml:"-"`
	Checks   []string `json:"checks,omitempty" yaml:"-"`
	Passed   int      `json:"passed" yaml:"-"`
	Failed   int      `json:"failed" yaml:"-"`
	Waived   int      `json:"waived" yaml:"-"`
	Evidence []Manual `json:"evidence,omitempty" yaml:"-"`
}

// Manual is evidence a person recorded for a manual control and period.
type Manual struct {
	Period   string `json:"period"`
	Evidence string `json:"evidence"`
	Link     string `json:"link"`
	Actor    string `json:"actor"`
	At       string `json:"at"`
}

// Benchmark is a named set of checks for one asset kind.
type Benchmark struct {
	ID      string         `json:"id" yaml:"id"`
	Name    string         `json:"name" yaml:"name"`
	Asset   string         `json:"assetKind" yaml:"asset"`
	Source  string         `json:"source" yaml:"source"`
	Extends string         `json:"extends,omitempty" yaml:"extends"`
	Checks  []string       `json:"checks" yaml:"checks"`
	Params  map[string]any `json:"params" yaml:"params"`
	Origin  string         `json:"origin" yaml:"-"`
}

type catalogFile struct {
	Frameworks []Framework `yaml:"frameworks"`
	Checks     []Check     `yaml:"checks"`
	Benchmarks []Benchmark `yaml:"benchmarks"`
}

// Catalog is the built-in content.
type Catalog struct {
	Frameworks []Framework
	Checks     map[string]Check
	Benchmarks []Benchmark
}

var assetKinds = []string{"server", "container", "stack", "k8s-cluster", "k8s-workload", "endpoint", "sync", "fleet", "workspace", "domain"}

// parseMapping reads "<framework> <control> [direct|partial]".
func parseMapping(s string) (ControlRef, error) {
	f := strings.Fields(s)
	if len(f) < 2 || len(f) > 3 {
		return ControlRef{}, fmt.Errorf("mapping %q is not \"<framework> <control> [strength]\"", s)
	}
	r := ControlRef{Framework: f[0], Control: f[1], Strength: "direct"}
	if len(f) == 3 {
		r.Strength = f[2]
	}
	if r.Strength != "direct" && r.Strength != "partial" {
		return r, fmt.Errorf("mapping %q has an unknown strength", s)
	}
	return r, nil
}

// LoadCatalog parses and validates the embedded catalog: every expression
// compiles, every mapping names a known control, every benchmark names
// known checks of its asset kind.
func LoadCatalog() (Catalog, error) {
	c := Catalog{Checks: map[string]Check{}}
	entries, err := catalogFS.ReadDir("catalog")
	if err != nil {
		return c, err
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	controls := map[string]bool{}
	var checks []Check
	for _, name := range names {
		data, err := catalogFS.ReadFile("catalog/" + name)
		if err != nil {
			return c, err
		}
		var f catalogFile
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err = dec.Decode(&f); err != nil {
			return c, fmt.Errorf("%s: %w", name, err)
		}
		for _, fw := range f.Frameworks {
			fw.Origin = "builtin"
			for _, ctl := range fw.Controls {
				controls[fw.ID+" "+ctl.Control] = true
			}
			c.Frameworks = append(c.Frameworks, fw)
		}
		checks = append(checks, f.Checks...)
		c.Benchmarks = append(c.Benchmarks, f.Benchmarks...)
	}
	for _, ch := range checks {
		if ch.Source == "" {
			ch.Source = "builtin"
		}
		if strings.HasPrefix(ch.ID, "tls.") {
			ch.Source = "tls"
		}
		if _, dup := c.Checks[ch.ID]; dup {
			return c, fmt.Errorf("check %s is defined twice", ch.ID)
		}
		if !slices.Contains(severities, ch.Severity) || ch.Title == "" || !slices.Contains(assetKinds, ch.Asset) {
			return c, fmt.Errorf("check %s needs a title, a severity and a known asset kind", ch.ID)
		}
		if ch.Source == "builtin" || ch.Source == "tls" {
			if _, err := Compile(ch.Expr, "bool"); err != nil {
				return c, fmt.Errorf("check %s: %w", ch.ID, err)
			}
			if ch.Applies != "" {
				if _, err := Compile(ch.Applies, "bool"); err != nil {
					return c, fmt.Errorf("check %s applies: %w", ch.ID, err)
				}
			}
			if ch.Evidence != "" {
				if _, err := Compile(ch.Evidence, ""); err != nil {
					return c, fmt.Errorf("check %s evidence: %w", ch.ID, err)
				}
			}
		}
		for _, raw := range ch.Mappings {
			ref, err := parseMapping(raw)
			if err != nil {
				return c, fmt.Errorf("check %s: %w", ch.ID, err)
			}
			if !controls[ref.Framework+" "+ref.Control] {
				return c, fmt.Errorf("check %s maps to unknown control %s %s", ch.ID, ref.Framework, ref.Control)
			}
			ch.Controls = append(ch.Controls, ref)
		}
		ch.Version = 1
		c.Checks[ch.ID] = ch
	}
	byID := map[string]*Benchmark{}
	for i := range c.Benchmarks {
		b := &c.Benchmarks[i]
		b.Origin = "builtin"
		if b.Source == "" {
			b.Source = "builtin"
		}
		if b.Params == nil {
			b.Params = map[string]any{}
		}
		byID[b.ID] = b
	}
	for i := range c.Benchmarks {
		b := &c.Benchmarks[i]
		if b.Extends != "" {
			base, ok := byID[b.Extends]
			if !ok {
				return c, fmt.Errorf("benchmark %s extends unknown %s", b.ID, b.Extends)
			}
			b.Checks = append(slices.Clone(base.Checks), b.Checks...)
			for k, v := range base.Params {
				if _, set := b.Params[k]; !set {
					b.Params[k] = v
				}
			}
		}
		for _, id := range b.Checks {
			ch, ok := c.Checks[id]
			if !ok || ch.Asset != b.Asset {
				return c, fmt.Errorf("benchmark %s names unknown check %s or one for another asset kind", b.ID, id)
			}
		}
	}
	return c, nil
}

var builtin = func() Catalog {
	c, err := LoadCatalog()
	if err != nil {
		panic("compliance catalog: " + err.Error())
	}
	return c
}()

// loadCatalog writes the built-in catalog into the database, replacing the
// built-in rows of earlier versions and keeping imported frameworks.
func loadCatalog(ctx context.Context, tx pgx.Tx) error {
	for _, fw := range builtin.Frameworks {
		if _, err := tx.Exec(ctx, `INSERT INTO compliance_frameworks(id,name,version,origin,description) VALUES($1,$2,$3,'builtin',$4)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,version=excluded.version,description=excluded.description,updated_at=now() WHERE compliance_frameworks.origin='builtin'`,
			fw.ID, fw.Name, fw.Version, fw.Description); err != nil {
			return err
		}
		ids := []string{}
		for i, ctl := range fw.Controls {
			ids = append(ids, ctl.Control)
			if _, err := tx.Exec(ctx, `INSERT INTO compliance_controls(framework_id,control,title,parent,sort,manual) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(framework_id,control) DO UPDATE SET title=excluded.title,parent=excluded.parent,sort=excluded.sort,manual=excluded.manual`, fw.ID, ctl.Control, ctl.Title, ctl.Parent, i, ctl.Manual); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM compliance_controls WHERE framework_id=$1 AND NOT control=ANY($2)`, fw.ID, ids); err != nil {
			return err
		}
	}
	ids := []string{}
	for _, ch := range builtin.Checks {
		ids = append(ids, ch.ID)
		def := map[string]any{"facts": ch.Facts, "applies": ch.Applies, "expr": ch.Expr, "evidence": ch.Evidence, "level": ch.Level}
		if _, err := tx.Exec(ctx, `INSERT INTO compliance_checks(id,source,asset_kind,title,rationale,severity,definition,fix,version,retired) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,false)
 ON CONFLICT(id) DO UPDATE SET source=excluded.source,asset_kind=excluded.asset_kind,title=excluded.title,rationale=excluded.rationale,severity=excluded.severity,
 definition=excluded.definition,fix=excluded.fix,retired=false,
 version=CASE WHEN compliance_checks.definition IS DISTINCT FROM excluded.definition THEN compliance_checks.version+1 ELSE compliance_checks.version END`,
			ch.ID, ch.Source, ch.Asset, ch.Title, ch.Rationale, ch.Severity, jsonb(def), jsonb(ch.Fix)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM compliance_check_controls WHERE check_id=$1`, ch.ID); err != nil {
			return err
		}
		for _, ref := range ch.Controls {
			if _, err := tx.Exec(ctx, `INSERT INTO compliance_check_controls VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, ch.ID, ref.Framework, ref.Control, ref.Strength); err != nil {
				return err
			}
		}
	}
	// Checks a tool reported (lynis.*, openscap.*, kube-bench.*) stay; built-in
	// checks removed from the catalog are retired, keeping their history.
	if _, err := tx.Exec(ctx, `UPDATE compliance_checks SET retired=true WHERE source IN ('builtin','tls','drift') AND NOT id=ANY($1)`, ids); err != nil {
		return err
	}
	for _, b := range builtin.Benchmarks {
		if _, err := tx.Exec(ctx, `INSERT INTO compliance_benchmarks(id,name,asset_kind,origin,source,checks,params) VALUES($1,$2,$3,'builtin',$4,$5,$6)
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,asset_kind=excluded.asset_kind,source=excluded.source,checks=excluded.checks,params=excluded.params,
 version=CASE WHEN compliance_benchmarks.checks IS DISTINCT FROM excluded.checks THEN compliance_benchmarks.version+1 ELSE compliance_benchmarks.version END`,
			b.ID, b.Name, b.Asset, b.Source, b.Checks, jsonb(b.Params)); err != nil {
			return err
		}
	}
	return nil
}
