package api

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// RustModels returns src/models.rs of the Rust client (clients/rust): a serde
// struct for every object schema in the catalog, so callers such as the
// desktop app can use typed values with Client::call_as.
//
// Every struct derives Default and is #[serde(default)], so a field the
// server adds later, or one an older server leaves out, never breaks
// decoding. Nullable fields and optional request fields are Options and are
// left out when serializing. Inline objects become structs named after their
// parent and field (JobStep inside Job.steps). A reference that would make a
// struct contain itself is boxed.
func RustModels() string {
	g := rustGen{structs: map[string]*rustStruct{}, aliases: map[string]string{}}
	s := schemas()
	inputs := map[string]bool{}
	for _, r := range catalog {
		inputs[r.input] = true
	}
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	// Reserve every top-level name first, so inline structs never take one.
	for _, name := range names {
		g.taken(rustTypeName(name))
	}
	for _, name := range names {
		m, _ := s[name].(schema)
		// A nullable object (a Go pointer) is still a struct.
		if alts, ok := m["anyOf"].([]any); ok && len(alts) == 2 {
			if null, _ := alts[1].(schema); null["type"] == "null" {
				if inner, ok := alts[0].(schema); ok {
					m = inner
				}
			}
		}
		rust := rustTypeName(name)
		if props, ok := m["properties"].(schema); ok && len(props) > 0 {
			g.object(rust, name, m, inputs[name])
			continue
		}
		g.aliases[rust] = g.typeOf(m, rust, inputs[name]).text
	}
	g.box()

	var b strings.Builder
	b.WriteString("// Generated from the WeManageIt API catalog by `go run ./cmd/clients`. Do not edit.\n\n")
	b.WriteString("//! Typed request and response bodies, one per schema in the OpenAPI\n//! contract. Use them with [`crate::Client::call_as`].\n\n")
	b.WriteString("#![allow(clippy::all, non_camel_case_types)]\n\n")
	order := make([]string, 0, len(g.structs)+len(g.aliases))
	for name := range g.structs {
		order = append(order, name)
	}
	for name := range g.aliases {
		order = append(order, name)
	}
	sort.Strings(order)
	for _, name := range order {
		if alias, ok := g.aliases[name]; ok {
			fmt.Fprintf(&b, "pub type %s = %s;\n\n", name, alias)
			continue
		}
		st := g.structs[name]
		if st.source != "" {
			fmt.Fprintf(&b, "/// `%s` in the OpenAPI contract.\n", st.source)
		}
		// Paths are spelled out because a schema may be named Default or
		// Serialize.
		b.WriteString("#[derive(::core::fmt::Debug, ::core::clone::Clone, ::core::default::Default, ::core::cmp::PartialEq, ::serde::Serialize, ::serde::Deserialize)]\n#[serde(default)]\n")
		fmt.Fprintf(&b, "pub struct %s {\n", name)
		for _, f := range st.fields {
			fmt.Fprintf(&b, "    #[serde(rename = %q", f.json)
			if f.optional {
				b.WriteString(", skip_serializing_if = \"::std::option::Option::is_none\"")
			}
			b.WriteString(")]\n")
			fmt.Fprintf(&b, "    pub %s: %s,\n", f.name, f.render())
		}
		b.WriteString("}\n\n")
	}
	return strings.TrimSuffix(b.String(), "\n")
}

type rustField struct {
	name, json string
	typ        rustTy
	optional   bool
	boxed      bool
}

func (f rustField) render() string {
	t := f.typ.text
	if f.boxed {
		t = "::std::boxed::Box<" + t + ">"
	}
	if f.optional {
		t = "::std::option::Option<" + t + ">"
	}
	return t
}

type rustStruct struct {
	source string
	fields []rustField
}

// rustTy is a Rust type and, when it names a struct directly (not through a
// Vec or map), that struct, for finding self-containing structs.
type rustTy struct {
	text     string
	direct   string
	nullable bool
}

type rustGen struct {
	structs map[string]*rustStruct
	aliases map[string]string
	used    map[string]bool
}

func (g *rustGen) taken(name string) {
	if g.used == nil {
		g.used = map[string]bool{}
	}
	g.used[name] = true
}

// fresh returns name, or name2, name3 … when it is taken.
func (g *rustGen) fresh(name string) string {
	out := name
	for i := 2; g.used[out]; i++ {
		out = fmt.Sprintf("%s%d", name, i)
	}
	g.taken(out)
	return out
}

func (g *rustGen) object(rust, source string, m schema, input bool) {
	st := &rustStruct{source: source}
	g.structs[rust] = st
	props, _ := m["properties"].(schema)
	req, hasRequired := m["required"].([]string)
	required := map[string]bool{}
	for _, n := range req {
		required[n] = true
	}
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, k := range keys {
		name := rustFieldName(k)
		for base, i := name, 2; seen[name]; i++ {
			name = fmt.Sprintf("%s_%d", strings.TrimPrefix(base, "r#"), i)
		}
		seen[name] = true
		t := g.typeOf(props[k], rust+rustTypeName(k), input)
		optional := t.nullable || (hasRequired && !required[k]) || (input && !hasRequired)
		st.fields = append(st.fields, rustField{name: name, json: k, typ: t, optional: optional})
	}
}

func (g *rustGen) typeOf(v any, context string, input bool) rustTy {
	m, ok := v.(schema)
	if !ok || len(m) == 0 {
		return rustTy{text: "::serde_json::Value"}
	}
	if r, ok := m["$ref"].(string); ok {
		name := rustTypeName(strings.TrimPrefix(r, "#/components/schemas/"))
		return rustTy{text: name, direct: name}
	}
	if _, ok := m["const"]; ok {
		return rustTy{text: "::serde_json::Value"}
	}
	if _, ok := m["enum"].([]string); ok {
		return rustTy{text: "::std::string::String"}
	}
	if alts, ok := m["anyOf"].([]any); ok {
		var kept []any
		nullable := false
		for _, a := range alts {
			if as, ok := a.(schema); ok && as["type"] == "null" {
				nullable = true
				continue
			}
			kept = append(kept, a)
		}
		if len(kept) == 1 {
			t := g.typeOf(kept[0], context, input)
			t.nullable = t.nullable || nullable
			return t
		}
		return rustTy{text: "::serde_json::Value", nullable: nullable}
	}
	switch m["type"] {
	case "string":
		return rustTy{text: "::std::string::String"}
	case "integer":
		return rustTy{text: "i64"}
	case "number":
		return rustTy{text: "f64"}
	case "boolean":
		return rustTy{text: "bool"}
	case "array":
		inner := g.typeOf(m["items"], context+"Item", input)
		text := inner.text
		if inner.nullable {
			text = "::std::option::Option<" + text + ">"
		}
		return rustTy{text: "::std::vec::Vec<" + text + ">"}
	case "object":
		if props, ok := m["properties"].(schema); ok && len(props) > 0 {
			name := g.fresh(context)
			g.object(name, "", m, input)
			return rustTy{text: name, direct: name}
		}
		if extra, ok := m["additionalProperties"].(schema); ok && len(extra) > 0 {
			inner := g.typeOf(extra, context+"Value", input)
			return rustTy{text: "::std::collections::BTreeMap<::std::string::String, " + inner.text + ">"}
		}
		return rustTy{text: "::serde_json::Map<::std::string::String, ::serde_json::Value>"}
	}
	return rustTy{text: "::serde_json::Value"}
}

// box marks a field Box<…> when its struct can reach itself through fields
// that hold structs directly; otherwise the struct would have infinite size.
func (g *rustGen) box() {
	resolve := func(name string) string {
		// A type alias of a struct (Foo = Bar) leads to Bar.
		for i := 0; i < 8; i++ {
			a, ok := g.aliases[name]
			if !ok {
				return name
			}
			name = a
		}
		return name
	}
	var reaches func(from, target string, seen map[string]bool) bool
	reaches = func(from, target string, seen map[string]bool) bool {
		from = resolve(from)
		if from == target {
			return true
		}
		if seen[from] {
			return false
		}
		seen[from] = true
		st := g.structs[from]
		if st == nil {
			return false
		}
		for _, f := range st.fields {
			if f.typ.direct != "" && !f.boxed && reaches(f.typ.direct, target, seen) {
				return true
			}
		}
		return false
	}
	names := make([]string, 0, len(g.structs))
	for n := range g.structs {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		st := g.structs[n]
		for i, f := range st.fields {
			if f.typ.direct != "" && reaches(f.typ.direct, n, map[string]bool{}) {
				st.fields[i].boxed = true
			}
		}
	}
}

// rustTypeName makes a schema or field name a Rust type name: Pascal case,
// ASCII letters and digits only.
func rustTypeName(name string) string {
	var b strings.Builder
	upper := true
	for _, r := range name {
		if r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r)) {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	out := b.String()
	if out == "" || unicode.IsDigit(rune(out[0])) {
		out = "T" + out
	}
	return out
}

// rustFieldName makes a JSON property a snake-case Rust field name.
func rustFieldName(name string) string {
	var b strings.Builder
	prevLower := false
	for _, r := range name {
		switch {
		case r > unicode.MaxASCII || !(unicode.IsLetter(r) || unicode.IsDigit(r)):
			if b.Len() > 0 && !strings.HasSuffix(b.String(), "_") {
				b.WriteByte('_')
			}
			prevLower = false
		case unicode.IsUpper(r):
			if prevLower {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(r))
			prevLower = false
		default:
			b.WriteRune(r)
			prevLower = true
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" || unicode.IsDigit(rune(out[0])) {
		out = "f_" + out
	}
	if out == "self" || out == "super" || out == "crate" || out == "Self" {
		return out + "_"
	}
	return rustIdent(out)
}
