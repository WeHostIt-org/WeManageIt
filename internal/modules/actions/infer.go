package actions

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Param is a parameter read from a script's main function.
type Param struct {
	Name     string
	Type     string
	Items    string
	Enum     []any
	Format   string
	Default  any
	Optional bool
}

// Inferring runtimes and how each passes inputs: TypeScript, Python, PHP
// and Ruby call main with them in order; Bash, POSIX Shell and Nushell pass
// them as positional arguments; PowerShell binds them to the script's
// param() block by name; SQL binds them as positional parameters. Perl and
// Lua have no main to read: inputs arrive as WMI_ARGS and /work/args.json.
var inferring = map[string]func(string) ([]Param, bool){
	"deno": inferTypeScript, "bun": inferTypeScript, "node": inferTypeScript,
	"python": inferPython, "browser": inferPython, "php": inferPHP, "ruby": inferRuby,
	"bash": inferBash, "sh": inferBash, "powershell": inferPowerShell, "nushell": inferNushell, "sql": inferSQL, "duckdb": inferSQL,
}

// Infers reports whether a runtime reads parameters from the script.
func Infers(runtime string) bool { _, ok := inferring[runtime]; return ok }

// Infer reads a script's parameters. main is false when the script has no
// main function (or parameter block), so inputs are defined by hand.
func Infer(runtime, script string) ([]Param, bool) {
	f, ok := inferring[runtime]
	if !ok {
		return nil, false
	}
	return f(script)
}

// enclosed returns the text between the bracket at open and its match,
// skipping nested (), [] and {} and quoted strings.
func enclosed(s string, open int) (string, bool) {
	closing := map[byte]byte{'(': ')', '[': ']', '{': '}'}
	stack := []byte{closing[s[open]]}
	var quote byte
	for i := open + 1; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case closing[c] != 0:
			stack = append(stack, closing[c])
		case c == stack[len(stack)-1]:
			stack = stack[:len(stack)-1]
			if len(stack) == 0 {
				return s[open+1 : i], true
			}
		}
	}
	return "", false
}

// split separates a parameter list at top-level commas.
func split(list string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(list); i++ {
		c := list[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.IndexByte("([{<", c) >= 0:
			depth++
		case strings.IndexByte(")]}>", c) >= 0 && depth > 0 && !(c == '>' && i > 0 && list[i-1] == '='):
			depth--
		case c == sep && depth == 0:
			out = append(out, list[start:i])
			start = i + 1
		}
	}
	out = append(out, list[start:])
	clean := []string{}
	for _, p := range out {
		if p = strings.TrimSpace(p); p != "" {
			clean = append(clean, p)
		}
	}
	return clean
}

// literal parses a default written in a script into a JSON value.
func literal(s string) any {
	s = strings.TrimSpace(s)
	switch s {
	case "", "undefined", "None", "null", "nil", "$null", "NULL":
		return nil
	case "True", "true", "$true":
		return true
	case "False", "false", "$false":
		return false
	}
	if n, err := strconv.ParseFloat(strings.ReplaceAll(s, "_", ""), 64); err == nil {
		return n
	}
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '`') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	var v any
	candidate := strings.NewReplacer("'", `"`, "True", "true", "False", "false", "None", "null").Replace(s)
	if json.Unmarshal([]byte(candidate), &v) == nil {
		return v
	}
	return nil
}

func typeOfDefault(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return ""
}

var tsMain = regexp.MustCompile(`export\s+(?:default\s+)?(?:async\s+)?function\s*\*?\s*main\s*(?:<[^>]*>)?\s*\(`)

func tsType(t string) (p Param) {
	t = strings.TrimSpace(t)
	parts := split(t, '|')
	if len(parts) > 1 {
		var kept []string
		for _, x := range parts {
			if x == "undefined" || x == "null" {
				p.Optional = true
			} else {
				kept = append(kept, x)
			}
		}
		literals := []any{}
		for _, x := range kept {
			if v, ok := literal(x).(string); ok && len(x) > 1 && (x[0] == '"' || x[0] == '\'') {
				literals = append(literals, v)
			}
		}
		if len(literals) == len(kept) && len(kept) > 0 {
			p.Type, p.Enum = "string", literals
			return p
		}
		if len(kept) == 1 {
			q := tsType(kept[0])
			q.Optional = q.Optional || p.Optional
			return q
		}
		return p
	}
	switch {
	case t == "string":
		p.Type = "string"
	case t == "number":
		p.Type = "number"
	case t == "bigint":
		p.Type = "integer"
	case t == "boolean":
		p.Type = "boolean"
	case t == "Date":
		p.Type, p.Format = "string", "date-time"
	case strings.HasSuffix(t, "[]"):
		p.Type, p.Items = "array", tsType(strings.TrimSuffix(t, "[]")).Type
	case strings.HasPrefix(t, "Array<") && strings.HasSuffix(t, ">"):
		p.Type, p.Items = "array", tsType(t[6:len(t)-1]).Type
	case t == "object" || strings.HasPrefix(t, "Record<") || strings.HasPrefix(t, "{"):
		p.Type = "object"
	}
	return p
}

func inferTypeScript(script string) ([]Param, bool) {
	loc := tsMain.FindStringIndex(script)
	if loc == nil {
		return nil, false
	}
	list, ok := enclosed(script, loc[1]-1)
	if !ok {
		return nil, false
	}
	out := []Param{}
	for _, raw := range split(list, ',') {
		if strings.HasPrefix(raw, "...") || strings.HasPrefix(raw, "{") || strings.HasPrefix(raw, "[") {
			continue
		}
		decl, def, hasDefault := strings.Cut(raw, "=")
		name, typ, _ := strings.Cut(decl, ":")
		name = strings.TrimSpace(name)
		p := Param{}
		if typ != "" {
			p = tsType(typ)
		}
		if strings.HasSuffix(name, "?") {
			name, p.Optional = strings.TrimSuffix(name, "?"), true
		}
		p.Name = name
		if hasDefault {
			p.Default = literal(def)
			if p.Type == "" {
				p.Type = typeOfDefault(p.Default)
			}
		}
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var pyMain = regexp.MustCompile(`(?m)^(?:async\s+)?def\s+main\s*\(`)

func pyType(t string) (p Param) {
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "Optional[") && strings.HasSuffix(t, "]") {
		p = pyType(t[9 : len(t)-1])
		p.Optional = true
		return p
	}
	if parts := split(t, '|'); len(parts) > 1 {
		var kept []string
		for _, x := range parts {
			if x == "None" {
				p.Optional = true
			} else {
				kept = append(kept, x)
			}
		}
		if len(kept) == 1 {
			q := pyType(kept[0])
			q.Optional = true
			return q
		}
		return p
	}
	base, inner, generic := strings.Cut(t, "[")
	inner = strings.TrimSuffix(inner, "]")
	switch strings.TrimPrefix(base, "typing.") {
	case "str":
		p.Type = "string"
	case "int":
		p.Type = "integer"
	case "float":
		p.Type = "number"
	case "bool":
		p.Type = "boolean"
	case "list", "List", "tuple", "Tuple", "set", "Set":
		p.Type = "array"
		if generic {
			p.Items = pyType(split(inner, ',')[0]).Type
		}
	case "dict", "Dict":
		p.Type = "object"
	case "datetime", "datetime.datetime":
		p.Type, p.Format = "string", "date-time"
	case "date", "datetime.date":
		p.Type, p.Format = "string", "date"
	case "Literal":
		p.Type = "string"
		for _, x := range split(inner, ',') {
			p.Enum = append(p.Enum, literal(x))
		}
	}
	return p
}

func inferPython(script string) ([]Param, bool) {
	loc := pyMain.FindStringIndex(script)
	if loc == nil {
		return nil, false
	}
	list, ok := enclosed(script, loc[1]-1)
	if !ok {
		return nil, false
	}
	out := []Param{}
	for _, raw := range split(list, ',') {
		if raw == "/" || raw == "*" || strings.HasPrefix(raw, "*") || raw == "self" {
			continue
		}
		decl, def, hasDefault := strings.Cut(raw, "=")
		name, typ, _ := strings.Cut(decl, ":")
		p := Param{}
		if typ != "" {
			p = pyType(typ)
		}
		p.Name = strings.TrimSpace(name)
		if hasDefault {
			p.Default = literal(def)
			if p.Default == nil {
				p.Optional = true
			}
			if p.Type == "" {
				p.Type = typeOfDefault(p.Default)
			}
		}
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var phpMain = regexp.MustCompile(`function\s+main\s*\(`)

func inferPHP(script string) ([]Param, bool) {
	loc := phpMain.FindStringIndex(script)
	if loc == nil {
		return nil, false
	}
	list, ok := enclosed(script, loc[1]-1)
	if !ok {
		return nil, false
	}
	out := []Param{}
	for _, raw := range split(list, ',') {
		decl, def, hasDefault := strings.Cut(raw, "=")
		fields := strings.Fields(decl)
		if len(fields) == 0 {
			continue
		}
		p := Param{Name: strings.TrimPrefix(fields[len(fields)-1], "$")}
		if len(fields) > 1 {
			t := fields[len(fields)-2]
			if strings.HasPrefix(t, "?") {
				t, p.Optional = t[1:], true
			}
			p.Type = map[string]string{"string": "string", "int": "integer", "float": "number", "bool": "boolean", "array": "array"}[t]
		}
		if hasDefault {
			p.Default = literal(def)
			if p.Type == "" {
				p.Type = typeOfDefault(p.Default)
			}
		}
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var rubyMain = regexp.MustCompile(`(?m)^\s*def\s+main\b\s*(\(?)`)

func inferRuby(script string) ([]Param, bool) {
	loc := rubyMain.FindStringSubmatchIndex(script)
	if loc == nil {
		return nil, false
	}
	var list string
	if loc[3] > loc[2] {
		var ok bool
		if list, ok = enclosed(script, loc[2]); !ok {
			return nil, false
		}
	} else {
		list, _, _ = strings.Cut(script[loc[1]:], "\n")
	}
	out := []Param{}
	for _, raw := range split(list, ',') {
		if strings.ContainsAny(raw, ":*&") {
			continue // keyword, splat and block parameters are not passed
		}
		name, def, hasDefault := strings.Cut(raw, "=")
		p := Param{Name: strings.TrimSpace(name)}
		if hasDefault {
			p.Default = literal(def)
			p.Type = typeOfDefault(p.Default)
		}
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var bashParam = regexp.MustCompile(`(?m)^\s*(?:local\s+|readonly\s+|declare\s+)?([A-Za-z_][A-Za-z0-9_]*)="\$\{?(\d+)(?::-([^}"]*))?\}?"\s*$`)

func inferBash(script string) ([]Param, bool) {
	matches := bashParam.FindAllStringSubmatch(script, -1)
	if len(matches) == 0 {
		return nil, false
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, _ := strconv.Atoi(matches[i][2])
		b, _ := strconv.Atoi(matches[j][2])
		return a < b
	})
	out := []Param{}
	for _, m := range matches {
		p := Param{Name: m[1], Type: "string"}
		if strings.Contains(m[0], ":-") {
			p.Default = m[3]
		}
		out = append(out, p)
	}
	return out, true
}

var psParam = regexp.MustCompile(`(?is)^\s*(?:#[^\n]*\n\s*|<#.*?#>\s*)*(?:\[CmdletBinding\([^)]*\)\]\s*)?param\s*\(`)

func inferPowerShell(script string) ([]Param, bool) {
	loc := psParam.FindStringIndex(script)
	if loc == nil {
		return nil, false
	}
	list, ok := enclosed(script, loc[1]-1)
	if !ok {
		return nil, false
	}
	typeRe := regexp.MustCompile(`\[([A-Za-z0-9_.\[\]]+)\]\s*$`)
	out := []Param{}
	for _, raw := range split(list, ',') {
		decl, def, hasDefault := strings.Cut(raw, "=")
		i := strings.LastIndex(decl, "$")
		if i < 0 {
			continue
		}
		p := Param{Name: strings.TrimSpace(decl[i+1:])}
		mandatory := strings.Contains(strings.ToLower(decl[:i]), "mandatory")
		if m := typeRe.FindStringSubmatch(strings.TrimSpace(decl[:i])); m != nil {
			t := strings.ToLower(m[1])
			switch {
			case t == "string":
				p.Type = "string"
			case t == "int" || t == "int32" || t == "int64" || t == "long":
				p.Type = "integer"
			case t == "double" || t == "float" || t == "decimal":
				p.Type = "number"
			case t == "bool" || t == "switch":
				p.Type = "boolean"
				if t == "switch" {
					p.Default = false
				}
			case strings.HasSuffix(t, "[]") || t == "array":
				p.Type = "array"
			case t == "hashtable" || t == "pscustomobject":
				p.Type = "object"
			case t == "datetime":
				p.Type, p.Format = "string", "date-time"
			}
		}
		if hasDefault {
			p.Default = literal(def)
			if p.Type == "" {
				p.Type = typeOfDefault(p.Default)
			}
		}
		p.Optional = !mandatory
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var nuMain = regexp.MustCompile(`def\s+main\s*\[`)

func inferNushell(script string) ([]Param, bool) {
	loc := nuMain.FindStringIndex(script)
	if loc == nil {
		return nil, false
	}
	list, ok := enclosed(script, loc[1]-1)
	if !ok {
		return nil, false
	}
	out := []Param{}
	for _, raw := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' }) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "...") {
			continue // flags and rest parameters are not passed
		}
		decl, def, hasDefault := strings.Cut(raw, "=")
		name, typ, _ := strings.Cut(decl, ":")
		p := Param{Name: strings.TrimSpace(name)}
		if strings.HasSuffix(p.Name, "?") {
			p.Name, p.Optional = strings.TrimSuffix(p.Name, "?"), true
		}
		p.Type = map[string]string{"string": "string", "int": "integer", "float": "number", "number": "number", "bool": "boolean", "list": "array", "record": "object", "datetime": "string"}[strings.TrimSpace(strings.SplitN(typ, "<", 2)[0])]
		if hasDefault {
			p.Default = literal(def)
			if p.Type == "" {
				p.Type = typeOfDefault(p.Default)
			}
		}
		if propertyName.MatchString(p.Name) {
			out = append(out, p)
		}
	}
	return out, true
}

var sqlParam = regexp.MustCompile(`(?m)^\s*--\s*\$(\d+)\s+([A-Za-z_][A-Za-z0-9_]*)(?:\s*\(([A-Za-z0-9 ]+)\))?(?:\s*=\s*(.+?))?\s*$`)

func inferSQL(script string) ([]Param, bool) {
	matches := sqlParam.FindAllStringSubmatch(script, -1)
	if len(matches) == 0 {
		return nil, false
	}
	sort.SliceStable(matches, func(i, j int) bool {
		a, _ := strconv.Atoi(matches[i][1])
		b, _ := strconv.Atoi(matches[j][1])
		return a < b
	})
	out := []Param{}
	for _, m := range matches {
		p := Param{Name: m[2], Type: "string"}
		switch t := strings.ToLower(strings.TrimSpace(m[3])); {
		case strings.Contains(t, "int"):
			p.Type = "integer"
		case t == "numeric" || t == "decimal" || t == "float" || t == "double" || t == "real" || t == "number":
			p.Type = "number"
		case t == "bool" || t == "boolean":
			p.Type = "boolean"
		case t == "file" || t == "s3object":
			p.Type, p.Format = "object", "file"
		case t == "date":
			p.Format = "date"
		case strings.HasPrefix(t, "timestamp") || t == "datetime":
			p.Format = "date-time"
		}
		if m[4] != "" {
			p.Default = literal(m[4])
		}
		out = append(out, p)
	}
	return out, true
}
