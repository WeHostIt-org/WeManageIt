package provider

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// harness speaks the plugin protocol to the provider as Terraform and
// OpenTofu do, with their checks, so the tests need neither.
type harness struct {
	t       *testing.T
	server  tfprotov6.ProviderServer
	schemas map[string]*tfprotov6.Schema
}

func newHarness(t *testing.T, url, key string) *harness {
	t.Helper()
	h := &harness{t: t, server: providerserver.NewProtocol6(New("test")())()}
	s, err := h.server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	h.ok("schema", s.Diagnostics)
	h.schemas = s.ResourceSchemas
	config := object(s.Provider, map[string]any{"url": url, "api_key": key}, nil)
	c, err := h.server.ConfigureProvider(context.Background(), &tfprotov6.ConfigureProviderRequest{Config: dynamic(t, s.Provider, config)})
	if err != nil {
		t.Fatal(err)
	}
	h.ok("configure", c.Diagnostics)
	return h
}

func problems(list []*tfprotov6.Diagnostic) string {
	out := []string{}
	for _, d := range list {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			out = append(out, d.Summary+": "+d.Detail)
		}
	}
	return strings.Join(out, "; ")
}

func (h *harness) ok(what string, list []*tfprotov6.Diagnostic) {
	h.t.Helper()
	if p := problems(list); p != "" {
		h.t.Fatalf("%s: %s", what, p)
	}
}

func dynamic(t *testing.T, s *tfprotov6.Schema, v tftypes.Value) *tfprotov6.DynamicValue {
	t.Helper()
	d, err := tfprotov6.NewDynamicValue(s.ValueType(), v)
	if err != nil {
		t.Fatal(err)
	}
	return &d
}

func undynamic(t *testing.T, s *tfprotov6.Schema, d *tfprotov6.DynamicValue) tftypes.Value {
	t.Helper()
	v, err := d.Unmarshal(s.ValueType())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// attributes are the parts of an object value; nil for a null one.
func attributes(v tftypes.Value) map[string]tftypes.Value {
	out := map[string]tftypes.Value{}
	if !v.IsNull() {
		_ = v.As(&out)
	}
	return out
}

func typed(t tftypes.Type, v any) tftypes.Value {
	switch x := v.(type) {
	case int:
		return tftypes.NewValue(t, big.NewFloat(float64(x)))
	case []string:
		list := []tftypes.Value{}
		for _, s := range x {
			list = append(list, tftypes.NewValue(tftypes.String, s))
		}
		return tftypes.NewValue(t, list)
	}
	return tftypes.NewValue(t, v)
}

// object is a configuration. Where fill is given, it supplies attributes
// the configuration leaves out.
func object(s *tfprotov6.Schema, config map[string]any, fill func(*tfprotov6.SchemaAttribute) tftypes.Value) tftypes.Value {
	out := map[string]tftypes.Value{}
	for _, a := range s.Block.Attributes {
		v, given := config[a.Name]
		switch {
		case given && (fill == nil || !a.WriteOnly):
			out[a.Name] = typed(a.Type, v)
		case fill != nil:
			out[a.Name] = fill(a)
		default:
			out[a.Name] = tftypes.NewValue(a.Type, nil)
		}
	}
	return tftypes.NewValue(s.ValueType(), out)
}

type state struct {
	value   tftypes.Value
	private []byte
}

func (h *harness) none(kind string) state {
	return state{value: tftypes.NewValue(h.schemas[kind].ValueType(), nil)}
}

// plan asks for a plan; replace names the attributes that force a new
// object.
func (h *harness) plan(kind string, prior state, config map[string]any) (planned state, replace []string) {
	h.t.Helper()
	s := h.schemas[kind]
	if s == nil {
		h.t.Fatalf("no resource %s", kind)
	}
	for name := range config {
		known := false
		for _, a := range s.Block.Attributes {
			known = known || a.Name == name
		}
		if !known {
			h.t.Fatalf("%s has no %s", kind, name)
		}
	}
	configured := object(s, config, nil)
	v, err := h.server.ValidateResourceConfig(context.Background(), &tfprotov6.ValidateResourceConfigRequest{
		TypeName: kind, Config: dynamic(h.t, s, configured), ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok("validate "+kind, v.Diagnostics)
	before := attributes(prior.value)
	proposed := object(s, config, func(a *tfprotov6.SchemaAttribute) tftypes.Value {
		if v, ok := before[a.Name]; ok && a.Computed {
			return v
		}
		return tftypes.NewValue(a.Type, nil)
	})
	p, err := h.server.PlanResourceChange(context.Background(), &tfprotov6.PlanResourceChangeRequest{TypeName: kind,
		PriorState: dynamic(h.t, s, prior.value), ProposedNewState: dynamic(h.t, s, proposed), Config: dynamic(h.t, s, configured), PriorPrivate: prior.private})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok("plan "+kind, p.Diagnostics)
	for _, r := range p.RequiresReplace {
		replace = append(replace, strings.Trim(strings.TrimPrefix(r.String(), "AttributeName("), `")`))
	}
	return state{undynamic(h.t, s, p.PlannedState), p.PlannedPrivate}, replace
}

func (h *harness) tryApply(kind string, prior state, config map[string]any) (state, string) {
	h.t.Helper()
	s := h.schemas[kind]
	planned, _ := h.plan(kind, prior, config)
	if !prior.value.IsNull() && planned.value.Equal(prior.value) {
		return prior, "" // no changes: Terraform does not apply
	}
	a, err := h.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{TypeName: kind,
		PriorState: dynamic(h.t, s, prior.value), PlannedState: dynamic(h.t, s, planned.value), Config: dynamic(h.t, s, object(s, config, nil)), PlannedPrivate: planned.private})
	if err != nil {
		h.t.Fatal(err)
	}
	next := state{undynamic(h.t, s, a.NewState), a.Private}
	if p := problems(a.Diagnostics); p != "" {
		return next, p
	}
	// What was planned must be what is there, as Terraform requires.
	got := attributes(next.value)
	for name, want := range attributes(planned.value) {
		if want.IsFullyKnown() && !want.Equal(got[name]) {
			h.t.Fatalf("%s.%s: planned %s, applied %s", kind, name, want, got[name])
		}
		if !got[name].IsFullyKnown() {
			h.t.Fatalf("%s.%s is unknown after apply", kind, name)
		}
	}
	return next, ""
}

// apply creates or changes an object, and requires that reading it back
// and planning again show no change.
func (h *harness) apply(kind string, prior state, config map[string]any) state {
	h.t.Helper()
	next, problem := h.tryApply(kind, prior, config)
	if problem != "" {
		h.t.Fatalf("apply %s: %s", kind, problem)
	}
	read := h.read(kind, next)
	h.same(kind+" after reading it back", next, read)
	again, replace := h.plan(kind, read, config)
	h.same(kind+" planned again", read, again)
	if len(replace) > 0 {
		h.t.Fatalf("%s: planning again replaces it for %v", kind, replace)
	}
	return read
}

func (h *harness) same(what string, a, b state) {
	h.t.Helper()
	x, y := attributes(a.value), attributes(b.value)
	if len(x) != len(y) {
		h.t.Fatalf("%s: the object is gone", what)
	}
	for name := range x {
		if !x[name].Equal(y[name]) {
			h.t.Fatalf("%s: %s changed from %s to %s", what, name, x[name], y[name])
		}
	}
}

func (h *harness) read(kind string, st state) state {
	h.t.Helper()
	s := h.schemas[kind]
	r, err := h.server.ReadResource(context.Background(), &tfprotov6.ReadResourceRequest{TypeName: kind, CurrentState: dynamic(h.t, s, st.value), Private: st.private})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok("read "+kind, r.Diagnostics)
	return state{undynamic(h.t, s, r.NewState), r.Private}
}

func (h *harness) imported(kind, id string) state {
	h.t.Helper()
	r, err := h.server.ImportResourceState(context.Background(), &tfprotov6.ImportResourceStateRequest{TypeName: kind, ID: id})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok("import "+kind, r.Diagnostics)
	return h.read(kind, state{undynamic(h.t, h.schemas[kind], r.ImportedResources[0].State), r.ImportedResources[0].Private})
}

func (h *harness) destroy(kind string, st state) {
	h.t.Helper()
	s := h.schemas[kind]
	a, err := h.server.ApplyResourceChange(context.Background(), &tfprotov6.ApplyResourceChangeRequest{TypeName: kind,
		PriorState: dynamic(h.t, s, st.value), PlannedState: dynamic(h.t, s, h.none(kind).value), Config: dynamic(h.t, s, h.none(kind).value), PlannedPrivate: st.private})
	if err != nil {
		h.t.Fatal(err)
	}
	h.ok("destroy "+kind, a.Diagnostics)
	if !undynamic(h.t, s, a.NewState).IsNull() {
		h.t.Fatalf("%s is still in the state", kind)
	}
}

func (st state) text(name string) string {
	var s string
	if v := attributes(st.value)[name]; v.IsKnown() && !v.IsNull() {
		_ = v.As(&s)
	}
	return s
}

func encoded(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// secretText is in every write-only value of the tests.
const secretText = "S3cret-example"

type dict = map[string]any

// example is a resource's life: created with first, changed to second.
type example struct {
	kind          string
	first, second map[string]any
	// needs names an environment variable a real Core test wants for it.
	needs string
	// importChanges are what a first plan after an import may change, as
	// the state had left them to the server.
	importID func(state) string
}

func examples() []example {
	rule := func(level int) string {
		return encoded([]any{dict{"refId": "A", "expr": "up == " + big.NewInt(int64(level)).String()}})
	}
	return []example{
		{kind: "wemanageit_agent_key", first: dict{"name": "tf-key", "days": 7, "tags": []string{"edge"}}},
		{kind: "wemanageit_flow",
			first:  dict{"name": "tf-flow", "description": "One", "graph": encoded(dict{"nodes": []any{}, "edges": []any{}})},
			second: dict{"name": "tf-flow", "description": "Two", "graph": encoded(dict{"nodes": []any{}, "edges": []any{}})}},
		{kind: "wemanageit_alert_rule",
			first:  dict{"title": "tf-rule", "group": encoded(dict{"name": "tf", "intervalSeconds": 60}), "queries": rule(0), "labels": encoded(dict{"team": "web"})},
			second: dict{"title": "tf-rule", "group": encoded(dict{"name": "tf", "intervalSeconds": 60}), "queries": rule(1), "for": "300s", "paused": true}},
		{kind: "wemanageit_alerter",
			first:  dict{"name": "tf-alerter", "kind": "webhook", "destination_wo": encoded(dict{"url": "https://hooks.example.com/" + secretText})},
			second: dict{"name": "tf-alerter", "kind": "webhook", "destination_wo": encoded(dict{"url": "https://hooks.example.com/" + secretText + "/2"}), "destination_wo_version": 2, "min_level": "critical"}},
		{kind: "wemanageit_monitor",
			first: dict{"name": "tf-monitor", "type": "http", "active": false, "spec": encoded(dict{"url": "https://shop.example.com"}),
				"secret_spec_wo": encoded(dict{"headers": dict{"X-Key": secretText}})},
			second: dict{"name": "tf-monitor", "type": "http", "active": false, "interval_seconds": 120, "spec": encoded(dict{"url": "https://shop.example.com/health"}),
				"secret_spec_wo": encoded(dict{"headers": dict{"X-Key": secretText}})}},
		{kind: "wemanageit_status_page",
			first:  dict{"slug": "tf-page", "title": "Example"},
			second: dict{"slug": "tf-page", "title": "Example Status", "published": true, "groups": encoded([]any{dict{"name": "Shop", "monitors": []any{}}})}},
		{kind: "wemanageit_shared_variable",
			first:  dict{"name": "TF_REGION", "value": "eu-west"},
			second: dict{"name": "TF_REGION", "secret_value_wo": secretText, "secret": true}},
		{kind: "wemanageit_section_policy",
			first:    dict{"scope": "instance", "modes": encoded(dict{"cost": "hidden"})},
			second:   dict{"scope": "instance", "modes": encoded(dict{"cost": "choice"})},
			importID: func(state) string { return "instance" }},
		{kind: "wemanageit_group", needs: "WMI_TEST_ACCESS",
			first:  dict{"name": "tf-group"},
			second: dict{"name": "tf-group-2", "description": "Web team", "role": "viewer"}},
		{kind: "wemanageit_role_template", needs: "WMI_TEST_ACCESS",
			first:  dict{"name": "tf-role", "permissions": encoded([]any{dict{"kind": "server", "target": "*", "level": "read"}})},
			second: dict{"name": "tf-role", "description": "Reads servers"}},
		{kind: "wemanageit_permission", needs: "WMI_TEST_ACCESS",
			first: dict{"principal": "user:" + someone(), "kind": "server", "target": "*", "level": "read", "note": "tf"}},
		{kind: "wemanageit_tenant", needs: "WMI_TEST_TENANTS",
			first:  dict{"slug": "tf-tenant", "name": "Example"},
			second: dict{"slug": "tf-tenant", "name": "Example Ltd", "owner_contact": "ops@example.com"}},
		{kind: "wemanageit_plugin_connection", needs: "WMI_TEST_PLUGIN",
			first:  dict{"plugin_id": "example", "values_wo": encoded(dict{"token": secretText})},
			second: dict{"plugin_id": "example", "values_wo": encoded(dict{"token": secretText + "2"}), "values_wo_version": 2}},
	}
}

// someone is the account access tests give things to.
func someone() string {
	if id := os.Getenv("WMI_TEST_ACCESS"); id != "" {
		return id
	}
	return "u-olive"
}

// account looks an account up by name.
func (h *harness) account(name string) (map[string]tftypes.Value, string) {
	h.t.Helper()
	all, err := h.server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		h.t.Fatal(err)
	}
	s := all.DataSourceSchemas["wemanageit_account"]
	r, err := h.server.ReadDataSource(context.Background(), &tfprotov6.ReadDataSourceRequest{TypeName: "wemanageit_account", Config: dynamic(h.t, s, object(s, dict{"name": name}, nil))})
	if err != nil {
		h.t.Fatal(err)
	}
	if p := problems(r.Diagnostics); p != "" {
		return nil, p
	}
	return attributes(undynamic(h.t, s, r.State)), ""
}

// links runs a membership and an assignment of one account through
// creation, import and deletion.
func (h *harness) links(group, role, user string) {
	h.t.Helper()
	h.live(example{kind: "wemanageit_group_member", first: dict{"group_id": group, "user_id": user}})
	h.live(example{kind: "wemanageit_role_assignment", first: dict{"role_id": role, "principal": "user:" + user}})
	for kind, id := range map[string]string{"wemanageit_group_member": group + "/" + user, "wemanageit_role_assignment": role + "/user:" + user} {
		config := dict{"group_id": group, "user_id": user}
		if kind == "wemanageit_role_assignment" {
			config = dict{"role_id": role, "principal": "user:" + user}
		}
		made := h.apply(kind, h.none(kind), config)
		if made.text("id") != id {
			h.t.Fatalf("%s has the ID %s", kind, made.text("id"))
		}
		got := h.imported(kind, id)
		for name, want := range config {
			if got.text(name) != want {
				h.t.Fatalf("%s imported with %s %q", kind, name, got.text(name))
			}
		}
		h.destroy(kind, got)
	}
}

// live runs one resource through creation, change, import and deletion.
func (h *harness) live(x example) {
	h.t.Helper()
	st := h.apply(x.kind, h.none(x.kind), x.first)
	if strings.Contains(st.value.String(), secretText) {
		h.t.Fatalf("%s: a write-only value is in the state", x.kind)
	}
	id := st.text("id")
	if id == "" {
		h.t.Fatalf("%s has no id", x.kind)
	}
	last := x.first
	if x.second != nil {
		if _, replace := h.plan(x.kind, st, x.second); len(replace) > 0 {
			h.t.Fatalf("%s: the change replaces it for %v", x.kind, replace)
		}
		st, last = h.apply(x.kind, st, x.second), x.second
		if st.text("id") != id {
			h.t.Fatalf("%s: the change made a new object", x.kind)
		}
		if x.importID != nil {
			id = x.importID(st)
		}
		got := h.imported(x.kind, id)
		// After an import, applying the same configuration settles it.
		st = h.apply(x.kind, got, last)
	}
	h.destroy(x.kind, st)
}

// TestCore runs every resource against a real, disposable Core.
func TestCore(t *testing.T) {
	url, key := os.Getenv("WMI_URL"), os.Getenv("WMI_API_KEY")
	if url == "" || key == "" || os.Getenv("WMI_ACC") == "" {
		t.Skip("WMI_ACC, WMI_URL and WMI_API_KEY of a disposable Core required")
	}
	for _, x := range examples() {
		t.Run(x.kind, func(t *testing.T) {
			if x.needs != "" && os.Getenv(x.needs) == "" {
				t.Skip(x.needs + " is not set")
			}
			newHarness(t, url, key).live(x)
		})
	}
	if user := os.Getenv("WMI_TEST_ACCESS"); user != "" {
		t.Run("links", func(t *testing.T) {
			h := newHarness(t, url, key)
			group := h.apply("wemanageit_group", h.none("wemanageit_group"), dict{"name": "tf-links"})
			role := h.apply("wemanageit_role_template", h.none("wemanageit_role_template"), dict{"name": "tf-links"})
			h.links(group.text("id"), role.text("id"), user)
			h.destroy("wemanageit_group", group)
			h.destroy("wemanageit_role_template", role)
		})
	}
	if os.Getenv("WMI_TEST_TENANTS") != "" {
		t.Run("wemanageit_tenant_quota", func(t *testing.T) {
			h := newHarness(t, url, key)
			tenant := h.apply("wemanageit_tenant", h.none("wemanageit_tenant"), dict{"slug": "tf-quota", "name": "Quota"})
			h.live(example{kind: "wemanageit_tenant_quota",
				first:  dict{"tenant_id": tenant.text("id"), "overrides": encoded(dict{"servers": dict{"hard": 3}})},
				second: dict{"tenant_id": tenant.text("id"), "overrides": encoded(dict{"servers": dict{"hard": 5}})}})
		})
	}
}

func validation(h *harness, s *tfprotov6.Schema, config map[string]any) *tfprotov6.ValidateResourceConfigRequest {
	return &tfprotov6.ValidateResourceConfigRequest{TypeName: "wemanageit_alerter", Config: dynamic(h.t, s, object(s, config, nil)),
		ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}}
}
