package compliance

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// Plugin fact collectors and check bundles (plugin API 6 item 51,
// decision Q11). A plugin declares fact families ("<plugin>.<name>"),
// checks over them and benchmarks of those checks. Core type-checks the
// checks at install (ValidatePluginBundle), keeps the installed bundles
// in step with the plugins module (SyncPlugins, through PluginBundles)
// and, when a scan needs a plugin's family, asks the plugin for it
// through PluginFacts. A check reads only its own plugin's families.

// PluginBundle is what one plugin contributes.
type PluginBundle struct {
	Plugin     string
	Checks     []Check
	Benchmarks []Benchmark
}

// pluginAssetKinds are the asset kinds a plugin check may be about and
// Core scans.
var pluginAssetKinds = []string{"domain", "server", "endpoint"}

// ValidatePluginBundle checks a plugin's checks and benchmarks: IDs under
// the plugin's own prefix, known asset kinds and severities, facts from
// its own families only, and expressions that compile.
func ValidatePluginBundle(b PluginBundle) error {
	prefix := b.Plugin + "."
	if b.Plugin == "" || strings.ContainsAny(b.Plugin, ". ") {
		return errors.New("compliance: the plugin ID is not usable as a prefix")
	}
	ids := map[string]bool{}
	for _, ch := range b.Checks {
		if !strings.HasPrefix(ch.ID, prefix) || len(ch.ID) > 120 {
			return fmt.Errorf("compliance check %s must start with %s", ch.ID, prefix)
		}
		if ids[ch.ID] {
			return fmt.Errorf("compliance check %s is declared twice", ch.ID)
		}
		ids[ch.ID] = true
		if !slices.Contains(pluginAssetKinds, ch.Asset) && !strings.HasPrefix(ch.Asset, "plugin:"+b.Plugin+":") {
			return fmt.Errorf("compliance check %s: asset kind %q is not domain, server, endpoint or one of the plugin's own types", ch.ID, ch.Asset)
		}
		if !slices.Contains(severities, ch.Severity) || ch.Title == "" {
			return fmt.Errorf("compliance check %s needs a title and a severity", ch.ID)
		}
		if len(ch.Facts) == 0 {
			return fmt.Errorf("compliance check %s reads no fact family", ch.ID)
		}
		for _, f := range ch.Facts {
			if !strings.HasPrefix(f, prefix) {
				return fmt.Errorf("compliance check %s may read only %s* fact families, not %s", ch.ID, prefix, f)
			}
		}
		if _, err := Compile(ch.Expr, "bool"); err != nil {
			return fmt.Errorf("compliance check %s: %w", ch.ID, err)
		}
		if ch.Applies != "" {
			if _, err := Compile(ch.Applies, "bool"); err != nil {
				return fmt.Errorf("compliance check %s applies: %w", ch.ID, err)
			}
		}
		if ch.Evidence != "" {
			if _, err := Compile(ch.Evidence, ""); err != nil {
				return fmt.Errorf("compliance check %s evidence: %w", ch.ID, err)
			}
		}
		for _, raw := range ch.Mappings {
			if _, err := parseMapping(raw); err != nil {
				return fmt.Errorf("compliance check %s: %w", ch.ID, err)
			}
		}
	}
	for _, bm := range b.Benchmarks {
		if !strings.HasPrefix(bm.ID, prefix) || bm.Name == "" {
			return fmt.Errorf("compliance benchmark %s must start with %s and have a name", bm.ID, prefix)
		}
		for _, id := range bm.Checks {
			if !ids[id] {
				return fmt.Errorf("compliance benchmark %s lists %s, which the plugin does not declare", bm.ID, id)
			}
		}
	}
	return nil
}

// pluginChecks are the installed plugins' checks by ID.
var pluginChecks sync.Map

// lookupCheck finds a built-in or an installed plugin's check.
func lookupCheck(id string) (Check, bool) {
	if ch, ok := builtin.Checks[id]; ok {
		return ch, true
	}
	if v, ok := pluginChecks.Load(id); ok {
		return v.(Check), true
	}
	return Check{}, false
}

// pluginOf is the plugin a family or check ID belongs to, or "".
func pluginOf(id string) string {
	plugin, _, ok := strings.Cut(id, ".")
	if !ok {
		return ""
	}
	if _, isPlugin := pluginFamilies.Load(plugin); !isPlugin {
		return ""
	}
	return plugin
}

// pluginFamilies are the IDs of plugins whose bundles are installed.
var pluginFamilies sync.Map

// SyncPlugins replaces the stored plugin checks and benchmarks with the
// installed plugins' bundles (PluginBundles); a plugin's that are gone are
// retired, keeping their findings' history.
func (m *Module) SyncPlugins(ctx context.Context) error {
	if m.PluginBundles == nil {
		return nil
	}
	bundles, err := m.PluginBundles(ctx)
	if err != nil {
		return err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	checks, benches, plugins := []string{}, []string{}, map[string]bool{}
	for _, b := range bundles {
		if ValidatePluginBundle(b) != nil {
			continue
		}
		plugins[b.Plugin] = true
		for _, ch := range b.Checks {
			ch.Source = "plugin"
			for _, raw := range ch.Mappings {
				if ref, err := parseMapping(raw); err == nil {
					ch.Controls = append(ch.Controls, ref)
				}
			}
			checks = append(checks, ch.ID)
			def := map[string]any{"facts": ch.Facts, "applies": ch.Applies, "expr": ch.Expr, "evidence": ch.Evidence, "plugin": b.Plugin}
			if _, err := tx.Exec(ctx, `INSERT INTO compliance_checks(id,source,asset_kind,title,rationale,severity,definition,fix,version,retired) VALUES($1,'plugin',$2,$3,$4,$5,$6,$7,1,false)
 ON CONFLICT(id) DO UPDATE SET source='plugin',asset_kind=excluded.asset_kind,title=excluded.title,rationale=excluded.rationale,severity=excluded.severity,
 definition=excluded.definition,fix=excluded.fix,retired=false,
 version=CASE WHEN compliance_checks.definition IS DISTINCT FROM excluded.definition THEN compliance_checks.version+1 ELSE compliance_checks.version END`,
				ch.ID, ch.Asset, ch.Title, ch.Rationale, ch.Severity, jsonb(def), jsonb(ch.Fix)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM compliance_check_controls WHERE check_id=$1`, ch.ID); err != nil {
				return err
			}
			for _, ref := range ch.Controls {
				// Only controls of a framework Core knows are kept.
				if _, err := tx.Exec(ctx, `INSERT INTO compliance_check_controls SELECT $1,$2,$3,$4 WHERE EXISTS(SELECT 1 FROM compliance_controls WHERE framework_id=$2 AND control=$3)
 ON CONFLICT DO NOTHING`, ch.ID, ref.Framework, ref.Control, ref.Strength); err != nil {
					return err
				}
			}
			ch.Version = 1
			pluginChecks.Store(ch.ID, ch)
		}
		for _, bm := range b.Benchmarks {
			benches = append(benches, bm.ID)
			if _, err := tx.Exec(ctx, `INSERT INTO compliance_benchmarks(id,name,asset_kind,origin,source,checks,params) VALUES($1,$2,$3,'plugin','plugin',$4,'{}')
 ON CONFLICT(id) DO UPDATE SET name=excluded.name,asset_kind=excluded.asset_kind,checks=excluded.checks,
 version=CASE WHEN compliance_benchmarks.checks IS DISTINCT FROM excluded.checks THEN compliance_benchmarks.version+1 ELSE compliance_benchmarks.version END
 WHERE compliance_benchmarks.origin='plugin'`, bm.ID, bm.Name, bm.Asset, bm.Checks); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE compliance_checks SET retired=true WHERE source='plugin' AND NOT id=ANY($1)`, checks); err != nil {
		return err
	}
	// A removed plugin's benchmarks go unless an assignment still uses one;
	// those keep their row with no checks, so scans of them find nothing.
	if _, err := tx.Exec(ctx, `UPDATE compliance_benchmarks SET checks='{}' WHERE origin='plugin' AND NOT id=ANY($1)`, benches); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM compliance_benchmarks b WHERE origin='plugin' AND NOT id=ANY($1)
 AND NOT EXISTS(SELECT 1 FROM compliance_assignments a WHERE a.benchmark_id=b.id)`, benches); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	pluginChecks.Range(func(k, _ any) bool {
		if !slices.Contains(checks, k.(string)) {
			pluginChecks.Delete(k)
		}
		return true
	})
	pluginFamilies.Range(func(k, _ any) bool {
		if !plugins[k.(string)] {
			pluginFamilies.Delete(k)
		}
		return true
	})
	for p := range plugins {
		pluginFamilies.Store(p, true)
	}
	return nil
}

// splitFamilies separates the families an agent collects from those a
// plugin answers.
func splitFamilies(need []string) (agent, plugin []string) {
	for _, f := range need {
		if pluginOf(f) != "" {
			plugin = append(plugin, f)
		} else {
			agent = append(agent, f)
		}
	}
	return agent, plugin
}

// addPluginFacts asks the plugins for their families about an asset and
// adds them to facts; a family that fails is recorded in errs, so its
// checks are errors, never passes.
func (m *Module) addPluginFacts(ctx context.Context, assetKey string, need []string, facts map[string]any, errs map[string]string) {
	for _, f := range need {
		if m.PluginFacts == nil {
			errs[f] = "Plugin facts are unavailable"
			continue
		}
		v, err := m.PluginFacts(ctx, pluginOf(f), f, assetKey)
		if err != nil {
			errs[f] = err.Error()
			continue
		}
		if v != nil {
			facts[f] = integers(plain(v))
		}
	}
}

// pluginView is what a plugin check reads as facts: its one family's
// value, or its families by name without the plugin's prefix. ok is false
// when none of them was answered.
func pluginView(families []string, facts map[string]any) (any, bool) {
	if len(families) == 1 {
		v, ok := facts[families[0]]
		return v, ok
	}
	out := map[string]any{}
	for _, f := range families {
		if v, ok := facts[f]; ok {
			_, name, _ := strings.Cut(f, ".")
			out[name] = v
		}
	}
	return out, len(out) > 0
}
