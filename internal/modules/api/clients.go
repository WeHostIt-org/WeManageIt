package api

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

// Client libraries are generated from the same catalog as the OpenAPI
// document: `go run ./cmd/clients` writes them, and TestClientsFresh fails
// when they are stale.

var accessText = map[string]string{"user": "any role", "operator": "operator or administrator", "admin": "administrator"}

// optionalBody lists request bodies that may be omitted.
var optionalBody = map[string]bool{"StackRun": true, "CheckoutRun": true, "ImageUpdateCheck": true}

// NodeClient returns src/generated.ts of the TypeScript client
// (clients/typescript): exported types for every schema, the Operations
// interface and the route table the client is built from.
func NodeClient() string {
	s := schemas()
	inputs := map[string]bool{}
	for _, r := range catalog {
		inputs[r.input] = true
	}
	var b strings.Builder
	b.WriteString("// Generated from the WeManageIt API catalog by `go run ./cmd/clients`. Do not edit.\n/* eslint-disable */\n\n")
	names := make([]string, 0, len(s))
	for name := range s {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(&b, "export type %s = %s;\n", name, typeExpr(s[name], inputs[name]))
	}
	b.WriteString("\n/** Query parameters for GET operations. */\nexport type Query = Record<string, string | number | boolean | undefined>;\n\n")
	b.WriteString("/** Every API operation an API key may call, named as in `wmi call`. */\nexport interface Operations {\n")
	routes := clientRoutes()
	table := map[string][]any{}
	for _, c := range routes {
		args := []string{}
		for _, p := range c.params {
			args = append(args, p+": string")
		}
		if c.route.input != "" {
			opt := ""
			if optionalBody[c.route.input] {
				opt = "?"
			}
			args = append(args, "body"+opt+": "+c.route.input)
		}
		if c.method == "GET" {
			args = append(args, "query?: Query")
		}
		b.WriteString(comment(c.route.title+".", c.route.note, "", fmt.Sprintf("`%s %s` · requires %s.", c.method, c.path, accessText[c.route.access])))
		fmt.Fprintf(&b, "  %s(%s): Promise<%s>;\n", c.name, strings.Join(args, ", "), outputType(c.route))
		table[c.name] = []any{c.method, c.path, c.params, c.route.input != ""}
	}
	b.WriteString("}\n\n/** name: [method, path, path parameters, has body] */\nexport const routes: Record<keyof Operations, [string, string, string[], boolean]> = ")
	keys := make([]string, 0, len(table))
	for k := range table {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b.WriteString("{\n")
	for _, k := range keys {
		v, _ := json.Marshal(table[k])
		fmt.Fprintf(&b, "  %s: %s,\n", k, v)
	}
	b.WriteString("};\n")
	return b.String()
}

// snake turns an operation name such as listEnvironments into list_environments.
func snake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		} else if unicode.IsDigit(r) && i > 0 && !unicode.IsDigit(rune(name[i-1])) {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// RustClient returns src/operations.rs of the Rust client (clients/rust):
// one async method per operation. Responses are serde_json::Value; use
// Client::call_as for typed results.
func RustClient() string {
	var b strings.Builder
	b.WriteString("// Generated from the WeManageIt API catalog by `go run ./cmd/clients`. Do not edit.\n\n")
	b.WriteString("use serde::Serialize;\nuse serde_json::Value;\n\nuse crate::{Client, Result};\n\n")
	b.WriteString("/// Every API operation an API key may call, named as in `wmi call` (in snake case).\nimpl Client {\n")
	for _, c := range clientRoutes() {
		name := snake(c.name)
		args := []string{"&self"}
		pathExpr := fmt.Sprintf("%q", c.path)
		if len(c.params) > 0 {
			pathExpr = fmt.Sprintf("&crate::path(%q, &[", c.path)
			for i, p := range c.params {
				arg := snake(p)
				args = append(args, arg+": &str")
				if i > 0 {
					pathExpr += ", "
				}
				pathExpr += fmt.Sprintf("(%q, %s)", p, arg)
			}
			pathExpr += "])"
		}
		body := "None"
		generic := ""
		if c.route.input != "" {
			generic = "<B: Serialize + ?Sized>"
			if optionalBody[c.route.input] {
				args = append(args, "body: Option<&B>")
				body = "match body { Some(b) => Some(serde_json::to_value(b)?), None => None }"
			} else {
				args = append(args, "body: &B")
				body = "Some(serde_json::to_value(body)?)"
			}
		}
		query := "&[]"
		if c.method == "GET" {
			args = append(args, "query: &[(&str, &str)]")
			query = "query"
		}
		lines := []string{c.route.title + "."}
		if c.route.note != "" {
			lines = append(lines, "", c.route.note)
		}
		lines = append(lines, "", fmt.Sprintf("`%s %s` · requires %s.", c.method, c.path, accessText[c.route.access]))
		if c.route.input != "" {
			lines = append(lines, "", fmt.Sprintf("Body schema: `%s` in the OpenAPI contract.", c.route.input))
		}
		if c.route.status == 202 {
			lines = append(lines, "Returns the queued execution; see [`Client::wait_for_job`].")
		}
		for _, l := range lines {
			if l == "" {
				b.WriteString("    ///\n")
			} else {
				b.WriteString("    /// " + l + "\n")
			}
		}
		fmt.Fprintf(&b, "    pub async fn %s%s(%s) -> Result<Value> {\n", name, generic, strings.Join(args, ", "))
		fmt.Fprintf(&b, "        self.call(%q, %s, %s, %s).await\n    }\n\n", c.method, pathExpr, query, body)
	}
	s := b.String()
	return strings.TrimSuffix(s, "\n") + "}\n"
}
