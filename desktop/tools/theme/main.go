// Command theme writes the desktop app's Graphite theme
// (desktop/app/ui/theme/graphite.slint) from the web app's tokens in
// web/src/graphite.css, so the two cannot drift. Run it from the repository
// root after changing a token:
//
//	go run ./desktop/tools/theme
//
// TestThemeFresh fails when the committed file is stale.
package main

import (
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"sort"
	"strings"
)

const (
	cssPath   = "web/src/graphite.css"
	slintPath = "desktop/app/ui/theme/graphite.slint"
)

func main() {
	css, err := os.ReadFile(cssPath)
	if err != nil {
		slog.Error("Reading the web tokens failed", "path", cssPath, "error", err)
		os.Exit(1)
	}
	out, err := Generate(string(css))
	if err != nil {
		slog.Error("Generating the theme failed", "error", err)
		os.Exit(1)
	}
	if err := os.WriteFile(slintPath, []byte(out), 0o644); err != nil {
		slog.Error("Writing the theme failed", "path", slintPath, "error", err)
		os.Exit(1)
	}
}

// The four token blocks of graphite.css: the light theme, the dark theme and
// each with more contrast. A later block overrides the ones before it.
var blocks = []struct{ selector, name string }{
	{":root", "light"},
	{`:root[data-theme="dark"]`, "dark"},
	{`:root[data-contrast="more"]`, "light-more"},
	{`:root[data-theme="dark"][data-contrast="more"]`, "dark-more"},
}

var (
	declaration = regexp.MustCompile(`--([a-z0-9-]+)\s*:\s*([^;]+);`)
	comment     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	hexColor    = regexp.MustCompile(`^#[0-9a-fA-F]{3,8}$`)
	reference   = regexp.MustCompile(`^var\(--([a-z0-9-]+)\)$`)
)

// Generate turns graphite.css into a Slint global with one color property
// per token. Values that are not colors (such as the select chevron image)
// are left out.
func Generate(css string) (string, error) {
	css = comment.ReplaceAllString(css, "")
	raw := map[string]map[string]string{}
	for _, b := range blocks {
		body, err := block(css, b.selector)
		if err != nil {
			return "", err
		}
		raw[b.name] = map[string]string{}
		for _, m := range declaration.FindAllStringSubmatch(body, -1) {
			raw[b.name][m[1]] = strings.TrimSpace(m[2])
		}
	}
	// Each theme starts from the ones it overrides.
	inherit := map[string][]string{
		"light":      {"light"},
		"dark":       {"light", "dark"},
		"light-more": {"light", "light-more"},
		"dark-more":  {"light", "dark", "dark-more"},
	}
	themes := map[string]map[string]string{}
	for name, chain := range inherit {
		merged := map[string]string{}
		for _, layer := range chain {
			for k, v := range raw[layer] {
				merged[k] = v
			}
		}
		resolved := map[string]string{}
		for k := range merged {
			if v, ok := resolve(merged, k, 0); ok {
				resolved[k] = strings.ToLower(v)
			}
		}
		themes[name] = resolved
	}
	tokens := make([]string, 0, len(themes["light"]))
	for k := range themes["light"] {
		tokens = append(tokens, k)
	}
	sort.Strings(tokens)
	if len(tokens) == 0 {
		return "", fmt.Errorf("no color tokens found in %s", cssPath)
	}

	var b strings.Builder
	b.WriteString("// Generated from web/src/graphite.css by `go run ./desktop/tools/theme`. Do not edit.\n\n")
	b.WriteString("// Graphite's color tokens for the light and dark themes, each with normal or\n// more contrast. The app sets dark-mode and more-contrast from the person's\n// reading preferences.\n")
	b.WriteString("export global Graphite {\n")
	b.WriteString("    in-out property <bool> dark-mode: true;\n")
	b.WriteString("    in-out property <bool> more-contrast: false;\n")
	for _, k := range tokens {
		v := func(theme string) string {
			if c, ok := themes[theme][k]; ok {
				return c
			}
			return themes["light"][k]
		}
		fmt.Fprintf(&b, "    out property <color> %s: dark-mode ? (more-contrast ? %s : %s) : (more-contrast ? %s : %s);\n",
			k, v("dark-more"), v("dark"), v("light-more"), v("light"))
	}
	b.WriteString("}\n")
	return b.String(), nil
}

// block returns the declarations of the rule whose selector is exactly sel.
func block(css, sel string) (string, error) {
	for i := 0; i < len(css); {
		open := strings.Index(css[i:], "{")
		if open < 0 {
			break
		}
		open += i
		end := strings.Index(css[open:], "}")
		if end < 0 {
			break
		}
		end += open
		selector := strings.TrimSpace(css[i:open])
		// Only the text after the previous rule counts as this selector.
		if strings.TrimSpace(selector) == sel {
			return css[open+1 : end], nil
		}
		i = end + 1
	}
	return "", fmt.Errorf("%s has no %s block", cssPath, sel)
}

func resolve(vars map[string]string, name string, depth int) (string, bool) {
	v, ok := vars[name]
	if !ok || depth > 8 {
		return "", false
	}
	if hexColor.MatchString(v) {
		return v, true
	}
	if m := reference.FindStringSubmatch(v); m != nil {
		return resolve(vars, m[1], depth+1)
	}
	return "", false
}
