package actions

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// Shared modules: a script imports another Action of the same language in
// its workspace by file name, and runs get that Action's deployed script as
// a file next to their own.
//
//	from helpers import slugify          (Python: the Action "helpers")
//	import { slugify } from "./helpers.ts"   (TypeScript)
//	require_relative "helpers"           (Ruby)

type sharedRule struct {
	runtimes []string
	ext      string
	patterns []*regexp.Regexp
}

var sharedRules = []sharedRule{
	{[]string{"python", "browser"}, ".py", []*regexp.Regexp{
		regexp.MustCompile(`(?m)^[ \t]*from[ \t]+([A-Za-z_]\w*)[ \t]+import\b`),
		regexp.MustCompile(`(?m)^[ \t]*import[ \t]+([A-Za-z_]\w*(?:[ \t]*,[ \t]*[A-Za-z_]\w*)*)`),
	}},
	{[]string{"deno", "bun", "node"}, ".ts", []*regexp.Regexp{
		regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(?\s*)["']\./([A-Za-z_][\w-]*)\.ts["']`),
	}},
	{[]string{"php"}, ".php", []*regexp.Regexp{
		regexp.MustCompile(`\b(?:require|include)(?:_once)?\s*\(?\s*(?:__DIR__\s*\.\s*)?["'](?:/|\./)?([A-Za-z_][\w-]*)\.php["']`),
	}},
	{[]string{"ruby"}, ".rb", []*regexp.Regexp{
		regexp.MustCompile(`\brequire_relative\s*\(?\s*["'](?:\./)?([A-Za-z_][\w-]*)(?:\.rb)?["']`),
	}},
	{[]string{"bash"}, ".sh", []*regexp.Regexp{
		regexp.MustCompile(`(?m)(?:^|[;&|]\s*)(?:source|\.)\s+["']?(?:\./|/work/)?([A-Za-z_][\w-]*)\.sh\b`),
	}},
	{[]string{"powershell"}, ".ps1", []*regexp.Regexp{
		regexp.MustCompile(`(?m)(?:^|\s)\.\s+["']?(?:\./|\.\\|\$PSScriptRoot[/\\])([A-Za-z_][\w-]*)\.ps1\b`),
	}},
	{[]string{"r"}, ".R", []*regexp.Regexp{
		regexp.MustCompile(`\bsource\s*\(\s*["'](?:\./)?([A-Za-z_][\w.-]*)\.R["']`),
	}},
}

// reservedModules are file names runs write themselves.
var reservedModules = []string{"main", "action", "wrapper", "wmi", "args", "result", "script", "playbook", "inventory", "workflow", "wmi_workflow"}

func sharedRuleFor(runtime string) *sharedRule {
	for i := range sharedRules {
		if slices.Contains(sharedRules[i].runtimes, runtime) {
			return &sharedRules[i]
		}
	}
	return nil
}

func sharedExt(runtime string) string {
	if r := sharedRuleFor(runtime); r != nil {
		return r.ext
	}
	return ""
}

// SharesModules reports whether a runtime can import other Actions.
func SharesModules(runtime string) bool { return sharedRuleFor(runtime) != nil }

// referencedModules lists the module names a script imports locally.
func referencedModules(runtime, script string) []string {
	r := sharedRuleFor(runtime)
	if r == nil {
		return nil
	}
	var out []string
	for _, p := range r.patterns {
		for _, m := range p.FindAllStringSubmatch(script, -1) {
			for _, name := range strings.Split(m[1], ",") {
				name = strings.TrimSpace(name)
				if name != "" && !slices.Contains(out, name) && !slices.Contains(reservedModules, strings.ToLower(name)) {
					out = append(out, name)
				}
			}
		}
	}
	return out
}

const maxShared = 32

// sharedModules finds the Actions a script imports, and the ones they
// import, in the same workspace and language. Each is the deployed script
// of an Action named like the module; other names are ignored, since they
// may be packages or files of a codebase.
func (m *Module) sharedModules(ctx context.Context, workspaceID, actionID, runtime, script string) (map[string]string, error) {
	r := sharedRuleFor(runtime)
	if r == nil || workspaceID == "" {
		return nil, nil
	}
	out := map[string]string{}
	queue := referencedModules(runtime, script)
	seen := map[string]bool{}
	for len(queue) > 0 && len(out) < maxShared {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		var sealed string
		err := m.DB.QueryRow(ctx, `SELECT script FROM actions WHERE workspace_id::text=$1 AND name=$2 AND runtime=ANY($3) AND id::text<>$4`,
			workspaceID, name, r.runtimes, actionID).Scan(&sealed)
		if err != nil {
			continue
		}
		body, err := m.Vault.Open(sealed)
		if err != nil {
			return nil, err
		}
		out[name+r.ext] = body
		queue = append(queue, referencedModules(runtime, body)...)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}
