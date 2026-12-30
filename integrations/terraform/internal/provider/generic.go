package provider

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// resources.json describes the resources below. It is a copy: the original
// is internal/integrations/resources.json in the WeManageIt repository,
// where a test checks it against the API contract.
//
//go:embed resources.json
var table []byte

// definition and field mirror internal/integrations.
type definition struct {
	Name, Title, Doc       string
	Path, Single           string
	List, Item, Read       string
	ID, Version            string
	Unwrap, Key, Gone      string
	Immutable              bool
	Delete                 string
	DeleteVersion          bool
	Special, Input, Output string
	Fields                 []field
	Returns                *struct{ Name, Doc string }
	Link                   *struct{ Method, Path, List, In, Match string }
}

type field struct {
	Name, API, Kind, Shape, Doc                                 string
	Required, Computed, Replace, Secret, Merge, InputOnly, Path bool
	Default                                                     any
	Choices                                                     []string
	Hidden, Part                                                string
}

func (f field) api() string {
	if f.API != "" {
		return f.API
	}
	return f.Name
}

// attribute is the field's name in a configuration.
func (f field) attribute() string {
	if f.Secret {
		return f.Name + "_wo"
	}
	return f.Name
}

func definitions() []definition {
	var out []definition
	if err := json.Unmarshal(table, &out); err != nil {
		panic("resources.json: " + err.Error())
	}
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = "id"
		}
		if out[i].Version == "" {
			out[i].Version = "version"
		}
	}
	return out
}

// genericResource manages one kind of object the table describes.
type genericResource struct {
	def    definition
	client *client
}

func genericResources() []func() resource.Resource {
	out := []func() resource.Resource{}
	for _, d := range definitions() {
		out = append(out, func() resource.Resource { return &genericResource{def: d} })
	}
	return out
}

func (r *genericResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.def.Name
}

func (r *genericResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (r *genericResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id":      schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
		"version": schema.Int64Attribute{Computed: true, Description: "Its version in WeManageIt."},
	}
	for _, f := range r.def.Fields {
		replace := f.Replace || r.def.Immutable
		computed := f.Computed || f.Default != nil
		switch f.Kind {
		case "int":
			a := schema.Int64Attribute{Description: f.Doc, Required: f.Required, Optional: !f.Required, Computed: computed}
			if n, ok := f.Default.(float64); ok {
				a.Default = int64default.StaticInt64(int64(n))
			}
			if replace {
				a.PlanModifiers = append(a.PlanModifiers, int64planmodifier.RequiresReplace())
			}
			attrs[f.Name] = a
		case "bool":
			a := schema.BoolAttribute{Description: f.Doc, Required: f.Required, Optional: !f.Required, Computed: computed}
			if b, ok := f.Default.(bool); ok {
				a.Default = booldefault.StaticBool(b)
			}
			if replace {
				a.PlanModifiers = append(a.PlanModifiers, boolplanmodifier.RequiresReplace())
			}
			attrs[f.Name] = a
		case "strings":
			a := schema.ListAttribute{Description: f.Doc, ElementType: types.StringType, Required: f.Required, Optional: !f.Required}
			if replace {
				a.PlanModifiers = append(a.PlanModifiers, listplanmodifier.RequiresReplace())
			}
			attrs[f.Name] = a
		default:
			a := schema.StringAttribute{Description: f.Doc, Required: f.Required, Optional: !f.Required, Computed: computed}
			if f.Kind == "json" {
				a.Validators = append(a.Validators, jsonValidator{f.Shape})
			}
			if len(f.Choices) > 0 {
				a.Validators = append(a.Validators, oneOf(f.Choices))
			}
			if s, ok := f.Default.(string); ok {
				a.Default = stringdefault.StaticString(s)
			}
			if f.Computed {
				a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.UseStateForUnknown())
			}
			if replace {
				a.PlanModifiers = append(a.PlanModifiers, stringplanmodifier.RequiresReplace())
			}
			if f.Secret {
				a.WriteOnly, a.Sensitive = true, true
				attrs[f.attribute()+"_version"] = schema.Int64Attribute{Optional: true, Description: "Raise it to send " + f.attribute() + " again after changing it."}
			}
			attrs[f.attribute()] = a
		}
	}
	if r.def.Returns != nil {
		attrs[r.def.Returns.Name] = schema.StringAttribute{Computed: true, Sensitive: true, Description: r.def.Returns.Doc,
			PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}}
	}
	resp.Schema = schema.Schema{Description: r.def.Doc, Attributes: attrs}
}

// jsonValidator accepts a JSON object or list, as the field's shape says.
type jsonValidator struct{ shape string }

func (v jsonValidator) Description(context.Context) string {
	return "must be JSON: " + map[string]string{"list": "a list", "dict": "an object"}[v.shape]
}
func (v jsonValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v jsonValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	var x any
	err := json.Unmarshal([]byte(req.ConfigValue.ValueString()), &x)
	_, list := x.([]any)
	_, dict := x.(map[string]any)
	if err != nil || v.shape == "list" && !list || v.shape == "dict" && !dict {
		// The value itself may be secret: it is not repeated.
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid JSON", "The value "+v.Description(ctx)+". Use jsonencode().")
	}
}

// oneOf accepts one of a few words.
type oneOf []string

func (v oneOf) Description(context.Context) string {
	return "must be one of " + strings.Join(v, ", ")
}
func (v oneOf) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (v oneOf) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || slices.Contains(v, req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", "The value "+v.Description(ctx)+".")
}

// source is a plan, state or configuration.
type source interface {
	GetAttribute(ctx context.Context, p path.Path, target any) diag.Diagnostics
}

// value reads a field: nil when it is null, unknown when it is not known.
func value(ctx context.Context, from source, name, kind string, diags *diag.Diagnostics) (v any, unknown bool) {
	at := path.Root(name)
	switch kind {
	case "int":
		var x types.Int64
		diags.Append(from.GetAttribute(ctx, at, &x)...)
		if x.IsNull() || x.IsUnknown() {
			return nil, x.IsUnknown()
		}
		return float64(x.ValueInt64()), false
	case "bool":
		var x types.Bool
		diags.Append(from.GetAttribute(ctx, at, &x)...)
		if x.IsNull() || x.IsUnknown() {
			return nil, x.IsUnknown()
		}
		return x.ValueBool(), false
	case "strings":
		var x types.List
		diags.Append(from.GetAttribute(ctx, at, &x)...)
		if x.IsNull() || x.IsUnknown() {
			return nil, x.IsUnknown()
		}
		out := []any{}
		for _, e := range x.Elements() {
			if s, ok := e.(types.String); ok {
				out = append(out, s.ValueString())
			}
		}
		return out, false
	}
	var x types.String
	diags.Append(from.GetAttribute(ctx, at, &x)...)
	if x.IsNull() || x.IsUnknown() {
		return nil, x.IsUnknown()
	}
	if kind == "json" {
		var out any
		if err := json.Unmarshal([]byte(x.ValueString()), &out); err != nil {
			diags.AddAttributeError(at, "Invalid JSON", "The value is not JSON.")
		}
		return out, false
	}
	return x.ValueString(), false
}

// body is what the API is sent. Secrets come from the configuration: they
// are in neither plan nor state.
func (r *genericResource) body(ctx context.Context, plan, config source, diags *diag.Diagnostics) map[string]any {
	out := map[string]any{}
	for _, f := range r.def.Fields {
		if f.Path {
			continue
		}
		from := plan
		if f.Secret {
			from = config
		}
		v, _ := value(ctx, from, f.attribute(), f.Kind, diags)
		if v == nil {
			continue
		}
		if f.Merge {
			v = merged(out[f.api()], v)
		}
		out[f.api()] = v
	}
	return out
}

// merged puts b's parts into a.
func merged(a, b any) any {
	x, ok := a.(map[string]any)
	y, ok2 := b.(map[string]any)
	if !ok || !ok2 {
		return b
	}
	out := map[string]any{}
	for k, v := range x {
		out[k] = v
	}
	for k, v := range y {
		out[k] = merged(out[k], v)
	}
	return out
}

func fill(template, id string) string {
	return strings.ReplaceAll(template, "{id}", url.PathEscape(id))
}

// joins are the names in the path of an object that joins two others. Its
// ID is their values, with a slash between them.
func (d definition) joins() []string {
	out := []string{}
	for _, p := range strings.Split(d.Path, "/") {
		if strings.HasPrefix(p, "{") {
			out = append(out, strings.Trim(p, "{}"))
		}
	}
	return out
}

// joined are the parts of such an ID, by name.
func (d definition) joined(id string) map[string]string {
	out := map[string]string{}
	parts := strings.SplitN(id, "/", 2)
	for i, name := range d.joins() {
		if i < len(parts) {
			out[name] = parts[i]
		}
	}
	return out
}

// at puts an ID's parts into an address.
func (d definition) at(template, id string) string {
	for name, v := range d.joined(id) {
		template = strings.ReplaceAll(template, "{"+name+"}", url.PathEscape(v))
	}
	return template
}

// item is the address changes to an object go to.
func (d definition) item(id string) string {
	if d.Link != nil {
		return d.at(d.Path, id)
	}
	if d.Single != "" {
		return fill(d.Path, id)
	}
	return d.Path + "/" + url.PathEscape(id)
}

// fetch reads an object as the API returns it.
func (r *genericResource) fetch(ctx context.Context, id string) (map[string]any, error) {
	d := r.def
	missing := &apiError{404, d.Title + " " + id + " not found"}
	if d.Special == "sections" {
		return r.fetchSections(ctx, id)
	}
	if d.Link != nil {
		return r.fetchLink(ctx, id, missing)
	}
	if d.List == "" && (d.Read == "item" || d.Single != "") {
		at := d.item(id)
		if d.Item != "" {
			at = fill(d.Item, id)
		}
		var out map[string]any
		if err := r.client.do(ctx, "GET", at, nil, &out); err != nil {
			return nil, err
		}
		return out, nil
	}
	at := d.Path
	if d.List != "" {
		at = d.List
	}
	var list []map[string]any
	if err := r.client.do(ctx, "GET", at, nil, &list); err != nil {
		return nil, err
	}
	for _, x := range list {
		if text(x[d.ID]) != id {
			continue
		}
		if gone, _ := x[d.Gone].(bool); gone {
			return nil, missing
		}
		return x, nil
	}
	return nil, missing
}

func (r *genericResource) fetchLink(ctx context.Context, id string, missing error) (map[string]any, error) {
	d := r.def
	names, parts := d.joins(), d.joined(id)
	if len(parts) != len(names) || parts[names[1]] == "" {
		return nil, fmt.Errorf("the ID is <%s>", strings.Join(names, ">/<"))
	}
	var list []map[string]any
	if err := r.client.do(ctx, "GET", d.at(d.Link.List, id), nil, &list); err != nil {
		return nil, err
	}
	if d.Link.In != "" {
		all := list
		list = nil
		for _, x := range all {
			if text(x[d.ID]) != parts[names[0]] {
				continue
			}
			inner, _ := x[d.Link.In].([]any)
			for _, y := range inner {
				if m, ok := y.(map[string]any); ok {
					list = append(list, m)
				}
			}
		}
	}
	for _, x := range list {
		if text(x[d.Link.Match]) == parts[names[1]] {
			return x, nil
		}
	}
	return nil, missing
}

func (r *genericResource) fetchSections(ctx context.Context, id string) (map[string]any, error) {
	var all struct {
		Policies []struct{ Scope, ScopeID, Section, Mode string }
	}
	if err := r.client.do(ctx, "GET", r.def.Path, nil, &all); err != nil {
		return nil, err
	}
	scope, target, _ := strings.Cut(id, "/")
	modes := map[string]any{}
	for _, p := range all.Policies {
		if p.Scope == scope && p.ScopeID == target {
			modes[p.Section] = p.Mode
		}
	}
	return map[string]any{"scope": scope, "scopeId": target, "modes": modes}, nil
}

// text is an ID as a string.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// covers reports whether the server's value has everything wanted does. A
// server adds defaults to what it is given; those are not changes.
func covers(wanted, got any) bool {
	switch w := wanted.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return len(w) == 0 && got == nil
		}
		for k, v := range w {
			x, there := g[k]
			if !there && !empty(v) || there && !covers(v, x) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok {
			return len(w) == 0 && got == nil
		}
		if len(g) != len(w) {
			return false
		}
		for i := range w {
			if !covers(w[i], g[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(wanted, got) || empty(wanted) && empty(got)
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case float64:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// without drops the parts of v the server keeps but does not show, such as
// auth.password: that they are missing in its answer is no change.
func without(v any, paths []any) any {
	out := v
	for _, p := range paths {
		out = drop(out, strings.Split(strings.TrimSuffix(text(p), "@"), "."))
	}
	return out
}

func drop(v any, keys []string) any {
	m, ok := v.(map[string]any)
	if !ok || len(keys) == 0 {
		return v
	}
	out := map[string]any{}
	for k, x := range m {
		if k != keys[0] {
			out[k] = x
		} else if len(keys) > 1 {
			out[k] = drop(x, keys[1:])
		}
	}
	return out
}

// settled is what the state holds for a field, given what it held before
// and what the server says.
func settled(f field, before, got any, answer map[string]any) any {
	if before == nil && empty(got) && f.Default == nil {
		return nil
	}
	switch f.Kind {
	case "json":
		wanted := before
		if f.Hidden != "" {
			hidden, _ := answer[f.Hidden].([]any)
			wanted = without(before, hidden)
		}
		if before != nil && covers(wanted, got) {
			return before
		}
	case "strings":
		a, _ := before.([]any)
		b, _ := got.([]any)
		if before != nil && len(a) == len(b) && !slices.ContainsFunc(a, func(x any) bool { return !slices.Contains(b, x) }) {
			return before
		}
	case "string":
		if before == "" && empty(got) {
			return before
		}
		if f.Shape == "duration" && before != nil {
			// 300s and 5m are the same.
			a, ok := seconds(text(before))
			b, ok2 := seconds(text(got))
			if ok && ok2 && a == b {
				return before
			}
		}
		if _, number := got.(float64); number {
			return text(got)
		}
	}
	return got
}

// seconds reads a duration such as 1h30m or 2d.
func seconds(s string) (total int, ok bool) {
	units := map[byte]int{'s': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 604800}
	for s != "" {
		i := strings.IndexAny(s, "smhdw")
		if i < 1 {
			return 0, false
		}
		n, err := strconv.Atoi(s[:i])
		if err != nil {
			return 0, false
		}
		total, s, ok = total+n*units[s[i]], s[i+1:], true
	}
	return total, ok
}

// attribute turns a value into the framework's.
func attribute(f field, v any) (attr.Value, error) {
	switch f.Kind {
	case "int":
		if v == nil {
			return types.Int64Null(), nil
		}
		if n, ok := v.(float64); ok {
			return types.Int64Value(int64(n)), nil
		}
	case "bool":
		if v == nil {
			return types.BoolNull(), nil
		}
		if b, ok := v.(bool); ok {
			return types.BoolValue(b), nil
		}
	case "strings":
		if v == nil {
			return types.ListNull(types.StringType), nil
		}
		if list, ok := v.([]any); ok {
			out := []attr.Value{}
			for _, x := range list {
				out = append(out, types.StringValue(text(x)))
			}
			return types.ListValueMust(types.StringType, out), nil
		}
	case "json":
		if v == nil {
			return types.StringNull(), nil
		}
		b, err := json.Marshal(v)
		return types.StringValue(string(b)), err
	default:
		if v == nil {
			return types.StringNull(), nil
		}
		if s, ok := v.(string); ok {
			return types.StringValue(s), nil
		}
	}
	return nil, fmt.Errorf("%s: unexpected %T", f.Name, v)
}

// setter is a state to write to.
type setter interface {
	SetAttribute(ctx context.Context, p path.Path, v any) diag.Diagnostics
}

// store writes what the server says into the state. held is the plan or
// state before: where it covers the server's answer, its text is kept, so
// that formatting and server defaults never show as changes.
func (r *genericResource) store(ctx context.Context, held source, state setter, id string, answer map[string]any, diags *diag.Diagnostics) {
	diags.Append(state.SetAttribute(ctx, path.Root("id"), id)...)
	version, _ := answer[r.def.Version].(float64)
	diags.Append(state.SetAttribute(ctx, path.Root("version"), int64(version))...)
	for _, f := range r.def.Fields {
		if f.Secret || f.InputOnly {
			continue
		}
		before, unknown := value(ctx, held, f.Name, f.Kind, diags)
		got := answer[f.api()]
		if f.Path {
			got = id
			if r.def.Link != nil {
				got = r.def.joined(id)[f.Name]
			}
		}
		if list, ok := got.([]any); ok && f.Part != "" {
			parts := []any{}
			for _, x := range list {
				if m, ok := x.(map[string]any); ok {
					parts = append(parts, m[f.Part])
				}
			}
			got = parts
		}
		if r.def.Special == "sections" && f.Name == "modes" && before != nil {
			got = only(got, before)
		}
		next := settled(f, before, got, answer)
		if !unknown && before != nil && f.Kind == "json" && reflect.DeepEqual(next, before) {
			var kept types.String
			diags.Append(held.GetAttribute(ctx, path.Root(f.Name), &kept)...)
			diags.Append(state.SetAttribute(ctx, path.Root(f.Name), kept)...)
			continue
		}
		v, err := attribute(f, next)
		if err != nil {
			diags.AddError("Unexpected answer from WeManageIt", err.Error())
			continue
		}
		diags.Append(state.SetAttribute(ctx, path.Root(f.Name), v)...)
	}
}

// only keeps the keys of got that wanted has.
func only(got, wanted any) any {
	g, _ := got.(map[string]any)
	w, _ := wanted.(map[string]any)
	out := map[string]any{}
	for k := range w {
		// The API leaves out sections left to the person.
		out[k] = "choice"
		if v, ok := g[k]; ok {
			out[k] = v
		}
	}
	return out
}

func (r *genericResource) fail(diags *diag.Diagnostics, did string, err error) {
	diags.AddError("Could not "+did+" the "+strings.ToLower(r.def.Title[:1])+r.def.Title[1:], err.Error())
}

func (r *genericResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	d, diags := r.def, &resp.Diagnostics
	body := r.body(ctx, req.Plan, req.Config, diags)
	if diags.HasError() {
		return
	}
	id := ""
	var made map[string]any
	switch {
	case d.Special == "sections":
		id = text(body["scope"])
		if target := text(body["scopeId"]); target != "" {
			id += "/" + target
		}
		if err := r.client.do(ctx, "PUT", d.Path, body, nil); err != nil {
			r.fail(diags, "save", err)
			return
		}
	case d.Single != "":
		v, _ := value(ctx, req.Plan, d.Single, "string", diags)
		id = text(v)
		current, err := r.fetch(ctx, id)
		if err != nil && !(notFound(err) && d.List != "") {
			r.fail(diags, "read", err)
			return
		}
		if current != nil && d.List != "" {
			diags.AddError("The "+d.Title+" exists already", "Import it to manage it here: terraform import wemanageit_"+d.Name+".<name> "+id)
			return
		}
		body[d.Version] = 0
		if v, ok := current[d.Version].(float64); ok {
			body[d.Version] = v
		}
		if err := r.client.do(ctx, "PUT", d.item(id), body, nil); err != nil {
			r.fail(diags, "save", err)
			return
		}
	case d.Link != nil:
		parts := []string{}
		for _, name := range d.joins() {
			v, _ := value(ctx, req.Plan, name, "string", diags)
			if text(v) == "" || strings.Contains(text(v), "/") {
				diags.AddAttributeError(path.Root(name), "Invalid value", "Give an ID.")
				return
			}
			parts = append(parts, text(v))
		}
		id = strings.Join(parts, "/")
		// Making one again changes who gave it: what is there is imported.
		if _, err := r.fetch(ctx, id); err == nil {
			diags.AddError("The "+d.Title+" exists already", "Import it to manage it here: terraform import wemanageit_"+d.Name+".<name> "+id)
			return
		} else if !notFound(err) {
			r.fail(diags, "read", err)
			return
		}
		to := d.Path
		if d.Link.Path != "" {
			to = d.Link.Path
		}
		if err := r.client.do(ctx, d.Link.Method, d.at(to, id), body, nil); err != nil {
			r.fail(diags, "create", err)
			return
		}
	default:
		if err := r.client.do(ctx, "POST", d.Path, body, &made); err != nil {
			r.fail(diags, "create", err)
			return
		}
		object := made
		if d.Unwrap != "" {
			object, _ = made[d.Unwrap].(map[string]any)
		}
		if id = text(object[d.ID]); id == "" {
			diags.AddError("Unexpected answer from WeManageIt", "The new object has no ID.")
			return
		}
	}
	// From here on the object exists, so it belongs in the state whatever
	// happens next.
	resp.State.Raw = req.Plan.Raw
	for _, f := range d.Fields {
		if f.Secret {
			diags.Append(resp.State.SetAttribute(ctx, path.Root(f.attribute()), types.StringNull())...)
		}
	}
	if d.Returns != nil {
		diags.Append(resp.State.SetAttribute(ctx, path.Root(d.Returns.Name), text(made[d.Returns.Name]))...)
	}
	answer, err := r.fetch(ctx, id)
	if err != nil {
		diags.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
		diags.Append(resp.State.SetAttribute(ctx, path.Root("version"), int64(0))...)
		r.fail(diags, "read back", err)
		return
	}
	r.store(ctx, req.Plan, &resp.State, id, answer, diags)
}

func (r *genericResource) id(ctx context.Context, state source, diags *diag.Diagnostics) string {
	v, _ := value(ctx, state, "id", "string", diags)
	return text(v)
}

func (r *genericResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	id := r.id(ctx, req.State, &resp.Diagnostics)
	answer, err := r.fetch(ctx, id)
	if notFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		r.fail(&resp.Diagnostics, "read", err)
		return
	}
	r.store(ctx, req.State, &resp.State, id, answer, &resp.Diagnostics)
}

func (r *genericResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	d, diags := r.def, &resp.Diagnostics
	id := r.id(ctx, req.State, diags)
	body := r.body(ctx, req.Plan, req.Config, diags)
	if diags.HasError() {
		return
	}
	at := d.item(id)
	if d.Special == "sections" {
		at = d.Path
		// A section no longer named goes back to being everyone's choice.
		before, _ := value(ctx, req.State, "modes", "json", diags)
		body["modes"] = merged(released(before), body["modes"])
	} else {
		body[d.Version], _ = value(ctx, req.State, "version", "int", diags)
	}
	if err := r.client.do(ctx, "PUT", at, body, nil); err != nil {
		r.fail(diags, "save", err)
		return
	}
	answer, err := r.fetch(ctx, id)
	if err != nil {
		r.fail(diags, "read back", err)
		return
	}
	resp.State.Raw = req.Plan.Raw
	r.store(ctx, req.Plan, &resp.State, id, answer, diags)
}

func released(modes any) map[string]any {
	out := map[string]any{}
	m, _ := modes.(map[string]any)
	for k := range m {
		out[k] = "choice"
	}
	return out
}

func (r *genericResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	d, diags := r.def, &resp.Diagnostics
	id := r.id(ctx, req.State, diags)
	version, _ := value(ctx, req.State, "version", "int", diags)
	var err error
	switch {
	case d.Special == "sections":
		modes, _ := value(ctx, req.State, "modes", "json", diags)
		scope, target, _ := strings.Cut(id, "/")
		err = r.client.do(ctx, "PUT", d.Path, map[string]any{"scope": scope, "scopeId": target, "modes": released(modes)}, nil)
	case d.Delete == "none":
		diags.AddWarning(d.Title+" kept", d.Doc)
		return
	case d.Delete == "reset":
		err = r.client.do(ctx, "PUT", d.item(id), map[string]any{d.Version: version}, nil)
	case d.DeleteVersion:
		err = r.client.do(ctx, "DELETE", d.item(id), map[string]any{d.Version: version}, nil)
	default:
		err = r.client.do(ctx, "DELETE", d.item(id), nil, nil)
	}
	if err != nil && !notFound(err) {
		r.fail(diags, "delete", err)
	}
}

func (r *genericResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if r.def.Returns != nil {
		resp.Diagnostics.AddError(r.def.Title+"s cannot be imported", "WeManageIt returns the key only once, when it is created.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
