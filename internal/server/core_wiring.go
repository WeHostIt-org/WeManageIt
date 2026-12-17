package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/compliance"
	"wemanageit/internal/modules/incidents"
	"wemanageit/internal/modules/inventory"
	"wemanageit/internal/modules/observability"
	"wemanageit/internal/modules/plugins"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/telemetry/ingest"
	"wemanageit/internal/telemetry/model"
)

// coreFeatures connects the features that were built side by side
// (plugin API 6, the inventory, compliance, incidents, search and the
// Observe workspace). Each left hooks for the others; wire sets them once
// every module exists, before any of them starts.
type coreFeatures struct {
	plugins       *plugins.Module
	observability *observability.Module
	inventory     *inventory.Module
	compliance    *compliance.Module
	incidents     *incidents.Module
	auth          *auth.Module
	search        *search.Module
	db            *pgxpool.Pool
}

func (f coreFeatures) wire() {
	f.pluginsObservability()
	f.pluginsInventory()
	f.pluginsCompliance()
	f.pluginsIncidents()
	f.inventoryCompliance()
	f.inventoryIncidents()
	f.searchLogs()
	f.searchProviders()
}

// pluginsObservability lets plugins write logs and metrics to the Observe
// workspace (API 6 items 7 and 16), and lets a Core data source use a
// plugin connection's credentials (item 18, Observability decision Q6).
func (f coreFeatures) pluginsObservability() {
	p, o := f.plugins, f.observability
	p.Links = o.LinkedTo
	p.Host.Telemetry = func(ctx context.Context, b plugins.TelemetryBatch) error {
		return o.WriteFor(ctx, b.Source, b.Workspace, pluginBatch(b))
	}
	o.PluginSecret = p.SharedSecret
	o.PluginCanUse = p.CanUseConnection
}

// pluginBatch converts what a plugin wrote into the writer's batch; the
// writer stamps the reserved labels (source and tenant) itself.
func pluginBatch(b plugins.TelemetryBatch) ingest.Batch {
	var out ingest.Batch
	labels := func(own map[string]string) model.Labels {
		all := make(map[string]string, len(own)+len(b.Labels))
		for k, v := range own {
			all[k] = v
		}
		for k, v := range b.Labels {
			all[k] = v
		}
		return model.FromMap(all)
	}
	for _, l := range b.Logs {
		at := l.T
		if at.IsZero() {
			at = time.Now()
		}
		out.Logs = append(out.Logs, model.LogLine{T: at.UnixNano(), Labels: labels(l.Labels), Severity: strings.ToLower(l.Level), Body: l.Body})
	}
	typed := map[string]bool{}
	for _, s := range b.Series {
		at := s.T
		if at.IsZero() {
			at = time.Now()
		}
		ls := labels(s.Labels).With(model.MetricName, s.Name)
		out.Series = append(out.Series, model.Series{Labels: ls, Samples: []model.Sample{{T: at.UnixMilli(), V: s.Value}}})
		if s.Type != "" && !typed[s.Name] {
			typed[s.Name] = true
			out.Metadata = append(out.Metadata, ingest.Metadata{Metric: s.Name, Type: s.Type})
		}
	}
	return out
}

// pluginsInventory makes plugin assets and relations (contributes.assets,
// API 6 item 5) a source of the inventory per plugin connection.
func (f coreFeatures) pluginsInventory() {
	f.plugins.Host.Assets = pluginAssets{f.inventory}
}

// pluginAssets is the inventory's plugin intake in the plugins module's
// terms (the contribution as JSON, the collector's report as JSON).
type pluginAssets struct{ inv *inventory.Module }

func (a pluginAssets) contribution(raw json.RawMessage) (inventory.PluginContribution, error) {
	var c inventory.PluginContribution
	err := json.Unmarshal(raw, &c)
	return c, err
}

func (a pluginAssets) ValidateAssets(raw json.RawMessage) error {
	c, err := a.contribution(raw)
	if err != nil {
		return err
	}
	return inventory.ValidateContribution(c)
}

func (a pluginAssets) RegisterAssets(raw json.RawMessage, connection string, collect func(ctx context.Context, cursor string) (json.RawMessage, error)) error {
	c, err := a.contribution(raw)
	if err != nil {
		return err
	}
	return a.inv.RegisterPlugin(c, connection, func(ctx context.Context, cursor string) (inventory.PluginReport, error) {
		var r inventory.PluginReport
		out, err := collect(ctx, cursor)
		if err == nil {
			err = json.Unmarshal(out, &r)
		}
		return r, err
	})
}

func (a pluginAssets) UnregisterAssets(ctx context.Context, plugin, connection string) {
	a.inv.UnregisterPlugin(ctx, plugin, connection)
}

// pluginsCompliance runs plugins' compliance checks over their fact
// families (API 6 item 51, Compliance decision Q11): checks are
// type-checked at install, the installed bundles are read before each
// scan, and a scan asks the plugin for its families.
func (f coreFeatures) pluginsCompliance() {
	f.plugins.Host.ComplianceCheck = func(mf *pluginkit.Manifest) error {
		return compliance.ValidatePluginBundle(complianceBundle(mf))
	}
	f.compliance.PluginFacts = f.plugins.ComplianceFacts
	f.compliance.PluginBundles = func(ctx context.Context) ([]compliance.PluginBundle, error) {
		list, err := f.plugins.Plugins(ctx)
		if err != nil {
			return nil, err
		}
		out := []compliance.PluginBundle{}
		for i := range list {
			if b := complianceBundle(&list[i].Manifest); len(b.Checks) > 0 {
				out = append(out, b)
			}
		}
		return out, nil
	}
}

// complianceBundle is a manifest's compliance checks and benchmarks in
// the compliance module's terms.
func complianceBundle(mf *pluginkit.Manifest) compliance.PluginBundle {
	b := compliance.PluginBundle{Plugin: mf.ID}
	if mf.API < 6 || mf.Contributes == nil {
		return b
	}
	for _, c := range mf.Contributes.ComplianceChecks {
		ch := compliance.Check{ID: c.ID, Source: "plugin", Asset: c.AssetKind, Severity: c.Severity, Title: c.Title, Rationale: c.Rationale,
			Facts: c.Facts, Applies: c.Applies, Expr: c.Expr, Evidence: c.Evidence, Mappings: c.Controls}
		if c.Fix != nil {
			ch.Fix.Text = c.Fix.Text
		}
		b.Checks = append(b.Checks, ch)
	}
	for _, bm := range mf.Contributes.ComplianceBenchmarks {
		b.Benchmarks = append(b.Benchmarks, compliance.Benchmark{ID: bm.ID, Name: bm.Name, Asset: bm.AssetKind, Checks: bm.Checks})
	}
	return b
}

// pluginsIncidents lets a plugin's alerts acknowledged in its own service
// acknowledge the incidents they raised (API 6 item 4), and checks that
// whoever saves a workspace connection may run things on the servers its
// agent fields name.
func (f coreFeatures) pluginsIncidents() {
	f.plugins.Host.Acknowledge = f.incidents.AcknowledgeAlert
	f.plugins.Host.CanUseServer = func(ctx context.Context, environmentID string) bool {
		u := platform.ContextUser(ctx)
		return u.ID != "" && f.auth.CanExecute(ctx, u.ID, "server", environmentID)
	}
}

// inventoryCompliance shares the inventory's view of assets with
// Compliance (owner, project label, stage, criticality and relations, for
// selectors and scores: Compliance decision Q2) and counts compliance
// findings and drift in the inventory's health and impact.
func (f coreFeatures) inventoryCompliance() {
	inv, c := f.inventory, f.compliance
	c.Inventory = func(ctx context.Context, key string) (compliance.AssetInfo, bool) {
		a, err := inv.Describe(ctx, key)
		if err != nil {
			return compliance.AssetInfo{}, false
		}
		out := compliance.AssetInfo{Name: a.Name, Owner: a.OwnerGroup, Project: a.ProjectName, Stage: a.Stage, Criticality: a.EffectiveCriticality, Tags: a.Tags}
		if rel, err := inv.Relations(ctx, key, 2, nil); err == nil {
			for _, r := range rel {
				out.Relations = append(out.Relations, r.Key)
			}
		}
		return out, true
	}
	inv.Findings = func(ctx context.Context, keys []string) map[string]inventory.FindingCounts {
		counts, _ := c.Findings(ctx, keys)
		out := make(map[string]inventory.FindingCounts, len(counts))
		for k, n := range counts {
			out[k] = inventory.FindingCounts{Critical: n.Critical, High: n.High, Medium: n.Medium, Low: n.Low, Drift: n.Drift}
		}
		return out
	}
}

// inventoryIncidents links incidents to the service map: an incident's
// resources are inventory assets (owner team, project, stage), its impact
// is what depends on them as the viewer may see it, and the inventory
// shows open incidents and who is on call for an asset's owner group.
func (f coreFeatures) inventoryIncidents() {
	inv, in := f.inventory, f.incidents
	assets := func(ctx context.Context, keys []string) (map[string]incidents.Asset, error) {
		list, err := inv.AssetsFor(ctx, keys)
		if err != nil {
			return nil, err
		}
		out := make(map[string]incidents.Asset, len(list))
		for k, a := range list {
			out[k] = incidents.Asset{ID: a.ID, Key: a.Key, Kind: a.Kind, Name: a.Name, OwnerGroup: a.OwnerGroup, Stage: a.Stage, Project: a.ProjectName}
		}
		return out, nil
	}
	// AssetsFor takes asset IDs as well as keys.
	in.Assets, in.AssetsByID = assets, assets
	in.Impact = func(r *http.Request, ids []string) (any, error) { return inv.ImpactFor(r, ids, "down") }
	inv.Incidents = func(ctx context.Context, ids []string) map[string][]inventory.IncidentRef {
		open, err := in.Incidents(ctx, ids)
		if err != nil {
			return nil
		}
		out := make(map[string][]inventory.IncidentRef, len(open))
		for id, list := range open {
			for _, i := range list {
				out[id] = append(out[id], inventory.IncidentRef{ID: i.ID, Number: "INC-" + strconv.FormatInt(i.Number, 10), Title: i.Title, Severity: incidentLevel(i.Severity)})
			}
		}
		return out
	}
	inv.OnCall = func(ctx context.Context, group string) []string {
		people, err := in.OnCall(ctx, group)
		if err != nil {
			return nil
		}
		names := make([]string, 0, len(people))
		for _, p := range people {
			names = append(names, p.Name)
		}
		return names
	}
}

// incidentLevel is an incident severity as an alert level, for the
// inventory's timeline: SEV1 and SEV2 are critical, SEV3 a warning.
func incidentLevel(severity int) string {
	switch {
	case severity <= 2:
		return "critical"
	case severity == 3:
		return "warning"
	}
	return "info"
}

// searchLogs makes Search's in:logs read the Observe workspace's log store
// (Observability Q13) instead of Core's service logs alone.
func (f coreFeatures) searchLogs() {
	f.search.Logs = observeLogs{engine: f.observability.Engine, db: f.db}
}

// searchProviders makes incidents, compliance findings and inventory
// assets searchable: in:oncall (Incidents; in:incidents stays the status
// pages' incidents), in:findings, is:drifted and has:finding on servers,
// stacks and containers, and the inventory's assets as the asset type.
// Each re-checks what the caller may read with its own module's rules.
func (f coreFeatures) searchProviders() {
	s := f.search
	before := func(q search.TextQuery) (time.Time, string) { return q.After.At, q.After.ID }
	s.RegisterTextSource(&search.TextSource{Name: "oncall", Label: "Incidents",
		Fields: []search.Field{{Name: "state", Kind: "enum"}, {Name: "severity", Kind: "number"}},
		Search: func(ctx context.Context, sc *search.Scope, q search.TextQuery) ([]search.TextItem, error) {
			r := sc.Request()
			if r == nil {
				return nil, nil
			}
			at, id := before(q)
			var beforeAt *time.Time
			if !at.IsZero() {
				beforeAt = &at
			}
			hits, err := f.incidents.SearchText(r, q.Words, &q.From, &q.To, beforeAt, id, q.Limit)
			if err != nil {
				return nil, err
			}
			out := make([]search.TextItem, 0, len(hits))
			for _, h := range hits {
				n := strconv.FormatInt(h.Number, 10)
				out = append(out, search.TextItem{Source: "oncall", ID: h.ID, At: h.At, Title: "INC-" + n + " " + h.Title, Line: h.Snippet, Level: incidentLevel(h.Severity),
					Fields: map[string]string{"state": h.State, "severity": "SEV" + strconv.Itoa(h.Severity)}, Link: "#incident/" + n})
			}
			return out, nil
		}})
	s.RegisterTextSource(&search.TextSource{Name: "findings", Label: "Compliance findings",
		Fields: []search.Field{{Name: "severity", Kind: "enum"}, {Name: "state", Kind: "enum"}, {Name: "check", Kind: "keyword"}},
		Search: func(ctx context.Context, sc *search.Scope, q search.TextQuery) ([]search.TextItem, error) {
			r := sc.Request()
			if r == nil {
				return nil, nil
			}
			at, id := before(q)
			hits, err := f.compliance.SearchFindings(r, q.Words, q.From, q.To, at, id, q.Limit)
			if err != nil {
				return nil, err
			}
			out := make([]search.TextItem, 0, len(hits))
			for _, h := range hits {
				it := search.TextItem{Source: "findings", ID: h.ID, At: h.At, Title: h.Title, Line: h.AssetName + " · " + h.Check, Level: findingLevel(h.Severity),
					Fields: map[string]string{"severity": h.Severity, "state": h.State, "check": h.Check, "asset": h.Asset}, Link: "#Compliance"}
				if h.Environment != "" {
					it.Server = &search.Ref{Type: "server", ID: h.Environment}
				}
				out = append(out, it)
			}
			return out, nil
		}})
	s.Annotate(func(ctx context.Context, docs []search.Doc) {
		keys := make([]string, len(docs))
		for i, d := range docs {
			keys[i] = complianceKey(d)
		}
		drifted, findings := f.compliance.Flags(ctx, keys)
		for i := range docs {
			if drifted[keys[i]] {
				docs[i].Facets["drifted"] = "yes"
			}
			if findings[keys[i]] {
				docs[i].Facets["finding"] = "yes"
			}
		}
	}, "drifted", "finding")
	s.Register(&search.Type{Name: "asset", Label: "Inventory", Icon: "boxes", Weight: 0.7, Paths: []string{"/api/inventory"},
		Fields: []search.Field{{Name: "kind", Kind: "keyword", Facet: true, Label: "Kind"}, {Name: "state", Kind: "enum", Facet: true, Label: "State"},
			{Name: "identifier", Kind: "keyword", Label: "Identifier"}},
		Load: func(ctx context.Context, ids []string) ([]search.Doc, error) {
			return inventoryDocs(ctx, f.inventory, ids)
		},
		Visible: func(ctx context.Context, sc *search.Scope, ids []string) map[string]bool {
			if sc.All {
				out := make(map[string]bool, len(ids))
				for _, id := range ids {
					out[id] = true
				}
				return out
			}
			return f.inventory.Readable(ctx, sc.User, ids)
		}})
}

// complianceKey is the compliance asset key of a search document, or "".
func complianceKey(d search.Doc) string {
	switch d.Type {
	case "server":
		return compliance.ServerKey(d.ID)
	case "stack":
		return compliance.StackKey(d.ID)
	case "container":
		if env, _, ok := strings.Cut(d.ID, "/"); ok {
			return compliance.ContainerKey(env, d.Name)
		}
	}
	return ""
}

// findingLevel is a finding severity as a level.
func findingLevel(severity string) string {
	switch severity {
	case "critical", "high":
		return "critical"
	case "medium":
		return "warning"
	}
	return "info"
}

// workspaceItem is Search's item key ("<kind>/<id>") of an inventory
// asset that is a workspace item, which folders can restrict, or "".
// Connection resources are "resource" items.
func workspaceItem(kind, key string) string {
	id, ok := strings.CutPrefix(key, kind+":")
	if !ok {
		return ""
	}
	switch kind {
	case "action", "flow", "app", "procedure", "schedule", "pipeline":
		return kind + "/" + id
	case "connection-resource":
		return "resource/" + id
	}
	return ""
}

// inventoryDocs reads inventory assets as search documents: every one
// when ids is nil. Removed assets leave the index. The ACL keys are a
// first filter (the server, stack, workspace item or workspace that guards
// the asset); Visible applies the inventory's own rules.
func inventoryDocs(ctx context.Context, inv *inventory.Module, ids []string) ([]search.Doc, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	out := []search.Doc{}
	since := time.Time{}
	for {
		page, err := inv.Documents(ctx, since, 5000)
		if err != nil {
			return nil, err
		}
		for _, a := range page {
			if a.State == "removed" || (ids != nil && !want[a.ID]) {
				continue
			}
			d := search.Doc{Type: "asset", ID: a.ID, Name: a.Name, Keywords: append([]string{a.Key}, a.Identifiers...), MinRole: "viewer", Grantable: true,
				Facets: map[string]any{"kind": a.Kind, "state": a.State}, Link: "#inventory/asset/" + a.ID, Source: "core"}
			for _, v := range a.Facts {
				d.Keywords = append(d.Keywords, v)
			}
			switch {
			case a.PermKind == "server" || a.PermKind == "stack" || a.PermKind == "swarm":
				d.ACLAny = []string{a.PermKind + "/" + a.PermID}
				d.Refs = []string{a.PermKind + "/" + a.PermID}
			case a.WorkspaceID != "" && workspaceItem(a.Kind, a.Key) != "":
				// A workspace item (an Action, a Flow) as its own document is
				// read: a restricted folder hides it from members.
				d.ACLAny = []string{"item/" + workspaceItem(a.Kind, a.Key)}
			case a.WorkspaceID != "":
				d.ACLAny = []string{"workspace/" + a.WorkspaceID}
			}
			out = append(out, d)
		}
		if len(page) < 5000 {
			return out, nil
		}
		since = page[len(page)-1].UpdatedAt
	}
}
