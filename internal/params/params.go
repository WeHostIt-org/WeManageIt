// Package params substitutes variables into Compose files and Kubernetes
// manifests with Compose's syntax: $NAME, ${NAME}, ${NAME:-default},
// ${NAME-default}, ${NAME:?message}, ${NAME?message} and $$ for a literal
// dollar sign. Fleet deployments use it for per-group and per-device
// configuration, and application templates for their parameters.
package params

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var namePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// ValidName reports whether name can be used as a variable.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// Options control substitution.
type Options struct {
	// Keep leaves references to unknown variables as they are, for Compose
	// to resolve when it runs; otherwise they become empty strings, or
	// their default.
	Keep bool
}

// Interpolate replaces variable references in text. It returns the names
// it could not resolve (with neither a value nor a default), sorted.
func Interpolate(text string, vars map[string]string, o Options) (string, []string, error) {
	var b strings.Builder
	missing := map[string]bool{}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c != '$' || i+1 >= len(text) {
			b.WriteByte(c)
			continue
		}
		next := text[i+1]
		switch {
		case next == '$':
			// $$ stays $$ when Compose still interpolates the result.
			if o.Keep {
				b.WriteString("$$")
			} else {
				b.WriteByte('$')
			}
			i++
		case next == '{':
			end := closing(text, i+2)
			if end < 0 {
				return "", nil, fmt.Errorf("unclosed ${ at offset %d", i)
			}
			expr := text[i+2 : end]
			out, ok, err := expand(expr, vars, o)
			if err != nil {
				return "", nil, err
			}
			if !ok {
				name := expr
				if j := strings.IndexAny(expr, ":-?+"); j >= 0 {
					name = expr[:j]
				}
				missing[name] = true
				out = ""
				if o.Keep {
					out = text[i : end+1]
				}
			}
			b.WriteString(out)
			i = end
		case next == '_' || isLetter(next):
			j := i + 1
			for j < len(text) && (text[j] == '_' || isLetter(text[j]) || (text[j] >= '0' && text[j] <= '9')) {
				j++
			}
			name := text[i+1 : j]
			if v, ok := vars[name]; ok {
				b.WriteString(v)
			} else {
				missing[name] = true
				if o.Keep {
					b.WriteString(text[i:j])
				}
			}
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	names := make([]string, 0, len(missing))
	for name := range missing {
		names = append(names, name)
	}
	sort.Strings(names)
	return b.String(), names, nil
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// closing finds the brace that ends a ${...} expression starting at from,
// allowing nested ${...} in defaults.
func closing(text string, from int) int {
	depth := 1
	for i := from; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// expand resolves one ${...} expression. ok is false when the variable has
// no value and no default.
func expand(expr string, vars map[string]string, o Options) (string, bool, error) {
	j := 0
	for j < len(expr) && (expr[j] == '_' || isLetter(expr[j]) || (expr[j] >= '0' && expr[j] <= '9')) {
		j++
	}
	name, rest, op, arg := expr[:j], expr[j:], "", ""
	switch {
	case rest == "":
	case len(rest) >= 2 && rest[0] == ':' && strings.ContainsRune("-?+", rune(rest[1])):
		op, arg = rest[:2], rest[2:]
	case strings.ContainsRune("-?+", rune(rest[0])):
		op, arg = rest[:1], rest[1:]
	default:
		name = expr
	}
	if !ValidName(name) {
		return "", false, fmt.Errorf("invalid variable reference ${%s}", expr)
	}
	value, set := vars[name]
	empty := !set || (strings.HasPrefix(op, ":") && value == "")
	// Defaults may refer to other variables.
	if arg != "" && strings.Contains(arg, "$") {
		resolved, _, err := Interpolate(arg, vars, o)
		if err != nil {
			return "", false, err
		}
		arg = resolved
	}
	switch op {
	case "":
		return value, set, nil
	case ":-", "-":
		if empty {
			return arg, true, nil
		}
		return value, true, nil
	case ":+", "+":
		if empty {
			return "", true, nil
		}
		return arg, true, nil
	default: // :? and ?
		if empty {
			if o.Keep && !set {
				return "", false, nil
			}
			if arg == "" {
				arg = "is required"
			}
			return "", false, fmt.Errorf("%s: %s", name, arg)
		}
		return value, true, nil
	}
}

// Merge layers variable sets; later sets win.
func Merge(sets ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, s := range sets {
		for k, v := range s {
			out[k] = v
		}
	}
	return out
}

// ParseEnv reads a .env file: NAME=value lines, # comments, optional
// export prefixes and single or double quotes around values.
func ParseEnv(text string) (map[string]string, error) {
	out := map[string]string{}
	for n, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name, value, ok := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !ok || !ValidName(name) {
			return nil, fmt.Errorf("line %d: expected NAME=value", n+1)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			quote := value[0]
			value = value[1 : len(value)-1]
			if quote == '"' {
				value = strings.NewReplacer(`\n`, "\n", `\"`, `"`, `\\`, `\`).Replace(value)
			}
		} else if i := strings.Index(value, " #"); i >= 0 {
			value = strings.TrimSpace(value[:i])
		}
		out[name] = value
	}
	return out, nil
}

// Validate checks a variable set from a form or file.
func Validate(vars map[string]string) error {
	if len(vars) > 200 {
		return fmt.Errorf("use at most 200 variables")
	}
	for k, v := range vars {
		if !ValidName(k) {
			return fmt.Errorf("%q is not a valid variable name", k)
		}
		if len(v) > 16384 || strings.ContainsRune(v, 0) {
			return fmt.Errorf("variable %s is too long or contains a NUL character", k)
		}
	}
	return nil
}
